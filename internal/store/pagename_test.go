// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"strings"
	"testing"
)

// No page is named into the tree the records are kept in.
//
// Each of these is a path the store holds, so CheckPath let it be a page,
// and each collided with the records: the record's own path was read as the
// page and then carried forward as it, a path under a collection was listed
// as one of its records, and data itself took the place of the subtree
// every record hangs from.
func TestAPageCannotBeNamedWhereTheRecordsAre(t *testing.T) {
	id := "abcdef0123456789abcdef0123456789"
	for _, name := range []string{
		RecordsRoot,
		"data/users",
		"data/users/hello",
		"data/users/ab/cd/" + id,
		"data/sec_control/ab/cd/" + id,
	} {
		if !ValidPath(name) {
			t.Fatalf("the fixture is wrong: %q is not a path the store holds, "+
				"so refusing it says nothing about where the records are", name)
		}
		err := CheckPageName(name)
		if err == nil || !strings.Contains(err.Error(), "where the site's records are kept") {
			t.Errorf("%q could be a page: %v", name, err)
		}
		if ValidPageName(name) {
			t.Errorf("ValidPageName(%q) is true", name)
		}
	}
	// Only the root entry is the records', not a name that begins with its
	// letters or holds it further down, and not another spelling of it:
	// tree keys are compared exactly, so Data is another entry.
	for _, name := range []string{"database", "data-sheet", "data.json", "about/data",
		"tr/data/x", "Data", "DATA/users"} {
		if err := CheckPageName(name); err != nil {
			t.Errorf("%q was refused: %v", name, err)
		}
	}
	// The path rule still comes first, with its own reason.
	if err := CheckPageName("has space"); err == nil ||
		strings.Contains(err.Error(), "records") {
		t.Errorf("a name no path may have was refused for the wrong reason: %v", err)
	}
	// And a tree may still hold the data entry: it is the records' own.
	if err := CheckTreeEntries(map[string]string{RecordsRoot: strings.Repeat("0", 64)}); err != nil {
		t.Errorf("the records' entry is refused as a tree key: %v", err)
	}
}

// BuildTree, which every write of the page set passes through, refuses the
// set before it stores any of it.
func TestBuildTreeRefusesAPageWhereTheRecordsAre(t *testing.T) {
	s := newStore(t)
	home := map[string]any{"title": "Home, written with a page it must not keep"}
	_, err := BuildTree(s, map[string]any{
		"index":            home,
		"data/users/hello": map[string]any{"title": "a page"},
	})
	if err == nil || !strings.Contains(err.Error(), `"data/users/hello"`) {
		t.Fatalf("a page set with a page under data/ was built: %v", err)
	}
	payload, err := canonical(home)
	if err != nil {
		t.Fatal(err)
	}
	if s.Has(ObjectID(KindBlob, payload)) {
		t.Error("a refused page set left its pages in the store")
	}
	if _, err := BuildTree(s, map[string]any{"index": home, "database": home}); err != nil {
		t.Errorf("a page set with no page under data/ was refused: %v", err)
	}
}
