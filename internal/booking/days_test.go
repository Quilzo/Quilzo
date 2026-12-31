// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/business"
)

// labels are the times of a day that a service can start at, "" for none.
func labels(t *testing.T, s *Setup, svc Service, busy []Busy, day string) string {
	t.Helper()
	days, err := Free(s, svc, busy, monday)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.Date != day {
			continue
		}
		var out []string
		for _, sl := range d.Slots {
			if !Offered(s, svc, busy, monday, sl.Start) {
				t.Errorf("%s at %s is offered and cannot be booked", day, sl.Label)
			}
			out = append(out, sl.Label)
		}
		return strings.Join(out, " ")
	}
	return ""
}

func at(day, clock string) time.Time {
	loc, _ := time.LoadLocation("Europe/London")
	t, err := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, loc)
	if err != nil {
		panic(err)
	}
	return t
}

// taken is a booking on a day, in minutes, with what is left after it.
func taken(day, clock string, minutes, after int) Busy {
	start := at(day, clock)
	return Busy{Service: "nails", Start: start, Minutes: minutes, Until: start.Add(time.Duration(minutes+after) * time.Minute)}
}

// A day that the business's details close is closed here too, and one they
// give other hours has those: the contact page and the calendar said two
// things of one day.
func TestTheBusinessesOwnDaysGovernTheCalendar(t *testing.T) {
	s := salon()
	cut, _ := s.Service("cut")
	d, err := (business.Details{Reach: business.Visit}).With(map[string]string{
		"special": "2026-11-03: closed\n2026-11-10: 10-12\n2026-11-12: 9:00-10:00\n2026-11-17 to 2026-11-24: closed\n2026-12-01: 20:00-02:00\n2026-11-07: 9-12"})
	if err != nil {
		t.Fatal(err)
	}
	s.Follow(&d)
	for day, want := range map[string]string{
		"2026-11-03": "", "2026-11-10": "10:00 11:00", "2026-11-12": "09:00", "2026-11-17": "", "2026-11-24": "",
		"2026-12-01": "20:00 21:00 22:00 23:00",
		// Closed here is closed, whatever is said there.
		"2026-11-07": "",
		"2026-12-08": "09:00 10:00 11:00 13:00 14:00 15:00 16:00",
	} {
		if got := labels(t, s, cut, nil, day); got != want {
			t.Errorf("%s offers %q, not %q", day, got, want)
		}
	}
	if Offered(s, cut, nil, monday, at("2026-11-03", "09:00")) {
		t.Error("a day the business is closed can be booked by somebody who asks for it")
	}
	// They are the business's, and never kept with the setup.
	if b, _ := json.Marshal(s); strings.Contains(string(b), "2026-11-10") {
		t.Errorf("kept: %s", b)
	}
	s.Follow(nil)
	if labels(t, s, cut, nil, "2026-11-03") == "" {
		t.Error("a day that is not special any more stays closed")
	}
}

// After a booking the times go on from its end. With fixed steps, a quarter of
// an hour at nine took a long appointment away with it.
func TestAShortBookingDoesNotWasteTheDay(t *testing.T) {
	s := &Setup{Zone: "Europe/London", Week: map[string][]Span{"tue": {{"09:00", "17:30"}}}}
	groom := Service{Name: "groom", Title: "Full groom", Minutes: 120, Buffer: 15}
	for want, busy := range map[string][]Busy{
		"09:00 11:15 13:30": nil,
		"09:15 11:30 13:45": {taken("2026-11-03", "09:00", 15, 0)},
		"09:00 11:45 14:00": {taken("2026-11-03", "11:30", 15, 0)},
		"09:20 11:35 13:50": {taken("2026-11-03", "09:00", 15, 2)}, // on to the next five minutes
		"15:00":             {taken("2026-11-03", "09:00", 120, 0), taken("2026-11-03", "12:00", 180, 0)},
		"":                  {taken("2026-11-03", "09:00", 480, 0)},
	} {
		if got := labels(t, s, groom, busy, "2026-11-03"); got != want {
			t.Errorf("around %d bookings, %q and not %q", len(busy), got, want)
		}
	}
}

// Somebody else's booking moves what is offered after it. A time that a
// visitor was shown before that, and that is still free, is theirs.
func TestATimeSomebodyWasShownIsTheirsWhileItIsFree(t *testing.T) {
	s := &Setup{Zone: "Europe/London", NoticeHours: 2, Week: map[string][]Span{"tue": {{"09:00", "17:30"}}}}
	groom := Service{Name: "groom", Title: "Full groom", Minutes: 120, Buffer: 15}
	busy := []Busy{taken("2026-11-03", "09:00", 15, 0)}
	if labels(t, s, groom, busy, "2026-11-03") != "09:15 11:30 13:45" || !Offered(s, groom, busy, monday, at("2026-11-03", "11:15")) {
		t.Error("11:15 was shown, is free, and is refused")
	}
	for why, when := range map[string]time.Time{
		"taken": at("2026-11-03", "08:00"), "past the hours": at("2026-11-03", "16:00"), "no five minutes": at("2026-11-03", "11:17"),
		"seconds in it": at("2026-11-03", "11:15").Add(time.Second), "a closed day": at("2026-11-04", "11:15"),
		"too far ahead": at("2027-01-05", "11:15"), "past": at("2026-10-27", "11:15"), "nonsense": time.Unix(1, 0),
	} {
		if Offered(s, groom, busy, monday, when) {
			t.Errorf("%s: %s can be booked", why, when)
		}
	}
}

// Two groomers take two dogs for one time, and not three; a time the business
// blocked is nobody's.
func TestAsManyAtOnceAsThereAre(t *testing.T) {
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := salon()
	s.AtOnce = 2
	cut, _ := s.Service("cut")
	ten := at("2026-11-03", "10:00")
	who := Details{Name: "Ann", Email: "ann@example.com"}
	for i := range 3 {
		_, _, err := b.Reserve(s, cut, ten, monday, who)
		if i < 2 && err != nil || i == 2 && !errors.Is(err, ErrTaken) {
			t.Fatalf("booking %d for ten: %v", i+1, err)
		}
	}
	busy, _ := b.Window(s, monday)
	if got := labels(t, s, cut, busy, "2026-11-03"); got != "09:00 11:00 13:00 14:00 15:00 16:00" {
		t.Errorf("around two, %s", got)
	}
	// Two one after the other are one at a time, not two.
	long := Service{Name: "long", Title: "Long", Minutes: 120}
	busy = []Busy{taken("2026-11-03", "09:00", 60, 0), taken("2026-11-03", "10:00", 60, 0)}
	if !Offered(s, long, busy, monday, at("2026-11-03", "09:00")) {
		t.Error("two that follow one another count as two at once")
	}
	if _, _, err := b.Block(s, at("2026-11-03", "13:00"), at("2026-11-03", "15:00"), monday, "dentist"); err != nil {
		t.Fatal(err)
	}
	busy, _ = b.Window(s, monday)
	if got := labels(t, s, cut, busy, "2026-11-03"); got != "09:00 11:00 15:00 16:00" {
		t.Errorf("with one to three blocked, %s", got)
	}
	for _, n := range []int{-1, 51} {
		if s.AtOnce = n; s.Validate() == nil {
			t.Errorf("%d at once is taken", n)
		}
	}
}

// Somebody who rang is written down without an address, outside the hours and
// while the site takes none; never on top of somebody else.
func TestABookingWrittenDownHere(t *testing.T) {
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := salon()
	s.Paused = true
	cut, _ := s.Service("cut")
	x, outside, err := b.Add(s, cut, at("2026-11-03", "09:30"), monday, Details{Name: "Mrs Hill", Phone: "07700 900123, ask for Jo"})
	if err != nil || outside {
		t.Fatalf("%v %v", outside, err)
	}
	if d, err := b.ReadDetails(x.ID); err != nil || d.Name != "Mrs Hill" || d.Source != Here || d.Email != "" {
		t.Fatalf("kept %+v %v", d, err)
	}
	// The very same form twice is one booking, and another like it is not.
	s.AtOnce = 3
	once := Details{Name: "Flo", Token: "THISFORMSOWNWORD"}
	first, _, err := b.Add(s, cut, at("2026-11-06", "09:30"), monday, once)
	if second, _, again := b.Add(s, cut, at("2026-11-06", "09:30"), monday, once); err != nil || !errors.Is(again, ErrAlready) || second.ID != first.ID {
		t.Errorf("pressed twice: %v, then %v, %s and %s", err, again, first.ID, second.ID)
	}
	once.Token = ""
	if other, _, err := b.Add(s, cut, at("2026-11-06", "09:30"), monday, once); err != nil || other.ID == first.ID {
		t.Errorf("one more at the same time: %v", err)
	}
	s.AtOnce, s.Paused = 0, false
	if _, _, err := b.Reserve(s, cut, at("2026-11-03", "10:00"), monday, Details{Name: "Ann", Email: "ann@example.com"}); !errors.Is(err, ErrTaken) {
		t.Fatalf("a visitor got the time of somebody who rang: %v", err)
	}
	if _, outside, err := b.Add(s, cut, at("2026-11-03", "19:00"), monday, Details{Name: "Bo"}); err != nil || !outside {
		t.Fatalf("in the evening: %v %v", outside, err)
	}
	var w Wrong
	for want, try := range map[error]time.Time{ErrFull: at("2026-11-03", "09:45"), ErrGone: at("2026-11-01", "10:00"), ErrFar: at("2028-11-03", "10:00")} {
		if _, _, err := b.Add(s, cut, try, monday, Details{Name: "Cy"}); !errors.Is(err, want) {
			t.Errorf("%s: %v", try, err)
		}
	}
	if _, _, err := b.Add(s, cut, at("2026-11-04", "10:00"), monday, Details{Email: "nobody"}); !errors.As(err, &w) || len(w) != 2 {
		t.Errorf("no name and no address: %v", err)
	}
	// Earlier today, for somebody who has just walked in.
	if _, _, err := b.Add(s, cut, monday.Add(-time.Hour), monday, Details{Name: "Di"}); err != nil {
		t.Errorf("an hour ago: %v", err)
	}

	if _, err := b.Missed(x.ID, false, monday); !errors.Is(err, ErrNotMissed) {
		t.Errorf("missed before it began: %v", err)
	}
	// On the night the clocks go forward there is no half past one.
	london, _ := s.Day("2027-03-28")
	if _, err := OnDay(london, "1.30am"); err == nil {
		t.Error("a time that does not exist was taken")
	}
	if end, err := OnDay(london, "24:00"); err != nil || end.Sub(london) != 23*time.Hour {
		t.Errorf("that day ends %s %v", end, err)
	}

	block, stands, err := b.Block(s, at("2026-11-03", "09:00"), at("2026-11-03", "12:00"), monday, " a dentist\n")
	if err != nil || stands != 1 || !block.Blocked || block.Service != "" {
		t.Fatalf("blocked over a booking: %+v %d %v", block, stands, err)
	}
	if d, _ := b.ReadDetails(block.ID); d.Note != "a dentist" {
		t.Errorf("why is kept as %q", d.Note)
	}
	if _, _, err := b.Add(s, cut, at("2026-11-03", "11:00"), monday, Details{Name: "Ed"}); !errors.Is(err, ErrFull) {
		t.Errorf("a blocked time was given: %v", err)
	}
	if _, err := b.Cancel(block.ID, "", "site", monday); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Reserve(s, cut, at("2026-11-03", "11:00"), monday, Details{Name: "Ann", Email: "ann@example.com"}); err != nil {
		t.Errorf("a time that is blocked no more: %v", err)
	}
	for _, bad := range [][2]string{{"12:00", "09:00"}, {"12:00", "12:00"}} {
		if _, _, err := b.Block(s, at("2026-11-03", bad[0]), at("2026-11-03", bad[1]), monday, ""); !errors.Is(err, ErrNoLength) {
			t.Errorf("%v: %v", bad, err)
		}
	}
	if _, _, err := b.Block(s, at("2026-11-01", "09:00"), at("2026-11-01", "10:00"), monday, ""); !errors.Is(err, ErrGone) {
		t.Errorf("a day that has passed: %v", err)
	}
	if _, _, err := b.Block(s, at("2026-11-03", "09:00"), at("2026-11-05", "10:00"), monday, ""); err == nil {
		t.Error("two days were blocked as one")
	}
}

// Hours are read as people write them, in the form and in a file.
func TestHoursAreReadAsPeopleWriteThem(t *testing.T) {
	for in, want := range map[string]string{"9-5": "09:00-17:00", "9:00-17:30": "09:00-17:30", "9am-5:30pm": "09:00-17:30",
		"9-1, 2-5": "09:00-13:00 14:00-17:00", "9.30 to 12 and 1pm-4": "09:30-12:00 13:00-16:00", "": "", "Closed": "", "all day": "00:00-24:00"} {
		spans, err := ParseDay(in)
		var got []string
		for _, sp := range spans {
			got = append(got, sp.String())
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"morning", "18:00-02:00", "9-", "25-26"} {
		if _, err := ParseDay(in); err == nil {
			t.Errorf("%q is taken for hours", in)
		}
	}
	if _, err := ParseDay("Nine to five"); err == nil || !strings.Contains(err.Error(), `"Nine to five"`) {
		t.Errorf("a refusal does not say what was written: %v", err)
	}
	var s Setup
	if err := json.Unmarshal([]byte(`{"week":{"mon":["9:00-17:30","20:00-24:00"]}}`), &s); err != nil || s.Week["mon"][0].String() != "09:00-17:30" {
		t.Errorf("a file: %v %v", s.Week, err)
	}
}

// A service with no name has one from its title, in any script, and no two
// have the same.
func TestAServiceIsNamedAfterItsTitle(t *testing.T) {
	s := Setup{}
	for _, title := range []string{"Full groom", "Full Groom!", "Café & cake", "Стрижка", "剪发", "1 hour massage", "Dog's nails", "Deposit", strings.Repeat("very long ", 9), strings.Repeat("very long ", 9)} {
		s.Services = append(s.Services, Service{Title: title})
	}
	s.Services = append(s.Services, Service{Name: "full-groom-2", Title: "Mine"})
	s.NameServices()
	var got []string
	seen := map[string]bool{}
	for _, sv := range s.Services {
		if !reName.MatchString(sv.Name) || seen[sv.Name] {
			t.Errorf("%s is named %q", sv.Title, sv.Name)
		}
		seen[sv.Name] = true
		got = append(got, sv.Name)
	}
	if said := strings.Join(got[:8], " "); said != "full-groom full-groom-3 cafe-cake strizhka service service-1-hour-massage dogs-nails service-deposit" {
		t.Errorf("named %s", said)
	}
}

// A deposit is not more than the price where the price is an amount.
func TestADepositIsNoMoreThanThePrice(t *testing.T) {
	for price, ok := range map[string]bool{"£12": false, "12.00": false, "£49.99": false, "£50": true, "from £30": true, "": true, "ask": true, "€12": true} {
		s := salon()
		s.Currency, s.DepositTerms = "GBP", "It comes back."
		s.Services[0].Price, s.Services[0].Deposit = price, 5000
		if err := s.Validate(); (err == nil) != ok {
			t.Errorf("a deposit of £50 on %q: %v", price, err)
		}
	}
}
