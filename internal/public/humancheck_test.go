// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/render"
)

// humanCase is one thing a sender can put in the two fields a page this
// server rendered carries: the field nobody sees, and when the page was
// read, relative to the clock of the route that answers.
type humanCase struct {
	what     string
	honeypot string
	stamp    func(what string, now time.Time) string
	// want is what every route makes of it: "spam", refused and told to
	// the shield; "person", taken; or "yesterday", a page opened more than
	// a day ago, which each route answers its own way.
	want string
}

// signed is the stamp a site given no key of its own signs a page served
// at at with, as every site in these tests is (Site.StampKey).
func signed(what string, at time.Time) string { return form.Stamp(ownStampKey(), what, at) }

func ago(d time.Duration) func(string, time.Time) string {
	return func(what string, now time.Time) string { return signed(what, now.Add(-d)) }
}

var humanCases = []humanCase{
	{"a filled-in honeypot", "http://buy.example", ago(time.Minute), "spam"},
	{"a honeypot of spaces", "   ", ago(time.Minute), "person"},
	{"no stamp", "", func(string, time.Time) string { return "" }, "spam"},
	{"a stamp that is not a number", "", func(string, time.Time) string { return "soon" }, "spam"},
	{"a stamp of a second ago", "", ago(time.Second), "spam"},
	{"a stamp from the future", "", ago(-time.Minute), "spam"},
	{"a stamp of two seconds ago", "", ago(2 * time.Second), "person"},
	{"a stamp of a minute ago", "", ago(time.Minute), "person"},
	{"a stamp in spaces", "", func(what string, now time.Time) string { return " " + ago(time.Minute)(what, now) + " " }, "person"},
	{"a stamp of a day ago", "", ago(24 * time.Hour), "person"},
	{"a stamp of a day and a minute ago", "", ago(24*time.Hour + time.Minute), "yesterday"},
	// The time alone, as a script writes it without loading the page: it
	// passed every check while the stamp was a number the sender sent back.
	{"a stamp given for another form", "", func(what string, now time.Time) string { return ago(time.Minute)(what+"-other", now) }, "spam"},
	{"a stamp the sender wrote", "", func(_ string, now time.Time) string { return fmt.Sprint(now.Add(-time.Minute).Unix()) }, "spam"},
}

// humanRoute sends one case to one route and says what it made of it.
type humanRoute func(t *testing.T, c humanCase, i int) string

// The form, a booking and the newsletter's sign-up refuse the same scripts
// and take the same people.
//
// Each made the two checks a page this server rendered lets it make in a
// copy of its own, so a change to one (what a stamp may look like, how
// quickly a person reads) would have reached one route and not the
// others. They are form.CheckHuman now; this pins that the three still
// answer alike, and that each still tells the shield under its own name.
func TestTheFormTheBookingAndTheSignUpRefuseTheSameScripts(t *testing.T) {
	for name, route := range map[string]humanRoute{
		"the form": formRoute, "a booking": bookingRoute, "the sign-up": signUpRoute,
	} {
		for i, c := range humanCases {
			want := c.want
			if want == "yesterday" {
				continue // TestAPageOpenedYesterdayIsTreatedAsEachRouteAlwaysTreatedIt
			}
			if got := route(t, c, i); got != want {
				t.Errorf("%s made %q of %s, not %q", name, got, c.what, want)
			}
		}
	}
}

// A page opened more than a day ago is answered as each route always
// answered it. The form says the questions may have changed and a booking
// asks for a time again, neither told to the shield, because a person who
// left a tab open is not a script. The sign-up takes it: a page with a
// sign-up in its footer is cached, and an old one is still somebody's page.
func TestAPageOpenedYesterdayIsTreatedAsEachRouteAlwaysTreatedIt(t *testing.T) {
	var c humanCase
	for _, hc := range humanCases {
		if hc.want == "yesterday" {
			c = hc
		}
	}
	for name, want := range map[string]string{
		"the form": "opened more than a day ago", "a booking": "old", "the sign-up": "person",
	} {
		route := map[string]humanRoute{"the form": formRoute, "a booking": bookingRoute, "the sign-up": signUpRoute}[name]
		if got := route(t, c, 0); got != want {
			t.Errorf("%s made %q of a page opened yesterday, not %q", name, got, want)
		}
	}
}

// formRoute posts the contact form, on a clock the test holds, as the
// booking and the sign-up are posted. On the real clock a second ticking
// over between stamping the page and the route reading the time made a
// second ago two, and the case was answered as a person's.
func formRoute(t *testing.T, c humanCase, _ int) string {
	st, fs := withForm(t)
	now := time.Now()
	st.Forms.Now = func() time.Time { return now }
	heard := tellingTheShield(st)
	v := good()
	v.Set(form.Honeypot, c.honeypot)
	v.Set(form.StampField, c.stamp("/form/contact", now))
	w := post(t, st, "/form/contact", v)
	switch subs, _ := fs.List("contact"); {
	case len(*heard) == 1 && (*heard)[0].kind == FormSpam && (*heard)[0].subject == "contact" && len(subs) == 0:
		return "spam"
	case len(*heard) > 0:
		return fmt.Sprintf("told %v", *heard)
	case len(subs) == 1:
		return "person"
	case strings.Contains(w.Body.String(), "opened more than a day ago"):
		return "opened more than a day ago"
	}
	return fmt.Sprintf("answered %d: %s", w.Code, w.Body.String())
}

var reBookSlot = regexp.MustCompile(`name="slot" id="slot-[^"]+" value="(\d+)"`)

// bookingRoute books a haircut, a different free time each case.
func bookingRoute(t *testing.T, c humanCase, i int) string {
	st, _, _, now := bookingSite(t)
	heard := tellingTheShield(st)
	slots := reBookSlot.FindAllStringSubmatch(getPage(st, "/book").Body.String(), -1)
	if len(slots) <= i {
		t.Fatalf("only %d times are offered", len(slots))
	}
	w := postTo(st, "/book/cut", url.Values{"page": {"book"}, "slot": {slots[i][1]}, "name": {"Ann Example"},
		"email": {"ann@example.com"}, form.Honeypot: {c.honeypot}, form.StampField: {c.stamp("/book/cut", *now)}})
	loc := w.Header().Get("Location")
	switch {
	case len(*heard) == 1 && (*heard)[0].kind == FormSpam && (*heard)[0].subject == "booking:cut" &&
		strings.Contains(loc, "booking_error=refused"):
		return "spam"
	case len(*heard) > 0:
		return fmt.Sprintf("told %v", *heard)
	case strings.Contains(loc, "booking_error=old"):
		return "old"
	case w.Code == http.StatusSeeOther && strings.Contains(loc, "booking=") && !strings.Contains(loc, "booking_error"):
		return "person"
	}
	return fmt.Sprintf("answered %d %s", w.Code, loc)
}

// signUpRoute signs an address up to the newsletter.
func signUpRoute(t *testing.T, c humanCase, i int) string {
	rig := newsletterSite(t)
	heard := tellingTheShield(rig.st)
	w := postTo(rig.st, "/newsletter/subscribe", url.Values{"page": {"news"}, "email": {fmt.Sprintf("ann%d@example.com", i)},
		form.Honeypot: {c.honeypot}, form.StampField: {c.stamp("/newsletter/subscribe", *rig.now)}})
	loc := w.Header().Get("Location")
	switch {
	case len(*heard) == 1 && (*heard)[0].kind == FormSpam && (*heard)[0].subject == "newsletter:signup" &&
		strings.Contains(loc, "newsletter_error=refused"):
		return "spam"
	case len(*heard) > 0:
		return fmt.Sprintf("told %v", *heard)
	case strings.Contains(loc, "newsletter=sent"):
		return "person"
	}
	return fmt.Sprintf("answered %d %s", w.Code, loc)
}

// The page somebody had open while the site was updated carries a stamp that
// does not say what it is for. No route takes it, none calls it a script's,
// and each asks for the thing to be sent again.
func TestAPageOpenDuringAnUpdateIsAskedToBeSentAgain(t *testing.T) {
	c := humanCase{"a stamp from before the update", "", func(_ string, now time.Time) string {
		return signed("", now.Add(-time.Minute))
	}, ""}
	if got := formRoute(t, c, 0); !strings.Contains(got, "answered 422") || !strings.Contains(got, "send it once more") {
		t.Errorf("the form: %s", got)
	}
	if got := bookingRoute(t, c, 0); got != "old" {
		t.Errorf("a booking: %s", got)
	}
	if got := signUpRoute(t, c, 0); !strings.Contains(got, "newsletter_error=old") {
		t.Errorf("the sign-up: %s", got)
	}
	for _, m := range []map[string]string{bookingErrors, newsletterProblems} {
		if !strings.Contains(m["old"], "again") {
			t.Errorf("an old page is told %q", m["old"])
		}
	}
}

// One page with a form, a sign-up and a booking: each carries its own stamp,
// taken where it is sent and nowhere else, and written by layouts that ask for
// the same {{ stamp }} in all of them.
func TestEachFormOnAPageHasItsOwnStamp(t *testing.T) {
	st := New(nil, render.Layouts{})
	layout := `<body><FORM method=post action="/form/contact"><input name="form_started" value="{{ stamp }}"></FORM>
<form method="post" action="/newsletter/subscribe"><input name="form_started" value="{{ stamp }}"></form>
<form action='/book/cut?x=1' data-a="1>0" method="post"><input name="form_started" value="{{ stamp }}"></form>
<input name="form_started" form="first" value="{{ stamp }}"></body>`
	at := time.Now().Add(-time.Minute)
	html, stamps, err := st.render(layout, map[string]any{"stamp": st.stamp("", at)}, "/about")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/form/contact", "/newsletter/subscribe", "/book/cut", "/form/contact"}
	if len(stamps) != len(want) {
		t.Fatalf("%d stamps on a page with %d: %s", len(stamps), len(want), html)
	}
	for i, to := range want {
		if stamps[i] != signed(to, at) || strings.Count(html, `value="`+stamps[i]+`"`) == 0 {
			t.Errorf("the stamp for %s is %q", to, stamps[i])
		}
		for _, other := range want {
			if err := form.CheckHuman(other, "", stamps[i], ownStampKey(), time.Now(), form.OldestPage); (err == nil) != (to == other) {
				t.Errorf("the stamp of %s sent to %s: %v", to, other, err)
			}
		}
	}
	if st.drawnTag(html, stamps) != st.drawnTag(strings.ReplaceAll(html, stamps[0], ""), stamps[1:]) {
		t.Error("the page's tag changes with its stamps")
	}
	// A static copy's is a time alone, and stays one.
	if html, stamps, _ := st.render(layout, map[string]any{"stamp": "7"}, "/about"); len(stamps) != 0 || strings.Count(html, `value="7"`) != 4 {
		t.Errorf("a copy was signed: %s", html)
	}
}
