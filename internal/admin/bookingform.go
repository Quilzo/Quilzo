// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/ical"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/spend"
)

// The form that says how the site takes bookings, as its boxes have it: from
// what is kept, or from what somebody sent that could not be kept.
//
// It was the first alone, with the fault in a line above. One day's hours
// written another way emptied every box back to what it had been before, and
// the prices, services and deposits typed with it were gone.

// bookingForm is every box as text, and what is wrong with each.
type bookingForm struct {
	Zone, Closed, AtOnce, Notice, Ahead, Keep, Currency, Terms string

	Week     []weekRow
	Services []serviceRow
	// Faults is everything that is wrong, in the order of the boxes.
	Faults []seckit.Problem
}

type weekRow struct{ Key, Label, Spans string }

// serviceRow is a service as its boxes have it.
type serviceRow struct {
	Name, Title, Minutes, Buffer, Price, Deposit, About string
}

func (v serviceRow) empty() bool { return v == serviceRow{} }

// moreServices is how many empty rows stand after those there are.
const moreServices = 2

var dayLabels = map[string]string{"mon": "Monday", "tue": "Tuesday", "wed": "Wednesday", "thu": "Thursday",
	"fri": "Friday", "sat": "Saturday", "sun": "Sunday"}

// At is what is wrong with a box, for the template that says so beside it.
func (f *bookingForm) At(field string) seckit.Problem {
	for _, w := range f.Faults {
		if w.Field == field {
			return w
		}
	}
	return seckit.Problem{Field: field}
}

// FaultIn is whether something is wrong with any of these boxes, for what is
// folded over them.
func (f *bookingForm) FaultIn(fields ...string) bool {
	return slices.ContainsFunc(f.Faults, func(w seckit.Problem) bool { return slices.Contains(fields, w.Field) })
}

// OfService is that for a box of the service in a row.
func (f *bookingForm) OfService(at string, row int) seckit.Problem {
	return f.At("svc-" + at + "-" + strconv.Itoa(row))
}

func (f *bookingForm) wrong(field, whose, says string) {
	if f.At(field).Message == "" {
		f.Faults = append(f.Faults, seckit.Problem{Field: field, Label: whose, Message: says})
	}
}

// shown puts empty rows after the services, for more of them.
func (f *bookingForm) shown() *bookingForm {
	for len(f.Services) > 0 && f.Services[len(f.Services)-1].empty() {
		f.Services = f.Services[:len(f.Services)-1]
	}
	for range moreServices {
		f.Services = append(f.Services, serviceRow{})
	}
	return f
}

// Last is whether a row is the last one, which is always empty. One person has
// the one before it to fill, and a shorter form.
func (f *bookingForm) Last(row int) bool { return row == len(f.Services)-1 }

// formOf is the form as a setup fills it.
func formOf(s *booking.Setup) *bookingForm {
	f := &bookingForm{Zone: s.Zone, Closed: strings.Join(s.Closed, "\n"), AtOnce: strconv.Itoa(max(s.AtOnce, 1)), Notice: strconv.Itoa(s.NoticeHours),
		Ahead: strconv.Itoa(s.Ahead()), Keep: strconv.Itoa(int(s.Keep() / (24 * time.Hour))), Currency: s.Currency, Terms: s.DepositTerms}
	if f.Currency == "" {
		f.Currency = "GBP"
	}
	for _, d := range booking.Days {
		var spans []string
		for _, sp := range s.Week[d] {
			spans = append(spans, sp.String())
		}
		f.Week = append(f.Week, weekRow{Key: d, Label: dayLabels[d], Spans: strings.Join(spans, ", ")})
	}
	few := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	for _, sv := range s.Services {
		row := serviceRow{Name: sv.Name, Title: sv.Title, Minutes: few(sv.Minutes), Buffer: few(sv.Buffer), Price: sv.Price, About: sv.About}
		if sv.Deposit > 0 {
			row.Deposit = spend.Major(sv.Deposit, s.Currency)
		}
		f.Services = append(f.Services, row)
	}
	return f.shown()
}

// readSetup reads the form: the setup it says, and the form itself with
// everything that is wrong with it. An empty list of faults is one to keep.
func readSetup(v url.Values) (*booking.Setup, *bookingForm) {
	text := func(name string) string { return strings.TrimSpace(v.Get(name)) }
	f := &bookingForm{Zone: text("zone"), Closed: strings.TrimSpace(strings.ReplaceAll(v.Get("closed"), "\r\n", "\n")), AtOnce: text("at_once"),
		Notice: text("notice"), Ahead: text("ahead"), Keep: text("keep"), Currency: strings.ToUpper(text("currency")), Terms: text("deposit_terms")}
	s := &booking.Setup{Zone: f.Zone, Week: map[string][]booking.Span{}, DepositTerms: f.Terms}
	// A city as people write it, as under Settings.
	if zone := ical.ClockOf(f.Zone); zone != "" {
		s.Zone = zone
	}
	for _, d := range booking.Days {
		row := weekRow{Key: d, Label: dayLabels[d], Spans: text("week_" + d)}
		f.Week = append(f.Week, row)
		spans, err := booking.ParseDay(row.Spans)
		if err != nil {
			f.wrong("bk-week-"+d, row.Label, asNotice(err.Error()))
			// Open, for what is said of a week with no day in it.
			spans = []booking.Span{{From: "00:00", To: "00:05"}}
		}
		if len(spans) > 0 {
			s.Week[d] = spans
		}
	}
	for _, line := range strings.Split(f.Closed, "\n") {
		// "2026-12-25: closed" is how Get found has them, and says the same.
		day, says, _ := strings.Cut(line, ":")
		if day = strings.TrimSpace(day); day == "" {
			continue
		}
		if says = strings.ToLower(strings.TrimSpace(says)); says != "" && says != "closed" {
			f.wrong("bk-closed", "Closed on", "A day with other hours goes under Get found, among the days that are different. Here are the days with no bookings at all.")
		}
		s.Closed = append(s.Closed, day)
	}
	number := func(field, whose, typed string) int {
		if typed == "" {
			return 0
		}
		n, err := strconv.Atoi(typed)
		if err != nil {
			f.wrong(field, whose, "Write a number in figures.")
		}
		return n
	}
	s.AtOnce = number("bk-at-once", "How many at once", f.AtOnce)
	if s.AtOnce == 1 {
		s.AtOnce = 0
	}
	s.NoticeHours = number("bk-notice", "Least notice", f.Notice)
	s.AheadDays = number("bk-ahead", "Days ahead", f.Ahead)
	s.KeepDays = number("bk-keep", "Days kept", f.Keep)

	rows := 0
	for _, k := range []string{"svc_name", "svc_title", "svc_minutes", "svc_buffer", "svc_price", "svc_deposit", "svc_about"} {
		rows = max(rows, len(v[k]))
	}
	var places []int // the row each service is in
	for i := range min(rows, booking.MaxServices+moreServices) {
		at := func(k string) string {
			if i < len(v[k]) {
				return strings.TrimSpace(v[k][i])
			}
			return ""
		}
		row := serviceRow{Name: at("svc_name"), Title: at("svc_title"), Minutes: at("svc_minutes"), Buffer: at("svc_buffer"), Price: at("svc_price"),
			Deposit: at("svc_deposit"), About: at("svc_about")}
		f.Services = append(f.Services, row)
		if row.empty() {
			continue
		}
		field := func(k string) string { return "svc-" + k + "-" + strconv.Itoa(i) }
		whose := row.Title
		if whose == "" {
			whose = "Service " + strconv.Itoa(i+1)
		}
		sv := booking.Service{Title: row.Title, Price: row.Price, About: row.About,
			Minutes: number(field("minutes"), whose, row.Minutes), Buffer: number(field("buffer"), whose, row.Buffer)}
		if row.Name != "" {
			sv.Name = booking.NameOf(row.Name)
		}
		if row.Deposit != "" {
			amount, err := spend.ParseTyped(row.Deposit, f.Currency)
			if err != nil {
				f.wrong(field("deposit"), whose, asNotice(err.Error()))
			}
			if sv.Deposit = amount; amount > 0 {
				s.Currency = f.Currency
			}
		}
		places = append(places, i)
		s.Services = append(s.Services, sv)
	}
	s.NameServices()
	if len(s.Services) == 0 {
		f.wrong("svc-title-0", "Services", "Write what people can book, such as Haircut, and how many minutes it takes.")
	}
	for _, w := range s.Faults() {
		if w.Service >= 0 {
			i := places[w.Service]
			whose := f.Services[i].Title
			if whose == "" {
				whose = "Service " + strconv.Itoa(i+1)
			}
			f.wrong("svc-"+w.At+"-"+strconv.Itoa(i), whose, asNotice(w.Says))
			continue
		}
		day, isDay := strings.CutPrefix(w.At, "week.")
		switch {
		case isDay:
			f.wrong("bk-week-"+day, dayLabels[day], asNotice(w.Says))
		case w.At == "week":
			f.wrong("bk-week-mon", "Hours each week", "Write the hours of at least one day, such as 9-5.")
		case w.At == "zone":
			f.wrong("bk-zone", "The clock where you are", "No clock is called that. Write a large city near you, such as Kathmandu or London.")
		default:
			box := bookingBoxes[w.At]
			f.wrong(box[0], box[1], asNotice(w.Says))
		}
	}
	f.shown()
	return s, f
}

// bookingBoxes is the box for each fault of a setup, and what it is called.
var bookingBoxes = map[string][2]string{"closed": {"bk-closed", "Closed on"}, "at_once": {"bk-at-once", "How many at once"},
	"notice": {"bk-notice", "Least notice"}, "ahead": {"bk-ahead", "Days ahead"}, "keep": {"bk-keep", "Days kept"}, "currency": {"bk-currency", "Deposits are in"},
	"terms": {"bk-terms", "When a deposit comes back"}, "services": {"svc-title-0", "Services"}, "feed": {"bk-zone", "Calendar address"}}
