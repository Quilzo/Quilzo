// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package listing

import (
	"testing"
	"time"
	_ "time/tzdata" // the same zones on every machine
)

// Whether an event is still to come is by the clock where the business is:
// past midnight there and not in Greenwich, on the 29th of February, on the
// night the clocks go forward and back, and in Nepal.
func TestTheClockIsTheOneOnTheWall(t *testing.T) {
	t.Cleanup(func() { SetZone(nil) })
	for _, c := range []struct{ zone, utc, want string }{
		{"Asia/Kathmandu", "2026-12-31T18:14:59Z", "2026-12-31T23:59"},
		{"Asia/Kathmandu", "2026-12-31T18:15:00Z", "2027-01-01T00:00"},
		{"Asia/Kathmandu", "2028-02-28T18:15:00Z", "2028-02-29T00:00"},
		{"Asia/Kathmandu", "2028-02-29T18:15:00Z", "2028-03-01T00:00"},
		{"America/New_York", "2026-03-08T06:59:00Z", "2026-03-08T01:59"},
		{"America/New_York", "2026-03-08T07:00:00Z", "2026-03-08T03:00"},
		{"America/New_York", "2026-11-01T05:30:00Z", "2026-11-01T01:30"},
		{"America/New_York", "2026-11-01T06:30:00Z", "2026-11-01T01:30"},
		{"America/Santiago", "2026-09-06T04:00:00Z", "2026-09-06T01:00"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		SetZone(func() *time.Location { return loc })
		at, err := time.Parse(time.RFC3339, c.utc)
		if err != nil {
			t.Fatal(err)
		}
		if got := onWall(at); got != c.want {
			t.Errorf("%s at %s: %s, not %s", c.zone, c.utc, got, c.want)
		}
	}
}
