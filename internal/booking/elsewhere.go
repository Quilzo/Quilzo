// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Online is the Source of a booking made where the web app is online.
const Online = "online"

// Elsewhere is a booking that was taken somewhere else, by the letterbox of a
// web app that is online: its number and its time are decided there.
type Elsewhere struct {
	Busy
	// Who is nil for one whose letter has not come, or did not open.
	Who *Details
}

var reHash = lazyre.New(`^[0-9a-f]{64}$`)

// Fits says whether a booking can be what it says it is. A booking is found
// again by the day in its number (Find), so one whose number names another
// day could never be cancelled, erased or swept up: a time taken for good.
func (x Elsewhere) Fits() bool {
	if !ValidID(x.ID) || x.ID[:8] != x.Start.UTC().Format("20060102") || x.Token != "" && !reHash.MatchString(x.Token) {
		return false
	}
	longest := MaxMinutes
	if x.Blocked {
		longest = 25 * 60 // a day on which the clocks go back
	} else if !reName.MatchString(x.Service) {
		return false
	}
	return x.Minutes > 0 && x.Minutes <= longest && !x.Until.Before(x.End()) && x.Until.Sub(x.End()) <= 25*time.Hour
}

// NotTaken are bookings that Take left out, by the number each gives itself,
// because they cannot be what they say. The others were taken.
type NotTaken []string

func (n NotTaken) Error() string {
	return fmt.Sprintf("%d of them are no bookings: what they say does not fit together", len(n))
}

// Take writes them down as they are, new ones and what became of old ones,
// and does not ask again whether it is allowed. Taking the same ones twice is
// taking them once. A booking cancelled there or here is cancelled: nobody is
// expected for it on either side.
//
// Who booked is written before the time, as Reserve does it. Cut off between
// the two, the next Take finishes it.
func (b *Book) Take(list []Elsewhere) (added, changed int, err error) {
	unlock, err := b.lock()
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	var strange NotTaken
	months := map[string][]Elsewhere{}
	for _, x := range list {
		if !x.Fits() {
			strange = append(strange, x.ID)
			continue
		}
		x.Start, x.Until = x.Start.UTC(), x.Until.UTC()
		path := b.month(x.Start)
		months[path] = append(months[path], x)
	}
	for path, those := range months {
		n, m, err := b.takeMonth(path, those)
		if err != nil {
			return added, changed, err
		}
		added, changed = added+n, changed+m
	}
	if strange != nil {
		return added, changed, strange
	}
	return added, changed, nil
}

func (b *Book) takeMonth(path string, those []Elsewhere) (added, changed int, err error) {
	month, err := b.readMonth(path)
	if err != nil {
		return 0, 0, err
	}
	for _, x := range those {
		i := slices.IndexFunc(month, func(o Busy) bool { return o.ID == x.ID })
		// One that was cancelled here with nobody behind it was erased, and
		// who it was does not come back.
		if x.Who != nil && (i < 0 || month[i].Live()) {
			d := *x.Who
			d.ID, d.Service, d.Start = x.ID, x.Service, x.Start
			if err := b.writeDetails(d); err != nil && !errors.Is(err, os.ErrExist) {
				return 0, 0, err
			}
		}
		switch {
		case i < 0:
			month = append(month, x.Busy)
			added++
		case month[i].Live() && !x.Live():
			month[i].Cancelled, month[i].By, month[i].Heard = x.Cancelled, x.By, x.Heard
			changed++
		}
	}
	if added+changed == 0 {
		return 0, 0, nil
	}
	return added, changed, b.writeMonth(path, month)
}

// Named are the bookings whose details are kept: who made each is known here.
func (b *Book) Named() (map[string]bool, error) {
	entries, err := os.ReadDir(filepath.Join(b.dir, "details"))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && ValidID(id) {
			out[id] = true
		}
	}
	return out, nil
}

// Forget removes who made a booking and leaves its time as it is: they were
// forgotten where the letterbox is, or on another computer of this person's.
func (b *Book) Forget(id string) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	if err := os.Remove(b.detailsPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Crossed are the bookings between from and to that are for more people at
// once than s takes, each time that happens: somebody was booked by telephone
// for an hour that was booked online while this computer was off.
func (b *Book) Crossed(s *Setup, from, to time.Time) ([][]Booking, error) {
	all, err := b.List(from, to)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(x Booking) bool { return !x.When.Live() || x.When.Blocked })
	var out [][]Booking
	for _, at := range all {
		// There are most at once when one of them begins.
		var met []Booking
		for _, x := range all {
			if !x.When.Start.After(at.When.Start) && at.When.Start.Before(x.When.End()) {
				met = append(met, x)
			}
		}
		if len(met) <= max(s.AtOnce, 1) || len(out) > 0 && within(out[len(out)-1], met) {
			continue
		}
		if len(out) > 0 && within(met, out[len(out)-1]) {
			out = out[:len(out)-1] // of two that begin together the later one meets more
		}
		out = append(out, met)
	}
	return out, nil
}

// within says whether all of some are among those.
func within(those, some []Booking) bool {
	return !slices.ContainsFunc(some, func(x Booking) bool {
		return !slices.ContainsFunc(those, func(o Booking) bool { return o.When.ID == x.When.ID })
	})
}
