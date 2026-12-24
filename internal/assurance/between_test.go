// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"strings"
	"testing"
	"time"
)

// Both days somebody names are in the period, today ends now, and what is
// not a period is refused.
func TestAPeriodHoldsItsLastDay(t *testing.T) {
	at := time.Date(2026, 6, 30, 15, 4, 5, 6, time.UTC)
	for name, tc := range map[string]struct{ from, to, first, last string }{
		"a quarter":                    {"2026-01-01", "2026-03-31", "2026-01-01T00:00:00Z", "2026-03-31T23:59:59Z"},
		"one day":                      {"2026-02-03", " 2026-02-03 ", "2026-02-03T00:00:00Z", "2026-02-03T23:59:59Z"},
		"up to today":                  {"2026-06-01", "2026-06-30", "2026-06-01T00:00:00Z", "2026-06-30T15:04:05Z"},
		"with no end":                  {"2026-06-01", "", "2026-06-01T00:00:00Z", "2026-06-30T15:04:05Z"},
		"with neither":                 {"", "", "2025-12-30T15:04:05Z", "2026-06-30T15:04:05Z"},
		"a day still to come is whole": {"2026-06-01", "2026-07-31", "2026-06-01T00:00:00Z", "2026-07-31T23:59:59Z"},
	} {
		p, err := Between(tc.from, tc.to, at.In(time.FixedZone("AEST", 10*3600)))
		if err != nil || p.From.Format(time.RFC3339) != tc.first || p.To.Format(time.RFC3339) != tc.last {
			t.Errorf("%s: %s to %s (%v)", name, p.From.Format(time.RFC3339), p.To.Format(time.RFC3339), err)
		}
	}
	for _, bad := range [][2]string{{"2026-03-31", "2026-03-30"}, {"31/03/2026", ""}, {"", "2026-02-30"}, {"2026-07-01", ""}} {
		if p, err := Between(bad[0], bad[1], at); err == nil {
			t.Errorf("%v is %s", bad, p)
		}
	}
}

// Quarters named by their days follow one another with nothing between
// them, count every day once, and a day left out is the day that is said.
func TestDaysNamedOneAfterAnotherLeaveNoGap(t *testing.T) {
	at := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	spoke := func(from, to string) Evidence {
		p, err := Between(from, to, at)
		if err != nil {
			t.Fatal(err)
		}
		return Evidence{Control: "SEC-01", From: p.From, To: p.To, Outcome: Operated}
	}
	c := Control{ID: "SEC-01", Cadence: Quarterly}
	year, _ := Between("2026-01-01", "2026-12-31", at)
	quarters := []Evidence{spoke("2026-01-01", "2026-03-31"), spoke("2026-04-01", "2026-06-30"), spoke("2026-07-01", "2026-09-30"),
		spoke("2026-10-01", "2026-12-31")}
	if cov := Measure(c, quarters, year); !cov.Complete() || !cov.Proven() || cov.CoveredDays != 365 || cov.Expected != 4 || year.Days() != 365 {
		t.Errorf("four quarters of a year: %+v", cov)
	}
	quarters[2] = spoke("2026-07-02", "2026-09-30")
	cov := Measure(c, quarters, year)
	if len(cov.Gaps) != 1 || cov.Gaps[0].Days() != 1 || cov.Gaps[0].Missing() != "2026-07-01 to 2026-07-01" || cov.CoveredDays != 364 ||
		!strings.Contains(cov.Why(), "1 day(s)") {
		t.Errorf("the first of July is missing, and it says %q over %d days, %+v", cov.Why(), cov.CoveredDays, cov.Gaps)
	}
	// Half a day is not a day.
	if d := (Period{From: at, To: at.Add(23 * time.Hour)}).Days(); d != 0 {
		t.Errorf("23 hours are %d days", d)
	}
}

// What a set of controls adds up to: a control with nothing to show is
// silent and nothing else, one with too little is unproven too, one nobody
// answers for is counted, and those with the least to show come first, by
// name where they tie.
func TestWhatControlsAddUpTo(t *testing.T) {
	at := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	year, _ := Between("2026-01-01", "2026-12-31", at)
	half, _ := Between("2026-01-01", "2026-06-30", at)
	says := func(control string, p Period) Evidence {
		return Evidence{Control: control, From: p.From, To: p.To, Outcome: Operated}
	}
	ready, covs := Assess([]Control{{ID: "D", Cadence: Quarterly, Owner: "lee"}, {ID: "C", Cadence: Quarterly, Owner: " "},
		{ID: "B", Cadence: Annual, Owner: "lee"}, {ID: "A", Cadence: Annual, Owner: "lee"}},
		[]Evidence{says("C", half), says("B", year)}, year)
	want := Readiness{Period: year, Controls: 4, Covered: 1, Partial: 1, Silent: 2, Unproven: 1, Untested: ready.Untested, Unowned: 1}
	if ready != want {
		t.Errorf("%+v\nwant %+v", ready, want)
	}
	var order string
	for _, c := range covs {
		order += c.Control
	}
	if order != "ADCB" {
		t.Errorf("in the order %s", order)
	}
	if c := Measure(Control{ID: "A", Cadence: Annual}, []Evidence{says("A", year)}, Period{From: year.To, To: year.From}); c.Observations != 0 || c.Expected != 0 {
		t.Errorf("over a period that ends before it begins: %+v", c)
	}
}
