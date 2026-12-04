// Copyright (c) 2026 The Zcash developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or https://www.opensource.org/licenses/mit-license.php .

// Package pqaddress encodes and decodes standalone post-quantum (PQ)
// transparent addresses.
//
// This encoding is provisional. It matches Zakura's
// zakura_chain::transparent::PqAddress and ztreamer's parse_pq_bech32m
// (zcashlabs/ztreamer#402). A PQ address is a Bech32m string (BIP 350). Its
// human-readable part (HRP) names the network: "tpq" (Mainnet), "tpqtest"
// (Testnet and other test networks) or "tpqregtest" (Regtest). Its data part
// is the format as one 5-bit word, the scheme as one 5-bit word, and the
// 32-byte commitment regrouped into 52 5-bit words with 4 zero padding bits.
// The 6-character checksum follows, so the string has 60 characters after
// the separator "1".
package pqaddress

import (
	"errors"
	"fmt"
	"strings"
)

// The human-readable parts of PQ addresses.
const (
	HRPMainnet = "tpq"
	HRPTestnet = "tpqtest"
	HRPRegtest = "tpqregtest"
)

const (
	charset        = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	bech32mConst   = 0x2bc830a3
	checksumLen    = 6
	maxLen         = 90 // BIP 350 limit
	commitmentLen  = 32
	commitmentWord = 52 // ceil(32 * 8 / 5)
	dataLen        = 2 + commitmentWord + checksumLen
)

// Lock is what a PQ output is locked to: a parameter set (format, scheme) and
// a 32-byte commitment to its spending script.
type Lock struct {
	Format     uint8
	Scheme     uint8
	Commitment [commitmentLen]byte
}

// Defined reports whether (Format, Scheme) names a parameter set. Format 0
// defines only scheme 1 (Bonsai).
func (l Lock) Defined() bool {
	return l.Format == 0 && l.Scheme == 1
}

// ErrInvalid is the error for a string that is not a valid PQ address.
var ErrInvalid = errors.New("not a valid PQ address")

// WrongNetworkError is the error for a valid PQ address of another network.
type WrongNetworkError struct {
	HRP  string // the address's human-readable part
	Want string // the served network's human-readable part
}

func (e *WrongNetworkError) Error() string {
	return fmt.Sprintf("PQ address prefix %q is not valid for this network (want %q)", e.HRP, e.Want)
}

// HRPForChain returns the human-readable part of PQ addresses on the chain
// that getblockchaininfo names: "main" or "regtest", or any other test chain.
func HRPForChain(chain string) string {
	switch chain {
	case "main":
		return HRPMainnet
	case "regtest":
		return HRPRegtest
	}
	return HRPTestnet
}

// Decode parses s as a PQ address for any network. It returns the address's
// lowercase human-readable part and its lock. The string must be all
// lowercase or all uppercase. Any other string, including one with a plain
// Bech32 checksum, non-zero padding bits or an undefined (format, scheme)
// pair, gets ErrInvalid.
func Decode(s string) (string, Lock, error) {
	if len(s) > maxLen {
		return "", Lock{}, ErrInvalid
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return "", Lock{}, ErrInvalid
		}
	}
	lower := strings.ToLower(s)
	if lower != s && strings.ToUpper(s) != s {
		return "", Lock{}, ErrInvalid // mixed case
	}
	sep := strings.LastIndexByte(lower, '1')
	if sep < 0 {
		return "", Lock{}, ErrInvalid
	}
	hrp, data := lower[:sep], lower[sep+1:]
	if hrp != HRPMainnet && hrp != HRPTestnet && hrp != HRPRegtest {
		return "", Lock{}, ErrInvalid
	}
	if len(data) != dataLen {
		return "", Lock{}, ErrInvalid
	}
	words := make([]byte, dataLen)
	for i := 0; i < dataLen; i++ {
		w := strings.IndexByte(charset, data[i])
		if w < 0 {
			return "", Lock{}, ErrInvalid
		}
		words[i] = byte(w)
	}
	if polymod(append(hrpExpand(hrp), words...)) != bech32mConst {
		return "", Lock{}, ErrInvalid
	}
	lock := Lock{Format: words[0], Scheme: words[1]}
	if !lock.Defined() {
		return "", Lock{}, ErrInvalid
	}
	// Regroup 52 5-bit words into 32 bytes; the 4 leftover bits must be zero.
	var acc, bits uint32
	n := 0
	for _, w := range words[2 : 2+commitmentWord] {
		acc = acc<<5 | uint32(w)
		bits += 5
		if bits >= 8 {
			bits -= 8
			lock.Commitment[n] = byte(acc >> bits)
			n++
		}
	}
	if acc&(1<<bits-1) != 0 {
		return "", Lock{}, ErrInvalid
	}
	return hrp, lock, nil
}

// Parse decodes s as a PQ address for the network whose human-readable part
// is hrp. A valid address of another network gets a *WrongNetworkError.
func Parse(s, hrp string) (Lock, error) {
	got, lock, err := Decode(s)
	if err != nil {
		return Lock{}, err
	}
	if got != hrp {
		return Lock{}, &WrongNetworkError{HRP: got, Want: hrp}
	}
	return lock, nil
}

// Encode returns the lowercase PQ address of lock under the human-readable
// part hrp.
func Encode(hrp string, lock Lock) string {
	words := make([]byte, 0, dataLen)
	words = append(words, lock.Format, lock.Scheme)
	var acc, bits uint32
	for _, b := range lock.Commitment {
		acc = acc<<8 | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			words = append(words, byte(acc>>bits)&31)
		}
	}
	if bits > 0 {
		words = append(words, byte(acc<<(5-bits))&31)
	}
	chk := polymod(append(append(hrpExpand(hrp), words...), make([]byte, checksumLen)...)) ^ bech32mConst
	for i := 0; i < checksumLen; i++ {
		words = append(words, byte(chk>>(5*(checksumLen-1-i)))&31)
	}
	var sb strings.Builder
	sb.WriteString(hrp)
	sb.WriteByte('1')
	for _, w := range words {
		sb.WriteByte(charset[w])
	}
	return sb.String()
}

func polymod(values []byte) uint32 {
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i, g := range gen {
			if (top>>i)&1 != 0 {
				chk ^= g
			}
		}
	}
	return chk
}

func hrpExpand(hrp string) []byte {
	out := make([]byte, 0, 2*len(hrp)+1)
	for i := 0; i < len(hrp); i++ {
		out = append(out, hrp[i]>>5)
	}
	out = append(out, 0)
	for i := 0; i < len(hrp); i++ {
		out = append(out, hrp[i]&31)
	}
	return out
}
