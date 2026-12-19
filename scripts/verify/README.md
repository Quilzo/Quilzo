# Checking a proof bundle without Quilzo

`verify.py` checks a Quilzo proof bundle, or a receipt made before bundles,
with Python 3's standard library and the `openssl` command line, and nothing
of Quilzo. Hand it the bundle and the store's `head.pub.json`:

```
python3 verify.py publish.json --keys head.pub.json
```

It recomputes every record's hash the way Quilzo writes it. It then checks
the record's inclusion proof against the head (RFC 9162, section 2.1.3.2),
holds every record to the bundle's subject, refuses a record listed twice, and
verifies both of the head's signatures: Ed25519, and ML-DSA-65 under the
context `quilzo/audit-head/v1`. What it prints from the bundle, it prints with
every control character written as its code point, so a file cannot draw over
the verdict.
It exits 0 when the bundle verifies, 1 when it does not, and 2 when it cannot
read what it was given. It writes nothing.

- ML-DSA-65 needs openssl 3.5 or later. With an older one the check fails and
  says why. `--ed25519-only` checks the rest and reports that the
  post-quantum half was not checked.
- Without `--keys` the bundle is checked against the keys it brings. That
  proves only that the file agrees with itself, and the output says so.
- A head that carries its checkpoint signature (c2sp.org/tlog-checkpoint,
  under the origin `quilzo/audit/` and the key id) has it checked with the
  head's Ed25519 key.
- `--witness VKEY`, once for each witness relied on, checks the bundle's
  cosignatures (c2sp.org/tlog-cosignature) against those keys, Ed25519 or
  ML-DSA-44, and never the file's. Every witness named must have cosigned,
  or `--quorum N` of them. A line under a key given that does not verify is
  refused, not passed over. An ML-DSA-44 key needs the same openssl as
  ML-DSA-65; under `--ed25519-only` it is said not to have been checked.
- `--tsa-ca FILE`, with the certificates of the timestamp authorities relied
  on, checks the bundle's RFC 3161 timestamps with `openssl ts -verify`. Each
  must be over the head's checkpoint text and signed under a certificate in
  FILE, and there must be at least one. It prints the time each gives.
  Without it they are counted, and the output says they were not checked.
  Quilzo does not read the tokens, so this is the one check of them.
- `--json` prints the report as JSON.

## Read strictly

Quilzo reads a bundle with Go's JSON decoder, and that decoder is lenient in
ways Python's is not. It matches `"Action"` to `action`, keeps the last of
two keys that are the same, and reads a byte that is not UTF-8 as U+FFFD.
A file leaning on any of those would be one record to Quilzo and another
here, so both refuse it as unreadable before reading a record:
- a file that is not UTF-8;
- an object holding one key twice;
- outside a record's detail, a key that is not one of the format's names
  but that Go would read as one;
- nesting deeper than 32;
- a number longer than 32 characters;
- `NaN`, or a second value after the first.

Every value is then read as the type Quilzo reads it as, and a null as that
type's zero. Base64 and hexadecimal are read as Go reads them. Keys the
format does not have are passed over by both, so a later bundle that carries
more still reads.

## The fixtures

`testdata/` pins the format, `quilzo-proof/1`:
- a valid bundle of every kind;
- a tampered detail, a tampered hash field, a swapped proof hash and a wrong
  index;
- a record of another run slipped in, and one record listed twice;
- a head without its ML-DSA half;
- a head signed by other keys;
- a subject the format has no rule for;
- an agent receipt made before bundles;
- files edited by hand, one for each rule above that makes a file
  unreadable, and some that both still read alike: a null, a key the format
  does not have, a proof hash in capitals or with a space in it, and a
  signature broken over lines;
- a witnessed bundle, checked with each witness, both, the ML-DSA-44 key
  alone, a witness that did not cosign and a quorum; cosignatures over
  another tree, altered, not signature lines, or too many; an altered
  checkpoint signature;
- a run with a step far beyond the one before it, and a step number forged
  into a record;
- a stamped bundle, checked against its authority's certificate
  (`tsa-ca.pem`) and another's (`tsa-other-ca.pem`); a timestamp over
  another head; a token that is not base64.

`expected.json` gives each file's verdict, and the witnesses and the
authorities' certificates it is checked with. Quilzo's checker does not read
a timestamp's token, so a file only a timestamp makes fail passes it. `go test ./internal/proof` checks every file with Quilzo's own checker
and with this script, and both must agree on the verdict and on the steps. The keys in
`testdata/keys.json` come from fixed seeds and belong to no store, as do the
authority and its certificates, made for the fixtures with openssl.

`go test ./internal/proof -run TestWriteFixtures -update` writes the files
that are not there yet, and `expected.json`, and never rewrites one that is
(each record is written with the time it was written at, so writing one
again would change every hash and every head). Later fixtures are made from
the files already written. A change that stops one of them verifying is a
change to the format, which would be a new format, and readers of this one
keep reading these.
