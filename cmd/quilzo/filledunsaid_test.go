// SPDX-FileCopyrightText: 2027 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"html"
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
	_, _, page := r.get("/review")
	shown, asked := shownNow.FindStringSubmatch(page), leftOpen.FindAllStringSubmatch(page, -1)
	if shown == nil || len(asked) == 0 {
		t.Fatalf("nothing is asked: %.400s", wordsIn(page))
	}
	form := url.Values{"shown": {shown[1]}}
	for i, w := range asked {
		form.Add("what", html.UnescapeString(w[1]))
		form.Set(fmt.Sprint("value", i), "Known to them")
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
	if code, _, page := r.press("/publish", form); code != http.StatusUnprocessableEntity || wrongly(page) {
		t.Errorf("with no room for the note: %d %.700s", code, wordsIn(page))
	}
	code, _, page := r.get("/review")
	if code != http.StatusOK || wrongly(page) {
		t.Errorf("looked at again: %d %.700s", code, wordsIn(page))
	}
	if shown = shownNow.FindStringSubmatch(page); shown == nil {
		t.Fatalf("it cannot be published: %.400s", wordsIn(page))
	}
	if code, _, page := r.press("/publish", url.Values{"shown": {shown[1]}}); code != http.StatusUnprocessableEntity || !strings.Contains(wordsIn(page), "could not be written down, so nothing was published") {
		t.Errorf("published without the note: %d %.700s", code, wordsIn(page))
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Open it") {
		t.Errorf("with room again: %d %.700s", code, said)
	}
	idx, err := loadProvenance(filepath.Join(dir, ".quilzo"))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pageHashes(storeOf(t, dir), "live")
	if err != nil || len(ids) == 0 {
		t.Fatal(err, len(ids))
	}
	for name, id := range ids {
		if got, ok := idx.Get(name); !ok || got.ContentHash != id {
			t.Errorf("who wrote %s is not written down: %+v", name, got)
		}
	}
	if _, _, page := newTab(t, r.ready.Site).get("/"); strings.Contains(wordsIn(page), "[[") {
		t.Error("a question is on the page for visitors")
	}
}
