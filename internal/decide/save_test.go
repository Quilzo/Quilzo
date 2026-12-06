// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package decide

import (
	"errors"
	"path/filepath"
	"testing"
)

// The admin and the command line each read the deciders and wrote back what
// they had read, so one removed from one while the other was saving came
// back. The later is refused, and the earlier kept.
func TestDecidersAreNotSavedOverAChangeMadeSinceTheyWereRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deciders.json")
	s := &Set{}
	if err := s.Put(triage); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Remove(triage.Name)
	if err := Save(path, first); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, second); !errors.Is(err, ErrChanged) {
		t.Fatalf("deciders saved over a change made since they were read: %v", err)
	}
	if again, _ := Load(path); len(again.Deciders) != 0 {
		t.Error("the decider removed came back")
	}
}
