// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

const (
	ana = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bob = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// tasks is what a team keeps: everybody signed in sees them and moves them
// on, and each is changed and deleted by the one who wrote it.
func tasks() Collection {
	return Collection{Name: "tasks", Title: "Tasks", Notice: "Your team sees what you add.",
		Purpose: "to plan the work", Basis: "contract", UntilErased: true, Signed: true,
		Fields: []form.Field{
			{Name: "title", Label: "What", Kind: form.Line, Required: true},
			{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"To do", "Doing", "Done"}},
			{Name: "note", Label: "Private note", Kind: form.Para},
		},
		Rules: []Rule{
			{Who: Owner, May: Read, Fields: []string{"title", "status", "note"}},
			{Who: Owner, May: Create, Fields: []string{"title", "status", "note"}},
			{Who: Owner, May: Change, Fields: []string{"title", "status", "note"}},
			{Who: Owner, May: Delete},
			{Who: Member, May: Read, Fields: []string{"title", "status"}},
			{Who: Member, May: Change, Fields: []string{"status"}},
		}}
}

func sees(c Collection, r Record, who string) string {
	return strings.Join(c.Reads(r, Reader{ID: who}), " ")
}

func TestOthersSeeAndChangeWhatARuleNames(t *testing.T) {
	c := tasks()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.Create(&c, ana, map[string]string{"title": "Paint", "status": "To do", "note": "mine"})
	if err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]string{ana: "title status note", bob: "title status", "": ""} {
		if got := sees(c, r, who); got != want {
			t.Errorf("%.3q sees %q, want %q", who, got, want)
		}
	}
	for who, want := range map[string]string{ana: "title status note", bob: "status", "": ""} {
		if got := strings.Join(c.Changes(r, Reader{ID: who}), " "); got != want {
			t.Errorf("%.3q changes %q, want %q", who, got, want)
		}
	}
	// Moving it on is Bob's to do, and its title is not.
	if r, err = st.Rewrite(&c, r, Reader{ID: bob}, []string{"status"}, map[string]string{"status": "Doing"}, r.Mark([]string{"status"})); err != nil || r.Values["status"] != "Doing" || r.Owner != ana {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := st.Rewrite(&c, r, Reader{ID: bob}, []string{"title"}, map[string]string{"title": "Mine"}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("somebody else's title was changed: %v", err)
	}
	if _, err := st.Rewrite(&c, r, Visitor, []string{"status"}, nil, ""); err == nil {
		t.Error("a visitor changed one")
	}
	// Somebody whose page is older than the change is told, and it stands.
	if _, err := st.Rewrite(&c, r, Reader{ID: ana}, []string{"status"}, map[string]string{"status": "Done"}, "0000000000000000"); !errors.Is(err, ErrChanged) {
		t.Errorf("a change made meanwhile was written over: %v", err)
	}
	if now, _ := st.Get("tasks", r.ID); now.Values["status"] != "Doing" || now.Values["title"] != "Paint" {
		t.Errorf("it is now %v", now.Values)
	}
}

// Widening who may read opens what is written after it, and not what
// somebody wrote when they were told that nobody else would see it.
func TestARuleWidenedLaterOpensNothingAlreadyWritten(t *testing.T) {
	private := tasks()
	private.Signed = false
	private.Rules = private.Rules[:4]
	st, _ := Open(t.TempDir())
	r, err := st.Create(&private, ana, map[string]string{"title": "Ask for a raise"})
	if err != nil {
		t.Fatal(err)
	}
	open := tasks()
	open.Rules = append(open.Rules, Rule{Who: Anyone, May: Read, Fields: []string{"title"}})
	if err := open.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := sees(open, r, bob) + sees(open, r, ""); got != "" {
		t.Errorf("others now see %q of what was private", got)
	}
	// Staff or a job setting a field opens nothing either.
	if r, err = st.Change("tasks", "", r.ID, []string{"status"}, map[string]string{"status": "Done"}); err != nil || sees(open, r, bob) != "" {
		t.Errorf("staff's change opened it: %v", err)
	}
	// Its owner, told who sees it now, writes it again.
	if r, err = st.Rewrite(&open, r, Reader{ID: ana}, []string{"title"}, map[string]string{"title": "Paint"}, ""); err != nil {
		t.Fatal(err)
	}
	if sees(open, r, bob) != "title status" || sees(open, r, "") != "title" {
		t.Errorf("a member sees %q and a visitor %q", sees(open, r, bob), sees(open, r, ""))
	}
	// Narrowed, it closes at once.
	if got := sees(private, r, bob); got != "" {
		t.Errorf("closed, a member still sees %q", got)
	}
}

func TestARecordWaitsForStaffWhereTheyLookFirst(t *testing.T) {
	c := tasks()
	c.Review = true
	st, _ := Open(t.TempDir())
	r, _ := st.Create(&c, ana, map[string]string{"title": "Paint"})
	if !r.Held || sees(c, r, bob) != "" || sees(c, r, ana) == "" {
		t.Fatalf("held %v, a member sees %q", r.Held, sees(c, r, bob))
	}
	r, err := st.Let("tasks", r.ID)
	if err != nil || r.Held || sees(c, r, bob) == "" {
		t.Fatalf("let be seen, it is not: %v", err)
	}
	if r, _ = st.Rewrite(&c, r, Reader{ID: ana}, []string{"title"}, map[string]string{"title": "Something else"}, ""); !r.Held {
		t.Error("changed by its owner, others see it with nobody having looked")
	}
}

func TestWhatSomebodyIsToldSaysWhoSeesIt(t *testing.T) {
	c := tasks()
	c.Rules = append(c.Rules, Rule{Who: Anyone, May: Read, Fields: []string{"title"}},
		Rule{Who: "agent:sorter", May: Read, Fields: []string{"title"}})
	told := c.TellingOf([]string{"tracker.example"})
	for _, want := range []string{"Anybody who visits can see “What”.", "Other people with an account here can see “Status”.",
		"Your name is shown with it.", "An AI model reads", "tracker.example", "We keep it until you delete it, or your account."} {
		if !strings.Contains(told, want) {
			t.Errorf("it does not say %q: %s", want, told)
		}
	}
	if strings.Contains(told, "Private note") {
		t.Errorf("it says somebody sees the private note: %s", told)
	}
	old := claims()
	if got := old.SeenBy(); got != "" {
		t.Errorf("claims nobody else sees say %q", got)
	}
}

func TestWhatIsKeptUntilDeletedDoesNotExpire(t *testing.T) {
	c := tasks()
	st, _ := Open(t.TempDir())
	st.Now = func() time.Time { return time.Now().AddDate(-9, 0, 0) }
	if _, err := st.Create(&c, ana, map[string]string{"title": "Paint"}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.Expire(&Set{Collections: []Collection{c}}, time.Now()); n != 0 || err != nil {
		t.Errorf("%d went, %v", n, err)
	}
}

// The site's look has what it wrote itself at once, and what another
// process wrote soon after, and it holds nothing of somebody erased.
func TestALookSeesEveryWrite(t *testing.T) {
	dir := t.TempDir()
	site, _ := Open(dir)
	admin, _ := Open(dir)
	c := tasks()
	look := func() (string, string) {
		recs, v, bad, err := site.Look("tasks")
		if err != nil || bad != 0 {
			t.Fatal(bad, err)
		}
		var out []string
		for _, r := range recs {
			out = append(out, r.Values["title"]+"/"+r.Values["status"])
		}
		return strings.Join(out, " "), v
	}
	if got, _ := look(); got != "" {
		t.Fatalf("an empty collection shows %q", got)
	}
	r, _ := site.Create(&c, ana, map[string]string{"title": "Paint", "status": "To do"})
	got, v1 := look()
	if got != "Paint/To do" {
		t.Fatalf("its own write is not there: %q", got)
	}
	if _, v := look(); v != v1 {
		t.Error("nothing changed and the version did")
	}
	if _, err := admin.Change("tasks", "", r.ID, []string{"status"}, map[string]string{"status": "Done"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(lookFor + 50*time.Millisecond)
	got, v2 := look()
	if got != "Paint/Done" || v2 == v1 {
		t.Fatalf("another process's write is not there: %q, version changed %v", got, v2 != v1)
	}
	if _, err := admin.EraseOwner(ana); err != nil {
		t.Fatal(err)
	}
	time.Sleep(lookFor + 50*time.Millisecond)
	if got, _ := look(); got != "" || len(site.seen.dirs) != 0 {
		t.Errorf("erased, the site still holds %q, %d directories", got, len(site.seen.dirs))
	}
}

// A clock that stands still for two changes, as Windows' does for some
// milliseconds: the second one is seen like any other.
func TestALookSeesTwoChangesInOneTick(t *testing.T) {
	dir := t.TempDir()
	tick := time.Now()
	site, _ := Open(dir)
	admin, _ := Open(dir)
	still := func() time.Time { return tick }
	site.Now, admin.Now = still, still
	c := tasks()
	r, err := site.Create(&c, ana, map[string]string{"title": "Paint", "status": "To do"})
	if err != nil {
		t.Fatal(err)
	}
	_, v1, _, err := site.Look("tasks")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Change("tasks", "", r.ID, []string{"status"}, map[string]string{"status": "Done"}); err != nil {
		t.Fatal(err)
	}
	site.seen.stale()
	recs, v2, _, err := site.Look("tasks")
	if err != nil || len(recs) != 1 || recs[0].Values["status"] != "Done" {
		t.Fatalf("the change is not there: %v %v", recs, err)
	}
	if v2 == v1 {
		t.Error("the record changed and the version did not")
	}
}

func TestLooksAndWritesAtOnce(t *testing.T) {
	st, _ := Open(t.TempDir())
	c := tasks()
	c.PerMember = 1000
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range 20 {
				if _, err := st.Create(&c, fmt.Sprintf("%032x", w+1), map[string]string{"title": fmt.Sprint(i)}); err != nil {
					t.Error(err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 20 {
				if _, _, _, err := st.Look("tasks"); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if recs, _, _, _ := st.Look("tasks"); len(recs) != 80 {
		t.Errorf("%d of 80", len(recs))
	}
}

func BenchmarkLookOfFiveThousand(b *testing.B) {
	dir := b.TempDir()
	st, _ := Open(dir)
	c := tasks()
	for i := range 5000 {
		r := Record{ID: fmt.Sprintf("%032x", i), Collection: "tasks", Owner: fmt.Sprintf("%032x", i%500), Created: time.Now(), Updated: time.Now(),
			Values: map[string]string{"title": "Paint the gate", "status": "To do"}}
		r.written(&c)
		if err := st.write(r); err != nil {
			b.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Minute)
	for i := range 500 {
		_ = os.Chtimes(filepath.Join(dir, "tasks", fmt.Sprintf("%032x", i)), old, old)
	}
	if _, _, _, err := st.Look("tasks"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		st.seen.stale()
		if _, _, _, err := st.Look("tasks"); err != nil {
			b.Fatal(err)
		}
	}
}

// One that is held stays held, whoever writes in it, until a person lets
// it: what a job wrote for everybody to read is not made public by its
// owner changing something else.
func TestWhatIsHeldWaitsForAPersonWhoeverWrites(t *testing.T) {
	c := tasks()
	c.Rules = append(c.Rules, Rule{Who: Anyone, May: Read, Fields: []string{"title"}})
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Create(&c, ana, map[string]string{"title": "Mend the gate", "status": "To do"})
	if err != nil || r.Held {
		t.Fatal(err, r.Held)
	}
	if r, err = s.Fill(&c, r.ID, []string{"status"}, map[string]string{"status": "Doing"}, Agent+":helper"); err != nil || r.Held {
		t.Errorf("a choice a job made is held: %v", err)
	}
	if r, err = s.Fill(&c, r.ID, []string{"title"}, map[string]string{"title": "Buy this"}, Agent+":helper"); err != nil || !r.Held {
		t.Fatalf("a job's words for everybody to read are not held: %v", err)
	}
	if r, err = s.Rewrite(&c, r, Reader{ID: ana}, []string{"status"}, map[string]string{"status": "Done"}, ""); err != nil || !r.Held ||
		sees(c, r, "") != "" || sees(c, r, bob) != "" {
		t.Errorf("its owner moved it on, and the job's words are shown: %v %v", err, r)
	}
	at := r.Updated
	if r, err = s.Let(c.Name, r.ID); err != nil || r.Held || sees(c, r, "") != "title" {
		t.Errorf("let, others see %q: %v", sees(c, r, ""), err)
	}
	if !r.Updated.Equal(at) {
		t.Error("letting it be seen is taken for a change of what it says, and it is kept for longer")
	}
	if r, err = s.Hold(c.Name, r.ID); err != nil || sees(c, r, bob) != "" || sees(c, r, ana) == "" {
		t.Errorf("kept from others, they see %q and its owner %q: %v", sees(c, r, bob), sees(c, r, ana), err)
	}
	if got := c.Kept(); got == "" || (&Collection{}).Kept() == got {
		t.Errorf("kept %s", got)
	}
}
