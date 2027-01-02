// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// The letterbox for the screens, and when it is looked into while Quilzo is
// open.

// boxKeeper looks by itself.
type boxKeeper struct {
	root  string
	o     *pagesOnline
	owner admin.Actor

	mu sync.Mutex
	// asked is when a screen last asked how it stands, which the one in front
	// does again and again.
	asked time.Time
	// mended is when a letterbox that could not be put there was tried last,
	// and failed when a look was that brought nothing.
	mended, failed time.Time
}

const (
	// looksEvery is how often it looks, looksInFront how often while somebody
	// watches, and looksNew how often a letterbox that is new is asked whether
	// it answers.
	looksEvery   = 5 * time.Minute
	looksInFront = time.Minute
	looksNew     = 10 * time.Second
	// isNew is how long one may take to answer at all.
	isNew = 3 * time.Minute
	// triesAgain is how long after it a letterbox that could not be put there
	// is tried again.
	triesAgain = 15 * time.Minute
	// inFront is how long after a screen asked somebody is taken to be there.
	inFront = 30 * time.Second
)

// letterboxHooks is the letterbox for whoever only asks how it stands.
func letterboxHooks(root string, o *pagesOnline) *admin.Answers {
	return (&boxKeeper{root: root, o: o}).hooks()
}

func (b *boxKeeper) hooks() *admin.Answers {
	return &admin.Answers{Now: b.stands, Look: b.look, Clear: b.clear, Renew: b.o.renew, Hours: b.hours, Visits: b.visits, Waits: b.waits,
		Asks:   func() ([]admin.Wish, error) { return asksWaiting(b.root, time.Now()) },
		Answer: b.answer,
		Let:    func(on bool, by admin.Actor) error { return letCommands(b.root, on, by) },
		Quiet:  func(off bool, by admin.Actor) error { return quietWhileClosed(b.root, off, by) }}
}

// screens is the same for the screens, where somebody sees what is new.
func (b *boxKeeper) screens() *admin.Answers {
	h := b.hooks()
	h.Now = b.now
	return h
}

// run looks for as long as Quilzo is open.
func (b *boxKeeper) run(ctx context.Context) {
	for first := true; ; first = false {
		k, err := loadPages(b.root)
		if err == nil && b.due(k, time.Now(), first) {
			// Why it failed is kept with the letterbox, and the screen says it.
			if _, ferr := fetchLetters(ctx, b.root); ferr == nil {
				_ = b.o.again(time.Now())
			} else {
				b.failed = time.Now()
			}
		}
		if err == nil {
			_ = b.o.stillOurs(ctx)
		}
		if _, ok := b.o.keep.Now(); ok && err == nil && k.boxLeft() && !b.o.working() && time.Since(b.mended) > triesAgain {
			b.mended = time.Now()
			if _ = b.o.again(b.mended); !b.o.working() { // which mends it as well
				_ = b.o.mendBox(b.owner)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(looksNew):
		}
	}
}

// due is whether it is time for a look. A press looks whatever this says.
func (b *boxKeeper) due(k *pagesKept, now time.Time, first bool) bool {
	if k.Box == nil || k.Box.At == "" || b.o.working() {
		return false
	}
	st, err := loadBox(b.root, k.App)
	if err != nil {
		return false
	}
	b.mu.Lock()
	watched := now.Sub(b.asked) < inFront
	b.mu.Unlock()
	last := now.Sub(st.Last.At)
	switch {
	case first, !st.Tested && justNow(k.Moved, now, isNew):
		return true
	case now.Sub(b.failed) < waitAfter(1):
		return false // also where a full disk kept it from being written down
	case st.Fails > 0:
		wait := st.Next.Sub(now)
		return wait <= 0 || wait > waitAfter(st.Fails) // the clock was put back
	case watched && last >= looksInFront:
		return true
	}
	return last >= looksEvery || last < 0 || bookedSince(b.root, st.Last.At)
}

// justNow is whether t is less than that long ago. One that is still to come was
// written down while the clock of this computer was ahead.
func justNow(t, now time.Time, long time.Duration) bool {
	ago := now.Sub(t)
	return ago > -time.Minute && ago < long
}

// bookedSince is whether something was written into the calendar here, or its
// hours were changed: until that is there, people can book the same time.
func bookedSince(root string, at time.Time) bool {
	for _, p := range []string{bookingSetupPath(root), filepath.Join(bookingsDir(root), "calendar")} {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(at) {
			return true
		}
	}
	return false
}

// now is how it stands, for a screen that somebody has in front.
func (b *boxKeeper) now() (admin.AnswersNow, error) {
	n, err := b.stands()
	if err != nil {
		return n, err
	}
	now := time.Now()
	b.mu.Lock()
	b.asked = now
	b.mu.Unlock()
	if n.New == (admin.Looked{}) {
		return n, nil
	}
	k, err := loadPages(b.root)
	if err != nil {
		return n, err
	}
	st, err := loadBox(b.root, k.App)
	if err == nil && now.Sub(st.Shown).Abs() > seenAgain/2 {
		err = changeBox(b.root, k.App, st, func(st *boxState) { st.Shown = now.UTC() })
	}
	return n, err
}

// stands is how it stands, read from what is kept here.
func (b *boxKeeper) stands() (admin.AnswersNow, error) {
	n := admin.AnswersNow{Let: commandsLet(b.root), WhileClosed: looksWhileClosed(b.root)}
	k, err := loadPages(b.root)
	if err != nil || k.Box == nil {
		return n, err
	}
	st, err := loadBox(b.root, k.App)
	if err != nil {
		return n, err
	}
	now := time.Now()
	n = admin.AnswersNow{Let: n.Let, On: k.Box.At != "", Ready: st.Tested, Full: st.Full, Counting: !st.Full && st.Fails == 0,
		Last: st.Last, New: st.New, Problem: st.Problem, HoursOlder: st.HoursOlder, WhileClosed: n.WhileClosed, OldLock: oldLock(b.root, k.App, now)}
	if st.Other {
		n.Other, n.Problem = st.Problem, ""
	}
	if now.Sub(st.Missing[1]) < missingSaid {
		n.Missing = st.Missing
	}
	if !st.Tested && justNow(k.Moved, now, isNew) {
		n.Problem = "" // it is being made ready
	}
	if k.halfDown() && !b.o.working() {
		n.Problem = "Taking it off the internet was not finished. Open Put it online, and take it down once more or keep it online."
	}
	return n, nil
}

// missingSaid is how long it is said that messages of some days are nowhere.
const missingSaid = 45 * 24 * time.Hour

// lockAge is after how long a new lock is offered.
const lockAge = 365 * 24 * time.Hour

// oldLock is whether the lock is that old. Where it cannot be read the look
// says so, and why.
func oldLock(root, app string, now time.Time) bool {
	keys, err := loadBoxKeys(root, app)
	return err == nil && now.Sub(keys.Letters[len(keys.Letters)-1].Made) > lockAge
}

// visits are the last days as the letterbox counted them, and none where it
// never said how many came: that is no zero.
func (b *boxKeeper) visits(days int) ([]analytics.Day, error) {
	at := analytics.Online(analyticsDir(b.root))
	if !fileExists(at) {
		n, err := b.stands()
		if err != nil || n.Last.At.IsZero() {
			return nil, err
		}
	}
	return analytics.Read(at, days, time.Now())
}

// waits are the bookings and blocked times made here that are not there yet.
func (b *boxKeeper) waits() (map[string]bool, error) {
	k, err := loadPages(b.root)
	if err != nil || k.Box == nil {
		return nil, err
	}
	st, err := loadBox(b.root, k.App)
	if err != nil {
		return nil, err
	}
	book, err := openBookings(b.root)
	if err != nil {
		return nil, err
	}
	list, err := waitingBookings(book, st, time.Now())
	out := map[string]bool{}
	for _, x := range list {
		out[x.ID] = true
	}
	return out, err
}

// look is a look somebody asked for.
func (b *boxKeeper) look(ctx context.Context, _ admin.Actor) (admin.Looked, error) {
	return fetchLetters(ctx, b.root)
}

// clear cancels many bookings, and has the letterbox hear of it. What could not
// be cancelled does not keep the others.
func (b *boxKeeper) clear(numbers []string, by admin.Actor) error {
	var errs []error
	for _, id := range numbers {
		if err := cancelBooking(b.root, id, false, sessionCaller(by)); err != nil {
			errs = append(errs, err)
		}
	}
	inBackground(func() { _, _ = fetchLetters(context.Background(), b.root) })
	return errors.Join(errs...)
}

// hours answers which opening hours stand after an old copy was opened: those
// online, which are fetched, or those here, which go there.
func (b *boxKeeper) hours(keepOnline bool, by admin.Actor) error {
	ctx, done := context.WithTimeout(context.Background(), time.Minute)
	defer done()
	_, err := lookInto(ctx, b.root, func(l *boxLook) {
		l.before = func() error { return l.chooseHours(ctx, keepOnline, sessionCaller(by)) }
	})
	return err
}

// chooseHours takes the hours there for those here, where they are to stand,
// and has the ones here be the newer from now on.
func (l *boxLook) chooseHours(ctx context.Context, keepOnline bool, caller *Caller) error {
	got, err := l.c.Call(ctx, letterbox.Ask{Since: l.st.Since, Max: smallestPart, Setup: keepOnline})
	if err != nil && !errors.As(err, new(letterbox.ErrClock)) {
		return err
	}
	if keepOnline {
		there := &booking.Setup{}
		if err := json.Unmarshal([]byte(got.Setup), there); err != nil {
			return errors.New("the hours online could not be read. Keep the ones here, or try again")
		}
		// Without a service nothing was booked there, and here it says how.
		if len(there.Services) > 0 {
			here, err := loadBookingSetup(l.root)
			if err != nil {
				return err
			}
			if here != nil {
				there.Feed = here.Feed
			}
			if err := saveBookingSetup(l.root, there, caller, "as online"); err != nil {
				return err
			}
		}
	}
	return changeBox(l.root, l.k.App, l.st, func(st *boxState) {
		st.Hours, st.HoursOlder = boxPart{Rev: got.Hours}, false
	})
}

// renew makes a new lock, and sends the pages that lock with it. stolen is that
// somebody else may have this computer or a copy of it: then the letterbox
// listens to a new key as well, no earlier set comes back that locks with the
// old one, and the calendar's address ends.
func (o *pagesOnline) renew(stolen bool, by admin.Actor) error {
	k, err := loadPages(o.root)
	if err != nil {
		return err
	}
	if k.Box == nil || k.live() == nil {
		return errNoLetterbox
	}
	if o.working() {
		return errWorking
	}
	if _, ok := o.keep.Now(); !ok {
		return errors.New("connect Cloudflare first: a new lock goes there with your pages")
	}
	if l, err := o.finish(); err != nil {
		return err
	} else if len(l.Stops) > 0 {
		return errMended
	}
	if err := o.newLock(k, stolen); err != nil {
		return err
	}
	if s, err := loadBookingSetup(o.root); stolen && err == nil && s != nil && s.Feed != "" {
		if _, err := makeBookingFeed(o.root, s, true, sessionCaller(by)); err != nil {
			return err
		}
	}
	o.note("letters.renewed", audit.Success, map[string]string{"stolen": fmt.Sprint(stolen)}, by)
	l, err := o.finish()
	if err != nil {
		return err
	}
	return o.send(k.Name, l, by)
}

// newLock makes the keys and writes down that pages are made with them.
func (o *pagesOnline) newLock(k *pagesKept, stolen bool) error {
	unlock, err := holdBox(context.Background(), o.root)
	if err != nil {
		return err
	}
	defer unlock()
	keys, err := loadBoxKeys(o.root, k.App)
	if err != nil {
		if keys, err = keysAnew(k); err != nil {
			return err
		}
	} else if err = keys.Renew(time.Now(), stolen); err != nil {
		return err
	} else if err = saveBoxKeys(keys); err != nil {
		return err
	}
	n, _, err := keys.Public()
	if err != nil {
		return err
	}
	return changePages(o.root, k, func(k *pagesKept) {
		if k.Box.Key = n; stolen {
			k.Box.Safe = n
		}
	})
}

// answer is the person's yes or no to something a command or Claude asked for.
func (b *boxKeeper) answer(id string, yes bool, by admin.Actor) error {
	a, err := takeWish(b.root, id, time.Now())
	if err != nil {
		return err
	}
	b.o.note("letters.answered", audit.Success, map[string]string{"asked": a.Do, "yes": fmt.Sprint(yes)}, by)
	if !yes {
		return nil
	}
	switch a.Do {
	case "put":
		k, err := loadPages(b.root)
		if err != nil {
			return err
		}
		if k.live() == nil {
			return errors.New("it was never online. Look at what goes first, under Put it online")
		}
		l, err := b.o.finish()
		if err != nil {
			return err
		}
		return b.o.put(k.Name, l.seen, by)
	case "back":
		return b.o.back(a.Build, by)
	case "down":
		return b.o.down(by)
	case "auto-on", "auto-off":
		return b.o.auto(a.Do == "auto-on", by)
	case "pause", "resume":
		if err := bookingPause(b.root, a.Do == "pause", sessionCaller(by)); err != nil {
			return err
		}
		_, err := fetchLetters(context.Background(), b.root)
		if errors.Is(err, errNoLetterbox) {
			return nil
		}
		return err
	case "backup":
		dir := strings.TrimSpace(mustConfig(b.root).Raw("backup.dir"))
		if dir == "" {
			return errors.New("no folder is set for copies yet. Make one yourself under Backup, and keep it on another disk")
		}
		return backupNow(b.root, b.o.templates, dir, time.Now())
	}
	return fmt.Errorf("%q is nothing that can be asked for", a.Do)
}
