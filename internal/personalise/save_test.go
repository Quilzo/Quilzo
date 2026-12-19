// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package personalise

import (
	"errors"
	"path/filepath"
	"testing"
)

// The admin and the command line each read the rules and wrote back what
// they had read, so a rule added from one while the other was saving was
// lost. The later is refused, and the earlier kept.
func TestRulesAreNotSavedOverAChangeMadeSinceTheyWereRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "personalise.json")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a := rule(Condition{Field: Campaign, Values: []string{"newsletter"}})
	a.Name = "news"
	if err := first.Put(a); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, first); err != nil {
		t.Fatal(err)
	}
	b := rule(Condition{Field: Device, Values: []string{"phone"}})
	b.Name = "phones"
	if err := second.Put(b); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, second); !errors.Is(err, ErrChanged) {
		t.Fatalf("rules saved over a change made since they were read: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Get("news"); !ok {
		t.Error("the earlier change was written over")
	}
}
