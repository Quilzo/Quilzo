// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend

import (
	"encoding/json"
	"fmt"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// The free times as the letterbox works them out (internal/letterbox/js/
// times.js), from the days it was sent and with no time zone of its own.

// Hours are the opening hours as they came.
type Hours struct {
	letterbox.Hours
	Days []Day `json:"days"`
}

// Day is one day of them.
type Day struct {
	Date, Words string
	Open        [][2]int
	// Clock is pieces of unix time, minute on the wall, minutes long, and
	// whether a time of it is offered.
	Clock [][4]int64
}

// UnmarshalJSON reads the list a day is written as.
func (d *Day) UnmarshalJSON(b []byte) error {
	in := []any{&d.Date, &d.Words, &d.Open, &d.Clock}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	if len(in) != 4 {
		return fmt.Errorf("a day has four parts, and this has %d", len(in))
	}
	return nil
}

// FreeDay is a day with its free times, as a page gets it.
type FreeDay struct {
	Date  string     `json:"date"`
	Words string     `json:"words"`
	Times []FreeTime `json:"times"`
}

// FreeTime is one: when, and how the clock on the wall shows it.
type FreeTime struct {
	At    int64
	Label string
}

// MarshalJSON writes it as the letterbox does.
func (f FreeTime) MarshalJSON() ([]byte, error) { return json.Marshal([]any{f.At, f.Label}) }

// UnmarshalJSON reads that.
func (f *FreeTime) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&f.At, &f.Label})
}

// Busy is a time that is taken, in seconds.
type Busy struct {
	Start, Until int64
	Blocked      bool
}

// toUnix is when the clock on the wall shows minute m of that day.
func (d Day) toUnix(m int64) (int64, bool) {
	for _, c := range d.Clock {
		if c[3] == 1 && m >= c[1] && m < c[1]+c[2] {
			return c[0] + (m-c[1])*60, true
		}
	}
	return 0, false
}

// toWall is what the clock on the wall shows then: a minute, and the seconds
// over it.
func (d Day) toWall(t int64) (minute, over int64, ok bool) {
	for _, c := range d.Clock {
		if t >= c[0] && t < c[0]+c[2]*60 {
			return c[1] + (t-c[0])/60, (t - c[0]) % 60, true
		}
	}
	return 0, 0, false
}

func (h *Hours) dayOf(t int64) int {
	for i, d := range h.Days {
		if _, _, ok := d.toWall(t); ok {
			return i
		}
	}
	return -1
}

// label is a minute of the day as people read it: 09:05.
func label(m int64) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

func room(busy []Busy, from, to int64, atOnce int) (free bool, next int64) {
	var met []Busy
	for _, b := range busy {
		if from < b.Until && b.Start < to {
			if met = append(met, b); next == 0 || b.Until < next {
				next = b.Until
			}
		}
	}
	free = true
	for _, b := range met {
		at, n := max(b.Start, from), 0
		for _, o := range met {
			if o.Start <= at && at < o.Until {
				n++
			}
		}
		if b.Blocked || n >= max(atOnce, 1) {
			free = false
		}
	}
	return free, next
}

// Free is most days that have free times, from a date on, and the date of the
// next one after them.
func (h *Hours) Free(s letterbox.ServiceOffer, busy []Busy, now int64, from string, most int) (days []FreeDay, next string) {
	days = []FreeDay{}
	first := h.dayOf(now)
	if first < 0 || h.Paused {
		return days, ""
	}
	minutes, each := int64(s.Minutes), int64(s.Minutes+s.Buffer)
	for i := first; i <= first+h.Ahead && i < len(h.Days); i++ {
		d := h.Days[i]
		if d.Date < from {
			continue
		}
		var times []FreeTime
		for _, span := range d.Open {
			for m := int64(span[0]); m+minutes <= int64(span[1]); {
				was := m
				at, ok := d.toUnix(m)
				m += max(each, 5)
				if !ok || at < now+int64(h.Notice)*3600 {
					continue
				}
				if free, over := room(busy, at, at+each*60, h.AtOnce); !free {
					wall, _, ok := d.toWall(over)
					if !ok {
						break
					}
					m = max((wall+4)/5*5, was+5)
					continue
				}
				times = append(times, FreeTime{at, label(was)})
			}
		}
		if len(times) == 0 {
			continue
		}
		if len(days) == most {
			return days, d.Date
		}
		days = append(days, FreeDay{d.Date, d.Words, times})
	}
	return days, ""
}

// Offered says whether a time can be booked.
func (h *Hours) Offered(s letterbox.ServiceOffer, busy []Busy, now, at int64) bool {
	first, i := h.dayOf(now), h.dayOf(at)
	if h.Paused || first < 0 || i < first || i > first+h.Ahead || at < now+int64(h.Notice)*3600 {
		return false
	}
	d := h.Days[i]
	m, over, _ := d.toWall(at)
	if back, ok := d.toUnix(m); over != 0 || !ok || back != at {
		return false
	}
	for _, span := range d.Open {
		from, to := int64(span[0]), int64(span[1])
		if m >= from && m+int64(s.Minutes) <= to && (m%5 == 0 || (m-from)%5 == 0) {
			free, _ := room(busy, at, at+int64(s.Minutes+s.Buffer)*60, h.AtOnce)
			return free
		}
	}
	return false
}

// reSite is the name of a site, as the letterbox takes one.
var reSite = lazyre.New(`^([a-z0-9-]+\.)+[a-z0-9-]{2,}$`)

// hostOnly is the site somebody came from, or nothing where that is no name of
// one: it is a stranger's to write.
func hostOnly(s string) string {
	if len(s) > 80 || !reSite.MatchString(s) {
		return ""
	}
	return s
}
