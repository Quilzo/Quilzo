// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letters

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/business"
)

var (
	london, _ = time.LoadLocation("Europe/London")
	noon      = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	on        = Setup{On: true, Since: noon.Add(-time.Hour)}
)

func visit(id string, made, start time.Time) About {
	return About{ID: id, What: "Haircut", Made: made, Start: start, End: start.Add(45 * time.Minute), Name: "Ann", Email: id + "@example.com", Look: "https://hair.example/book?booking=x"}
}

var never = Known{Sent: func(string, string) bool { return false }}

func sent(kind string, ids ...string) Known {
	return Known{Sent: func(k, id string) bool { return k == kind && slices.Contains(ids, id) }}
}

func kinds(due []Due) string {
	var out []string
	for _, d := range due {
		out = append(out, d.Kind+" "+d.About.ID)
	}
	return strings.Join(out, ", ")
}

// Each letter goes in its time, and in no other.
func TestWhenEachLetterGoes(t *testing.T) {
	a := visit("a", noon, time.Date(2026, 12, 18, 14, 0, 0, 0, london))
	order := About{ID: "o", Order: true, What: "Mug", Price: "£12.00", Made: noon, Email: "o@example.com"}
	off := a
	off.ID, off.Cancelled = "c", noon.Add(time.Hour)
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, london) }
	for _, c := range []struct {
		now  time.Time
		what About
		want string
	}{
		{noon, a, "booked a"}, {noon.Add(23 * time.Hour), a, "booked a"}, {noon.Add(25 * time.Hour), a, ""},
		{at(17, 9), a, ""}, {at(17, 10), a, "before a"}, {at(17, 23), a, "before a"}, {at(18, 0), a, ""}, {at(18, 9), a, ""},
		{at(19, 9), a, ""}, {at(19, 10), a, "thanks a"}, {at(24, 9), a, "thanks a"}, {at(24, 11), a, ""},
		{noon, off, ""}, {noon.Add(time.Hour), off, "cancelled c"}, {at(17, 10), off, ""}, {at(19, 10), off, ""},
		// A bank may take days to pay.
		{noon, order, "paid o"}, {noon.Add(49 * time.Hour), order, "paid o"}, {at(21, 10), order, "paid o"}, {at(27, 10), order, "paid o"},
		{at(28, 13), order, "thanks o"}, {at(31, 13), order, "thanks o"}, {at(31, 13).AddDate(0, 0, 11), order, ""},
	} {
		if got := kinds(on.Due([]About{c.what}, london, c.now, never)); got != c.want {
			t.Errorf("at %s: %q, not %q", c.now.In(london).Format("2 Jan 15:04"), got, c.want)
		}
	}
	// Booked after the morning before: the first letter was enough.
	late := visit("l", at(17, 11), a.Start)
	if got := kinds(on.Due([]About{late}, london, at(18, 9), sent(Booked, "l"))); got != "" {
		t.Errorf("somebody who booked an hour ago is reminded: %s", got)
	}
	// What came before they were switched on is left alone, and a visit that
	// was still to come is not.
	old := visit("p", noon.Add(-48*time.Hour), a.Start)
	if got := kinds(on.Due([]About{old}, london, noon, never)); got != "" {
		t.Errorf("an old booking is told of: %s", got)
	}
	if got := kinds(on.Due([]About{old}, london, at(17, 10), never)); got != "before p" {
		t.Errorf("a visit booked before is not reminded: %q", got)
	}
	past := visit("q", noon.Add(-96*time.Hour), noon.Add(-72*time.Hour))
	if got := kinds(on.Due([]About{past}, london, noon, never)); got != "" {
		t.Errorf("a visit before they were switched on is asked about: %s", got)
	}
	if got := (Setup{}).Due([]About{a}, london, noon, never); got != nil {
		t.Errorf("off, and sends %v", got)
	}
	quiet, err := on.With(Booked, Own{Off: true}, noon)
	if err != nil || kinds(quiet.Due([]About{a}, london, noon, never)) != "" {
		t.Errorf("one that is off is sent: %v", err)
	}
	if got := kinds(on.Due([]About{a}, london, noon, sent(Booked, "a"))); got != "" {
		t.Errorf("sent twice: %s", got)
	}
	for _, c := range []struct{ now, want time.Time }{{noon, at(17, 10)}, {at(17, 10), at(19, 10)}} {
		if next, ok := on.Next([]About{a}, london, c.now); !ok || !next.Equal(c.want) {
			t.Errorf("after %s the next is %s", c.now, next)
		}
	}
	if _, ok := on.Next([]About{a}, london, at(19, 10)); ok {
		t.Error("something is due when nothing is")
	}
}

// Many bookings in a stranger's name do not become many letters.
func TestOneAddressIsNotWrittenToAgainAndAgain(t *testing.T) {
	var all []About
	for i := range 20 {
		a := visit(fmt.Sprint("n", i), noon.Add(time.Duration(i)*time.Second), noon.Add(100*time.Hour))
		a.Email = "Victim@example.com"
		all = append(all, a)
	}
	if n := len(on.Due(all, london, noon.Add(time.Minute), never)); n != PerAddress {
		t.Errorf("%d letters to one address", n)
	}
}

// Somebody who comes every week is asked how it was once, and somebody who
// said no more is not asked at all.
func TestWhoIsAskedHowItWas(t *testing.T) {
	first, second := visit("a", noon, noon.Add(24*time.Hour)), visit("b", noon, noon.Add(48*time.Hour))
	second.Email = "A@example.com"
	all, now := []About{first, second}, noon.Add(100*time.Hour)
	if got := kinds(on.Due(all, london, now, never)); got != "thanks a" {
		t.Errorf("both due: %q", got)
	}
	if got := kinds(on.Due(all, london, now, sent(Thanks, "a"))); got != "" {
		t.Errorf("asked again: %q", got)
	}
	k := never
	k.Stopped = func(who string) bool { return who == first.Email }
	if got := kinds(on.Due(all[:1], london, now, k)); got != "" {
		t.Errorf("asked after saying no: %q", got)
	}
	// Only the asking stops: what they booked they are still told of.
	if got := kinds(on.Due(all[:1], london, noon, k)); got != "booked a" {
		t.Errorf("not told of what they booked: %q", got)
	}
}

// Nothing somebody types can reach a stranger but a name.
func TestWhoIsSpokenTo(t *testing.T) {
	for in, want := range map[string]string{
		"Ann": "Hello Ann,", "  Ann   Smith ": "Hello Ann Smith,", "J. R. O’Neil-Smith": "Hello J. R. O’Neil-Smith,", "राम बहादुर": "Hello राम बहादुर,", "José": "Hello José,",
		"": "Hello,", "visit evil.com": "Hello,", "evil.com": "Hello,", "http://x": "Hello,", "win 500": "Hello,", "a@b.c": "Hello,", "Ann\nBcc: x": "Hello,",
		"You have won a very large prize": "Hello,", "<b>Ann</b>": "Hello,", "call evil.": "Hello,", strings.Repeat("a", 41): "Hello,",
	} {
		if got := Greeting(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	a := visit("a", noon, noon.Add(72*time.Hour))
	a.Name = "Cheap pills at evil.example/x"
	for _, k := range Kinds {
		l := on.Write(k.Key, a, From{Name: "Hair", Base: "https://hair.example"}, Links{Say: "https://hair.example/say/x", Stop: "https://hair.example/say/stop"})
		if strings.Contains(l.Text+l.HTML+l.Subject, "evil") {
			t.Errorf("%s carries what was typed", k.Key)
		}
	}
}

func TestWhatALetterSays(t *testing.T) {
	f := From{Name: "Ann's Hair & Co", Base: "https://hair.example", Zone: london, Accent: "#aa3300",
		Business: &business.Details{Reach: business.Visit, Street: "4 Mill Lane", Town: "Leeds", Country: "GB", Phone: "+44 113 496 0000", Map: "https://g.page/r/x/review"}}
	a := visit("a", noon, time.Date(2026, 12, 18, 14, 0, 0, 0, london))
	l := on.Write(Booked, a, f, Links{Stop: "https://hair.example/stop"})
	if l.Subject != "Booked: Haircut, Friday 18 December at 14:00" {
		t.Errorf("subject %q", l.Subject)
	}
	for _, w := range []string{"Hello Ann,", "Haircut is booked for Friday 18 December at 14:00.", "4 Mill Lane, Leeds, United Kingdom", "See it, or cancel it: https://hair.example/book?booking=x", "because of your booking with Ann's Hair & Co", "+44 113 496 0000"} {
		if !strings.Contains(l.Text, w) {
			t.Errorf("%q is not in\n%s", w, l.Text)
		}
	}
	if strings.Contains(l.Text, "/stop") {
		t.Error("a letter about a booking offers to stop letters that ask how it was")
	}
	if !strings.Contains(l.HTML, "background:#aa3300") || !strings.Contains(l.HTML, "Ann&#39;s Hair &amp; Co") {
		t.Errorf("html:\n%s", l.HTML)
	}
	l = on.Write(Thanks, a, f, Links{Say: "https://hair.example/say/x", Stop: "https://hair.example/stop"})
	if i, j := strings.Index(l.Text, "Say it on Google: https://g.page/r/x/review"), strings.Index(l.Text, "https://hair.example/say/x"); i < 0 || j < i || !strings.Contains(l.Text, "/stop") {
		t.Errorf("thanks:\n%s", l.Text)
	}
	// With nothing said about the business, nothing is left hanging.
	l = on.Write(Before, a, From{Name: "Hair", Base: "https://hair.example"}, Links{})
	if strings.Contains(l.Text, "{") || strings.Contains(l.Text, "\n\n\n") {
		t.Errorf("a gap is left:\n%s", l.Text)
	}
	f.Business.Country = "US"
	if l = on.Write(Before, a, f, Links{}); l.Subject != "Tomorrow: Haircut, 2 pm" {
		t.Errorf("subject %q", l.Subject)
	}
	order := About{ID: "o", Order: true, Price: "£12.00", Made: noon}
	if l = on.Write(Paid, order, f, Links{}); !strings.Contains(l.Text, "order for your order") && !strings.Contains(l.Text, "£12.00") {
		t.Errorf("paid:\n%s", l.Text)
	}
}

func TestALetterInItsOwnersWords(t *testing.T) {
	s, err := on.With(Booked, Own{Subject: " See  you, {what} ", Words: "Lovely.\r\n\r\n{where}"}, noon)
	if err != nil {
		t.Fatal(err)
	}
	if l := s.Write(Booked, visit("a", noon, noon), From{Name: "H"}, Links{}); l.Subject != "See you, Haircut" || !strings.Contains(l.Text, "Lovely.") {
		t.Errorf("%+v", l)
	}
	for _, sh := range s.Shown() {
		if sh.Changed != (sh.Key == Booked) || sh.Subject == "" || sh.Words == "" {
			t.Errorf("%+v", sh)
		}
	}
	// The usual words are not kept as somebody's own.
	usual, _ := kindOf(Booked)
	if s, err = s.With(Booked, Own{Subject: usual.Subject, Words: usual.Words}, noon); err != nil || s.Own != nil {
		t.Errorf("%+v %v", s, err)
	}
	for kind, o := range map[string]Own{"nothing": {}, Booked: {Words: "It cost {price}"}, Paid: {Words: "at {when}"}, Thanks: {Words: "on {when}"}, Before: {Subject: strings.Repeat("x", MaxSubject+1)}, Cancelled: {Words: "{whta}"}} {
		if _, err := on.With(kind, o, noon); err == nil {
			t.Errorf("%s: %+v was taken", kind, o)
		}
	}
	if _, err := on.With(Booked, Own{Words: "a { b } {} {not a mark}"}, noon); err != nil {
		t.Errorf("braces that are no mark: %v", err)
	}
	for _, k := range Kinds {
		if m := unknownMark(k, k.Subject+k.Words); m != "" {
			t.Errorf("the usual %s says %s", k.Key, m)
		}
	}
	for _, bad := range []string{``, `{"on":true,"own":{"x":{}}}`, `{"loud":true}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}

// Noted before it goes, tried again when the server would not take it, and
// never sent twice.
func TestEachIsSentOnce(t *testing.T) {
	s := Sent{Dir: t.TempDir()}
	n := 0
	send := func(err error) func() error { return func() error { n++; return err } }
	if s.Has(Booked, "a", noon) {
		t.Fatal("sent before it was")
	}
	if err := s.Send(Booked, "a", noon, send(nil)); err != nil || !s.Has(Booked, "a", noon) || s.Has(Before, "a", noon) || s.Has(Booked, "b", noon) {
		t.Errorf("%v", err)
	}
	away := errors.New("away")
	at := noon
	for i := range MaxTries {
		if s.Has(Booked, "b", at) {
			t.Fatalf("given up after %d", i)
		}
		if err := s.Send(Booked, "b", at, send(away)); !errors.Is(err, away) || !s.Has(Booked, "b", at.Add(time.Minute)) {
			t.Errorf("try %d: %v", i, err)
		}
		// After a quarter of an hour, then twice as long each time.
		wait := []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 2 * time.Hour, 2 * time.Hour, 2 * time.Hour, 0}[i]
		if when, ok := s.Later(Booked, "b"); ok != (i < MaxTries-1) || ok && !when.Equal(at.Add(wait)) {
			t.Errorf("after try %d: again at %v, %v", i, when, ok)
		}
		if i < MaxTries-1 && !s.Has(Booked, "b", at.Add(wait-time.Second)) {
			t.Errorf("tried again too soon after %d", i)
		}
		at = at.Add(wait)
	}
	if !s.Has(Booked, "b", at.Add(time.Hour)) {
		t.Error("it is tried for ever")
	}
	// The program stopped between the note and the answer.
	if err := s.write(Booked, "c", note{At: noon, Tries: 1}); err != nil || !s.Has(Booked, "c", at) {
		t.Error("one that may have gone is sent again")
	}
	if gone, failed := s.Counts(noon.Add(-time.Minute)); gone[Booked] != 1 || failed[Booked] != 1 {
		t.Errorf("%v %v", gone, failed)
	}
	if got := s.Expire(noon.Add(Keep + 24*time.Hour)); got != 3 || s.Has(Booked, "a", noon) {
		t.Errorf("%d let go", got)
	}
	if err := os.WriteFile(s.path(Booked, "a"), []byte("{"), 0o600); err != nil || !s.Has(Booked, "a", noon) {
		t.Error("one nobody can read is sent again")
	}
}

// Nobody is asked how it was who never came, or who came or bought before
// letters were switched on; and somebody who books and cancels all day under
// another's address does not fill it.
func TestWhoIsNotWrittenTo(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, london) }
	missed := visit("m", noon, at(18, 14))
	missed.Missed = true
	past := visit("p", noon.AddDate(0, 0, -5), noon.Add(-3*time.Hour))
	order := About{ID: "o", Order: true, What: "Mug", Made: noon.AddDate(0, 0, -5), Email: "o@example.com"}
	for _, c := range []struct {
		a   About
		now time.Time
	}{{missed, at(19, 10)}, {past, at(15, 10)}, {order, at(16, 11)}} {
		if got := kinds(on.Due([]About{c.a}, london, c.now, never)); got != "" {
			t.Errorf("%s is written to: %s", c.a.ID, got)
		}
	}
	// Booked before they were on and called off after: told.
	old := visit("c", noon.AddDate(0, 0, -5), at(18, 14))
	old.Cancelled = noon.Add(time.Hour)
	if got := kinds(on.Due([]About{old}, london, noon.Add(2*time.Hour), never)); got != "cancelled c" {
		t.Errorf("nobody tells them it is off: %q", got)
	}
	var many []About
	for i := range 8 {
		a := visit(string(rune('a'+i)), noon.Add(time.Duration(i)*time.Minute), at(18, 9+i))
		a.ByThem = true
		a.Email = "victim@example.com"
		many = append(many, a)
	}
	if got := on.Due(many, london, at(17, 10), never); len(got) != PerAddress {
		t.Errorf("%d reminders to one address", len(got))
	}
	for i := range many {
		many[i].Cancelled = noon.Add(time.Hour)
	}
	if got := on.Due(many, london, noon.Add(2*time.Hour), never); len(got) != PerAddress {
		t.Errorf("%d letters that it is off to one address", len(got))
	}
	// Called off by the business, each is told of; and somebody who comes on
	// several days is reminded of each.
	for i := range many {
		many[i].ByThem = false
	}
	if got := on.Due(many, london, noon.Add(2*time.Hour), never); len(got) != len(many) {
		t.Errorf("%d of %d are told that it is off", len(got), len(many))
	}
	for i := range many {
		many[i].Cancelled, many[i].Start = time.Time{}, at(18, 14).AddDate(0, 0, i)
	}
	for i := range many {
		if got := kinds(on.Due(many, london, at(17, 10).AddDate(0, 0, i), sent(Thanks))); !strings.Contains(got, "before "+many[i].ID) {
			t.Errorf("not reminded of visit %d: %q", i, got)
		}
	}
}

// A bank may take a week to pay, and what they bought is posted after that:
// they are asked a week after they were told, and never in the same breath.
func TestASlowPaymentIsAskedAboutLater(t *testing.T) {
	order := About{ID: "o", Order: true, What: "Mug", Price: "£12.00", Made: noon, Email: "o@example.com"}
	for _, c := range []struct{ told, asked time.Duration }{{time.Hour, 7}, {8 * 24 * time.Hour, 15}} {
		k := sent(Paid, "o")
		k.Tried = func(kind, id string) time.Time {
			if kind == Paid && id == "o" {
				return noon.Add(c.told)
			}
			return time.Time{}
		}
		day := time.Date(2026, 12, 14+int(c.asked), 9, 0, 0, 0, london)
		if got := kinds(on.Due([]About{order}, london, day, k)); got != "" {
			t.Errorf("told after %s, and asked too soon: %q", c.told, got)
		}
		if got := kinds(on.Due([]About{order}, london, day.Add(time.Hour), k)); got != "thanks o" {
			t.Errorf("told after %s, and never asked: %q", c.told, got)
		}
	}
	// Asked about something else lately, whatever is known of what that was.
	k := sent(Paid, "o")
	k.Asked = func(a About) bool { return a.ID == "o" }
	if got := kinds(on.Due([]About{order}, london, noon.AddDate(0, 0, 8), k)); got != "" {
		t.Errorf("a regular is asked every time: %q", got)
	}
}

// One letter switched on again is about what comes after, like all of them.
func TestALetterSwitchedOnAgainStartsThere(t *testing.T) {
	order := About{ID: "o", Order: true, What: "Mug", Price: "£12.00", Made: noon, Email: "o@example.com"}
	s, err := on.With(Paid, Own{Off: true}, noon)
	if err != nil {
		t.Fatal(err)
	}
	later := noon.AddDate(0, 0, 6)
	if s, err = s.With(Paid, Own{}, later); err != nil {
		t.Fatal(err)
	}
	if got := kinds(s.Due([]About{order}, london, later, never)); strings.Contains(got, "paid") {
		t.Errorf("everybody of the last weeks is written to: %q", got)
	}
	// Its words changed since, it is still so.
	if s, err = s.With(Paid, Own{Words: "Thank you."}, later.Add(time.Hour)); err != nil || !s.Own[Paid].From.Equal(later) {
		t.Errorf("%+v %v", s.Own, err)
	}
	order.Made = later.Add(time.Minute)
	if got := kinds(s.Due([]About{order}, london, later.Add(time.Hour), never)); got != "paid o" {
		t.Errorf("one bought since: %q", got)
	}
	if s.Shown()[3].Off {
		t.Error("still shown as off")
	}
}

// Somebody written down by the business may have no page to cancel on, and the
// words say to cancel it below.
func TestALetterWithNoLinkSaysHowToCancel(t *testing.T) {
	a := visit("a", noon, noon.AddDate(0, 0, 3))
	for _, kind := range []string{Booked, Before} {
		for look, says := range map[string]bool{"": true, a.Look: false} {
			b := a
			b.Look = look
			if l := on.Write(kind, b, From{Name: "Hair"}, Links{}); strings.Contains(l.Text, "answer this letter") != says || strings.Contains(l.HTML, "answer this letter") != says {
				t.Errorf("%s with the link %q:\n%s", kind, look, l.Text)
			}
		}
	}
}
