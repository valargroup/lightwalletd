// Copyright (c) 2019-present The Zcash developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or https://www.opensource.org/licenses/mit-license.php .
package frontend

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/zcash/lightwalletd/common"
	"github.com/zcash/lightwalletd/hash32"
	"github.com/zcash/lightwalletd/walletrpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// PQ address vectors: one 34-byte key under each network's human-readable part.
const (
	pqAddrMainnet = "tpq1qqqjqgfzyvjz2f389q5j52ev95hz7vp3xgengdfkxuurjw3m8s7nu0c56lcwg"
	pqAddrTestnet = "tpqtest1qqqjqgfzyvjz2f389q5j52ev95hz7vp3xgengdfkxuurjw3m8s7nu0cxetnl5"
	pqAddrRegtest = "tpqregtest1qqqjqgfzyvjz2f389q5j52ev95hz7vp3xgengdfkxuurjw3m8s7nu0czygqh4"
)

func TestCheckAddressAcceptsTAndPQAddresses(t *testing.T) {
	for _, addr := range []string{
		"t1234567890123456789012345678901234",
		pqAddrMainnet,
		pqAddrTestnet,
		pqAddrRegtest,
	} {
		if err := checkAddress(addr); err != nil {
			t.Errorf("checkAddress(%q) failed: %v", addr, err)
		}
	}
}

func TestCheckAddressRejectsMalformedPQAddresses(t *testing.T) {
	data := strings.TrimPrefix(pqAddrMainnet, "tpq1")
	cases := map[string]string{
		"uppercase":            strings.ToUpper(pqAddrMainnet),
		"mixed case":           "tpq1" + strings.ToUpper(data[:1]) + data[1:],
		"uppercase HRP":        "TPQ1" + data,
		"one character short":  "tpq1" + data[1:],
		"one character long":   "tpq1q" + data,
		"no data":              "tpq1",
		"no separator":         "tpq" + data,
		"double separator":     "tpq11" + data[1:],
		"b is not Bech32":      "tpq1b" + data[1:],
		"i is not Bech32":      "tpq1i" + data[1:],
		"o is not Bech32":      "tpq1o" + data[1:],
		"1 inside data":        "tpq1" + data[:10] + "1" + data[11:],
		"unknown HRP tpqmain":  "tpqmain1" + data,
		"unknown HRP tpqtestn": "tpqtestnet1" + data,
		"unknown HRP pq":       "pq1" + data,
		"unknown HRP zpq":      "zpq1" + data,
		"truncated HRP tpqreg": "tpqreg1" + data,
		"repeated HRP suffix":  "tpqtestregtest1" + data,
		"space before":         " " + pqAddrRegtest,
		"space after":          pqAddrRegtest + " ",
		"newline after":        pqAddrRegtest + "\n",
		"two addresses":        pqAddrMainnet + pqAddrMainnet,
	}
	for name, addr := range cases {
		err := checkAddress(addr)
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: checkAddress(%q) = %v, want InvalidArgument", name, addr, err)
		}
	}
	// The t-address rule did not change.
	for i, addr := range addressTests {
		if checkAddress(addr) == nil {
			t.Errorf("addressTests[%d]: checkAddress(%q) accepted an invalid address", i, addr)
		}
	}
}

// The node returns a PQ coin with an empty script and its outpoint index
// n + j. lightwalletd must pass both through unchanged.
func TestGetAddressUtxosPQCoin(t *testing.T) {
	testT = t
	defer resetGlobals()
	lwd, _ := testsetup()

	taddr := "t1" + strings.Repeat("a", 33)
	const txid = "0788e4dc9973cd9a54e0f4d51ec96f4b8e6a8e0f8a1e1e9e4b2c2a1d0e0f0a0b"
	var forwarded []string
	common.RawRequest = func(ctx context.Context, method string, params []json.RawMessage) (json.RawMessage, error) {
		if method != "getaddressutxos" {
			testT.Fatal("unexpected method", method)
		}
		var req common.ZcashdRpcRequestGetaddressutxos
		if err := json.Unmarshal(params[0], &req); err != nil {
			testT.Fatal("could not unmarshal getaddressutxos request")
		}
		forwarded = req.Addresses
		// The node's JSON field names, as getaddressutxos returns them.
		return []byte(`[
			{"address": "` + taddr + `", "txid": "` + txid + `", "outputIndex": 0,
			 "script": "76a914000000000000000000000000000000000000000088ac",
			 "satoshis": 1000, "height": 7},
			{"address": "` + pqAddrRegtest + `", "txid": "` + txid + `", "outputIndex": 3,
			 "script": "", "satoshis": 5000, "height": 8}
		]`), nil
	}

	reply, err := lwd.GetAddressUtxos(context.Background(), &walletrpc.GetAddressUtxosArg{
		Addresses: []string{taddr, pqAddrRegtest},
	})
	if err != nil {
		t.Fatal("GetAddressUtxos failed:", err)
	}
	if want := []string{taddr, pqAddrRegtest}; !reflect.DeepEqual(forwarded, want) {
		t.Fatal("expected both addresses to reach the node, got:", forwarded)
	}
	if len(reply.AddressUtxos) != 2 {
		t.Fatal("expected two utxos, got:", len(reply.AddressUtxos))
	}
	if len(reply.AddressUtxos[0].Script) == 0 {
		t.Fatal("the t-address utxo lost its script")
	}
	pq := reply.AddressUtxos[1]
	txidBigEndian, _ := hex.DecodeString(txid)
	txidBytes := hash32.ReverseSlice(txidBigEndian)
	if pq.Address != pqAddrRegtest || pq.Index != 3 || len(pq.Script) != 0 ||
		pq.ValueZat != 5000 || pq.Height != 8 || !reflect.DeepEqual(pq.Txid, txidBytes) {
		t.Fatalf("unexpected PQ utxo: %+v", pq)
	}
}

// The balance and transaction methods forward a PQ address to the node.
func TestBalanceAndTransactionsAcceptPQAddress(t *testing.T) {
	testT = t
	defer resetGlobals()
	lwd, _ := testsetup()

	var forwarded []string
	common.RawRequest = func(ctx context.Context, method string, params []json.RawMessage) (json.RawMessage, error) {
		switch method {
		case "getaddressbalance":
			var req common.ZcashdRpcRequestGetaddressbalance
			if err := json.Unmarshal(params[0], &req); err != nil {
				testT.Fatal("could not unmarshal getaddressbalance request")
			}
			forwarded = req.Addresses
			return json.Marshal(common.ZcashdRpcReplyGetaddressbalance{Balance: 5000})
		case "getaddresstxids":
			var req common.ZcashdRpcRequestGetaddresstxids
			if err := json.Unmarshal(params[0], &req); err != nil {
				testT.Fatal("could not unmarshal getaddresstxids request")
			}
			forwarded = req.Addresses
			return []byte("[]"), nil
		}
		testT.Fatal("unexpected method", method)
		return nil, nil
	}

	balance, err := lwd.GetTaddressBalance(context.Background(),
		&walletrpc.AddressList{Addresses: []string{pqAddrMainnet}})
	if err != nil {
		t.Fatal("GetTaddressBalance failed:", err)
	}
	if balance.ValueZat != 5000 || !reflect.DeepEqual(forwarded, []string{pqAddrMainnet}) {
		t.Fatal("unexpected balance or forwarded addresses:", balance.ValueZat, forwarded)
	}

	mock := &testtaddrbalance{addrs: []string{pqAddrTestnet}}
	if err := lwd.GetTaddressBalanceStream(mock); err != nil {
		t.Fatal("GetTaddressBalanceStream failed:", err)
	}
	if !reflect.DeepEqual(forwarded, []string{pqAddrTestnet}) {
		t.Fatal("unexpected forwarded addresses:", forwarded)
	}

	filter := &walletrpc.TransparentAddressBlockFilter{
		Address: pqAddrRegtest,
		Range: &walletrpc.BlockRange{
			Start: &walletrpc.BlockID{Height: 100},
			End:   &walletrpc.BlockID{Height: 200},
		},
	}
	if err := lwd.GetTaddressTransactions(filter, &testgettx{}); err != nil {
		t.Fatal("GetTaddressTransactions failed:", err)
	}
	if !reflect.DeepEqual(forwarded, []string{pqAddrRegtest}) {
		t.Fatal("unexpected forwarded addresses:", forwarded)
	}
}
