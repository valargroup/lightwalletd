// Copyright (c) 2019-present The Zcash developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or https://www.opensource.org/licenses/mit-license.php .
package parser

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/zcash/lightwalletd/hash32"
	"github.com/zcash/lightwalletd/walletrpc"
)

// v7Vectors holds fixed v7 transactions from Common (see "source" in the
// file).
type v7Vectors struct {
	Typed []struct {
		Bundles         string
		Txid            string
		TxInCount       int
		TxOutCount      int
		SaplingSpends   int
		SaplingOutputs  int
		OrchardActions  int
		IronwoodActions int
		CoinbaseHeight  uint32
		Tx              string
	}
	// The transactions of Common's pq_vectors.rs, whose transparent bundles
	// carry PQ inputs and outputs.
	PQ []struct {
		Name       string
		Txid       string
		TxInCount  int
		TxOutCount int
		PqInCount  int
		PqOutCount int
		Tx         string
	}
	// The mixed PQ transaction in the framing before Common PR #774, with
	// its PQ inputs and outputs in bundle type 7.
	Bundle7 struct {
		Tx string
	}
}

func loadV7Vectors(t testing.TB) v7Vectors {
	t.Helper()
	s, err := os.ReadFile("../testdata/tx_v7.json")
	if err != nil {
		t.Fatal(err)
	}
	var v v7Vectors
	if err := json.Unmarshal(s, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Typed) == 0 || len(v.PQ) == 0 || v.Bundle7.Tx == "" {
		t.Fatal("tx_v7.json has no vectors")
	}
	return v
}

// pqVector returns the raw transaction and txid of the PQ vector called name.
func pqVector(t testing.TB, v v7Vectors, name string) (raw, txid []byte) {
	t.Helper()
	for _, pv := range v.PQ {
		if pv.Name == name {
			return mustHex(t, pv.Tx), mustHex(t, pv.Txid)
		}
	}
	t.Fatalf("no PQ vector %q", name)
	return nil, nil
}

// allV7Vectors returns every vector that parses: the typed and the PQ
// vectors.
func allV7Vectors(t testing.TB, v v7Vectors) [][]byte {
	t.Helper()
	var raws [][]byte
	for _, tv := range v.Typed {
		raws = append(raws, mustHex(t, tv.Tx))
	}
	for _, pv := range v.PQ {
		raws = append(raws, mustHex(t, pv.Tx))
	}
	return raws
}

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// parseV7Tx parses raw as one transaction and requires that it consume all
// of raw.
func parseV7Tx(t testing.TB, raw []byte) *Transaction {
	t.Helper()
	tx := NewTransaction()
	rest, err := tx.ParseFromSlice(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(rest) != 0 {
		t.Fatalf("%d bytes left over", len(rest))
	}
	if !bytes.Equal(tx.Bytes(), raw) {
		t.Fatal("raw bytes do not round-trip")
	}
	return tx
}

func TestV7TypedVectors(t *testing.T) {
	for _, v := range loadV7Vectors(t).Typed {
		t.Run(v.Bundles, func(t *testing.T) {
			tx := parseV7Tx(t, mustHex(t, v.Tx))
			if !tx.isZip248V7() {
				t.Fatal("not recognized as v7")
			}
			if tx.consensusBranchID != 0xFFFFFFFE {
				t.Errorf("consensus branch ID 0x%08X", tx.consensusBranchID)
			}
			for _, c := range []struct {
				name       string
				have, want int
			}{
				{"transparent inputs", len(tx.transparentInputs), v.TxInCount},
				{"transparent outputs", len(tx.transparentOutputs), v.TxOutCount},
				{"Sapling spends", len(tx.shieldedSpends), v.SaplingSpends},
				{"Sapling outputs", len(tx.shieldedOutputs), v.SaplingOutputs},
				{"Orchard actions", len(tx.orchardActions), v.OrchardActions},
				{"Ironwood actions", len(tx.ironwoodActions), v.IronwoodActions},
				{"PQ inputs", len(tx.pqInputs), 0},
				{"PQ outputs", len(tx.pqOutputs), 0},
			} {
				if c.have != c.want {
					t.Errorf("%s: have %d, want %d", c.name, c.have, c.want)
				}
			}
			if tx.hasCoinbaseBundle != (v.CoinbaseHeight != 0) || tx.coinbaseHeight != v.CoinbaseHeight {
				t.Errorf("coinbase bundle %v at height %d, want height %d",
					tx.hasCoinbaseBundle, tx.coinbaseHeight, v.CoinbaseHeight)
			}
		})
	}
}

// The PQ vectors' inputs and outputs, as Common's pq_vectors.rs builds them.
// The mixed vector has the legacy and the PQ inputs and outputs below, the
// legacy-only vector only the legacy ones, and the PQ-only vector only the PQ
// ones. The PQ-outputs vector has the legacy input and two other PQ outputs.
var (
	pqVectorTransparentIn  = []txIn{{PrevTxHash: fill32(0x01), PrevTxOutIndex: 0}}
	pqVectorTransparentOut = []txOut{{Value: 300, Script: []byte{0x52}}, {Value: 200, Script: []byte{0x53}}}
	pqVectorPQIn           = []txIn{
		{PrevTxHash: fill32(0x02), PrevTxOutIndex: 5},
		{PrevTxHash: fill32(0x03), PrevTxOutIndex: 1},
	}
	pqVectorPQOut = []pqTxOut{
		{Value: 400, Format: 0, Scheme: 1, Commitment: bytes.Repeat([]byte{0x11}, 32)},
		{Value: 600, Format: 0, Scheme: 1, Commitment: bytes.Repeat([]byte{0x22}, 32)},
	}
	pqOutputsVectorPQOut = []pqTxOut{
		{Value: 400, Format: 0, Scheme: 1, Commitment: bytes.Repeat([]byte{0x55}, 32)},
		{Value: 500, Format: 0, Scheme: 1, Commitment: bytes.Repeat([]byte{0x66}, 32)},
	}
)

func fill32(b byte) hash32.T {
	return hash32.FromSlice(bytes.Repeat([]byte{b}, 32))
}

func TestV7PQVectors(t *testing.T) {
	expected := map[string]struct {
		vin    []txIn
		vout   []txOut
		pqVin  []txIn
		pqVout []pqTxOut
	}{
		"legacy-only": {pqVectorTransparentIn, pqVectorTransparentOut, nil, nil},
		"mixed":       {pqVectorTransparentIn, pqVectorTransparentOut, pqVectorPQIn, pqVectorPQOut},
		"PQ-only":     {nil, nil, pqVectorPQIn, pqVectorPQOut},
		"PQ-outputs":  {pqVectorTransparentIn, nil, nil, pqOutputsVectorPQOut},
	}
	v := loadV7Vectors(t)
	if len(v.PQ) != len(expected) {
		t.Fatalf("%d PQ vectors, want %d", len(v.PQ), len(expected))
	}
	for _, pv := range v.PQ {
		t.Run(pv.Name, func(t *testing.T) {
			want, ok := expected[pv.Name]
			if !ok {
				t.Fatal("unexpected vector")
			}
			tx := parseV7Tx(t, mustHex(t, pv.Tx))
			if len(tx.shieldedSpends)+len(tx.shieldedOutputs)+len(tx.orchardActions)+len(tx.ironwoodActions) != 0 {
				t.Error("the PQ vectors have no shielded data")
			}
			if tx.hasCoinbaseBundle {
				t.Error("the PQ vectors are not coinbase transactions")
			}
			if len(tx.transparentInputs) != pv.TxInCount || len(tx.transparentOutputs) != pv.TxOutCount ||
				len(tx.pqInputs) != pv.PqInCount || len(tx.pqOutputs) != pv.PqOutCount {
				t.Errorf("counts %d, %d, %d, %d; the vector file has %d, %d, %d, %d",
					len(tx.transparentInputs), len(tx.transparentOutputs), len(tx.pqInputs), len(tx.pqOutputs),
					pv.TxInCount, pv.TxOutCount, pv.PqInCount, pv.PqOutCount)
			}
			checkTxIns(t, "transparent", tx.transparentInputs, want.vin)
			checkTxOuts(t, tx.transparentOutputs, want.vout)
			// PQ inputs never appear among the transparent inputs.
			checkTxIns(t, "PQ", tx.pqInputs, want.pqVin)
			checkPQTxOuts(t, tx.pqOutputs, want.pqVout)
		})
	}
}

func checkTxIns(t *testing.T, kind string, have, want []txIn) {
	t.Helper()
	if len(have) != len(want) {
		t.Fatalf("%s inputs: have %d, want %d", kind, len(have), len(want))
	}
	for i := range want {
		if have[i].PrevTxHash != want[i].PrevTxHash || have[i].PrevTxOutIndex != want[i].PrevTxOutIndex {
			t.Errorf("%s input %d: have %x:%d, want %x:%d", kind, i,
				have[i].PrevTxHash, have[i].PrevTxOutIndex, want[i].PrevTxHash, want[i].PrevTxOutIndex)
		}
	}
}

func checkTxOuts(t *testing.T, have, want []txOut) {
	t.Helper()
	if len(have) != len(want) {
		t.Fatalf("transparent outputs: have %d, want %d", len(have), len(want))
	}
	for i := range want {
		if have[i].Value != want[i].Value || !bytes.Equal(have[i].Script, want[i].Script) {
			t.Errorf("transparent output %d: have %+v, want %+v", i, have[i], want[i])
		}
	}
}

func checkPQTxOuts(t *testing.T, have, want []pqTxOut) {
	t.Helper()
	if len(have) != len(want) {
		t.Fatalf("PQ outputs: have %d, want %d", len(have), len(want))
	}
	for i := range want {
		if have[i].Value != want[i].Value || have[i].Format != want[i].Format ||
			have[i].Scheme != want[i].Scheme || !bytes.Equal(have[i].Commitment, want[i].Commitment) {
			t.Errorf("PQ output %d: have %+v, want %+v", i, have[i], want[i])
		}
	}
}

// v7Bundle is one map entry of a v7 transaction built by buildV7Tx.
type v7Bundle struct {
	bundleType, variant int
	data                []byte
}

type v7Delta struct {
	bundleType, variant int
	value               int64
}

func appendCompactSize(b []byte, n int) []byte {
	switch {
	case n < 253:
		return append(b, byte(n))
	case n <= 0xFFFF:
		return binary.LittleEndian.AppendUint16(append(b, 253), uint16(n))
	default:
		return binary.LittleEndian.AppendUint32(append(b, 254), uint32(n))
	}
}

// buildV7Tx encodes a zip248-pre765 v7 transaction. It does not check the
// ZIP 248 parsing rules, so tests can build transactions that break them.
func buildV7Tx(deltas []v7Delta, effects, auths []v7Bundle) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 1<<31|ZIP248_TX_VERSION)
	b = binary.LittleEndian.AppendUint32(b, ZIP248_LOCAL_VERSION_GROUP_ID)
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFE) // nConsensusBranchId
	b = binary.LittleEndian.AppendUint32(b, 0)          // nLockTime
	b = binary.LittleEndian.AppendUint32(b, 100)        // nExpiryHeight
	b = appendCompactSize(b, len(deltas))
	for _, d := range deltas {
		b = appendCompactSize(appendCompactSize(b, d.bundleType), d.variant)
		b = binary.LittleEndian.AppendUint64(b, uint64(d.value))
	}
	for _, m := range [][]v7Bundle{effects, auths} {
		b = appendCompactSize(b, len(m))
		for _, e := range m {
			b = appendCompactSize(appendCompactSize(b, e.bundleType), e.variant)
			b = append(appendCompactSize(b, len(e.data)), e.data...)
		}
	}
	return b
}

func appendV7Inputs(b []byte, ins []txIn) []byte {
	b = appendCompactSize(b, len(ins))
	for _, in := range ins {
		b = append(b, hash32.ToSlice(in.PrevTxHash)...)
		b = binary.LittleEndian.AppendUint32(b, in.PrevTxOutIndex)
		b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF)
	}
	return b
}

// pqLists encodes the PQ inputs and outputs that end the effecting data of a
// transparent bundle.
func pqLists(ins []txIn, outs []pqTxOut) []byte {
	b := appendV7Inputs(nil, ins)
	b = appendCompactSize(b, len(outs))
	for _, o := range outs {
		b = binary.LittleEndian.AppendUint64(b, o.Value)
		b = append(b, o.Format, o.Scheme)
		b = append(b, o.Commitment...)
	}
	return b
}

// transparentEffects encodes the effecting data of a transparent bundle: its
// legacy inputs and outputs, then its PQ inputs and outputs.
func transparentEffects(ins []txIn, outs []txOut, pqIns []txIn, pqOuts []pqTxOut) []byte {
	b := appendV7Inputs(nil, ins)
	b = appendCompactSize(b, len(outs))
	for _, o := range outs {
		b = binary.LittleEndian.AppendUint64(b, o.Value)
		b = append(appendCompactSize(b, len(o.Script)), o.Script...)
	}
	return append(b, pqLists(pqIns, pqOuts)...)
}

// transparentAuth is a placeholder authorizing payload, which the parser does
// not read.
var transparentAuth = []byte{0x00, 0x01, 0x51}

func TestV7PQOutputsOnlyTransaction(t *testing.T) {
	// With no legacy inputs or outputs and no PQ inputs, the transparent
	// bundle holds only PQ outputs.
	raw := buildV7Tx(
		[]v7Delta{{bundleTypeTransparent, 0, -1000}, {bundleTypeFee, 0, 1000}},
		[]v7Bundle{{bundleTypeTransparent, 0, transparentEffects(nil, nil, nil, pqVectorPQOut)}},
		nil,
	)
	tx := parseV7Tx(t, raw)
	if len(tx.transparentInputs) != 0 || len(tx.transparentOutputs) != 0 || len(tx.pqInputs) != 0 {
		t.Fatalf("have %d transparent inputs, %d transparent outputs, %d PQ inputs",
			len(tx.transparentInputs), len(tx.transparentOutputs), len(tx.pqInputs))
	}
	checkPQTxOuts(t, tx.pqOutputs, pqVectorPQOut)
}

func TestV7SkipsUnknownBundles(t *testing.T) {
	// Bundle types 7, 8 and 1000 are unregistered. The parser skips their
	// payloads, in all three maps. Type 7 carried PQ inputs and outputs before
	// Common PR #774: the parser reads them only from the transparent bundle.
	opaque := []byte{0xde, 0xad, 0xbe, 0xef}
	raw := buildV7Tx(
		[]v7Delta{{bundleTypeTransparent, 0, -1000}, {7, 0, 5}, {8, 3, 5}, {1000, 0, 990}},
		[]v7Bundle{
			{bundleTypeTransparent, 0, transparentEffects(nil, nil, pqVectorPQIn, pqVectorPQOut)},
			{7, 0, pqLists(nil, pqOutputsVectorPQOut)},
			{8, 3, opaque},
			{1000, 0, bytes.Repeat([]byte{0xff}, 300)},
		},
		[]v7Bundle{{bundleTypeTransparent, 0, transparentAuth}, {7, 0, opaque}, {8, 3, opaque}},
	)
	tx := parseV7Tx(t, raw)
	checkTxIns(t, "PQ", tx.pqInputs, pqVectorPQIn)
	checkPQTxOuts(t, tx.pqOutputs, pqVectorPQOut)

	// A registered bundle type without effecting data (fee) is skipped too.
	raw = buildV7Tx(nil,
		[]v7Bundle{{bundleTypeTransparent, 0, transparentEffects(nil, nil, nil, pqVectorPQOut)}, {bundleTypeFee, 0, opaque}},
		nil)
	checkPQTxOuts(t, parseV7Tx(t, raw).pqOutputs, pqVectorPQOut)
}

func TestV7RejectsBundle7Framing(t *testing.T) {
	// Before Common PR #774, the transparent bundle's effecting data ended
	// after the legacy outputs, and bundle type 7 held the PQ inputs and
	// outputs. The transparent payload of that framing lacks the PQ counts,
	// so a transaction in it does not parse.
	expectV7Error(t, mustHex(t, loadV7Vectors(t).Bundle7.Tx), "could not read nPqInputs")
}

// expectV7Error parses raw and requires an error that contains want.
func expectV7Error(t *testing.T, raw []byte, want string) {
	t.Helper()
	_, err := NewTransaction().ParseFromSlice(raw)
	if err == nil {
		t.Fatalf("parsed; want an error containing %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not contain %q", err, want)
	}
}

func TestV7RejectsMalformedMaps(t *testing.T) {
	pq := transparentEffects(nil, nil, nil, pqVectorPQOut)
	legacyOnly := transparentEffects(nil, pqVectorTransparentOut, nil, nil)
	for _, c := range []struct {
		name    string
		raw     []byte
		wantErr string
	}{
		{
			"unordered effecting map",
			buildV7Tx(nil, []v7Bundle{{bundleTypeSapling, 0, nil}, {bundleTypeTransparent, 0, pq}}, nil),
			"not in strictly increasing order",
		},
		{
			"repeated effecting bundle type",
			buildV7Tx(nil, []v7Bundle{{9, 0, nil}, {9, 0, nil}}, nil),
			"not in strictly increasing order",
		},
		{
			"unordered value pool deltas",
			buildV7Tx([]v7Delta{{bundleTypeFee, 0, 1}, {bundleTypeTransparent, 0, -1}}, nil, nil),
			"not in strictly increasing order",
		},
		{
			"zero value pool delta",
			buildV7Tx([]v7Delta{{bundleTypeFee, 0, 0}}, nil, nil),
			"zero value",
		},
		{
			"inconsistent variants",
			buildV7Tx([]v7Delta{{9, 1, 5}}, []v7Bundle{{9, 2, nil}}, nil),
			"uses variants",
		},
		{
			"authorizing data without effecting data",
			buildV7Tx(nil, nil, []v7Bundle{{bundleTypeTransparent, 0, transparentAuth}}),
			"has no effecting bundle",
		},
		{
			"known bundle type with an unknown variant",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 1, pq}}, nil),
			"transparent bundle variant 1 is not supported",
		},
		{
			"empty transparent bundle",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, transparentEffects(nil, nil, nil, nil)}}, nil),
			"empty v7 transparent bundle",
		},
		{
			"transparent bundle without the PQ counts",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, legacyOnly[:len(legacyOnly)-2]}}, nil),
			"could not read nPqInputs",
		},
		{
			"transparent bundle without the PQ output count",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, []byte{0x00, 0x00, 0x00}}}, nil),
			"could not read nPqOutputs",
		},
		{
			"trailing bytes in the transparent bundle",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, append(pq, 0x00)}}, nil),
			"trailing bytes in v7 transparent bundle",
		},
		{
			"truncated PQ output",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, pq[:len(pq)-1]}}, nil),
			"error parsing v7 transparent bundle",
		},
		{
			"payload longer than the transaction",
			append(buildV7Tx(nil, nil, nil)[:21], 0x01, 0x09, 0x00, 0x05, 0xaa),
			"could not read mEffectBundles payload",
		},
	} {
		t.Run(c.name, func(t *testing.T) { expectV7Error(t, c.raw, c.wantErr) })
	}
}

func TestV7RejectsOversizedCounts(t *testing.T) {
	// 0x02000000 is the largest count that ReadCompactSize accepts. Each
	// count must be rejected against the remaining input before the parser
	// allocates for it.
	huge := appendCompactSize(nil, 0x02000000)
	header := buildV7Tx(nil, nil, nil)[:20]
	for _, c := range []struct {
		name    string
		raw     []byte
		wantErr string
	}{
		{"mValuePoolDeltas", append(append([]byte{}, header...), huge...), "mValuePoolDeltas 33554432"},
		{"mEffectBundles", append(append(append([]byte{}, header...), 0x00), huge...), "mEffectBundles 33554432"},
		{"mAuthBundles", append(append(append([]byte{}, header...), 0x00, 0x00), huge...), "mAuthBundles 33554432"},
		{
			"transparent inputs",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, append(append([]byte{}, huge...), 0x00, 0x00, 0x00)}}, nil),
			"tx_in_count 33554432",
		},
		{
			"transparent outputs",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, append(append([]byte{0x00}, huge...), 0x00, 0x00)}}, nil),
			"tx_out_count 33554432",
		},
		{
			"PQ inputs",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, append(append([]byte{0x00, 0x00}, huge...), 0x00)}}, nil),
			"nPqInputs 33554432",
		},
		{
			"PQ outputs",
			buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, append([]byte{0x00, 0x00, 0x00}, huge...)}}, nil),
			"nPqOutputs 33554432",
		},
		{
			"Orchard actions",
			buildV7Tx(nil, []v7Bundle{{bundleTypeOrchard, 0, huge}}, nil),
			"nActionsOrchard 33554432",
		},
	} {
		t.Run(c.name, func(t *testing.T) { expectV7Error(t, c.raw, c.wantErr) })
	}
}

// TestV7Truncation parses every proper prefix of each vector. Each one must
// fail without a panic.
func TestV7Truncation(t *testing.T) {
	for _, raw := range allV7Vectors(t, loadV7Vectors(t)) {
		for n := 0; n < len(raw); n++ {
			if _, err := NewTransaction().ParseFromSlice(raw[:n]); err == nil {
				t.Fatalf("a %d-byte prefix of a %d-byte transaction parsed", n, len(raw))
			}
		}
	}
}

// TestV7ByteMutations changes each byte of the PQ vectors to a few values and
// parses the result. Parsing may succeed or fail, but must not panic.
func TestV7ByteMutations(t *testing.T) {
	for _, pv := range loadV7Vectors(t).PQ {
		raw := mustHex(t, pv.Tx)
		for i := range raw {
			for _, b := range []byte{0x00, 0x01, 0x07, 0xfc, 0xfd, 0xfe, 0xff, raw[i] ^ 0x80} {
				mutated := append([]byte{}, raw...)
				mutated[i] = b
				NewTransaction().ParseFromSlice(mutated)
			}
		}
	}
}

// FuzzV7Transaction runs its seeds as a unit test. Run it with -fuzz only
// when a fuzzing campaign is wanted.
func FuzzV7Transaction(f *testing.F) {
	v := loadV7Vectors(f)
	for _, raw := range allV7Vectors(f, v) {
		f.Add(raw)
	}
	f.Add(mustHex(f, v.Bundle7.Tx))
	f.Fuzz(func(t *testing.T, raw []byte) {
		tx := NewTransaction()
		if _, err := tx.ParseFromSlice(raw); err == nil {
			tx.ToCompact(1, false)
		}
	})
}

// v7CoinbaseVector returns the Common vector whose coinbase transaction has
// only a transparent bundle and a coinbase bundle.
func v7CoinbaseVector(t testing.TB, v v7Vectors) ([]byte, uint32) {
	t.Helper()
	for _, tv := range v.Typed {
		if tv.Bundles == "deltas: transparent, coinbase; effects: transparent, coinbase; auth: none" {
			return mustHex(t, tv.Tx), tv.CoinbaseHeight
		}
	}
	t.Fatal("no coinbase vector")
	return nil, 0
}

func TestV7CoinbaseBlockHeight(t *testing.T) {
	// A v7 coinbase transaction has no transparent input: the block height
	// comes from its coinbase bundle.
	coinbase, height := v7CoinbaseVector(t, loadV7Vectors(t))
	raw := append(append(minimalBlockHeader(), 0x01), coinbase...)
	block := NewBlock()
	rest, err := block.ParseFromSlice(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 0 {
		t.Fatalf("%d bytes left over", len(rest))
	}
	if got := block.GetHeight(); got != int(height) {
		t.Fatalf("height %d, want %d", got, height)
	}
}

func TestV7BlockRejectsCoinbaseWithoutCoinbaseBundle(t *testing.T) {
	// A v7 coinbase transaction needs a coinbase bundle, even when it has a
	// transparent input. The mixed PQ vector has one transparent input.
	mixed, _ := pqVector(t, loadV7Vectors(t), "mixed")
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"PQ outputs only", buildV7Tx(nil, []v7Bundle{{bundleTypeTransparent, 0, transparentEffects(nil, nil, nil, pqVectorPQOut)}}, nil)},
		{"transparent input", mixed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blockData := append(append(minimalBlockHeader(), 0x01), tc.raw...)
			_, err := NewBlock().ParseFromSlice(blockData)
			if err == nil || !strings.Contains(err.Error(), "v7 coinbase has no coinbase bundle") {
				t.Fatalf("got %v, want a missing-coinbase-bundle error", err)
			}
		})
	}
}

func TestV7PQVectorToCompact(t *testing.T) {
	// The legacy transparent fields hold only the legacy inputs and outputs:
	// PQ inputs never go to vin. PQ output j has outpoint index n + j, where
	// n is the legacy output count. Common's pq_vectors.rs pins the mixed
	// vector's PQ outpoints as (txid, 2) and (txid, 3).
	for _, c := range []struct {
		name       string
		vin        []txIn
		vout       []txOut
		pqVin      []txIn
		pqVout     []pqTxOut
		firstPQOut uint32
	}{
		{"legacy-only", pqVectorTransparentIn, pqVectorTransparentOut, nil, nil, 2},
		{"mixed", pqVectorTransparentIn, pqVectorTransparentOut, pqVectorPQIn, pqVectorPQOut, 2},
		{"PQ-only", nil, nil, pqVectorPQIn, pqVectorPQOut, 0},
		{"PQ-outputs", pqVectorTransparentIn, nil, nil, pqOutputsVectorPQOut, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, txid := pqVector(t, loadV7Vectors(t), c.name)
			tx := parseV7Tx(t, raw)
			tx.SetTxID(hash32.FromSlice(txid))
			ctx := tx.ToCompact(1, false)
			if ctx.Index != 1 || !bytes.Equal(ctx.Txid, txid) {
				t.Fatalf("index %d, txid %x", ctx.Index, ctx.Txid)
			}
			checkCompactTxIns(t, "transparent", ctx.Vin, c.vin)
			if len(ctx.Vout) != len(c.vout) {
				t.Fatalf("%d transparent outputs, want %d", len(ctx.Vout), len(c.vout))
			}
			for i, want := range c.vout {
				if have := ctx.Vout[i]; have.Value != want.Value || !bytes.Equal(have.ScriptPubKey, want.Script) {
					t.Errorf("transparent output %d: %v", i, have)
				}
			}
			checkCompactTxIns(t, "PQ", ctx.PqVin, c.pqVin)
			if len(ctx.PqVout) != len(c.pqVout) {
				t.Fatalf("%d PQ outputs, want %d", len(ctx.PqVout), len(c.pqVout))
			}
			for j, want := range c.pqVout {
				have := ctx.PqVout[j]
				if have.Index != c.firstPQOut+uint32(j) || have.Value != want.Value ||
					have.Format != uint32(want.Format) || have.Scheme != uint32(want.Scheme) ||
					!bytes.Equal(have.Commitment, want.Commitment) {
					t.Errorf("PQ output %d: %v", j, have)
				}
			}
		})
	}
}

func checkCompactTxIns(t *testing.T, kind string, have []*walletrpc.CompactTxIn, want []txIn) {
	t.Helper()
	if len(have) != len(want) {
		t.Fatalf("%s inputs: have %d, want %d", kind, len(have), len(want))
	}
	for i := range want {
		if !bytes.Equal(have[i].PrevoutTxid, hash32.ToSlice(want[i].PrevTxHash)) || have[i].PrevoutIndex != want[i].PrevTxOutIndex {
			t.Errorf("%s input %d: %x:%d", kind, i, have[i].PrevoutTxid, have[i].PrevoutIndex)
		}
	}
}

func TestV7CompactBlockWithPQ(t *testing.T) {
	// A block with a v7 coinbase transaction that pays a PQ output, and the
	// mixed PQ vector.
	v := loadV7Vectors(t)
	_, height := v7CoinbaseVector(t, v)
	mixed, _ := pqVector(t, v, "mixed")
	pqCoinbase := buildV7Tx(
		[]v7Delta{{bundleTypeTransparent, 0, -1000}, {bundleTypeCoinbase, 0, 1000}},
		[]v7Bundle{
			{bundleTypeTransparent, 0, transparentEffects(nil, nil, nil, pqVectorPQOut[:1])},
			{bundleTypeCoinbase, 0, v7CoinbasePayload(height)},
		},
		nil,
	)
	raw := append(minimalBlockHeader(), 0x02)
	raw = append(raw, pqCoinbase...)
	raw = append(raw, mixed...)
	block := NewBlock()
	rest, err := block.ParseFromSlice(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 0 {
		t.Fatalf("%d bytes left over", len(rest))
	}
	if block.GetHeight() != int(height) {
		t.Fatalf("height %d, want %d", block.GetHeight(), height)
	}
	cb := block.ToCompact()
	if cb.Height != uint64(height) || len(cb.Vtx) != 2 {
		t.Fatalf("height %d, %d transactions", cb.Height, len(cb.Vtx))
	}
	// The coinbase pays a PQ output at index 0 and spends nothing.
	if c := cb.Vtx[0]; len(c.Vin) != 0 || len(c.PqVin) != 0 || len(c.PqVout) != 1 ||
		c.PqVout[0].Index != 0 || c.PqVout[0].Value != 400 {
		t.Errorf("coinbase compact tx %v", c)
	}
	if c := cb.Vtx[1]; c.Index != 1 || len(c.Vin) != 1 || len(c.Vout) != 2 || len(c.PqVin) != 2 ||
		len(c.PqVout) != 2 || c.PqVout[0].Index != 2 || c.PqVout[1].Index != 3 {
		t.Errorf("PQ compact tx %v", c)
	}
}

// v7CoinbasePayload encodes a coinbase bundle at height, with no coinbase data
// and no miner poll.
func v7CoinbasePayload(height uint32) []byte {
	b := binary.LittleEndian.AppendUint32(nil, height)
	b = binary.LittleEndian.AppendUint64(b, 1000) // blockSubsidy
	b = binary.LittleEndian.AppendUint64(b, 0)    // lockboxValue
	return append(b, 0x00, 0x00)                  // coinbaseData, miner signals
}
