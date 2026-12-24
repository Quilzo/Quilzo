// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/store"
)

// recordInDraft writes a record against the draft and moves the draft onto
// it, as a record write does.
func recordInDraft(t *testing.T, s *store.Store, coll string,
	fields map[string]any) collection.Record {

	t.Helper()
	c, err := s.GetCommit(s.GetRef(RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	tree, rec, err := collection.Put(s, c.Tree, coll, collection.Record{Fields: fields},
		time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cid, err := s.PutCommit(store.Commit{Tree: tree, Parents: []string{s.GetRef(RefDraft)},
		Message: "a record", Author: "dana", At: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRef(RefDraft, cid); err != nil {
		t.Fatal(err)
	}
	return rec
}

func treeOf(t *testing.T, s *store.Store, ref string) string {
	t.Helper()
	c, err := s.GetCommit(s.GetRef(ref))
	if err != nil {
		t.Fatal(err)
	}
	return c.Tree
}

// No writer of the page set writes a page where the records are, and one
// refused leaves the record, the pages and the draft as they were.
//
// Before, every one of these was written. A page at the record's own path
// was read as the record, and the next save of any page carried its fields
// forward as the record's, with its id and times gone. A page at
// data/users/hello was listed and counted as a user, and one at a sec_
// path made a collection no record writer may write. A page called data
// was refused as "is a blob, not a tree", which says nothing a person can
// act on.
func TestNoPageIsWrittenWhereTheRecordsAre(t *testing.T) {
	s := newStore(t)
	first, err := SaveDraft(s, map[string]any{"index": page("Home")}, "first", "dana")
	if err != nil {
		t.Fatal(err)
	}
	rec := recordInDraft(t, s, "users", map[string]any{"email": "a@example.com"})
	current := s.GetRef(RefDraft)

	writers := []struct {
		name  string
		write func(pages map[string]any) error
	}{
		{"SaveDraft", func(p map[string]any) error {
			_, err := SaveDraft(s, p, "w", "dana")
			return err
		}},
		{"SaveDraftFrom", func(p map[string]any) error {
			_, err := SaveDraftFrom(s, p, "w", "dana", current)
			return err
		}},
		{"SaveDraftOver", func(p map[string]any) error {
			_, _, err := SaveDraftOver(s, p, "w", "dana", current)
			return err
		}},
		// Read before the record landed, so the write is merged with it.
		{"SaveDraftOver, merging", func(p map[string]any) error {
			_, _, err := SaveDraftOver(s, p, "w", "dana", first)
			return err
		}},
		{"CommitOnto", func(p map[string]any) error {
			_, err := CommitOnto(s, p, "w", "dana", current)
			return err
		}},
	}
	names := []string{
		collection.Path("users", rec.ID),
		"data/users/hello",
		collection.Path("sec_control", "abcdef0123456789abcdef0123456789"),
		"data/users",
		"data",
	}
	for _, w := range writers {
		for _, name := range names {
			pages, err := PagesAt(s, RefDraft)
			if err != nil {
				t.Fatal(err)
			}
			pages[name] = map[string]any{"title": "a page",
				"fields": map[string]any{"email": "someone-else@example.com"}}
			err = w.write(pages)
			if err == nil || !strings.Contains(err.Error(), "where the site's records are kept") {
				t.Errorf("%s wrote a page called %s: %v", w.name, name, err)
			}
			if s.GetRef(RefDraft) != current {
				t.Fatalf("%s moved the draft for a page called %s", w.name, name)
			}
		}
	}

	check := func(ref string) {
		t.Helper()
		tree := treeOf(t, s, ref)
		got, err := collection.Get(s, tree, "users", rec.ID)
		if err != nil || got.ID != rec.ID || got.Fields["email"] != "a@example.com" ||
			got.Created != rec.Created {
			t.Errorf("%s: the record is not as it was written: %+v, %v", ref, got, err)
		}
		if names, _ := collection.Names(s, tree); len(names) != 1 || names[0] != "users" {
			t.Errorf("%s: the collections are %v, not users alone", ref, names)
		}
		if _, n, _ := collection.List(s, tree, "users", collection.Query{}); n != 1 {
			t.Errorf("%s: users lists %d records, not 1", ref, n)
		}
		pages, err := PagesAt(s, ref)
		if err != nil || len(pages) != 1 || pages["index"] == nil {
			t.Errorf("%s: the pages are %v, %v", ref, pages, err)
		}
	}
	check(RefDraft)

	// An ordinary save afterwards, which carries the records across, and a
	// publish of it.
	pages, err := PagesAt(s, RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["index"] = page("Home, rewritten")
	cid, err := SaveDraft(s, pages, "an ordinary edit", "dana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(s, cid); err != nil {
		t.Fatal(err)
	}
	check(RefDraft)
	check(RefLive)
}

// A page called data on a store with no records yet is refused too. It was
// written, and then every record write after it was refused, since the
// entry the records go under was a page.
func TestAPageCalledDataIsRefusedBeforeAnyRecordExists(t *testing.T) {
	s := newStore(t)
	if _, err := SaveDraft(s, map[string]any{"index": page("Home"), "data": page("Data")},
		"first", "dana"); err == nil {
		t.Fatal("a page called data was written")
	}
	if _, err := SaveDraft(s, map[string]any{"index": page("Home")}, "first", "dana"); err != nil {
		t.Fatal(err)
	}
	recordInDraft(t, s, "users", map[string]any{"email": "a@example.com"})
}

// A page left under data/ by a store from before the rule is refused with
// the set it is in, by name, and moving it out of data/ lets the save
// through. Carried forward, it would sit beside the records' own branch.
func TestAPageLeftUnderDataIsMovedOutToSave(t *testing.T) {
	s := newStore(t)
	// As such a store holds it: one key of the root tree beside the others,
	// which PutTree holds to the path rule alone.
	home, err := s.PutBlob(page("Home"))
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.PutBlob(page("An old page"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := s.PutTree(map[string]string{"index": home, "data/users/hello": old})
	if err != nil {
		t.Fatal(err)
	}
	cid, err := s.PutCommit(store.Commit{Tree: tree, Message: "from before",
		Author: "dana", At: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRef(RefDraft, cid); err != nil {
		t.Fatal(err)
	}
	// A page, whatever its address looks like. It was read as a user, for
	// having an address that begins as a user's does.
	if _, n, _ := collection.List(s, tree, "users", collection.Query{}); n != 0 {
		t.Errorf("the old page is read as a user (%d)", n)
	}

	pages, err := PagesAt(s, RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["about"] = page("About")
	if _, err := SaveDraft(s, pages, "an edit", "dana"); err == nil ||
		!strings.Contains(err.Error(), `"data/users/hello"`) {
		t.Fatalf("a save carrying a page under data/ went through, or did not "+
			"name it: %v", err)
	}

	pages["old/users/hello"] = pages["data/users/hello"]
	delete(pages, "data/users/hello")
	if _, err := SaveDraft(s, pages, "move the old page out of data/", "dana"); err != nil {
		t.Fatal(err)
	}
	after, err := PagesAt(s, RefDraft)
	if err != nil || len(after) != 3 || after["old/users/hello"] == nil {
		t.Errorf("the pages after the move are %v, %v", after, err)
	}
	if _, n, _ := collection.List(s, treeOf(t, s, RefDraft), "users", collection.Query{}); n != 0 {
		t.Errorf("the moved page is still read as a user (%d)", n)
	}
}
