// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// What people send to a web app that is online, as the screens under Customers
// tell it: a card on each of them says when this computer last looked and what
// came, and the same card says what is the matter when something is.
//
// Nothing here waits for the network before it is drawn. Every sentence is from
// what is kept on this computer, and a look goes on by itself behind the screen
// that asked for it.

// Answers is what people send to a web app that is online, and the program
// that fetches it. Each of them may be nil, and the screens then say that
// nothing comes from there.
type Answers struct {
	Now func() (AnswersNow, error)
	// Look fetches now.
	Look func(ctx context.Context, by Actor) (Looked, error)
	// Clear cancels many bookings at once, by their numbers.
	Clear func(numbers []string, by Actor) error
	// Renew makes a new lock. stolen is that this computer or a copy of it
	// was taken, and changes everything a thief could use.
	Renew func(stolen bool, by Actor) error
	// Hours answers which opening hours stand after an old copy was opened.
	Hours func(keepOnline bool, by Actor) error
	// Asks are what commands and Claude ask for, and Answer the person's yes
	// or no.
	Asks   func() ([]Wish, error)
	Answer func(id string, yes bool, by Actor) error
	// Let has commands and Claude work here, or not.
	Let func(on bool, by Actor) error
	// Quiet is not to look while Quilzo is closed.
	Quiet func(off bool, by Actor) error
	// Visits are the last days as they were counted online, the oldest first.
	// A day's Visitors are its visits: nobody is told apart there.
	Visits func(days int) ([]analytics.Day, error)
	// Waits are the numbers of the bookings and blocked times made here that
	// the calendar online does not have yet.
	Waits func() (map[string]bool, error)
}

// Looked is what one look brought.
type Looked struct {
	Messages, Bookings, Cancelled int
	// Unreadable did not open, and Late went before they were fetched.
	Unreadable, Late int
	At               time.Time
}

// AnswersNow is how it stands.
type AnswersNow struct {
	// On is that a letterbox is online, and Ready that it answers.
	On, Ready bool
	// Full is that it takes nothing more today, and Counting that visits are
	// counted still.
	Full, Counting bool
	// Last is the last look, and New what came since somebody saw it.
	Last, New Looked
	// Problem is what is wrong, in words, and Other that another computer
	// looks after it now.
	Problem, Other string
	// Missing is the time from which messages are in neither place.
	Missing [2]time.Time
	// HoursOlder is that the opening hours here are older than those online.
	HoursOlder bool
	// Let is that commands and Claude may work here, and WhileClosed that
	// it looks while Quilzo is closed.
	Let, WhileClosed bool
	// CountedUntil is when the counting of visits ended for today, where
	// Counting is false and that is known.
	CountedUntil time.Time
	// OldLock is that the lock is more than a year old.
	OldLock bool
}

// Wish is something a command or Claude asks the person to press.
type Wish struct {
	ID string
	// Do is put, back, down, pause or resume, and Build which one to go back
	// to.
	Do, Build string
	Why, By   string
	At        time.Time
}

// Putting the card together.

// answersCard is the card on the screens under Customers.
type answersCard struct {
	AnswersNow
	// To is the screen it stands on, where a press in it comes back to.
	To string
	// Site is where the web app is, "" while it is on this computer only.
	Site string
	// Looking is that somebody asked for a look and it goes on.
	Looking bool
	// When is the last look in words, and Came what is new since.
	When, Came string
	// Junk and TooOld are what could not be given, and Opens when the
	// letterbox takes something again.
	Junk, TooOld, Opens string
	// Gap are the days whose messages are in neither place.
	Gap string
	// Wishes are what commands and Claude ask for, and Waits what does not
	// work online yet that somebody looks for on this screen.
	Wishes []wish
	Waits  string
}

// wish is one of those as the person reads it.
type wish struct {
	Wish
	// Asks is the whole of it in one sentence, Then what a yes does, and Look
	// the screen that shows what it is about.
	Asks, Then, Look string
	// Ends is that a yes takes something away, and Sees that it begins on that
	// screen: the first time, a name is chosen there.
	Ends, Sees bool
}

// answersScreens are the screens a press in the card may come back to.
var answersScreens = map[string]string{"forms": "/forms", "bookings": "/bookings", "analytics": "/analytics", "links": "/links", "pay": "/pay",
	"online": "/online", "build": "/build", "settings": "/settings"}

// answersFor is the card on one screen. What is new there is counted from the
// two stores themselves, so the number on the card and the list under it are
// never two.
func (s *Server) answersFor(p principal, to string, fresh freshNow) answersCard {
	there := s.pagesNow()
	c := answersCard{To: to, Site: there.Site, Waits: waitsAt(to), Came: fresh.said()}
	if s.Answers == nil || s.Answers.Now == nil {
		return c
	}
	now, err := s.Answers.Now()
	if err != nil {
		now.Problem = "How it stands could not be read: " + asNotice(err.Error())
	}
	c.AnswersNow = now
	var failed string
	c.Looking, failed = s.looks.now(now.Last.At)
	if c.Problem == "" {
		c.Problem = failed
	}
	at := time.Now()
	if !now.Last.At.IsZero() {
		c.When = saidWhen(now.Last.At, at)
	}
	if n := max(now.New.Unreadable, now.Last.Unreadable); n > 0 {
		c.Junk = plural2(n, "1 could not be read, and is probably junk.", strconv.Itoa(n)+" could not be read, and are probably junk.")
	}
	if n := max(now.New.Late, now.Last.Late); n > 0 {
		c.TooOld = counted(n, "message was", "messages were") + " too old before this computer was on."
	}
	if now.Full {
		// The allowance begins again with the day in Greenwich.
		c.Opens = at.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).Local().Format("15:04")
	}
	if from, until := now.Missing[0], now.Missing[1]; !from.IsZero() && until.After(from) {
		c.Gap = saidBetween(from.Local(), until.Local())
	}
	c.Wishes = s.wishes(there)
	return c
}

// pagesNow is how it stands with the pages that are online, without whether
// something changed here since, and nothing where that is not known.
func (s *Server) pagesNow() PagesNow {
	if s.PagesOnline == nil {
		return PagesNow{}
	}
	ask := s.PagesOnline.Brief
	if ask == nil {
		ask = s.PagesOnline.Now
	}
	if ask == nil {
		return PagesNow{}
	}
	now, err := ask()
	if err != nil {
		return PagesNow{}
	}
	return now
}

// answersOnline is whether a letterbox is online, for what is said after
// something was changed here that it has to hear of.
func (s *Server) answersOnline() bool {
	if s.Answers == nil || s.Answers.Now == nil {
		return false
	}
	now, err := s.Answers.Now()
	return err == nil && now.On
}

// alsoThere is what is said after a change here that holds online with the next
// look, and it begins one: the sooner it is there, the fewer people book a time
// that is gone.
func (s *Server) alsoThere(p principal, said, there string) string {
	if !s.answersOnline() {
		return said
	}
	s.startLook(p.actor(), false)
	return said + " " + there
}

// saidWhen is a moment as somebody says it: "at 14:05", "yesterday at 14:05",
// "on Tuesday at 14:05", "on 3 December at 14:05".
func saidWhen(t, now time.Time) string {
	t = t.In(now.Location())
	return strings.TrimSpace(saidDay(t, now) + " at " + t.Format("15:04"))
}

// saidDay is the day of it, "" for today.
func saidDay(t, now time.Time) string {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC) }
	switch ago := int(day(now).Sub(day(t)) / (24 * time.Hour)); {
	case ago == 0:
		return ""
	case ago == 1:
		return "yesterday"
	case ago > 1 && ago < 7:
		return "on " + t.Format("Monday")
	case t.Year() == now.Year():
		return "on " + t.Format("2 January")
	}
	return "on " + t.Format("2 January 2006")
}

// saidBetween is "between 3 and 10 December", with the month where there are
// two.
func saidBetween(from, until time.Time) string {
	first := "2"
	if from.Month() != until.Month() || from.Year() != until.Year() {
		first = "2 January"
	}
	if from.Format(time.DateOnly) == until.Format(time.DateOnly) {
		return "of " + until.Format("2 January")
	}
	return "between " + from.Format(first) + " and " + until.Format("2 January")
}

// What commands and Claude ask for.

// wishSays is each thing that can be asked for: what is asked, what a yes does
// and where somebody sees what it is about.
var wishSays = map[string]struct {
	asks, then, look string
	ends             bool
}{
	"put":      {"asks to put this online.", "What you made here goes online, for everybody.", "/online", false},
	"back":     {"asks to go back to an earlier one online.", "Online, people see the earlier one. Messages and bookings stay.", "/online#earlier", false},
	"down":     {"asks to take this off the internet.", "First Quilzo fetches what is waiting. Then everything there is deleted.", "/online#down", true},
	"pause":    {"asks to take no new bookings.", "Nobody can book a time until you take bookings again. Those made stand.", "/bookings", false},
	"resume":   {"asks to take bookings again.", "People can book a time again.", "/bookings", false},
	"auto-on":  {"asks to send your changes at once.", "From then on, Put the change online sends it at once, without a second look.", "/online", false},
	"auto-off": {"asks to show you each change before it is sent.", "Put the change online then shows you first what is sent.", "/online", false},
	"backup":   {"asks to make a backup.", "A copy of everything is made on this computer.", "/transfer", false},
}

const (
	maxWishes  = 20
	maxWishWhy = 300
)

// wishes are the ones that wait for a yes or a no. Who asks and why are a
// program's own words, and are shown as that.
func (s *Server) wishes(there PagesNow) []wish {
	if s.Answers == nil || s.Answers.Asks == nil || s.Answers.Answer == nil {
		return nil
	}
	all, err := s.Answers.Asks()
	if err != nil {
		return nil
	}
	var out []wish
	for _, a := range all {
		says, known := wishSays[a.Do]
		if !known || len(out) == maxWishes {
			continue
		}
		who := plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(a.By)), " "), 40, "…")
		if who == "" {
			who = "A command"
		}
		a.Why = plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(a.Why)), " "), maxWishWhy, "…")
		w := wish{Wish: a, Asks: sentenceCase(who) + " " + says.asks, Then: says.then, Look: says.look, Ends: says.ends}
		switch {
		case a.Do == "put" && there.Site == "":
			w.Sees, w.Then = true, "Look at what goes there, choose its name, and press Put it online."
		case a.Do == "back":
			// Which one, because a yes here is pressed without the list.
			if i := slices.IndexFunc(there.Earlier, func(e PagesSet) bool { return e.Build == a.Build }); i >= 0 {
				w.Asks = sentenceCase(who) + " asks to go back to the one from " + there.Earlier[i].said() + "."
				if there.Earlier[i].NoBooking {
					w.Then += " " + noBookingThere
				}
			}
		}
		out = append(out, w)
	}
	return out
}

// Looking.

// lookRun is a look somebody asked for, while it goes on, and why the last one
// brought nothing. The network may take minutes: the press is answered at once,
// and the card says that it goes on.
type lookRun struct {
	mu sync.Mutex
	// on is that one goes on, and shown that a person waits for it.
	on, shown bool
	// n goes up whenever what the card says of it changes, and ended is when
	// the last one did.
	n       int
	began   time.Time
	ended   time.Time
	problem string
}

// longestLook ends one that hangs, a little after it would end by itself.
const longestLook = 6 * time.Minute

// now is whether one is shown, and why the last one failed, unless another was
// made since.
func (l *lookRun) now(last time.Time) (shown bool, problem string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if last.After(l.ended) {
		return l.shown, ""
	}
	return l.shown, l.problem
}

func (l *lookRun) version() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.n
}

// startLook has one look made behind the screen. shown is that a person pressed
// for it, so that the card says it goes on.
func (s *Server) startLook(by Actor, shown bool) {
	if s.Answers == nil || s.Answers.Look == nil {
		return
	}
	l, look := &s.looks, s.Answers.Look
	l.mu.Lock()
	defer l.mu.Unlock()
	if shown && !l.shown {
		l.shown = true
		l.n++
	}
	if l.on {
		return
	}
	l.on, l.began = true, time.Now()
	go func() {
		ctx, done := context.WithTimeout(context.Background(), longestLook)
		defer done()
		_, err := look(ctx, by)
		l.mu.Lock()
		defer l.mu.Unlock()
		l.on, l.shown, l.ended, l.problem = false, false, time.Now(), ""
		if err != nil {
			l.problem = asNotice(err.Error())
		}
		l.n++
	}()
}

// How often it is looked while Messages or Bookings is in front of somebody,
// and after one that failed.
const (
	lookInFront    = time.Minute
	lookAfterFault = 5 * time.Minute
)

// lookInTime looks again for a screen that is open in front of somebody, where
// the last look is a while ago.
func (s *Server) lookInTime(screen string, by Actor) {
	if s.Desk == nil || screen != "/forms" && screen != "/bookings" || s.Answers == nil || s.Answers.Now == nil {
		return
	}
	now, err := s.Answers.Now()
	if err != nil || !now.On || now.Other != "" || time.Since(now.Last.At) < lookInFront {
		return
	}
	s.looks.mu.Lock()
	wait := lookInFront
	if s.looks.problem != "" {
		wait = lookAfterFault
	}
	due := time.Since(s.looks.began) >= wait
	s.looks.mu.Unlock()
	if due {
		s.startLook(by, false)
	}
}

// What is new.

// Sitting is when somebody looked at a screen. What came after From is new to
// them: the end of the last time they sat there, so that what is new stays so
// while they read it, answer it and come back to the list.
type Sitting struct {
	From int64 `json:"from,omitempty"`
	Last int64 `json:"last"`
}

// sittingsApart is how long somebody is away before it is another time.
const sittingsApart = 30 * time.Minute

func (v Sitting) at(now time.Time) Sitting {
	if now.Sub(time.Unix(v.Last, 0)) > sittingsApart {
		v.From = v.Last
	}
	v.Last = now.Unix()
	return v
}

// newSince is from when something on a screen is new to somebody. here is that
// they are looking at it now, which is written down; a screen that brings
// itself up to date is not somebody looking.
func (s *Server) newSince(r *http.Request, p principal, screen string, here bool) time.Time {
	s.satMu.Lock()
	defer s.satMu.Unlock()
	kept := s.sat[screen]
	if s.Profile != nil && s.Profile.Load != nil {
		if all, err := s.Profile.Load(); err == nil {
			kept = all[p.Name].Looked[screen]
		}
	}
	if !here {
		return time.Unix(kept.Last, 0)
	}
	if r.Method != http.MethodGet || r.Header.Get(liveHeader) != "" || r.Header.Get("Sec-Purpose") != "" {
		return time.Unix(kept.From, 0)
	}
	kept = kept.at(time.Now())
	if s.sat == nil {
		s.sat = map[string]Sitting{}
	}
	s.sat[screen] = kept
	if s.Profile != nil && s.Profile.Change != nil {
		// Not kept, it is new once more the next time, and nothing is lost.
		_ = s.Profile.Change(p.Name, func(d *PersonDetails) {
			if d.Looked == nil {
				d.Looked = map[string]Sitting{}
			}
			d.Looked[screen] = kept
		})
	}
	return time.Unix(kept.From, 0)
}

// freshNow is how much is new to somebody.
type freshNow struct {
	Messages, Bookings, Cancelled int
	// none is that it could not be counted.
	none bool
}

func (f freshNow) said() string {
	if f.none {
		return ""
	}
	var says []string
	if f.Messages > 0 {
		says = append(says, counted(f.Messages, "new message", "new messages"))
	}
	if f.Bookings > 0 {
		says = append(says, counted(f.Bookings, "new booking", "new bookings"))
	}
	if f.Cancelled > 0 {
		says = append(says, counted(f.Cancelled, "booking cancelled", "bookings cancelled"))
	}
	if len(says) == 0 {
		return "Nothing new."
	}
	return strings.Join(says, ", ") + "."
}

// freshTo counts what is new to somebody, from the screen they are on. all is
// every message where that was read already.
func (s *Server) freshTo(r *http.Request, p principal, screen string, all []form.Submission) freshNow {
	var f freshNow
	if all == nil {
		var err error
		if all, err = s.allMessages(); err != nil {
			f.none = len(all) == 0
		}
	}
	since := s.newSince(r, p, "forms", screen == "forms")
	for _, m := range all {
		if m.Junk == "" && arrived(m).After(since) {
			f.Messages++
		}
	}
	if s.Bookings == nil || s.Bookings.List == nil {
		return f
	}
	list, err := s.Bookings.List(bookedBack, bookedAhead)
	if err != nil {
		f.none = true
		return f
	}
	since = s.newSince(r, p, "bookings", screen == "bookings")
	for _, b := range list {
		switch {
		case newlyCancelled(b, since):
			f.Cancelled++
		case newlyBooked(b, since):
			f.Bookings++
		}
	}
	return f
}

// arrived is when a message got to this computer.
func arrived(m form.Submission) time.Time { return time.Unix(max(m.At, m.Came), 0) }

// knownHere is when this computer got to know of something about a booking. What
// was done online hours ago is new once it is fetched.
func knownHere(b booking.Booking, at time.Time) time.Time {
	if came := b.When.Came; came != nil && came.After(at) {
		return *came
	}
	return at
}

// newlyBooked is a booking somebody else made, known here after a moment, and
// that stands.
func newlyBooked(b booking.Booking, since time.Time) bool {
	return b.When.Live() && !b.When.Blocked && b.Who.Source != booking.Here && knownHere(b, b.Who.At).After(since)
}

// newlyCancelled is one that whoever booked it gave up, known here after that
// moment.
func newlyCancelled(b booking.Booking, since time.Time) bool {
	return !b.When.Live() && !b.When.Blocked && !b.When.NeverPaid() && b.When.By == "visitor" && knownHere(b, *b.When.Cancelled).After(since)
}

// maxCleared is how many bookings go with one press.
const maxCleared = 1000

// handleAnswersDo is every press that is about what people send: POST
// /answers/do, from any of the screens the card stands on.
func (s *Server) handleAnswersDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Desk == nil {
		http.NotFound(w, r)
		return
	}
	to := answersScreens[r.PostForm.Get("to")]
	if to == "" {
		to = "/forms"
	}
	said, err := s.answersDo(p, r.PostForm)
	q := url.Values{}
	if err != nil {
		q.Set("e", asNotice(err.Error()))
	} else if said != "" {
		q.Set("m", said)
	}
	if len(q) > 0 {
		to += "?" + q.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// errNobodySends is a press for which nothing stands behind the screen.
var errNobodySends = errors.New("nothing comes from there yet: put your web app online first")

func (s *Server) answersDo(p principal, v url.Values) (said string, err error) {
	on, by := s.Answers, p.actor()
	if on == nil {
		on = &Answers{}
	}
	switch do := v.Get("do"); {
	case do == "reach":
		return s.keepReach(p, strings.TrimSpace(v.Get("phone")), strings.TrimSpace(v.Get("email")))
	case do == "look" && on.Look != nil:
		s.startLook(by, true)
		return "", nil
	case do == "clear" && on.Clear != nil:
		numbers := slices.DeleteFunc(slices.Clone(v["number"]), func(n string) bool { return !booking.ValidID(n) })
		if len(numbers) == 0 {
			return "", errors.New("tick the ones to clear first")
		}
		if len(numbers) > maxCleared {
			return "", errors.New("that is too many at once: clear a thousand, and then the rest")
		}
		if err := on.Clear(numbers, by); err != nil {
			return "", err
		}
		return s.alsoThere(p, plural2(len(numbers), "1 booking is cleared.", strconv.Itoa(len(numbers))+" bookings are cleared."), "Online their times are free again after the next look."), nil
	case do == "renew" && on.Renew != nil:
		return "There is a new lock. What people send from now on is locked with it, and older messages still open.", on.Renew(false, by)
	case do == "stolen" && on.Renew != nil:
		// The same words as on the screen (pagesonline.html, pages-old-way).
		now := "Now open your profile at Cloudflare, find Quilzo among the apps you allowed, and take it away. Then connect here again. Until you do,"
		if s.pagesNow().Pasted {
			now = "Now make a new key at Cloudflare and delete the old one there. Then disconnect here, and connect with the new one. With the old one,"
		}
		return "The locks are changed. " + now + " whoever has the computer could still change your pages.", on.Renew(true, by)
	case do == "hours" && on.Hours != nil:
		keep := v.Get("keep") != "copy"
		said := "The hours that are online stay."
		if !keep {
			said = "The hours of the copy are used from now on."
		}
		return said, on.Hours(keep, by)
	case (do == "yes" || do == "no") && on.Answer != nil:
		said := "No. Nothing was done."
		if do == "yes" {
			said = "Yes. It is being done."
		}
		return said, on.Answer(v.Get("id"), do == "yes", by)
	case do == "let" && on.Let != nil:
		if v.Get("on") == "1" {
			return "Commands and Claude can work here now.", on.Let(true, by)
		}
		return "Commands and Claude cannot work here any more.", on.Let(false, by)
	case do == "quiet" && on.Quiet != nil:
		if v.Get("off") == "1" {
			return "Quilzo looks only while it is open now.", on.Quiet(true, by)
		}
		return "Quilzo looks while it is closed too.", on.Quiet(false, by)
	case slices.Contains([]string{"look", "clear", "renew", "stolen", "hours", "yes", "no", "let", "quiet"}, do):
		return "", errNobodySends
	}
	return "", errors.New("that is not something this screen does")
}

// How else people reach somebody.

// reach is how somebody is reached where a form or a booking cannot be taken.
type reach struct {
	// Can is that it can be written down here, and Set that something about
	// the business is.
	Can, Set     bool
	Phone, Email string
}

// Known is that there is one way at least.
func (r reach) Known() bool { return r.Phone != "" || r.Email != "" }

func (s *Server) reached() reach {
	if s.Found == nil || s.Found.Look == nil || s.Found.Save == nil {
		return reach{}
	}
	now, err := s.Found.Look()
	return reach{Can: err == nil && now.Broken == "", Set: now.Set, Phone: now.Texts["phone"], Email: now.Texts["email"]}
}

// takesAnswers is whether people can write or book in what was made here.
func (s *Server) takesAnswers() bool {
	if s.Forms != nil && s.Forms.Load != nil {
		if set, err := s.Forms.Load(); err == nil && slices.ContainsFunc(set.Forms, func(f form.Form) bool { return !f.Closed }) {
			return true
		}
	}
	if s.Bookings == nil || s.Bookings.Setup == nil {
		return false
	}
	setup, err := s.Bookings.Setup()
	return err == nil && setup != nil
}

func (s *Server) keepReach(p principal, phone, email string) (string, error) {
	is := s.reached()
	if !is.Can {
		return "", errors.New("that could not be written down here")
	}
	if phone == "" && email == "" {
		return "", errors.New("write a telephone number or an email address")
	}
	pieces := map[string]string{"phone": phone, "email": email}
	if !is.Set {
		// The first thing that is written down of a business needs this too.
		// Without an address it says nothing to anybody, and Be found asks it.
		pieces["reach"] = business.Visit
	}
	if err := s.Found.Save(pieces, p.actor()); err != nil {
		return "", err
	}
	return "Saved. It is online once you send your web app the next time.", nil
}
