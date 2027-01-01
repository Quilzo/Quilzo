// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

// testdata/times.json holds the calendar here and the letterbox at the other
// end (js/times.js) to the same answers. It is written from the real calendar,
// booking.Free and booking.Offered, by
//
//	go test ./internal/letterbox -run TestTheTimesAreTheCalendars -update
//
// and has this form:
//
//	{"hours": [H, ...], "cases": [C, ...]}
//
//	H = {"sent": S, "special": [["2025-12-24", "2025-12-26", "10:00-12:00"], ...]}
//	    sent is the opening hours just as the letterbox is sent them
//	    (letterbox.Hours), with fewer days. special is only for the calendar
//	    here: days that are unlike their week, which are in the days of sent
//	    already.
//
//	C = {"h": 3, "minutes": 45, "buffer": 15, "now": 1743292800, "from": "2025-03-31",
//	     "busy": [[1743325200, 1743328800, 0], ...], "free": [F, ...],
//	     "yes": [1743325200, ...], "no": [...]}
//	    h is the place of the opening hours in the list, from 0. from is left
//	    out where there is none: with it, days before that date are not
//	    answered. busy are start, until, and 1 where nobody can book. yes are
//	    times that can be booked then, and no those that can not.
//
//	F = ["2025-03-31", 1743404400, "09:00 10:00 11:15", "0 60 135"]
//	    one day with free times: its date, when the first is, all as the clock
//	    on the wall shows them, and how many minutes each is after the first.
//	    Days with none are left out.
//
// Moments are in seconds. Each list of free times, and each time in yes and no,
// is one question with its answer, of which there are more than 5,000. The
// dates are from 2024 and 2025, where the rules of every time zone are settled.

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
)

var update = flag.Bool("update", false, "write testdata/times.json afresh")

type timesHours struct {
	Sent    json.RawMessage `json:"sent"`
	Special [][3]string     `json:"special,omitempty"`
}

type timesCase struct {
	H       int        `json:"h"`
	Minutes int        `json:"minutes"`
	Buffer  int        `json:"buffer"`
	Now     int64      `json:"now"`
	From    string     `json:"from,omitempty"`
	Busy    [][3]int64 `json:"busy"`
	Free    []freeDay  `json:"free"`
	Yes     []int64    `json:"yes"`
	No      []int64    `json:"no"`
}

// freeDay is F.
type freeDay struct {
	Date          string
	First         int64
	Labels, After string
}

func (f freeDay) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{f.Date, f.First, f.Labels, f.After})
}

func (f *freeDay) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&f.Date, &f.First, &f.Labels, &f.After})
}

func (f *freeDay) add(at int64, label string) {
	if f.Labels == "" {
		f.First, f.Labels, f.After = at, label, "0"
		return
	}
	f.Labels += " " + label
	f.After += " " + strconv.FormatInt((at-f.First)/60, 10)
}

func (c timesCase) service() booking.Service {
	return booking.Service{Name: "cut", Title: "Cut", Minutes: c.Minutes, Buffer: c.Buffer}
}

func (c timesCase) taken() (out []booking.Busy) {
	for _, b := range c.Busy {
		out = append(out, booking.Busy{Start: time.Unix(b[0], 0), Until: time.Unix(b[1], 0), Blocked: b[2] == 1})
	}
	return out
}

// calendars is what the calendar here answers.
func (c timesCase) calendars(t *testing.T, s *booking.Setup) (out []freeDay) {
	t.Helper()
	days, err := booking.Free(s, c.service(), c.taken(), time.Unix(c.Now, 0))
	if err != nil {
		t.Fatal(err)
	}
	out = []freeDay{}
	for _, d := range days {
		if d.Date < c.From {
			continue
		}
		f := freeDay{Date: d.Date}
		for _, slot := range d.Slots {
			f.add(slot.Start.Unix(), slot.Label)
		}
		out = append(out, f)
	}
	return out
}

func follow(s *booking.Setup, special [][3]string) {
	d := &business.Details{}
	for _, x := range special {
		d.Special = append(d.Special, business.Special{From: x[0], To: x[1], Hours: x[2]})
	}
	s.Follow(d)
}

const timesFile = "testdata/times.json"

func TestTheTimesAreTheCalendars(t *testing.T) {
	if *update {
		writeTimes(t)
	}
	b, err := os.ReadFile(filepath.FromSlash(timesFile))
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Hours []timesHours
		Cases []timesCase
	}
	if err := json.Unmarshal(b, &in); err != nil {
		t.Fatal(err)
	}
	var (
		setups = make([]*booking.Setup, len(in.Hours))
		theirs = make([]*pretend.Hours, len(in.Hours))
		zones  = map[string]bool{}
	)
	for i, h := range in.Hours {
		theirs[i], setups[i] = &pretend.Hours{}, &booking.Setup{}
		if err := json.Unmarshal(h.Sent, theirs[i]); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(theirs[i].Setup), setups[i]); err != nil {
			t.Fatal(err)
		}
		follow(setups[i], h.Special)
		zones[setups[i].Zone] = true
		// The opening hours are worked out today as they were then.
		first := theirs[i].Days[0].Clock[0][0]
		now, err := letterbox.HoursOf(setups[i], theirs[i].Closed, theirs[i].Rev, time.Unix(first, 0))
		if err != nil {
			t.Fatal(err)
		}
		now.Days = now.Days[:len(theirs[i].Days)]
		if got, err := json.Marshal(now); err != nil || string(got) != string(h.Sent) {
			t.Errorf("hours %d are worked out as\n%s\nand were\n%s (%v)", i, got, h.Sent, err)
		}
	}
	answers, yes, blocked, several, days := 0, 0, 0, 0, 0
	for i, c := range in.Cases {
		s, h, now := setups[c.H], theirs[c.H], time.Unix(c.Now, 0)
		if got := c.calendars(t, s); !reflect.DeepEqual(got, c.Free) {
			t.Errorf("case %d: the calendar gives\n%v\nand gave\n%v", i, got, c.Free)
		}
		of := letterbox.ServiceOffer{Minutes: c.Minutes, Buffer: c.Buffer}
		var busy []pretend.Busy
		for _, b := range c.Busy {
			busy = append(busy, pretend.Busy{Start: b[0], Until: b[1], Blocked: b[2] == 1})
			blocked += int(b[2])
		}
		free, _ := h.Free(of, busy, c.Now, c.From, 1000)
		got := []freeDay{}
		for _, d := range free {
			f := freeDay{Date: d.Date}
			for _, x := range d.Times {
				f.add(x.At, x.Label)
			}
			got = append(got, f)
		}
		if !reflect.DeepEqual(got, c.Free) {
			t.Errorf("case %d: the letterbox gives\n%v\nand the calendar\n%v", i, got, c.Free)
		}
		for want, list := range map[bool][]int64{true: c.Yes, false: c.No} {
			for _, at := range list {
				if got := booking.Offered(s, c.service(), c.taken(), now, time.Unix(at, 0)); got != want {
					t.Errorf("case %d: the calendar takes %d: %v", i, at, got)
				}
				if got := h.Offered(of, busy, c.Now, at); got != want {
					t.Errorf("case %d: the letterbox takes %d: %v", i, at, got)
				}
			}
		}
		answers += 1 + len(c.Yes) + len(c.No)
		yes += len(c.Yes)
		days += len(c.Free)
		if s.AtOnce > 1 && len(c.Busy) > 1 {
			several++
		}
	}
	t.Logf("%d KB: %d opening hours, %d scenes, %d questions, %d of them yes, %d days with free times, %d times blocked, %d scenes with several at once",
		len(b)/1000, len(in.Hours), len(in.Cases), answers, yes, days, blocked, several)
	if len(zones) < 5 || answers < 5000 || yes < 1000 || answers-yes-len(in.Cases) < 1000 || blocked < 100 || several < 100 || len(b) > 400_000 {
		t.Error("they do not cover what they are for")
	}
}

// writeTimes makes the cases up. The same are made up each time.
func writeTimes(t *testing.T) {
	r := rand.New(rand.NewPCG(2025, 5))
	var out struct {
		Hours []timesHours `json:"hours"`
		Cases []timesCase  `json:"cases"`
	}
	from := func(list ...int) int { return list[r.IntN(len(list))] }
	for _, x := range []struct{ zone, day string }{
		{"Asia/Kathmandu", "2025-04-13"}, {"Asia/Kathmandu", "2024-12-31"}, {"Asia/Kathmandu", "2024-02-28"},
		{"Europe/London", "2025-03-30"}, {"Europe/London", "2025-10-26"}, {"Europe/London", "2024-07-31"},
		{"America/New_York", "2025-03-09"}, {"America/New_York", "2025-11-02"}, {"America/New_York", "2024-12-25"},
		{"Australia/Lord_Howe", "2025-04-06"}, {"Australia/Lord_Howe", "2025-10-05"},
		{"America/Santiago", "2025-04-05"}, {"America/Santiago", "2025-04-06"}, {"America/Santiago", "2025-09-07"},
	} {
		loc, err := time.LoadLocation(x.zone)
		if err != nil {
			t.Fatal(err)
		}
		day, err := time.ParseInLocation("2006-01-02 15", x.day+" 12", loc)
		if err != nil {
			t.Fatal(err)
		}
		for range 4 {
			s := &booking.Setup{Zone: x.zone, Week: map[string][]booking.Span{}, AtOnce: from(0, 1, 2, 2, 3), NoticeHours: from(0, 0, 1, 3, 26),
				AheadDays: from(1, 2, 3), Services: []booking.Service{{Name: "cut", Title: "Cut", Minutes: 30}}}
			for _, d := range booking.Days {
				if r.IntN(8) > 0 {
					s.Week[d] = spans(t, from)
				}
			}
			var special [][3]string
			on := func(i int) string { return day.AddDate(0, 0, i).Format(time.DateOnly) }
			if r.IntN(3) == 0 {
				special = [][3]string{{on(0), on(from(0, 1)), []string{"", "10:07-12:00", "01:00-03:30, 18:00-02:00"}[r.IntN(3)]}}
			}
			if r.IntN(5) == 0 {
				s.Closed = []string{on(1)}
			}
			follow(s, special)
			begins := day.AddDate(0, 0, -from(0, 1, 2))
			h, err := letterbox.HoursOf(s, []string{}, 1, begins)
			if err != nil {
				t.Fatal(err)
			}
			h.Days = h.Days[:s.AheadDays+3]
			sent, err := json.Marshal(h)
			if err != nil {
				t.Fatal(err)
			}
			out.Hours = append(out.Hours, timesHours{Sent: sent, Special: special})
			for range 8 {
				out.Cases = append(out.Cases, aCase(t, r, s, h, len(out.Hours)-1))
			}
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	// One to a line, so that a change of one is seen as that.
	b = []byte(strings.NewReplacer(`{"sent":`, "\n"+`{"sent":`, `{"h":`, "\n"+`{"h":`).Replace(string(b)) + "\n")
	if err := os.WriteFile(filepath.FromSlash(timesFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// spans are a day's hours: a morning, a shop's day with a break, a whole day,
// a night, and ends nobody would choose.
func spans(t *testing.T, from func(...int) int) []booking.Span {
	day := []string{"09:00-12:30", "09:00-12:00 13:00-17:00", "00:00-24:00", "00:00-04:30", "20:00-24:00", "00:30-03:10 22:45-24:00", "08:03-11:58"}
	var out []booking.Span
	for _, p := range strings.Fields(day[from(0, 1, 1, 2, 3, 3, 4, 5, 5, 6)]) {
		sp, err := booking.ParseSpan(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, sp)
	}
	return out
}

// aCase makes up one scene of some opening hours.
func aCase(t *testing.T, r *rand.Rand, s *booking.Setup, h *letterbox.Hours, place int) timesCase {
	from := func(list ...int) int { return list[r.IntN(len(list))] }
	c := timesCase{H: place, Minutes: from(15, 20, 30, 45, 45, 50, 60, 90, 120, 480), Buffer: from(0, 0, 5, 10, 15, 30), Busy: [][3]int64{}, Yes: []int64{}, No: []int64{}}
	begin := h.Days[0].Clock[0].Unix
	end := h.Days[len(h.Days)-1].Clock[0].Unix
	// This computer may have been off for a day or two since it sent them. A
	// day can have 23 hours.
	c.Now = h.Days[from(0, 0, 0, 1, 2)].Clock[0].Unix + int64(from(0, 0, r.IntN(23*60)*60, r.IntN(23*3600)))
	if r.IntN(5) == 0 {
		c.From = h.Days[r.IntN(len(h.Days))].Date
	}
	// What is booked follows from what was free, or is anywhere.
	days := c.calendars(t, s)
	for range from(0, 1, 2, 3, 5) {
		at := begin + r.Int64N((end-begin)/300)*300
		if len(days) > 0 && r.IntN(3) > 0 {
			at = days[r.IntN(len(days))].First + int64(from(0, 0, 1, 2)*(c.Minutes+c.Buffer)*60)
		}
		long, no := from(15, 30, 37, 60, 90), int64(0)
		if r.IntN(4) == 0 {
			long, no = from(45, 180, 1440), 1
		}
		c.Busy = append(c.Busy, [3]int64{at, at + int64(long)*60, no})
	}
	c.Free = c.calendars(t, s)
	ask := []int64{c.Now, c.Now + 60 - c.Now%60}
	for range 3 {
		if len(c.Free) > 0 {
			d := c.Free[r.IntN(len(c.Free))]
			after := strings.Fields(d.After)
			m, err := strconv.ParseInt(after[r.IntN(len(after))], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			ask = append(ask, d.First+m*60, d.First+m*60+int64(from(5, 60, 300, -300)))
		}
	}
	for _, d := range h.Days {
		// Where the clocks change: the hour before and the one after.
		if len(d.Clock) > 1 || d.Clock[0].Wall > 0 {
			for _, p := range d.Clock[len(d.Clock)-1:] {
				ask = append(ask, p.Unix, p.Unix-1800, p.Unix-3600+int64(from(0, 300, 900)))
			}
		}
		if len(d.Open) > 0 && r.IntN(3) == 0 {
			o := d.Open[r.IntN(len(d.Open))]
			ask = append(ask, d.Clock[0].Unix+int64(from(o[0], o[1]-c.Minutes, o[1]-c.Minutes+5, o[0]-5))*60)
		}
	}
	for range 2 {
		ask = append(ask, begin+r.Int64N((end-begin)/300)*300)
	}
	for _, b := range c.Busy {
		ask = append(ask, b[1])
	}
	asked := map[int64]bool{}
	for _, at := range ask {
		if asked[at] {
			continue
		}
		asked[at] = true
		if booking.Offered(s, c.service(), c.taken(), time.Unix(c.Now, 0), time.Unix(at, 0)) {
			c.Yes = append(c.Yes, at)
		} else {
			c.No = append(c.No, at)
		}
	}
	return c
}

// What the letterbox is told of the clocks is right for every minute of every
// day, in places that change them by an hour, by half of one, at midnight, and
// not at all.
func TestEveryMinuteIsOnTheWall(t *testing.T) {
	changed := 0
	for _, zone := range []string{"Asia/Kathmandu", "Europe/London", "America/New_York", "Australia/Lord_Howe", "America/Santiago"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		s := &booking.Setup{Zone: zone, AheadDays: booking.MaxAhead, Week: map[string][]booking.Span{}}
		now := time.Date(2027, 1, 1, 23, 59, 0, 0, loc)
		h, err := letterbox.HoursOf(s, nil, 1, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(h.Days) != booking.MaxAhead+letterbox.DaysMore+1 || h.Days[0].Date != "2027-01-01" {
			t.Errorf("%s: %d days from %s", zone, len(h.Days), h.Days[0].Date)
		}
		next := h.Days[0].Clock[0].Unix
		for _, d := range h.Days {
			if len(d.Clock) > 1 || d.Clock[0].Wall != 0 {
				changed++
			}
			for _, p := range d.Clock {
				if p.Unix != next || p.Long < 1 {
					t.Fatalf("%s: a piece of %s begins at %d, and the one before ended at %d", zone, d.Date, p.Unix, next)
				}
				next += int64(p.Long) * 60
				for m := range p.Long {
					at := time.Unix(p.Unix+int64(m)*60, 0).In(loc)
					wall := p.Wall + m
					if at.Format("2006-01-02 15:04") != fmt.Sprintf("%s %02d:%02d", d.Date, wall/60, wall%60) {
						t.Fatalf("%s: %s is told as %s %d", zone, at, d.Date, wall)
					}
					if same := time.Date(at.Year(), at.Month(), at.Day(), wall/60, wall%60, 0, 0, loc).Equal(at); same != p.Use {
						t.Fatalf("%s: a booking at %s is offered: %v", zone, at, p.Use)
					}
				}
			}
		}
	}
	if changed < 8 {
		t.Errorf("only %d days with a change were looked at", changed)
	}
}

func TestTheOpeningHoursGoOnlineWhole(t *testing.T) {
	sp := func(s string) booking.Span {
		p, err := booking.ParseSpan(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	s := &booking.Setup{Zone: "America/New_York", AheadDays: 7, NoticeHours: 24, AtOnce: 0, Paused: true, Feed: "the mark of the calendar",
		Week: map[string][]booking.Span{"mon": {sp("09:00-12:30"), sp("13:00-24:00")}}, Closed: []string{"2027-01-11"},
		Services: []booking.Service{{Name: "cut", Title: "Cut", Minutes: 45, Buffer: 15}}}
	s.Follow(&business.Details{Special: []business.Special{{From: "2027-01-05", To: "2027-01-06", Hours: "10:00-11:00"}, {From: "2027-01-18"}}})
	loc, _ := s.Location()
	h, err := letterbox.HoursOf(s, []string{"contact"}, 77, time.Date(2027, 1, 4, 0, 30, 0, 0, loc))
	if err != nil {
		t.Fatal(err)
	}
	if h.Rev != 77 || h.Zone != "New York time" || h.Notice != 24 || h.Ahead != 7 || h.AtOnce != 1 || !h.Paused || h.Feed != s.Feed ||
		!reflect.DeepEqual(h.Closed, []string{"contact"}) {
		t.Errorf("they say %+v", h)
	}
	if strings.Contains(h.Setup, s.Feed) || !strings.Contains(h.Setup, `"cut"`) || s.Feed == "" {
		t.Errorf("the settings that go with them are %s", h.Setup)
	}
	open := map[string][][2]int{"2027-01-04": {{540, 750}, {780, 1440}}, "2027-01-05": {{600, 660}}, "2027-01-06": {{600, 660}}, "2027-01-11": nil,
		"2027-01-18": nil, "2027-01-25": {{540, 750}, {780, 1440}}, "2027-01-26": nil}
	for _, d := range h.Days {
		if want, ok := open[d.Date]; ok && !reflect.DeepEqual(d.Open, want) {
			t.Errorf("%s is open %v, not %v", d.Date, d.Open, want)
		}
	}
	if d := h.Days[0]; d.Words != "Monday 4 January" {
		t.Errorf("the first day is called %q", d.Words)
	}

	s.Services[0].About = strings.Repeat("x", 40_000)
	if _, err := letterbox.HoursOf(s, nil, 1, time.Now()); err == nil {
		t.Error("settings of any length went online")
	}
	if _, err := letterbox.HoursOf(&booking.Setup{Zone: "Nowhere/Else"}, nil, 1, time.Now()); err == nil {
		t.Error("a place that is not there has opening hours")
	}
	// None is 60 days ahead, and nothing is open.
	h, err = letterbox.HoursOf(&booking.Setup{Zone: "Asia/Kathmandu"}, nil, 1, time.Now())
	if err != nil || h.Ahead != booking.DefaultAhead || len(h.Days) != booking.DefaultAhead+letterbox.DaysMore+1 || h.Zone != "Kathmandu time" {
		t.Errorf("without settings: %v", err)
	}
}
