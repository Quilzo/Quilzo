// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"testing"

	"github.com/quilzo/quilzo/internal/store"
)

// What visitors get is a version of its own that says what it was made from,
// and asking twice gives the same one.
func TestWhatVisitorsGetSaysWhatItWasMadeFrom(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	page := func(title string) map[string]any { return map[string]any{"index": map[string]any{"title": title}} }
	if _, err := SaveDraft(s, page("[[your name]]"), "one", "me"); err != nil {
		t.Fatal(err)
	}
	draft := s.GetRef(RefDraft)
	made, err := ForVisitors(s, draft, page(""), map[string]string{"card": "x"})
	if err != nil || made == draft {
		t.Fatal(made, err)
	}
	if again, err := ForVisitors(s, draft, page(""), map[string]string{"card": "x"}); err != nil || again != made {
		t.Errorf("asked twice it is %s and %s, %v", made, again, err)
	}
	if other, err := ForVisitors(s, draft, page(""), nil); err != nil || other == made {
		t.Errorf("with another note beside it it is the same one: %v", err)
	}
	if s.GetRef(RefDraft) != draft || s.GetRef(RefLive) != "" {
		t.Error("asking what visitors get moved something")
	}
	if MadeFrom(s, made) != draft || MadeFrom(s, draft) != draft || MadeFrom(s, "") != "" {
		t.Error("it does not say what it was made from")
	}
	if said, err := Note(s, made, "card"); err != nil || said != "x" {
		t.Errorf("beside it stands %q, %v", said, err)
	}
	if said, err := Note(s, "", "card"); err != nil || said != "" {
		t.Errorf("nothing says %q, %v", said, err)
	}
}
