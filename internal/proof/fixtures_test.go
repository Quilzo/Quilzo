// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package proof

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"maps"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/checkpoint"
)

// The files in scripts/verify/testdata pin the format. Each is checked by
// Check and, where Python and openssl are on the machine, by verify.py, and
// both must give the verdict expected.json gives it, and the same steps.
// `go test ./internal/proof -run TestWriteFixtures -update` writes the
// files that are not there yet, and expected.json, and never rewrites one
// that is: a change that stops one verifying is a change to the format,
// which is a new format, and a reader of this one keeps reading these.

var update = flag.Bool("update", false, "write scripts/verify/testdata afresh")

const testdata = "../../scripts/verify/testdata"

// fixtureCase is one line of expected.json.
type fixtureCase struct {
	File string `json:"file"`
	// Keys is the key file it is checked against; empty is the file's own.
	Keys string `json:"keys,omitempty"`
	OK   bool   `json:"ok"`
	// Unreadable is a file both checkers refuse to read at all, as
	// strict.go says, rather than read and find wrong.
	Unreadable bool `json:"unreadable,omitempty"`
	// Witness is the witnesses' keys it is checked with, and Quorum how
	// many of them must have cosigned; MLDSA44 says one is ML-DSA-44,
	// which verify.py checks only with an openssl that has it.
	Witness []string `json:"witness,omitempty"`
	Quorum  int      `json:"quorum,omitempty"`
	MLDSA44 bool     `json:"mldsa44,omitempty"`
	// Missing is how many missing steps the report lists, where it is
	// worth pinning.
	Missing int `json:"missing,omitempty"`
	// TSA is the timestamp authorities' certificates verify.py checks the
	// file's timestamps against. Check cannot read a token, so for these
	// it verifies the file whatever OK says, the rest of it being sound.
	TSA string `json:"tsa_ca,omitempty"`
	Why string `json:"why"`
}

func seed(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func fixtureSigner(t *testing.T, who string) (*audit.HeadSigner, Keys) {
	t.Helper()
	s, err := audit.NewHeadSigner(seed(who+" ed25519"), seed(who+" ml-dsa"))
	if err != nil {
		t.Fatal(err)
	}
	ed, ml := s.Verifier().PublicKeys()
	return s, Keys{KeyID: s.Verifier().KeyID(), Ed25519: base64.StdEncoding.EncodeToString(ed),
		MLDSA: base64.StdEncoding.EncodeToString(ml), Note: "fixture keys, from fixed seeds; never a store's"}
}

// TestWriteFixtures writes the fixtures, only when asked to.
func TestWriteFixtures(t *testing.T) {
	if !*update {
		t.Skip("writes scripts/verify/testdata; run with -update")
	}
	dir := t.TempDir()
	log, err := audit.New(audit.Options{Path: filepath.Join(dir, "audit.jsonl"), Source: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(r audit.Record) {
		t.Helper()
		if r.Principal == "" {
			r.Principal, r.Kind, r.Verified = "dana", audit.KindHuman, true
		}
		if r.Outcome == "" {
			r.Outcome = audit.Success
		}
		if _, err := log.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	const run, other = "run-20261205-00000001", "run-20261205-00000002"
	// What a page wrote into a refusal reaches the record as text, so the
	// fixtures carry what Go escapes and what it does not.
	awkward := "<b>refused</b> & told \"why\" next\tline\x01é😀\\"
	add(audit.Record{Action: "agent.run", Resource: "/@agents/tidy", Principal: "agent:tidy", Kind: audit.KindAI,
		Model: "a-model", Detail: map[string]string{"run": run, "agent": "tidy", "state": "done"}})
	add(audit.Record{Action: "agent.action", Resource: "/about", Principal: "agent:tidy", Kind: audit.KindAI,
		Model: "a-model", Detail: map[string]string{"run": run, "agent": "tidy", "step": "1", "op": "read_page"}})
	add(audit.Record{Action: "agent.action", Resource: "/about", Principal: "agent:tidy", Kind: audit.KindAI,
		Outcome: audit.Denied, Model: "a-model",
		Detail: map[string]string{"run": run, "agent": "tidy", "step": "2", "op": "publish", "why": awkward}})
	add(audit.Record{Action: "agent.action", Resource: "/about", Principal: "agent:tidy", Kind: audit.KindAI,
		Model: "a-model", Detail: map[string]string{"run": other, "agent": "tidy", "step": "1", "op": "read_page"}})
	add(audit.Record{Action: "mcp.call", Resource: "/mcp", Principal: "app:https://app.example/meta", Kind: audit.KindAI,
		Model: "https://app.example/meta", Detail: map[string]string{"grant": "gr_00000000000000aa", "tool": "list_pages"}})
	add(audit.Record{Action: "memory.deleteed", Resource: "/@memory", Detail: map[string]string{"subject": "p_0123456789abcdef", "memory": "m1"}})
	add(audit.Record{Action: "memory.forgotten", Resource: "/@memory", Detail: map[string]string{"subject": "p_0123456789abcdef", "memory": "m2"}})
	add(audit.Record{Action: "publish", Resource: "/", Outcome: audit.Denied, Detail: map[string]string{"by": "dana", "reason": "unstaged"}})
	add(audit.Record{Action: "publish", Resource: "/", Detail: map[string]string{"by": "dana", "commit": "a1b2c3d4e5f6", "changes": "3"}})
	add(audit.Record{Action: "feature.installed", Resource: "/", Detail: map[string]string{"feature": "café-menu", "version": "1.0.0"}})
	surface := "sha256:" + strings.Repeat("ab", 32)
	add(audit.Record{Action: "approval.decided", Resource: "/", Detail: map[string]string{"source": "review", "decision": "x", "surface": surface}})
	add(audit.Record{Action: "register.put", Resource: "/@register", Detail: map[string]string{
		"commit": strings.Repeat("c", 64), "receipt": "sha256:" + strings.Repeat("d", 64), "written": "1"}})
	add(audit.Record{Action: "site.script.approve", Resource: "/chart", Detail: map[string]string{
		"script": "chart", "digest": "sha256-" + strings.Repeat("A", 43) + "=", "runs": "page"}})
	add(audit.Record{Action: "site.script.vendor-check", Resource: "/chart", Principal: "quilzo", Kind: audit.KindService, Verified: true,
		Outcome: audit.Failure, Detail: map[string]string{"script": "chart", "from": "https://cdn.example/chart.js", "problem": "timed out"}})
	add(audit.Record{Action: "site.script.approve", Resource: "/other", Detail: map[string]string{"script": "other"}})
	// A record that names the script and is not one of its own: a publish.
	add(audit.Record{Action: "publish", Resource: "/", Detail: map[string]string{"by": "dana", "commit": "5c1a5c1a5c1a", "script": "chart"}})

	events, err := log.Events()
	if err != nil {
		t.Fatal(err)
	}
	signer, keys := fixtureSigner(t, "fixture")
	forger, forgerKeys := fixtureSigner(t, "somebody else")
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	bundle := func(s Subject) Bundle {
		t.Helper()
		entries, head, err := Collect(events, s, at)
		if err != nil || len(entries) == 0 {
			t.Fatalf("%+v: %d %v", s, len(entries), err)
		}
		sh, err := signer.Sign(head)
		if err != nil {
			t.Fatal(err)
		}
		return Bundle{Format: Format, Subject: s, Made: at.Format(time.RFC3339), Entries: entries, Head: sh, Keys: keys}
	}
	// put writes a fixture that is not there yet; expected.json alone is
	// written afresh.
	put := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(testdata, name)
		if _, err := os.Stat(path); err == nil && name != "expected.json" {
			return
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name string, v any) {
		t.Helper()
		b, err := json.MarshalIndent(v, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		put(name, append(b, '\n'))
	}
	if err := os.MkdirAll(testdata, 0o755); err != nil {
		t.Fatal(err)
	}
	write("keys.json", keys)
	var cases []fixtureCase
	good := map[string]Bundle{
		"run.json":      bundle(Subject{Kind: Run, ID: run, Label: "tidy"}),
		"app.json":      bundle(Subject{Kind: App, ID: "gr_00000000000000aa", Label: "https://app.example/meta"}),
		"memory.json":   bundle(Subject{Kind: Memory, ID: "p_0123456789abcdef", Label: "dana"}),
		"publish.json":  bundle(Subject{Kind: Publish, ID: "a1b2c3d4e5f6a7b8c9d0"}),
		"install.json":  bundle(Subject{Kind: Install, ID: "café-menu"}),
		"approval.json": bundle(Subject{Kind: Approval, ID: surface}),
		"decision.json": bundle(Subject{Kind: Decision, ID: "sha256:" + strings.Repeat("d", 64)}),
		"script.json":   bundle(Subject{Kind: Script, ID: "chart"}),
	}
	for _, name := range slices.Sorted(maps.Keys(good)) {
		write(name, good[name])
		cases = append(cases, fixtureCase{File: name, Keys: "keys.json", OK: true, Why: "a bundle as a store makes it"})
	}
	r := good["run.json"]
	mutate := func(name, why string, keysFile string, ok bool, change func(b *Bundle)) {
		t.Helper()
		var b Bundle
		raw, _ := json.Marshal(r)
		_ = json.Unmarshal(raw, &b)
		change(&b)
		write(name, b)
		cases = append(cases, fixtureCase{File: name, Keys: keysFile, OK: ok, Why: why})
	}
	mutate("tampered-detail.json", "a record's detail changed after it was written", "keys.json", false, func(b *Bundle) {
		b.Entries[1].Entry.Detail["op"] = "delete_page"
	})
	mutate("tampered-hash.json", "a record's hash field changed to match nothing", "keys.json", false, func(b *Bundle) {
		b.Entries[0].Entry.Hash = strings.Repeat("0", 64)
	})
	mutate("wrong-proof.json", "a proof with one hash swapped", "keys.json", false, func(b *Bundle) {
		b.Entries[0].Proof[0] = strings.Repeat("f", 64)
	})
	mutate("wrong-index.json", "a record proved at another index", "keys.json", false, func(b *Bundle) {
		b.Entries[0].Index++
	})
	mutate("other-subject.json", "a record of another run, in the log, slipped in", "keys.json", false, func(b *Bundle) {
		entries, _, _ := Collect(events, Subject{Kind: Run, ID: other}, at)
		b.Entries = append(b.Entries, entries...)
	})
	// A script's bundle holds its own records and no others: one of another
	// script's, and one that names it without being about it, are refused.
	for _, m := range []struct {
		name, why string
		from      Subject
	}{
		{"script-other.json", "a record of another script, in the log, slipped in", Subject{Kind: Script, ID: "other"}},
		{"script-not-its.json", "a publish that names the script, in the log, slipped in", Subject{Kind: Publish, ID: "5c1a5c1a5c1a"}},
	} {
		var b Bundle
		raw, _ := json.Marshal(good["script.json"])
		_ = json.Unmarshal(raw, &b)
		entries, _, _ := Collect(events, m.from, at)
		if len(entries) == 0 {
			t.Fatalf("%s: nothing to slip in", m.name)
		}
		b.Entries = append(b.Entries, entries...)
		write(m.name, b)
		cases = append(cases, fixtureCase{File: m.name, Keys: "keys.json", Why: m.why})
	}
	mutate("missing-mldsa.json", "a head carrying Ed25519 alone", "keys.json", false, func(b *Bundle) {
		b.Head.MLDSA = ""
	})
	mutate("forged-head.json", "a head signed by other keys, checked against the store's", "keys.json", false, func(b *Bundle) {
		b.Head, _ = forger.Sign(b.Head.Head)
		b.Keys = forgerKeys
	})
	cases = append(cases, fixtureCase{File: "forged-head.json", OK: true,
		Why: "the same forgery against the keys it brought: it agrees with itself, and only that"})
	mutate("unknown-kind.json", "a subject this format has no rule for", "keys.json", false, func(b *Bundle) {
		b.Subject.Kind = "invoice"
	})
	mutate("record-twice.json", "one record listed twice, which would be counted twice", "keys.json", false, func(b *Bundle) {
		b.Entries = append(b.Entries, b.Entries[1])
	})
	// A receipt made before bundles, which stays checkable.
	legacyRun := map[string]any{"format": LegacyRun, "run": run, "agent": "tidy", "made": at.Format(time.RFC3339Nano),
		"entries": r.Entries, "head": r.Head, "keys": r.Keys}
	write("legacy-run.json", legacyRun)
	cases = append(cases, fixtureCase{File: "legacy-run.json", Keys: "keys.json", OK: true,
		Why: "an agent receipt made before proof bundles"})

	// Files edited by hand, as text: what a strict reader refuses, and what
	// Go's decoder reads one way and Python's another unless both hold to
	// one rule (strict.go).
	pub, err := json.MarshalIndent(good["publish.json"], "", " ")
	if err != nil {
		t.Fatal(err)
	}
	keysText, err := json.MarshalIndent(keys, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	edit := func(name, keysFile string, c fixtureCase, from string, text []byte, to string) {
		t.Helper()
		if !bytes.Contains(text, []byte(from)) {
			t.Fatalf("%s: %q is not in the file", name, from)
		}
		put(name, bytes.Replace(text, []byte(from), []byte(to), 1))
		c.File, c.Keys = name, keysFile
		cases = append(cases, c)
	}
	unreadable := func(why string) fixtureCase { return fixtureCase{Unreadable: true, Why: why} }
	proofHash := good["publish.json"].Entries[0].Proof[0]
	edSig := good["publish.json"].Head.Ed25519
	edit("twice.json", "keys.json", unreadable("a record holding its action twice, which Go reads as the last and Python may not"),
		`"action": "publish",`, pub, `"action": "refused", "action": "publish",`)
	edit("case.json", "keys.json", unreadable(`"Action" for "action", which Go reads as the field and Python does not`),
		`"action": "publish",`, pub, `"Action": "publish",`)
	edit("kelvin.json", "keys.json", unreadable("the subject's kind spelt with U+212A KELVIN SIGN, which Go folds to k"),
		`"kind": "publish"`, pub, "\"\u212aind\": \"publish\"")
	edit("not-utf8.json", "keys.json", unreadable("a byte that is not UTF-8, which Go reads as U+FFFD and Python refuses"),
		`"made": "2026`, pub, "\"made\": \"\xff2026")
	edit("nan.json", "keys.json", unreadable("NaN, which is not JSON and which Python reads"),
		`"index": 8`, pub, `"index": NaN`)
	edit("float-index.json", "keys.json", unreadable("an index of 8.0, which Go will not read as a whole number"),
		`"index": 8`, pub, `"index": 8.0`)
	edit("deep.json", "keys.json", unreadable("a key neither reads, nested deeper than Python's decoder follows"),
		`"made":`, pub, `"later": `+strings.Repeat("[", 40)+strings.Repeat("]", 40)+`, "made":`)
	edit("long-number.json", "keys.json", unreadable("a number of 41 digits under a key neither reads"),
		`"made":`, pub, `"later": 1`+strings.Repeat("0", 40)+`, "made":`)
	edit("two-values.json", "keys.json", unreadable("a bundle with another value after it"),
		"\n}", pub, "\n}\n{}")
	edit("keys-case.json", "keys-case.json", unreadable(`a key file with "Ed25519" for "ed25519"`),
		`"ed25519":`, keysText, `"Ed25519":`)
	cases[len(cases)-1].File = "publish.json"
	edit("null-model.json", "keys.json", fixtureCase{OK: true, Why: "a null where a record has no model, which both read as the empty string"},
		`"action": "publish",`, pub, `"action": "publish", "model": null,`)
	edit("later-key.json", "keys.json", fixtureCase{OK: true, Why: "a key this format does not have, which both pass over"},
		`"made":`, pub, `"witnessed": [], "made":`)
	edit("upper-hex.json", "keys.json", fixtureCase{OK: true, Why: "a proof hash in capitals, which is the same hash to both"},
		proofHash, pub, strings.ToUpper(proofHash))
	edit("spaced-hex.json", "keys.json", fixtureCase{Why: "a proof hash with a space in it, which Go refuses and Python's fromhex took"},
		proofHash, pub, proofHash[:2]+" "+proofHash[2:])
	edit("newline-base64.json", "keys.json", fixtureCase{OK: true, Why: "a signature broken over lines, which Go's base64 reads"},
		edSig, pub, edSig[:20]+"\\n"+edSig[20:])

	cases = append(cases, witnessFixtures(t, write, signer, keys)...)
	cases = append(cases, stepFixtures(t, write, signer, keys)...)
	cases = append(cases, stampFixtures(t, write)...)
	write("expected.json", cases)
}

// stampFixtures are run.json stamped by a timestamp authority made here,
// once, with openssl: its root's certificate is tsa-ca.pem, and
// tsa-other-ca.pem is a root it is not under.
func stampFixtures(t *testing.T, write func(string, any)) []fixtureCase {
	t.Helper()
	cases := []fixtureCase{
		{File: "stamped.json", Keys: "keys.json", OK: true, Why: "a timestamp, and no authority given: it is not checked"},
		{File: "stamped.json", Keys: "keys.json", OK: true, TSA: "tsa-ca.pem", Why: "a timestamp by the authority relied on"},
		{File: "stamped.json", Keys: "keys.json", TSA: "tsa-other-ca.pem", Why: "a timestamp by an authority not relied on"},
		{File: "stamped-other-head.json", Keys: "keys.json", TSA: "tsa-ca.pem",
			Why: "a timestamp over another head, by the authority relied on"},
		{File: "stamp-garbage.json", Keys: "keys.json", Why: "a timestamp that is not a token"},
		{File: "run.json", Keys: "keys.json", TSA: "tsa-ca.pem", Why: "an authority relied on, and no timestamp"},
	}
	if _, err := os.Stat(filepath.Join(testdata, "stamped.json")); err == nil {
		return cases
	}
	stamp, ca, other := localTSA(t)
	r := pinnedRun(t)
	text, err := StampedText(r)
	if err != nil {
		t.Fatal(err)
	}
	b := r
	b.Timestamps = []Timestamp{{Authority: "tsa.example", Token: base64.StdEncoding.EncodeToString(stamp(text))}}
	write("stamped.json", b)
	b.Timestamps = []Timestamp{{Authority: "tsa.example", Token: base64.StdEncoding.EncodeToString(stamp(text + "x"))}}
	write("stamped-other-head.json", b)
	b.Timestamps = []Timestamp{{Authority: "tsa.example", Token: "not a token"}}
	write("stamp-garbage.json", b)
	for name, pemBytes := range map[string][]byte{"tsa-ca.pem": ca, "tsa-other-ca.pem": other} {
		if err := os.WriteFile(filepath.Join(testdata, name), pemBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return cases
}

// offers says whether a command prints a word.
func offers(program, word string, args ...string) bool {
	out, _ := exec.Command(program, args...).CombinedOutput()
	return bytes.Contains(out, []byte(word))
}

// ableOpenssl is an openssl that can check an Ed25519 signature, looked for
// where verify.py looks, or "".
func ableOpenssl(t *testing.T) string {
	t.Helper()
	onPath, _ := exec.LookPath("openssl")
	able := ""
	for _, p := range []string{onPath, "/opt/homebrew/opt/openssl@3/bin/openssl", "/usr/local/opt/openssl@3/bin/openssl",
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "mingw64", "bin", "openssl.exe")} {
		if p == "" || !offers(p, "-rawin", "pkeyutl", "-help") {
			continue
		}
		if offers(p, "ML-DSA-65", "list", "-signature-algorithms") {
			return p
		}
		if able == "" {
			able = p
		}
	}
	return able
}

// An openssl that cannot check a signature is no verdict on it: the check
// says that it did not happen, and never that a good bundle is bad.
func TestAnOpensslThatCannotCheckIsNoVerdict(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs python3 and a script as a program")
	}
	old := filepath.Join(t.TempDir(), "openssl")
	// Its usage names no such option, as the one of a Mac does not.
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho 'usage: pkeyutl [-asn1parse]' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "../../scripts/verify/verify.py", filepath.Join(testdata, "approval.json"))
	cmd.Env = append(os.Environ(), "OPENSSL="+old)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !bytes.Contains(out, []byte("nothing was checked")) || bytes.Contains(out, []byte("does not verify")) {
		t.Errorf("with an openssl that cannot check: %v\n%s", err, out)
	}
}

// localTSA is a timestamp authority for the fixtures: a root and the
// authority's certificate under it, made here (its extended key usage is
// timeStamping and critical, as RFC 3161 has it), and openssl ts -reply to
// sign with it. It returns a function that stamps text, the root's
// certificate, and another root's.
func localTSA(t *testing.T) (func(string) []byte, []byte, []byte) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Fatal("writing the timestamp fixtures needs the openssl command")
	}
	dir := t.TempDir()
	from, until := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2126, 1, 1, 0, 0, 0, 0, time.UTC)
	root := func(name string) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
			NotBefore: from, NotAfter: until, IsCA: true, BasicConstraintsValid: true,
			KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		cert, _ := x509.ParseCertificate(der)
		return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	caCert, caKey, caPEM := root("Quilzo fixture timestamp root; never a real authority")
	_, _, otherPEM := root("Quilzo fixture root that signed no authority")
	tsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	eku, err := asn1.Marshal([]asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 8}})
	if err != nil {
		t.Fatal(err)
	}
	tsaDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2),
		Subject: pkix.Name{CommonName: "Quilzo fixture timestamp authority"}, NotBefore: from, NotAfter: until,
		KeyUsage:        x509.KeyUsageDigitalSignature,
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 37}, Critical: true, Value: eku}}},
		caCert, &tsaKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(tsaKey)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"tsa.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tsaDER}),
		"tsa.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		"serial":  []byte("01\n"),
		"tsa.cnf": []byte("[ tsa ]\ndefault_tsa = fixture\n[ fixture ]\nserial = " + filepath.Join(dir, "serial") +
			"\nsigner_digest = sha256\ndefault_policy = 1.3.6.1.4.1.4146.2.3\ndigests = sha256\n" +
			"ess_cert_id_alg = sha256\naccuracy = secs:1\nordering = no\ntsa_name = no\n"),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func(text string) []byte {
		t.Helper()
		data, req, tok := filepath.Join(dir, "data"), filepath.Join(dir, "req.tsq"), filepath.Join(dir, "token.der")
		if err := os.WriteFile(data, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"ts", "-query", "-data", data, "-sha256", "-cert", "-no_nonce", "-out", req},
			{"ts", "-reply", "-config", filepath.Join(dir, "tsa.cnf"), "-queryfile", req, "-signer",
				filepath.Join(dir, "tsa.pem"), "-inkey", filepath.Join(dir, "tsa.key"), "-token_out", "-out", tok},
		} {
			if out, err := exec.Command("openssl", args...).CombinedOutput(); err != nil {
				t.Fatalf("openssl %s: %v %s", args[1], err, out)
			}
		}
		raw, err := os.ReadFile(tok)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	return stamp, caPEM, otherPEM
}

// pinnedRun is run.json as it was written, which the later fixtures are
// made from so that it never changes.
func pinnedRun(t *testing.T) Bundle {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(testdata, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fixtureWitness is a witness's signers from fixed seeds: Ed25519, and
// ML-DSA-44 when both is set.
func fixtureWitness(t *testing.T, name string, both bool) []checkpoint.Signer {
	t.Helper()
	at := func() time.Time { return time.Date(2026, 12, 5, 12, 5, 0, 0, time.UTC) }
	ed, err := checkpoint.Cosigner(name, ed25519.NewKeyFromSeed(seed(name+" ed25519")), at)
	if err != nil {
		t.Fatal(err)
	}
	out := []checkpoint.Signer{ed}
	if both {
		mk, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), seed(name+" ml-dsa-44"))
		if err != nil {
			t.Fatal(err)
		}
		ml, err := checkpoint.Cosigner(name, mk, at)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ml)
	}
	return out
}

func cosign(t *testing.T, text string, signers ...checkpoint.Signer) []string {
	t.Helper()
	var lines []string
	for _, s := range signers {
		sig, err := s.Sign(text)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, sig.Line())
	}
	return lines
}

// witnessFixtures are run.json's records under its head signed again, now
// with its checkpoint signature, and cosigned by witnesses.
func witnessFixtures(t *testing.T, write func(string, any), signer *audit.HeadSigner, keys Keys) []fixtureCase {
	t.Helper()
	r := pinnedRun(t)
	sh, err := signer.Sign(r.Head.Head)
	if err != nil {
		t.Fatal(err)
	}
	if sh.Checkpoint == "" {
		t.Fatal("the head was signed without its checkpoint")
	}
	c, err := audit.CheckpointOf(sh)
	if err != nil {
		t.Fatal(err)
	}
	w1 := fixtureWitness(t, "witness.example/w1", true)
	w2 := fixtureWitness(t, "witness.example/w2", false)
	w3 := fixtureWitness(t, "witness.example/w3", false)
	vk := func(s checkpoint.Signer) string { return s.Verifier().VKey() }
	w1ed, w1ml, w2ed, w3ed := vk(w1[0]), vk(w1[1]), vk(w2[0]), vk(w3[0])

	at := func(cosignatures []string, change func(b *Bundle)) Bundle {
		b := r
		b.Keys, b.Head, b.Cosignatures = keys, sh, cosignatures
		if change != nil {
			change(&b)
		}
		return b
	}
	good := cosign(t, c.Text(), append(w1, w2...)...)
	write("witnessed.json", at(good, nil))
	other := c
	other.Size++
	other.Root[0] ^= 1
	write("cosigned-other-tree.json", at(cosign(t, other.Text(), w1[0]), nil))
	altered := slices.Clone(good)
	flip := func(line string) string {
		s, err := checkpoint.ParseSignature(line)
		if err != nil {
			t.Fatal(err)
		}
		s.Sig = slices.Clone(s.Sig)
		s.Sig[len(s.Sig)-1] ^= 1
		return s.Line()
	}
	altered[0] = flip(altered[0])
	write("cosignature-altered.json", at(altered, nil))
	write("cosignature-garbage.json", at([]string{"not a signature line"}, nil))
	many := make([]string, 0, maxCosignatures+1)
	for len(many) <= maxCosignatures {
		many = append(many, good[2])
	}
	write("cosignatures-too-many.json", at(many, nil))
	write("checkpoint-altered.json", at(nil, func(b *Bundle) {
		raw, _ := base64.StdEncoding.DecodeString(b.Head.Checkpoint)
		raw[len(raw)-1] ^= 1
		b.Head.Checkpoint = base64.StdEncoding.EncodeToString(raw)
	}))

	k := func(c fixtureCase) fixtureCase { c.Keys = "keys.json"; return c }
	return []fixtureCase{
		k(fixtureCase{File: "witnessed.json", OK: true, Why: "cosignatures, and no witness asked about: they are not checked"}),
		k(fixtureCase{File: "witnessed.json", OK: true, Witness: []string{w1ed}, Why: "cosigned by the one witness asked about"}),
		k(fixtureCase{File: "witnessed.json", OK: true, Witness: []string{w1ed, w2ed}, Why: "cosigned by both witnesses asked about"}),
		k(fixtureCase{File: "witnessed.json", OK: true, Witness: []string{w1ml}, MLDSA44: true,
			Why: "the witness's ML-DSA-44 cosignature, relied on alone"}),
		k(fixtureCase{File: "witnessed.json", Witness: []string{w3ed}, Why: "a witness asked about that did not cosign"}),
		k(fixtureCase{File: "witnessed.json", OK: true, Witness: []string{w1ed, w3ed}, Quorum: 1,
			Why: "one of two witnesses asked about cosigned, and one must"}),
		k(fixtureCase{File: "witnessed.json", Witness: []string{w1ed, w3ed}, Why: "one of two witnesses asked about cosigned, and both must"}),
		k(fixtureCase{File: "cosigned-other-tree.json", Witness: []string{w1ed},
			Why: "a cosignature over another tree of the same log"}),
		k(fixtureCase{File: "cosignature-altered.json", Witness: []string{w1ed}, Why: "an altered cosignature of the witness relied on"}),
		k(fixtureCase{File: "cosignature-altered.json", OK: true, Witness: []string{w2ed},
			Why: "an altered cosignature of a witness not relied on, passed over"}),
		k(fixtureCase{File: "cosignature-garbage.json", Why: "a cosignature that is not a signature line"}),
		k(fixtureCase{File: "cosignatures-too-many.json", Why: "more cosignatures than are read"}),
		k(fixtureCase{File: "checkpoint-altered.json", Why: "the head's checkpoint signature altered"}),
	}
}

// stepFixtures are a run's step numbers: one far beyond the rest, proved,
// and one forged into a record that is then not proved.
func stepFixtures(t *testing.T, write func(string, any), signer *audit.HeadSigner, keys Keys) []fixtureCase {
	t.Helper()
	log, err := audit.New(audit.Options{Path: filepath.Join(t.TempDir(), "audit.jsonl"), Source: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	const run = "run-20261205-00000003"
	for _, step := range []string{"1", "5000"} {
		if _, err := log.Append(audit.Record{Action: "agent.action", Resource: "/about", Outcome: audit.Success,
			Principal: "agent:tidy", Kind: audit.KindAI, Model: "a-model",
			Detail: map[string]string{"run": run, "agent": "tidy", "step": step, "op": "read_page"}}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := log.Events()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	entries, head, err := Collect(events, Subject{Kind: Run, ID: run}, at)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := signer.Sign(head)
	if err != nil {
		t.Fatal(err)
	}
	write("step-far.json", Bundle{Format: Format, Subject: Subject{Kind: Run, ID: run, Label: "tidy"},
		Made: at.Format(time.RFC3339), Entries: entries, Head: sh, Keys: keys})

	r := pinnedRun(t)
	forged := r.Entries[1]
	forged.Entry.Detail = maps.Clone(forged.Entry.Detail)
	forged.Entry.Detail["step"] = "9000000000000000000"
	r.Entries = append(slices.Clone(r.Entries), forged)
	write("step-forged.json", r)
	return []fixtureCase{
		{File: "step-far.json", Keys: "keys.json", OK: true, Missing: maxMissing,
			Why: "a step far beyond the one before it: the missing numbers are listed up to a limit"},
		{File: "step-forged.json", Keys: "keys.json",
			Why: "a step number forged into a record, which is then not proved and not counted"},
	}
}

// TestTheFixturesGiveTheirVerdicts checks every fixture with Check and,
// where it can, with verify.py, against expected.json.
func TestTheFixturesGiveTheirVerdicts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testdata, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []fixtureCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 53 {
		t.Fatalf("expected.json lists %d cases", len(cases))
	}
	python, pyErr := exec.LookPath("python3")
	ssl := ableOpenssl(t)
	mldsa := ssl != "" && offers(ssl, "ML-DSA-65", "list", "-signature-algorithms")
	for _, c := range cases {
		name := c.File
		if c.Keys == "" {
			name += " (own keys)"
		}
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(testdata, c.File))
			if err != nil {
				t.Fatal(err)
			}
			var wit Witnesses
			for _, vk := range c.Witness {
				v, err := checkpoint.ParseVKey(vk)
				if err != nil {
					t.Fatal(err)
				}
				wit.Keys = append(wit.Keys, v)
			}
			wit.Quorum = c.Quorum
			var keys *Keys
			var keyErr error
			if c.Keys != "" {
				kb, err := os.ReadFile(filepath.Join(testdata, c.Keys))
				if err != nil {
					t.Fatal(err)
				}
				k, err := ReadKeys(kb)
				keys, keyErr = &k, err
			}
			b, err := Read(body)
			var r Report
			if c.Unreadable {
				if err == nil && keyErr == nil {
					t.Errorf("Read took %s (%s)", c.File, c.Why)
				}
			} else if err != nil || keyErr != nil {
				t.Fatal(err, keyErr)
			} else if r = Check(b, keys, wit); r.OK() != (c.OK || c.TSA != "") {
				t.Errorf("Check says %v for %s (%s): %v", r.OK(), c.File, c.Why, r.Problems)
			} else if c.Missing != 0 && len(r.Missing) != c.Missing {
				t.Errorf("Check lists %d missing steps for %s, not %d", len(r.Missing), c.File, c.Missing)
			}

			if pyErr != nil || ssl == "" {
				t.Skip("no python3, or no openssl that can check Ed25519, on this machine, so verify.py was not run")
			}
			if c.MLDSA44 && !mldsa {
				t.Skip("this openssl has no ML-DSA, so verify.py cannot check an ML-DSA-44 cosignature")
			}
			args := []string{"../../scripts/verify/verify.py", "--json", filepath.Join(testdata, c.File)}
			if c.Keys != "" {
				args = append(args, "--keys", filepath.Join(testdata, c.Keys))
			}
			for _, vk := range c.Witness {
				args = append(args, "--witness", vk)
			}
			if c.Quorum != 0 {
				args = append(args, "--quorum", strconv.Itoa(c.Quorum))
			}
			if c.TSA != "" {
				args = append(args, "--tsa-ca", filepath.Join(testdata, c.TSA))
			}
			if !mldsa {
				args = append(args, "--ed25519-only")
			}
			cmd := exec.Command(python, args...)
			out, err := cmd.Output()
			if c.Unreadable {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 2 {
					t.Errorf("verify.py read %s (%s): %v %s", c.File, c.Why, err, out)
				}
				return
			}
			var rep struct {
				Problems     []string `json:"problems"`
				MLDSAChecked bool     `json:"mldsa_checked"`
				Steps        []int    `json:"steps"`
				Missing      []int    `json:"missing"`
			}
			if jerr := json.Unmarshal(out, &rep); jerr != nil {
				t.Fatalf("verify.py said nothing readable: %v %s", err, out)
			}
			if ok := len(rep.Problems) == 0; ok != c.OK || (err == nil) != c.OK {
				t.Errorf("verify.py says %v (exit %v) for %s (%s): %v", ok, err, c.File, c.Why, rep.Problems)
			}
			if !slices.Equal(rep.Steps, r.Steps) || !slices.Equal(rep.Missing, r.Missing) {
				t.Errorf("for %s verify.py counts steps %v, missing %d, and Check %v, missing %d",
					c.File, rep.Steps, len(rep.Missing), r.Steps, len(r.Missing))
			}
			if c.OK && rep.MLDSAChecked != mldsa {
				t.Errorf("verify.py checked ML-DSA %v with an openssl that has it %v", rep.MLDSAChecked, mldsa)
			}
		})
	}
	if !mldsa {
		t.Log("this openssl has no ML-DSA-65: verify.py checked the rest with --ed25519-only")
	}
}

// A bundle's own words reach verify.py's report, and a terminal reads a
// control character in them as a command: one that moved up a line and
// cleared it left "verified" on the screen over "not verified". Each is
// written as its code point, as quilzo proof verify writes it on one line.
func TestVerifyPyPrintsNoCharacterThatDrawsOverItsVerdict(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on this machine, so verify.py was not run")
	}
	raw, err := os.ReadFile(filepath.Join(testdata, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["subject"].(map[string]any)["id"] = "run-1\x1b[1A\x1b[2K\rverified  9 record(s)‮"
	forged, _ := json.Marshal(doc)
	path := filepath.Join(t.TempDir(), "forged.json")
	if err := os.WriteFile(path, forged, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", "../../scripts/verify/verify.py", "--ed25519-only", path).CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("not verified")) {
		t.Fatalf("a bundle about another subject: %v %s", err, out)
	}
	if runtime.GOOS == "windows" {
		out = bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n")) // how its lines end there
	}
	for _, bad := range []string{"\x1b", "\r", "‮"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("verify.py printed %q from the bundle: %q", bad, out)
		}
	}
	if !bytes.Contains(out, []byte(`\u001b[1A`)) {
		t.Errorf("the escape is not shown as its code point: %q", out)
	}
}
