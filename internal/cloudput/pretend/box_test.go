// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
)

const ver = "5f0c1b2a3d4e5f60"

// aBox is a letterbox whose time a test moves.
func aBox(t *testing.T) (sky *pretend.Cloudflare, b *pretend.Box, v *pretend.Visitor, c *letterbox.Client, pass func(time.Duration)) {
	t.Helper()
	k, err := letterbox.NewKeys("0123456789abcdef01234567")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 4, 3, 0, 0, 0, time.UTC)
	sky = pretend.New(t)
	sky.Now = func() time.Time { return now }
	week := map[string][]booking.Span{}
	for _, d := range booking.Days {
		week[d] = []booking.Span{{From: "00:00", To: "24:00"}}
	}
	hours, err := letterbox.HoursOf(&booking.Setup{Zone: "Asia/Kathmandu", AheadDays: 365, Week: week}, nil, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	at, b := sky.Put("bakery-letterbox", k, &letterbox.Offer{Rev: 1, Origins: []string{shop}, Views: 3, Pages: []string{"/"},
		Forms:    map[string]letterbox.FormOffer{"contact": {Ver: []string{ver}, Max: 1024}},
		Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Cut", Minutes: 30}}}, hours)
	return sky, b, &pretend.Visitor{Sky: sky, At: at, Origin: shop, Keys: k}, &letterbox.Client{At: at, Keys: k, HTTP: &http.Client{Transport: sky}, Now: sky.Now},
		func(d time.Duration) { now = now.Add(d) }
}

const day = 24 * time.Hour

// watched passes each answer on and shows its headers to a test.
type watched struct {
	by   http.RoundTripper
	seen func(http.Header)
}

func (w watched) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := w.by.RoundTrip(r)
	if err == nil {
		w.seen(res.Header)
	}
	return res, err
}

// What this computer is handed holds what strangers wrote, so a browser must
// never take it for a page, here as with the letterbox that is online (box.js).
func TestAnAnswerIsNoPage(t *testing.T) {
	sky, _, v, c, _ := aBox(t)
	v.Write("contact", ver, nil)
	var kinds []string
	c.HTTP = &http.Client{Transport: watched{sky, func(h http.Header) {
		kinds = append(kinds, h.Get("Content-Type")+" "+h.Get("X-Content-Type-Options"))
	}}}
	got, err := c.Call(t.Context(), letterbox.Ask{})
	if err != nil || len(got.Letters) != 1 {
		t.Fatalf("no letter came: %+v %v", got, err)
	}
	if len(kinds) != 1 || kinds[0] != "application/octet-stream nosniff" {
		t.Errorf("it came as %q", kinds)
	}
}

func TestThePretendLetterboxForgets(t *testing.T) {
	_, b, v, c, pass := aBox(t)
	call := func(a letterbox.Ask) *letterbox.Got {
		t.Helper()
		got, err := c.Call(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	v.Write("contact", ver, nil)
	_, soon := v.Book("cut", time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC).Unix(), nil)
	_, late := v.Book("cut", time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC).Unix(), nil)
	if soon.No+late.No != "" {
		t.Fatalf("refused: %+v %+v", soon, late)
	}
	since := call(letterbox.Ask{}).Last
	pass(time.Minute)
	v.Write("contact", ver, nil)
	call(letterbox.Ask{Since: since})
	pass(13 * day)
	if call(letterbox.Ask{Since: since}); len(b.Letters) != 4 || len(b.Books) != 2 {
		t.Errorf("after 13 days %d letters and %d bookings are there", len(b.Letters), len(b.Books))
	}
	pass(3 * day)
	// The last letter was sent and never said to be here.
	if got := call(letterbox.Ask{Since: since}); len(b.Letters) != 1 || b.Books[soon.Number] != nil || b.Books[late.Number] == nil || got.Swept != since {
		t.Errorf("after 16 days %d letters are there, and it is swept up to %d of %d", len(b.Letters), got.Swept, since)
	}
	for range 4 {
		pass(50 * day)
		call(letterbox.Ask{Since: since})
	}
	if got := call(letterbox.Ask{Since: since}); len(b.Letters) != 0 || got.Late != 1 {
		t.Errorf("after half a year %d letters are there, and %d went", len(b.Letters), got.Late)
	}
}

// A computer that comes late, and a second one after it: the booking was over
// long ago and stays as long as its letter.
func TestThePretendLetterboxKeepsABookingWithItsLetter(t *testing.T) {
	_, b, v, c, pass := aBox(t)
	_, made := v.Book("cut", time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC).Unix(), nil)
	pass(20 * day)
	for range 3 {
		got, err := c.Call(t.Context(), letterbox.Ask{})
		if err != nil || len(got.Letters) != 1 || len(got.Books) != 1 || got.Books[0].Number != made.Number {
			t.Fatalf("%+v: %v", got, err)
		}
		pass(time.Second)
		if _, err := c.Call(t.Context(), letterbox.Ask{Since: got.Last}); err != nil {
			t.Fatal(err)
		}
		pass(day)
	}
	pass(13 * day)
	if _, err := c.Call(t.Context(), letterbox.Ask{}); err != nil || len(b.Books)+len(b.Letters) != 0 {
		t.Errorf("%d bookings and %d letters are left: %v", len(b.Books), len(b.Letters), err)
	}
}

// After a flood the real one deletes so many letters at once, and the next an
// hour later.
func TestThePretendLetterboxForgetsHourByHour(t *testing.T) {
	_, b, _, c, pass := aBox(t)
	got, err := c.Call(t.Context(), letterbox.Ask{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range int64(4500) {
		b.Letters = append(b.Letters, letterbox.Letter{N: got.Last - 4500 + i, ID: fmt.Sprintf("%032x", i), Kind: letterbox.KindForm})
	}
	ask := func(since int64, want int) {
		t.Helper()
		if _, err := c.Call(t.Context(), letterbox.Ask{Since: since}); err != nil || len(b.Letters) != want {
			t.Errorf("%d letters are there, and not %d: %v", len(b.Letters), want, err)
		}
	}
	ask(got.Last, 4500)
	pass(14*day + time.Hour)
	for _, want := range []int{2500, 500, 0} {
		ask(got.Last, want)
		pass(time.Minute)
		ask(got.Last, want)
		pass(time.Hour)
	}
}

func TestThePretendLetterboxTakesSoMuch(t *testing.T) {
	sky, b, v, c, pass := aBox(t)
	v.From = "2001:db8:1:2:3::4"
	for range 10 {
		if _, s := v.Write("contact", ver, nil); !s.OK {
			t.Fatalf("refused: %+v", s)
		}
	}
	v.From = "2001:db8:1:2:ffff::1"
	if _, s := v.Write("contact", ver, nil); s.No != "many" || s.Status != 429 {
		t.Errorf("one house sends as much as it likes: %+v", s)
	}
	v.From = ""
	for range 991 {
		v.Write("contact", ver, nil)
	}
	v.From = "192.0.2.9"
	_, first := v.Write("contact", ver, nil)
	if _, s := v.Write("contact", ver, nil); !first.OK || s.No != "many" {
		t.Errorf("after a thousand one house sends %+v and %+v", first, s)
	}
	v.From = ""
	for range 998 {
		v.Write("contact", ver, nil)
	}
	if _, s := v.Write("contact", ver, nil); s.No != "full" {
		t.Errorf("after two thousand: %+v", s)
	}
	pass(day)
	if _, s := v.Write("contact", ver, nil); !s.OK {
		t.Errorf("the next day: %+v", s)
	}

	for range 5 {
		v.Open("/", "", "")
	}
	got, err := c.Call(t.Context(), letterbox.Ask{SeenFrom: "2027-01-01"})
	if err != nil || len(got.Seen) != 2 || got.Seen[1].C != 3 {
		t.Errorf("%+v is counted: %v", got.Seen, err)
	}

	sky.Soon = 2 * time.Second
	if _, s := v.Write("contact", ver, nil); s.No != "soon" {
		t.Errorf("at once: %+v", s)
	}
	sky.Soon = 0
	pass(59 * day)
	if s := v.Open("/", "", ""); s.No != "" || s.Away != 59 {
		t.Errorf("after 59 days: %+v", s)
	}
	pass(day)
	if s := v.Open("/", "", ""); s.No != "closed" {
		t.Errorf("after 60 days: %+v", s)
	}
	if _, err := c.Call(t.Context(), letterbox.Ask{}); err != nil || b.Shut {
		t.Fatal(err)
	}
	if s := v.Open("/", "", ""); s.No != "" {
		t.Errorf("once this computer is back: %+v", s)
	}
}

func TestThePretendLetterboxCountsByTheDayInGreenwich(t *testing.T) {
	_, b, v, _, pass := aBox(t) // three in the morning there, a quarter to nine at the shop
	v.From = "203.0.113.5"
	write := func(want string) {
		t.Helper()
		if _, got := v.Write("contact", ver, nil); got.No != want {
			t.Errorf("it says %q, not %q", got.No, want)
		}
	}
	visits := func(n int) {
		for range n {
			v.Open("/", "", "")
		}
	}
	for range 10 {
		write("")
	}
	visits(2)
	pass(16 * time.Hour) // the shop's next day
	write("many")
	visits(2)
	days := map[string]bool{}
	for s := range b.Seen {
		days[s.Day] = true
	}
	if len(days) != 2 {
		t.Errorf("the visits of two days of the shop are %v", b.Seen)
	}
	pass(6 * time.Hour)
	write("")
	visits(4)
	sum := 0
	for s, n := range b.Seen {
		if s.What == "page" {
			sum += n
		}
	}
	if sum != 6 {
		t.Errorf("%d visits are counted in two days with three each: %v", sum, b.Seen)
	}
}
