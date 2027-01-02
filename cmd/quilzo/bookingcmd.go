// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/throttle"
)

// Bookings (internal/booking): how the site takes them, kept at the
// store's root where the site reads it and cannot write it, and the
// bookings themselves, in bookings/, which the site writes.

func bookingSetupPath(root string) string { return filepath.Join(root, "bookings.json") }

func bookingsDir(root string) string { return filepath.Join(root, "bookings") }

func openBookings(root string) (*booking.Book, error) { return booking.Open(bookingsDir(root)) }

// loadBookingSetup is how the site takes bookings; nil when it takes none.
func loadBookingSetup(root string) (*booking.Setup, error) {
	body, err := atomicfile.Read(bookingSetupPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s booking.Setup
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("bookings.json: %w", err)
	}
	// Here and nowhere else, so that whatever reads how bookings are taken has
	// the business's own closed days with it. Details that cannot be read are
	// said on their own screen, and take nobody's bookings away.
	d, _ := loadBusiness(root)
	s.Follow(d)
	return &s, nil
}

// saveBookingSetup checks a setup and keeps it, on the record. The feed's
// hash is carried over unless the change is to the feed.
func saveBookingSetup(root string, s *booking.Setup, caller *Caller, what string) error {
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return fmt.Errorf("how the site takes bookings changes what it offers at once, as publishing does: %w", err)
	}
	// Stopping and starting change nothing that could be wrong, and a setup from
	// before a rule there is now can still be stopped.
	if what != "pause" && what != "resume" && what != "feed off" {
		if err := s.Validate(); err != nil {
			return err
		}
	}
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	prior, _ := loadBookingSetup(root)
	if err := atomicfile.Write(bookingSetupPath(root), append(body, '\n'), 0o600); err != nil {
		return err
	}
	if err := recordE(root, caller.auditRecord("booking.setup", "/", audit.Success, map[string]string{
		"change": what, "services": fmt.Sprint(len(s.Services)), "paused": fmt.Sprint(s.Paused)})); err != nil {
		return err
	}
	if sameDeposits(prior, s) {
		return nil
	}
	// A deposit is paid through a link, made now rather than at the next
	// publish.
	if _, _, err := syncPay(root, caller); err != nil {
		return fmt.Errorf("saved, but the payment links for deposits were not brought up to date, so nobody is asked for one that changed: %w", err)
	}
	return nil
}

// publicBookings is what the site is given: the setup, read per request so
// a change takes effect without a restart, and the book.
func publicBookings(root string) *public.Bookings {
	book, err := openBookings(root)
	if err != nil {
		return nil
	}
	return &public.Bookings{
		Setup: func() (*booking.Setup, error) { return loadBookingSetup(root) },
		Book:  book,
		Limit: throttle.New(throttlePolicy(mustConfig(root))),
		Audit: func(action, service, source string, ok bool) {
			outcome := audit.Success
			if !ok {
				outcome = audit.Denied
			}
			// The service and the source, never who booked: the log outlives
			// the bookings it would otherwise keep a copy of.
			record(root, audit.Record{Action: action, Resource: "/book/" + service, Outcome: outcome,
				Principal: source, Kind: audit.KindUnknown})
		},
		Notify: func(action, service, id string) {
			if action == "booking.cancelled" {
				tellOfBooking(root, "booking-cancelled", service, id)
				return
			}
			tellOfBooking(root, "booked", service, id)
		},
	}
}

// cmdBooking is `quilzo booking …`.
func cmdBooking(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["booking"]}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "list":
		return bookingList(root, args[1:], caller)
	case "setup":
		return bookingSetupCmd(root, args[1:], caller)
	case "example":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		body, _ := json.MarshalIndent(bookingExample(), "", "  ")
		_, err := os.Stdout.Write(append(body, '\n'))
		return err
	case "add":
		return bookingAddCmd(root, args[1:], caller)
	case "block":
		return bookingBlockCmd(root, args[1:], caller)
	case "cancel":
		return bookingCancelCmd(root, args[1:], caller)
	case "paid", "returned":
		return bookingDepositCmd(root, args[0], args[1:], caller)
	case "missed":
		pos, flags := leadingArgs(args[1:], 1)
		fs := flag.NewFlagSet("booking missed", flag.ContinueOnError)
		undo := fs.Bool("undo", false, "they came after all")
		if err := parseFlags(fs, flags, &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{errors.New("usage: quilzo booking missed ID [--undo]")}
		}
		if err := missedBooking(root, pos[0], *undo, caller); err != nil {
			return err
		}
		if *undo {
			w.Human("Written down: they came.\n")
			return nil
		}
		w.Human("Written down: nobody came, so nobody is asked how it was.\n")
		return nil
	case "pause", "resume":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return bookingPause(root, args[0] == "pause", caller)
	case "feed":
		return bookingFeedCmd(root, args[1:], caller)
	default:
		return errMisused{fmt.Errorf("unknown booking command %q; try list, setup, example, add, block, cancel, missed, paid, returned, pause, resume or feed", args[0])}
	}
}

// bookingExample is a setup to start from.
func bookingExample() *booking.Setup {
	return &booking.Setup{Zone: "Europe/London", NoticeHours: 2, AheadDays: 60, KeepDays: 30,
		Week: map[string][]booking.Span{
			"mon": {{From: "09:00", To: "12:30"}, {From: "13:30", To: "17:00"}},
			"tue": {{From: "09:00", To: "12:30"}, {From: "13:30", To: "17:00"}},
			"wed": {{From: "09:00", To: "12:30"}, {From: "13:30", To: "17:00"}},
			"thu": {{From: "09:00", To: "12:30"}, {From: "13:30", To: "17:00"}},
			"fri": {{From: "09:00", To: "12:30"}, {From: "13:30", To: "16:00"}},
		},
		Closed: []string{"2026-12-25", "2026-12-26"},
		Services: []booking.Service{
			{Name: "consultation", Title: "Consultation", Minutes: 30, Buffer: 10, About: "A first conversation about what you need."},
			{Name: "visit", Title: "Home visit", Minutes: 60, Buffer: 30, Price: "£60"},
		}}
}

func bookingList(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("booking list", flag.ContinueOnError)
	days := fs.Int("days", 14, "how many days ahead")
	past := fs.Int("past", 0, "how many days back as well")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return fmt.Errorf("who booked is read by whoever reads what forms collect: %w", err)
	}
	setup, err := loadBookingSetup(root)
	if err != nil {
		return err
	}
	book, err := openBookings(root)
	if err != nil {
		return err
	}
	now := time.Now()
	list, err := book.List(now.AddDate(0, 0, -*past), now.AddDate(0, 0, *days))
	if err != nil {
		return err
	}
	// And whoever is owed money, however long ago they came.
	owed, err := book.Unsettled(now)
	if err != nil {
		return err
	}
	list = booking.Together(list, owed)
	if w.JSON(map[string]any{"bookings": list}) {
		return nil
	}
	if setup == nil {
		w.Human("%sthis site takes no bookings: quilzo booking setup FILE (quilzo booking example to start)%s\n", dim, reset)
	} else if setup.Paused {
		w.Human("%sbookings are paused: quilzo booking resume%s\n", yellow, reset)
	}
	if why := depositsWait(root, setup); why != "" {
		w.Human("%s%s%s\n", yellow, why, reset)
	}
	if len(list) == 0 {
		w.Human("nothing booked in the next %d days\n", *days)
		return nil
	}
	loc := shopZone(root)()
	if setup != nil {
		if l, err := setup.Location(); err == nil {
			loc = l
		}
	}
	for _, b := range list {
		state := ""
		if s := depositState(b.When, loc); s != "" {
			state = fmt.Sprintf(" %s%s%s", dim, s, reset)
		}
		at := b.When.Start.In(loc).Format("Mon 2 Jan 15:04")
		if b.When.Blocked {
			w.Human("%s  %s  blocked, %d min  %s%s\n", at, b.When.ID, b.When.Minutes, printable(b.Who.Note), state)
			continue
		}
		address := ""
		if b.Who.Email != "" {
			address = " <" + b.Who.Email + ">"
		}
		w.Human("%s  %s  %s, %d min  %s%s%s%s\n", at, b.When.ID,
			b.When.Service, b.When.Minutes, b.Who.Name, address, phoneSuffix(b.Who.Phone), state)
		if b.Who.Note != "" {
			w.Human("      %s%s%s\n", dim, strings.ReplaceAll(b.Who.Note, "\n", " / "), reset)
		}
	}
	return nil
}

// depositState is how a booking stands, when that is not simply kept.
func depositState(x booking.Busy, loc *time.Location) string {
	also := ""
	if x.Back == nil {
		also = ", and the deposit too if your terms say so"
	}
	switch {
	case x.ByHand() && !(x.GoesBack() && x.Back == nil):
		return "said to be paid another way, and " + count(x.Extra, "payment") + " CAME AT YOUR PAYMENT COMPANY: nothing goes back if that is the one you meant"
	case x.Extra > 0 && x.Live():
		return "DEPOSIT PAID MORE THAN ONCE: give " + count(x.Extra, "payment") + " back at your payment company"
	case x.Extra > 0 && x.GoesBack() && x.Back == nil:
		return "cancelled, PAID MORE THAN ONCE: every payment goes back, at your payment company"
	case x.Extra > 0:
		return "cancelled, PAID MORE THAN ONCE: give " + count(x.Extra, "payment") + " back at your payment company" + also
	case x.Held():
		return "waits for its deposit until " + x.Hold.In(loc).Format("15:04")
	case x.By == booking.Unpaid && x.Paid == nil:
		return "let go: its deposit did not come"
	case x.Unkept() && x.Back != nil:
		return "cancelled, deposit given back"
	case x.GoesBack():
		return "cancelled, DEPOSIT TO GIVE BACK at your payment company"
	case x.Unkept():
		return "cancelled by the visitor, deposit paid: give it back if your terms say so"
	case !x.Live():
		return "cancelled by the " + x.By
	case x.Paid != nil:
		return "deposit paid" + didNotCome(x)
	}
	return strings.TrimPrefix(didNotCome(x), ", ")
}

func didNotCome(x booking.Busy) string {
	if x.Missed == nil {
		return ""
	}
	return ", did not come"
}

// bookingDepositCmd says of a deposit what only a person can: that it came
// another way, or that it was given back.
func bookingDepositCmd(root, what string, args []string, caller *Caller) error {
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo booking %s ID", what)}
	}
	if what == "paid" {
		if err := markPaid(root, args[0], caller); err != nil {
			return err
		}
		w.Human("%s is kept\n", args[0])
		return nil
	}
	if err := gaveBack(root, args[0], caller); err != nil {
		return err
	}
	w.Human("written down: the deposit for %s was given back\n", args[0])
	return nil
}

func phoneSuffix(p string) string {
	if p == "" {
		return ""
	}
	return ", " + p
}

func bookingSetupCmd(root string, args []string, caller *Caller) error {
	// One file, read as args[0]; a word after it was not looked at.
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return err
		}
		s, err := loadBookingSetup(root)
		if err != nil {
			return err
		}
		if s == nil {
			// null under --json: the setup, which there is none of. The
			// sentence went through Human, which writes nothing under
			// --json, so a script was answered with an empty output.
			if w.JSON(nil) {
				return nil
			}
			w.Human("this site takes no bookings; start from: quilzo booking example > bookings.json\n")
			return nil
		}
		shown := *s
		shown.Feed = map[bool]string{true: "(on)", false: ""}[s.Feed != ""]
		body, _ := json.MarshalIndent(shown, "", "  ")
		_, err = os.Stdout.Write(append(body, '\n'))
		return err
	}
	body, err := asWords(atomicfile.Read(args[0]))
	if err != nil {
		return err
	}
	var s booking.Setup
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return fmt.Errorf("%s: %w", args[0], err)
	}
	s.NameServices()
	// The feed is set by `quilzo booking feed`, never by a file.
	if prior, err := loadBookingSetup(root); err == nil && prior != nil {
		s.Feed = prior.Feed
	} else {
		s.Feed = ""
	}
	if err := saveBookingSetup(root, &s, caller, "setup"); err != nil {
		return err
	}
	if w.JSON(map[string]any{"services": len(s.Services)}) {
		return nil
	}
	w.Human("the site takes bookings for %d service(s); a page shows them with a booking section naming one\n",
		len(s.Services))
	return nil
}

func bookingCancelCmd(root string, args []string, caller *Caller) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("booking cancel", flag.ContinueOnError)
	erase := fs.Bool("erase", false, "forget who booked as well, as somebody asking to be forgotten is owed")
	yes := fs.Bool("yes", false, "with --erase, forget them; at a terminal, without this, only say what would go")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo booking cancel ID [--erase] [--yes]")}
	}
	// Cancelling is the site's to undo, by booking again; forgetting who
	// booked is not.
	if *erase && erasureHeld(*yes, fmt.Sprintf("this would cancel %s and forget who booked it", onOneLine(pos[0]))) {
		return nil
	}
	if err := cancelBooking(root, pos[0], *erase, caller); err != nil {
		return err
	}
	w.Human("cancelled %s%s\n", pos[0], map[bool]string{true: ", and forgot who booked it", false: ""}[*erase])
	return nil
}

// cancelBooking cancels a booking for the site, and forgets who made it
// when asked to. It is the one way who booked is forgotten on request:
// `quilzo booking cancel --erase`, the Bookings screen and `quilzo person
// erase` all come here.
func cancelBooking(root, id string, erase bool, caller *Caller) error {
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return fmt.Errorf("a booking is cancelled by whoever reads who booked: %w", err)
	}
	book, err := openBookings(root)
	if err != nil {
		return err
	}
	x, err := book.Find(id)
	if err != nil {
		// Who booked can outlive the time in the calendar: details written
		// and the calendar not, which the sweep takes a day later. Forgetting
		// them is still owed, and the details say which service it was for.
		d, derr := book.ReadDetails(id)
		if !erase || !errors.Is(err, booking.ErrNotFound) || derr != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		x = booking.Busy{ID: id, Service: d.Service}
	}
	now := time.Now()
	if _, err := book.Cancel(id, "", "site", now); err != nil && !(erase && errors.Is(err, booking.ErrNotFound)) {
		return err
	}
	var untold error
	if erase {
		// Written to now or never: a moment later nobody knows who they are.
		if _, err := sayCancelled(root, id, now); err != nil {
			untold = errUntold{err}
		}
		if err := book.Erase(id, "site", now); err != nil {
			return err
		}
	}
	action := "booking.cancelled"
	if x.Blocked {
		action = "booking.unblock"
	} else if erase {
		action = "booking.erased"
	}
	if err := recordE(root, caller.auditRecord(action, "/book/"+x.Service, audit.Success,
		map[string]string{"booking": id})); err != nil {
		return err
	}
	if x.NeverPaid() || x.Blocked {
		// It was never told of as a booking, so its end is not either.
		return untold
	}
	bookedHere(root, "booking-cancelled", x.Service, id, caller)
	return untold
}

// errUntold is a booking cancelled and forgotten, with the letter that says
// so not sent.
type errUntold struct{ err error }

func (e errUntold) Error() string {
	return "the booking is cancelled and who booked is forgotten, but the letter to them could not be sent: " + e.err.Error()
}
func (e errUntold) Unwrap() error { return e.err }

func bookingPause(root string, pause bool, caller *Caller) error {
	s, err := loadBookingSetup(root)
	if err != nil {
		return err
	}
	if s == nil {
		return errors.New("this site takes no bookings to pause")
	}
	s.Paused = pause
	what := map[bool]string{true: "pause", false: "resume"}[pause]
	if err := saveBookingSetup(root, s, caller, what); err != nil {
		return err
	}
	if pause {
		w.Human("no new bookings are taken; those made stand. quilzo booking resume takes them again\n")
	} else {
		w.Human("bookings are taken again\n")
	}
	return nil
}

// bookingFeedCmd makes the owner's calendar feed, or turns it off. The
// token is shown once and kept only as a hash; making a new one ends the
// old.
func bookingFeedCmd(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("booking feed", flag.ContinueOnError)
	off := fs.Bool("off", false, "turn the feed off")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	s, err := loadBookingSetup(root)
	if err != nil {
		return err
	}
	if s == nil {
		return errors.New("this site takes no bookings to make a feed of")
	}
	url, err := makeBookingFeed(root, s, *off, caller)
	if err != nil {
		return err
	}
	if *off {
		w.Human("the calendar feed is off; its address answers nothing now\n")
		return nil
	}
	if w.JSON(map[string]string{"url": url}) {
		return nil
	}
	// The address alone on stdout, since it holds the token and is shown
	// once, and what is said of it on stderr. It was between two lines of
	// prose, indented, so it could not be captured to be subscribed to.
	n := w.Notes()
	n.Human("subscribe to this in your calendar; it is shown once, and making another ends it:\n")
	w.Human("%s\n", url)
	if u, err := neturl.Parse(url); err == nil && onlyHere(u.Hostname()) {
		n.Human("  %sit answers a calendar on this computer, while Quilzo is open%s\n", n.Dim(), n.Reset())
	}
	n.Human("  %sit shows when each booking is and for what, never who: that is here and in the admin%s\n", n.Dim(), n.Reset())
	return nil
}

// makeBookingFeed makes a new feed token, or turns the feed off, and
// answers its address.
func makeBookingFeed(root string, s *booking.Setup, off bool, caller *Caller) (string, error) {
	if off {
		s.Feed = ""
		return "", saveBookingSetup(root, s, caller, "feed off")
	}
	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(tok)
	s.Feed = booking.FeedHash(token)
	if err := saveBookingSetup(root, s, caller, "feed"); err != nil {
		return "", err
	}
	base := ""
	if cfg, err := loadConfig(root); err == nil {
		base = strings.TrimSuffix(strings.TrimSpace(cfg.Raw("site.base_url")), "/")
	}
	if base == "" {
		base = "https://your-site.example"
	}
	return base + "/book/feed/" + token + ".ics", nil
}

// bookingHooks are the admin's way to the bookings.
func bookingHooks(root string, signedIn func(admin.Actor) *Caller) *admin.BookingHooks {
	return &admin.BookingHooks{
		Setup: func() (*booking.Setup, error) { return loadBookingSetup(root) },
		List: func(back, ahead int) ([]booking.Booking, error) {
			book, err := openBookings(root)
			if err != nil {
				return nil, err
			}
			now := time.Now()
			return book.List(now.AddDate(0, 0, -back), now.AddDate(0, 0, ahead))
		},
		Clock: shopZone(root),
		First: func() *booking.Setup { return firstBookingSetup(root) },
		Add: func(a booking.ByHand, by admin.Actor) (bool, error) {
			_, outside, err := addBooking(root, a, signedIn(by))
			return outside, err
		},
		Block: func(from, to time.Time, why string, by admin.Actor) (int, error) {
			_, stand, err := blockTime(root, from, to, why, signedIn(by))
			return stand, err
		},
		Unsettled: func() ([]booking.Booking, error) {
			book, err := openBookings(root)
			if err != nil {
				return nil, err
			}
			return book.Unsettled(time.Now())
		},
		Cancel: func(id string, erase bool, by admin.Actor) error {
			return cancelBooking(root, id, erase, signedIn(by))
		},
		Save: func(s *booking.Setup, what string, by admin.Actor) error {
			return saveBookingSetup(root, s, signedIn(by), what)
		},
		Feed: func(off bool, by admin.Actor) (string, error) {
			s, err := loadBookingSetup(root)
			if err != nil {
				return "", err
			}
			if s == nil {
				return "", errors.New("this site takes no bookings to make a feed of")
			}
			return makeBookingFeed(root, s, off, signedIn(by))
		},
		Calendar: func() ([]byte, error) { return bookingCalendar(root) },
		Paid:     func(id string, by admin.Actor) error { return markPaid(root, id, signedIn(by)) },
		Returned: func(id string, by admin.Actor) error { return gaveBack(root, id, signedIn(by)) },
		DepositsWait: func() string {
			s, err := loadBookingSetup(root)
			if err != nil {
				return ""
			}
			return depositsWait(root, s)
		},
		Missed: func(id string, back bool, by admin.Actor) error { return missedBooking(root, id, back, signedIn(by)) },
		Asked: func(id string) bool {
			s, err := loadLetters(root)
			return err != nil || !s.Sends(letters.Thanks) || saidStore(root).Has(id)
		},
		Unsent: func(id string) bool {
			s := sentLetters(root)
			return s.Stuck(letters.Booked, id) || s.Stuck(letters.Before, id) || s.Stuck(letters.Cancelled, id)
		},
		Told: func() bool {
			s, err := loadLetters(root)
			if err != nil || !s.Sends(letters.Cancelled) {
				return false
			}
			_, err = newPostman(root)
			return err == nil
		},
	}
}

// missedBooking writes down that nobody came, so that nobody who did not is
// asked how it was. Once they were asked it is too late: what somebody said is
// not taken away by saying that they were never there.
func missedBooking(root, id string, back bool, caller *Caller) error {
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return err
	}
	// They may have been asked how it was. Until they say, the link they were
	// sent can be stopped; what somebody said is not taken away by saying that
	// they were never there.
	if !back && saidStore(root).Has(id) {
		return errors.New("they have said how it was, and that stays: answer it under Reviews")
	}
	book, err := openBookings(root)
	if err != nil {
		return err
	}
	x, err := book.Missed(id, back, time.Now())
	if err != nil {
		return err
	}
	if err := saidStore(root).Shut(id, !back); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("booking.missed", "/book/"+x.Service, audit.Success, map[string]string{"booking": id, "missed": strconv.FormatBool(!back)}))
}

// bookingCalendar is the bookings ahead as a calendar file, who booked
// included: for the person signed in, to take into their own calendar.
func bookingCalendar(root string) ([]byte, error) {
	setup, err := loadBookingSetup(root)
	if err != nil {
		return nil, err
	}
	book, err := openBookings(root)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ahead := booking.DefaultAhead
	if setup != nil {
		ahead = setup.Ahead()
	}
	list, err := book.List(now.AddDate(0, 0, -1), now.AddDate(0, 0, ahead+1))
	if err != nil {
		return nil, err
	}
	var events []booking.Event
	for _, b := range list {
		if b.When.NeverPaid() && !b.When.Live() {
			continue // held and let go: never a booking
		}
		title := b.When.Service
		if setup != nil {
			if svc, ok := setup.Service(b.When.Service); ok {
				title = svc.Title
			}
		}
		if b.When.Held() {
			title = "Held, not paid yet: " + title
		}
		who, about := b.Who.Name, strings.TrimSpace(b.Who.Email+" "+b.Who.Phone)
		if b.When.Blocked {
			title, who = "Blocked", b.Who.Note
		} else if b.Who.Note != "" {
			about += "\n" + b.Who.Note
		}
		events = append(events, booking.Event{UID: b.When.ID + "@quilzo", Start: b.When.Start, End: b.When.End(),
			Summary: title + ": " + who, Description: about, Cancelled: !b.When.Live()})
	}
	return booking.ICS(siteName(root)+" bookings", events, now), nil
}

// applyBookings writes a package's bookings setup. The owner's calendar
// address stays theirs, and so does a pause they set: an upgrade does not
// start taking bookings somebody stopped.
func applyBookings(root string, pkg *feature.Package, caller *Caller) error {
	s := *pkg.Bookings
	s.Feed = ""
	prior, err := loadBookingSetup(root)
	if err != nil {
		return err
	}
	if prior != nil {
		s.Feed, s.Paused = prior.Feed, s.Paused || prior.Paused
	}
	if err := s.Validate(); err != nil {
		return err
	}
	body, err := json.MarshalIndent(&s, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(bookingSetupPath(root), append(body, '\n'), 0o600); err != nil {
		return err
	}
	if err := recordE(root, caller.auditRecord("booking.setup", "/", audit.Success, map[string]string{
		"change": "feature", "feature": pkg.Name, "version": pkg.Version, "services": fmt.Sprint(len(s.Services))})); err != nil {
		return err
	}
	if !sameDeposits(prior, &s) {
		syncPayAfterLive(root, caller)
	}
	return nil
}

// releaseBookings takes a package's bookings setup away: no new bookings
// are taken, and those made stand, listed and kept for their time.
func releaseBookings(root, pkg string, caller *Caller) error {
	prior, err := loadBookingSetup(root)
	if err != nil {
		return err
	}
	if prior != nil {
		// Those made stand, on the same clock.
		if c, err := loadConfig(root); err == nil && c != nil && strings.TrimSpace(c.Raw("site.timezone")) == "" {
			if err := c.Set("site.timezone", prior.Zone, "", caller.accepter()); err != nil {
				return err
			}
			if err := saveConfig(root, c); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(bookingSetupPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := recordE(root, caller.auditRecord("booking.setup", "/", audit.Success, map[string]string{
		"change": "removed with the feature", "feature": pkg})); err != nil {
		return err
	}
	if !sameDeposits(prior, nil) {
		syncPayAfterLive(root, caller)
	}
	return nil
}
