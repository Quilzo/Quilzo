// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/menu"
)

// A menu changed from two places at once, as the admin and the command
// line each read it, is not lost to whichever saved second: the second is
// refused, says so, and made again on what is there it is kept too.
func TestAMenuChangedFromTwoPlacesIsNotLostToTheSecond(t *testing.T) {
	root := t.TempDir()
	first, err := loadMenus(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadMenus(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Add(menu.Menu{Name: "main", Label: "Main"}); err != nil {
		t.Fatal(err)
	}
	if err := saveMenus(root, first); err != nil {
		t.Fatal(err)
	}
	if err := second.Add(menu.Menu{Name: "footer", Label: "Footer"}); err != nil {
		t.Fatal(err)
	}
	err = saveMenus(root, second)
	if !errors.Is(err, atomicfile.ErrChanged) {
		t.Fatalf("saving over a change made meanwhile: %v", err)
	}
	t.Log(err)

	again, err := loadMenus(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("main"); !ok {
		t.Fatal("the change saved first was lost")
	}
	if err := again.Add(menu.Menu{Name: "footer", Label: "Footer"}); err != nil {
		t.Fatal(err)
	}
	if err := saveMenus(root, again); err != nil {
		t.Fatal(err)
	}
	// What was saved is what it was read from now, so saving it again is
	// not refused.
	if err := again.Remove("footer"); err != nil {
		t.Fatal(err)
	}
	if err := saveMenus(root, again); err != nil {
		t.Fatalf("saving twice what one place read: %v", err)
	}
}

// A value built anew rather than read, as a demonstration installs its
// menus, is written whatever is there, as it always was.
func TestAMenuBuiltAnewIsWrittenOverWhatIsThere(t *testing.T) {
	root := t.TempDir()
	if err := saveMenus(root, &menu.Set{Menus: []menu.Menu{{Name: "old"}}}); err != nil {
		t.Fatal(err)
	}
	if err := saveMenus(root, &menu.Set{Menus: []menu.Menu{{Name: "new"}}}); err != nil {
		t.Fatal(err)
	}
	got, err := loadMenus(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Get("new"); !ok {
		t.Fatalf("%+v", got)
	}
}

// What was read is forgotten once nothing uses it, so a server reading
// on every request does not keep a record of each.
func TestWhatWasReadIsForgottenOnceUnused(t *testing.T) {
	root := t.TempDir()
	var h heldFile[menu.Set]
	for range 200 {
		if _, err := h.load(menuPath(root)); err != nil {
			t.Fatal(err)
		}
	}
	kept := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.seen)
	}
	for deadline := time.Now().Add(5 * time.Second); kept() > 0 && time.Now().Before(deadline); {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	if n := kept(); n > 0 {
		t.Fatalf("%d of 200 reads still remembered after nothing used them", n)
	}
}

// Claims taken at once, from the admin and the command line, are all kept.
func TestClaimsTakenAtOnceAreAllKept(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := changeLocks(root, func(l *collab.Locks) error {
				l.Claim(fmt.Sprintf("page-%d", i), fmt.Sprintf("person-%d", i), "", time.Now())
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	locks, err := loadLocks(root)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(locks.Active(time.Now())); n != 16 {
		t.Fatalf("%d claims kept of 16 taken", n)
	}
}

// Two people saving their details at once each keep their own, and a file
// that cannot be read is refused rather than written over with one person.
func TestDetailsSavedAtOnceAreAllKept(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := changeDetails(root, fmt.Sprintf("person-%d", i), func(d *admin.PersonDetails) {
				d.DisplayName = fmt.Sprintf("Person %d", i)
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	all, err := loadProfiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 16 {
		t.Fatalf("%d people's details kept of 16 saved", len(all))
	}

	if err := os.WriteFile(profilesPath(root), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := changeDetails(root, "person-0", func(d *admin.PersonDetails) { d.Contact = "x" }); err == nil {
		t.Fatal("details saved over a file that could not be read")
	}
	if b, _ := os.ReadFile(profilesPath(root)); string(b) != "{not json" {
		t.Fatalf("the file was written over: %s", b)
	}
}

// A witness round writes what the witnesses now hold into the list as it is
// when the round ends: a witness added meanwhile is kept, one removed stays
// removed, and a size a later round kept is not put back.
func TestAWitnessRoundKeepsTheListAsItIsByThen(t *testing.T) {
	root := t.TempDir()
	start := &witnessesFile{Witnesses: []logWitness{
		{Name: "a", URL: "https://a.example/", Size: 5},
		{Name: "b", URL: "https://b.example/", Size: 5},
		{Name: "gone", URL: "https://gone.example/", Size: 5},
	}}
	if err := saveJSON(witnessesPath(root), start); err != nil {
		t.Fatal(err)
	}
	// While the round was out: c added, gone removed, b cosigned further by
	// a round that finished first.
	if err := atomicfile.Update(witnessesPath(root), func(f *witnessesFile) error {
		f.Witnesses = []logWitness{
			{Name: "a", URL: "https://a.example/", Size: 5},
			{Name: "b", URL: "https://b.example/", Size: 30, At: "later"},
			{Name: "c", URL: "https://c.example/"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := keepWitnessed(root, []logWitness{
		{Name: "a", URL: "https://a.example/", Size: 20, At: "now"},
		{Name: "b", URL: "https://b.example/", Size: 20, At: "now"},
		{Name: "gone", URL: "https://gone.example/", Size: 20, At: "now"},
	}); err != nil {
		t.Fatal(err)
	}
	f := &witnessesFile{}
	if err := loadJSON(witnessesPath(root), f); err != nil {
		t.Fatal(err)
	}
	got := map[string]logWitness{}
	for _, x := range f.Witnesses {
		got[x.Name] = x
	}
	if len(got) != 3 || got["a"].Size != 20 || got["b"].Size != 30 || got["b"].At != "later" {
		t.Fatalf("%+v", f.Witnesses)
	}
	if _, ok := got["c"]; !ok {
		t.Fatal("a witness added during the round was lost")
	}
	if _, ok := got["gone"]; ok {
		t.Fatal("a witness removed during the round came back")
	}
}
