// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// No door a page comes in by writes one named where the records are, and
// the record such a page would have collided with stays as it was.
//
// Each was written before store.CheckPageName: an import whose export had a
// key data/users/<shard>/<id> replaced what that record said, and the next
// save of any page made it permanent.
func TestNoDoorWritesAPageWhereTheRecordsAre(t *testing.T) {
	root, _ := concurrentRig(t)
	if err := runCmd(t, root, "records", "add", "users", "email=a@example.com"); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	draftTree := func() string {
		t.Helper()
		c, err := s.GetCommit(s.GetRef(site.RefDraft))
		if err != nil {
			t.Fatal(err)
		}
		return c.Tree
	}
	recs, _, err := collection.List(s, draftTree(), "users", collection.Query{})
	if err != nil || len(recs) != 1 {
		t.Fatalf("the fixture is wrong: %d users, %v", len(recs), err)
	}
	rec := recs[0]
	at := collection.Path("users", rec.ID)
	refused := func(door string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "where the site's records are kept") {
			t.Errorf("%s wrote a page where the records are: %v", door, err)
		}
	}

	// quilzo import, of an export whose pages.json has the names as keys.
	export := fileOf(t, "pages.json", `{"about": {"title": "About"},
		"data": {"title": "Data"},
		"`+at+`": {"title": "T", "email": "someone-else@example.com"}}`)
	err = cmdImport(root, []string{export})
	refused("import", err)
	var blocked errBlocked
	if !errors.As(err, &blocked) || !strings.Contains(err.Error(), "--prefix") {
		t.Errorf("the import was not refused with the way round it: %v", err)
	}
	if err := cmdImport(root, []string{"--dry-run", export}); err == nil {
		t.Error("--dry-run reported pages the import would refuse")
	}
	if names := draftNames(t, root); len(names) != 1 {
		t.Fatalf("a refused import wrote: %v", names)
	}

	// quilzo add, quilzo move, and write_page over MCP.
	refused("add", cmdAdd(root, []string{at + "=" + fileOf(t, "p.json", `{"title":"T"}`)}))
	err = cmdMove(root, []string{"index", "data/index"})
	refused("move", err)
	var misused errMisused
	if !errors.As(err, &misused) {
		t.Errorf("move into data/ is not refused as a misuse: %v", err)
	}
	srv := buildMCP(root, s, asAdmin("rae"), t.TempDir())
	if _, ref := callTool(t, srv, "quilzo_write", "write_page", map[string]any{
		"page": "data/users/hello", "fields": map[string]any{"title": "T"}}); ref == nil ||
		!strings.Contains(ref.Message, "where the site's records are kept") {
		t.Errorf("write_page wrote a page under data/: %+v", ref)
	}

	if names := draftNames(t, root); len(names) != 1 || names[0] != "index" {
		t.Errorf("the draft's pages are %v", names)
	}
	got, err := collection.Get(s, draftTree(), "users", rec.ID)
	if err != nil || got.Fields["email"] != "a@example.com" || got.Created != rec.Created {
		t.Errorf("the record is not as it was written: %+v, %v", got, err)
	}

	// With --prefix the same export is written, out of data/.
	if err := cmdImport(root, []string{"--prefix", "old/", export}); err != nil {
		t.Fatal(err)
	}
	if names := draftNames(t, root); len(names) != 4 {
		t.Errorf("the draft's pages after an import with --prefix are %v", names)
	}
	if _, n, _ := collection.List(s, draftTree(), "users", collection.Query{}); n != 1 {
		t.Errorf("users lists %d records after the import, not 1", n)
	}
}

// A page left under data/ by a store from before the rule refuses each save
// of the pages, by name, and quilzo move takes it out of data/, after which
// they save again.
func TestAPageLeftUnderDataIsMovedOutWithMove(t *testing.T) {
	root, _ := concurrentRig(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	// As such a store holds it: one key of the root tree beside index, which
	// PutTree holds to the path rule alone.
	draft := s.GetRef(site.RefDraft)
	c, err := s.GetCommit(draft)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := s.GetTree(c.Tree)
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.PutBlob(map[string]any{"title": "An old page"})
	if err != nil {
		t.Fatal(err)
	}
	entries["data/users/hello"] = old
	tree, err := s.PutTree(entries)
	if err != nil {
		t.Fatal(err)
	}
	cid, err := s.PutCommit(store.Commit{Tree: tree, Parents: []string{draft},
		Message: "from before the rule", Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRef(site.RefDraft, cid); err != nil {
		t.Fatal(err)
	}

	page := fileOf(t, "about.json", `{"title":"About"}`)
	if err := cmdAdd(root, []string{"about=" + page}); err == nil ||
		!strings.Contains(err.Error(), `"data/users/hello"`) {
		t.Fatalf("a save carrying a page under data/ went through, or did not name it: %v", err)
	}
	if err := cmdMove(root, []string{"data/users/hello", "old/users/hello"}); err != nil {
		t.Fatalf("the page could not be moved out of data/: %v", err)
	}
	if err := cmdAdd(root, []string{"about=" + page}); err != nil {
		t.Fatalf("the pages did not save after the move: %v", err)
	}
	if names := draftNames(t, root); strings.Join(names, " ") != "about index old/users/hello" {
		t.Errorf("the draft's pages are %v", names)
	}
}
