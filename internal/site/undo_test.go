// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"encoding/json"
	"errors"
	"maps"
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

func (u undoSite) back(who, page string) bool {
	u.t.Helper()
	st, ok, err := LastChange(u.s, who, page)
	if err != nil {
		u.t.Fatal(err)
	}
	if ok {
		if _, err := TakeBack(u.s, st, "undo", who); err != nil {
			u.t.Fatal(err)
		}
	}
	return ok
}

func (u undoSite) again(who, page string) bool {
	u.t.Helper()
	st, ok, err := LastUndone(u.s, who, page)
	if err != nil {
		u.t.Fatal(err)
	}
	if ok {
		if _, err := TakeBack(u.s, st, "redo", who); err != nil {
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
	if _, err := TakeBack(u.s, st, "undo", "ann"); !errors.Is(err, ErrChangedSince) {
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
