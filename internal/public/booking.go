// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/throttle"
)

// Bookings, on the public site.
//
// A page carries a booking section naming a service; its free times are
// read from the calendar when the page is asked for, and a visitor books
// one with a plain form. What they booked is shown on that same page, from
// an address only they were given, with the calendar file and the button
// that cancels it.
//
// What this process may touch is the calendar, which says when and not
// who, and who booked, which it writes once and never reads (see
// internal/booking). The owner's calendar feed shows the times and the
// service, never a name: the names are in the admin.

// Bookings gives the site the setup and the book. Nil means /book/
// answers 404 and a booking section says no bookings are taken.
type Bookings struct {
	Setup func() (*booking.Setup, error)
	Book  *booking.Book
	// Limit bounds bookings from one address.
	Limit *throttle.Limiter
	// Audit records that a booking was made or cancelled, never by whom.
	Audit func(action, service, source string, ok bool)
	// Notify tells another system a booking was made or cancelled; id is
	// the booking's, and stays on this site.
	Notify func(action, service, id string)
	// Deposit is where a service's deposit is paid, false while it cannot
	// be. Nil asks for none.
	Deposit func(svc booking.Service, currency string) (href string, ok bool)
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

func (st *Site) bookingsOn() bool {
	return st.Bookings != nil && st.Bookings.Setup != nil && st.Bookings.Book != nil
}

func (st *Site) bookingNow() time.Time {
	if st.Bookings != nil && st.Bookings.Now != nil {
		return st.Bookings.Now()
	}
	return time.Now()
}

// bookingDays is how many days with free times a page shows at once.
const bookingDays = 7

// What a visitor is told when a booking did not go through, by code, so
// nothing a request sent is ever written back as words of the site's.
var bookingErrors = map[string]string{
	"taken":   "That time has just been taken, or is no longer offered. Choose another.",
	"paused":  "Bookings are not being taken just now.",
	"old":     "This page was opened more than a day ago. Choose a time again.",
	"refused": "That was not accepted. Wait a few seconds, choose a time and press the button again.",
	"past":    "That booking has already started, so it cannot be cancelled here.",
}

// bookTyped is what somebody had filled in when it was not taken, for the page
// that is drawn again with their words still in it.
//
// They were sent back to an empty form with one sentence for every fault, so a
// telephone number written another way lost the time chosen, the name, the
// address and the note, and said that the name was missing.
type bookTyped struct {
	service, problem string
	values           url.Values
	// wrong is what is wrong with a box, by its name.
	wrong map[string]string
}

type bookTypedKey struct{}

// bookAsked is which service a visit is about, in a page's address, for a page
// that takes bookings for more than one.
const bookAsked = "book"

// bookFields are the boxes of a booking form that are filled in again.
var bookFields = []string{"name", "email", "phone", "note"}

// bookingFor draws a booking section for one request.
func (st *Site) bookingFor(r *http.Request) func(render.BookingPart, map[string]string) map[string]any {
	typed, _ := r.Context().Value(bookTypedKey{}).(*bookTyped)
	return func(part render.BookingPart, args map[string]string) map[string]any {
		return st.bookingPart(part, args, typed)
	}
}

// bookingData is a booking section for nobody in particular.
func (st *Site) bookingData(part render.BookingPart, args map[string]string) map[string]any {
	return st.bookingPart(part, args, nil)
}

// bookingPart is a service's free times on a page, or what a visitor
// booked there.
func (st *Site) bookingPart(part render.BookingPart, args map[string]string, typed *bookTyped) map[string]any {
	if !st.bookingsOn() {
		return nil
	}
	setup, err := st.Bookings.Setup()
	if err != nil || setup == nil {
		return nil
	}
	svc, ok := setup.Service(part.Service)
	if !ok {
		return nil
	}
	loc, err := setup.Location()
	if err != nil {
		return nil
	}
	out := map[string]any{"service_title": svc.Title, "minutes": float64(svc.Minutes),
		"price": svc.Price, "about": svc.About, "zone": zoneLabel(setup.Zone),
		"keep": float64(setup.Keep() / (24 * time.Hour))}
	if st.takes("booking") {
		// Which times are free only the letterbox knows, and the page's own
		// script asks it.
		out["open"], out["days"] = true, []any{}
		return out
	}
	_, amount := st.depositFor(setup, svc)
	saidWithDeposit(out, svc, setup, amount)
	// What a visitor booked, from the address they were given, and in the
	// section it is about: with two on a page both said it was booked.
	if id, token, ok := strings.Cut(args["booking"], "."); ok {
		x, err := st.Bookings.Book.Find(id)
		switch found := err == nil && x.Matches(token); {
		case found && part.About(x.Service):
			out[render.BookingHere] = true
			if args["booking_error"] == "past" {
				out["problem"] = bookingErrors["past"]
			}
			if x.Service != svc.Name {
				// What it was for is offered here no more.
				for _, k := range []string{"service_title", "minutes", "price", "about"} {
					delete(out, k)
				}
			}
			out["booked"] = map[string]any{
				"when":      x.Start.In(loc).Format("Monday 2 January 2006 at 15:04"),
				"id":        x.ID,
				"token":     token,
				"ics":       "/book/" + x.ID + ".ics?" + url.Values{"k": {token}, "p": {part.Page}}.Encode(),
				"cancelled": !x.Live(),
				"upcoming":  x.Live() && st.bookingNow().Before(x.Start),
			}
			return out
		case !found && len(part.Before) == 0:
			out["problem"] = "That booking could not be found. The address may be incomplete."
		}
	}
	asked := args[bookAsked]
	if typed != nil {
		asked = typed.service
	}
	mine := asked != "" && part.Service == asked && part.About(asked)
	if mine {
		out[render.BookingHere] = true
	}
	if !mine {
		typed = nil
	}
	if typed != nil {
		out["problem"] = typed.problem
	}
	if setup.Paused {
		out["paused"] = true
		return out
	}
	now := st.bookingNow()
	busy, err := st.Bookings.Book.Window(setup, now)
	if err != nil {
		return nil
	}
	days, err := booking.Free(setup, svc, busy, now)
	if err != nil {
		return nil
	}
	chosen, from := "", args["from"]
	if asked != "" && !mine {
		from = ""
	}
	if typed != nil {
		filled, wrong := map[string]any{}, map[string]any{}
		for _, f := range bookFields {
			filled[f] = typed.values.Get(f)
		}
		for f, says := range typed.wrong {
			wrong[f] = says
		}
		out["typed"], out["wrong"] = filled, wrong
		chosen = typed.values.Get("slot")
		if at, err := strconv.ParseInt(chosen, 10, 64); err == nil {
			// Around the day they chose, which may be weeks along.
			day := time.Unix(at, 0).In(loc).Format(time.DateOnly)
			if i := slices.IndexFunc(days, func(d booking.Day) bool { return d.Date >= day }); i >= bookingDays {
				from = day
			}
		}
	}
	// A page of days at a time, from the date asked for.
	if from != "" {
		for i, d := range days {
			if d.Date >= from {
				days = days[i:]
				break
			}
		}
	}
	var shown []any
	for i, d := range days {
		if i == bookingDays {
			// The page's own address in full: this one may be drawn in answer
			// to a booking sent to another.
			out["later"] = st.pagePath(part.Page) + "?" + url.Values{"from": {d.Date}, bookAsked: {svc.Name}}.Encode() + "#book"
			break
		}
		var slots []any
		for _, sl := range d.Slots {
			at := strconv.FormatInt(sl.Start.Unix(), 10)
			slots = append(slots, map[string]any{"value": at, "chosen": at == chosen,
				"label": sl.Label, "id": d.Date + "-" + strings.ReplaceAll(sl.Label, ":", "")})
		}
		shown = append(shown, map[string]any{"date": d.Date, "label": d.Label, "slots": slots})
	}
	out["days"] = shown
	out["none"] = len(shown) == 0
	out["open"] = len(shown) > 0
	return out
}

// zoneLabel says which clock the times are on, as people say it.
func zoneLabel(zone string) string {
	city := zone
	if i := strings.LastIndex(zone, "/"); i >= 0 {
		city = zone[i+1:]
	}
	return strings.ReplaceAll(city, "_", " ") + " time"
}

// bookingsOnPage names the services a page takes bookings for.
func bookingsOnPage(body any) []string {
	return slices.DeleteFunc(bookingParts(body), func(service string) bool { return service == "" })
}

// bookingParts is the service each booking section of a page names, "" where
// one names none.
func bookingParts(body any) []string {
	m, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	sections, _ := m["sections"].([]any)
	var out []string
	for _, s := range sections {
		sec, _ := s.(map[string]any)
		if b, ok := sec["booking"].(map[string]any); ok {
			name, _ := b["service"].(string)
			out = append(out, name)
		}
	}
	return out
}

// NotOffered is a part of a page with times for a service there is none of:
// people who open the page read that no bookings are taken.
type NotOffered struct{ Page, Service string }

// Say is that in words, with what to do about it.
func (n NotOffered) Say() string {
	service := "no service"
	if n.Service != "" {
		service = "“" + n.Service + "”"
	}
	return "The booking part on " + n.Page + " names " + service + ", which is none that can be booked, so people read there that " +
		"bookings are not taken. Choose a service in the part, or add it under Bookings."
}

// WithoutService is every such part of these pages.
func WithoutService(setup *booking.Setup, pages map[string]any) []NotOffered {
	var out []NotOffered
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, service := range bookingParts(pages[name]) {
			if setup != nil {
				if _, ok := setup.Service(service); ok {
					continue
				}
			}
			out = append(out, NotOffered{name, service})
		}
	}
	return out
}

// pagePath is where a page is served.
func (st *Site) pagePath(name string) string {
	if name == st.Index {
		return "/"
	}
	return "/" + name
}

// book routes /book/: a booking posted to /book/SERVICE, a cancellation
// to /book/cancel, a visitor's calendar file at /book/ID.ics, and the
// owner's feed at /book/feed/TOKEN.ics.
func (st *Site) book(w http.ResponseWriter, r *http.Request) {
	if !st.bookingsOn() {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/book/")
	switch {
	case strings.HasPrefix(rest, "feed/") && strings.HasSuffix(rest, ".ics") && r.Method == http.MethodGet:
		st.bookingFeed(w, r, strings.TrimSuffix(strings.TrimPrefix(rest, "feed/"), ".ics"))
	case strings.HasSuffix(rest, ".ics") && r.Method == http.MethodGet:
		st.bookingFile(w, r, strings.TrimSuffix(rest, ".ics"))
	case rest == "deposit" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		st.bookingDeposit(w, r)
	case rest == "cancel" && r.Method == http.MethodPost:
		st.bookingCancel(w, r)
	case r.Method == http.MethodPost:
		st.bookingMake(w, r, rest)
	case st.bookable()[rest] != "" && r.Method == http.MethodGet:
		// Where a booking is sent to, asked for: somebody whose form was
		// drawn again there and who opened the address once more.
		http.Redirect(w, r, st.bookable()[rest]+"?"+url.Values{bookAsked: {rest}}.Encode()+"#book", http.StatusSeeOther)
	default:
		http.NotFound(w, r)
	}
}

// bookingPage is the published page a form says it was on, when that page
// carries a booking section for the service.
func (st *Site) bookingPage(name, service string) (string, bool) {
	pages, _, err := st.pages()
	if err != nil {
		return "", false
	}
	body, ok := pages[name]
	if !ok {
		// One for members, which offers its times to whoever is signed in.
		if body, _, ok = st.memberPage(name); !ok {
			return "", false
		}
	}
	for _, s := range bookingsOnPage(body) {
		if s == service || service == "" {
			return st.pagePath(name), true
		}
	}
	return "", false
}

// notBooked comes before what is wrong with a booking.
const notBooked = "This is not booked yet."

// back sends a visitor to the page they booked on, with what to show.
func back(w http.ResponseWriter, r *http.Request, path string, q url.Values) {
	http.Redirect(w, r, path+"?"+q.Encode()+"#book", http.StatusSeeOther)
}

// bookToken is what whoever sent this form holds to see and cancel what they
// booked with it. The same form from the same place has the same one: a button
// pressed twice made two bookings, or told somebody who was booked that the time
// had just been taken.
func (st *Site) bookToken(source, service string, sent url.Values) string {
	m := hmac.New(sha256.New, st.stampKey())
	m.Write([]byte("quilzo booking token\x00" + url.Values{"from": {source}, "service": {service}, "sent": {sent.Encode()}}.Encode()))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// bookingMake books a time: POST /book/SERVICE with the page, the time,
// who, and the form's honeypot and stamp.
func (st *Site) bookingMake(w http.ResponseWriter, r *http.Request, service string) {
	setup, err := st.Bookings.Setup()
	if err != nil || setup == nil {
		http.NotFound(w, r)
		return
	}
	svc, ok := setup.Service(service)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, until, off := st.shielded("bookings"); off {
		st.resting(w, r, "Booking", until)
		return
	}
	source := sourceOf(r)
	refused := func(d throttle.Decision) bool {
		if d.Allowed {
			return false
		}
		w.Header().Set("Retry-After", fmt.Sprint(max(1, int(d.RetryAfter.Seconds()))))
		http.Error(w, "too many bookings from here, try again shortly", http.StatusTooManyRequests)
		return true
	}
	if l := st.Bookings.Limit; l != nil && refused(l.Check(throttle.Subject{Source: source})) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that booking could not be read", http.StatusBadRequest)
		return
	}
	path, ok := st.bookingPage(r.PostFormValue("page"), svc.Name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, _, theirs := st.memberPage(r.PostFormValue("page")); theirs {
		if _, in := st.signedIn(r); !in {
			st.membersOnlyGate(w, path)
			return
		}
	}
	// Every attempt counts, as a form's does: a script that read the page
	// once and books in a loop is what this bounds.
	if l := st.Bookings.Limit; l != nil && refused(l.Take(throttle.Subject{Source: source})) {
		return
	}
	// Not taken: the page again, with what they wrote still in it.
	again := func(problem string, faults ...booking.Fault) {
		if st.Bookings.Audit != nil {
			st.Bookings.Audit("booking.refused", svc.Name, source, false)
		}
		typed := &bookTyped{service: svc.Name, problem: problem, values: r.PostForm, wrong: map[string]string{}}
		for _, f := range faults {
			typed.wrong[f.At] = f.Says
			typed.problem = strings.TrimSpace(typed.problem + " " + f.Says)
		}
		next := r.Clone(context.WithValue(r.Context(), bookTypedKey{}, typed))
		next.Method, next.URL, next.Body = http.MethodGet, &url.URL{Path: path}, http.NoBody
		next.Header.Del("If-None-Match")
		st.page(w, next)
	}
	now := st.bookingNow()
	// The same two checks a form makes, with the same day's bound: a field
	// nobody sees, and a page that was read by a person for at least two
	// seconds (form.CheckHuman). A page opened yesterday is asked to choose
	// a time again, and is not told to the shield.
	switch err := form.CheckHuman(r.PostFormValue(form.Honeypot), r.PostFormValue(form.StampField),
		st.stampKey(), now, form.OldestPage); {
	case errors.Is(err, form.ErrOld):
		again(bookingErrors["old"])
		return
	case err != nil:
		st.signal(FormSpam, "booking:"+svc.Name, r)
		again(bookingErrors["refused"])
		return
	}
	who := booking.Details{Name: r.PostFormValue("name"), Email: r.PostFormValue("email"), Phone: r.PostFormValue("phone"),
		Note: r.PostFormValue("note"), Source: "web", Page: path}
	at, err := strconv.ParseInt(r.PostFormValue("slot"), 10, 64)
	if err != nil {
		// None chosen, said with everything else that is wrong.
		faults := []booking.Fault{{At: "slot", Says: "Choose a time."}}
		var wrong booking.Wrong
		if errors.As(who.Clean(), &wrong) {
			faults = append(faults, wrong...)
		}
		again(notBooked, faults...)
		return
	}
	who.Token = st.bookToken(source, svc.Name, r.PostForm)
	reserve, held := st.Bookings.Book.Reserve, false
	if href, _ := st.depositFor(setup, svc); href != "" {
		reserve, held = st.Bookings.Book.ReserveHeld, true
	}
	x, token, err := reserve(setup, svc, time.Unix(at, 0), now, who)
	var wrong booking.Wrong
	switch {
	case errors.Is(err, booking.ErrAlready) && x.Held():
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, depositAt(x.ID, token, r.PostFormValue("page")), http.StatusSeeOther)
		return
	case errors.Is(err, booking.ErrAlready):
		back(w, r, path, url.Values{"booking": {x.ID + "." + token}})
		return
	case errors.Is(err, booking.ErrTaken):
		again(bookingErrors["taken"])
		return
	case errors.Is(err, booking.ErrPaused):
		again(bookingErrors["paused"])
		return
	case errors.As(err, &wrong):
		again(notBooked, wrong...)
		return
	case err != nil:
		http.Error(w, "that booking could not be kept", http.StatusInternalServerError)
		return
	}
	if st.Bookings.Audit != nil {
		st.Bookings.Audit("booking.made", svc.Name, source, true)
	}
	if held {
		// Booked and going to pay, counted here: they pay on the payment
		// company's page, and few come back to this one.
		st.convert(r, analytics.PayGoal+pay.DepositPrefix+svc.Name)
		st.convert(r, "booking:"+svc.Name)
		// Whoever takes bookings is told of it once it is paid for.
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, depositAt(x.ID, token, r.PostFormValue("page")), http.StatusSeeOther)
		return
	}
	st.convert(r, "booking:"+svc.Name)
	if st.Bookings.Notify != nil {
		st.Bookings.Notify("booking.made", svc.Name, x.ID)
	}
	back(w, r, path, url.Values{"booking": {x.ID + "." + token}})
}

// bookingCancel cancels for whoever holds the booking's token.
func (st *Site) bookingCancel(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return
	}
	path, ok := st.bookingPage(r.PostFormValue("page"), "")
	if !ok {
		http.NotFound(w, r)
		return
	}
	id, token := r.PostFormValue("id"), r.PostFormValue("token")
	x, err := st.Bookings.Book.Cancel(id, token, "visitor", st.bookingNow())
	switch {
	case errors.Is(err, booking.ErrPast):
		back(w, r, path, url.Values{"booking": {id + "." + token}, "booking_error": {"past"}})
		return
	case err != nil:
		http.NotFound(w, r)
		return
	}
	if st.Bookings.Audit != nil {
		st.Bookings.Audit("booking.cancelled", x.Service, sourceOf(r), true)
	}
	// One that was only held was never told of, so its end is not either.
	if st.Bookings.Notify != nil && (x.Hold == nil || x.Paid != nil) {
		st.Bookings.Notify("booking.cancelled", x.Service, x.ID)
	}
	back(w, r, path, url.Values{"booking": {id + "." + token}})
}

// bookingFile is one booking as a calendar file, for whoever holds its
// token.
func (st *Site) bookingFile(w http.ResponseWriter, r *http.Request, id string) {
	x, err := st.Bookings.Book.Find(id)
	if err != nil || !x.Matches(r.URL.Query().Get("k")) {
		http.NotFound(w, r)
		return
	}
	setup, err := st.Bookings.Setup()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	title := x.Service
	if svc, ok := setup.Service(x.Service); ok {
		title = svc.Title
	}
	summary := title
	if st.Name != "" {
		summary += ", " + st.Name
	}
	about, link := "Booked on "+st.siteLabel()+".", ""
	// The way back to it, when the site knows its own address and the page
	// it was booked on still takes it.
	if path, ok := st.bookingPage(r.URL.Query().Get("p"), x.Service); ok && st.BaseURL != "" {
		link = strings.TrimSuffix(st.BaseURL, "/") + path + "?" +
			url.Values{"booking": {x.ID + "." + r.URL.Query().Get("k")}}.Encode() + "#book"
		about += " To see or cancel it: " + link
	}
	st.calendarFile(w, x.ID+".ics", booking.ICS(st.Name, []booking.Event{{UID: x.ID + "@quilzo",
		Start: x.Start, End: x.End(), Summary: summary, Description: about, URL: link, Cancelled: !x.Live()}},
		st.bookingNow()))
}

func (st *Site) siteLabel() string {
	if st.Name != "" {
		return st.Name
	}
	return "this site"
}

// bookingFeed is the owner's calendar: every booking's time and service,
// and never who made it, for whoever holds the feed's token.
func (st *Site) bookingFeed(w http.ResponseWriter, r *http.Request, token string) {
	setup, err := st.Bookings.Setup()
	if err != nil || setup == nil || setup.Feed == "" ||
		subtle.ConstantTimeCompare([]byte(booking.FeedHash(token)), []byte(setup.Feed)) != 1 {
		http.NotFound(w, r)
		return
	}
	now := st.bookingNow()
	busy, err := st.Bookings.Book.Busy(now.AddDate(0, 0, -30), now.AddDate(0, 0, setup.Ahead()+1))
	if err != nil {
		http.Error(w, "the calendar could not be read", http.StatusInternalServerError)
		return
	}
	var events []booking.Event
	for _, x := range busy {
		if x.NeverPaid() && !x.Live() {
			continue // held and let go: never a booking
		}
		title := x.Service
		if svc, ok := setup.Service(x.Service); ok {
			title = svc.Title
		}
		stands := "Booked: "
		if x.Held() {
			stands = "Held, not paid yet: "
		}
		about := "Who booked it is in the admin, under Bookings."
		if x.Blocked {
			stands, title, about = "Blocked", "", ""
		}
		events = append(events, booking.Event{UID: x.ID + "@quilzo", Start: x.Start, End: x.End(),
			Summary: stands + title, Description: about,
			Cancelled: !x.Live()})
	}
	st.calendarFile(w, "bookings.ics", booking.ICS(st.siteLabel()+" bookings", events, now))
}

func (st *Site) calendarFile(w http.ResponseWriter, name string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

// bookingTool is a booking form as a tool a visitor's browser agent can
// fill in (WebMCP; see webmcp.go). Everything it says comes from the
// setup: the service's title, length and price, and the clock the times
// are on.
func (st *Site) bookingTool(service string) (toolSpec, bool) {
	if !st.bookingsOn() {
		return toolSpec{}, false
	}
	setup, err := st.Bookings.Setup()
	if err != nil || setup == nil || setup.Paused {
		return toolSpec{}, false
	}
	svc, ok := setup.Service(service)
	if !ok {
		return toolSpec{}, false
	}
	desc := fmt.Sprintf("Book %s, %d minutes", svc.Title, svc.Minutes)
	if svc.Price != "" {
		desc += ", " + svc.Price
	}
	if _, amount := st.depositFor(setup, svc); amount != "" {
		desc += ", with a deposit of " + amount + " the visitor pays afterwards on Stripe's own page to keep the time. " + setup.DepositTerms + " Made"
	}
	desc += ", at one of the free times shown. The visitor reviews the booking and makes it themselves; " +
		"it can be cancelled from the page shown afterwards."
	return toolSpec{name: "book-" + svc.Name, description: desc, trap: form.Honeypot,
		params: map[string]string{
			"slot":  "The time to book: one of the free times offered, which are on " + zoneLabel(setup.Zone) + ". Required",
			"name":  "The visitor's name. Required",
			"email": "An email address the business can reach the visitor at. Required",
			"phone": "A telephone number, if the visitor wants to give one",
			"note":  "Anything the business should know, in the visitor's words",
		}}, true
}
