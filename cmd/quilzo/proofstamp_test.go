// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/proof"
	"github.com/quilzo/quilzo/internal/timestamp"
)

// `quilzo proof stamp` asks the authority for a token over the bundle's
// head as a checkpoint and adds it to the file, keeping every field the
// file had and naming the authority by its host alone; it stamps neither a
// receipt from before bundles nor a bundle that does not verify, and asks
// no authority for either.
func TestABundleIsStampedByWhoeverHoldsIt(t *testing.T) {
	root := demoStore(t)
	if err := recordE(root, audit.Record{Action: "publish", Resource: "/", Outcome: audit.Success,
		Principal: "dana", Kind: audit.KindHuman, Verified: true,
		Detail: map[string]string{"by": "dana", "commit": "a1b2c3d4e5f6"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "publish.json")
	if err := cmdProof(root, []string{"publish", "a1b2c3d4e5f6", "-o", path}); err != nil {
		t.Fatal(err)
	}
	// A field a later bundle might carry, which stamping must not drop.
	raw, _ := os.ReadFile(path)
	raw = []byte(strings.Replace(string(raw), "{", `{"later": {"kept": true},`, 1))
	if err := os.WriteFile(path, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	asked := ""
	saved := stampRequest
	stampRequest = func(_ *http.Client, tsa, text string) (timestamp.Stamp, error) {
		asked = text
		return timestamp.Stamp{Root: text, Authority: tsa, Token: []byte("a token, as an authority would sign one"),
			RequestedAt: time.Now().UTC().Format(time.RFC3339)}, nil
	}
	t.Cleanup(func() { stampRequest = saved })

	if err := cmdProof(root, []string{"stamp", path, "--tsa", "https://user:secret@tsa.example/stamp"}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	b, err := proof.Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, err := proof.StampedText(b)
	if err != nil || asked != want {
		t.Fatalf("the authority was asked to stamp %q, not the head's checkpoint %q (%v)", asked, want, err)
	}
	if len(b.Timestamps) != 1 || b.Timestamps[0].Authority != "tsa.example" ||
		b.Timestamps[0].Token != base64.StdEncoding.EncodeToString([]byte("a token, as an authority would sign one")) {
		t.Fatalf("the timestamp written: %+v", b.Timestamps)
	}
	if strings.Contains(string(raw), "secret") {
		t.Error("the authority's address was written with its credential")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || string(fields["later"]) == "" {
		t.Errorf("a field stamping does not know was dropped: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 && modesSayWho {
		t.Errorf("the file's mode after stamping: %v %v", info.Mode(), err)
	}
	if r := proof.Check(b, nil, proof.Witnesses{}); !r.OK() || r.Timestamps != 1 {
		t.Errorf("the stamped bundle: %d timestamps, %v", r.Timestamps, r.Problems)
	}
	if err := proofVerify("proof verify", []string{path}); err != nil {
		t.Error(err)
	}

	asked = ""
	b.Entries[0].Entry.Detail["by"] = "somebody else"
	broken, _ := json.Marshal(b)
	brokenPath := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(brokenPath, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdProof(root, []string{"stamp", brokenPath}); err == nil || asked != "" {
		t.Errorf("a bundle that does not verify was stamped (%v), or the authority was asked", err)
	}
	asked = ""
	legacy := map[string]any{"format": proof.LegacyRun, "run": "run-20261205-00000001", "entries": b.Entries,
		"head": b.Head, "keys": b.Keys, "made": b.Made}
	legacyRaw, _ := json.Marshal(legacy)
	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacyPath, legacyRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdProof(root, []string{"stamp", legacyPath}); err == nil || asked != "" {
		t.Errorf("a receipt made before bundles was stamped (%v), or the authority was asked", err)
	}
	var mis errMisused
	if err := cmdProof(root, []string{"stamp"}); err == nil || !errors.As(err, &mis) {
		t.Errorf("stamp with no file: %v", err)
	}
}
