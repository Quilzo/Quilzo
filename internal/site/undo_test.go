// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/quilzo/quilzo/internal/store"
)

type undoSite struct {
	t *testing.T
	s *store.Store
}

func (u undoSite) save(who, page, json_ string) {
	u.t.Helper()
	pages := map[string]any{}
	if draftHead(u.s) != "" {
		have, err := PagesAt(u.s, draftHead(u.s))
		if err != nil {
			u.t.Fatal(err)
		}
		pages = maps.Clone(have)
	}
	var body any
	if err := json.Unmarshal([]byte(json_), &body); err != nil {
		u.t.Fatal(err)
	}
	pages[page] = body
	if _, err := SaveDraft(u.s, pages, "edit "+page, who); err != nil {
		u.t.Fatal(err)
	}
}

func (u undoSite) is(page, json_ string) {
	u.t.Helper()
	have, err := PagesAt(u.s, RefDraft)
	if err != nil {
		u.t.Fatal(err)
	}
	b, _ := json.Marshal(have[page])
	if string(b) != json_ {
		u.t.Errorf("%s is %s, and not %s", page, b, json_)
	}
}

// asked is the one page, or any when it is "".
func asked(page string) []string {
	if page == "" {
		return nil
	}
	return []string{page}
}

func (u undoSite) back(who, page string) bool {
	u.t.Helper()
	st, ok, err := LastChange(u.s, who, asked(page)...)
	if err != nil {
		u.t.Fatal(err)
	}
	if ok {
		if _, err := TakeBack(u.s, st, "undo", who, ""); err != nil {
			u.t.Fatal(err)
		}
	}
	return ok
}

func (u undoSite) again(who, page string) bool {
	u.t.Helper()
	st, ok, err := LastUndone(u.s, who, asked(page)...)
	if err != nil {
		u.t.Fatal(err)
	}
	if ok {
		if _, err := TakeBack(u.s, st, "redo", who, ""); err != nil {
			u.t.Fatal(err)
		}
	}
	return ok
}

func undoing(t *testing.T) undoSite {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return undoSite{t, s}
}

func TestUndoGoesBackAndForthOneChangeAtATime(t *testing.T) {
	u := undoing(t)
	u.save("ann", "index", `{"title":"one"}`)
	u.save("ann", "index", `{"title":"two"}`)
	u.save("ann", "index", `{"title":"three"}`)
	u.back("ann", "index")
	u.is("index", `{"title":"two"}`)
	u.back("ann", "index")
	u.is("index", `{"title":"one"}`)
	u.again("ann", "index")
	u.is("index", `{"title":"two"}`)
	u.again("ann", "index")
	u.is("index", `{"title":"three"}`)
	if u.again("ann", "index") {
		t.Error("there was something left to put back")
	}
	u.back("ann", "index")
	u.is("index", `{"title":"two"}`)
	// A new change after going back is the end of what could be put back.
	u.save("ann", "index", `{"title":"four"}`)
	if u.again("ann", "index") {
		t.Error("a change was put back over a newer one")
	}
	u.back("ann", "index")
	u.is("index", `{"title":"two"}`)
	u.back("ann", "index")
	u.is("index", `{"title":"one"}`)
	u.back("ann", "index") // The page was not there before.
	u.is("index", `null`)
	if u.back("ann", "index") {
		t.Error("undo went back past the first change")
	}
	u.again("ann", "index")
	u.is("index", `{"title":"one"}`)
}

func TestUndoLeavesWhatOthersDidAlone(t *testing.T) {
	u := undoing(t)
	is := func(a, b string) string {
		return `{"sections":[{"id":"a","prose":{"title":"` + a + `"}},{"id":"b","prose":{"title":"` + b + `"}}],"title":"T"}`
	}
	u.save("ann", "index", is("a1", "b1"))
	u.save("ann", "about", `{"title":"about"}`)
	u.save("ann", "index", is("a2", "b1"))
	u.save("bob", "index", is("a2", "b2"))
	u.save("ann", "about", `{"title":"about us"}`)
	if !u.back("ann", "index") {
		t.Fatal("ann had nothing to take back")
	}
	u.is("index", is("a1", "b2"))
	u.is("about", `{"title":"about us"}`)
	u.back("ann", "")
	u.is("about", `{"title":"about"}`)
	// Bob writes the words Ann changed: her undo would take his with it.
	u.save("ann", "index", is("a3", "b2"))
	u.save("bob", "index", is("a4", "b2"))
	st, ok, err := LastChange(u.s, "ann", "index")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := TakeBack(u.s, st, "undo", "ann", ""); !errors.Is(err, ErrChangedSince) {
		t.Errorf("undoing over somebody else's words: %v", err)
	}
	u.is("index", is("a4", "b2"))
}

func TestUndoIsThereAfterAPublish(t *testing.T) {
	u := undoing(t)
	u.save("ann", "index", `{"title":"one"}`)
	u.save("ann", "index", `{"title":"two"}`)
	if _, err := Publish(u.s, u.s.GetRef(RefDraft)); err != nil {
		t.Fatal(err)
	}
	u.back("ann", "index")
	u.is("index", `{"title":"one"}`)
	if live, _ := PagesAt(u.s, RefLive); live["index"].(map[string]any)["title"] != "two" {
		t.Error("an undo changed what is live")
	}
}

// A part a page shows from elsewhere is changed on that page too, so an undo
// there finds it, and only there and only once.
func TestUndoIsOfThePagesAskedAbout(t *testing.T) {
	u := undoing(t)
	u.save("ann", "index", `{"title":"one"}`)
	u.save("ann", "hours", `{"title":"nine"}`)
	u.save("ann", "hours", `{"title":"ten"}`)
	st, ok, err := LastChange(u.s, "ann", "index", "hours")
	if err != nil || !ok || strings.Join(st.Pages, " ") != "hours" {
		t.Fatal(st, ok, err)
	}
	if _, err := TakeBack(u.s, st, "undo", "ann", ""); err != nil {
		t.Fatal(err)
	}
	u.is("hours", `{"title":"nine"}`)
	// How the part began is not taken back from a page that shows it.
	if st, ok, err = LastChange(u.s, "ann", "index", "hours"); err != nil || !ok || strings.Join(st.Pages, " ") != "index" {
		t.Error(st, ok, err)
	}
	// Both at once, taken back on one of them, waits on the other.
	pages, _ := PagesAt(u.s, RefDraft)
	pages["index"], pages["hours"] = map[string]any{"title": "two"}, map[string]any{"title": "eleven"}
	if _, err := SaveDraft(u.s, pages, "both", "ann"); err != nil {
		t.Fatal(err)
	}
	u.back("ann", "index")
	u.is("index", `{"title":"one"}`)
	u.is("hours", `{"title":"eleven"}`)
	u.again("ann", "index")
	u.is("index", `{"title":"two"}`)
	u.back("ann", "hours")
	u.is("index", `{"title":"two"}`)
	u.is("hours", `{"title":"nine"}`)
	u.again("ann", "hours")
	u.is("hours", `{"title":"eleven"}`)
}

// The same press asked for twice, even at once, is one change.
func TestAPressIsDoneOnce(t *testing.T) {
	u := undoing(t)
	u.save("ann", "index", `{"title":"one"}`)
	read := u.s.GetRef(RefDraft)
	var wg sync.WaitGroup
	var twice atomic.Int32
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := SaveDraftOnce(u.s, map[string]any{"index": map[string]any{"title": "two"}}, "edit", "", nil, "ann", read, "a-mark")
			var before *PressedBefore
			if errors.As(err, &before) && before.Commit != "" {
				twice.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if twice.Load() != 3 {
		t.Errorf("%d of four were told it was done", twice.Load())
	}
	if c, err := u.s.GetCommit(u.s.GetRef(RefDraft)); err != nil || len(c.Parents) != 1 || c.Parents[0] != read {
		t.Error("it was done more than once")
	}
	// Somebody else's mark is not theirs.
	if Pressed(u.s, "bob", "a-mark") != "" || Pressed(u.s, "ann", "") != "" {
		t.Error("a press was taken for another")
	}
}
