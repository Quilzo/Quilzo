// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/controls"
	"github.com/quilzo/quilzo/internal/oscal"
)

// A switch nobody is named for, one with no reason and one that changes
// nothing are refused, each saying which way was asked; so is starting
// again from solutions nobody chose.
func TestASwitchSaysWhatItRefuses(t *testing.T) {
	c := newClock()
	st := secured(t, c)
	for name, tc := range map[string]struct {
		on         bool
		reason, by string
		says       string
	}{
		"nobody named":        {true, "a shop is opening", " ", "nobody was named"},
		"on, with no reason":  {true, "  ", "dana", "switching commerce on changes"},
		"off, with no reason": {false, "", "dana", "switching commerce off changes"},
		"off already":         {false, "again", "dana", "commerce is off already"},
	} {
		if _, err := st.Switch("commerce", tc.on, tc.reason, tc.by, c.now()); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: answered %v; it is refused saying %q", name, err, tc.says)
		}
	}
	ch, err := st.Switch("commerce", true, "  a shop is opening ", "dana", c.now())
	if err != nil || ch.Reason != "a shop is opening" {
		t.Fatalf("the switch kept the reason %q: %v", ch.Reason, err)
	}
	if _, err := st.Switch("commerce", true, "again", "dana", c.now()); err == nil || !strings.Contains(err.Error(), "commerce is on already") {
		t.Errorf("on already was answered %v", err)
	}
	if err := (&State{}).Apply(BySolution, "why", "dana", c.now()); err == nil || !strings.Contains(err.Error(), "no solution has been chosen") {
		t.Errorf("starting again from no solutions was answered %v", err)
	}
	if err := (&State{}).StartWith(nil, nil, "", " ", c.now()); err == nil || !strings.Contains(err.Error(), "nobody was named") {
		t.Errorf("a profile nobody applied was answered %v", err)
	}
	var none *State
	if _, ok := none.Last("commerce"); ok || len(none.Chosen()) != 0 || !none.On("commerce") {
		t.Error("a store with no profile has a change, a solution or a feature off")
	}
}

// What the catalogue gives is the caller's to change: nothing done to it
// reaches the next reader.
func TestTheCatalogueIsACopy(t *testing.T) {
	spoil := func(ss []string) {
		for i := range ss {
			ss[i] = "spoiled"
		}
	}
	for _, f := range Catalogue() {
		spoil(f.Commands)
		spoil(f.Admin)
		spoil(f.Site)
		spoil(f.Operations)
	}
	for _, f := range Catalogue() {
		for _, s := range append(append(append(append([]string{}, f.Commands...), f.Admin...), f.Site...), f.Operations...) {
			if s == "spoiled" {
				t.Fatalf("the catalogue's own %s was changed through a copy of it", f.Name)
			}
		}
	}
}

// A command and an operation of a feature that is off are refused by the
// feature's name, and those of one that is on are not.
func TestCommandsAndOperationsAreRefusedByFeature(t *testing.T) {
	st := secured(t, newClock())
	for _, f := range Catalogue() {
		for _, cmd := range f.Commands {
			if got, ok := st.RefusesCommand(cmd); !ok || got.Name == "" {
				t.Errorf("the command %s of %s, which is off, is refused %v by %q", cmd, f.Name, ok, got.Name)
			}
			if got, ok := (&State{}).RefusesCommand(cmd); ok || got.Name != "" {
				t.Errorf("the command %s is refused with nothing switched off", cmd)
			}
		}
		for _, op := range f.Operations {
			if got, ok := st.RefusesOperation(op); !ok || got.Name == "" {
				t.Errorf("the operation %s of %s, which is off, is refused %v by %q", op, f.Name, ok, got.Name)
			}
		}
	}
	if got, ok := st.RefusesOperation("search"); ok || got.Name != "" {
		t.Errorf("an operation of no feature is refused by %q", got.Name)
	}
}

// An OSCAL component with no CM-7 is not said to have been annotated, a
// property of somebody else's by the same name is left alone, one of an
// earlier annotation is replaced, and with nothing off the remarks say so.
func TestAnnotatingLeavesTheRestOfTheComponent(t *testing.T) {
	c := newClock()
	key := signer(t, 7)
	if _, err := (Signed{}).Verify(key.Verifier()); err == nil || !strings.Contains(err.Error(), "no manifest to check") {
		t.Errorf("an empty manifest was answered %v", err)
	}
	sm, err := Sign(Build(&State{}, "0.1.0", c.now()), key)
	if err != nil {
		t.Fatal(err)
	}
	m, err := sm.Verify(key.Verifier())
	if err != nil {
		t.Fatal(err)
	}
	cd, err := controls.ComponentDefinition("0.1.0", nil, c.now())
	if err != nil {
		t.Fatal(err)
	}
	theirs := oscal.Prop{Name: "profile", NS: "https://example.com/ns", Value: "theirs"}
	kept := oscal.Prop{Name: "note", NS: oscal.Namespace, Value: "kept"}
	each := func(do func(ir *oscal.ImplementedRequirement)) {
		for ci := range cd.ComponentDefinition.Components {
			for ii := range cd.ComponentDefinition.Components[ci].ControlImplementations {
				reqs := cd.ComponentDefinition.Components[ci].ControlImplementations[ii].ImplementedRequirements
				for ri := range reqs {
					do(&reqs[ri])
				}
			}
		}
	}
	each(func(ir *oscal.ImplementedRequirement) {
		if ir.ControlID == "cm-7" {
			ir.Props = append(ir.Props, theirs, kept, oscal.Prop{Name: "feature-off", NS: oscal.Namespace, Value: "stale"},
				oscal.Prop{Name: "solution", NS: oscal.Namespace, Value: "stale"}, oscal.Prop{Name: "profile", NS: oscal.Namespace, Value: "stale"})
		}
	})
	if !Annotate(&cd, sm, m) {
		t.Fatal("the component has a CM-7 and was not annotated")
	}
	each(func(ir *oscal.ImplementedRequirement) {
		says := strings.Contains(ir.Remarks, "with nothing switched off")
		if ir.ControlID != "cm-7" {
			if says {
				t.Errorf("%s was annotated as CM-7 is", ir.ControlID)
			}
			ir.ControlID = "other"
			return
		}
		if !says || strings.Contains(ir.Remarks, "these switched off") {
			t.Errorf("with nothing off, CM-7's remarks say %q", ir.Remarks)
		}
		had := map[oscal.Prop]bool{}
		for _, p := range ir.Props {
			had[p] = true
			if p.Value == "stale" {
				t.Errorf("an earlier annotation's %s is still there", p.Name)
			}
		}
		if !had[theirs] || !had[kept] {
			t.Errorf("properties that are not the manifest's were taken out: %+v", ir.Props)
		}
		ir.ControlID = "other"
	})
	if Annotate(&cd, sm, m) {
		t.Error("a component with no CM-7 was said to have been annotated")
	}
	if got := (Manifest{Profile: BySolution}).InForce(); got != "the "+BySolution+" profile" {
		t.Errorf("a manifest by solution that names none says %q is in force", got)
	}
}

// The watcher reads the file again when either its size or its time has
// changed, since an edit can leave one of the two as it was; and a file it
// cannot ask about at all is everything off.
func TestTheWatcherNoticesEitherChange(t *testing.T) {
	c := newClock()
	path := filepath.Join(t.TempDir(), "profile.json")
	st := secured(t, c)
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	set := func(when time.Time) {
		t.Helper()
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	set(at)
	get := Watch(path)
	if get().On("commerce") {
		t.Fatal("the security profile runs commerce")
	}
	if one, two := get(), get(); one != two {
		t.Error("a file that has not changed was read again")
	}
	if _, err := st.Switch("commerce", true, "a shop is opening", "dana", c.now()); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	set(at) // another size, the same time
	if !get().On("commerce") {
		t.Error("a change that left the file's time as it was went unnoticed")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	swapped := strings.Replace(string(raw), `"on": true`, `"on":false`, 1)
	if len(swapped) != len(raw) || swapped == string(raw) {
		t.Fatalf("the test's edit is not one of the same length: %s", raw)
	}
	if err := os.WriteFile(path, []byte(swapped), 0o600); err != nil {
		t.Fatal(err)
	}
	set(at.Add(time.Minute)) // the same size, another time
	if get().On("commerce") {
		t.Error("a change that left the file's size as it was went unnoticed")
	}
	if st := Watch(path + "\x00")(); len(st.Off()) != len(Catalogue()) {
		t.Errorf("a file that cannot be asked about left %d of %d features off", len(st.Off()), len(Catalogue()))
	}
}
