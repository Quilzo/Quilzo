// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/pay"
)

// keeper is the one behind the screens of a shop, with nothing of its own
// going on.
func (s *boxShop) keeper() *boxKeeper {
	s.Helper()
	o, err := newPagesOnline(s.root, s.TempDir())
	s.is(err)
	return &boxKeeper{root: s.root, o: o, owner: admin.Actor{Name: "dana", Role: auth.RoleAdmin}}
}

// It looks at opening, every five minutes, every minute while somebody
// watches, as soon as something was written in the calendar here, and after
// failures later and later.
func TestWhenItLooks(t *testing.T) {
	s := openBoxShop(t)
	b := s.keeper()
	k, err := loadPages(s.root)
	s.is(err)
	now := time.Now()
	if !b.due(k, now, false) {
		t.Error("one that is new is not looked into")
	}
	s.look()
	now = s.state().Last.At
	for _, x := range []struct {
		after time.Duration
		first bool
		watch bool
		want  bool
	}{
		{time.Second, true, false, true},
		{30 * time.Second, false, false, false},
		{61 * time.Second, false, false, false},
		{61 * time.Second, false, true, true},
		{30 * time.Second, false, true, false},
		{5*time.Minute + time.Second, false, false, true},
		{-2 * time.Hour, false, false, true}, // the clock was put back
	} {
		at := now.Add(x.after)
		b.asked = time.Time{}
		if x.watch {
			b.asked = at
		}
		if got := b.due(k, at, x.first); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
	b.asked = time.Time{}
	time.Sleep(20 * time.Millisecond)
	_, _, err = blockTime(s.root, tenIn(2), tenIn(2).Add(time.Hour), "", s.by)
	s.is(err)
	if !b.due(k, now.Add(time.Second), false) {
		t.Error("a time that was blocked here waits for five minutes, and people book it")
	}
	s.sky.Cut = noLine
	if _, err := fetchLetters(t.Context(), s.root); err == nil {
		t.Fatal("with no line")
	}
	next := s.state().Next
	if b.due(k, next.Add(-time.Second), false) || !b.due(k, next.Add(time.Second), false) {
		t.Error("after a failure it does not wait, or for ever")
	}
	if !b.due(k, next.Add(-time.Second), true) {
		t.Error("somebody opens Quilzo, and it does not look")
	}
	if b.failed = next; b.due(k, next.Add(time.Second), false) || !b.due(k, next.Add(time.Minute), false) {
		t.Error("where nothing can be written down it asks again and again, or never")
	}
}

// A clock that was a year ahead, and was put right, holds nothing back.
func TestAClockThatWasAheadHoldsNoLookBack(t *testing.T) {
	s := openBoxShop(t)
	b := s.keeper()
	now := time.Now()
	ahead := now.AddDate(1, 0, 0)
	moved := func(at time.Time) *pagesKept {
		t.Helper()
		k := &pagesKept{}
		s.is(changePages(s.root, k, func(k *pagesKept) { k.Moved = at }))
		return k
	}
	say := func(change func(st *boxState)) {
		t.Helper()
		s.is(changeBox(s.root, shopApp, nil, change))
	}
	say(func(st *boxState) { st.Fails, st.Problem, st.Next, st.Last.At = 3, "the line is down", ahead, ahead })
	k := moved(ahead)
	if !b.due(k, now, false) {
		t.Error("after a failure it waits for a year")
	}
	say(func(st *boxState) { st.Next = now.Add(10 * time.Minute) })
	if b.due(k, now, false) {
		t.Error("a letterbox from next year is a new one, and is asked every ten seconds")
	}
	if n, err := b.stands(); err != nil || n.Problem == "" {
		t.Errorf("and what is wrong is not said: %+v %v", n, err)
	}
	s.is(changeBox(s.root, shopApp, nil, func(st *boxState) { st.New.Messages, st.Shown = 2, ahead }))
	if _, err := b.now(); err != nil || s.state().Shown.After(now.Add(time.Hour)) {
		t.Errorf("what was seen stays new for a year: %v %v", s.state().Shown, err)
	}
}

// The screens are told what came since somebody saw them, once.
func TestWhatIsNewIsSaidUntilItWasSeen(t *testing.T) {
	s := openBoxShop(t)
	b := s.keeper()
	now := func() admin.AnswersNow {
		t.Helper()
		n, err := b.now()
		s.is(err)
		return n
	}
	s.look()
	if n := now(); !n.On || !n.Ready || !n.Counting || n.Problem != "" || n.New.Messages != 0 || !n.WhileClosed || n.Last.At.IsZero() {
		t.Errorf("%+v", n)
	}
	s.writes("one")
	s.look()
	s.writes("two")
	s.look()
	if n := now(); n.New.Messages != 2 || n.Last.Messages != 1 {
		t.Errorf("two came: %+v", n)
	}
	seen := func(ago time.Duration) {
		t.Helper()
		s.is(changeBox(s.root, shopApp, nil, func(st *boxState) { st.Shown = time.Now().Add(-ago) }))
	}
	s.writes("three")
	s.look()
	if n := now(); n.New.Messages != 3 {
		t.Errorf("while they look: %+v", n)
	}
	seen(seenAgain + time.Minute)
	s.writes("four")
	s.look()
	if n := now(); n.New.Messages != 1 {
		t.Errorf("and much later: %+v", n)
	}

	before := s.state().Shown
	if n, err := letterboxHooks(s.root, b.o).Now(); err != nil || n.New.Messages != 1 || !s.state().Shown.Equal(before) {
		t.Errorf("a command that asks is taken for somebody who saw it: %+v %v", n, err)
	}
	by := b.owner
	for _, off := range []bool{true, true, false, false} {
		if err := quietWhileClosed(s.root, off, by); err != nil || now().WhileClosed == off {
			t.Errorf("quiet %v: %v", off, err)
		}
	}
	// Forty bookings by somebody who means no good, cancelled with one press.
	var numbers []string
	for i := range 12 {
		n, _ := s.books(tenIn(20+i), "x")
		numbers = append(numbers, n)
	}
	s.look()
	if err := b.clear(append(numbers, "20270101-000000000000"), by); err == nil {
		t.Error("one that is not there is no matter")
	}
	finishBackground(20 * time.Second)
	s.look()
	for _, n := range numbers {
		if s.box.Books[n].Gone == 0 {
			t.Errorf("%s stands there", n)
		}
	}
}

// The screens under Customers are told what was counted there, and which
// bookings made here are not there yet.
func TestTheScreensAreToldWhatIsThereAndWhatIsNot(t *testing.T) {
	s := openBoxShop(t)
	h := s.keeper().screens()
	if days, err := h.Visits(7); err != nil || days != nil {
		t.Errorf("before the first look nobody knows who came: %+v %v", days, err)
	}
	s.look()
	if days, err := h.Visits(7); err != nil || len(days) != 7 || days[6].Views != 0 {
		t.Errorf("nobody came: %+v %v", days, err)
	}
	s.who.Open("/", "https://news.example", "")
	s.look()
	if days, err := h.Visits(7); err != nil || len(days) != 7 || days[6].Views != 1 || days[6].Visitors != 1 {
		t.Errorf("one came: %+v %v", days, err)
	}
	rang, _, err := addBooking(s.root, booking.ByHand{Service: "cut", Start: tenIn(5), Who: booking.Details{Name: "Dev"}}, s.by)
	s.is(err)
	if waits, err := h.Waits(); err != nil || len(waits) != 1 || !waits[rang.ID] {
		t.Errorf("one waits: %v %v", waits, err)
	}
	s.look()
	if waits, err := h.Waits(); err != nil || len(waits) != 0 {
		t.Errorf("it is there: %v %v", waits, err)
	}
	if n, err := h.Now(); err != nil || n.OldLock {
		t.Errorf("a new lock is old: %v", err)
	}
	s.keys.Letters[0].Made = time.Now().AddDate(-2, 0, 0)
	s.is(saveBoxKeys(s.keys))
	if n, err := h.Now(); err != nil || !n.OldLock {
		t.Errorf("a lock of two years ago is not: %v", err)
	}
}

// What commands and Claude wish for is written down and nothing more, and is
// done when the person presses Yes.
func TestAWishWaitsForAPress(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	s.writes("Do you bake on Sunday?")
	s.look()
	b := s.keeper()
	all := func() []admin.Wish {
		t.Helper()
		out, err := asksWaiting(s.root, time.Now())
		s.is(err)
		return out
	}
	if ask(s.root, admin.Wish{Do: "delete everything"}) == nil || ask(s.root, admin.Wish{Do: "back", Build: "nowhere"}) == nil {
		t.Error("anything can be asked for")
	}
	s.is(ask(s.root, admin.Wish{Do: "pause", By: "Claude", Why: strings.Repeat("holiday ", 100)}))
	s.is(ask(s.root, admin.Wish{Do: "pause", By: "Claude", Why: "holiday"}))
	s.is(ask(s.root, admin.Wish{Do: "back", Build: "one", By: "a command"}))
	s.is(ask(s.root, admin.Wish{Do: "resume", By: "a command", Why: strings.Repeat("holiday ", 100)}))
	got := all()
	if len(got) != 2 || got[1].Do != "resume" || len(got[1].Why) > maxWhy+4 || got[1].ID == "" || got[1].At.IsZero() {
		t.Fatalf("what waits: %+v", got)
	}
	if set, err := loadBookingSetup(s.root); err != nil || set.Paused || s.box.Hours.Paused {
		t.Error("a wish did something by itself")
	}
	if err := b.answer(got[1].ID, false, b.owner); err != nil || len(all()) != 1 {
		t.Errorf("no: %v, %+v", err, all())
	}
	if b.answer(got[1].ID, true, b.owner) == nil {
		t.Error("it is answered twice")
	}
	s.is(ask(s.root, admin.Wish{Do: "pause", By: "Claude"}))
	s.is(b.answer(all()[1].ID, true, b.owner))
	if set, err := loadBookingSetup(s.root); err != nil || !set.Paused || !s.box.Hours.Paused {
		t.Error("yes did not do it, here and there")
	}
	s.is(ask(s.root, admin.Wish{Do: "backup", By: "Claude"}))
	if err := b.answer(all()[1].ID, true, b.owner); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Errorf("a copy with nowhere to put it: %v", err)
	}
	for range 3 {
		for do := range wishes {
			if do != "back" {
				s.is(ask(s.root, admin.Wish{Do: do}))
			}
		}
	}
	if n := len(all()); n > len(wishes) {
		t.Errorf("%d wait", n)
	}
	if late, err := asksWaiting(s.root, time.Now().Add(asksKept+time.Minute)); err != nil || len(late) != 0 {
		t.Errorf("the next day: %+v %v", late, err)
	}
	s.tellsNoWords("Maya", "Sunday")
}

// Whether the pages online are the ones that were sent is looked at with no
// key, and said only when it is so.
func TestPagesThatAreNotOurs(t *testing.T) {
	d := newBoxDesk(t)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	strange := func(when string, want bool) {
		t.Helper()
		d.is(changePages(d.root, nil, func(k *pagesKept) { k.Moved = time.Now().Add(-time.Hour) }))
		d.is(changeBox(d.root, d.kept().App, nil, func(st *boxState) { st.Checked = time.Time{} }))
		if err := d.o.stillOurs(t.Context()); err != nil {
			t.Errorf("%s: %v", when, err)
		}
		if got := d.kept().Strange; got != want {
			t.Errorf("%s: %v", when, got)
		}
	}
	strange("as it was sent", false)
	d.is(changePages(d.root, nil, func(k *pagesKept) { k.Moved = time.Now().AddDate(1, 0, 0) }))
	d.is(changeBox(d.root, d.kept().App, nil, func(st *boxState) { st.Checked = time.Time{} }))
	d.sky.Log = nil
	if d.is(d.o.stillOurs(t.Context())); len(d.sky.Log) == 0 {
		t.Error("sent while the clock was ahead, they are not looked at for a year")
	}
	d.asks("Another word")
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	d.sky.Log = nil
	d.is(d.o.stillOurs(t.Context()))
	if len(d.sky.Log) != 0 {
		t.Error("it looks while the change is on its way")
	}
	it := d.sky.Scripts["my-shop"]
	it.Live = 0
	d.o.keep.HTTP = &http.Client{Transport: d.sky}
	strange("one place has the version before for a minute", false)
	it.Live = 1
	d.sky.Meanwhile = func(r *http.Request) int { return 0 }
	d.sky.Cut = func(r *http.Request) pretend.When {
		if r.URL.Host != "api.cloudflare.com" {
			return pretend.Before
		}
		return pretend.Never
	}
	strange("with no line", false)
	d.sky.Cut = nil
	before := len(d.sky.Log)
	d.is(d.o.stillOurs(t.Context()))
	if len(d.sky.Log) != before {
		t.Error("it looks more than once an hour")
	}

	// Somebody puts a page of theirs there.
	page := it.Versions[1]["/contact/index.html"]
	d.sky.Files["theirs"] = []byte("<form action=https://elsewhere.example>")
	it.Versions[1]["/contact/index.html"] = "theirs"
	strange("a form of somebody else's", true)
	n := 0
	events, err := audit.Read(auditPath(d.root))
	d.is(err)
	for _, e := range events {
		if e.Action == "pages.strange" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("it is in the log %d times", n)
	}
	strange("and still", true)
	it.Versions[1]["/contact/index.html"] = page
	strange("when it is mended there", false)
	// A version nobody here sent, whose pages look the same.
	it.Versions, it.Build = append(it.Versions, it.Versions[1]), append(it.Build, "x")
	it.Live = 2
	strange("another version of it runs", true)
	d.asks("Mine again")
	if run := d.puts(); run.Problem != "" || d.kept().Strange {
		t.Errorf("put back: %+v", run)
	}
	strange("after that", false)
}

// An edge that is out of order, or that wants to see a person, says nothing
// about whose page it is.
func TestABusyPageIsNoStranger(t *testing.T) {
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status); fmt.Fprint(w, "x") }))
	defer srv.Close()
	was := boxHTTP
	boxHTTP = srv.Client()
	t.Cleanup(func() { boxHTTP = was })
	for s, want := range map[int]bool{200: true, 404: true, 301: true, 403: false, 429: false, 500: false, 503: false} {
		status = s
		if sum, ok := pageNow(t.Context(), srv.URL); ok != want || ok == (sum == "") {
			t.Errorf("%d: %q %v", s, sum, ok)
		}
	}
}

// A button to buy goes on working until no page that is online has it.
func TestALinkIsClosedAfterThePagesAreGone(t *testing.T) {
	d := newBoxDesk(t)
	link := func(ref, url string) pay.Link {
		return pay.Link{Offer: pay.Offer{ID: ref, Title: ref, Amount: 100, Currency: "GBP"}, URL: url, Provider: pay.ProviderStripe, Ref: ref, Made: time.Now(), Mode: pay.ModeTest}
	}
	d.is(os.MkdirAll(filepath.Dir(payBookPath(d.root)), 0o700))
	d.is(saveJSON(payBookPath(d.root), &pay.Book{Links: []pay.Link{link("shown", "https://buy.stripe.com/t_shown"), link("unseen", "https://buy.stripe.com/t_unseen")}}))
	d.is(changePages(d.root, nil, func(k *pagesKept) {
		k.App, k.Site, k.Live = shopApp, "https://my-shop.mine.workers.dev", "one"
		k.Sets = []pagesSet{{Online: cloudput.Online{Build: "one"}, Buys: []string{"shown"}}}
	}))
	shown := shownOnline(d.root)
	if !shown("shown") || shown("unseen") {
		t.Error("what the pages online sell")
	}
	d.is(changePages(d.root, nil, func(k *pagesKept) { k.Sets[0].Buys = nil }))
	if shown := shownOnline(d.root); !shown("shown") || !shown("unseen") {
		t.Error("what a set from before shows is not known, and its links are closed")
	}
	d.is(changePages(d.root, nil, func(k *pagesKept) { k.Going, k.Sets[0].Buys = &pagesSet{Buys: []string{"unseen"}}, []string{} }))
	if shown := shownOnline(d.root); shown("shown") || !shown("unseen") {
		t.Error("what is on its way sells")
	}
	files := map[string][]byte{"index.html": []byte(`<a href="https://buy.stripe.com/t_shown">Buy</a>`), "x.txt": []byte("https://buy.stripe.com/t_unseen")}
	if got, err := buysIn(d.root, files); err != nil || !slices.Equal(got, []string{"shown"}) {
		t.Errorf("what files sell: %v %v", got, err)
	}
	if b, _ := buysIn(filepath.Join(t.TempDir(), "x"), files); b == nil {
		t.Error("no links at all is the same as not knowing")
	}
}
