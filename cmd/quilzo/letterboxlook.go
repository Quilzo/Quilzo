// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/webhook"
)

// One look into the letterbox. It asks for what is newer than what is here,
// writes that to the disk, and only then writes down that it is here, which the
// next question tells the letterbox. So the program may be ended, or the power
// go, after any of its writes: the next look is given the same once more, and
// what is here already is recognised by its number.

// errNoLetterbox is a web app that is not online, or went there before it had
// one.
var errNoLetterbox = errors.New("there is no letterbox online to look into. Put your web app online, and it gets one")

// How much one look does before it leaves the rest to the next, and how small
// an answer it asks for where the line cuts the long ones off.
const (
	mostRounds   = 100
	longestLook  = 5 * time.Minute
	usualAnswer  = 256 << 10
	smallestPart = 4096
)

// boxHTTP carries the questions, nil for the guarded way out of this program,
// and boxStep is told before each thing a look writes. A rehearsal changes
// both.
var (
	boxHTTP *http.Client
	boxStep = func(what string) error { return nil }
)

// boxLook is one look.
type boxLook struct {
	root string
	k    *pagesKept
	st   *boxState
	keys *letterbox.Keys
	c    *letterbox.Client
	subs *form.Store
	book *booking.Book
	now  func() time.Time
	// max is how many bytes of letters one answer may bring.
	max int
	// mine is that this computer's pages are on their way, so that what the
	// letterbox was told by another one gives way.
	mine bool
	// anew is that this one began with nothing known, so that what the
	// letterbox was told came from here and gives way too.
	anew bool
	// shut closes it for good, and before is done first of all.
	shut   bool
	before func() error
	came   admin.Looked
	junk   int
	clock  error
	// told is what came that somebody waits to hear of (tell).
	told []webhook.Event
}

// fetchLetters looks once into the letterbox and keeps what is there.
func fetchLetters(ctx context.Context, root string) (admin.Looked, error) {
	return lookInto(ctx, root, func(*boxLook) {})
}

// lookInto is one look, with what the caller sets before it begins. It waits
// for another that goes on, and is a look of its own after it.
func lookInto(ctx context.Context, root string, set func(*boxLook)) (admin.Looked, error) {
	ctx, done := context.WithTimeout(ctx, longestLook)
	defer done()
	unlock, err := holdBox(ctx, root)
	if err != nil {
		return admin.Looked{}, err
	}
	defer unlock()
	l, err := newLook(root)
	if err != nil {
		if l != nil {
			err = l.end(err)
		}
		return admin.Looked{}, err
	}
	set(l)
	if l.before != nil {
		err = l.before()
	}
	if err == nil {
		err = l.openAgain()
	}
	if err == nil {
		err = l.run(ctx)
	}
	if err == nil {
		err = l.test(ctx)
	}
	return l.came, l.end(err)
}

// newLook makes one ready. Where something here is in the way it answers with
// one that only says so.
func newLook(root string) (*boxLook, error) {
	k, err := loadPages(root)
	if err != nil {
		return nil, err
	}
	if k.App == "" || k.Box == nil || k.Box.At == "" {
		return nil, errNoLetterbox
	}
	l := &boxLook{root: root, k: k, now: time.Now, max: usualAnswer}
	if l.st, err = loadBox(root, k.App); err != nil {
		return nil, err
	}
	l.anew = l.st.Anew
	if l.keys, err = loadBoxKeys(root, k.App); errors.Is(err, fs.ErrNotExist) {
		return l, errNoKeys
	} else if err != nil {
		return l, err
	}
	if l.subs, err = openSubmissions(root); err != nil {
		return l, err
	}
	if l.book, err = openBookings(root); err != nil {
		return l, err
	}
	l.c = &letterbox.Client{At: k.Box.At, Keys: l.keys, HTTP: boxHTTP}
	return l, nil
}

// run asks until there is nothing more, here and there.
func (l *boxLook) run(ctx context.Context) error {
	var tell parts
	for round := 0; round < mostRounds || l.shut; round++ {
		ask, err := l.ask(round == 0, tell)
		if err != nil {
			return err
		}
		got, err := l.c.Call(ctx, ask)
		switch clock := (letterbox.ErrClock{}); {
		case errors.As(err, &clock):
			l.clock = clock // what came is good all the same
		case errors.Is(err, letterbox.ErrCut) && l.max > smallestPart:
			l.max = max(l.max/2, smallestPart)
			continue
		case err != nil:
			return err
		}
		if l.st.Self != "" && l.st.Self != got.Self {
			// It was made anew there, and knows nothing of what is here.
			if err := changeBox(l.root, l.k.App, l.st, func(st *boxState) {
				*st = boxState{App: st.App, Self: got.Self, Last: st.Last, New: st.New, Shown: st.Shown}
			}); err != nil {
				return err
			}
			tell, round = parts{}, -1
			continue
		}
		if err := l.take(ask, got); err != nil {
			return err
		}
		if tell, err = l.differs(got); err != nil {
			return err
		}
		if !got.More && tell.none() {
			return nil
		}
	}
	return nil // the rest comes with the next look
}

// ask is the next question: what is not wanted here any more, what was written
// into the calendar here, and what is newer than what is here. What changed in
// the opening hours and the pages goes once it is known what the letterbox
// has, so an old copy of this web app never puts old hours in the place of new
// ones.
func (l *boxLook) ask(first bool, tell parts) (letterbox.Ask, error) {
	a := letterbox.Ask{Since: l.st.Since, Max: l.max, Shut: l.shut, Offer: tell.offer, Hours: tell.hours}
	if first {
		a.SeenFrom, a.SeenBefore = l.days()
	}
	var err error
	if a.Erase, err = l.erased(); err != nil {
		return a, err
	}
	if l.shut {
		return a, nil // nobody looks at its calendar any more
	}
	a.Own, err = l.own()
	return a, err
}

// days are from which day on the counts are wanted, and before which they may
// go there: two weeks of them stay for an old copy of this web app.
func (l *boxLook) days() (from, before string) {
	day, err := time.Parse(time.DateOnly, l.st.Day)
	if err != nil {
		return l.now().AddDate(0, 0, -180).Format(time.DateOnly), ""
	}
	return l.st.Day, day.AddDate(0, 0, -14).Format(time.DateOnly)
}

// inside is what a lock holds: what somebody wrote in a form, or who booked.
type inside struct {
	booking.Details
	Values map[string]string `json:"values"`
	// Code is what whoever booked sees and cancels it with.
	Code string `json:"code"`
	Trap string `json:"trap"`
	Took int64  `json:"took"`
}

// junkBooked is why a booking was probably made by no person, in the words of
// a message that was (form.Arrived).
func (w inside) junkBooked() string {
	return form.Arrived(nil, form.Letter{Trap: w.Trap, Took: w.Took}).Junk
}

// brought is what one answer holds, sorted.
type brought struct {
	messages []form.Submission
	// visitors are the bookings made there, and own those of this calendar.
	visitors, own []booking.Elsewhere
	closed        map[string][]byte
	days          map[string]*analytics.Day
	letters       map[string]boxLetter
	// named are the bookings whose letter says who it is for.
	named map[string]bool
}

// take keeps what one answer brought.
func (l *boxLook) take(ask letterbox.Ask, got *letterbox.Got) error {
	in := l.sort(got)
	for _, step := range []struct {
		what string
		do   func() error
	}{
		{"unreadable", func() error { return l.keepClosed(in.closed) }},
		{"messages", func() error { return l.keepMessages(in.messages) }},
		{"bookings", func() error { return l.keepBookings(in) }},
		{"erased", func() error { return l.forget(got.Erased) }},
		{"counts", func() error { return l.count(in.days) }},
		{"state", func() error { return l.isHere(ask, got, in) }},
	} {
		if err := boxStep(step.what); err != nil {
			return err
		}
		err := step.do()
		l.tell()
		if err != nil {
			return err
		}
	}
	return nil
}

// tell says what came, to the letters to the owner and to the jobs that begin
// with it. It does so as soon as that is on the disk, also where there was no
// room for the rest: the next look finds it here, and takes it for old.
func (l *boxLook) tell() {
	told := l.told
	if l.told = nil; len(told) == 0 {
		return
	}
	for _, ev := range told {
		noteWebhookEvent(l.root, ev)
	}
	inBackground(func() {
		for _, ev := range told {
			postWebhookEvent(l.root, ev)
		}
	})
}

// sort opens the letters, and puts each thing with its like.
func (l *boxLook) sort(got *letterbox.Got) brought {
	in := brought{closed: map[string][]byte{}, days: map[string]*analytics.Day{}, letters: map[string]boxLetter{}, named: map[string]bool{}}
	who := map[string]*booking.Details{}
	sent := map[string]*form.Form{}
	now := l.now()
	for _, x := range got.Letters {
		if x.Kind == letterbox.KindForm && strings.HasPrefix(x.Name, "-") {
			// The one this computer sent to see whether any comes. It is not
			// kept, so it is taken away there with the next question.
			in.letters[x.ID] = boxLetter{Form: x.Name, N: x.N}
			continue
		}
		plain, err := letterbox.Open(l.keys, letterbox.About{Kind: x.Kind, Name: x.Name, Ver: x.Ver, ID: x.ID, Code: x.Code, Start: x.Start}, x.Sealed)
		var w inside
		if err == nil {
			err = json.Unmarshal(plain, &w)
		}
		at := time.UnixMilli(x.At)
		switch {
		case err != nil:
			in.closed[x.ID] = asItCame(x)
		case x.Kind == letterbox.KindForm:
			f, known := sent[x.Ver]
			if !known {
				f = formSent(l.root, x.Ver)
				sent[x.Ver] = f
			}
			if f != nil && f.Name != x.Name {
				f = nil
			}
			in.messages = append(in.messages, form.Arrived(f, form.Letter{ID: x.ID, Form: x.Name, Ver: x.Ver, Values: w.Values, Trap: w.Trap, Took: w.Took, At: at, Came: now}))
			in.letters[x.ID] = boxLetter{Form: x.Name, N: x.N}
		case x.Kind == letterbox.KindBook:
			d := &booking.Details{Name: w.Name, Email: w.Email, Phone: w.Phone, Note: w.Note, At: at.UTC(), Source: booking.Online,
				Page: w.Page, Token: w.Code, Junk: w.junkBooked()}
			if err := d.Clean(); err != nil && d.Junk == "" {
				d.Junk = err.Error()
			}
			who[x.Number] = d
		default:
			who[x.Number] = &w.Details
		}
	}
	for _, x := range got.Books {
		e := booking.Elsewhere{Busy: booking.Busy{ID: x.Number, Service: x.Service, Start: time.Unix(x.Start, 0).UTC(), Minutes: x.Minutes,
			Until: time.Unix(x.Until, 0).UTC(), Token: x.Code, Blocked: x.Blocked != 0, Heard: now.UTC()}, Who: who[x.Number]}
		if x.Gone > 0 {
			at := time.UnixMilli(x.Gone).UTC()
			e.Cancelled, e.By = &at, x.By
		}
		if x.Own != 0 {
			in.own = append(in.own, e)
		} else {
			in.visitors = append(in.visitors, e)
		}
	}
	for number := range who {
		in.named[number] = true
	}
	for _, x := range got.Seen {
		if in.days[x.Day] == nil {
			d := analytics.Counted(x.Day)
			in.days[x.Day] = &d
		}
		in.days[x.Day].Count(x.What, x.Name, x.C)
	}
	return in
}

// asItCame is a letter that does not open, whole: what stands beside it in one
// line, and then the locked bytes.
func asItCame(x letterbox.Letter) []byte {
	b, _ := json.Marshal(x) // words and numbers, which always encode
	return append(append(b, '\n'), x.Sealed...)
}

func (l *boxLook) keepClosed(closed map[string][]byte) error {
	for id, b := range closed {
		at := filepath.Join(unreadableDir(l.root), id+".bin")
		if was, err := atomicfile.Read(at); err == nil && bytes.Equal(was, b) {
			continue
		}
		if err := os.MkdirAll(unreadableDir(l.root), 0o700); err != nil {
			return err
		}
		if err := atomicfile.Write(at, b, 0o600); err != nil {
			return err
		}
		l.came.Unreadable++
	}
	return nil
}

// openAgain reads the letters that did not open when they came, once there is a
// key here that there was not: it was lost, and a copy that has it was opened
// since. One that cannot be read or kept just now is tried again with the next
// look, and holds up nothing else.
func (l *boxLook) openAgain() error {
	var numbers []string
	for _, k := range l.keys.Letters {
		numbers = append(numbers, strconv.FormatUint(uint64(k.N), 10))
	}
	with := strings.Join(numbers, " ")
	closed, _ := os.ReadDir(unreadableDir(l.root)) // there is no such folder before the first
	if len(closed) == 0 || l.st.Tried == with {
		return nil
	}
	read, all := map[string]letterbox.Letter{}, true
	for _, e := range closed {
		at := filepath.Join(unreadableDir(l.root), e.Name())
		switch x, done, err := l.openOne(at); {
		case err != nil:
			all = false
		case done:
			read[at] = x
		}
	}
	l.tell()
	// Whoever is forgotten here is forgotten there too, from now on.
	if err := changeBox(l.root, l.k.App, l.st, func(st *boxState) {
		for _, x := range read {
			if b, ok := st.Books[x.Number]; ok {
				b.Letter = x.ID
				st.Books[x.Number] = b
			} else if x.Kind == letterbox.KindForm {
				st.Letters[x.ID] = boxLetter{Form: x.Name, N: x.N}
			}
		}
	}); err != nil {
		return err
	}
	for at := range read {
		if boxStep("opened") != nil || atomicfile.Remove(at) != nil {
			all = false
		}
	}
	if !all {
		return nil
	}
	return changeBox(l.root, l.k.App, l.st, func(st *boxState) { st.Tried = with })
}

// openOne reads one of them, and keeps what it says as if it came now. It is
// done with unless it does not open still, or its booking is not here.
func (l *boxLook) openOne(at string) (x letterbox.Letter, done bool, err error) {
	b, err := atomicfile.Read(at)
	if err != nil {
		return x, false, err
	}
	line, sealed, _ := bytes.Cut(b, []byte("\n"))
	if json.Unmarshal(line, &x) != nil {
		return x, false, nil
	}
	if _, read := l.st.Letters[x.ID]; read {
		return x, true, nil // only its file stayed, and somebody may have deleted it since
	}
	x.Sealed = sealed
	got := &letterbox.Got{Letters: []letterbox.Letter{x}}
	was := booking.Busy{}
	if x.Kind != letterbox.KindForm {
		switch was, err = l.book.Find(x.Number); {
		case errors.Is(err, booking.ErrNotFound):
			return x, false, nil
		case err != nil:
			return x, false, err
		case !was.Live():
			return x, true, nil // nobody is expected, and who it was is forgotten
		}
		got.Books = []letterbox.Booked{{Number: x.Number}}
	}
	in := l.sort(got)
	if len(in.closed) > 0 {
		return x, false, nil
	}
	if err := l.keepMessages(in.messages); err != nil {
		return x, false, err
	}
	for _, e := range in.visitors {
		e.Busy = was // its time is here, and the letter says who it is for
		if _, _, err := l.takeBookings([]booking.Elsewhere{e}); err != nil {
			return x, false, err
		}
	}
	return x, true, nil
}

func (l *boxLook) keepMessages(all []form.Submission) error {
	fresh, err := l.subs.PutMany(all)
	for _, s := range fresh {
		if s.Junk != "" {
			l.junk++
			continue
		}
		l.came.Messages++
		l.told = append(l.told, webhook.Event{Type: "submitted", Form: s.Form, Ref: s.ID})
	}
	return err
}

func (l *boxLook) keepBookings(in brought) error {
	var tell []webhook.Event
	for _, x := range in.visitors {
		was, err := l.book.Find(x.ID)
		switch {
		case err != nil && !errors.Is(err, booking.ErrNotFound):
			return err
		case err != nil && x.Live() && (x.Who == nil || x.Who.Junk == ""):
			tell = append(tell, webhook.Event{Type: "booked", Service: x.Service, Ref: x.ID})
		case err == nil && was.Live() && !x.Live():
			tell = append(tell, webhook.Event{Type: "booking-cancelled", Service: x.Service, Ref: x.ID})
		}
	}
	added, changed, err := l.takeBookings(in.visitors)
	l.came.Bookings, l.came.Cancelled = l.came.Bookings+added, l.came.Cancelled+changed
	if err != nil {
		// Those of one month may be here, and those of the next not.
		tell = slices.DeleteFunc(tell, func(ev webhook.Event) bool {
			x, ferr := l.book.Find(ev.Ref)
			return ferr != nil || x.Live() != (ev.Type == "booked")
		})
	}
	l.told = append(l.told, tell...)
	if err != nil {
		return err
	}
	// What was written down here before this copy was made, or on the computer
	// before this one, is nothing new.
	_, _, err = l.takeBookings(in.own)
	return err
}

func (l *boxLook) takeBookings(list []booking.Elsewhere) (added, changed int, err error) {
	added, changed, err = l.book.Take(list)
	if not := (booking.NotTaken)(nil); errors.As(err, &not) {
		l.came.Unreadable += len(not)
		err = nil
	}
	return added, changed, err
}

// forget takes away here what was taken away there by another computer, or
// after this copy of the web app was made. At any other time it was this one
// that had it taken away, and then nothing of it is here: whoever got into the
// account at Cloudflare deletes nothing on this computer.
func (l *boxLook) forget(ids []string) error {
	if !l.st.Behind && !l.anew {
		return nil
	}
	byLetter := map[string]string{}
	for number, b := range l.st.Books {
		if b.Letter != "" {
			byLetter[b.Letter] = number
		}
	}
	var forms []string
	for _, id := range ids {
		if number, ok := byLetter[id]; ok {
			id = number
		}
		if booking.ValidID(id) {
			if err := l.book.Forget(id); err != nil {
				return err
			}
			continue
		}
		in := []string{l.st.Letters[id].Form}
		if in[0] == "" {
			if forms == nil {
				var err error
				if forms, err = l.subs.Others(nil); err != nil {
					return err
				}
			}
			in = forms
		}
		for _, name := range in {
			if err := l.subs.Delete(name, id); err != nil && !errors.Is(err, form.ErrNoSubmission) && !strings.HasPrefix(name, "-") {
				return err
			}
		}
	}
	return nil
}

func (l *boxLook) count(days map[string]*analytics.Day) error {
	for _, d := range days {
		if err := analytics.Keep(analytics.Online(analyticsDir(l.root)), *d); err != nil {
			return err
		}
	}
	return nil
}

// isHere has the state say what is here now. This is the one place where
// Since goes on, and all that came up to it is on the disk.
func (l *boxLook) isHere(ask letterbox.Ask, got *letterbox.Got, in brought) error {
	gap := !l.st.Anew && got.Swept > l.st.Since && (l.st.Since > 0 || got.Born < got.Swept)
	now := l.now()
	return changeBox(l.root, l.k.App, l.st, func(st *boxState) {
		if gap {
			st.Missing = [2]time.Time{time.UnixMilli(max(st.Since, got.Born)).UTC(), time.UnixMilli(got.Swept).UTC()}
		}
		st.Self, st.Since, st.Anew = got.Self, max(st.Since, got.Last), false
		st.Behind = st.Behind && got.More
		if ask.Shut {
			st.Offer.Sum = "" // what opens it again has to be told anew
		}
		for _, id := range ask.Erase {
			delete(st.Letters, id)
			if b, ok := st.Books[id]; ok {
				b.Letter = ""
				st.Books[id] = b
			}
		}
		for id, x := range in.letters {
			st.Letters[id] = x
		}
		for _, id := range got.Erased {
			delete(st.Letters, id)
		}
		for id, x := range st.Letters {
			if x.N <= got.Swept {
				delete(st.Letters, id)
			}
		}
		for _, x := range got.Books {
			b := boxBook{Until: x.Until, Gone: x.Gone > 0, Letter: st.Books[x.Number].Letter}
			if in.named[x.Number] {
				b.Letter = x.ID
			}
			st.Books[x.Number] = b
		}
		for _, x := range ask.Own {
			b, ok := st.Books[x.Number]
			if !ok {
				b = boxBook{Until: x.Until}
				if len(x.Sealed) > 0 {
					b.Letter = x.ID
				}
			}
			b.Gone = b.Gone || x.Gone
			st.Books[x.Number] = b
		}
		for number, b := range st.Books {
			if now.Sub(time.Unix(b.Until, 0)) > bookedThere {
				delete(st.Books, number)
			}
		}
		for day := range in.days {
			st.Day = max(st.Day, day)
		}
		if got.Late > st.Late {
			l.came.Late += got.Late - st.Late
		}
		st.Late = got.Late
	})
}

// bookedThere is how long after its end a booking is surely gone there.
const bookedThere = 30 * 24 * time.Hour

// test sends a message the way a visitor does, once for each letterbox, and
// sees it come.
func (l *boxLook) test(ctx context.Context) error {
	if l.st.Tested || l.shut || l.k.live() == nil {
		return nil
	}
	if err := l.c.Test(ctx, strings.TrimSuffix(l.k.Site, "/")); err != nil {
		return err
	}
	return changeBox(l.root, l.k.App, l.st, func(st *boxState) { st.Tested = true })
}

// waitAfter is how long a look waits after so many that failed.
func waitAfter(fails int) time.Duration {
	waits := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}
	return waits[min(max(fails, 1), len(waits))-1]
}

// end writes down how the look went, for the screens and for the log: how many
// came, and never what is in them.
func (l *boxLook) end(err error) error {
	l.came.At = l.now().UTC()
	serr := changeBox(l.root, l.k.App, l.st, func(st *boxState) {
		if !st.Shown.IsZero() && l.came.At.Sub(st.Shown) > seenAgain {
			st.New, st.Shown = admin.Looked{}, time.Time{} // somebody saw those
		}
		st.New = sum(st.New, l.came)
		st.Full, st.Other, st.Problem = errors.Is(err, letterbox.ErrFull), errors.Is(err, letterbox.ErrOther), ""
		switch {
		case err != nil:
			st.Fails++
			st.Problem, st.Next = plainly(err), l.came.At.Add(waitAfter(st.Fails))
			return
		case l.clock != nil:
			st.Problem = plainly(l.clock)
		}
		st.Last, st.Fails, st.Next = l.came, 0, time.Time{}
	})
	c := l.came
	if c.Messages+c.Bookings+c.Cancelled+c.Unreadable+c.Late+l.junk > 0 || err != nil && l.st.Fails == 1 {
		out, detail := audit.Success, map[string]string{"messages": strconv.Itoa(c.Messages), "junk": strconv.Itoa(l.junk), "bookings": strconv.Itoa(c.Bookings),
			"cancelled": strconv.Itoa(c.Cancelled), "unreadable": strconv.Itoa(c.Unreadable), "late": strconv.Itoa(c.Late)}
		if err != nil {
			out, detail["reason"] = audit.Failure, clip(err.Error(), 300)
		}
		record(l.root, audit.Record{Action: "letters.fetched", Resource: "/", Outcome: out, Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
	}
	// Windows looks while Quilzo is closed for as long as there is one to look
	// into, and this computer is the one that does.
	switch {
	case err == nil && !l.shut:
		serr = errors.Join(serr, letterboxUp(l.root))
	case errors.Is(err, letterbox.ErrOther):
		serr = errors.Join(serr, letterboxGone(l.root))
	}
	if serr != nil && err == nil {
		return fmt.Errorf("what came is here, and that could not be written down: %w", serr)
	}
	return err
}

// seenAgain is how long after somebody last looked at the screens what comes
// next is counted as new to them from nothing.
const seenAgain = 30 * time.Minute

func sum(a, b admin.Looked) admin.Looked {
	return admin.Looked{Messages: a.Messages + b.Messages, Bookings: a.Bookings + b.Bookings, Cancelled: a.Cancelled + b.Cancelled,
		Unreadable: a.Unreadable + b.Unreadable, Late: a.Late + b.Late, At: b.At}
}
