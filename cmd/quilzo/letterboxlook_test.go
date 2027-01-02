// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
)

// boxShop is a web app that is online beside its letterbox, which is a pretended
// one, and somebody who visits it.
type boxShop struct {
	*testing.T
	root string
	sky  *pretend.Cloudflare
	box  *pretend.Box
	keys *letterbox.Keys
	who  *pretend.Visitor
	ver  string
	by   *Caller
	// erased are the messages and bookings that are meant to be gone here.
	erased map[string]bool
	asked  int
}

// keysIn has the keys be in a folder of this test.
func keysIn(t *testing.T, dir string) {
	t.Helper()
	was := cloudKeyFile
	cloudKeyFile = func() (string, error) { return filepath.Join(dir, "cloudflare.key"), nil }
	t.Cleanup(func() { cloudKeyFile = was })
}

// quickly has nothing wait as long as it does out there.
func quickly(t *testing.T) {
	t.Helper()
	waits, edge, ready := letterbox.Waits, edgePause, boxReadySoon
	letterbox.Waits.Open, letterbox.Waits.Pause, letterbox.Waits.Longest, letterbox.Waits.Ready = 0, time.Millisecond, time.Millisecond, 50*time.Millisecond
	edgePause, boxReadySoon = time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { letterbox.Waits, edgePause, boxReadySoon = waits, edge, ready })
}

// through has the questions go to sky, and every one looked at.
func through(t *testing.T, to http.RoundTripper) {
	t.Helper()
	was := boxHTTP
	boxHTTP = &http.Client{Transport: to}
	t.Cleanup(func() { boxHTTP = was })
}

const shopApp = "0123456789abcdef01234567"

func contactForm() form.Form {
	return form.Form{Name: "contact", Label: "Write to us", Notice: "We read it and nobody else does.", Purpose: "To answer you", RetentionDays: 90, Fields: []form.Field{
		{Name: "name", Label: "Name", Kind: form.Line, Required: true},
		{Name: "message", Label: "Message", Kind: form.Para, Required: true}}}
}

func allDay() *booking.Setup {
	s := &booking.Setup{Zone: "UTC", Week: map[string][]booking.Span{}, Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 30}}}
	for _, d := range booking.Days {
		s.Week[d] = []booking.Span{{From: "00:00", To: "24:00"}}
	}
	return s
}

func openBoxShop(t *testing.T) *boxShop {
	t.Helper()
	quickly(t)
	keysIn(t, filepath.Join(t.TempDir(), "k"))
	s := &boxShop{T: t, root: storeFolder(t) + "/st", by: asAdmin("dana"), erased: map[string]bool{}}
	if err := cmdInit(s.root); err != nil {
		t.Fatal(err)
	}
	f := contactForm()
	s.ver = f.Version()
	s.is(saveForms(s.root, &form.Set{Forms: []form.Form{f}}))
	s.is(saveBookingSetup(s.root, allDay(), s.by, "test"))
	s.is(keepForms(s.root, map[string]string{"contact": s.ver}))
	keys, err := letterbox.NewKeys(shopApp)
	s.is(err)
	s.is(saveBoxKeys(keys))
	s.keys, s.sky = keys, pretend.New(t)
	at, box := s.sky.Put(cloudput.BoxName("my-shop"), keys, nil, nil)
	s.box = box
	site := "https://my-shop.mine.workers.dev"
	s.is(changePages(s.root, nil, func(k *pagesKept) {
		k.App, k.Name, k.Site, k.Live = shopApp, "my-shop", site, "one"
		k.Box = &pagesBox{At: at, Version: js.Version, Listens: listensTo(keys), Key: 1, Safe: 1}
		k.Sets = []pagesSet{{Online: cloudput.Online{Build: "one", Name: "my-shop", Site: site}, When: time.Now().UTC(),
			Box: &boxSet{Forms: map[string]string{"contact": s.ver}, Services: allDay().Services, Pages: []string{"/", "/contact"}, Codes: []string{"flyer"}, Key: 1}}}
	}))
	s.who = &pretend.Visitor{Sky: s.sky, At: at, Origin: site, Keys: keys}
	through(t, s)
	return s
}

func (s *boxShop) is(err error) {
	s.Helper()
	if err != nil {
		s.Fatal(err)
	}
}

// RoundTrip holds each question to the one rule there is: what it says is on
// the disk here is on the disk.
func (s *boxShop) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/pc" {
		s.asked++
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var q struct{ Since int64 }
		line, _, _ := bytes.Cut(body, []byte("\n"))
		if err := json.Unmarshal(line, &q); err != nil {
			s.Error(err)
		}
		s.hasAllUpTo(q.Since)
	}
	return s.sky.RoundTrip(r)
}

func (s *boxShop) hasAllUpTo(since int64) {
	now := time.Now
	if s.sky.Now != nil {
		now = s.sky.Now
	}
	if since > now().UnixMilli() {
		return // that is no number of its own, and it takes it for none
	}
	for _, l := range s.box.Letters {
		if l.N > since || s.erased[l.ID] || s.erased[l.Number] || strings.HasPrefix(l.Name, "-") {
			continue
		}
		if fileExists(filepath.Join(unreadableDir(s.root), l.ID+".bin")) {
			continue
		}
		at := filepath.Join(submissionDir(s.root), l.Name, l.ID+".json")
		if l.Kind != letterbox.KindForm {
			at = filepath.Join(bookingsDir(s.root), "details", l.Number+".json")
		}
		if b, err := atomicfile.Read(at); err != nil || !json.Valid(b) {
			s.Errorf("the letterbox is told that a %s is here, and it is not: %v", l.Kind, err)
		}
	}
	for number, x := range s.box.Books {
		if x.N > since || s.erased[number] || !fileExists(filepath.Join(bookingsDir(s.root), "calendar")) {
			continue
		}
		here, err := s.book().Find(number)
		if err != nil || x.Gone != 0 && here.Live() {
			s.Errorf("the letterbox is told that what became of a booking is here, and it is not: %+v %v", here, err)
		}
	}
}

func (s *boxShop) book() *booking.Book {
	s.Helper()
	b, err := openBookings(s.root)
	s.is(err)
	return b
}

// look is one look that has to go well.
func (s *boxShop) look() admin.Looked {
	s.Helper()
	got, err := fetchLetters(s.Context(), s.root)
	s.is(err)
	return got
}

// shutDays are the days on which the letterbox takes no booking at all.
func (s *boxShop) shutDays() (days []string) {
	for _, d := range s.box.Hours.Days {
		if len(d.Open) == 0 {
			days = append(days, d.Date)
		}
	}
	return days
}

func (s *boxShop) state() *boxState {
	s.Helper()
	st, err := loadBox(s.root, shopApp)
	s.is(err)
	return st
}

func (s *boxShop) messages() []form.Submission {
	s.Helper()
	subs, err := openSubmissions(s.root)
	s.is(err)
	all, err := subs.List("contact")
	s.is(err)
	return all
}

// today is who came today, as it is kept here.
func (s *boxShop) today() analytics.Day {
	s.Helper()
	days, err := analytics.Read(analytics.Online(analyticsDir(s.root)), 1, time.Now().UTC())
	s.is(err)
	if len(days) == 0 {
		return analytics.Day{}
	}
	return days[0]
}

// writes has somebody send a message, and books a time.
func (s *boxShop) writes(words string) string {
	s.Helper()
	id, said := s.who.Write("contact", s.ver, map[string]string{"name": "Maya", "message": words})
	if !said.OK {
		s.Fatalf("a message was not taken: %+v", said)
	}
	return id
}

func (s *boxShop) books(at time.Time, name string) (number, code string) {
	s.Helper()
	code, said := s.who.Book("cut", at.Unix(), map[string]string{"name": name, "phone": "0123 456789"})
	if !said.OK {
		s.Fatalf("a booking was not taken: %+v", said)
	}
	return said.Number, code
}

// tenIn is ten in the morning, so many days from now.
func tenIn(n int) time.Time {
	return time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, n).Add(10 * time.Hour)
}

func TestWhatPeopleSendOnlineComesHere(t *testing.T) {
	s := openBoxShop(t)
	if got := s.look(); got.Messages+got.Bookings+got.Unreadable != 0 {
		t.Errorf("an empty one: %+v", got)
	}
	if st := s.state(); !st.Tested || st.Problem != "" || len(s.box.Letters) != 0 {
		t.Errorf("after the first look: %+v, %d letters there", st, len(s.box.Letters))
	}
	s.who.Open("/contact", "https://news.example/today", "flyer")
	s.who.Open("/not-a-page", "", "")
	one := s.writes("Do you bake on Sunday?")
	number, code := s.books(tenIn(3), "Ben")
	other, _ := s.books(tenIn(4), "Cleo")
	if got := s.look(); got.Messages != 1 || got.Bookings != 2 || got.Cancelled+got.Unreadable+got.Late != 0 {
		t.Errorf("a message and two bookings: %+v", got)
	}
	all := s.messages()
	if len(all) != 1 || all[0].ID != one || all[0].Values["message"] != "Do you bake on Sunday?" || all[0].Junk != "" || all[0].Came == 0 || all[0].Ver != s.ver {
		t.Errorf("the message: %+v", all)
	}
	x, err := s.book().Find(number)
	who, derr := s.book().ReadDetails(number)
	if err != nil || derr != nil || !x.Start.Equal(tenIn(3)) || who.Name != "Ben" || who.Source != booking.Online || x.Token != letterbox.CodeHash(code) || x.Came == nil || x.Came.Before(who.At) {
		t.Errorf("the booking: %+v %+v %v %v", x, who, err, derr)
	}
	if day := s.today(); day.Views != 2 || day.Pages["/contact"].Views != 1 || day.Links["flyer"] != 1 {
		t.Errorf("who came: %+v", day)
	}

	// The visitor takes one back, and here the other is cancelled, a message is
	// deleted, somebody rings, and a morning is kept free.
	if said := s.who.Cancel(number, code); said.State != "cancelled" {
		t.Fatalf("%+v", said)
	}
	s.is(cancelBooking(s.root, other, false, s.by))
	subs, err := openSubmissions(s.root)
	s.is(err)
	s.is(subs.Delete("contact", one))
	s.erased[one] = true
	rang, _, err := addBooking(s.root, booking.ByHand{Service: "cut", Start: tenIn(5), Who: booking.Details{Name: "Dev", Phone: "0999"}}, s.by)
	s.is(err)
	free, _, err := blockTime(s.root, tenIn(6), tenIn(6).Add(2*time.Hour), "the dentist", s.by)
	s.is(err)
	if got := s.look(); got.Cancelled != 1 || got.Messages+got.Bookings != 0 {
		t.Errorf("one taken back: %+v", got)
	}
	if x, err := s.book().Find(number); err != nil || x.Live() || x.By != "visitor" {
		t.Errorf("taken back by who made it: %+v %v", x, err)
	}
	for number, gone := range map[string]bool{other: true, rang.ID: false, free.ID: false} {
		if b := s.box.Books[number]; b == nil || (b.Gone != 0) != gone {
			t.Errorf("what was done here to %s is not there: %+v", number, b)
		}
	}
	for _, l := range s.box.Letters {
		if l.ID == one {
			t.Error("a message that was deleted here is there still")
		}
		if plain := string(l.Sealed); strings.Contains(plain, "Dev") || strings.Contains(plain, "dentist") {
			t.Error("who rang went there for everybody to read")
		}
	}
	if said := s.who.Free("cut", ""); !offers(said, tenIn(4)) || offers(said, tenIn(5)) || offers(said, tenIn(6).Add(time.Hour)) {
		t.Error("the free times online are not those of the calendar here")
	}

	// Somebody is forgotten, here and there.
	s.is(cancelBooking(s.root, rang.ID, true, s.by))
	s.erased[rang.ID] = true
	s.look()
	if s.box.Books[rang.ID].Gone == 0 || slices.ContainsFunc(s.box.Letters, func(l letterbox.Letter) bool { return l.Number == rang.ID }) {
		t.Error("who was forgotten here is known there still")
	}
	// Nothing more is said of what was said, and nothing comes twice.
	before := s.asked
	if got := s.look(); got.Messages+got.Bookings+got.Cancelled != 0 || s.asked != before+1 {
		t.Errorf("a look with nothing new: %+v in %d questions", got, s.asked-before)
	}
	if x, err := s.book().Find(rang.ID); err != nil || x.Live() || x.Came != nil {
		t.Errorf("%+v %v", x, err)
	}
	if _, err := s.book().ReadDetails(rang.ID); err == nil {
		t.Error("who was forgotten came back")
	}
	s.tellsNoWords("Maya", "Sunday", "Ben", "0123", "Dev", "dentist", number, one)
}

func offers(said pretend.Said, at time.Time) bool {
	return slices.ContainsFunc(said.Days, func(d pretend.FreeDay) bool {
		return slices.ContainsFunc(d.Times, func(f pretend.FreeTime) bool { return f.At == at.Unix() })
	})
}

// tellsNoWords holds the log to it that looks are in it, and how many came,
// and nothing of what did.
func (s *boxShop) tellsNoWords(words ...string) {
	s.Helper()
	events, err := audit.Read(auditPath(s.root))
	s.is(err)
	looks := 0
	for _, e := range events {
		if e.Action != "letters.fetched" {
			continue
		}
		looks++
		b, _ := json.Marshal(e)
		for _, x := range words {
			if strings.Contains(string(b), x) {
				s.Errorf("the log has %q in it: %s", x, b)
			}
		}
	}
	if looks == 0 {
		s.Error("the log does not say that messages were fetched")
	}
}

// busyBoxShop is one with some of everything in its letterbox, and some of
// everything to tell it.
func busyBoxShop(t *testing.T) *boxShop {
	t.Helper()
	s := openBoxShop(t)
	s.look()
	first := s.writes("the first")
	number, _ := s.books(tenIn(2), "Ann")
	s.look()

	s.who.Open("/", "", "")
	for i := range 5 {
		s.writes(fmt.Sprint("number ", i))
	}
	_, code := s.books(tenIn(3), "Ben")
	s.books(tenIn(3).Add(time.Hour), "Cleo")
	for n, x := range s.box.Books {
		if x.Code == letterbox.CodeHash(code) {
			s.who.Cancel(n, code)
		}
	}
	s.box.Letters = append(s.box.Letters, letterbox.Letter{N: s.box.Letters[len(s.box.Letters)-1].N + 1, ID: strings.Repeat("e", 32), Kind: letterbox.KindForm,
		Name: "contact", Ver: s.ver, Key: 1, At: time.Now().UnixMilli(), Len: 1110, Sealed: bytes.Repeat([]byte{7}, 1110)})
	time.Sleep(2 * time.Millisecond) // the one put in has a later number than is given next
	subs, err := openSubmissions(s.root)
	s.is(err)
	s.is(subs.Delete("contact", first))
	s.is(cancelBooking(s.root, number, true, s.by))
	s.erased[first], s.erased[number] = true, true
	_, _, err = addBooking(s.root, booking.ByHand{Service: "cut", Start: tenIn(3).Add(time.Hour), Who: booking.Details{Name: "Dev"}}, s.by)
	s.is(err)
	_, _, err = blockTime(s.root, tenIn(6), tenIn(6).Add(2*time.Hour), "", s.by)
	s.is(err)
	set := allDay()
	set.Closed = []string{tenIn(8).Format(time.DateOnly)}
	s.is(saveBookingSetup(s.root, set, s.by, "test"))
	return s
}

// all is everything that is kept here of what people sent, and everything the
// letterbox has, without what two rehearsals have differently.
func (s *boxShop) all() map[string]any {
	s.Helper()
	out := map[string]any{}
	words := []string{}
	for _, x := range s.messages() {
		words = append(words, x.Values["message"])
	}
	slices.Sort(words)
	out["messages"] = words
	list, err := s.book().List(time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 0, 30))
	s.is(err)
	var books []string
	for _, x := range list {
		books = append(books, fmt.Sprint(x.When.Start, x.When.Live(), x.When.By, x.When.Blocked, x.Who.Name))
	}
	slices.Sort(books)
	out["bookings"] = books
	events, _, err := adminEvents(s.root).Read(0, 1000)
	s.is(err)
	var told []string
	for _, e := range events {
		told = append(told, string(e.Type)+" "+e.Subject)
	}
	slices.Sort(told)
	out["told"] = told
	closed, _ := os.ReadDir(unreadableDir(s.root))
	out["unreadable"] = len(closed)
	out["views"] = s.today().Views
	var there []string
	for _, x := range s.box.Books {
		there = append(there, fmt.Sprint(x.Start, x.Gone != 0, x.By, x.Blocked, x.Own))
	}
	slices.Sort(there)
	out["there"] = there
	out["letters there"] = len(s.box.Letters)
	out["closed days there"] = s.box.Hours.Closed
	out["days shut there"] = len(s.shutDays())
	st := s.state()
	out["state"] = fmt.Sprint(len(st.Letters), len(st.Books), st.Day, st.Tested, st.Since > 0)
	return out
}

func (s *boxShop) same(want map[string]any, when string) {
	s.Helper()
	got := s.all()
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if !reflect.DeepEqual(want[k], got[k]) {
			s.Errorf("%s, %s: %v, and it should be %v", when, k, got[k], want[k])
		}
	}
}

// A letterbox that somebody else got hold of deletes nothing here.
func TestTheLetterboxDeletesNothingHere(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	id := s.writes("the first")
	number, _ := s.books(tenIn(2), "Ann")
	s.look()
	n := s.state().Since
	s.box.Erased = append(s.box.Erased, pretend.Erased{N: n + 1, ID: id}, pretend.Erased{N: n + 2, ID: number})
	s.writes("the second")
	s.look()
	if all := s.messages(); len(all) != 2 {
		t.Errorf("%d messages of 2", len(all))
	}
	if who, err := s.book().ReadDetails(number); err != nil || who.Name != "Ann" {
		t.Errorf("who booked: %+v %v", who, err)
	}
}

// However often a look is stopped, and wherever, nothing is lost and nothing is
// there twice.
func TestALookThatIsStoppedAnywhereLosesNothing(t *testing.T) {
	whole := busyBoxShop(t)
	whole.look()
	want := whole.all()
	if fmt.Sprint(want["messages"]) != "[number 0 number 1 number 2 number 3 number 4]" || want["unreadable"] != 1 || len(want["bookings"].([]string)) != 5 {
		t.Fatalf("what should come: %v", want)
	}

	errOff := errors.New("the power is gone")
	was := boxStep
	t.Cleanup(func() { boxStep = was })
	for stop := 1; ; stop++ {
		s := busyBoxShop(t)
		steps, where := 0, ""
		boxStep = func(what string) error {
			if steps++; steps == stop {
				where = what
				return errOff
			}
			return nil
		}
		_, err := fetchLetters(t.Context(), s.root)
		boxStep = was
		if where == "" {
			s.is(err)
			if stop < 7 {
				t.Errorf("only %d places to stop at", stop-1)
			}
			break
		}
		if !errors.Is(err, errOff) {
			t.Fatalf("stopped before %s: %v", where, err)
		}
		s.look()
		s.same(want, fmt.Sprintf("stopped at step %d, before %s", stop, where))
	}

	for _, when := range []pretend.When{pretend.Before, pretend.After, pretend.Halfway} {
		for stop := 1; ; stop++ {
			s := busyBoxShop(t)
			asked, cut := 0, false
			s.sky.Cut = func(r *http.Request) pretend.When {
				if asked++; asked == stop {
					cut = true
					return when
				}
				return pretend.Never
			}
			_, err := fetchLetters(t.Context(), s.root)
			s.sky.Cut = nil
			if !cut {
				s.is(err)
				break
			}
			s.look()
			s.same(want, fmt.Sprintf("question %d cut off (%d)", stop, when))
		}
	}
}

// The line cuts long answers off: smaller ones are asked for, down to single
// letters.
func TestAThinLineBringsOneAtATime(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	for i := range 12 {
		s.writes(fmt.Sprint("number ", i))
	}
	s.sky.Cut = func(r *http.Request) pretend.When {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var q struct{ Max int }
		line, _, _ := bytes.Cut(body, []byte("\n"))
		_ = json.Unmarshal(line, &q)
		if q.Max > 5000 {
			return pretend.Halfway
		}
		return pretend.Never
	}
	if got := s.look(); got.Messages != 12 {
		t.Errorf("%+v", got)
	}
}

// A letterbox that does not know the number this computer is at was put back to
// an earlier day. It begins with the first it has, and this computer goes on
// from there and does not ask for the same part for ever.
func TestALetterboxThatWasPutBackIsFollowed(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	for i := range 12 {
		s.writes(fmt.Sprint("number ", i))
	}
	s.is(changeBox(s.root, shopApp, nil, func(st *boxState) { st.Since = time.Now().Add(time.Hour).UnixMilli() }))
	before, came := s.asked, 0
	for range 3 {
		got, err := lookInto(t.Context(), s.root, func(l *boxLook) { l.max = smallestPart })
		s.is(err)
		came += got.Messages
	}
	if asked := s.asked - before; came != 12 || asked > 14 || s.state().Since > time.Now().UnixMilli() {
		t.Errorf("%d came in %d questions, and it is at %d", came, asked, s.state().Since)
	}
}

// A letter that does not open is kept as it came, and keeps no other from
// coming.
func TestALetterThatDoesNotOpenIsKept(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	s.writes("good")
	s.writes("broken on the way")
	last := &s.box.Letters[len(s.box.Letters)-1]
	last.Sealed[200] ^= 1
	s.writes("good too")
	if got := s.look(); got.Messages != 2 || got.Unreadable != 1 {
		t.Errorf("%+v", got)
	}
	b, err := os.ReadFile(filepath.Join(unreadableDir(s.root), last.ID+".bin"))
	if err != nil || !bytes.HasSuffix(b, last.Sealed) || !bytes.Contains(b, []byte(last.ID)) {
		t.Errorf("it is not kept as it came: %v", err)
	}
	if got := s.look(); got.Unreadable != 0 {
		t.Errorf("it is counted again: %+v", got)
	}
	if n := sweepUnreadable(s.root, time.Now().Add(29*24*time.Hour)); n != 0 {
		t.Error("it goes before its time")
	}
	if n := sweepUnreadable(s.root, time.Now().Add(31*24*time.Hour)); n != 1 {
		t.Error("it is kept for ever")
	}
}

// What was locked with a key that was lost is read once a copy that has the key
// is opened here, also where the disk is busy, and nobody comes back who was
// forgotten meanwhile.
func TestALetterOpensWhenItsKeyIsBack(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	first := s.writes("before the key was lost")
	number, _ := s.books(tenIn(2), "Ann")
	gone, _ := s.books(tenIn(3), "Bo")
	copied, err := s.keys.ForBackup()
	s.is(err)
	other := &letterbox.Keys{App: shopApp, Letters: slices.Clone(s.keys.Letters), Sign: s.keys.Sign}
	s.is(other.Renew(time.Now(), false))
	other.Letters = other.Letters[1:]
	s.is(saveBoxKeys(other))
	if got := s.look(); got.Unreadable != 3 || got.Messages != 0 || got.Bookings != 2 {
		t.Fatalf("with another key: %+v", got)
	}
	s.is(cancelBooking(s.root, gone, true, s.by))
	s.erased[gone] = true
	if got := s.look(); got.Unreadable+got.Messages != 0 {
		t.Errorf("once more: %+v", got)
	}

	s.is(atomicfile.Write(filepath.Join(s.root, filepath.FromSlash(copiedKeys)), copied, 0o600))
	// At first neither of their files can be taken away. The look goes on.
	tries, was := 0, boxStep
	t.Cleanup(func() { boxStep = was })
	boxStep = func(what string) error {
		if what == "opened" {
			tries++
			return errors.New("the disk is busy")
		}
		return nil
	}
	s.writes("after the key was back")
	if got := s.look(); tries != 2 || got.Messages != 2 {
		t.Fatalf("with the key, %d were done with: %+v", tries, got)
	}
	if all := s.messages(); !slices.ContainsFunc(all, func(m form.Submission) bool { return m.Values["message"] == "before the key was lost" }) {
		t.Errorf("the message: %+v", all)
	}
	// Whoever is deleted before that file is gone does not come out of it again.
	subs, err := openSubmissions(s.root)
	s.is(err)
	s.is(subs.Delete("contact", first))
	s.erased[first] = true
	boxStep = was
	s.look()
	if all := s.messages(); len(all) != 1 || all[0].ID == first {
		t.Errorf("what was deleted: %+v", all)
	}
	if who, err := s.book().ReadDetails(number); err != nil || who.Name != "Ann" {
		t.Errorf("who booked: %+v %v", who, err)
	}
	if _, err := s.book().ReadDetails(gone); err == nil {
		t.Error("who was forgotten came back")
	}
	if left, err := os.ReadDir(unreadableDir(s.root)); err != nil || len(left) != 0 {
		t.Errorf("%d are kept as if they did not open: %v", len(left), err)
	}
	if got := s.look(); got.Messages+got.Bookings+got.Unreadable != 0 {
		t.Errorf("it is counted again: %+v", got)
	}
	// Whoever is forgotten here is forgotten there.
	s.is(cancelBooking(s.root, number, true, s.by))
	s.erased[number] = true
	s.look()
	if slices.ContainsFunc(s.box.Letters, func(l letterbox.Letter) bool { return l.Number == number || l.ID == first }) {
		t.Error("and is known there still")
	}
}

// Spam is kept apart and not lost, and nobody is told of it.
func TestWhatNoPersonSentIsKeptApart(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	_, said := s.who.Write("contact", s.ver, map[string]string{"name": "x"}) // with nothing in the message
	if !said.OK {
		t.Fatalf("%+v", said)
	}
	got := s.look()
	all := s.messages()
	if got.Messages != 0 || len(all) != 1 || all[0].Junk == "" {
		t.Errorf("%+v, %+v", got, all)
	}
}

// A form that was changed or taken away since is not needed to read what was
// written on it, nor to let go of it in time.
func TestAMessageOutlivesItsForm(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	s.writes("before the form was gone")
	s.is(saveForms(s.root, &form.Set{}))
	if got := s.look(); got.Messages != 1 || len(s.messages()) != 1 {
		t.Errorf("%+v", got)
	}
	job, ok := retentionJob(s.root)
	if !ok {
		t.Fatal("nothing is ever let go")
	}
	f := contactForm()
	later := time.Now().Add(f.Retention() + 24*time.Hour)
	if _, err := job.Do(later); err != nil || len(s.messages()) != 0 {
		t.Errorf("it is kept for ever: %v, %d", err, len(s.messages()))
	}
	// And so it goes there.
	for _, l := range s.box.Letters {
		s.erased[l.ID] = true
	}
	s.look()
	if len(s.box.Letters) != 0 {
		t.Error("it is there still")
	}
}

// Two programs that look at once take turns, and nothing comes twice.
func TestTwoLooksAtOnceTakeTurns(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	for i := range 8 {
		s.writes(fmt.Sprint("number ", i))
	}
	type came struct {
		admin.Looked
		err error
	}
	done := make(chan came)
	for range 4 {
		go func() {
			got, err := fetchLetters(t.Context(), s.root)
			done <- came{got, err}
		}()
	}
	sum := 0
	for range 4 {
		c := <-done
		if c.err != nil {
			t.Error(c.err)
		}
		sum += c.Messages
	}
	if sum != 8 || len(s.messages()) != 8 {
		t.Errorf("%d came, and %d are here", sum, len(s.messages()))
	}
}

// A failing disk can leave what is known of the letterbox empty or half there.
// Then all that is still online comes once more, nothing of it twice, and what
// was done here meanwhile goes there.
func TestWhatIsKnownIsFoundOutAgain(t *testing.T) {
	for _, left := range []string{"", `{"app":"0123`, `[]`} {
		s := openBoxShop(t)
		s.look()
		s.writes("one")
		number, _ := s.books(tenIn(3), "Ben")
		s.look()
		s.writes("two")
		s.is(cancelBooking(s.root, number, false, s.by))
		set := allDay()
		set.Closed = []string{tenIn(9).Format(time.DateOnly)}
		s.is(saveBookingSetup(s.root, set, s.by, "test"))
		s.box.Swept = s.box.Letters[0].N - 1
		for _, at := range []string{boxStatePath(s.root), asksPath(s.root)} {
			s.is(os.WriteFile(at, []byte(left), 0o600))
		}
		if got := s.look(); got.Messages != 1 || got.Bookings+got.Cancelled != 0 || len(s.messages()) != 2 {
			t.Errorf("%q: %+v, and %d are here", left, got, len(s.messages()))
		}
		if b := s.box.Books[number]; b.Gone == 0 || !slices.Equal(s.shutDays(), set.Closed) {
			t.Errorf("%q: what was done here is not there: %+v", left, b)
		}
		if st := s.state(); st.Anew || st.HoursOlder || !st.Missing[1].IsZero() || st.Since == 0 {
			t.Errorf("%q: nobody is to be asked or told anything: %+v", left, st)
		}
		s.is(ask(s.root, admin.Wish{Do: "pause", By: "Claude"}))
		if all, err := asksWaiting(s.root, time.Now()); err != nil || len(all) != 1 {
			t.Errorf("%q: %v %v", left, all, err)
		}
	}
}

// What is wrong is said in plain words, and it waits longer each time.
func TestALookThatFailsSaysWhyAndWaits(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	for _, x := range []struct {
		name string
		make func()
		want string
	}{
		{"no line", func() { s.sky.Cut = func(*http.Request) pretend.When { return pretend.Before } }, "online"},
		{"the day's allowance is used", func() { s.sky.UsedUp = true }, ""},
		{"another computer looks after it", func() {
			other, err := letterbox.NewKeys(shopApp)
			s.is(err)
			s.box.PC = listening(other)
		}, "Another computer"},
	} {
		pc := s.box.PC
		x.make()
		_, err := fetchLetters(t.Context(), s.root)
		st := s.state()
		if err == nil || st.Problem == "" || !strings.Contains(st.Problem, x.want) || st.Fails != 1 || !st.Next.After(time.Now()) {
			t.Errorf("%s: %v, %+v", x.name, err, st)
		}
		if _, err := fetchLetters(t.Context(), s.root); err == nil || s.state().Fails != 2 {
			t.Errorf("%s: it is not counted", x.name)
		}
		s.sky.Cut, s.sky.UsedUp, s.box.PC = nil, false, pc
		s.look()
		if st := s.state(); st.Problem != "" || st.Fails != 0 || !st.Next.IsZero() || st.Other || st.Full {
			t.Errorf("%s, and after it: %+v", x.name, st)
		}
	}
	for fails, want := range map[int]time.Duration{1: time.Minute, 2: 5 * time.Minute, 3: 15 * time.Minute, 4: time.Hour, 40: time.Hour} {
		if got := waitAfter(fails); got != want {
			t.Errorf("after %d: %v", fails, got)
		}
	}
	if s.is(os.Remove(pagesPath(s.root))); errors.Is(func() error { _, err := fetchLetters(t.Context(), s.root); return err }(), errNoLetterbox) == false {
		t.Error("a web app that is not online has a letterbox")
	}
}

// The hours go there day by day, and only when they are other hours.
func TestHoursGoThereWhenTheyChange(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	rev := s.box.Hours.Rev
	s.look()
	if s.box.Hours.Rev != rev {
		t.Error("the same hours went twice")
	}
	s.is(bookingPause(s.root, true, s.by))
	s.look()
	if !s.box.Hours.Paused || s.box.Hours.Rev <= rev {
		t.Error("that no bookings are taken did not get there")
	}
	set, err := loadForms(s.root)
	s.is(err)
	f, _ := set.Get("contact")
	f.Closed = true
	s.is(saveForms(s.root, set))
	s.look()
	if !slices.Contains(s.box.Hours.Closed, "contact") {
		t.Error("that a form takes nothing did not get there")
	}
	// Some weeks later there are days there again for as far as can be booked.
	days := len(s.box.Hours.Days)
	later := time.Now().Add(hoursLast + 24*time.Hour)
	s.sky.Now = func() time.Time { return later }
	_, err = lookInto(t.Context(), s.root, func(l *boxLook) { l.now = s.sky.Now; l.c.Now = s.sky.Now })
	s.is(err)
	if got := s.box.Hours.Days; len(got) != days || got[0].Date != later.UTC().Format(time.DateOnly) {
		t.Errorf("%d days from %s on", len(got), got[0].Date)
	}
}

// listening is the key that the letterbox is given to listen to.
func listening(k *letterbox.Keys) ed25519.PublicKey {
	pub, _ := k.Sign.Public().(ed25519.PublicKey)
	return pub
}
