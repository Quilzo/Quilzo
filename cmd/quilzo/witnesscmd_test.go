// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/out"
)

// `quilzo witness keygen` writes a witness's two keys where only its owner
// reads them, never over a file that is there, and under a name a note can
// carry; vkey gives the keys back as logs and verifiers are given them.
func TestAWitnesssKeysAreMade(t *testing.T) {
	if w == nil {
		w = out.New(false)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "w.key")
	if err := witnessKeygen([]string{"witness.example/w1", path}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 && modesSayWho {
		t.Fatalf("the key file: %v %v", info.Mode(), err)
	}
	signers, err := loadWitnessKey(path)
	if err != nil || len(signers) != 2 {
		t.Fatalf("%d keys: %v", len(signers), err)
	}
	for _, vk := range vkeys(signers) {
		v, err := checkpoint.ParseVKey(vk)
		if err != nil || !v.Cosigner() || v.Name() != "witness.example/w1" {
			t.Errorf("%s: %v", vk, err)
		}
	}
	if err := witnessVKey([]string{path}); err != nil {
		t.Error(err)
	}
	if err := witnessKeygen([]string{"witness.example/w1", path}); err == nil {
		t.Error("a key file was written over")
	}
	var mis errMisused
	for _, args := range [][]string{{"has space", filepath.Join(dir, "a")}, {"a+b", filepath.Join(dir, "b")}, {"only-a-name"}} {
		if err := witnessKeygen(args); !errors.As(err, &mis) {
			t.Errorf("keygen %q: %v", args, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "not.key"), []byte(`{"format":"something-else/1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadWitnessKey(filepath.Join(dir, "not.key")); err == nil {
		t.Error("a file that is not a witness's keys was read as one")
	}
	// serve is given logs' keys, not witnesses'.
	if _, err := witnessFrom(path, vkeys(signers)[:1], filepath.Join(dir, "state.json")); !errors.As(err, &mis) {
		t.Errorf("a witness's key as a log's: %v", err)
	}
	if err := witnessServe([]string{"--key", path}); !errors.As(err, &mis) {
		t.Errorf("serve without logs or state: %v", err)
	}
	if err := witnessShow([]string{"--state", filepath.Join(dir, "none.json")}); err == nil {
		t.Error("show of a state file that is not there")
	}
}
