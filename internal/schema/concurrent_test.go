// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A page written while somebody binds another page to a type keeps the
// binding: the page's writer adds its record to the store as it is now, and
// does not write back the store it read before the binding was made. A
// binding lost that way was a page nothing validated any more.
func TestAPageWrittenDuringABindingKeepsTheBinding(t *testing.T) {
	dir := t.TempDir()
	note := Type{Name: "note", Fields: []Field{{Name: "title", Kind: Text, Required: true}}}
	st, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Registry.Add(note); err != nil {
		t.Fatal(err)
	}
	if err := st.Bind("index", "note"); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}

	// The writer of a page reads the store and records the page...
	writer, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	writer.RecordAll(map[string]any{"index": map[string]any{"title": "Home"}}, time.Now())

	// ...while somebody else binds another page and saves.
	other, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Bind("about", "note"); err != nil {
		t.Fatal(err)
	}
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}

	if err := writer.Keep(nil); err != nil {
		t.Fatal(err)
	}
	after, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if after.Bound["about"] != "note" {
		t.Error("the binding made while a page was being written was lost, so the page it binds is not validated")
	}
	if !after.Validated("index", map[string]any{"title": "Home"}) {
		t.Error("the page's record was not kept")
	}

	// A change to the types made on a store read before another is refused,
	// and the other is kept.
	stale, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	delete(fresh.Bound, "about")
	if err := fresh.Save(); err != nil {
		t.Fatal(err)
	}
	if err := stale.Bind("contact", "note"); err != nil {
		t.Fatal(err)
	}
	if err := stale.Save(); !errors.Is(err, ErrChanged) {
		t.Fatalf("a change saved over one made since it was read: %v", err)
	}
	if again, _ := Load(dir); again.Bound["about"] != "" || again.Bound["contact"] != "" {
		t.Errorf("the refused change was written, or the one before it undone: %v", again.Bound)
	}

	// Two writes from the same store are one history, not a conflict.
	if err := fresh.Bind("contact", "note"); err != nil {
		t.Fatal(err)
	}
	if err := fresh.Save(); err != nil {
		t.Errorf("a store saved twice is refused the second time: %v", err)
	}
}

// A stored type that no longer compiles is set aside at load, and the next
// change to some other type does not erase it from the file: the commands
// report it as needing repair, and repairing it means seeing it.
func TestATypeSetAsideIsNotErasedByTheNextSave(t *testing.T) {
	dir := t.TempDir()
	raw := `{"types":{"types":{` +
		`"note":{"name":"note","fields":[{"name":"title","kind":"text","required":true}]},` +
		`"page":{"name":"page","fields":[{"name":"layout","kind":"text"}]}` +
		`}},"bound":{"index":"page"}}`
	if err := os.WriteFile(filepath.Join(dir, "types.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Broken["page"] == "" {
		t.Fatal("the type that does not compile was not set aside")
	}
	if err := st.Bind("about", "note"); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "types.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"layout"`) {
		t.Fatal("saving another change erased the type set aside")
	}
	again, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Broken["page"] == "" {
		t.Error("the type set aside does not read as broken after the save")
	}
	if p := again.Check("index", map[string]any{}); len(p) == 0 {
		t.Error("a page bound to the type set aside passes")
	}

	// Stored again under its name, the repaired type is the one kept.
	fixed := Type{Name: "page", Fields: []Field{{Name: "heading", Kind: Text}}}
	if err := again.Registry.Add(fixed); err != nil {
		t.Fatal(err)
	}
	if err := again.Save(); err != nil {
		t.Fatal(err)
	}
	repaired, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(repaired.Broken) != 0 {
		t.Errorf("the repaired type still reads as broken: %v", repaired.Broken)
	}
	if got, ok := repaired.Registry.Get("page"); !ok || got.Fields[0].Name != "heading" {
		t.Errorf("the repaired type is not the one stored: %+v", got)
	}
}
