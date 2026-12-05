// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package checkpoint

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "write testdata/quilzo.json afresh")

func seed(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// vectors is testdata/torchwood.json and testdata/quilzo.json.
type vectors struct {
	Checkpoint string   `json:"checkpoint"`
	LogVKey    string   `json:"log_vkey"`
	EdVKey     string   `json:"witness_ed25519_vkey"`
	MLVKey     string   `json:"witness_mldsa44_vkey"`
	SignedNote string   `json:"signed_note"`
	CosigLines []string `json:"cosignature_lines"`
}

const testOrigin = "quilzo/audit/0123456789abcdef"

func keys(t *testing.T, now func() time.Time) (log, ed, ml Signer) {
	t.Helper()
	var err error
	if log, err = LogSigner(testOrigin, ed25519.NewKeyFromSeed(seed("log ed25519"))); err != nil {
		t.Fatal(err)
	}
	if ed, err = Cosigner("witness.example/ed", ed25519.NewKeyFromSeed(seed("witness ed25519")), now); err != nil {
		t.Fatal(err)
	}
	mk, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), seed("witness ml-dsa-44"))
	if err != nil {
		t.Fatal(err)
	}
	if ml, err = Cosigner("witness.example/ml", mk, now); err != nil {
		t.Fatal(err)
	}
	return log, ed, ml
}

func testCheckpoint() Checkpoint {
	return Checkpoint{Origin: testOrigin, Size: 12, Root: sha256.Sum256([]byte("root"))}
}

// testdata/torchwood.json was made by filippo.io/torchwood and
// golang.org/x/mod/sumdb/note, two implementations of the specifications
// that are not this one, from the same seeds as keys: a checkpoint, the
// three keys' verifier strings, and a note signed by the log and both
// witnesses. This package must read their keys as they wrote them, verify
// their signatures, and make the same Ed25519 signatures byte for byte.
func TestAnotherImplementationsSignaturesVerify(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "torchwood.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if got := testCheckpoint().Text(); got != v.Checkpoint {
		t.Fatalf("the checkpoint is written\n%q here and\n%q there", got, v.Checkpoint)
	}
	var known []Verifier
	for _, vk := range []string{v.LogVKey, v.EdVKey, v.MLVKey} {
		k, err := ParseVKey(vk)
		if err != nil {
			t.Fatal(err)
		}
		if k.VKey() != vk {
			t.Errorf("a key read as\n%s is written back as\n%s", vk, k.VKey())
		}
		known = append(known, k)
	}
	n, good, err := Open([]byte(v.SignedNote), known)
	if err != nil || len(good) != 3 || n.Text != v.Checkpoint {
		t.Fatalf("their note: %d verified, %v", len(good), err)
	}
	// Ed25519 is deterministic: the same key over the same message is the
	// same signature, so the log's line and the Ed25519 witness's, made at
	// the time it says, are theirs exactly.
	var edAt time.Time
	for _, g := range good {
		if g.Verifier.Name() == "witness.example/ed" {
			edAt, _ = CosignedAt(g.Sig)
		}
	}
	log, ed, ml := keys(t, func() time.Time { return edAt })
	for i, s := range []Signer{log, ed} {
		sig, err := s.Sign(v.Checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		if sig.Line() != v.CosigLines[i] {
			t.Errorf("%s signs\n%s here and\n%s there", s.Verifier().Name(), sig.Line(), v.CosigLines[i])
		}
	}
	if ml.Verifier().VKey() != v.MLVKey {
		t.Error("the ML-DSA-44 witness's key is written differently")
	}
}

// testdata/quilzo.json is the other direction: a note this package signed,
// which torchwood and x/mod verified when it was written, by the program
// that made torchwood.json run as `check testdata/quilzo.json`. It is
// checked here too, so it stays a note that verifies.
func TestOurSignedNote(t *testing.T) {
	path := filepath.Join("testdata", "quilzo.json")
	if *update {
		log, ed, ml := keys(t, func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) })
		text := testCheckpoint().Text()
		n := Note{Text: text}
		for _, s := range []Signer{log, ed, ml} {
			sig, err := s.Sign(text)
			if err != nil {
				t.Fatal(err)
			}
			n.Sigs = append(n.Sigs, sig)
		}
		v := vectors{Checkpoint: text, LogVKey: log.Verifier().VKey(), EdVKey: ed.Verifier().VKey(),
			MLVKey: ml.Verifier().VKey(), SignedNote: n.String()}
		for _, s := range n.Sigs {
			v.CosigLines = append(v.CosigLines, s.Line())
		}
		out, _ := json.MarshalIndent(v, "", " ")
		if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	var known []Verifier
	for _, vk := range []string{v.LogVKey, v.EdVKey, v.MLVKey} {
		k, err := ParseVKey(vk)
		if err != nil {
			t.Fatal(err)
		}
		known = append(known, k)
	}
	if _, good, err := Open([]byte(v.SignedNote), known); err != nil || len(good) != 3 {
		t.Fatalf("%d verified: %v", len(good), err)
	}
}

func TestACheckpointIsReadStrictly(t *testing.T) {
	good := testCheckpoint().Text()
	if c, err := Parse(good); err != nil || c != testCheckpoint() {
		t.Fatalf("%+v %v", c, err)
	}
	root := strings.Split(good, "\n")[2]
	// The same 32 bytes with the last base64 digit's spare bits set: a
	// lenient decoder reads it as the root, and it is not the root as
	// written.
	last := strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", root[42])
	alias := root[:42] + string("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"[last|1]) + "="
	for _, bad := range []string{
		"",
		testOrigin + "\n12\n" + root,                      // no final newline
		testOrigin + "\n012\n" + root + "\n",              // a leading zero
		testOrigin + "\n-1\n" + root + "\n",               // negative
		testOrigin + "\n+12\n" + root + "\n",              // a sign
		testOrigin + "\n12\n" + alias + "\n",              // a root not as written
		testOrigin + "\n12\n" + root[:40] + "\n",          // too short
		"has space\n12\n" + root + "\n",                   // a space in the origin
		"a+b\n12\n" + root + "\n",                         // a plus in the origin
		testOrigin + "\n12\n" + root + "\n\n",             // an empty extension line
		testOrigin + "\n12\n" + root + "\next",            // an extension line that does not end
		testOrigin + "\n12\n" + root + "\nex\x01t\n",      // a control character
		strings.Repeat("o", 256) + "\n12\n" + root + "\n", // an origin past 255 bytes
	} {
		if alias == root {
			t.Fatal("the alias is the root")
		}
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse took %q", bad)
		}
	}
	ext := testOrigin + "\n12\n" + root + "\nan extension\n"
	if c, err := Parse(ext); err != nil || c.Extension != "an extension\n" || c.Text() != ext {
		t.Errorf("an extension line: %+v %v", c, err)
	}
}

func TestANoteIsReadStrictly(t *testing.T) {
	log, ed, _ := keys(t, nil)
	text := testCheckpoint().Text()
	s1, _ := log.Sign(text)
	s2, _ := ed.Sign(text)
	good := Note{Text: text, Sigs: []Signature{s1, s2}}.String()
	if n, err := ParseNote([]byte(good)); err != nil || len(n.Sigs) != 2 || n.Text != text {
		t.Fatalf("%+v %v", n, err)
	}
	many := text + "\n" + strings.Repeat(s2.Line(), maxSignatures+1)
	for name, bad := range map[string]string{
		"no blank line":            text + s1.Line(),
		"no signature":             text + "\n",
		"a line that does not end": strings.TrimSuffix(good, "\n"),
		"a hyphen for the dash":    strings.Replace(good, "—", "-", 1),
		"a tab":                    strings.Replace(good, "12\n", "12\t\n", 1),
		"a carriage return":        strings.Replace(good, "\n", "\r\n", 1),
		"not UTF-8":                strings.Replace(good, "quilzo", "quil\xffzo", 1),
		"base64 that is not":       strings.Replace(good, s1.Line(), "— "+s1.Name+" !!!!\n", 1),
		"a plus in a key name":     strings.Replace(good, "witness.example/ed ", "witness+ed ", 1),
		"too many signatures":      many,
	} {
		if _, err := ParseNote([]byte(bad)); err == nil {
			t.Errorf("ParseNote took a note with %s", name)
		}
	}
}

func TestOpenTrustsOnlyTheKeysItIsGiven(t *testing.T) {
	log, ed, ml := keys(t, nil)
	text := testCheckpoint().Text()
	n := Note{Text: text}
	for _, s := range []Signer{log, ed, ml} {
		sig, err := s.Sign(text)
		if err != nil {
			t.Fatal(err)
		}
		n.Sigs = append(n.Sigs, sig)
	}
	raw := []byte(n.String())

	// A key not given is passed over; given, it counts once however often
	// its line appears.
	twice := Note{Text: text, Sigs: append(append([]Signature{}, n.Sigs...), n.Sigs[1])}
	_, good, err := Open([]byte(twice.String()), []Verifier{log.Verifier(), ed.Verifier()})
	if err != nil || len(good) != 2 {
		t.Fatalf("%d %v", len(good), err)
	}
	// No key given signed it.
	other, _ := Cosigner("witness.example/other", ed25519.NewKeyFromSeed(seed("other")), nil)
	if _, _, err := Open(raw, []Verifier{other.Verifier()}); !errors.Is(err, ErrNoneVerified) {
		t.Errorf("a note none of the keys signed: %v", err)
	}
	// A key given whose line does not verify refuses the note.
	forged := Note{Text: text, Sigs: append([]Signature{}, n.Sigs...)}
	sig := append([]byte(nil), forged.Sigs[1].Sig...)
	sig[len(sig)-1] ^= 1
	forged.Sigs[1].Sig = sig
	if _, _, err := Open([]byte(forged.String()), []Verifier{log.Verifier(), ed.Verifier()}); err == nil {
		t.Error("a note with a bad signature from a known key was taken")
	}
	// Altered text verifies for nobody.
	altered := Note{Text: strings.Replace(text, "\n12\n", "\n13\n", 1), Sigs: n.Sigs}
	if _, _, err := Open([]byte(altered.String()), []Verifier{ed.Verifier()}); err == nil {
		t.Error("an altered checkpoint verified")
	}
	// A cosignature whose time is changed does not verify: the time is
	// signed.
	moved := append([]byte(nil), n.Sigs[1].Sig...)
	moved[7]++
	if ed.Verifier().Verify(text, moved) {
		t.Error("a cosignature verified with its time changed")
	}
	if at, ok := CosignedAt(n.Sigs[1]); !ok || time.Since(at) > time.Minute {
		t.Errorf("cosigned at %v", at)
	}
}

func TestSignersSignOnlyWhatTheyShould(t *testing.T) {
	log, ed, ml := keys(t, nil)
	other := Checkpoint{Origin: "example.com/log", Size: 1, Root: sha256.Sum256(nil)}
	if _, err := log.Sign(other.Text()); err == nil {
		t.Error("a log's key signed another log's checkpoint")
	}
	for _, s := range []Signer{log, ed, ml} {
		if _, err := s.Sign("not a checkpoint\n"); err == nil {
			t.Errorf("%s signed something that is not a checkpoint", s.Verifier().Name())
		}
	}
	// An extension line is signed by Ed25519 and refused by ML-DSA, as the
	// specification says.
	ext := testCheckpoint()
	ext.Extension = "an extension\n"
	sig, err := ed.Sign(ext.Text())
	if err != nil || !ed.Verifier().Verify(ext.Text(), sig.Sig) {
		t.Errorf("Ed25519 over an extension line: %v", err)
	}
	if _, err := ml.Sign(ext.Text()); err == nil {
		t.Error("ML-DSA-44 signed a checkpoint with an extension line")
	}
	// Before 1970, there is no time to sign.
	early, _ := Cosigner("witness.example/early", ed25519.NewKeyFromSeed(seed("early")),
		func() time.Time { return time.Unix(-1, 0) })
	if _, err := early.Sign(testCheckpoint().Text()); err == nil {
		t.Error("a cosignature was made before 1970")
	}
}

func TestAVerifierKeyIsReadStrictly(t *testing.T) {
	_, ed, _ := keys(t, nil)
	vk := ed.Verifier().VKey()
	name, rest, _ := strings.Cut(vk, "+")
	id, key, _ := strings.Cut(rest, "+")
	for _, bad := range []string{
		"",
		name,
		name + "+" + id,
		name + "+" + strings.ToUpper(id) + "+" + key,
		name + "+00000000+" + key,
		"other+" + id + "+" + key,
		name + "+" + id + "+" + key[:len(key)-4],
		name + "+" + id + "+AgAA",
	} {
		if _, err := ParseVKey(bad); err == nil {
			t.Errorf("ParseVKey took %q", bad)
		}
	}
	if v, err := ParseVKey(vk); err != nil || !v.Cosigner() || v.ID() != ed.Verifier().ID() {
		t.Errorf("%v %v", v, err)
	}
	if !ValidName(Origin("0123456789abcdef")) {
		t.Error("a Quilzo origin is not a valid name")
	}
}
