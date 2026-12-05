// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package proof

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
)

// The files in scripts/verify/testdata pin the format. Each is checked by
// Check and, where Python and openssl are on the machine, by verify.py, and
// both must give the verdict expected.json gives it. They were written once
// by `go test ./internal/proof -run TestWriteFixtures -update` and are not
// rewritten: a change that stops one verifying is a change to the format,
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
	Unreadable bool   `json:"unreadable,omitempty"`
	Why        string `json:"why"`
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
	write := func(name string, v any) {
		t.Helper()
		b, err := json.MarshalIndent(v, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(testdata, name), append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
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
	}
	for name, b := range good {
		write(name, b)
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
		out := bytes.Replace(text, []byte(from), []byte(to), 1)
		if err := os.WriteFile(filepath.Join(testdata, name), out, 0o644); err != nil {
			t.Fatal(err)
		}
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
	write("expected.json", cases)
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
	if len(cases) < 32 {
		t.Fatalf("expected.json lists %d cases", len(cases))
	}
	python, pyErr := exec.LookPath("python3")
	_, sslErr := exec.LookPath("openssl")
	mldsa := false
	if sslErr == nil {
		out, _ := exec.Command("openssl", "list", "-signature-algorithms").Output()
		mldsa = bytes.Contains(out, []byte("ML-DSA-65"))
	}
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
			if c.Unreadable {
				if err == nil && keyErr == nil {
					t.Errorf("Read took %s (%s)", c.File, c.Why)
				}
			} else if err != nil || keyErr != nil {
				t.Fatal(err, keyErr)
			} else if r := Check(b, keys); r.OK() != c.OK {
				t.Errorf("Check says %v for %s (%s): %v", r.OK(), c.File, c.Why, r.Problems)
			}

			if pyErr != nil || sslErr != nil {
				t.Skip("python3 or openssl is not on this machine, so verify.py was not run")
			}
			args := []string{"../../scripts/verify/verify.py", "--json", filepath.Join(testdata, c.File)}
			if c.Keys != "" {
				args = append(args, "--keys", filepath.Join(testdata, c.Keys))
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
			}
			if jerr := json.Unmarshal(out, &rep); jerr != nil {
				t.Fatalf("verify.py said nothing readable: %v %s", err, out)
			}
			if ok := len(rep.Problems) == 0; ok != c.OK || (err == nil) != c.OK {
				t.Errorf("verify.py says %v (exit %v) for %s (%s): %v", ok, err, c.File, c.Why, rep.Problems)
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
