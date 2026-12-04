#!/usr/bin/env python3
"""Regenerate testdata/tx_v7.json from Common's fixed v7 vectors.

Usage: scripts/gen-tx-v7-vectors.py <common-clone> <commit> > testdata/tx_v7.json

The vectors in testdata/tx_v7.json come from zakura-core/common 2c4b4f6b.

The script reads Common's vector files at <commit> with `git show`, so the
clone's working tree does not matter. It copies each transaction and txid from
the Rust source. It counts the inputs, outputs, spends and actions by decoding
the transaction bytes with the decoder below, which is independent of the Go
parser, and fails if a payload is not consumed exactly.
"""
import json
import re
import subprocess
import sys

VEC = "crates/zcash_primitives/src/transaction/v7/tests/vectors.rs"
PQV = "crates/zcash_primitives/src/transaction/v7/tests/pq_vectors.rs"


def show(repo, commit, path):
    return subprocess.run(["git", "-C", repo, "show", f"{commit}:{path}"],
                          check=True, capture_output=True, text=True).stdout


def concat_hex(body):
    """Joins the string literals of a concat!(...) or a single literal."""
    return "".join(re.findall(r'"([0-9a-f]*)"', body))


class R:
    def __init__(self, b):
        self.b, self.i = b, 0

    def take(self, n):
        if self.i + n > len(self.b):
            raise ValueError("truncated")
        out = self.b[self.i:self.i + n]
        self.i += n
        return out

    def u32(self):
        return int.from_bytes(self.take(4), "little")

    def cs(self):
        f = self.take(1)[0]
        if f < 253:
            return f
        n = {253: 2, 254: 4, 255: 8}[f]
        return int.from_bytes(self.take(n), "little")

    def done(self):
        return self.i == len(self.b)


def bundle_map(r):
    out = []
    for _ in range(r.cs()):
        t, v = r.cs(), r.cs()
        out.append((t, v, r.take(r.cs())))
    return out


def decode(raw):
    r = R(raw)
    hdr = r.u32()
    assert hdr == 0x80000007, hex(hdr)
    assert r.u32() == 0xFFFFFFF7
    assert r.u32() == 0xFFFFFFFE  # nConsensusBranchId
    r.take(8)  # nLockTime, nExpiryHeight (zip248-pre765)
    deltas = []
    for _ in range(r.cs()):
        t, v = r.cs(), r.cs()
        r.take(8)
        deltas.append((t, v))
    effects, auths = bundle_map(r), bundle_map(r)
    assert r.done(), "trailing bytes"
    c = dict(txInCount=0, txOutCount=0, pqInCount=0, pqOutCount=0, saplingSpends=0,
             saplingOutputs=0, orchardActions=0, ironwoodActions=0, coinbaseHeight=0)
    for t, v, data in effects:
        assert v == 0
        p = R(data)
        if t == 0:
            c["txInCount"] = n = p.cs()
            p.take(40 * n)
            c["txOutCount"] = n = p.cs()
            for _ in range(n):
                p.take(8)
                p.take(p.cs())
            c["pqInCount"] = n = p.cs()
            p.take(40 * n)
            c["pqOutCount"] = n = p.cs()
            p.take(42 * n)
        elif t == 1:
            c["coinbaseHeight"] = p.u32()
            p.take(16)
            p.take(p.cs())
            n = p.cs()
            p.take(2 * n)
            if n:
                p.take(16)
        elif t == 2:
            c["saplingSpends"] = n = p.cs()
            p.take(96 * n)
            c["saplingOutputs"] = n = p.cs()
            p.take(756 * n)
        elif t in (3, 4):
            n = p.cs()
            p.take(820 * n + 1)
            c["orchardActions" if t == 3 else "ironwoodActions"] = n
        else:
            raise ValueError(f"unexpected bundle type {t}")
        assert p.done(), f"bundle type {t}: trailing bytes"
    return c, effects, auths


def main():
    repo, commit = sys.argv[1], sys.argv[2]
    full = subprocess.run(["git", "-C", repo, "rev-parse", commit], check=True,
                          capture_output=True, text=True).stdout.strip()

    typed = []
    src = show(repo, commit, VEC)
    for m in re.finditer(r'TestVector \{\s*bundles: "([^"]*)",\s*tx: (concat!\((?:.|\n)*?\)|"[0-9a-f]*"),(?:.|\n)*?txid: "([0-9a-f]{64})"', src):
        bundles, tx, txid = m.group(1), concat_hex(m.group(2)), m.group(3)
        c, _, _ = decode(bytes.fromhex(tx))
        assert c["pqInCount"] == c["pqOutCount"] == 0
        typed.append(dict(bundles=bundles, txid=txid,
                          **{k: c[k] for k in ("txInCount", "txOutCount", "saplingSpends",
                                               "saplingOutputs", "orchardActions",
                                               "ironwoodActions", "coinbaseHeight")},
                          tx=tx))
    assert len(typed) == 5, len(typed)

    src = show(repo, commit, PQV)

    def const(name):
        m = re.search(rf'const {name}: &str =\s*(concat!\((?:.|\n)*?\)|"[0-9a-f]*");', src)
        assert m, name
        return concat_hex(m.group(1))

    pq = []
    for name, prefix in [("legacy-only", "LEGACY"), ("mixed", "MIXED"),
                         ("PQ-only", "PQ_ONLY"), ("PQ-outputs", "PQ_OUTPUTS")]:
        tx = const(f"{prefix}_TX")
        c, effects, _ = decode(bytes.fromhex(tx))
        assert [e[0] for e in effects] == [0]
        pq.append(dict(name=name, txid=const(f"{prefix}_TXID"),
                       **{k: c[k] for k in ("txInCount", "txOutCount", "pqInCount", "pqOutCount")},
                       tx=tx))

    out = {
        "source": (
            f"zakura-core/common {full} (PR #774), "
            "crates/zcash_primitives/src/transaction/v7/tests/{vectors.rs,pq_vectors.rs}. "
            "Layout zip248-pre765, version group ID 0xFFFFFFF7, PQ inputs and outputs "
            "in the transparent bundle (type 0). \"typed\" holds the five TEST_VECTORS of "
            "vectors.rs. \"pq\" holds the LEGACY, MIXED, PQ_ONLY and PQ_OUTPUTS vectors of "
            "pq_vectors.rs, and \"bundle7\" holds BUNDLE_7_TX, the mixed transaction in the "
            "framing before #774, with its PQ lists in bundle type 7. Each tx and txid is "
            "copied from the Rust source. Txids are in internal (protocol) byte order. The "
            "counts were read from each transaction's bytes by a decoder independent of the "
            "Go parser, not from the Rust source. Generated by scripts/gen-tx-v7-vectors.py."
        ),
        "typed": typed,
        "pq": pq,
        "bundle7": {"tx": const("BUNDLE_7_TX")},
    }
    json.dump(out, sys.stdout, indent=1)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
