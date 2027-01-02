// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/spend"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// Letters to customers (internal/letters): what is due is found and sent
// here, by the owner's part, which alone reads who booked and who paid.
//
// The site takes the booking and says so as an event. This side hears it a
// moment later, sends what is due, and looks again every quarter of an hour
// for what falls due by the clock.

func lettersPath(root string) string { return filepath.Join(root, "letters.json") }

func sentLetters(root string) letters.Sent { return letters.Sent{Dir: filepath.Join(root, "letters")} }

// loadLetters is how they are set, off when nobody has set them.
func loadLetters(root string) (letters.Setup, error) {
	b, err := atomicfile.Read(lettersPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return letters.Setup{}, nil
	}
	if err != nil {
		return letters.Setup{}, err
	}
	return letters.Parse(b)
}

func mayChangeLetters(root string, caller *Caller) error {
	if caller.aJob() {
		return errBlocked{errors.New("what customers are sent is decided by a person, and no job")}
	}
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return fmt.Errorf("letters go to customers in the business's name, as what is published does: %w", err)
	}
	return nil
}

// changeLetters keeps the setup do makes of the one there is, on the record:
// which letter and whether it goes, and never what it says.
func changeLetters(root, action string, detail map[string]string, caller *Caller, do func(letters.Setup) (letters.Setup, error)) error {
	if err := mayChangeLetters(root, caller); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(lettersPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	s, err := loadLetters(root)
	if err != nil {
		return err
	}
	if s, err = do(s); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(lettersPath(root), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord(action, "/letters", audit.Success, detail))
}

// turnLetters switches them on, once they can be sent, or off.
func turnLetters(root string, on bool, caller *Caller) error {
	action := "letters.off"
	if on {
		action = "letters.on"
		if err := mayChangeLetters(root, caller); err != nil {
			return err
		}
		if _, err := newPostman(root); err != nil {
			return err
		}
	}
	return changeLetters(root, action, nil, caller, func(s letters.Setup) (letters.Setup, error) {
		if s.On != on {
			s.On, s.Since = on, time.Time{}
			if on {
				s.Since = time.Now().UTC()
			}
		}
		return s, nil
	})
}

func setLetter(root, kind string, o letters.Own, caller *Caller) error {
	return changeLetters(root, "letters.set", map[string]string{"letter": kind, "sent": strconv.FormatBool(!o.Off)}, caller,
		func(s letters.Setup) (letters.Setup, error) { return s.With(kind, o, time.Now()) })
}

// postman is what sending takes: the mail server, and who writes.
type postman struct {
	mailer *mail.Mailer
	setup  letters.Setup
	from   letters.From
	sent   letters.Sent
	root   string
}

// newPostman is one ready to send, or what is missing.
func newPostman(root string) (*postman, error) {
	p, err := writing(root)
	if err != nil {
		return nil, err
	}
	if u, err := url.Parse(p.from.Base); err != nil || u.Scheme != "https" || u.Host == "" {
		// One person's web app is online as finished pages, and nothing there
		// or here sends a letter for it yet: it was told to go online, where
		// it is.
		if openedInWindow(root) {
			return nil, errors.New("letters to people who wrote or booked do not go out yet from a web app you keep on your own computer")
		}
		return nil, errors.New("letters need the site's own https address, for the link where somebody sees or cancels what they booked. " +
			"Put the site online, or set site.base_url under Settings")
	}
	if p.mailer, err = loadMailer(root); err != nil {
		return nil, err
	}
	if p.mailer == nil {
		return nil, errNoMail
	}
	return p, nil
}

// writing is one that can write a letter and has no way to send it, which is
// enough to show what it says.
func writing(root string) (*postman, error) {
	p := &postman{root: root, sent: sentLetters(root)}
	var err error
	if p.setup, err = loadLetters(root); err != nil {
		return nil, err
	}
	p.from = letters.From{Name: strings.TrimSpace(siteName(root)), Base: siteBaseURL(root), Zone: siteZone(root)()}
	// Details that cannot be read are said on their own screen, and a
	// booking is told of without them.
	if d, err := loadBusiness(root); err == nil && d != nil {
		p.from.Business = d
		if d.Name != "" {
			p.from.Name = d.Name
		}
	}
	if u, err := url.Parse(p.from.Base); err == nil && p.from.Name == "" {
		p.from.Name = u.Hostname()
	}
	if s, err := loadBookingSetup(root); err == nil && s != nil {
		if z, err := time.LoadLocation(s.Zone); err == nil {
			p.from.Zone = z
		}
	}
	if d, err := loadDesign(newsletterDesignDir); err == nil && d.Theme != nil {
		p.from.Accent, _ = d.Theme.Value("primary", false)
	}
	return p, nil
}

// deliver writes one letter and sends it.
func (p *postman) deliver(kind string, a letters.About, to, prefix string, links letters.Links) error {
	l := p.setup.Write(kind, a, p.from, links)
	m := mail.Message{To: to, FromName: onOneLine(p.from.Name), Subject: prefix + l.Subject, Body: l.Text, HTML: l.HTML}
	if b := p.from.Business; b != nil {
		m.ReplyTo = b.Email
	}
	if kind == letters.Thanks {
		m.Unsubscribe = links.Stop
	}
	return deliverMail(p.mailer, m)
}

// How far back and ahead bookings are looked at: back as far as somebody may
// have been asked how it was (letters.Known), ahead as far as anybody books.
const (
	lettersBack  = 60
	lettersAhead = 400
)

// buyersAreWrittenTo says whether any letter goes to somebody who paid.
func buyersAreWrittenTo(root string) bool {
	s, err := loadLetters(root)
	return err == nil && (s.Sends(letters.Paid) || s.Sends(letters.Thanks))
}

// booked is every booking near enough to write about.
func (p *postman) booked(now time.Time) ([]letters.About, error) {
	book, err := openBookings(p.root)
	if err != nil {
		return nil, err
	}
	list, err := book.List(now.AddDate(0, 0, -lettersBack), now.AddDate(0, 0, lettersAhead))
	if err != nil {
		return nil, err
	}
	setup, err := loadBookingSetup(p.root)
	if err != nil {
		return nil, err
	}
	out := make([]letters.About, 0, len(list))
	for _, b := range list {
		// Nobody is written to about a time that is only held, nor one let go
		// for want of its deposit: neither was ever theirs.
		// One the business called off is told of, whoever was paying for it.
		// And whoever booked online typed the address where nobody checks it,
		// and was told on the page that no letter comes.
		if b.When.Blocked || b.When.NeverPaid() && (b.When.Live() || b.When.By != "site") || b.Who.Source == booking.Online {
			continue
		}
		out = append(out, p.aboutBooking(setup, b))
	}
	return out, nil
}

func (p *postman) aboutBooking(setup *booking.Setup, b booking.Booking) letters.About {
	a := letters.About{ID: b.When.ID, What: b.When.Service, Of: "service:" + b.When.Service, Made: b.Who.At, Start: b.When.Start, End: b.When.End(), Name: b.Who.Name, Email: b.Who.Email, Missed: b.When.Missed != nil}
	if setup != nil {
		if svc, ok := setup.Service(b.When.Service); ok && svc.Title != "" {
			a.What = svc.Title
		}
	}
	if b.When.Paid != nil {
		// Theirs from when it was paid for, which is when they are told.
		a.Made, a.Deposit = *b.When.Paid, "Your deposit is paid."
		switch {
		case b.When.GoesBack():
			a.Deposit = "Your deposit goes back to you. If you do not see it within a week, answer this letter."
		case setup != nil:
			a.Deposit = strings.TrimSpace(a.Deposit + " " + setup.DepositTerms)
		}
	}
	if !b.When.Live() {
		a.Cancelled, a.ByThem = *b.When.Cancelled, b.When.By == "visitor"
		if b.When.Paid != nil && b.When.Paid.After(a.Cancelled) {
			a.Cancelled = *b.When.Paid
		}
	}
	if p.from.Base != "" && b.Who.Page != "" && b.Who.Token != "" {
		a.Look = p.from.Base + b.Who.Page + "?" + url.Values{"booking": {b.When.ID + "." + b.Who.Token}, "utm_source": {"letter"}}.Encode() + "#book"
	}
	return a
}

// bought is what was paid for lately, read from the payment company and kept
// nowhere. Nothing is asked for while no letter is about it.
func (p *postman) bought(now time.Time) ([]letters.About, error) {
	if !p.setup.Sends(letters.Paid) && !p.setup.Sends(letters.Thanks) {
		return nil, nil
	}
	st, err := loadPayState(p.root)
	if err != nil || st.Provider == "" {
		return nil, err
	}
	prov, err := payProvider(p.root, st.Provider)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	orders, err := prov.OrdersSince(ctx, now.AddDate(0, 0, -letters.OrdersBack))
	if err != nil {
		return nil, err
	}
	book, err := loadPayBook(p.root)
	if err != nil {
		return nil, err
	}
	var out []letters.About
	for _, o := range orders {
		l, ours := book.Named(o.Link)
		if !o.Paid || !ours || l.OnBooking() {
			// A deposit is told of with its booking.
			// The same account may sell elsewhere, and those are not this
			// site's customers.
			continue
		}
		out = append(out, letters.About{ID: o.Ref, Order: true, What: l.Title, Of: "offer:" + l.ID, Made: o.At, Price: spend.Display(o.Amount, o.Currency, ""), Name: o.Name, Email: o.Email})
	}
	return out, nil
}

// lettersAtOnce is how many go in one pass, and lettersGiveUp how many in a
// row may fail before the mail server is taken to be away.
const (
	lettersAtOnce = 100
	lettersGiveUp = 3
)

// sendLetters sends what is due now, and answers how many went.
func sendLetters(root string, now time.Time) (int, error) {
	if s, err := loadLetters(root); err != nil || !s.On || movedAway(root) {
		return 0, err
	}
	if err := os.MkdirAll(sentLetters(root).Dir, 0o700); err != nil {
		return 0, err
	}
	// One pass at a time, whoever asked for it.
	unlock, err := atomicfile.Lock(filepath.Join(sentLetters(root).Dir, ".lock"))
	if err != nil {
		return 0, err
	}
	defer unlock()
	p, err := newPostman(root)
	if err != nil {
		return 0, fmt.Errorf("letters to customers: %w", err)
	}
	p.sent.Expire(now)
	all, err := p.booked(now)
	if err != nil {
		return 0, err
	}
	// A payment company that does not answer keeps nobody from hearing about
	// their booking.
	orders, problem := p.bought(now)
	all = append(all, orders...)
	went, failed := map[string]int{}, 0
	due := p.setup.Due(all, p.from.Zone, now, p.known(now, func(kind, id string) bool { return p.sent.Has(kind, id, now) }))
	for _, d := range due[:min(len(due), lettersAtOnce)] {
		err := p.send(d.Kind, d.About, now)
		if err == nil {
			went[d.Kind]++
			failed = 0
			continue
		}
		problem = errors.Join(problem, fmt.Errorf("a letter could not be sent: %w", err))
		if errors.Is(err, mail.ErrNobody) {
			// Somebody who typed their address wrong keeps nobody else from
			// theirs.
			continue
		}
		if failed++; failed >= lettersGiveUp {
			break
		}
	}
	n, detail := 0, map[string]string{}
	for k, c := range went {
		n += c
		detail[k] = strconv.Itoa(c)
	}
	if n > 0 {
		// How many of which, and never to whom.
		record(root, audit.Record{Action: "letters.sent", Resource: "/letters", Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService,
			Verified: true, Detail: detail})
	}
	return n, problem
}

// send sends one, once.
func (p *postman) send(kind string, a letters.About, now time.Time) error {
	return p.sent.Send(kind, a.ID, now, func() error {
		links, err := p.links(kind, a, now)
		if err != nil {
			return err
		}
		return p.deliver(kind, a, a.Email, "", links)
	})
}

func lettersJob(root string) upkeep.Job {
	return upkeep.Job{Name: "letters", Do: func(now time.Time) (int, error) {
		n, err := sendLetters(root, now)
		return n, errors.Join(err, dropAnswers(root, now))
	}}
}

// lettersSoon sends what is due each time it is told something happened,
// and tells once more when that was during a pass.
func lettersSoon(ctx context.Context, root string, report func(error)) func() {
	again := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-again:
				if _, err := sendLetters(root, time.Now()); err != nil {
					report(err)
				}
			}
		}
	}()
	return func() {
		select {
		case again <- struct{}{}:
		default:
		}
	}
}

// nextLetter is when the next is due, for the part that sleeps until then.
func nextLetter(root string, now time.Time) (time.Time, bool) {
	p, err := writing(root)
	if err != nil || !p.setup.On {
		return time.Time{}, false
	}
	var at time.Time
	ok := false
	if all, err := p.booked(now); err == nil {
		at, ok = p.setup.Next(all, p.from.Zone, now)
		if again, left := p.leftOver(all, now); left && (!ok || again.Before(at)) {
			at, ok = again, true
		}
	}
	// Nobody tells this side of a payment, so it looks.
	if st, err := loadPayState(root); err == nil && st.Provider != "" && (p.setup.Sends(letters.Paid) || p.setup.Sends(letters.Thanks)) {
		if look := now.Add(time.Hour); !ok || look.Before(at) {
			at, ok = look, true
		}
	}
	return at, ok
}

// leftOver is when to try again what is due and did not go: more than one pass
// sends, or a mail server that was away.
func (p *postman) leftOver(all []letters.About, now time.Time) (at time.Time, ok bool) {
	if _, err := newPostman(p.root); err != nil || movedAway(p.root) {
		// Nothing is sent as it stands, and waking up mends none of that.
		return at, false
	}
	due := p.setup.Due(all, p.from.Zone, now, p.known(now, func(kind, id string) bool {
		_, later := p.sent.Later(kind, id)
		return !later
	}))
	for _, d := range due {
		t, _ := p.sent.Later(d.Kind, d.About.ID)
		if soon := now.Add(time.Minute); t.Before(soon) {
			// Not tried yet, or due again already: nobody wakes for a time
			// that has gone.
			t = soon
		}
		if !ok || t.Before(at) {
			at, ok = t, true
		}
	}
	return at, ok
}

// known is what is known of who was written to, with what counts as sent.
func (p *postman) known(now time.Time, sent func(kind, id string) bool) letters.Known {
	var before map[string][]string
	return letters.Known{Sent: sent, Stopped: p.stopped, Tried: p.sent.Tried, Asked: func(a letters.About) bool {
		if before == nil {
			var err error
			if before, err = saidStore(p.root).AskedSince(now.AddDate(0, 0, -lettersBack)); err != nil {
				return true
			}
		}
		who, err := reviewWho(p.root, a.Email)
		return err != nil || slices.ContainsFunc(before[who], func(id string) bool { return id != rated.ID(a.ID) })
	}}
}

// sayCancelled writes to whoever booked that it is cancelled, before who
// they are is forgotten. It answers whether they were told.
func sayCancelled(root, id string, now time.Time) (bool, error) {
	s, err := loadLetters(root)
	if err != nil || !s.Sends(letters.Cancelled) || movedAway(root) {
		return false, err
	}
	p, err := newPostman(root)
	if err != nil {
		return false, err
	}
	book, err := openBookings(root)
	if err != nil {
		return false, err
	}
	x, err := book.Find(id)
	switch {
	case err != nil || x.Live() || !now.Before(x.Start) || p.sent.Has(letters.Cancelled, id, now):
		return false, nil
	case x.NeverPaid() && x.By != "site", now.Sub(*x.Cancelled) > 24*time.Hour:
		// It was never theirs, or it is old news.
		return false, nil
	}
	who, err := book.ReadDetails(id)
	if err != nil || who.Email == "" || who.Source == booking.Online {
		return false, nil
	}
	setup, err := loadBookingSetup(root)
	if err != nil {
		return false, err
	}
	return true, p.send(letters.Cancelled, p.aboutBooking(setup, booking.Booking{When: x, Who: who}), now)
}

// sample is a booking or an order that never was, to show a letter by.
func (p *postman) sample(kind string, now time.Time) letters.About {
	zone := p.from.Zone
	day := now.In(zone).AddDate(0, 0, 3)
	a := letters.About{ID: "example", What: "Your booking", Name: "Sam", Price: "24.00", Made: now, Order: kind == letters.Paid,
		Start: time.Date(day.Year(), day.Month(), day.Day(), 14, 0, 0, 0, zone), Look: p.from.Base + "/"}
	if s, err := loadBookingSetup(p.root); err == nil && s != nil && len(s.Services) > 0 {
		a.What = s.Services[0].Title
	}
	if st, err := loadPayBook(p.root); err == nil && st != nil && a.Order {
		a.What = "What they bought"
		if i := slices.IndexFunc(st.Links, func(l pay.Link) bool { return l.Retired.IsZero() }); i >= 0 {
			a.What, a.Price = st.Links[i].Title, st.Links[i].Display()
		}
	}
	return a
}

// lookAtLetter is one letter about something that never was.
func lookAtLetter(root, kind string) (letters.Letter, error) {
	p, err := writing(root)
	if err != nil {
		return letters.Letter{}, err
	}
	return p.setup.Write(kind, p.sample(kind, time.Now()), p.from, p.sampleLinks()), nil
}

func (p *postman) sampleLinks() letters.Links {
	return letters.Links{Say: p.from.Base + "/", Stop: p.from.Base + "/", Friend: p.passOn(time.Now())}
}

// testLetters sends every letter that goes to one address, each marked as a
// test and about something that never was.
func testLetters(root, to string, caller *Caller) (int, error) {
	if err := mayChangeLetters(root, caller); err != nil {
		return 0, err
	}
	if !mailaddr.Valid(to) {
		return 0, errors.New("say which address to send them to")
	}
	p, err := newPostman(root)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range letters.Kinds {
		if p.setup.Own[k.Key].Off {
			continue
		}
		if err := p.deliver(k.Key, p.sample(k.Key, time.Now()), to, "[Test] ", p.sampleLinks()); err != nil {
			return n, err
		}
		n++
	}
	return n, recordE(root, caller.auditRecord("letters.test", "/letters", audit.Success, map[string]string{"count": strconv.Itoa(n)}))
}

func lettersNow(root string) (admin.LettersNow, error) {
	s, err := loadLetters(root)
	now := admin.LettersNow{On: s.On, Letters: s.Shown()}
	if err != nil {
		return now, err
	}
	if _, err := newPostman(root); err != nil {
		now.Missing, now.NoMail = sentence(err.Error()), errors.Is(err, errNoMail)
	}
	if b, err := loadBookingSetup(root); err == nil {
		now.Bookings = b != nil
	}
	if st, err := loadPayState(root); err == nil {
		now.Shop = st.Provider != ""
	}
	now.Friend = friendNow(root, s)
	now.Went, now.Failed = sentLetters(root).Counts(time.Now().AddDate(0, 0, -30))
	return now, nil
}

func lettersHooks(root string, signedIn func(admin.Actor) *Caller) *admin.LetterHooks {
	return &admin.LetterHooks{
		Now:  func() (admin.LettersNow, error) { return lettersNow(root) },
		Turn: func(on bool, by admin.Actor) error { return turnLetters(root, on, signedIn(by)) },
		Set:  func(kind string, o letters.Own, by admin.Actor) error { return setLetter(root, kind, o, signedIn(by)) },
		Test: func(to string, by admin.Actor) (int, error) { return testLetters(root, to, signedIn(by)) },
		Look: func(kind string) (letters.Letter, error) { return lookAtLetter(root, kind) },
		Friend: func(on bool, words, to, code string, by admin.Actor) error {
			return setFriend(root, on, friendSet{&words, &to, &code}, signedIn(by))
		},
	}
}

const lettersUsage = "usage: quilzo letters show\n" +
	"       quilzo letters on | off\n" +
	"       quilzo letters set KIND [--subject TEXT] [--words TEXT] [--stop | --send] [--usual]\n" +
	"       quilzo letters friend on [--to /PAGE] [--code CODE] [--words TEXT] | off\n" +
	"       quilzo letters test ADDRESS\n" +
	"       quilzo letters send\n" +
	"KIND is booked, before, cancelled, paid or thanks"

// cmdLetters is `quilzo letters …`.
func cmdLetters(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["letters"]}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "show", "on", "off", "send":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
	}
	switch args[0] {
	case "show":
		now, err := lettersNow(root)
		if err != nil {
			return err
		}
		if w.JSON(now) {
			return nil
		}
		state := "Letters to customers are off."
		if now.On {
			state = "Letters to customers are on."
		}
		w.Human("%s\n", state)
		if now.Missing != "" {
			w.Human("None can go: %s\n", printable(now.Missing))
		}
		for _, l := range now.Letters {
			note := ""
			if l.Off {
				note = " (not sent)"
			}
			w.Human("\n%s: %s%s\n  %s\n  Subject: %s\n", l.Key, l.Title, note, l.When, printable(l.Subject))
			for _, line := range strings.Split(l.Words, "\n") {
				w.Human("  %s\n", printable(line))
			}
			if n := now.Went[l.Key]; n > 0 {
				w.Human("  %d sent in the last 30 days\n", n)
			}
			if n := now.Failed[l.Key]; n > 0 {
				w.Human("  %d could not be sent in the last 30 days\n", n)
			}
		}
		if f := now.Friend; f.On {
			w.Human("\nBring a friend, in the thank-you letter: %s %s %s\n", printable(f.Words), printable(f.Address), printable(f.Offer))
			if f.Problem != "" {
				w.Human("  %s\n", f.Problem)
			}
		}
		return nil
	case "on", "off":
		if err := turnLetters(root, args[0] == "on", caller); err != nil {
			return err
		}
		if args[0] == "off" {
			w.Human("No letter goes out until they are on again.\n")
			return nil
		}
		w.Human("Letters go out from now on, for what is booked and bought from now on and for visits still to come. The admin server sends them; without one, run quilzo letters send from a timer.\n")
		return nil
	case "friend":
		return friendCmd(root, args[1:], caller)
	case "set":
		fs := flag.NewFlagSet("letters set", flag.ContinueOnError)
		subject := fs.String("subject", "", "its subject")
		words := fs.String("words", "", "what it says")
		stop := fs.Bool("stop", false, "do not send this one")
		send := fs.Bool("send", false, "send this one")
		usual := fs.Bool("usual", false, "go back to the usual words")
		pos, flags := leadingArgs(args[1:], 1)
		if err := parseFlags(fs, flags, &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 || *stop && *send || *usual && (*subject != "" || *words != "") {
			return errMisused{errors.New(lettersUsage)}
		}
		s, err := loadLetters(root)
		if err != nil {
			return err
		}
		o := s.Own[pos[0]]
		if *usual {
			o.Subject, o.Words = "", ""
		}
		if *subject != "" {
			o.Subject = *subject
		}
		if *words != "" {
			o.Words = *words
		}
		if *stop || *send {
			o.Off = *stop
		}
		if err := setLetter(root, pos[0], o, caller); err != nil {
			return err
		}
		w.Human("Kept. quilzo letters show says how each reads.\n")
		return nil
	case "test":
		if len(args) != 2 {
			return errMisused{errors.New(lettersUsage)}
		}
		n, err := testLetters(root, args[1], caller)
		if err != nil {
			return err
		}
		w.Human("%s sent to %s, about a booking that never was.\n", count(n, "letter"), printable(args[1]))
		return nil
	case "send":
		if err := mayChangeLetters(root, caller); err != nil {
			return err
		}
		n, err := sendLetters(root, time.Now())
		if n > 0 || err == nil {
			w.Human("%s sent.\n", count(n, "letter"))
		}
		return err
	}
	return errMisused{fmt.Errorf("unknown letters command %q\n%s", args[0], lettersUsage)}
}
