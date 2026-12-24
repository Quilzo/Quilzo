// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func noted(t *testing.T) (*Store, string) {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	if err := st.Put(Submission{ID: id, Form: "contact", At: time.Now().Unix(), Values: map[string]string{"message": "Hello"}}); err != nil {
		t.Fatal(err)
	}
	return st, id
}

// A note is kept beside what was sent, once for each thing a job says, and
// is gone with it.
func TestANoteIsKeptBesideWhatWasSent(t *testing.T) {
	st, id := noted(t)
	for _, n := range []Note{
		{By: "helper", Label: "Draft reply", Text: "First try", Reply: true},
		{By: "helper", Label: "draft  reply", Text: "Second try", Reply: true},
		{By: "sorter", Label: "Draft reply", Text: "Another job's", Reply: true},
	} {
		if err := st.Note("contact", id, n); err != nil {
			t.Fatal(err)
		}
	}
	s, err := st.Get("contact", id)
	if err != nil || len(s.Notes) != 2 || s.Notes[0].Text != "Second try" || s.Notes[0].At == 0 || s.Values["message"] != "Hello" {
		t.Fatalf("%+v, %v", s, err)
	}
	for name, n := range map[string]Note{
		"nobody's": {Label: "x", Text: "x"}, "no label": {By: "helper", Text: "x"}, "nothing said": {By: "helper", Label: "x", Text: " \x00 "},
		"a long label": {By: "helper", Label: strings.Repeat("x", MaxNoteLabel+1), Text: "x"},
		"a long text":  {By: "helper", Label: "x", Text: strings.Repeat("x", MaxNoteText+1)},
	} {
		if err := st.Note("contact", id, n); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
	for i := len(s.Notes); i < MaxNotes; i++ {
		if err := st.Note("contact", id, Note{By: "helper", Label: fmt.Sprint("note ", i), Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Note("contact", id, Note{By: "helper", Label: "one more", Text: "x"}); err == nil {
		t.Error("notes have no end")
	}
	if err := st.Delete("contact", id); err != nil {
		t.Fatal(err)
	}
	if err := st.Note("contact", id, Note{By: "helper", Label: "late", Text: "x"}); err == nil {
		t.Error("a note was written beside what was erased")
	}
	if _, err := st.Get("contact", id); err == nil {
		t.Error("the answers came back with a note")
	}
}

// Somebody's answers erased while jobs write beside them stay erased, and
// two jobs writing at once both have their say.
func TestNotesAndErasingDoNotUndoEachOther(t *testing.T) {
	st, id := noted(t)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			if err := st.Note("contact", id, Note{By: fmt.Sprint("job", i), Label: "x", Text: "x"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if s, _ := st.Get("contact", id); len(s.Notes) != 6 {
		t.Errorf("%d of 6 notes are left", len(s.Notes))
	}
	for i := range 20 {
		wg.Go(func() { _ = st.Note("contact", id, Note{By: "late", Label: fmt.Sprint(i % 2), Text: "x"}) })
		if i == 10 {
			wg.Go(func() {
				if err := st.Delete("contact", id); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	if _, err := st.Get("contact", id); err == nil {
		t.Error("a note put erased answers back")
	}
}
