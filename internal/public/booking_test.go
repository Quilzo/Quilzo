// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/starter"
)

// bookingSite is a salon whose "book" page takes haircuts, on the sections
// starter's own layout, at a fixed time: Monday 2 November 2026, 08:00.
func bookingSite(t *testing.T) (*Site, *booking.Book, string, *time.Time) {
	t.Helper()
	st := published(t, map[string]any{
		"index": map[string]any{"title": "Hart's Salon"},
		"book": map[string]any{"title": "Book", "sections": []any{
			map[string]any{"booking": map[string]any{"title": "Book a cut", "service": "cut"}}}},
	})
	tpl, _ := starter.Get("sections")
	layout, err := tpl.HTML()
	if err != nil {
		t.Fatal(err)
	}
	st.Layouts = render.OneLayout(layout)
	st.Name, st.Index = "Hart's Salon", "index"
	dir := filepath.Join(t.TempDir(), "bookings")
	book, err := booking.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	setup := &booking.Setup{Zone: "Europe/London", NoticeHours: 2,
		Week:     map[string][]booking.Span{"tue": {{From: "09:00", To: "12:00"}}},
		Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45, Buffer: 15, Price: "£30"}}}
	now := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	var audited []string
	st.Bookings = &Bookings{Setup: func() (*booking.Setup, error) { return setup, nil }, Book: book,
		Now:   func() time.Time { return now },
		Audit: func(action, service, _ string, ok bool) { audited = append(audited, action) }}
	t.Cleanup(func() {
		for _, a := range audited {
			if strings.Contains(a, "@") {
				t.Errorf("an audit record names somebody: %s", a)
			}
		}
	})
	return st, book, dir, &now
}

func getPage(st *Site, target string) *httptest.ResponseRecorder {
	// What a browser sends: never the fragment.
	target, _, _ = strings.Cut(target, "#")
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func postTo(st *Site, target string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("User-Agent", "Mozilla/5.0")
	r.RemoteAddr = "203.0.113.9:4000"
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, r)
	return w
}

var reSlot = regexp.MustCompile(`name="slot" id="slot-[^"]+" value="(\d+)"`)

// A visitor sees the free times, books one, is shown it on the same page,
// can add it to their calendar and cancel it; nothing the site shows or
// stores in its calendar names them.
func TestAVisitorBooksSeesAndCancelsATime(t *testing.T) {
	st, book, dir, now := bookingSite(t)
	page := getPage(st, "/book")
	body := page.Body.String()
	if page.Code != 200 || page.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the booking page: %d, %q", page.Code, page.Header().Get("Cache-Control"))
	}
	m := reSlot.FindAllStringSubmatch(body, -1)
	// Seven days with free times at once: only Tuesdays open, three each.
	if len(m) != 21 || !strings.Contains(body, "Tuesday 3 November") || !strings.Contains(body, "London time") ||
		!strings.Contains(body, "Haircut, 45 minutes · £30") {
		t.Fatalf("offered %d times:\n%s", len(m), body)
	}
	// The times, the fields and the button pass the same checks the
	// publish gate runs, which sees this section only without its times.
	if rep := a11y.Check("book", body); rep.Blocks() {
		t.Fatalf("the booking form is not usable by everybody: %+v", rep)
	}
	stamp := regexp.MustCompile(`name="form_started" value="([^"]+)"`).FindStringSubmatch(body)
	if stamp == nil {
		t.Fatal("the form carries no stamp")
	}
	// The page's stamp is the real clock's; this site's clock is fixed, so
	// the visitor read the page a minute before booking by that one.
	read := signed(*now)
	*now = now.Add(time.Minute)
	slot := m[1][1]
	res := postTo(st, "/book/cut", url.Values{"page": {"book"}, "slot": {slot}, "name": {"Ann Example"},
		"email": {"ann@example.com"}, "form_started": {read}})
	loc := res.Header().Get("Location")
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/book?booking=") {
		t.Fatalf("booking: %d %s %s", res.Code, loc, res.Body.String())
	}

	// The same page, now showing the booking, to whoever has the address.
	mine := getPage(st, loc)
	mb := mine.Body.String()
	if rep := a11y.Check("book", mb); rep.Blocks() {
		t.Fatalf("the confirmation is not usable by everybody: %+v", rep)
	}
	if !strings.Contains(mb, "You are booked") || !strings.Contains(mb, "Tuesday 3 November 2026 at 10:00") ||
		strings.Contains(mb, "Ann Example") || mine.Header().Get("X-Robots-Tag") != "noindex" {
		t.Fatalf("the confirmation:\n%s", mb)
	}
	// And the time is no longer offered to anybody else.
	if strings.Count(getPage(st, "/book").Body.String(), `name="slot"`) != 20 {
		t.Fatal("a booked time is still offered")
	}
	cal, _ := os.ReadFile(filepath.Join(dir, "calendar", "2026-11.json"))
	if strings.Contains(string(cal), "Ann") || strings.Contains(string(cal), "example.com") {
		t.Fatalf("the calendar names the visitor: %s", cal)
	}

	ics := regexp.MustCompile(`href="(/book/[^"]+\.ics\?[^"]+)"`).FindStringSubmatch(mb)
	if ics == nil {
		t.Fatal("no calendar file offered")
	}
	file := getPage(st, strings.ReplaceAll(ics[1], "&amp;", "&"))
	if file.Code != 200 || file.Header().Get("Content-Type") != "text/calendar; charset=utf-8" ||
		!strings.Contains(file.Body.String(), "DTSTART:20261103T100000Z") ||
		!strings.Contains(strings.ReplaceAll(file.Body.String(), "\r\n ", ""), "https://example.org/book?booking=") {
		t.Fatalf("the calendar file: %d\n%s", file.Code, file.Body.String())
	}
	if wrong := getPage(st, strings.SplitN(ics[1], "?", 2)[0]+"?k=nope"); wrong.Code != 404 {
		t.Fatalf("a calendar file without its token: %d", wrong.Code)
	}

	id := regexp.MustCompile(`name="id" value="([^"]+)"`).FindStringSubmatch(mb)
	token := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(mb)
	if res := postTo(st, "/book/cancel", url.Values{"page": {"book"}, "id": {id[1]}, "token": {"guess"}}); res.Code != 404 {
		t.Fatalf("cancelled without the token: %d", res.Code)
	}
	res = postTo(st, "/book/cancel", url.Values{"page": {"book"}, "id": {id[1]}, "token": {token[1]}})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("cancelling: %d", res.Code)
	}
	if !strings.Contains(getPage(st, res.Header().Get("Location")).Body.String(), "Cancelled.") {
		t.Fatal("the page does not say it was cancelled")
	}
	if strings.Count(getPage(st, "/book").Body.String(), `name="slot"`) != 21 {
		t.Fatal("a cancelled time is not offered again")
	}
	if list, _ := book.List(*now, now.AddDate(0, 0, 7)); len(list) != 1 || list[0].Who.Name != "Ann Example" {
		t.Fatalf("the admin's list: %+v", list)
	}
}

// filled is what a box of the booking form holds, "none" when there is no box.
func filled(page, name string) string {
	m := regexp.MustCompile(`(?s)<(?:input|textarea) [^>]*name="` + name + `"[^>]*?(?: value="([^"]*)"[^>]*>|>([^<]*)</textarea>)`).FindStringSubmatch(page)
	if m == nil {
		return "none"
	}
	return html.UnescapeString(m[1] + m[2])
}

// A script that did not read the page, a time nobody offered, and details
// that are not enough are all refused. The page is drawn again where they
// were, says which it is in its own words, and keeps everything that was typed
// and the time that was chosen, with no script to do it.
func TestABookingThatShouldNotGoThroughDoesNot(t *testing.T) {
	st, book, _, now := bookingSite(t)
	body := getPage(st, "/book").Body.String()
	slots := reSlot.FindAllStringSubmatch(body, -1)
	slot, stamp := slots[1][1], signed(*now)
	*now = now.Add(time.Minute)
	sent := func(change ...string) url.Values {
		v := url.Values{"page": {"book"}, "slot": {slot}, "name": {"Zoë <b>"}, "email": {"zoe@example.com"}, "phone": {"07700 900123 after 5pm"},
			"note": {"A \"big\" dog\nand a small one"}, "form_started": {stamp}}
		for i := 0; i < len(change); i += 2 {
			v.Set(change[i], change[i+1])
		}
		return v
	}
	for says, v := range map[string]url.Values{
		"Wait a few seconds":                sent("website_url", "http://spam"),
		"press the button again":            sent("form_started", ""),
		"more than a day ago":               sent("form_started", signed(now.Add(-25*time.Hour))),
		"has just been taken":               sent("slot", "1"),
		"Choose a time.":                    sent("slot", ""),
		"Write a name.":                     sent("name", " "),
		"That is not an email address.":     sent("email", "<script>"),
		"Write an email address, such as":   sent("email", ""),
		"at most 60 letters and figures":    sent("phone", strings.Repeat("0", 61)),
		"A note can be at most 1000":        sent("note", strings.Repeat("é", 1001)),
		"not booked yet. Write a name. Wri": sent("name", "", "email", ""),
	} {
		res := postTo(st, "/book/cut", v)
		page := res.Body.String()
		if res.Code != http.StatusUnprocessableEntity || !strings.Contains(page, says) || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %q", says, res.Code, res.Header().Get("Cache-Control"))
			continue
		}
		for _, box := range []string{"name", "email", "phone", "note"} {
			if got := filled(page, box); got != v.Get(box) {
				t.Errorf("%s: the box for the %s holds %q, not %q", says, box, got, v.Get(box))
			}
		}
		if chosen := strings.Contains(page, `value="`+slot+`" checked`); chosen != (v.Get("slot") == slot) {
			t.Errorf("%s: the time chosen is still chosen: %v", says, chosen)
		}
		if strings.Contains(page, "<script>") || strings.Contains(page, "<b>") {
			t.Errorf("%s: what was sent is in the page as markup", says)
		}
		if rep := a11y.Check("book", page); rep.Blocks() {
			t.Errorf("%s: the page is not usable by everybody: %+v", says, rep)
		}
	}
	// Each fault stands beside its box, and is tied to it.
	page := postTo(st, "/book/cut", sent("email", "zoe")).Body.String()
	if !regexp.MustCompile(`name="email"[^>]*aria-invalid="true" aria-describedby="book-email-wrong"[^>]*><span class="state-critical" id="book-email-wrong">That is not`).MatchString(page) || strings.Count(page, "aria-invalid") != 1 {
		t.Error("the address is not marked as what is wrong")
	}
	if busy, _ := book.Busy(*now, now.AddDate(0, 0, 60)); len(busy) != 0 {
		t.Fatalf("%d were booked", len(busy))
	}
	// The telephone is whatever tells a person how to ring.
	res := postTo(st, "/book/cut", sent())
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/book?booking=") {
		t.Fatalf("a telephone number with words after it: %d", res.Code)
	}
	// Pressed twice, it is one booking, and they are told that they have it.
	where := res.Header().Get("Location")
	if res = postTo(st, "/book/cut", sent()); res.Header().Get("Location") != where {
		t.Errorf("the same form sent twice: %d %s, not %s", res.Code, res.Header().Get("Location"), where)
	}
	if busy, _ := book.Busy(*now, now.AddDate(0, 0, 60)); len(busy) != 1 {
		t.Errorf("%d bookings from one form", len(busy))
	}
	// Somebody else was quicker: their words stay, and the time is not offered.
	page = postTo(st, "/book/cut", sent("name", "Bo")).Body.String()
	if !strings.Contains(page, "has just been taken") || filled(page, "name") != "Bo" || filled(page, "note") != sent().Get("note") || strings.Contains(page, `value="`+slot+`"`) {
		t.Error("the one who was too late has to write it all again")
	}
	// A time weeks along is on the page that comes back.
	later := regexp.MustCompile(`<a href="([^"]+)">Later dates`).FindStringSubmatch(page)
	if later == nil || !strings.HasPrefix(later[1], "/book?") {
		t.Fatalf("where later dates are: %v", later)
	}
	far := reSlot.FindStringSubmatch(getPage(st, html.UnescapeString(later[1])).Body.String())[1]
	if page = postTo(st, "/book/cut", sent("slot", far, "name", "")).Body.String(); !strings.Contains(page, `value="`+far+`" checked`) {
		t.Error("a time weeks along is chosen no more")
	}
	// And the address it was sent to leads back to the page.
	if res := getPage(st, "/book/cut"); res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/book?book=cut#book" {
		t.Errorf("opened again: %d %s", res.Code, res.Header().Get("Location"))
	}
	// A page that offers no bookings, and a service nobody offers, take none.
	for target, page := range map[string]string{"/book/cut": "index", "/book/colour": "book"} {
		if res := postTo(st, target, sent("page", page)); res.Code != 404 {
			t.Errorf("%s from %s: %d", target, page, res.Code)
		}
	}
}

// Two services on one page are two forms: a time pressed in the second is
// chosen there, and what became of a booking is said where it was made.
func TestTwoBookingSectionsOnOnePage(t *testing.T) {
	st, book, _, now := bookingSite(t)
	setup, _ := st.Bookings.Setup()
	setup.AtOnce = 2
	setup.Services = append(setup.Services, booking.Service{Name: "nails", Title: "Nail clipping", Minutes: 15})
	// A block of its own, so that one of the services is offered twice.
	part := func(service string) any {
		return map[string]any{"booking": map[string]any{"title": "Book " + service, "service": service}}
	}
	at := published(t, map[string]any{"index": map[string]any{"title": "Hart's Salon"},
		"book": map[string]any{"title": "Book", "sections": []any{part("cut"), part("nails"), part("nails")}}})
	st.Store = at.Store
	parts := func(page string) []string {
		return regexp.MustCompile(`<section [^>]*id="book`).Split(page, -1)[1:]
	}
	page := getPage(st, "/book").Body.String()
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(` id="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		if seen[m[1]] {
			t.Errorf("the id %s stands on the page twice", m[1])
		}
		seen[m[1]] = true
	}
	if rep := a11y.Check("book", page); rep.Blocks() {
		t.Fatalf("not usable by everybody: %+v", rep)
	}
	stamp := signed(*now)
	*now = now.Add(time.Minute)
	slot := reSlot.FindStringSubmatch(parts(page)[1])[1]
	v := url.Values{"page": {"book"}, "slot": {slot}, "name": {"Ann"}, "email": {"ann@"}, "form_started": {stamp}}
	wrong := parts(postTo(st, "/book/nails", v).Body.String())
	for i, says := range []bool{false, true, false} {
		if strings.Contains(wrong[i], "not booked yet") != says || (filled(wrong[i], "name") == "Ann") != says || strings.HasPrefix(wrong[i], `"`) != says {
			t.Errorf("section %d after a mistake in the second: said there is %v", i+1, !says)
		}
	}
	v.Set("email", "ann@example.com")
	loc := postTo(st, "/book/nails", v).Header().Get("Location")
	mine := parts(getPage(st, loc).Body.String())
	for i, says := range []bool{false, true, false} {
		if strings.Contains(mine[i], "You are booked") != says || strings.Contains(mine[i], `name="slot"`) == says || strings.HasPrefix(mine[i], `"`) != says {
			t.Errorf("section %d after a booking in the second: said there is %v", i+1, !says)
		}
	}
	// Later dates of one are not the other's, and lead to it.
	later := regexp.MustCompile(`<a href="([^"]+)">Later dates`).FindStringSubmatch(mine[2])[1]
	after := parts(getPage(st, html.UnescapeString(later)).Body.String())
	if !strings.HasPrefix(after[1], `"`) || strings.Contains(after[1], "Tuesday 3 November") || !strings.Contains(after[0], "Tuesday 3 November") {
		t.Error("later dates of the second move the first, or lead to it")
	}
	// A booking of something the page offers no more is still shown on it.
	gone := booking.Service{Name: "perm", Title: "Perm", Minutes: 60}
	x, token, err := book.Reserve(setup, gone, time.Date(2026, 11, 3, 11, 0, 0, 0, time.UTC), *now, booking.Details{Name: "Bo", Email: "bo@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	old := parts(getPage(st, "/book?booking="+x.ID+"."+token).Body.String())
	if !strings.Contains(old[0], "You are booked") || strings.Contains(old[0], "Haircut") || strings.Contains(old[1], "You are booked") {
		t.Error("a booking of something no longer offered is shown nowhere, or as something else")
	}
}

// The owner's feed is every booking's time and service, never who, and
// only for whoever holds its token.
func TestTheOwnersFeedShowsTimesNotNames(t *testing.T) {
	st, book, _, now := bookingSite(t)
	setup, _ := st.Bookings.Setup()
	setup.Feed = booking.FeedHash("secret-feed-token")
	cut, _ := setup.Service("cut")
	if _, _, err := book.Reserve(setup, cut, time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC), *now,
		booking.Details{Name: "Ann Example", Email: "ann@example.com"}); err != nil {
		t.Fatal(err)
	}
	feed := getPage(st, "/book/feed/secret-feed-token.ics")
	body, _ := io.ReadAll(feed.Body)
	if feed.Code != 200 || !strings.Contains(string(body), "SUMMARY:Booked: Haircut") || strings.Contains(string(body), "Ann") {
		t.Fatalf("the feed: %d\n%s", feed.Code, body)
	}
	if getPage(st, "/book/feed/wrong.ics").Code != 404 {
		t.Fatal("a feed for a wrong token")
	}
	setup.Feed = ""
	if getPage(st, "/book/feed/secret-feed-token.ics").Code != 404 {
		t.Fatal("a feed that was turned off still answers")
	}
}

// Paused, a page offers nothing, and a booking is refused.
func TestPausedBookingsTakeNone(t *testing.T) {
	st, _, _, _ := bookingSite(t)
	setup, _ := st.Bookings.Setup()
	slot := reSlot.FindStringSubmatch(getPage(st, "/book").Body.String())[1]
	setup.Paused = true
	if body := getPage(st, "/book").Body.String(); strings.Contains(body, `name="slot"`) || !strings.Contains(body, "not being taken") {
		t.Fatal("a paused site offers times")
	}
	if res := postTo(st, "/book/cut", url.Values{"page": {"book"}, "slot": {slot}}); res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("booking while paused: %d", res.Code)
	}
}

// A visitor's browser agent is offered the booking form as a tool, said in
// the setup's own words, which the visitor still submits; never the
// cancel button, and nothing while bookings are paused.
func TestABookingFormIsAToolForAVisitorsAgent(t *testing.T) {
	st, _, _, _ := bookingSite(t)
	body := getPage(st, "/book").Body.String()
	if !strings.Contains(body, `toolname="book-cut"`) || strings.Contains(body, "toolautosubmit") ||
		!strings.Contains(body, "Book Haircut, 45 minutes, £30") ||
		!strings.Contains(body, `toolparamdescription="The time to book`) {
		t.Fatalf("the booking form is not offered as a tool:\n%s", body)
	}
	setup, _ := st.Bookings.Setup()
	setup.Paused = true
	if strings.Contains(getPage(st, "/book").Body.String(), `toolname="book-cut"`) {
		t.Fatal("a paused site offers a booking tool")
	}
}

// A page for members takes bookings from whoever is signed in, and from
// nobody else. It showed the times, and answered the booking with "not found".
func TestAMembersPageTakesTheirBookings(t *testing.T) {
	st, book, _, now := bookingSite(t)
	theirs := published(t, map[string]any{
		"index": map[string]any{"title": "Hart's Salon"},
		"club": map[string]any{"title": "Club", MembersOnlyField: true, "sections": []any{
			map[string]any{"booking": map[string]any{"title": "Book a cut", "service": "cut"}}}},
	})
	theirs.Layouts, theirs.Name, theirs.Index, theirs.Bookings = st.Layouts, st.Name, "index", st.Bookings
	other, _ := memberSite(t, "open")
	theirs.Members = other.Members
	st = theirs

	stranger, v := &visitor{t: t, st: st, site: "same-origin"}, &visitor{t: t, st: st, site: "same-origin"}
	signUp(t, v, newDevice(t), "Ada", "")
	page := v.do(http.MethodGet, "/club", nil, "").Body.String()
	slot := reSlot.FindStringSubmatch(page)
	if slot == nil {
		t.Fatal("a member is shown no times")
	}
	read := signed(*now)
	*now = now.Add(time.Minute)
	send := url.Values{"page": {"club"}, "slot": {slot[1]}, "form_started": {read}, "name": {"Ada"}, "email": {"ada"}}
	if w := v.form("/book/cut", send); !strings.Contains(w.Body.String(), `value="ada"`) {
		t.Errorf("a mistake is not shown on their page: %d", w.Code)
	}
	send.Set("email", "ada@example.org")
	if w := stranger.form("/book/cut", send); w.Code == http.StatusSeeOther {
		t.Error("somebody not signed in booked on a page for members")
	}
	w := v.form("/book/cut", send)
	made := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(made, "/club?booking=") {
		t.Fatalf("a member's booking: %d %s", w.Code, made)
	}
	if all, err := book.List(*now, now.AddDate(0, 1, 0)); err != nil || len(all) != 1 {
		t.Fatalf("%v %v", all, err)
	}
	made, _, _ = strings.Cut(made, "#")
	if page := v.do(http.MethodGet, made, nil, "").Body.String(); !strings.Contains(page, "You are booked") {
		t.Error("they are not shown what they booked")
	}
}
