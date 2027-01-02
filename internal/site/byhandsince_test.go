// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"fmt"
	"testing"

	"github.com/quilzo/quilzo/internal/store"
)

// What somebody typed themselves is accounted for from the history, and what a
// model, a package or an undo put there never is.
func TestByHandSinceAnswersForNobodyElse(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	id := func() string {
		ids, err := PageIDsAt(s, RefDraft)
		if err != nil {
			t.Fatal(err)
		}
		return ids["index"]
	}
	pages := func(words string) map[string]any {
		return map[string]any{"index": map[string]any{"title": words}, "about": map[string]any{"title": "About"}}
	}
	save := func(words, message string, by func(pages map[string]any, message string) error) string {
		t.Helper()
		if err := by(pages(words), message); err != nil {
			t.Fatal(err)
		}
		return id()
	}
	typed := func(pages map[string]any, message string) error {
		n++
		_, _, err := SaveDraftOnce(s, pages, message, message, []string{"index"}, "ana", s.GetRef(RefDraft), fmt.Sprint("press ", n))
		return err
	}
	other := func(pages map[string]any, message string) error {
		_, err := SaveDraft(s, pages, message, "ana")
		return err
	}
	first := save("one", "feature momo-house 1.0.0", other)
	save("two", "words on index", typed)
	third := save("three", "words on index", typed)
	if at := s.GetRef(RefDraft); !ByHandSince(s, at, "index", first) || !ByHandSince(s, at, "index", third) {
		t.Error("their own words are not theirs")
	}
	if at := s.GetRef(RefDraft); ByHandSince(s, at, "index", "") || ByHandSince(s, at, "index", "nothing that was") || ByHandSince(s, at, "nowhere", first) {
		t.Error("it answers for what it cannot know")
	}
	before := id()
	save("filled in", "fill in 1 blank", func(pages map[string]any, message string) error {
		_, _, err := SaveDraftOver(s, pages, message, "ana", s.GetRef(RefDraft), "index")
		return err
	})
	if at := s.GetRef(RefDraft); !ByHandSince(s, at, "index", before) || !ByHandSince(s, at, "index", first) || ByHandSince(s, at, "about", "what it never was") {
		t.Error("what they filled in is not theirs")
	}
	for name, by := range map[string]func() string{
		"a model":                            func() string { return save("four", "assist: shorter", other) },
		"a model that looks like the editor": func() string { return save("five", "assist: words on index", typed) },
		"a package":                          func() string { return save("six", "feature tea 1.0.0", other) },
		"an undo": func() string {
			// Back to what they had typed, which is not what was last noted.
			save("seven", "words on index", typed)
			save("eight", "words on index", typed)
			step, ok, err := LastChange(s, "ana", "index")
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			if _, err := TakeBack(s, step, "took back", "ana", "again"); err != nil {
				t.Fatal(err)
			}
			return id()
		},
	} {
		was := id()
		by()
		last := save("after "+name, "words on index", typed)
		if ByHandSince(s, s.GetRef(RefDraft), "index", was) {
			t.Errorf("what %s wrote is said to be by hand", name)
		}
		if !ByHandSince(s, s.GetRef(RefDraft), "index", last) {
			t.Error("and what came after is not")
		}
	}
}
