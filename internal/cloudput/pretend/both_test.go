// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
)

type line = map[string]any

// both asks the real letterbox and the pretend one the same, a question at a
// time, at a time of its own making. What is asked is left to chance, and
// chance begins at the same place for the same seed.
//
// The real one falls asleep between two questions, and forgets what it has in
// its memory, and now and then something in it fails half way. Whoever asked
// then asks once more, and everything has to be as if nothing had been.
type both struct {
	t   *testing.T
	rnd *rand.Rand
	// bad is chance for what goes wrong, so that the questions stay the same.
	// Nothing does while it is calm.
	bad           *rand.Rand
	calm          bool
	slept, broken int
	sides         [2]*asker
	now           time.Time
	k             *letterbox.Keys
	// strangers are keys to sign with of another computer, and of one that
	// found out a half of this one's.
	strangers []letterbox.SignKey

	offer, hours int64 // the newest of each that was sent
	zone         string
	ids          []string // of letters sent
	starts       []int64  // that were free when somebody looked
	dates        []string
	own          []letterbox.Own
	steps        []string
}

// do asks both, and ends the test where they answer differently: from there on
// they are two.
func (b *both) do(what string, ask func(a *asker) map[string]any) map[string]any {
	b.t.Helper()
	real := b.sides[0]
	if b.bad.IntN(8) == 0 {
		real.hook("sleep", "{}")
		b.slept++
	}
	breaks := b.bad.IntN(4) == 0 && !b.calm
	if breaks {
		real.hook("breaks", fmt.Sprintf(`{"nth":%d}`, 1+b.bad.IntN(9)))
	}
	got := ask(real)
	if breaks {
		real.hook("breaks", "{}")
		if got["no"] == "later" {
			b.broken++
			got = ask(real)
		}
	}
	ask(b.sides[1])
	theirs, ours := b.sides[0].said[len(b.sides[0].said)-1], b.sides[1].said[len(b.sides[1].said)-1]
	if b.steps = append(b.steps, b.now.UTC().Format(time.DateTime)+" "+what+" -> "+theirs); theirs != ours {
		b.t.Fatalf("after\n%s\n%s", b.lately(), apart(theirs, ours))
	}
	return got
}

// hook has the real letterbox do what only the tests can (js/test/hook.js).
func (a *asker) hook(what, line string) {
	r, err := http.NewRequestWithContext(a.t.Context(), http.MethodPost, boxAt+"/test/"+what, strings.NewReader(line))
	if err != nil {
		a.t.Fatal(err)
	}
	r.Header.Set("X-Test-Ahead", strconv.FormatInt(time.Until(a.clock()).Milliseconds(), 10))
	resp, err := a.via.RoundTrip(r)
	if err != nil {
		a.t.Fatal(what, err)
	}
	_ = resp.Body.Close()
}

// lately is what was asked last, and as much of each answer as says enough.
func (b *both) lately() string {
	var out strings.Builder
	for _, s := range b.steps[max(0, len(b.steps)-15):] {
		fmt.Fprintf(&out, "  %.300s\n", s)
	}
	return out.String()
}

// apart is where two answers begin to differ.
func apart(theirs, ours string) string {
	at := 0
	for at < min(len(theirs), len(ours)) && theirs[at] == ours[at] {
		at++
	}
	part := func(s string) string { return s[max(0, at-300):min(len(s), at+300)] }
	return "the real one answers\n" + part(theirs) + "\nand the pretend one\n" + part(ours)
}

func (b *both) chance(of int) bool { return b.rnd.IntN(of) == 0 }

func pick[T any](b *both, list []T, or T) T {
	if len(list) == 0 {
		return or
	}
	return list[b.rnd.IntN(len(list))]
}

// odd is what nobody sends who means well.
func (b *both) odd() any {
	return pick(b, []any{nil, true, 5, -1, 1 << 40, 1.5, "", "x", "constructor", "__proto__", "ü\x00\n", []int{1}, []string{"/"}, line{}, line{"toString": 1, "valueOf": 1},
		json.RawMessage("1.0"), json.RawMessage("-0"), json.RawMessage("1e3"), strings.Repeat("a", 32), strings.Repeat("A", 32), strings.Repeat("y", 1900)}, nil)
}

// spoil now and then puts something odd in the place of one thing.
func (b *both) spoil(l line) line {
	if b.chance(5) {
		// By name, so that the same seed is always the same questions.
		names := slices.Sorted(maps.Keys(l))
		for range b.rnd.IntN(len(l)) + 1 {
			l[pick(b, names, "")] = b.odd()
		}
	}
	return l
}

func (b *both) house() string {
	return pick(b, []string{"10.1.1.1", "10.1.1.2", "10.1.1.3", "2001:db8:1:2::1", "2001:DB8:1:2:ffff::9", "2001:db8:1:3::1", "::ffff:10.1.1.1", "", "::1", "nonsense", "10.1.1." + strconv.Itoa(b.rnd.IntN(250))}, "")
}

func (b *both) page(what, path string, l line, sealed int, more func(a *asker, l line)) map[string]any {
	from, origin := b.house(), shop
	if b.chance(40) {
		origin = pick(b, []string{"", "null", "https://elsewhere.example"}, "")
	}
	return b.do(what, func(a *asker) map[string]any {
		mine := line{}
		for k, v := range l {
			mine[k] = v
		}
		if more != nil {
			more(a, mine)
		}
		text, err := json.Marshal(mine)
		if err != nil {
			b.t.Fatal(err)
		}
		head := map[string]string{"Origin": origin, "Cf-Connecting-Ip": from}
		for k, v := range head {
			if v == "" {
				delete(head, k)
			}
		}
		return a.send(path, http.MethodPost, path, head, append(append(text, '\n'), bytes.Repeat([]byte{7}, sealed)...))
	})
}

func (b *both) size() int {
	return pick(b, []int{2710, 2710, 2710, 2710, 3734, 5782, 9878, 18070, 34454, 67222, 0, 2711, 1686}, 0)
}

func (b *both) step() {
	switch n := b.rnd.IntN(100); {
	case n < 12:
		l := b.spoil(line{"page": pick(b, []string{"/", "/menu", "/no"}, ""), "first": b.chance(2), "count": !b.chance(4),
			"from": pick(b, []string{"example.com", "a.b.example", "localhost", "192.168.1.5", "a..b", "-.-", "..", "EXAMPLE.com", "x.y", strings.Repeat("a", 79) + ".bc", ""}, ""),
			"code": pick(b, []string{"door", "", "no"}, "")})
		b.page("hello", "/1/hello", l, 0, nil)
	case n < 20:
		from := pick(b, append(b.dates, "", "2000-01-01", "2999-01-01", "%00", "x"), "")
		service := pick(b, []string{"cut", "cut", "talk", "none", "toString", ""}, "")
		got := b.do("free", func(a *asker) map[string]any {
			return a.send("free "+service+" "+from, http.MethodGet, "/1/free?s="+service+"&from="+from, map[string]string{"Origin": shop}, nil)
		})
		days, _ := got["days"].([]any)
		for _, d := range days {
			day := d.(map[string]any)
			b.dates = append(b.dates, day["date"].(string))
			for _, at := range day["times"].([]any) {
				b.starts = append(b.starts, int64(at.([]any)[0].(float64)))
			}
		}
		if len(b.starts) > 40 {
			b.starts, b.dates = b.starts[len(b.starts)-40:], b.dates[max(0, len(b.dates)-9):]
		}
	case n < 38:
		id := b.id()
		if b.chance(6) {
			id = pick(b, b.ids, id)
		}
		b.ids = append(b.ids, id)
		name := pick(b, []string{"contact", "contact", "contact", "long", "-test", "none"}, "")
		l := line{"name": name, "ver": map[string]string{"contact": ver, "long": "aaaaaaaaaaaaaaaa", "-test": "0", "none": ver}[name], "id": id, "key": b.rnd.IntN(3), "stamp": ""}
		b.page("put", "/1/put", l, b.size(), b.stamped(l))
	case n < 56:
		id := b.id()
		if b.chance(8) {
			id = pick(b, b.ids, id)
		}
		b.ids = append(b.ids, id)
		start := pick(b, b.starts, 5)
		if b.chance(6) {
			start += pick(b, []int64{300, -300, 60, 1, 86400, -900, 3600}, 0)
		}
		l := line{"service": pick(b, []string{"cut", "cut", "talk", "none"}, ""), "start": start, "id": id, "code": letterbox.CodeHash("code"), "key": 1 + b.rnd.IntN(2), "stamp": ""}
		size := 2710
		if b.chance(5) {
			size = b.size()
		}
		b.page("book", "/1/book", l, size, b.stamped(l))
		b.numbers()
	case n < 66:
		i, path := b.rnd.IntN(1+len(b.sides[0].numbers)), pick(b, []string{"/1/mine", "/1/cancel"}, "")
		l := b.spoil(line{"number": "20350101-aaaaaaaaaaaa", "code": pick(b, []string{"code", "code", "code", "x"}, "")})
		b.page(path, path, l, 0, func(a *asker, l line) {
			if _, ok := l["number"].(string); ok && i < len(a.numbers) {
				l["number"] = a.numbers[i]
			}
		})
	case n < 69:
		b.do("calendar", func(a *asker) map[string]any {
			return a.send("calendar", http.MethodGet, "/1/calendar/"+strings.Repeat("A", 43)+".ics", nil, nil)
		})
	case n < 90:
		b.computer()
	case n < 93:
		b.refused()
	default:
		b.pass()
	}
}

func (b *both) id() string { return fmt.Sprintf("%016x%016x", b.rnd.Uint64(), b.rnd.Uint64()) }

// stamped brings a stamp each of the two gave: mostly one that is good.
func (b *both) stamped(l line) func(*asker, line) {
	if b.chance(3) || len(b.sides[0].stamps) == 0 {
		b.page("a page opens", "/1/hello", line{"count": false}, 0, nil)
		b.now = b.now.Add(3 * time.Second)
	}
	i := 0
	if n := len(b.sides[0].stamps); n > 0 {
		if i = n - 1; b.chance(8) {
			i = b.rnd.IntN(n)
		}
	}
	b.spoil(l)
	return func(a *asker, l line) {
		if l["stamp"] == "" && i < len(a.stamps) {
			l["stamp"] = a.stamps[i]
		}
	}
}

// numbers has both remember what was booked last.
func (b *both) numbers() {
	if n := len(b.sides[0].numbers); n > 30 {
		for _, a := range b.sides {
			a.numbers = a.numbers[n-30:]
		}
	}
}

// pass is time going by, and the computer asking then: the real one tidies up
// by an alarm as well, which does not ring by this clock. Tidying up that fails
// stops nobody and is done by the next question, so it does not fail here
// (box-days.test.mjs has that).
func (b *both) pass() {
	b.calm = true
	defer func() { b.calm = false }()
	const s = time.Second
	d := pick(b, []time.Duration{3 * s, 3 * s, 70 * s, time.Hour + 7*s, time.Hour + 7*s, 7*time.Hour + 7*s, day + 7*s, day + 7*s, 3*day + 7*s, 15*day + 7*s, 61*day + 7*s, 181*day + 7*s}, 0)
	b.now = b.now.Add(d)
	b.ask("the computer comes after "+d.String(), line{}, nil, nil)
	if d > 10*day {
		b.newHours()
	}
}

func (b *both) newHours() {
	week := map[string][]booking.Span{}
	for _, d := range booking.Days {
		week[d] = pick(b, [][]booking.Span{{{From: "09:00", To: "18:00"}}, {{From: "00:00", To: "24:00"}}, {{From: "08:03", To: "10:00"}, {From: "13:00", To: "15:30"}}, nil}, nil)
	}
	if b.zone == "" || b.chance(4) {
		b.zone = pick(b, []string{"Asia/Kathmandu", "Europe/London", "America/New_York", "America/Santiago", "Pacific/Auckland"}, "")
	}
	setup := &booking.Setup{Zone: b.zone, AheadDays: 1 + b.rnd.IntN(40), NoticeHours: pick(b, []int{0, 2, 24}, 0), Week: week, AtOnce: 1 + b.rnd.IntN(3),
		Paused: b.chance(8), Feed: booking.FeedHash(strings.Repeat("A", 43))}
	closed := []string{}
	if b.chance(6) {
		closed = append(closed, "contact")
	}
	b.hours++
	h, err := letterbox.HoursOf(setup, closed, b.hours, b.now)
	if err != nil {
		b.t.Fatal(err)
	}
	b.ask("new hours", line{"hours": h}, nil, nil)
}

func (b *both) newOffer() *letterbox.Offer {
	b.offer++
	o := &letterbox.Offer{Rev: b.offer, Set: "x", Origins: []string{shop}, Views: 20, Pages: []string{"/", "/menu"}, Codes: []string{"door"},
		Forms:    map[string]letterbox.FormOffer{"contact": {Ver: []string{ver}, Max: 4096}, "long": {Ver: []string{"bbbbbbbbbbbbbbbb", "aaaaaaaaaaaaaaaa"}, Max: 65536}, "-test": {Ver: []string{"0"}, Max: 1024}},
		Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Cut", Minutes: 45, Buffer: 15}, "talk": {Title: "", Minutes: 30}}}
	if b.chance(5) {
		delete(o.Forms, "contact")
	}
	if b.chance(5) {
		delete(o.Services, "talk")
	}
	if b.chance(4) {
		o.Key = 1 + b.rnd.Uint32N(2) // what is locked with an older key is not taken
	}
	return o
}

// computer is a question of the computer's, made of any of its parts.
func (b *both) computer() {
	l, size := line{}, 0
	if b.chance(8) {
		l["offer"] = b.newOffer()
	}
	if b.chance(6) {
		b.newHours()
	}
	if b.chance(20) {
		l["offer"] = &letterbox.Offer{Rev: 0, Origins: []string{}, Forms: map[string]letterbox.FormOffer{}, Services: map[string]letterbox.ServiceOffer{}}
	}
	var own []letterbox.Own
	for range b.rnd.IntN(3) * b.rnd.IntN(2) {
		o := pick(b, b.own, letterbox.Own{})
		if o.Number == "" || b.chance(2) {
			start := pick(b, b.starts, b.now.Unix()/300*300)
			o = letterbox.Own{ID: b.id(), Service: "cut", Start: start, Minutes: 45, Until: start + 3600, Key: 1, Len: 2710}
			o.Number = time.Unix(start, 0).UTC().Format("20060102") + "-" + o.ID[:12]
			if b.chance(3) {
				o.Service, o.Blocked, o.Len, o.Key = "", true, 0, 0
			}
			b.own = append(b.own, o)
		}
		o.Gone = b.chance(2)
		own, size = append(own, o), size+o.Len
	}
	if own != nil {
		l["own"] = own
	}
	var erase []string
	for range b.rnd.IntN(3) * b.rnd.IntN(2) {
		erase = append(erase, pick(b, append(b.ids, b.id()), ""))
	}
	if b.chance(12) {
		l["shut"] = true
	} else if b.chance(3) {
		l["shut"] = false
	}
	if b.chance(3) {
		l["max"] = pick(b, []int{1, 2800, 12000, 300000}, 0)
	}
	if b.chance(3) {
		l["seenfrom"] = pick(b, append(b.dates, "2020-01-01"), "")
	}
	if b.chance(10) {
		l["seenbefore"] = pick(b, append(b.dates, "2020-01-01"), "")
	}
	if b.chance(5) {
		l["want"] = []string{"setup"}
	}
	// A number this has, one from before it had any, or one there never was.
	i, other, take := b.rnd.IntN(1+len(b.sides[0].lasts)), pick(b, []int64{0, 0, 1, -5, b.now.Add(time.Hour).UnixMilli()}, 0), b.chance(6)
	booked := b.rnd.IntN(1 + len(b.sides[0].numbers))
	b.ask("the computer", l, make([]byte, size), func(a *asker, l line) {
		l["since"] = other
		if i < len(a.lasts) {
			l["since"] = a.lasts[i]
		}
		names := append([]string{}, erase...)
		if take && booked < len(a.numbers) {
			names = append(names, a.numbers[booked])
		}
		if len(names) > 0 {
			l["erase"] = names
		}
	})
	// A visitor's booking that is called off at the computer.
	if b.chance(6) && booked < len(b.sides[0].numbers) {
		b.ask("calling one off", line{}, nil, func(a *asker, l line) {
			start := a.start(b.t, booked)
			l["own"] = []letterbox.Own{{Number: a.numbers[booked], ID: strings.Repeat("e", 32), Service: "cut", Start: start, Minutes: 45, Until: start + 3600, Gone: true}}
		})
	}
}

// start is a moment on the day the number of a booking names.
func (a *asker) start(t *testing.T, i int) int64 {
	day, err := time.Parse("20060102", a.numbers[i][:8])
	if err != nil {
		t.Fatal(err)
	}
	return day.Unix() + 3600
}

// ask is a question of the computer's, and the answer has to be one that it
// reads.
func (b *both) ask(what string, l line, sealed []byte, more func(*asker, line)) map[string]any {
	return b.do(what, func(a *asker) map[string]any {
		mine := line{}
		for k, v := range l {
			mine[k] = v
		}
		if more != nil {
			more(a, mine)
		}
		got := a.pc("pc", mine, sealed)
		if last := number(got, "last"); last > 0 {
			if a.lasts = append(a.lasts, last); len(a.lasts) > 9 {
				a.lasts = a.lasts[1:]
			}
			since, _ := mine["since"].(int64)
			c := &letterbox.Client{At: boxAt, Keys: b.k, Now: a.now, HTTP: &http.Client{Transport: again(a.answer)}}
			if _, err := c.Call(b.t.Context(), letterbox.Ask{Since: max(0, since)}); err != nil {
				b.t.Fatalf("after\n%s\nan answer that this computer does not take: %v\n%s", b.lately(), err, a.said[len(a.said)-1])
			}
		}
		return got
	})
}

// again is an answer that was given already.
type again []byte

func (g again) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(g)), Request: r}, nil
}

// refused is a question of the computer's that is signed wrongly, or at a
// wrong time.
func (b *both) refused() {
	other, off := b.chance(3), pick(b, []time.Duration{-61 * time.Second, 61 * time.Second, -59 * time.Second, 58 * time.Second, -400 * day, 400 * day}, 0)
	same := b.chance(4)
	b.do("signed wrongly", func(a *asker) map[string]any {
		with, at := a.k.Sign, a.now().Add(off).UnixMilli()
		if other {
			with = pick(b, b.strangers, with)
		}
		if same {
			at = a.time
		}
		got := a.pcAt("pc", at, with, line{"shut": false}, nil)
		if got["no"] == nil {
			a.time = max(a.time, at)
		}
		return got
	})
}

// bothOf has a real letterbox and a pretend one that nobody has asked anything.
func bothOf(t *testing.T, seed uint64) *both {
	t.Helper()
	k, err := letterbox.NewKeys("0123456789abcdef01234567")
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := letterbox.NewKeys(k.App)
	if err != nil {
		t.Fatal(err)
	}
	real, sky := aRuntime(t), pretend.New(t)
	real.clock = true
	real.put(k)
	b := &both{t: t, rnd: rand.New(rand.NewPCG(seed, 0)), bad: rand.New(rand.NewPCG(seed, 1)), k: k, now: time.Date(2035, 1, 8, 0, 15, 7, 100e6, time.UTC)}
	clock := func() time.Time { return b.now }
	mine, theirs := k.Sign, stranger.Sign
	b.strangers = []letterbox.SignKey{theirs, {P384: mine.P384, MLDSA: theirs.MLDSA}, {P384: theirs.P384, MLDSA: mine.MLDSA}}
	sky.Now, sky.Soon = clock, 2*time.Second
	sky.Home = "mine"
	putBox(t, sky, k)
	b.sides = [2]*asker{{via: real}, {via: sky}}
	for _, a := range b.sides {
		a.t, a.k, a.ids, a.clock = t, k, map[string]string{}, clock
	}
	return b
}

// from is what one of a crowd sends, each from a place of its own.
func (b *both) from(what, path string, place int, l line, sealed int) map[string]any {
	return b.do(what, func(a *asker) map[string]any {
		if l["stamp"] != nil {
			l["stamp"] = a.stamps[0]
		}
		return a.page(what, path, fmt.Sprintf("10.9.%d.%d", place>>8, place&255), l, make([]byte, sealed))
	})
}

// Every limit there is, met by both of them at the same one of a crowd.
func TestTheyAnswerAlikeInACrowd(t *testing.T) {
	b := bothOf(t, 1)
	offer := b.newOffer()
	offer.Key = 0
	offer.Forms = map[string]letterbox.FormOffer{"contact": {Ver: []string{ver}, Max: 4096}, "-test": {Ver: []string{"0"}, Max: 1024}}
	offer.Views, offer.Pages, offer.Codes = 340, nil, nil
	for i := range 310 {
		offer.Pages, offer.Codes = append(offer.Pages, fmt.Sprintf("/p%d", i)), append(offer.Codes, fmt.Sprintf("c%d", i))
	}
	b.ask("the offer", line{"offer": offer}, nil, nil)
	week := map[string][]booking.Span{}
	for _, d := range booking.Days {
		week[d] = []booking.Span{{From: "00:00", To: "24:00"}}
	}
	hours, err := letterbox.HoursOf(&booking.Setup{Zone: "Asia/Kathmandu", AheadDays: 30, Week: week, AtOnce: 2}, []string{}, 1, b.now)
	if err != nil {
		t.Fatal(err)
	}
	b.ask("the hours", line{"hours": hours}, nil, nil)

	refused := map[string]int{}
	note := func(got map[string]any) {
		if no, _ := got["no"].(string); no != "" {
			refused[no]++
		}
	}
	for i := range 345 {
		b.from("a visit", "/1/hello", i, line{"page": fmt.Sprintf("/p%d", i), "code": fmt.Sprintf("c%d", i%310), "from": fmt.Sprintf("s%d.example", i), "first": true, "count": true}, 0)
	}
	b.ask("the counts", line{"seenfrom": "2000-01-01"}, nil, nil)

	b.now = b.now.Add(3 * time.Second)
	for i := range 2300 {
		// From the second half on, one place sends twice.
		place := i
		if i%50 == 1 {
			place = i - 1
		}
		note(b.from("a letter", "/1/put", place, line{"name": "contact", "ver": ver, "id": b.id(), "key": 1, "stamp": ""}, 2710))
	}
	for i := range 210 {
		note(b.from("a trial", "/1/put", i/40, line{"name": "-test", "ver": "0", "id": b.id(), "key": 1, "stamp": ""}, 2710))
	}
	first := hours.Days[2].Clock[0].Unix
	for i := range 340 {
		place := i
		if i%20 < 5 {
			place = i - i%20
		}
		note(b.from("a booking", "/1/book", place, line{"service": "cut", "start": first + int64(i/2)*3600, "id": b.id(), "code": letterbox.CodeHash("code"), "key": 1, "stamp": ""}, 2710))
	}
	for _, no := range []string{"many", "full"} {
		if refused[no] < 30 {
			t.Errorf("%d are told %q", refused[no], no)
		}
	}

	// All of it is fetched, in as many looks as it takes.
	rounds, ids := 0, []string{}
	for more := true; more; rounds++ {
		got := b.ask("a look", line{"seenfrom": "2000-01-01"}, nil, func(a *asker, l line) { l["since"] = a.up })
		for _, a := range b.sides {
			a.up = a.lasts[len(a.lasts)-1]
		}
		letters, _ := got["letters"].([]any)
		for _, l := range letters {
			ids = append(ids, l.(map[string]any)["id"].(string))
		}
		more, _ = got["more"].(bool)
	}
	if len(ids) < 2300 || rounds < 10 {
		t.Errorf("%d letters came in %d looks", len(ids), rounds)
	}
	b.ask("erasing many", line{"erase": ids[:500]}, nil, nil)
	b.ask("what was erased", line{"since": 0, "max": 1}, nil, nil)
	b.ask("all that is erased and came after", line{}, nil, func(a *asker, l line) { l["since"] = a.up })
	t.Logf("%d questions, %v; %d letters came in %d looks; it fell asleep %d times, and %d failed half way", len(b.steps), refused, len(ids), rounds, b.slept, b.broken)
}

func TestTheyAnswerAlikeWhateverIsAsked(t *testing.T) {
	seeds, steps := []uint64{1, 2, 3, 4}, 500
	if s := os.Getenv("QZ_SEED"); s != "" {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seeds, steps = nil, 2000
		for i := range uint64(20) {
			seeds = append(seeds, n+i)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			b := bothOf(t, seed)
			b.ask("the first offer", line{"offer": b.newOffer()}, nil, nil)
			b.newHours()
			for range steps {
				b.step()
			}
			refusals := map[string]int{}
			for _, s := range b.steps {
				_, no, ok := strings.Cut(s, `"no":"`)
				if no, _, _ = strings.Cut(no, `"`); !ok {
					no = "yes"
				}
				refusals[no]++
			}
			t.Logf("%d questions: %v; it fell asleep %d times, and %d failed half way", len(b.steps), refusals, b.slept, b.broken)
		})
	}
}
