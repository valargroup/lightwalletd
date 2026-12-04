// Copyright (c) 2026 The Zcash developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or https://www.opensource.org/licenses/mit-license.php .

package pqaddress

import (
	"errors"
	"strings"
	"testing"
)

// The shared vectors of Zakura and ztreamer: format 0, scheme 1, commitment
// 0x20..=0x3f.
const (
	vectorMainnet = "tpq1qpyqsjygeyy5nzw2pf9g4jctfw9ucrzv3nxs6nvdec8yark0pa8clsffmksu"
	vectorTestnet = "tpqtest1qpyqsjygeyy5nzw2pf9g4jctfw9ucrzv3nxs6nvdec8yark0pa8clssdm66m"
	vectorRegtest = "tpqregtest1qpyqsjygeyy5nzw2pf9g4jctfw9ucrzv3nxs6nvdec8yark0pa8clspp39ym"
)

func vectorLock() Lock {
	lock := Lock{Format: 0, Scheme: 1}
	for i := range lock.Commitment {
		lock.Commitment[i] = byte(0x20 + i)
	}
	return lock
}

// encodeWords encodes arbitrary 5-bit words with the checksum constant c, so
// that tests can build strings that Encode never produces.
func encodeWords(hrp string, words []byte, c uint32) string {
	chk := polymod(append(append(hrpExpand(hrp), words...), make([]byte, checksumLen)...)) ^ c
	var sb strings.Builder
	sb.WriteString(hrp + "1")
	for _, w := range words {
		sb.WriteByte(charset[w])
	}
	for i := 0; i < checksumLen; i++ {
		sb.WriteByte(charset[byte(chk>>(5*(checksumLen-1-i)))&31])
	}
	return sb.String()
}

// vectorWords returns the data words of the vector, without the checksum.
func vectorWords() []byte {
	data := strings.TrimPrefix(Encode(HRPMainnet, vectorLock()), HRPMainnet+"1")
	words := make([]byte, 0, len(data))
	for i := 0; i < len(data)-checksumLen; i++ {
		words = append(words, byte(strings.IndexByte(charset, data[i])))
	}
	return words
}

func TestVectors(t *testing.T) {
	for _, tc := range []struct{ chain, hrp, addr string }{
		{"main", HRPMainnet, vectorMainnet},
		{"test", HRPTestnet, vectorTestnet},
		{"regtest", HRPRegtest, vectorRegtest},
	} {
		if got := HRPForChain(tc.chain); got != tc.hrp {
			t.Errorf("HRPForChain(%q) = %q, want %q", tc.chain, got, tc.hrp)
		}
		lock, err := Parse(tc.addr, tc.hrp)
		if err != nil {
			t.Fatalf("Parse(%q) failed: %v", tc.addr, err)
		}
		if lock != vectorLock() {
			t.Errorf("Parse(%q) = %+v, want %+v", tc.addr, lock, vectorLock())
		}
		if got := Encode(tc.hrp, lock); got != tc.addr {
			t.Errorf("Encode = %q, want %q", got, tc.addr)
		}
		if len(tc.addr)-len(tc.hrp)-1 != 60 {
			t.Errorf("%q does not have 60 characters after the separator", tc.addr)
		}
		// An all-uppercase address decodes to the same lock.
		if upper, err := Parse(strings.ToUpper(tc.addr), tc.hrp); err != nil || upper != lock {
			t.Errorf("uppercase %q: %+v, %v", tc.addr, upper, err)
		}
	}
}

func TestWrongNetwork(t *testing.T) {
	for _, tc := range []struct{ addr, hrp string }{
		{vectorTestnet, HRPMainnet},
		{vectorTestnet, HRPRegtest},
		{vectorRegtest, HRPTestnet},
		{vectorMainnet, HRPRegtest},
	} {
		_, err := Parse(tc.addr, tc.hrp)
		var wrong *WrongNetworkError
		if !errors.As(err, &wrong) || wrong.Want != tc.hrp {
			t.Errorf("Parse(%q, %q) = %v, want a WrongNetworkError", tc.addr, tc.hrp, err)
		}
	}
}

func TestInvalid(t *testing.T) {
	words := vectorWords()
	data := strings.TrimPrefix(vectorMainnet, "tpq1")
	withWords := func(f func([]byte) []byte) []byte {
		return f(append([]byte(nil), words...))
	}
	cases := map[string]string{
		"mixed case":         "tpq1" + strings.ToUpper(data[:1]) + data[1:],
		"mixed case HRP":     "Tpq1" + data,
		"old 61-char layout": "tpq1qqqjqgfzyvjz2f389q5j52ev95hz7vp3xgengdfkxuurjw3m8s7nu0c56lcwg",
		"bad checksum":       vectorMainnet[:len(vectorMainnet)-1] + "q",
		"Bech32 checksum":    encodeWords(HRPMainnet, words, 1),
		"non-zero padding": encodeWords(HRPMainnet, withWords(func(w []byte) []byte {
			w[len(w)-1] |= 1
			return w
		}), bech32mConst),
		"undefined (0, 2)": encodeWords(HRPMainnet, withWords(func(w []byte) []byte {
			w[1] = 2
			return w
		}), bech32mConst),
		"undefined (1, 1)": encodeWords(HRPMainnet, withWords(func(w []byte) []byte {
			w[0] = 1
			return w
		}), bech32mConst),
		"undefined (0, 0)": encodeWords(HRPMainnet, withWords(func(w []byte) []byte {
			w[1] = 0
			return w
		}), bech32mConst),
		"one word short": encodeWords(HRPMainnet, words[:len(words)-1], bech32mConst),
		"one word long":  encodeWords(HRPMainnet, append(append([]byte(nil), words...), 0), bech32mConst),
		"unknown HRP":    encodeWords("tpqfoo", words, bech32mConst),
		"over 90 chars":  "tpq1" + strings.Repeat("q", 90),
		"no separator":   "tpq" + data,
		"no data":        "tpq1",
		"b not Bech32":   "tpq1b" + data[1:],
		"space after":    vectorMainnet + " ",
		"non-ASCII":      "tpq1" + data[:10] + "K" + data[11:],
		"t-address":      "t1234567890123456789012345678901234",
		"empty":          "",
	}
	for name, addr := range cases {
		if _, _, err := Decode(addr); err != ErrInvalid {
			t.Errorf("%s: Decode(%q) = %v, want ErrInvalid", name, addr, err)
		}
		if _, err := Parse(addr, HRPMainnet); err != ErrInvalid {
			t.Errorf("%s: Parse(%q) = %v, want ErrInvalid", name, addr, err)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	lock := Lock{Format: 0, Scheme: 1}
	for i := range lock.Commitment {
		lock.Commitment[i] = byte(i*7 + 3)
	}
	for _, hrp := range []string{HRPMainnet, HRPTestnet, HRPRegtest} {
		addr := Encode(hrp, lock)
		if !strings.HasPrefix(addr, hrp+"1qp") {
			t.Errorf("Encode(%q) = %q, want prefix %q", hrp, addr, hrp+"1qp")
		}
		got, decoded, err := Decode(addr)
		if err != nil || got != hrp || decoded != lock {
			t.Errorf("Decode(%q) = %q, %+v, %v", addr, got, decoded, err)
		}
	}
}
