// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package experiment

import (
	"errors"
	"path/filepath"
	"testing"
)

// The admin and the command line each read the set and wrote back what they
// had read, so a change made from one while the other was saving was lost.
// The later is refused, and the earlier kept.
func TestASetIsNotSavedOverAChangeMadeSinceItWasRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "experiments.json")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Put(pricing); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, first); err != nil {
		t.Fatal(err)
	}
	other := pricing
	other.Name, other.Running = "pricing-headline", false
	if err := second.Put(other); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, second); !errors.Is(err, ErrChanged) {
		t.Fatalf("a set saved over a change made since it was read: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Get("pricing-cta"); !ok {
		t.Error("the earlier change was written over")
	}
	// Saved again from the set that saved, it is one history.
	if err := first.Put(other); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, first); err != nil {
		t.Errorf("a set saved twice is refused the second time: %v", err)
	}
}
