// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// The whole way from somebody who writes to the computer that reads it, once
// with the real letterbox in Cloudflare's own runtime and once with the
// pretend one. Nothing in the first is pretend but the line between them.

// world is one of the two.
type world struct {
	*testing.T
	sky  *pretend.Cloudflare
	line http.RoundTripper
	// put puts the letterbox of these keys there, or in the place of the one
	// before.
	put func(*letterbox.Keys)
}

func inBoth(t *testing.T, do func(w world)) {
	t.Run("the real one", func(t *testing.T) {
		r := aRuntime(t)
		do(world{t, r.sky, r, r.put})
	})
	t.Run("the pretend one", func(t *testing.T) {
		sky := pretend.New(t)
		sky.Home, sky.Soon = "mine", 2*time.Second
		do(world{t, sky, sky, func(k *letterbox.Keys) { putBox(t, sky, k) }})
	})
}

func (w world) client(k *letterbox.Keys) *letterbox.Client {
	return &letterbox.Client{At: boxAt, Keys: k, HTTP: &http.Client{Transport: w.line}}
}

func (w world) visitor(k *letterbox.Keys) *pretend.Visitor {
	return &pretend.Visitor{Sky: w.sky, Line: w.line, At: boxAt, Origin: shop, Keys: k}
}

func (w world) call(c *letterbox.Client, a letterbox.Ask) *letterbox.Got {
	w.Helper()
	// Two computers never ask in the same moment, and the pretend one answers
	// as fast as that.
	time.Sleep(2 * time.Millisecond)
	got, err := c.Call(w.Context(), a)
	if err != nil {
		w.Fatal(err)
	}
	return got
}

// reads opens a letter, and gives what is in it.
func (w world) reads(k *letterbox.Keys, l letterbox.Letter) map[string]any {
	w.Helper()
	plain, err := letterbox.Open(k, letterbox.About{Kind: l.Kind, Name: l.Name, Ver: l.Ver, ID: l.ID, Start: l.Start, Code: l.Code}, l.Sealed)
	in := map[string]any{}
	if err == nil {
		err = json.Unmarshal(plain, &in)
	}
	if err != nil {
		w.Fatalf("a %s does not open: %v", l.Kind, err)
	}
	return in
}

func bookingOf(got *letterbox.Got, number string) *letterbox.Booked {
	i := slices.IndexFunc(got.Books, func(b letterbox.Booked) bool { return b.Number == number })
	if i < 0 {
		return nil
	}
	return &got.Books[i]
}

func TestTheWholeWay(t *testing.T) {
	inBoth(t, func(w world) {
		k, err := letterbox.NewKeys("0123456789abcdef01234567")
		if err != nil {
			w.Fatal(err)
		}
		w.put(k)
		c, v := w.client(k), w.visitor(k)
		if err := c.Ready(w.Context()); err != nil {
			w.Fatal(err)
		}
		if s := v.Open("/", "", ""); s.No != "closed" {
			w.Errorf("before it knows anything it says %+v", s)
		}
		week := map[string][]booking.Span{}
		for _, d := range booking.Days {
			week[d] = []booking.Span{{From: "09:00", To: "18:00"}}
		}
		hours, err := letterbox.HoursOf(&booking.Setup{Zone: "America/New_York", AheadDays: 30, Week: week}, nil, 3, time.Now())
		if err != nil {
			w.Fatal(err)
		}
		offer := &letterbox.Offer{Rev: 1, Origins: []string{shop}, Views: 100, Pages: []string{"/"}, Codes: []string{"door"},
			Forms:    map[string]letterbox.FormOffer{"contact": {Ver: []string{ver}, Max: 4096}, "-test": {Ver: []string{"0"}, Max: 1024}},
			Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Cut", Minutes: 45, Buffer: 15}}}
		got := w.call(c, letterbox.Ask{Offer: offer, Hours: hours, Setup: true})
		if got.Offer != 1 || got.Hours != 3 || got.Setup != hours.Setup || len(got.Old) != 0 {
			w.Fatalf("it knows %+v", got)
		}
		self, before := got.Self, got.Last

		// A form, and a booking.
		v.Stamp = v.Open("/", "example.com", "door").Stamp
		if _, s := v.Write("contact", ver, nil); s.No != "soon" {
			w.Errorf("written within a moment: %+v", s)
		}
		time.Sleep(2100 * time.Millisecond)
		id, s := v.Write("contact", ver, map[string]string{"name": "Maya", "message": "ü 😀 <b>"})
		if !s.OK {
			w.Fatalf("a form: %+v", s)
		}
		free := v.Free("cut", "")
		if len(free.Days) != 7 || free.Zone != "New York time" {
			w.Fatalf("it is free at %+v", free)
		}
		times := append(slices.Clone(free.Days[2].Times), free.Days[3].Times...)
		code, s := v.Book("cut", times[0].At, map[string]string{"name": "Maya", "email": "maya@example.com"})
		if !s.OK || s.When != free.Days[2].Words+" at "+times[0].Label {
			w.Fatalf("a booking: %+v", s)
		}
		number := s.Number

		// Ten at once for one time.
		said, all := make([]pretend.Said, 10), sync.WaitGroup{}
		for i := range said {
			all.Go(func() {
				one := *v
				_, said[i] = one.Book("cut", times[1].At, nil)
			})
		}
		all.Wait()
		ok, taken := 0, 0
		for _, s := range said {
			if s.OK {
				ok++
			} else if s.No == "taken" {
				taken++
			}
		}
		if ok != 1 || taken != 9 {
			w.Errorf("of ten at once %d have it, and %d are told that it is taken", ok, taken)
		}

		got = w.call(c, letterbox.Ask{Since: before, SeenFrom: "2020-01-01"})
		if len(got.Letters) != 3 || len(got.Books) != 2 || got.Letters[0].ID != id || got.More {
			w.Fatalf("there came %+v", got)
		}
		if in := w.reads(k, got.Letters[0]); !reflect.DeepEqual(in["values"], map[string]any{"name": "Maya", "message": "ü 😀 <b>"}) {
			w.Errorf("the form says %v", in)
		}
		if in := w.reads(k, got.Letters[1]); in["email"] != "maya@example.com" || in["code"] != code {
			w.Errorf("the booking says %v", in)
		}
		if b := bookingOf(got, number); b == nil || b.Start != times[0].At || b.Minutes != 45 || b.Until != b.Start+3600 || b.Code != letterbox.CodeHash(code) || b.Own != 0 || b.Gone != 0 {
			w.Errorf("the booking is %+v", b)
		}
		counted := map[string]int{}
		for _, s := range got.Seen {
			counted[s.What+" "+s.Name] += s.C
		}
		if want := map[string]int{"page /": 1, "from example.com": 1, "code door": 1}; !reflect.DeepEqual(counted, want) {
			w.Errorf("there was counted %v", counted)
		}
		kept := got.Last

		// The owner's own booking, and a time that is not free.
		own := func(at int64, service string) letterbox.Own {
			o := letterbox.Own{ID: strings.Repeat("c", 31) + map[string]string{"cut": "1", "": "2"}[service], Service: service, Start: at, Minutes: 45, Until: at + 2700, Blocked: service == ""}
			o.Number = time.Unix(at, 0).UTC().Format("20060102") + "-00000000000" + o.ID[31:]
			if service != "" {
				if o.Sealed, err = letterbox.Seal(k, letterbox.About{Kind: letterbox.KindOwn, Name: service, ID: o.ID, Start: at}, []byte(`{"name":"on the telephone"}`)); err != nil {
					w.Fatal(err)
				}
			}
			return o
		}
		mine, blocked := own(times[2].At, "cut"), own(times[3].At, "")
		got = w.call(c, letterbox.Ask{Since: kept, Own: []letterbox.Own{mine, blocked}})
		if len(got.Letters) != 1 || len(got.Books) != 2 || w.reads(k, got.Letters[0])["name"] != "on the telephone" {
			w.Errorf("of its own came back %+v", got)
		}
		for _, at := range times[:4] {
			if _, s := v.Book("cut", at.At, nil); s.No != "taken" {
				w.Errorf("%s is given away twice: %+v", at.Label, s)
			}
		}

		// Cancelled by whoever booked, and by the owner.
		if s := v.Cancel(number, "no"); s.No != "booking" {
			w.Errorf("with a wrong code: %+v", s)
		}
		if s := v.Cancel(number, code); s.State != "cancelled" {
			w.Errorf("cancelling: %+v", s)
		}
		again, s := v.Book("cut", times[0].At, nil)
		if !s.OK {
			w.Errorf("it is free again: %+v", s)
		}
		off := letterbox.Own{Number: s.Number, ID: strings.Repeat("d", 32), Service: "cut", Start: times[0].At, Minutes: 45, Until: times[0].At + 3600, Gone: true}
		got = w.call(c, letterbox.Ask{Since: got.Last, Own: []letterbox.Own{off}})
		if b := bookingOf(got, number); b == nil || b.By != "visitor" || b.Gone == 0 {
			w.Errorf("what the visitor cancelled is %+v", b)
		}
		if b := bookingOf(got, s.Number); b == nil || b.By != "site" || b.Gone == 0 || b.ID == off.ID {
			w.Errorf("what the owner cancelled is %+v", b)
		}
		if s := v.Mine(s.Number, again); s.State != "cancelled" {
			w.Errorf("whoever booked is told %+v", s)
		}
		last := got.Last

		// An old copy of the computer knows less, and everything comes again.
		old := w.client(k)
		if got = w.call(old, letterbox.Ask{Since: before}); len(got.Letters) != 5 || len(got.Books) != 5 || got.Self != self || got.Last != last {
			w.Errorf("to an old copy came %d letters and %d bookings, up to %d of %d", len(got.Letters), len(got.Books), got.Last, last)
		}
		// And it hears of what was erased after it was made.
		w.call(c, letterbox.Ask{Since: last, Erase: []string{id, number}})
		got = w.call(old, letterbox.Ask{Since: before})
		if len(got.Letters) != 3 || len(got.Erased) != 2 || !slices.Contains(got.Erased, id) || slices.ContainsFunc(got.Letters, func(l letterbox.Letter) bool { return l.ID == id || l.Number == number }) {
			w.Errorf("after erasing came %d letters, and %v is gone", len(got.Letters), got.Erased)
		}
		// Older hours of its own are not taken, and it says so.
		less := *hours
		less.Rev, less.Paused = 2, true
		if got = w.call(old, letterbox.Ask{Since: got.Last, Hours: &less, Setup: true}); !slices.Equal(got.Old, []string{"hours"}) || got.Hours != 3 || got.Setup != hours.Setup {
			w.Errorf("with older hours it says %v, and has %d", got.Old, got.Hours)
		}

		// Counts that are kept here go there.
		if got = w.call(c, letterbox.Ask{Since: last, SeenFrom: "2020-01-01", SeenBefore: "2999-01-01"}); len(got.Seen) != 0 {
			w.Errorf("still counted: %+v", got.Seen)
		}

		// Somebody else's key does nothing at all.
		other, err := letterbox.NewKeys(k.App)
		if err != nil {
			w.Fatal(err)
		}
		if _, err := w.client(other).Call(w.Context(), letterbox.Ask{Shut: true}); !errors.Is(err, letterbox.ErrOther) {
			w.Errorf("with another key: %v", err)
		}

		// A new key for letters. The page before it is still open somewhere.
		page := *k
		page.Letters = slices.Clone(k.Letters)
		if err := k.Renew(time.Now(), false); err != nil {
			w.Fatal(err)
		}
		behind := w.visitor(&page)
		behind.Stamp = v.Stamp
		_, one := behind.Write("contact", ver, map[string]string{"with": "the old key"})
		_, two := v.Write("contact", ver, map[string]string{"with": "the new key"})
		if !one.OK || !two.OK {
			w.Fatalf("after a new key: %+v, %+v", one, two)
		}
		got = w.call(c, letterbox.Ask{Since: last})
		if len(got.Letters) != 2 || got.Letters[0].Key != 1 || got.Letters[1].Key != 2 {
			w.Fatalf("after a new key came %+v", got)
		}
		for i, want := range []string{"the old key", "the new key"} {
			if in := w.reads(k, got.Letters[i]); !reflect.DeepEqual(in["values"], map[string]any{"with": want}) {
				w.Errorf("letter %d says %v", i, in)
			}
		}
		if _, err := letterbox.Open(&page, letterbox.About{Kind: "form", Name: "contact", Ver: ver, ID: got.Letters[1].ID}, got.Letters[1].Sealed); !errors.Is(err, letterbox.ErrLocked) {
			w.Errorf("the old key opens what the new one locked: %v", err)
		}

		// The clock of the computer is wrong, one way and the other.
		for _, off := range []time.Duration{2 * time.Minute, -2 * time.Minute, time.Hour, -time.Hour, 400 * day, -400 * day} {
			c := w.client(k)
			c.Now = func() time.Time { return time.Now().Add(off) }
			got, err := c.Call(w.Context(), letterbox.Ask{Since: last, Hours: hours})
			var wrong letterbox.ErrClock
			if got == nil || errors.As(err, &wrong) != (off.Abs() > 5*time.Minute) || (wrong.Off != 0 && (wrong.Off-off).Abs() > 5*time.Second) || len(got.Letters) != 2 {
				w.Errorf("with a clock that is %v off: %v, %v", off, got != nil, err)
			}
		}

		// Closing, and open again with the next time it goes online.
		if got = w.call(c, letterbox.Ask{Since: last, Shut: true}); len(got.Letters) != 2 {
			w.Errorf("closing it, %d letters came", len(got.Letters))
		}
		if _, s := v.Write("contact", ver, nil); s.No != "closed" || v.Open("/", "", "").No != "closed" || v.Free("cut", "").No != "closed" {
			w.Errorf("closed, it says %+v", s)
		}
		offer.Rev = 2
		if w.call(c, letterbox.Ask{Since: last, Offer: offer}); v.Open("/", "", "").No != "" {
			w.Error("it does not open again")
		}

		// A second computer, from a copy. It puts its own key there, and from
		// then on the first is not heard any more.
		copied, err := k.ForBackup()
		if err != nil {
			w.Fatal(err)
		}
		k2, err := letterbox.FromBackup(copied)
		if err != nil {
			w.Fatal(err)
		}
		second := w.client(k2)
		if _, err := second.Call(w.Context(), letterbox.Ask{}); !errors.Is(err, letterbox.ErrOther) {
			w.Errorf("before it is put there: %v", err)
		}
		w.put(k2)
		if err := second.Ready(w.Context()); err != nil {
			w.Fatal(err)
		}
		if _, err := c.Call(w.Context(), letterbox.Ask{Since: last}); !errors.Is(err, letterbox.ErrOther) {
			w.Errorf("the first computer: %v", err)
		}
		got = w.call(second, letterbox.Ask{})
		if got.Self != self || len(got.Letters) != 5 || len(got.Erased) != 2 || got.Offer != 2 {
			w.Errorf("to the second computer came %d letters, %d erased, and offer %d", len(got.Letters), len(got.Erased), got.Offer)
		}
		for _, l := range got.Letters {
			w.reads(k2, l)
		}
		if err := second.Test(w.Context(), shop); err != nil {
			w.Errorf("trying it out: %v", err)
		}
	})
}
