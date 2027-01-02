// SPDX-FileCopyrightText: 2027 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What somebody filled in is theirs, also when the disk took the page and had
// no room left for the note of who wrote it. They were told that nothing says
// who wrote their pages, and had to tick that they had read them.
func TestWhatWasFilledInIsTheirsWithoutTheNoteOfIt(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	asked := r.questions()
	if len(asked) == 0 {
		t.Fatal("nothing is asked")
	}

	// No note can be written while a folder has the name of its lock.
	lock := filepath.Join(dir, ".quilzo", "provenance.json.lock")
	if err := os.Remove(lock); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	wrongly := func(page string) bool {
		return strings.Contains(wordsIn(page), "Nothing says who wrote") || strings.Contains(page, `name="reason"`)
	}
	for _, q := range asked {
		r.answers(q, "Known to them")
	}
	if left := r.questions(); len(left) >= len(asked) {
		t.Fatalf("nothing was filled in: %v", left)
	}
	code, _, page := r.get("/review")
	if code != http.StatusOK || wrongly(page) {
		t.Errorf("looked at again: %d %.700s", code, wordsIn(page))
	}
	shown := shownNow.FindStringSubmatch(page)
	if shown == nil {
		t.Fatalf("it cannot be published: %.400s", wordsIn(page))
	}
	if code, _, page := r.press("/publish", url.Values{"shown": {shown[1]}}); code != http.StatusUnprocessableEntity || !strings.Contains(wordsIn(page), "could not be written down, so nothing went online") {
		t.Errorf("published without the note: %d %.700s", code, wordsIn(page))
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("with room again: %d %.700s", code, said)
	}
	idx, err := loadProvenance(filepath.Join(dir, ".quilzo"))
	if err != nil {
		t.Fatal(err)
	}
	// Of their own pages, and of what visitors get of them.
	for _, of := range []string{"draft", "live"} {
		ids, err := pageHashes(storeOf(t, dir), of)
		if err != nil || len(ids) == 0 {
			t.Fatal(of, err, len(ids))
		}
		for name, id := range ids {
			if got, ok := idx.Get(name); !ok || !got.Of(id) {
				t.Errorf("who wrote %s, %s, is not written down: %+v", name, of, got)
			}
		}
	}
	if _, _, page := newTab(t, r.ready.Site).get("/"); strings.Contains(wordsIn(page), "[[") {
		t.Error("a question is on the page for visitors")
	}
}
