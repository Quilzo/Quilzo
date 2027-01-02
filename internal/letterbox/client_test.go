// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
)

const (
	app     = "0123456789abcdef01234567"
	origin  = "https://bakery.mine.workers.dev"
	version = "5f0c1b2a3d4e5f60"
)

// place is a letterbox that is there, with somebody at each end.
type place struct {
	sky     *pretend.Cloudflare
	box     *pretend.Box
	keys    *letterbox.Keys
	client  *letterbox.Client
	visitor *pretend.Visitor
}

func aPlace(t *testing.T) place {
	t.Helper()
	was := letterbox.Waits
	letterbox.Waits.Open, letterbox.Waits.Pause, letterbox.Waits.Longest, letterbox.Waits.Ready = 0, time.Millisecond, 2*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { letterbox.Waits = was })
	k, err := letterbox.NewKeys(app)
	if err != nil {
		t.Fatal(err)
	}
	all := []booking.Span{{From: "00:00", To: "24:00"}}
	week := map[string][]booking.Span{}
	for _, d := range booking.Days {
		week[d] = all
	}
	hours, err := letterbox.HoursOf(&booking.Setup{Zone: "Asia/Kathmandu", AheadDays: 7, Week: week}, nil, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sky := pretend.New(t)
	at, box := sky.Put("bakery-letterbox", k, &letterbox.Offer{Rev: 1, Set: "one", Origins: []string{origin}, Views: 1000, Pages: []string{"/"}, Codes: []string{"door"},
		Forms:    map[string]letterbox.FormOffer{"contact": {Ver: []string{version}, Max: 4096}, "-test": {Ver: []string{"0"}, Max: 1024}},
		Services: map[string]letterbox.ServiceOffer{"cut": {Title: "Cut", Minutes: 45, Buffer: 15}}}, hours)
	return place{sky, box, k, &letterbox.Client{At: at, Keys: k, HTTP: &http.Client{Transport: sky}},
		&pretend.Visitor{Sky: sky, At: at, Origin: origin, Keys: k}}
}

func TestWhatPeopleSendArrives(t *testing.T) {
	p := aPlace(t)
	p.visitor.Open("/", "example.com", "door")
	id, s := p.visitor.Write("contact", version, map[string]string{"name": "Maya"})
	if !s.OK {
		t.Fatalf("a letter was refused: %+v", s)
	}
	free := p.visitor.Free("cut", "")
	if len(free.Days) != 7 {
		t.Fatalf("the free times are %+v", free)
	}
	start := free.Days[1].Times[3].At
	code, s := p.visitor.Book("cut", start, map[string]string{"name": "Maya", "email": "maya@example.com"})
	if !s.OK || s.Number == "" {
		t.Fatalf("a booking was refused: %+v", s)
	}
	if _, twice := p.visitor.Book("cut", start, nil); twice.No != "taken" {
		t.Errorf("the same time went to two: %+v", twice)
	}

	today := time.Now().Add(-48 * time.Hour).Format(time.DateOnly)
	got, err := p.client.Call(t.Context(), letterbox.Ask{SeenFrom: today})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Letters) != 2 || got.Letters[0].ID != id || len(got.Books) != 1 || got.Books[0].Number != s.Number || len(got.Seen) != 3 || got.More {
		t.Fatalf("what came is %+v", got)
	}
	for i, l := range got.Letters {
		a := letterbox.About{Kind: l.Kind, Name: l.Name, Ver: l.Ver, ID: l.ID, Start: l.Start, Code: l.Code}
		plain, err := letterbox.Open(p.keys, a, l.Sealed)
		if err != nil || !strings.Contains(string(plain), "Maya") {
			t.Errorf("letter %d: %q, %v", i, plain, err)
		}
	}
	if mine := p.visitor.Mine(s.Number, code); mine.State != "booked" || mine.Title != "Cut" {
		t.Errorf("whoever booked is told %+v", mine)
	}
	// What was fetched does not come again, and a booking taken back does.
	if s := p.visitor.Cancel(got.Books[0].Number, code); s.State != "cancelled" {
		t.Errorf("taking it back: %+v", s)
	}
	next, err := p.client.Call(t.Context(), letterbox.Ask{Since: got.Last, Erase: []string{id}})
	if err != nil || len(next.Letters) != 0 || len(next.Books) != 1 || next.Books[0].By != "visitor" || next.Books[0].Gone == 0 || len(next.Erased) != 1 {
		t.Errorf("after that came %+v, %v", next, err)
	}
	if len(p.box.Letters) != 1 {
		t.Errorf("%d letters are there, and one was erased", len(p.box.Letters))
	}
}

// A clock that is wrong is told, and keeps nothing from coming.
func TestAWrongClockIsAskedBy(t *testing.T) {
	for off, far := range map[time.Duration]bool{0: false, 2 * time.Minute: false, -2 * time.Minute: false, 10 * time.Minute: true, -3 * time.Hour: true, 365 * 24 * time.Hour: true, -400 * 24 * time.Hour: true} {
		p := aPlace(t)
		p.client.Now = func() time.Time { return time.Now().Add(off) }
		p.visitor.Write("contact", version, nil)
		calls := p.sky.Calls
		got, err := p.client.Call(t.Context(), letterbox.Ask{Offer: p.box.Offer})
		var wrong letterbox.ErrClock
		if errors.As(err, &wrong) != far || !far && err != nil {
			t.Errorf("%v off: %v", off, err)
		}
		if far && (wrong.Off-off).Abs() > 5*time.Second {
			t.Errorf("%v off was told as %v", off, wrong.Off)
		}
		if got == nil || len(got.Letters) != 1 {
			t.Errorf("%v off: the letter did not come: %+v", off, got)
		}
		if n := p.sky.Calls - calls; n != 1 && off == 0 || n > 2 {
			t.Errorf("%v off took %d questions", off, n)
		}
		// From then on it is known.
		calls = p.sky.Calls
		for range 3 {
			if _, err := p.client.Call(t.Context(), letterbox.Ask{Offer: p.box.Offer}); err != nil && !errors.As(err, &wrong) {
				t.Errorf("%v off, again: %v", off, err)
			}
		}
		if n := p.sky.Calls - calls; n != 3 {
			t.Errorf("%v off: three questions took %d", off, n)
		}
	}
	said := map[string]bool{}
	for _, off := range []time.Duration{10 * time.Minute, -10 * time.Minute, 5 * time.Hour, 3 * 365 * 24 * time.Hour} {
		said[letterbox.ErrClock{Off: off}.Error()] = true
	}
	if len(said) != 4 {
		t.Errorf("four wrong clocks are told in %d ways", len(said))
	}
}

// The clock was ahead by less than a minute and something changed then, and
// now it was put right: the letterbox takes no time it had before.
func TestAClockThatWasPutRightIsStillHeard(t *testing.T) {
	p := aPlace(t)
	p.box.Last = time.Now().Add(50 * time.Second).UnixMilli()
	if _, err := p.client.Call(t.Context(), letterbox.Ask{Offer: p.box.Offer}); err != nil {
		t.Errorf("it is not heard: %v", err)
	}
	// The clock that was wrong may also be the one there.
	p.box.Last = time.Now().Add(time.Hour).UnixMilli()
	if _, err := p.client.Call(t.Context(), letterbox.Ask{Offer: p.box.Offer}); err != nil {
		t.Errorf("after the clock there was put right it is not heard: %v", err)
	}
	// Where nothing helps it ends, and says so.
	asked := 0
	p.client.HTTP = &http.Client{Transport: answering(func(r *http.Request) (*http.Response, error) {
		asked++
		return says(401, fmt.Sprintf(`{"no":"time","now":%d,"last":5}`, time.Now().UnixMilli()))(r)
	})}
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); err == nil || asked != 2 {
		t.Errorf("%d questions, and then %v", asked, err)
	}
}

// Many questions go out while the clock shows one and the same time: it stands
// still for a hundredth of a second on some computers. The answers to some get
// lost, and another program of this computer asks between them. Each is taken
// with the second try at the latest.
func TestManyQuestionsInOneMoment(t *testing.T) {
	p := aPlace(t)
	still := time.Now()
	p.sky.Now = func() time.Time { return still }
	p.client.Now = p.sky.Now
	for i := range 30 {
		if i%3 == 1 {
			p.sky.Cut = func(*http.Request) pretend.When { p.sky.Cut = nil; return pretend.After }
		}
		if i%3 == 2 {
			p.box.Last += 7
		}
		calls := p.sky.Calls
		_, err := p.client.Call(t.Context(), letterbox.Ask{Erase: []string{fmt.Sprintf("%032x", i)}})
		if asked := p.sky.Calls - calls; (err != nil) != (i%3 == 1) || asked > 2 || i%3 == 0 && asked != 1 {
			t.Fatalf("question %d was asked %d times, %v", i, asked, err)
		}
	}
}

// answering has every request answered by a function.
type answering func(*http.Request) (*http.Response, error)

func (a answering) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

func says(status int, text string) answering {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://elsewhere.example/"}}, Body: io.NopCloser(strings.NewReader(text)), Request: r}, nil
	}
}

func TestEachRefusalIsToldApart(t *testing.T) {
	another, err := letterbox.NewKeys(app)
	if err != nil {
		t.Fatal(err)
	}
	p := aPlace(t)
	p.client.Keys = another
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); !errors.Is(err, letterbox.ErrOther) {
		t.Errorf("signed by another computer: %v", err)
	}
	p = aPlace(t)
	p.sky.UsedUp = true
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); !errors.Is(err, letterbox.ErrFull) {
		t.Errorf("the day is used up: %v", err)
	}
	p = aPlace(t)
	p.sky.Scripts["bakery-letterbox"].Open = false
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); !errors.Is(err, letterbox.ErrNotThere) {
		t.Errorf("nothing is open there: %v", err)
	}
	plain := errors.New("none of them")
	for _, c := range []struct {
		status int
		text   string
		want   error
	}{
		{429, "error code: 1027", letterbox.ErrFull}, {503, `{"no":"full"}`, letterbox.ErrFull}, {429, "error code: 1015", plain},
		{404, "", letterbox.ErrNotThere}, {404, "error code: 1042", letterbox.ErrNotThere}, {530, "error code: 1016", letterbox.ErrNotThere},
		{503, `{"no":"later"}`, letterbox.ErrCut}, {500, "error code: 1101", letterbox.ErrCut}, {503, "error code: 1102", letterbox.ErrCut},
		{401, `{"no":"sign"}`, letterbox.ErrOther}, {401, `{"no":"time"}`, plain}, {401, `{"no":"time","now":-5}`, plain}, {403, "", plain},
		{200, "", letterbox.ErrCut}, {200, "<html>\n</html>", plain}, {302, "", plain}, {400, `{"no":"words"}`, plain}, {413, `{"no":"size"}`, plain},
	} {
		p.client.HTTP = &http.Client{Transport: says(c.status, c.text)}
		got, err := p.client.Call(t.Context(), letterbox.Ask{})
		for _, one := range []error{letterbox.ErrFull, letterbox.ErrNotThere, letterbox.ErrCut, letterbox.ErrOther} {
			if errors.Is(err, one) != errors.Is(c.want, one) {
				t.Errorf("%d %q is told as %v", c.status, c.text, err)
			}
		}
		if err == nil || got != nil || strings.ContainsAny(err.Error(), "{}<>") {
			t.Errorf("%d %q: %v", c.status, c.text, err)
		}
	}
}

// An answer that stops half way comes in smaller pieces, and nothing is lost.
func TestALineThatBreaksLosesNothing(t *testing.T) {
	for _, when := range []pretend.When{pretend.Before, pretend.After, pretend.Halfway} {
		p := aPlace(t)
		sent := map[string]bool{}
		for range 9 {
			id, s := p.visitor.Write("contact", version, map[string]string{"text": strings.Repeat("x", 2000)})
			if !s.OK {
				t.Fatalf("refused: %+v", s)
			}
			sent[id] = true
		}
		n := 0
		p.sky.Cut = func(*http.Request) pretend.When {
			if n++; n%3 != 0 {
				return when
			}
			return pretend.Never
		}
		most, since, asked := 256<<10, int64(0), 0
		for more := true; more && asked < 100; asked++ {
			got, err := p.client.Call(t.Context(), letterbox.Ask{Since: since, Max: most})
			if when == pretend.Halfway && err != nil && !errors.Is(err, letterbox.ErrCut) {
				t.Fatalf("half an answer is told as %v", err)
			}
			if err != nil {
				most = max(most/2, 4096)
				continue
			}
			for _, l := range got.Letters {
				if !sent[l.ID] {
					t.Errorf("%s came twice, or nobody sent it", l.ID)
				}
				delete(sent, l.ID)
			}
			since, more = got.Last, got.More
		}
		if len(sent) != 0 {
			t.Errorf("cut %d: %d letters never came", when, len(sent))
		}
	}
}

func TestOnlyTheLetterboxIsAsked(t *testing.T) {
	p := aPlace(t)
	asked := []string{}
	p.client.HTTP = &http.Client{Transport: answering(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		return says(307, "")(r)
	})}
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); err == nil || len(asked) != 1 {
		t.Errorf("a detour was followed: %v, %v", asked, err)
	}
	asked = nil
	for _, at := range []string{"", "http://bakery-letterbox.mine.workers.dev", "https://", "https://me:secret@bakery.example", "https://a.example/x", "https://a.example?x=1", "file:///etc/passwd", "://"} {
		p.client.At = at
		if _, err := p.client.Call(t.Context(), letterbox.Ask{}); err == nil || len(asked) != 0 {
			t.Errorf("%q was asked: %v, %v", at, asked, err)
		}
	}
	// Without a client of its own it goes the guarded way, which does not go
	// to what is near this computer.
	p.client.At, p.client.HTTP = "https://127.0.0.1:1", nil
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); err == nil {
		t.Error("this computer was asked")
	}
	p.client.Keys = &letterbox.Keys{App: app}
	if _, err := p.client.Call(t.Context(), letterbox.Ask{}); err == nil {
		t.Error("it asked without a key")
	}
}

// What is done here goes there whole, also when it is much, and may go twice.
func TestMuchThatWasDoneHereGoesInParts(t *testing.T) {
	p := aPlace(t)
	start := time.Now().Add(100 * time.Hour).Unix()
	var ask letterbox.Ask
	for i := range 250 {
		id := fmt.Sprintf("%032x", i)
		a := letterbox.About{Kind: letterbox.KindOwn, Name: "cut", ID: id, Start: start}
		sealed, err := letterbox.Seal(p.keys, a, []byte(`{"name":"Maya"}`))
		if err != nil {
			t.Fatal(err)
		}
		ask.Own = append(ask.Own, letterbox.Own{Number: time.Unix(start, 0).UTC().Format("20060102") + fmt.Sprintf("-%012x", i), ID: id, Service: "cut",
			Start: start, Minutes: 45, Until: start + 3600, Sealed: sealed})
	}
	for i := range 700 {
		ask.Erase = append(ask.Erase, fmt.Sprintf("%032x", 100_000+i))
	}
	for range 2 {
		if _, err := p.client.Call(t.Context(), ask); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.box.Books) != 250 || len(p.box.Letters) != 250 || len(p.box.Erased) < 700 {
		t.Errorf("%d bookings, %d letters and %d erased are there", len(p.box.Books), len(p.box.Letters), len(p.box.Erased))
	}
	// And comes back a piece at a time.
	since, came := int64(0), 0
	for range 100 {
		got, err := p.client.Call(t.Context(), letterbox.Ask{Since: since})
		if err != nil {
			t.Fatal(err)
		}
		if came, since = came+len(got.Letters), got.Last; !got.More {
			break
		}
	}
	if came != 250 {
		t.Errorf("%d letters came back", came)
	}
	// One of them is taken back here.
	gone := ask.Own[3]
	gone.Gone = true
	if _, err := p.client.Call(t.Context(), letterbox.Ask{Own: []letterbox.Own{gone}}); err != nil || p.box.Books[gone.Number].By != "site" {
		t.Errorf("it stands as %+v: %v", p.box.Books[gone.Number], err)
	}
}

// Trying it goes the way a visitor goes, and leaves nothing behind.
func TestTryingItOutSendsAndFetches(t *testing.T) {
	p := aPlace(t)
	waiting, _ := p.visitor.Write("contact", version, nil)
	if err := p.client.Test(t.Context(), origin); err != nil {
		t.Errorf("it does not work: %v", err)
	}
	if len(p.box.Letters) != 1 || p.box.Letters[0].ID != waiting || p.box.Safe != 0 || len(p.box.Seen) != 0 {
		t.Errorf("trying it left %d letters, %d counts, and said that all up to %d is here", len(p.box.Letters), len(p.box.Seen), p.box.Safe)
	}
	var err error
	for range 60 { // more often than one place may in a day
		if err = p.client.Test(t.Context(), origin); err != nil {
			break
		}
	}
	if err == nil || strings.Contains(err.Error(), "online once more") {
		t.Errorf("tried very often it says %v, and putting it online once more would change nothing", err)
	}
	if err := p.client.Test(t.Context(), "https://elsewhere.example"); err == nil {
		t.Error("it works from pages that may not ask")
	}
	p.box.Shut = true
	if err := p.client.Test(t.Context(), origin); err == nil {
		t.Error("it works though it is closed")
	}
	p.box.Shut = false
	p.box.Offer.Forms = map[string]letterbox.FormOffer{"contact": {Ver: []string{version}, Max: 4096}}
	if err := p.client.Test(t.Context(), origin); err == nil {
		t.Error("it works for a form that is not taken")
	}
	// What was fetched stays there for two weeks, and comes first for somebody
	// who does not know how far this computer is.
	p = aPlace(t)
	for range 300 {
		p.visitor.Write("contact", version, nil)
	}
	again := &letterbox.Client{At: p.client.At, Keys: p.keys, HTTP: p.client.HTTP}
	if err := again.Test(t.Context(), origin); err == nil || p.box.Safe != 0 {
		t.Errorf("300 wait, and it says %v; %d is told to be here", err, p.box.Safe)
	}
	for since, more := int64(0), true; more; {
		got, err := p.client.Call(t.Context(), letterbox.Ask{Since: since})
		if err != nil {
			t.Fatal(err)
		}
		since, more = got.Last, got.More
	}
	if _, err := p.client.Call(t.Context(), letterbox.Ask{Since: p.box.Letters[299].N}); err != nil {
		t.Fatal(err)
	}
	safe := p.box.Safe
	again = &letterbox.Client{At: p.client.At, Keys: p.keys, HTTP: p.client.HTTP}
	if err := again.Test(t.Context(), origin); err != nil || p.box.Safe != safe || len(p.box.Letters) != 300 {
		t.Errorf("once they are fetched it says %v, %d letters are there", err, len(p.box.Letters))
	}
	// A letterbox that answers, and lets no browser read it.
	p = aPlace(t)
	p.client.HTTP = &http.Client{Transport: answering(func(r *http.Request) (*http.Response, error) {
		resp, err := p.sky.RoundTrip(r)
		if resp != nil {
			resp.Header.Del("Access-Control-Allow-Origin")
		}
		return resp, err
	})}
	if err := p.client.Test(t.Context(), origin); err == nil {
		t.Error("it works though no page could read the answer")
	}
	// One that says yes and keeps nothing.
	p = aPlace(t)
	p.client.HTTP = &http.Client{Transport: answering(func(r *http.Request) (*http.Response, error) {
		resp, err := p.sky.RoundTrip(r)
		p.box.Letters = nil
		return resp, err
	})}
	if err := p.client.Test(t.Context(), origin); err == nil {
		t.Error("it works though nothing came back")
	}
	p.sky.UsedUp = true
	if err := p.client.Test(t.Context(), origin); !errors.Is(err, letterbox.ErrFull) {
		t.Errorf("the day is used up: %v", err)
	}
}

func TestANewLetterboxIsWaitedFor(t *testing.T) {
	p := aPlace(t)
	p.sky.Slow = true
	n := 0
	p.sky.Cut = func(*http.Request) pretend.When {
		if n++; n == 4 {
			p.sky.Slow = false
		}
		return pretend.Never
	}
	if err := p.client.Ready(t.Context()); err != nil || n != 4 {
		t.Errorf("after %d questions: %v", n, err)
	}
	// A wrong clock is not a reason to wait.
	p.client.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if err := p.client.Ready(t.Context()); err != nil {
		t.Errorf("with a wrong clock: %v", err)
	}
	p.sky.Slow = true
	if err := p.client.Ready(t.Context()); !errors.Is(err, letterbox.ErrNotThere) {
		t.Errorf("one that never comes: %v", err)
	}
	// The time runs out while it asks: what it heard before that is why, and
	// not that nobody answered any more.
	n = 0
	p.client.HTTP = &http.Client{Transport: answering(func(r *http.Request) (*http.Response, error) {
		if n++; n == 1 {
			return says(404, "")(r)
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	if err := p.client.Ready(t.Context()); !errors.Is(err, letterbox.ErrNotThere) || n != 2 {
		t.Errorf("one that is asked until the end, after %d questions: %v", n, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	began := time.Now()
	if err := p.client.Ready(ctx); err == nil || time.Since(began) > 2*time.Second {
		t.Errorf("stopped: %v after %v", err, time.Since(began))
	}
}

// Nobody who listens in, and nobody at Cloudflare, sees what was written or a
// key.
func TestNothingSecretGoesOut(t *testing.T) {
	p := aPlace(t)
	var out bytes.Buffer
	through := answering(func(r *http.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		fmt.Fprintln(&out, r.URL, r.Header)
		out.Write(b)
		return p.sky.RoundTrip(r)
	})
	p.client.HTTP = &http.Client{Transport: through}
	a := letterbox.About{Kind: letterbox.KindOwn, Name: "cut", ID: strings.Repeat("ab", 16), Start: time.Now().Add(50 * time.Hour).Unix()}
	sealed, err := letterbox.Seal(p.keys, a, []byte(`{"name":"Maya Sharma","phone":"5550142"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.client.Call(t.Context(), letterbox.Ask{Own: []letterbox.Own{{Number: time.Unix(a.Start, 0).UTC().Format("20060102") + "-0123456789ab", ID: a.ID,
		Service: "cut", Start: a.Start, Minutes: 45, Until: a.Start + 2700, Sealed: sealed}}, Hours: &p.box.Hours.Hours}); err != nil {
		t.Fatal(err)
	}
	if err := p.client.Test(t.Context(), origin); err != nil {
		t.Fatal(err)
	}
	kept, err := p.keys.ForBackup()
	if err != nil {
		t.Fatal(err)
	}
	var in struct{ Letters []struct{ Private []byte } }
	if err := json.Unmarshal(kept, &in); err != nil || len(in.Letters) != 1 {
		t.Fatal(err)
	}
	for _, secret := range [][]byte{[]byte("Maya"), []byte("5550142"), in.Letters[0].Private, p.keys.Sign.P384, p.keys.Sign.MLDSA} {
		if bytes.Contains(out.Bytes(), secret) {
			t.Errorf("%q went out", secret)
		}
	}
	if out.Len() < 3000 {
		t.Errorf("only %d bytes were looked at", out.Len())
	}
}
