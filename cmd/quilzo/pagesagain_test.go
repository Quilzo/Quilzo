// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/site"
)

// writesPages has the web app be of these pages, and publishes that or leaves
// it a draft.
func (d *boxDesk) writesPages(pages map[string]any, publish bool) {
	d.Helper()
	s, err := openEncrypted(d.root)
	d.is(err)
	c, err := site.SaveDraft(s, pages, "pages", "dana")
	if err == nil && publish {
		_, err = site.Publish(s, c)
	}
	d.is(err)
}

// pagesWithDates are a home page, one to write on, an offer that ends and a
// page that begins later.
func pagesWithDates(home string, ends, begins time.Time) map[string]any {
	says := func(words string) []any {
		return []any{map[string]any{"prose": map[string]any{"body": words}}}
	}
	return map[string]any{"index": map[string]any{"title": "Home", "sections": says(home)},
		"contact": map[string]any{"title": "Write to us", "form": "contact"},
		"offer":   map[string]any{"title": "Offer", "sections": says("Half the price"), site.Expires: ends.UTC().Format(time.RFC3339)},
		"fair":    map[string]any{"title": "Fair", "sections": says("We are at the fair"), site.Starts: begins.UTC().Format(time.RFC3339)}}
}

// has is which of its two pages with a date somebody can open.
func (d *boxDesk) has() (offer, fair bool) {
	return d.page("/offer/index.html") != "", d.page("/fair/index.html") != ""
}

// turnsTo is a look on a day to come.
func (d *boxDesk) turnsTo(now time.Time) admin.PagesRun {
	d.Helper()
	d.is(d.o.again(now))
	return d.ends()
}

var day = 24 * time.Hour

// A page that begins and one that ends do so online with nobody pressing, and
// nothing else goes with them: neither a draft, nor what was published and
// waits, nor a form that was changed.
func TestTheDateGoesOnlineByItselfAndNothingElse(t *testing.T) {
	d := newBoxDesk(t)
	now := time.Now()
	begins, ends := now.Add(2*day), now.Add(5*day)
	d.writesPages(pagesWithDates("First words", ends, begins), true)
	first, err := d.o.look()
	d.is(err)
	if !slices.ContainsFunc(first.Looks, func(s admin.PagesSay) bool {
		return s.At == "/fair" && strings.Contains(s.What, "online by themselves")
	}) {
		t.Errorf("nobody is told of it before the first press: %v", first.Looks)
	}
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	was := *d.kept().live()
	if offer, fair := d.has(); !offer || fair || !was.Turns.Equal(begins.Truncate(time.Second)) {
		t.Fatalf("offer %v, fair %v, and the next day to look is %v", offer, fair, was.Turns)
	}
	sent := len(d.sky.Scripts["my-shop"].Versions)
	d.turnsTo(now.Add(day))
	if len(d.sky.Scripts["my-shop"].Versions) != sent {
		t.Error("it is sent though nothing changed")
	}

	d.writesPages(pagesWithDates("A draft nobody published", ends, begins), false)
	if run := d.turnsTo(begins.Add(time.Hour)); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	k := d.kept()
	if offer, fair := d.has(); !offer || !fair || !strings.Contains(d.page("/index.html"), "First words") {
		t.Errorf("once the fair began: offer %v, fair %v", offer, fair)
	}
	if live := k.live(); len(k.Sets) != 1 || live.Build == was.Build || !live.When.Equal(was.When) || !live.Again || k.Unsure || k.Going != nil {
		t.Errorf("it is another one to go back to: %+v", k)
	}
	d.works("made again")
	if events, err := audit.Read(auditPath(d.root)); err != nil || !slices.ContainsFunc(events, func(e audit.Event) bool { return e.Action == "pages.online" && e.Kind == audit.KindService }) {
		t.Errorf("the log does not say that Quilzo did it by itself: %v", err)
	}

	// What was published here goes when it is sent, and no sooner.
	d.is(d.o.auto(false, d.by))
	d.writesPages(pagesWithDates("Published, and not sent", ends, begins), true)
	d.is(changePages(d.root, nil, func(k *pagesKept) { k.live().Turns = now }))
	d.turnsTo(ends.Add(-time.Hour))
	if !strings.Contains(d.page("/index.html"), "First words") {
		t.Error("what waits for a press went without one")
	}
	d.asks("What is your dog called?")
	d.turnsTo(ends.Add(time.Hour))
	offer, _ := d.has()
	if k := d.kept(); !offer || strings.Contains(d.page("/contact/index.html"), "dog") || !k.live().Turns.After(ends) {
		t.Errorf("a form that was changed here went along: %+v", k.live())
	}
	d.asks(contactForm().Fields[0].Label)
	d.turnsTo(ends.Add(2 * day))
	if offer, _ := d.has(); offer || !strings.Contains(d.page("/index.html"), "First words") {
		t.Error("the offer is over, and its page is there still")
	}
	if k := d.kept(); !k.live().Turns.IsZero() {
		t.Errorf("no page has a date any more, and it looks again on %v", k.live().Turns)
	}
}

// Nothing is made again where that could take the place of what another
// computer sent, and nothing where the account is not connected.
func TestWhenTheDateStaysAsItIs(t *testing.T) {
	d := newBoxDesk(t)
	now := time.Now()
	d.writesPages(pagesWithDates("First words", now.Add(day), now.Add(2*day)), true)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	later := now.Add(3 * day)
	for what, change := range map[string]func(k *pagesKept){
		"a copy":                 func(k *pagesKept) { k.Copied = true },
		"somebody else's pages":  func(k *pagesKept) { k.Strange = true },
		"one that comes down":    func(k *pagesKept) { k.Closing = true },
		"one that was cut off":   func(k *pagesKept) { k.Unsure, k.Going = true, &pagesSet{} },
		"one of another account": func(k *pagesKept) { k.Account = "another" },
	} {
		kept := *d.kept()
		d.is(changePages(d.root, nil, change))
		d.turnsTo(later)
		if offer, _ := d.has(); !offer {
			t.Errorf("%s was made again", what)
		}
		d.is(changePages(d.root, nil, func(k *pagesKept) { *k = kept }))
	}
	// Somebody sends another one after this was made and before it goes.
	live := d.kept().live()
	l, err := d.o.finishAs(making{Commit: live.Commit, When: later})
	d.is(err)
	l.again = live
	d.writesPages(pagesWithDates("New words", now.Add(day), now.Add(2*day)), true)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.is(d.o.send("my-shop", l, admin.Actor{}))
	d.ends()
	if !strings.Contains(d.page("/index.html"), "New words") {
		t.Error("the older one took the place of the newer")
	}
}

// The clock here was wrong when it went: a year ahead. What is online is made
// again once the clock is right.
func TestAClockThatWasAheadHoldsNoPageBack(t *testing.T) {
	d := newBoxDesk(t)
	now := time.Now()
	d.writesPages(pagesWithDates("First words", now.Add(5*day), now.Add(200*day)), true)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.turnsTo(now.Add(300 * day))
	if offer, fair := d.has(); offer || !fair {
		t.Fatalf("offer %v, fair %v", offer, fair)
	}
	d.turnsTo(now)
	if offer, fair := d.has(); !offer || fair {
		t.Errorf("with the clock right again: offer %v, fair %v", offer, fair)
	}
}

// What was cut off is made again by the next look, and nobody is asked.
func TestMakingItAgainIsCutOffAnywhere(t *testing.T) {
	d := newBoxDesk(t)
	now := time.Now()
	d.writesPages(pagesWithDates("First words", now.Add(day), now.Add(200*day)), true)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	cutEverywhere(t, d.likeThis(), func(d *boxDesk) admin.PagesRun { return d.turnsTo(now.Add(2 * day)) }, (*boxDesk).fits, func(d *boxDesk, when string) {
		k := d.kept()
		if offer, _ := d.has(); offer || k.Unsure || k.Going != nil || len(k.Sets) != 1 {
			d.Errorf("%s: offer %v, %+v", when, offer, k)
		}
		d.works(when)
	})
}

// wentBefore is a web app that went online two days ago. Since then its offer
// ended and its fair began.
func wentBefore(t *testing.T) *boxDesk {
	t.Helper()
	d := newBoxDesk(t)
	now := time.Now()
	before := now.Add(-2 * day)
	d.writesPages(pagesWithDates("First words", now.Add(day), now.Add(2*day)), true)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.writesPages(pagesWithDates("First words", now.Add(-time.Hour), now.Add(-day)), true)
	then, err := d.o.finishAs(making{When: before})
	d.is(err)
	d.is(changePages(d.root, nil, func(k *pagesKept) {
		s := k.live()
		s.Commit, s.Seen, s.Made, s.Turns = then.Commit, then.seen, before, then.Turns
	}))
	if offer, fair := d.has(); !offer || fair {
		t.Fatalf("offer %v, fair %v", offer, fair)
	}
	if n, err := d.o.now(); err != nil || n.Changed {
		t.Errorf("the date alone is said to be a change somebody made: %v", err)
	}
	return d
}

func TestTheDateTurnsWhileQuilzoIsOpen(t *testing.T) {
	d := wentBefore(t)
	ctx, stop := context.WithCancel(t.Context())
	var run sync.WaitGroup
	run.Go(func() { (&boxKeeper{root: d.root, o: d.o}).run(ctx) })
	for end := time.Now().Add(30 * time.Second); !d.kept().live().Again && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	d.o.runs.Wait()
	stop()
	run.Wait()
	if offer, fair := d.has(); offer || !fair {
		t.Errorf("offer %v, fair %v", offer, fair)
	}
}

// While Quilzo is closed one look does both, and ends when both are done.
func TestTheDateTurnsWhileQuilzoIsClosed(t *testing.T) {
	d := wentBefore(t)
	id, _, _ := d.writes()
	got, err := d.o.lookAndEnd(t.Context())
	if err != nil || got.Messages != 1 || d.o.working() {
		t.Errorf("%+v, %v", got, err)
	}
	subs, err := openSubmissions(d.root)
	d.is(err)
	ids, err := subs.IDs("contact")
	d.is(err)
	if offer, fair := d.has(); offer || !fair || !ids[id] {
		t.Errorf("offer %v, fair %v, the message is here: %v", offer, fair, ids[id])
	}
	if n, err := d.o.now(); err != nil || n.Changed || n.Unsure {
		t.Errorf("%+v, %v", n, err)
	}
}

// Nothing of what goes online depends on the clock but what Turns knows of: the
// same web app gives the same files on any day, or Quilzo would say each
// morning that something was changed.
func TestTheClockChangesNoOtherFile(t *testing.T) {
	d := newBoxDesk(t)
	if err := cmdConfig(d.root, []string{"set", "security.contact", "mailto:dana@example.org"}); err != nil {
		t.Fatal(err)
	}
	tpl, real := d.o.templates, time.Now()
	var at [3]*finishedSite
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(real))
		box := aLetterbox(t)
		var turns time.Time
		for i := range at {
			fin, err := finishSiteWith(d.root, tpl, "https://sample.example", box)
			if err != nil {
				t.Fatal(err)
			}
			at[i] = fin
			if i == 0 {
				turns = fin.Turns
				time.Sleep(time.Until(turns) - time.Second)
			} else {
				time.Sleep(time.Until(turns) + 400*day)
			}
		}
	})
	same := func(a, b []byte) bool { return string(a) == string(b) }
	if at[0].Turns.IsZero() || !maps.EqualFunc(at[0].Files, at[1].Files, same) {
		t.Errorf("it is another one before %v", at[0].Turns)
	}
	for name := range at[2].Files {
		if !same(at[0].Files[name], at[2].Files[name]) && name != ".well-known/security.txt" {
			t.Errorf("%s is another a year later", name)
		}
	}
}

// As many as Cloudflare keeps are offered to go back to, and no more.
func TestASetThatIsGoneThereIsNotOffered(t *testing.T) {
	k := &pagesKept{}
	set := func(build string) (s pagesSet) { s.Build = build; return s }
	k.keep(set("sent"))
	for i := range stillThere + 2 {
		k.Sets = slices.DeleteFunc(k.Sets, func(s pagesSet) bool { return s.Again })
		s := set(fmt.Sprint(i))
		s.Again = true
		k.keep(s)
		if has := k.Sets[0].Build == "sent"; has != (i < stillThere) {
			t.Fatalf("after %d more it is offered: %v", i+1, has)
		}
	}
}
