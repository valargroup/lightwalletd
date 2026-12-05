// Copyright (c) 2019-present The Zcash developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or https://www.opensource.org/licenses/mit-license.php .

package parser

import (
	"errors"
	"fmt"

	"github.com/zcash/lightwalletd/hash32"
	"github.com/zcash/lightwalletd/parser/internal/bytestring"
	"github.com/zcash/lightwalletd/walletrpc"
)

// This file parses the ZIP 248 version 7 transaction format.
//
// A v7 transaction is a header followed by three maps keyed by bundle type:
// mValuePoolDeltas, mEffectBundles and mAuthBundles. Each bundle payload is
// length-prefixed, so a parser can skip a bundle it does not know. This parser
// decodes the effecting data of the bundles that compact blocks carry, and
// skips every authorizing payload and every unknown bundle. Compact blocks
// carry no post-quantum (PQ) data: the parser decodes the PQ inputs and
// outputs of the transparent bundle only to check their encoding.
//
// The layout implemented here is "zip248-pre765": nLockTime and nExpiryHeight
// follow nConsensusBranchId in the header, as in Common at 2c4b4f6b
// (crates/zcash_primitives/src/transaction/v7/envelope.rs). Common PR #765
// proposes moving nLockTime into the transparent bundle; this parser does not
// implement that layout. The PQ inputs and outputs are lists at the end of the
// transparent bundle's effecting data, as Common PR #774 (2c4b4f6b) encodes
// them.

// ZIP248_TX_VERSION is the v7 transaction version of ZIP 248.
const ZIP248_TX_VERSION uint32 = 7

// ZIP248_LOCAL_VERSION_GROUP_ID is the placeholder v7 version group ID that
// Common uses for local networks that activate NU7.1 (zcash_protocol
// V7_VERSION_GROUP_ID at 2c4b4f6b). ZIP 248 has not assigned a value yet, so
// this changes when the deployment ZIP assigns one.
const ZIP248_LOCAL_VERSION_GROUP_ID uint32 = 0xFFFFFFF7

// ZIP 248 bundle types, all in the ZIP 248 registry. Before Common PR #774,
// type 7 carried the PQ transparent inputs and outputs. It is unregistered
// now, and the parser skips it like any other unknown type.
const (
	bundleTypeTransparent = 0
	bundleTypeCoinbase    = 1
	bundleTypeSapling     = 2
	bundleTypeOrchard     = 3
	bundleTypeIronwood    = 4
	bundleTypeFee         = 5
	bundleTypeNSM         = 6
)

// The smallest number of bytes each v7 element occupies on the wire. See
// bounds.go for how these bound counts before allocation.
const (
	minV7ValuePoolDeltaBytes = 10 // bundleType + bundleVariant + 8-byte value
	minV7BundleDataBytes     = 3  // bundleType + bundleVariant + payload length
	minV7TxInBytes           = 40 // 32-byte prevout hash + 4-byte index + 4-byte sequence
	pqTxOutBytes             = 42 // 8-byte value + format + scheme + 32-byte commitment
)

// bundleID is a ZIP 248 (bundleType, bundleVariant) pair.
type bundleID struct {
	bundleType int
	variant    int
}

// bundleData is an entry of mEffectBundles or mAuthBundles.
type bundleData struct {
	id   bundleID
	data []byte
}

// pqTxOut is a PQ output of the transparent bundle. It is not a script: it is
// a value, an output format, a signature scheme within that format, and a
// commitment to the script that a spend must reveal.
type pqTxOut struct {
	Value      uint64
	Format     uint8
	Scheme     uint8
	Commitment []byte // 32 bytes
}

func (o *pqTxOut) ParseFromSlice(data []byte) ([]byte, error) {
	s := bytestring.String(data)
	if !s.ReadUint64(&o.Value) {
		return nil, errors.New("could not read PQ output value")
	}
	if !s.ReadByte(&o.Format) {
		return nil, errors.New("could not read PQ output format")
	}
	if !s.ReadByte(&o.Scheme) {
		return nil, errors.New("could not read PQ output scheme")
	}
	if !s.ReadBytes(&o.Commitment, 32) {
		return nil, errors.New("could not read PQ output commitment")
	}
	return []byte(s), nil
}

// ToCompact converts the PQ output at outpoint index `index` to compact form.
func (o *pqTxOut) ToCompact(index uint32) *walletrpc.CompactPqTxOut {
	return &walletrpc.CompactPqTxOut{
		Index:      index,
		Value:      o.Value,
		Format:     uint32(o.Format),
		Scheme:     uint32(o.Scheme),
		Commitment: o.Commitment,
	}
}

func (tx *Transaction) isZip248V7() bool {
	return tx.fOverwintered &&
		tx.nVersionGroupID == ZIP248_LOCAL_VERSION_GROUP_ID &&
		tx.version == ZIP248_TX_VERSION
}

func readBundleID(s *bytestring.String, id *bundleID) bool {
	return s.ReadCompactSize(&id.bundleType) && s.ReadCompactSize(&id.variant)
}

// readBundleMap reads mEffectBundles or mAuthBundles, named by label, and
// checks that its bundle types strictly increase.
func readBundleMap(s *bytestring.String, label string) ([]bundleData, error) {
	var count int
	if !s.ReadCompactSize(&count) {
		return nil, fmt.Errorf("could not read %s count", label)
	}
	if err := rejectCountExceedingRemaining(label, count, len(*s), minV7BundleDataBytes); err != nil {
		return nil, err
	}
	entries := make([]bundleData, count)
	for i := range entries {
		e := &entries[i]
		if !readBundleID(s, &e.id) {
			return nil, fmt.Errorf("could not read %s bundle identifier", label)
		}
		if i > 0 && e.id.bundleType <= entries[i-1].id.bundleType {
			return nil, fmt.Errorf("%s bundle type %d is not in strictly increasing order", label, e.id.bundleType)
		}
		if !s.ReadCompactLengthPrefixed((*bytestring.String)(&e.data)) {
			return nil, fmt.Errorf("could not read %s payload of bundle type %d", label, e.id.bundleType)
		}
	}
	return entries, nil
}

// readValuePoolDeltas reads mValuePoolDeltas and returns the bundle identifier
// of each entry. The values themselves are not needed for compact blocks.
func readValuePoolDeltas(s *bytestring.String) ([]bundleID, error) {
	var count int
	if !s.ReadCompactSize(&count) {
		return nil, errors.New("could not read mValuePoolDeltas count")
	}
	if err := rejectCountExceedingRemaining("mValuePoolDeltas", count, len(*s), minV7ValuePoolDeltaBytes); err != nil {
		return nil, err
	}
	ids := make([]bundleID, count)
	for i := range ids {
		if !readBundleID(s, &ids[i]) {
			return nil, errors.New("could not read mValuePoolDeltas bundle identifier")
		}
		if i > 0 && ids[i].bundleType <= ids[i-1].bundleType {
			return nil, fmt.Errorf("mValuePoolDeltas bundle type %d is not in strictly increasing order", ids[i].bundleType)
		}
		var value int64
		if !s.ReadInt64(&value) {
			return nil, errors.New("could not read mValuePoolDeltas value")
		}
		if value == 0 {
			return nil, fmt.Errorf("mValuePoolDeltas has a zero value for bundle type %d", ids[i].bundleType)
		}
	}
	return ids, nil
}

// checkV7Maps checks the ZIP 248 parsing rules that relate the three maps: one
// variant per bundle type across all maps, and an effecting entry for every
// authorizing entry.
func checkV7Maps(deltas []bundleID, effects, auths []bundleData) error {
	variants := make(map[int]int)
	check := func(id bundleID) error {
		if v, ok := variants[id.bundleType]; ok && v != id.variant {
			return fmt.Errorf("bundle type %d uses variants %d and %d", id.bundleType, v, id.variant)
		}
		variants[id.bundleType] = id.variant
		return nil
	}
	for _, id := range deltas {
		if err := check(id); err != nil {
			return err
		}
	}
	effectTypes := make(map[int]bool, len(effects))
	for _, e := range effects {
		if err := check(e.id); err != nil {
			return err
		}
		effectTypes[e.id.bundleType] = true
	}
	for _, a := range auths {
		if err := check(a.id); err != nil {
			return err
		}
		if !effectTypes[a.id.bundleType] {
			return fmt.Errorf("authorizing bundle type %d has no effecting bundle", a.id.bundleType)
		}
	}
	return nil
}

// parseV7 parses version 7 transaction data after the nVersionGroupId field.
func (tx *Transaction) parseV7(data []byte) ([]byte, error) {
	s := bytestring.String(data)
	if !s.ReadUint32(&tx.consensusBranchID) {
		return nil, errors.New("could not read nConsensusBranchId")
	}
	if tx.nVersionGroupID != ZIP248_LOCAL_VERSION_GROUP_ID {
		// This shouldn't be possible
		return nil, fmt.Errorf("version group ID 0x%08X must be 0x%08X",
			tx.nVersionGroupID, ZIP248_LOCAL_VERSION_GROUP_ID)
	}
	if !s.Skip(4) {
		return nil, errors.New("could not skip nLockTime")
	}
	if !s.Skip(4) {
		return nil, errors.New("could not skip nExpiryHeight")
	}
	deltas, err := readValuePoolDeltas(&s)
	if err != nil {
		return nil, err
	}
	effects, err := readBundleMap(&s, "mEffectBundles")
	if err != nil {
		return nil, err
	}
	auths, err := readBundleMap(&s, "mAuthBundles")
	if err != nil {
		return nil, err
	}
	if err := checkV7Maps(deltas, effects, auths); err != nil {
		return nil, err
	}
	// Authorizing data holds signatures, proofs and scripts, which compact
	// blocks do not carry, so every mAuthBundles payload stays opaque.
	for _, e := range effects {
		if err := tx.parseV7EffectBundle(e); err != nil {
			return nil, err
		}
	}
	return []byte(s), nil
}

// parseV7EffectBundle decodes one mEffectBundles entry. It skips a bundle
// type it does not know, which ZIP 248 allows a parser to do, since the
// payload is length-prefixed. A known bundle type with a variant other than 0
// is an error: its encoding is unknown, and skipping it would drop data that
// wallets need.
func (tx *Transaction) parseV7EffectBundle(e bundleData) error {
	var decode func(*bytestring.String) error
	var name string
	switch e.id.bundleType {
	case bundleTypeTransparent:
		name, decode = "transparent", tx.parseV7Transparent
	case bundleTypeCoinbase:
		name, decode = "coinbase", tx.parseV7Coinbase
	case bundleTypeSapling:
		name, decode = "Sapling", tx.parseV7Sapling
	case bundleTypeOrchard:
		name = "Orchard"
		decode = func(s *bytestring.String) (err error) {
			tx.orchardActions, err = parseV7OrchardActionShape(s, name)
			return err
		}
	case bundleTypeIronwood:
		name = "Ironwood"
		decode = func(s *bytestring.String) (err error) {
			tx.ironwoodActions, err = parseV7OrchardActionShape(s, name)
			return err
		}
	default:
		// An unregistered bundle type, or a registered one that has no
		// effecting data (fee, NSM) and that a valid transaction never
		// carries here. Either way it is opaque. Type 7 is unregistered: the
		// node rejects a transaction that carries it, as it rejects every
		// unregistered type, so it never serves one.
		return nil
	}
	if e.id.variant != 0 {
		return fmt.Errorf("%s bundle variant %d is not supported", name, e.id.variant)
	}
	s := bytestring.String(e.data)
	if err := decode(&s); err != nil {
		return fmt.Errorf("error parsing v7 %s bundle: %w", name, err)
	}
	if !s.Empty() {
		return fmt.Errorf("trailing bytes in v7 %s bundle", name)
	}
	return nil
}

// parseV7Inputs reads a compactSize count of inputs, each a previous output
// and a sequence number, as the v7 transparent bundle encodes its legacy and
// its PQ inputs.
func parseV7Inputs(s *bytestring.String, label string) ([]txIn, error) {
	var count int
	if !s.ReadCompactSize(&count) {
		return nil, fmt.Errorf("could not read %s", label)
	}
	if err := rejectCountExceedingRemaining(label, count, len(*s), minV7TxInBytes); err != nil {
		return nil, err
	}
	inputs := make([]txIn, count)
	for i := range inputs {
		in := &inputs[i]
		var hash []byte
		if !s.ReadBytes(&hash, 32) {
			return nil, errors.New("could not read prevout hash")
		}
		in.PrevTxHash = hash32.FromSlice(hash)
		if !s.ReadUint32(&in.PrevTxOutIndex) {
			return nil, errors.New("could not read prevout index")
		}
		if !s.Skip(4) {
			return nil, errors.New("could not skip nSequence")
		}
	}
	return inputs, nil
}

// parseV7Transparent decodes the effecting data of the transparent bundle:
// the legacy inputs and outputs, then the PQ inputs and outputs. The input
// scripts, legacy and PQ, are in the authorizing data, which is not decoded.
func (tx *Transaction) parseV7Transparent(s *bytestring.String) error {
	var err error
	tx.transparentInputs, err = parseV7Inputs(s, "tx_in_count")
	if err != nil {
		return err
	}
	var count int
	if !s.ReadCompactSize(&count) {
		return errors.New("could not read tx_out_count")
	}
	if err := rejectCountExceedingRemaining("tx_out_count", count, len(*s), minTxOutWireBytes); err != nil {
		return err
	}
	tx.transparentOutputs = make([]txOut, count)
	for i := range tx.transparentOutputs {
		rest, err := tx.transparentOutputs[i].ParseFromSlice([]byte(*s))
		if err != nil {
			return fmt.Errorf("error parsing transparent output: %w", err)
		}
		*s = rest
	}
	if err := tx.parseV7PQLists(s); err != nil {
		return err
	}
	if len(tx.transparentInputs) == 0 && len(tx.transparentOutputs) == 0 &&
		len(tx.pqInputs) == 0 && len(tx.pqOutputs) == 0 {
		return errors.New("an empty v7 transparent bundle must be omitted")
	}
	return nil
}

// parseV7PQLists decodes the PQ inputs and outputs at the end of the
// transparent bundle's effecting data: inputs as the legacy inputs, then
// 42-byte outputs. Every v7 transparent bundle has both counts, so a bundle
// without PQ inputs or outputs ends with two zero bytes. The node validates
// the format and scheme bytes, so the parser does not check them. Compact
// transactions omit the PQ inputs and outputs.
func (tx *Transaction) parseV7PQLists(s *bytestring.String) error {
	var err error
	tx.pqInputs, err = parseV7Inputs(s, "nPqInputs")
	if err != nil {
		return err
	}
	var count int
	if !s.ReadCompactSize(&count) {
		return errors.New("could not read nPqOutputs")
	}
	if err := rejectCountExceedingRemaining("nPqOutputs", count, len(*s), pqTxOutBytes); err != nil {
		return err
	}
	tx.pqOutputs = make([]pqTxOut, count)
	for i := range tx.pqOutputs {
		rest, err := tx.pqOutputs[i].ParseFromSlice([]byte(*s))
		if err != nil {
			return fmt.Errorf("error parsing PQ output: %w", err)
		}
		*s = rest
	}
	return nil
}

// parseV7Coinbase decodes the coinbase bundle and keeps its block height.
func (tx *Transaction) parseV7Coinbase(s *bytestring.String) error {
	var height uint32
	if !s.ReadUint32(&height) {
		return errors.New("could not read blockHeight")
	}
	if !s.Skip(8) {
		return errors.New("could not skip blockSubsidy")
	}
	if !s.Skip(8) {
		return errors.New("could not skip lockboxValue")
	}
	if !s.SkipCompactLengthPrefixed() {
		return errors.New("could not skip coinbaseData")
	}
	var signalCount int
	if !s.ReadCompactSize(&signalCount) {
		return errors.New("could not read the miner signal count")
	}
	if !s.Skip(2 * signalCount) {
		return errors.New("could not skip the miner signals")
	}
	if signalCount > 0 && !s.Skip(16) {
		return errors.New("could not skip pollDigest")
	}
	tx.hasCoinbaseBundle = true
	tx.coinbaseHeight = height
	return nil
}

// parseV7Sapling decodes the effecting data of the Sapling bundle: Spend
// descriptions without anchors, proofs or signatures, and Output descriptions
// without proofs. Each element has its v5 encoding.
func (tx *Transaction) parseV7Sapling(s *bytestring.String) error {
	var spendCount, outputCount int
	if !s.ReadCompactSize(&spendCount) {
		return errors.New("could not read nSpendsSapling")
	}
	if err := rejectCountExceedingRemaining("nSpendsSapling", spendCount, len(*s), minSaplingV5SpendBytes); err != nil {
		return err
	}
	tx.shieldedSpends = make([]spend, spendCount)
	for i := range tx.shieldedSpends {
		rest, err := tx.shieldedSpends[i].ParseFromSlice([]byte(*s), tx.version)
		if err != nil {
			return fmt.Errorf("error parsing shielded Spend: %w", err)
		}
		*s = rest
	}
	if !s.ReadCompactSize(&outputCount) {
		return errors.New("could not read nOutputsSapling")
	}
	if err := rejectCountExceedingRemaining("nOutputsSapling", outputCount, len(*s), minSaplingV5OutputBytes); err != nil {
		return err
	}
	tx.shieldedOutputs = make([]output, outputCount)
	for i := range tx.shieldedOutputs {
		rest, err := tx.shieldedOutputs[i].ParseFromSlice([]byte(*s), tx.version)
		if err != nil {
			return fmt.Errorf("error parsing shielded Output: %w", err)
		}
		*s = rest
	}
	if spendCount+outputCount == 0 {
		return errors.New("an empty v7 Sapling bundle must be omitted")
	}
	return nil
}

// parseV7OrchardActionShape decodes the effecting data of the Orchard or
// Ironwood bundle: a non-empty vector of Actions without authorization, then
// the flags byte. pool names the bundle in error messages.
func parseV7OrchardActionShape(s *bytestring.String, pool string) ([]action, error) {
	var count int
	if !s.ReadCompactSize(&count) {
		return nil, fmt.Errorf("could not read nActions%s", pool)
	}
	if err := rejectCountExceedingRemaining("nActions"+pool, count, len(*s), minOrchardActionBytes); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("an empty v7 %s bundle must be omitted", pool)
	}
	actions := make([]action, count)
	for i := range actions {
		rest, err := actions[i].ParseFromSlice([]byte(*s))
		if err != nil {
			return nil, fmt.Errorf("error parsing %s action: %w", pool, err)
		}
		*s = rest
	}
	if !s.Skip(1) {
		return nil, fmt.Errorf("could not skip flags%s", pool)
	}
	return actions, nil
}
