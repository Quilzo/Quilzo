#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
"""Check a Quilzo proof bundle without Quilzo.

    python3 verify.py BUNDLE.json --keys head.pub.json

A bundle is records from a Quilzo store's audit log, each with its proof of
inclusion, and a head they are proved against, signed with Ed25519 and
ML-DSA-65. This checks, with Python's standard library and the openssl
command line and nothing of Quilzo:

  * that every record hashes to what the bundle says it does,
  * that every record is in the tree under the head (RFC 9162 inclusion),
  * that every record is about the bundle's subject,
  * that both signatures over the head verify against the keys given.

Without --keys it checks against the keys the file brings, which proves
only that the file agrees with itself, and it says so.

ML-DSA needs openssl 3.5 or later. With an older one the check fails and
says why, unless --ed25519-only is given, which checks the rest and reports
that the post-quantum half was not checked.

Exit status: 0 verified, 1 not verified, 2 misused or unreadable.
It reads the bundle and the keys and writes nothing.
"""

import argparse
import base64
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile

FORMAT = "quilzo-proof/1"
LEGACY_RUN = "quilzo-agent-receipt/1"
LEGACY_APP = "quilzo-app-receipt/1"
LEGACY_MEMORY = "quilzo-memory-receipt/1"
HEAD_CONTEXT = "quilzo/audit-head/v1"
LEAF_DOMAIN = b"quilzo.audit.leaf.v1\n"

# The fields of an audit record, in the order Quilzo hashes them.
EVENT_FIELDS = ["seq", "at", "prev", "hash", "action", "resource", "source",
                "outcome", "principal", "kind", "verified", "detail", "model"]

# Acts that were recorded under another name before it was corrected
# (internal/audit/names.go), as far as a bundle's rules need them.
RENAMED = {"memory.deleteed": "memory.deleted"}

RUN_ACTIONS = {"agent.action", "agent.run", "agent.program", "agent.egress"}
MEMORY_ACTIONS = {"memory.forgotten", "memory.deleted", "memory.edited"}
KINDS = ["run", "app", "memory", "publish", "install", "approval", "decision"]


# --- reading a file strictly, by Quilzo's rules ------------------------------
#
# Quilzo reads a bundle with Go's decoder, which matches a key to a field
# without regard to case, takes the last of two keys that are the same, and
# reads bytes that are not UTF-8 as U+FFFD. Python's does none of those, so
# a file leaning on any of them would be one record to Quilzo and another
# here. Both refuse such a file instead (internal/proof/strict.go), and here
# every value is then held to the type Quilzo reads it as, a null being that
# type's zero, as it is in Go.

MAX_DEPTH = 32
MAX_NUMBER = 32

# Every key a bundle, a receipt made before bundles, a record, a head or a
# key file has.
NAMES = [
    "format", "subject", "made", "entries", "head", "keys",
    "run", "agent", "connection", "app", "person",
    "kind", "id", "label",
    "entry", "index", "proof",
    "seq", "at", "prev", "hash", "action", "resource", "source", "outcome",
    "principal", "verified", "detail", "model",
    "size", "root", "ed25519", "mldsa", "key_id", "algorithms",
    "note",
]


class _Pairs(list):
    """An object's keys and values, in order, before they are checked."""


def _number(text, read):
    if len(text) > MAX_NUMBER:
        raise ValueError("a number is %d characters long" % len(text))
    return read(text)


def _constant(name):
    raise ValueError("it holds %s, which is not JSON" % name)


def go_fold(s):
    """A key as Go's decoder compares it with a field's name: ASCII letters
    without case, and the two characters outside ASCII that fold into it
    (U+212A KELVIN SIGN and U+017F LONG S); nothing else outside ASCII
    folds to anything a name is spelt with."""
    return "".join("k" if ch == "\u212a" else "s" if ch == "\u017f" else ch.lower() if ch < "\x80" else ch
                   for ch in s)


def _strict(v, depth=0, detail=False):
    if isinstance(v, _Pairs):
        depth += 1
        if depth > MAX_DEPTH:
            raise ValueError("it nests deeper than %d" % MAX_DEPTH)
        out = {}
        for k, x in v:
            k = fix_surrogates(k)
            if k in out:
                raise ValueError("an object holds the key %r twice" % k)
            if not detail:
                f = go_fold(k)
                for n in NAMES:
                    if k != n and f == n:
                        raise ValueError("an object holds the key %r, which is not %r and would be read as it" % (k, n))
            out[k] = _strict(x, depth, k == "detail")
        return out
    if isinstance(v, list):
        depth += 1
        if depth > MAX_DEPTH:
            raise ValueError("it nests deeper than %d" % MAX_DEPTH)
        return [_strict(x, depth) for x in v]
    if isinstance(v, str):
        return fix_surrogates(v)
    return v


def load_strict(data):
    """The JSON in data, as Quilzo reads it, or ValueError."""
    try:
        text = data.decode("utf-8")
    except UnicodeDecodeError:
        raise ValueError("it is not UTF-8")
    try:
        raw = json.loads(text, object_pairs_hook=_Pairs, parse_constant=_constant,
                         parse_int=lambda t: _number(t, int), parse_float=lambda t: _number(t, float))
    except RecursionError:
        raise ValueError("it nests deeper than %d" % MAX_DEPTH)
    return _strict(raw)


def _str(v, what):
    if v is None:
        return ""
    if not isinstance(v, str):
        raise ValueError("%s is not a string" % what)
    return v


def _int(v, what):
    if v is None:
        return 0
    if isinstance(v, bool) or not isinstance(v, int) or not -(1 << 63) <= v < (1 << 63):
        raise ValueError("%s is not a whole number" % what)
    return v


def _bool(v, what):
    if v is None:
        return False
    if not isinstance(v, bool):
        raise ValueError("%s is not true or false" % what)
    return v


def _obj(v, what):
    if v is None:
        return {}
    if not isinstance(v, dict):
        raise ValueError("%s is not an object" % what)
    return v


def _list(v, what):
    if v is None:
        return []
    if not isinstance(v, list):
        raise ValueError("%s is not a list" % what)
    return v


def _strs(v, what):
    return [_str(x, what) for x in _list(v, what)]


def _shape(v, fields, what):
    o = _obj(v, what)
    return {name: read(o.get(name), "%s's %s" % (what, name)) for name, read in fields.items()}


def _detail(v, what):
    if v is None:
        return None
    return {k: _str(x, what) for k, x in _obj(v, what).items()}


EVENT = {"seq": _int, "at": _str, "prev": _str, "hash": _str, "action": _str, "resource": _str,
         "source": _str, "outcome": _str, "principal": _str, "kind": _str, "verified": _bool,
         "detail": _detail, "model": _str}
HEAD = {"size": _int, "root": _str, "at": _str, "ed25519": _str, "mldsa": _str, "key_id": _str,
        "algorithms": _strs}
KEYS = {"key_id": _str, "ed25519": _str, "mldsa": _str, "note": _str}


def _entry(v, what):
    return _shape(v, {"entry": lambda x, w: _shape(x, EVENT, w), "index": _int, "proof": _strs}, what)


def shape_keys(v):
    return _shape(v, KEYS, "the key file")


def shape_bundle(v):
    """A bundle, or a receipt made before bundles, with every field it has
    held to the type Quilzo reads it as."""
    fmt = _str(_obj(v, "the file").get("format"), "the format")
    common = {"format": _str, "made": _str,
              "entries": lambda x, w: [_entry(e, "a record") for e in _list(x, w)],
              "head": lambda x, w: _shape(x, HEAD, w), "keys": lambda x, w: _shape(x, KEYS, w)}
    if fmt == FORMAT:
        common["subject"] = lambda x, w: _shape(x, {"kind": _str, "id": _str, "label": _str}, w)
    elif fmt in (LEGACY_RUN, LEGACY_APP, LEGACY_MEMORY):
        for name in ("run", "agent", "connection", "app", "subject", "person"):
            common[name] = _str
    else:
        raise ValueError("this is a %r file, not a proof bundle (%s)" % (fmt, FORMAT))
    return _shape(v, common, "the file")


def go_b64(s):
    """Base64 as Go's base64.StdEncoding reads it: padded, the standard
    alphabet, and carriage returns and newlines skipped wherever they are."""
    return base64.b64decode(s.replace("\r", "").replace("\n", ""), validate=True)


def go_hex(s):
    """Hexadecimal as Go's hex.DecodeString reads it: pairs of digits in
    either case, and nothing between them."""
    if not re.fullmatch(r"(?:[0-9a-fA-F]{2})*", s):
        raise ValueError("%r is not hexadecimal" % s)
    return bytes.fromhex(s)


# --- the record's hash, as Go's encoding/json writes it ---------------------

def go_string(s):
    """A string as Go's json.Marshal writes it: HTML characters and the two
    line separators escaped, \\b \\f \\n \\r \\t short, other controls as
    \\u00xx, a lone surrogate as U+FFFD, everything else as UTF-8."""
    out = ['"']
    for ch in s:
        c = ord(ch)
        if ch == '"':
            out.append('\\"')
        elif ch == "\\":
            out.append("\\\\")
        elif ch == "\b":
            out.append("\\b")
        elif ch == "\f":
            out.append("\\f")
        elif ch == "\n":
            out.append("\\n")
        elif ch == "\r":
            out.append("\\r")
        elif ch == "\t":
            out.append("\\t")
        elif c < 0x20 or ch in "<>&" or c in (0x2028, 0x2029):
            out.append("\\u%04x" % c)
        elif 0xD800 <= c <= 0xDFFF:
            out.append("�")
        else:
            out.append(ch)
    out.append('"')
    return "".join(out)


def go_value(v):
    if isinstance(v, bool):
        return "true" if v else "false"
    if isinstance(v, int):
        return str(v)
    if isinstance(v, str):
        return go_string(v)
    raise ValueError("a record holds a value Quilzo does not write: %r" % (v,))


def event_content(e):
    """The bytes a record's hash covers: the record with its hash empty."""
    parts = []
    for name in EVENT_FIELDS:
        if name == "hash":
            v = ""
        elif name == "detail":
            d = e.get("detail") or {}
            if not d:
                continue
            if not isinstance(d, dict) or not all(isinstance(k, str) and isinstance(x, str) for k, x in d.items()):
                raise ValueError("a record's detail is not a map of strings")
            # Go writes a map's keys in byte order of their UTF-8, which is
            # code point order; a lone surrogate sorts as the U+FFFD it is
            # written as.
            fixed = {fix_surrogates(k): fix_surrogates(x) for k, x in d.items()}
            items = sorted(fixed.items(), key=lambda kv: kv[0].encode("utf-8"))
            parts.append('"detail":{' + ",".join(go_string(k) + ":" + go_string(x) for k, x in items) + "}")
            continue
        elif name == "model":
            v = e.get("model", "")
            if v == "":
                continue
        elif name in ("seq",):
            v = e.get(name, 0)
            if not isinstance(v, int) or isinstance(v, bool):
                raise ValueError("a record's seq is not a number")
        elif name == "verified":
            v = e.get(name, False)
            if not isinstance(v, bool):
                raise ValueError("a record's verified is not true or false")
        else:
            v = e.get(name, "")
            if not isinstance(v, str):
                raise ValueError("a record's %s is not a string" % name)
        parts.append(go_string(name) + ":" + go_value(v))
    return ("{" + ",".join(parts) + "}").encode("utf-8")


def fix_surrogates(s):
    return "".join("�" if 0xD800 <= ord(ch) <= 0xDFFF else ch for ch in s)


def field(h, s):
    b = s.encode("utf-8")
    h.update(len(b).to_bytes(8, "big"))
    h.update(b)


def leaf_hash(e):
    want = hashlib.sha256(event_content(e)).hexdigest()
    h = hashlib.sha256()
    h.update(LEAF_DOMAIN)
    field(h, want)
    field(h, e.get("hash", ""))
    field(h, e.get("prev", ""))
    return h.digest()


# --- RFC 6962 / RFC 9162 Merkle inclusion -----------------------------------

def hash_leaf(b):
    return hashlib.sha256(b"\x00" + b).digest()


def hash_children(l, r):
    return hashlib.sha256(b"\x01" + l + r).digest()


def verify_inclusion(leaf, index, size, proof, root):
    """RFC 9162 section 2.1.3.2."""
    if index < 0 or size <= 0 or index >= size:
        return False
    fn, sn = index, size - 1
    r = leaf
    for p in proof:
        if sn == 0:
            return False
        if fn & 1 or fn == sn:
            r = hash_children(p, r)
            if not fn & 1:
                while True:
                    fn >>= 1
                    sn >>= 1
                    if fn & 1 or fn == 0:
                        break
        else:
            r = hash_children(r, p)
        fn >>= 1
        sn >>= 1
    return sn == 0 and r == root


# --- the head's signatures, through openssl ---------------------------------

def head_message(head):
    out = bytearray(HEAD_CONTEXT.encode() + b"\x00")
    for s in (str(head["size"]), head["root"], head["at"]):
        b = s.encode("utf-8")
        out += len(b).to_bytes(8, "big") + b
    return bytes(out)


def der_len(n):
    if n < 0x80:
        return bytes([n])
    b = n.to_bytes((n.bit_length() + 7) // 8, "big")
    return bytes([0x80 | len(b)]) + b


def spki(oid_der, key):
    alg = b"\x30" + der_len(len(oid_der)) + oid_der
    bits = b"\x03" + der_len(len(key) + 1) + b"\x00" + key
    body = alg + bits
    return b"\x30" + der_len(len(body)) + body


ED25519_OID = bytes.fromhex("06032b6570")
MLDSA65_OID = bytes.fromhex("0609608648016503040312")


def key_id(ed, ml):
    h = hashlib.sha256()
    h.update(HEAD_CONTEXT.encode())
    for k in (ed, ml):
        if k:
            h.update(len(k).to_bytes(8, "big"))
            h.update(k)
    return h.hexdigest()[:16]


def openssl_verify(pub_der, msg, sig, context=None):
    with tempfile.TemporaryDirectory() as d:
        paths = {}
        for name, data in (("pub.der", pub_der), ("msg", msg), ("sig", sig)):
            paths[name] = os.path.join(d, name)
            with open(paths[name], "wb") as f:
                f.write(data)
        cmd = ["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", paths["pub.der"], "-keyform", "DER",
               "-rawin", "-in", paths["msg"], "-sigfile", paths["sig"]]
        if context is not None:
            cmd += ["-pkeyopt", "context-string:" + context]
        p = subprocess.run(cmd, capture_output=True, text=True)
        return p.returncode == 0, (p.stdout + p.stderr).strip()


def openssl_has_mldsa():
    try:
        p = subprocess.run(["openssl", "list", "-signature-algorithms"], capture_output=True, text=True)
    except FileNotFoundError:
        return False
    return "ML-DSA-65" in p.stdout


# --- which records belong ----------------------------------------------------

COMMIT_ID = re.compile(r"[0-9a-f]{12,64}")


def short(s):
    return s[:12]


def belongs(fmt, subject, e):
    kind, sid = subject.get("kind"), subject.get("id", "")
    if not sid:
        return False
    d = e.get("detail") or {}
    action, outcome = e.get("action"), e.get("outcome")
    if fmt == LEGACY_RUN:
        return d.get("run") == sid
    if kind == "run":
        return action in RUN_ACTIONS and d.get("run") == sid
    if kind == "app":
        return action == "mcp.call" and d.get("grant") == sid
    if kind == "memory":
        return RENAMED.get(action, action) in MEMORY_ACTIONS and d.get("subject") == sid
    if kind == "publish":
        c = d.get("commit", "")
        # A commit id is hexadecimal; anything else names no publish, as in
        # Quilzo, so the two never cut one id at different places.
        return (action == "publish" and outcome == "success" and c != "" and
                COMMIT_ID.fullmatch(sid or "") is not None and short(c) == short(sid))
    if kind == "install":
        return action == "feature.installed" and outcome == "success" and d.get("feature") == sid
    if kind == "approval":
        return action == "approval.decided" and outcome == "success" and d.get("surface") == sid
    if kind == "decision":
        return action == "register.put" and outcome == "success" and sid in (d.get("commit"), d.get("receipt"))
    return False


def read_bundle(doc):
    fmt = doc.get("format")
    if fmt == FORMAT:
        return fmt, doc.get("subject") or {}
    if fmt == LEGACY_RUN:
        return fmt, {"kind": "run", "id": doc.get("run", ""), "label": doc.get("agent", "")}
    if fmt == LEGACY_APP:
        return fmt, {"kind": "app", "id": doc.get("connection", ""), "label": doc.get("app", "")}
    if fmt == LEGACY_MEMORY:
        return fmt, {"kind": "memory", "id": doc.get("subject", ""), "label": doc.get("person", "")}
    raise ValueError("this is a %r file, not a proof bundle (%s)" % (fmt, FORMAT))


# --- the check ---------------------------------------------------------------

def check(doc, keys, ed25519_only=False):
    """Returns (report, problems)."""
    problems = []
    fmt, subject = read_bundle(doc)
    report = {"format": fmt, "subject": subject, "records": len(doc.get("entries") or []),
              "own_keys": keys is None, "mldsa_checked": False}
    if subject.get("kind") not in KINDS or not subject.get("id"):
        problems.append("the bundle names no subject this format has")
        return report, problems
    entries = doc.get("entries") or []
    if not entries:
        problems.append("the bundle holds no records")
    if keys is None:
        keys = doc.get("keys") or {}
    try:
        ed = go_b64(keys["ed25519"])
        ml = go_b64(keys["mldsa"])
    except (ValueError, TypeError):
        problems.append("the public keys are not base64")
        return report, problems
    if len(ed) != 32:
        problems.append("the Ed25519 key is %d bytes, not 32" % len(ed))
        return report, problems

    head = doc.get("head") or {}
    report["key_id"] = head.get("key_id", "")
    if head.get("key_id") and head["key_id"] != key_id(ed, ml):
        problems.append("this head was signed by key %s and the key given is %s" % (head["key_id"], key_id(ed, ml)))
    try:
        msg = head_message(head)
        root = go_hex(head["root"])
        size = int(head["size"])
    except (KeyError, ValueError, TypeError):
        problems.append("the head is unreadable")
        return report, problems

    try:
        ed_sig = go_b64(head["ed25519"])
        ml_sig = go_b64(head["mldsa"])
    except (ValueError, TypeError):
        problems.append("a signature is not base64")
        ed_sig, ml_sig = b"", b""
    if not ed_sig:
        problems.append("the head carries no Ed25519 signature")
    else:
        ok, why = openssl_verify(spki(ED25519_OID, ed), msg, ed_sig)
        if not ok:
            problems.append("the Ed25519 signature does not verify" + (": " + why.splitlines()[0] if why else ""))
    if not ml_sig or not ml:
        problems.append("the head or the keys carry no ML-DSA half; both signatures are required")
    elif not openssl_has_mldsa():
        if not ed25519_only:
            problems.append("this openssl cannot check ML-DSA-65 (it needs 3.5 or later); "
                            "--ed25519-only checks the rest and says the post-quantum half was not checked")
    else:
        ok, why = openssl_verify(spki(MLDSA65_OID, ml), msg, ml_sig, context=HEAD_CONTEXT)
        if not ok:
            problems.append("the ML-DSA signature does not verify" + (": " + why.splitlines()[0] if why else ""))
        else:
            report["mldsa_checked"] = True

    steps = set()
    for item in entries:
        e = item["entry"]
        seq = e["seq"]
        proved = belongs(fmt, subject, e)
        if not proved:
            problems.append("record %s is not about %s %s" % (seq, subject.get("kind"), subject.get("id")))
        try:
            proof = [go_hex(p) for p in item["proof"]]
            if any(len(p) != 32 for p in proof):
                raise ValueError("a proof hash is not 32 bytes")
            leaf = hash_leaf(leaf_hash(e))
            if not verify_inclusion(leaf, item["index"], size, proof, root):
                problems.append("record %s is not proved to be in the log" % seq)
                proved = False
        except ValueError as err:
            problems.append("record %s cannot be checked: %s" % (seq, err))
            proved = False
        if proved and subject.get("kind") == "run" and e["action"] == "agent.action":
            n = step_number((e["detail"] or {}).get("step", ""))
            if n is not None and n >= 1:
                steps.add(n)
    if steps:
        report["steps"] = sorted(steps)
        report["missing"] = missing_steps(report["steps"])
    return report, problems


MAX_MISSING = 1000


def step_number(s):
    """A step as Go's strconv.Atoi reads it, or None."""
    if not re.fullmatch(r"[+-]?[0-9]+", s):
        return None
    n = int(s)
    return n if -(1 << 63) <= n < (1 << 63) else None


def missing_steps(steps):
    """The numbers from 1 to the highest step that are not steps, the first
    MAX_MISSING of them: a bundle names its steps, and a step number far
    beyond the rest is not a reason to list every number before it."""
    out, prev = [], 0
    for n in steps:
        m = prev + 1
        while m < n and len(out) < MAX_MISSING:
            out.append(m)
            m += 1
        prev = n
    return out


def main(argv):
    ap = argparse.ArgumentParser(description="Check a Quilzo proof bundle without Quilzo.")
    ap.add_argument("bundle")
    ap.add_argument("--keys", help="the public keys you were given (head.pub.json); without it, the file's own")
    ap.add_argument("--ed25519-only", action="store_true",
                    help="with an openssl that has no ML-DSA, check the rest and say the post-quantum half was not")
    ap.add_argument("--json", action="store_true", help="the report as JSON")
    a = ap.parse_args(argv)
    try:
        with open(a.bundle, "rb") as f:
            doc = shape_bundle(load_strict(f.read()))
        keys = None
        if a.keys:
            with open(a.keys, "rb") as f:
                keys = shape_keys(load_strict(f.read()))
        report, problems = check(doc, keys, a.ed25519_only)
    except (OSError, ValueError) as err:
        print("verify.py: %s" % err, file=sys.stderr)
        return 2
    report["problems"] = problems
    if a.json:
        print(json.dumps(report, indent=1, ensure_ascii=False))
    elif problems:
        for p in problems:
            print("  " + p)
        print("not verified")
    else:
        s = report["subject"]
        print("verified  %d record(s) of %s %s" % (report["records"], s.get("kind"), s.get("id")))
        if report.get("missing"):
            print("  steps %s are not in this bundle" % report["missing"])
        if not report["mldsa_checked"]:
            print("  the ML-DSA signature was not checked: this openssl has no ML-DSA-65 (--ed25519-only)")
        if report["own_keys"]:
            print("  checked against the keys the file brought, which proves it agrees with itself;")
            print("  check it against keys you were given: --keys head.pub.json")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
