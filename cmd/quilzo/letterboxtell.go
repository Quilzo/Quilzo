// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// What goes up with a look. All of it is found by holding what is here against
// what was sent: a message that is gone here, a booking that the letterbox does
// not have, one that was cancelled, other opening hours, other pages. Nothing
// that changes any of those has to know of it.

// erased are the messages and the bookings whose people were forgotten here,
// by whoever it was: somebody, or the day their form said.
func (l *boxLook) erased() ([]string, error) {
	var out []string
	here := map[string]map[string]bool{}
	for id, x := range l.st.Letters {
		ids, known := here[x.Form]
		if !known {
			var err error
			if ids, err = l.subs.IDs(x.Form); err != nil {
				return nil, err
			}
			here[x.Form] = ids
		}
		if !ids[id] {
			out = append(out, id)
		}
	}
	named, err := l.book.Named()
	if err != nil {
		return nil, err
	}
	for number, b := range l.st.Books {
		if b.Letter != "" && !named[number] {
			out = append(out, number)
		}
	}
	slices.Sort(out)
	return out, nil
}

// own are the bookings and blocked times that the letterbox does not have yet,
// and those cancelled here that stand there.
func (l *boxLook) own() ([]letterbox.Own, error) {
	waiting, err := waitingBookings(l.book, l.st, l.now())
	if err != nil {
		return nil, err
	}
	var out []letterbox.Own
	for _, x := range waiting {
		o := letterbox.Own{Number: x.ID, ID: ownLetter(x.ID), Service: x.Service, Start: x.Start.Unix(), Minutes: x.Minutes,
			Until: x.Until.Unix(), Blocked: x.Blocked, Gone: !x.Live()}
		if !o.Gone {
			who, err := l.book.ReadDetails(x.ID)
			if err != nil && !errors.Is(err, booking.ErrNotFound) {
				return nil, err
			}
			if err == nil {
				words, err := json.Marshal(who)
				if err != nil {
					return nil, err
				}
				if o.Sealed, err = letterbox.Seal(l.keys, letterbox.About{Kind: letterbox.KindOwn, Name: o.Service, ID: o.ID, Start: o.Start}, words); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// waitingBookings are those the letterbox has to hear of, but for what is over.
func waitingBookings(book *booking.Book, st *boxState, now time.Time) ([]booking.Busy, error) {
	all, err := book.Busy(now.Add(-26*time.Hour), now.AddDate(0, 0, booking.MaxAhead+1))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(x booking.Busy) bool {
		there, known := st.Books[x.ID]
		waits := !known && x.Live() || known && !there.Gone && !x.Live()
		return !waits || !x.Until.After(now) || !booking.Elsewhere{Busy: x}.Fits()
	}), nil
}

// ownLetter is what the locked letter of a booking made here is called: always
// the same, so that one sent twice is one.
func ownLetter(number string) string {
	sum := sha256.Sum256([]byte("own letter of " + number))
	return hex.EncodeToString(sum[:16])
}

// parts are the pieces of what the letterbox is told that go whole.
type parts struct {
	offer *letterbox.Offer
	hours *letterbox.Hours
}

func (p parts) none() bool { return p.offer == nil && p.hours == nil }

// differs is what the letterbox has to be told anew, now that it said what it
// has. Each has a number that only rises, and that is written down before it
// goes: when no answer came, this still knows it for its own.
//
// Something there with a greater number than any from here was told by another
// computer, or after this copy of the web app was made, and is newer than what
// is here. The pages of this computer give it way no longer when they are put
// there; whose opening hours stand is for the person to say.
func (l *boxLook) differs(got *letterbox.Got) (parts, error) {
	var tell parts
	if l.shut || l.k.Closing {
		return tell, nil
	}
	now := l.now()
	offer, held, err := offerNow(l.root, l.k, now)
	if err != nil {
		return tell, err
	}
	if held != l.k.Box.Anew {
		// It is put there anew when this computer is next at Cloudflare.
		if err := changePages(l.root, l.k, func(k *pagesKept) { k.Box.Anew = held }); err != nil {
			return tell, err
		}
	}
	hours, at, err := l.hoursNow(offer)
	if err != nil {
		return tell, err
	}
	offerSum, hoursSum := sumOf(offer), sumOf(hours)
	newer := got.Hours > l.st.Hours.Rev && !l.anew
	change := func(had boxPart, there int64, sum string, over bool) bool {
		return (had.Sum != sum || there < had.Rev) && (there <= had.Rev || over)
	}
	if change(l.st.Offer, got.Offer, offerSum, l.mine || l.anew) {
		offer.Rev = max(now.UnixMilli(), l.st.Offer.Rev+1, got.Offer+1)
		tell.offer = offer
	}
	if !newer && change(l.st.Hours, got.Hours, hoursSum, l.anew) {
		hours.Rev = max(now.UnixMilli(), l.st.Hours.Rev+1, got.Hours+1)
		tell.hours = hours
	}
	if tell.none() && newer == l.st.HoursOlder {
		return tell, nil
	}
	return tell, changeBox(l.root, l.k.App, l.st, func(st *boxState) {
		st.HoursOlder = newer
		if tell.offer != nil {
			st.Offer = boxPart{Rev: offer.Rev, Sum: offerSum}
		}
		if tell.hours != nil {
			st.Hours = boxPart{Rev: hours.Rev, Sum: hoursSum, At: at.Unix()}
		}
	})
}

func sumOf(v any) string {
	b, _ := json.Marshal(v) // words and numbers, which always encode
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// hoursLast is how long the days that were told are enough. There are 90 more
// than bookings are taken for.
const hoursLast = 30 * 24 * time.Hour

// hoursNow are the opening hours as they are here. They begin on the day of
// those that were told, so that the same hours are the same on the next day,
// until too few days are left.
func (l *boxLook) hoursNow(offer *letterbox.Offer) (*letterbox.Hours, time.Time, error) {
	at := time.Unix(l.st.Hours.At, 0)
	if now := l.now(); now.Before(at) || now.Sub(at) > hoursLast {
		at = now
	}
	s, err := loadBookingSetup(l.root)
	if err != nil {
		return nil, at, err
	}
	if s == nil {
		// No bookings are taken. What else the hours say still goes.
		s = &booking.Setup{Zone: "UTC", Paused: true}
		if zone := shopZone(l.root)().String(); zone != "Local" {
			s.Zone = zone
		}
	}
	shut, err := shutForms(l.root, offer)
	if err != nil {
		return nil, at, err
	}
	h, err := letterbox.HoursOf(s, shut, 0, at)
	return h, at, err
}

// shutForms are the forms online that take nothing just now.
func shutForms(root string, offer *letterbox.Offer) ([]string, error) {
	set, err := loadForms(root)
	if err != nil || set == nil {
		return nil, err
	}
	var out []string
	for name := range offer.Forms {
		if f, ok := set.Get(name); ok && f.Closed {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

const (
	// testedForm is the one this computer writes to itself (letterbox.Test).
	testedForm = "-test"
	// countedADay is how many visits are counted in a day. Every one takes
	// some of what an account may write for nothing.
	countedADay = 6000
	// stillOpen is how long a form is taken from a page that somebody opened
	// before it was changed.
	stillOpen = 24 * time.Hour
)

// offerNow is what the letterbox takes just now: offerOf without what it has
// not got the modules or the secrets for, and whether it lacks any or has one
// that it no longer needs. It hears of the rest when it was put there with them.
func offerNow(root string, k *pagesKept, now time.Time) (o *letterbox.Offer, anew bool, err error) {
	if o, err = offerOf(root, k, now); err != nil {
		return nil, false, err
	}
	with := letterbox.Needs{}
	if k.Box != nil {
		with = k.Box.With
	}
	wants := o.Needs()
	o.Hold(with)
	// The modules stay once they were there: what they keep has to be fetched
	// and swept.
	wants.Parts = wants.Parts || with.Parts
	return o, k.Box != nil && k.Box.Version != 0 && wants != with, nil
}

// offerOf is what the letterbox is to take: for the pages that are online, for
// those that are on their way there, and for a day for those before them.
func offerOf(root string, k *pagesKept, now time.Time) (*letterbox.Offer, error) {
	o := &letterbox.Offer{Forms: map[string]letterbox.FormOffer{testedForm: {Ver: []string{"0"}, Max: 1024}},
		Services: map[string]letterbox.ServiceOffer{}, Views: countedADay}
	if k.Box != nil {
		o.Key = k.Box.Safe
	}
	live := k.live()
	for _, s := range []*pagesSet{live, k.Going} {
		if s == nil {
			continue
		}
		// A page whose address is not known yet takes nothing.
		if at := strings.TrimSuffix(s.Site, "/"); at != "" && !slices.Contains(o.Origins, at) {
			o.Origins = append(o.Origins, at)
			if k.Box != nil && k.Box.At != "" {
				o.Home = append(o.Home, letterbox.Home{Page: at, Box: strings.TrimSuffix(k.Box.At, "/")})
			}
			for _, h := range k.Box.homes(at) {
				if !slices.Contains(o.Origins, h.Page) {
					o.Origins, o.Home = append(o.Origins, h.Page), append(o.Home, letterbox.Home{Page: h.Page, Box: h.Box})
				}
			}
		}
		if o.Set == "" {
			o.Set = s.Build
		}
		if s.Box == nil {
			continue
		}
		// The pages that people see are never shut out: those with the new key
		// have to be there first.
		o.Key = min(o.Key, s.Box.Key)
		for _, v := range s.Box.Services {
			if _, ok := o.Services[v.Name]; !ok {
				o.Services[v.Name] = letterbox.ServiceOffer{Title: v.Title, Minutes: v.Minutes, Buffer: v.Buffer}
			}
		}
		o.Pages, o.Codes = append(o.Pages, s.Box.Pages...), append(o.Codes, s.Box.Codes...)
	}
	for _, list := range []*[]string{&o.Pages, &o.Codes} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	take := func(name, ver string) {
		f := o.Forms[name]
		if !slices.Contains(f.Ver, ver) {
			f.Ver, f.Max = append(f.Ver, ver), max(f.Max, longestOf(formSent(root, ver)))
			o.Forms[name] = f
		}
	}
	for _, s := range []*pagesSet{live, k.Going} {
		if s != nil && s.Box != nil {
			for name, ver := range s.Box.Forms {
				take(name, ver)
			}
		}
	}
	for _, ver := range slices.Sorted(maps.Keys(k.Before)) {
		if b := k.Before[ver]; b.Until.After(now) {
			take(b.Form, ver)
		}
	}
	return o, partsOffer(root, k, o)
}

// longestOf is how many bytes a filled-in form can take before it is locked.
// What a person writes is four bytes a letter at most, and as long as the form
// lets it be.
func longestOf(f *form.Form) int {
	const usual, most = 16 << 10, 64 << 10
	if f == nil {
		return usual
	}
	n := 512
	for _, fl := range f.Fields {
		n += len(fl.Name) + 16
		switch fl.Kind {
		case form.Para:
			n += 3 * form.MaxValue
		case form.Choice, form.Agree, form.Number, form.Date:
			n += 200
		default:
			n += 600
		}
	}
	return min(max(n, usual), most)
}
