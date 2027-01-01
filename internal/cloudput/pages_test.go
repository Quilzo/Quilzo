// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cloudput/pretend"
)

const appID = "aaaabbbbccccdddd"

func newSky(t *testing.T) (*pretend.Cloudflare, *Cloudflare) {
	quick(t)
	s := pretend.New(t)
	c, err := With("a-token")
	if err != nil {
		t.Fatal(err)
	}
	c.Client = &http.Client{Transport: s}
	return s, c
}

// quick makes every wait of this package a short one for a test.
func quick(t *testing.T) {
	was := Waits
	Waits.Fresh, Waits.Look, Waits.Pause = 0, 1500*time.Millisecond, time.Millisecond
	t.Cleanup(func() { Waits = was })
}

func quiet(string, int64, int64) {}

func someFiles(n int, word string) map[string][]byte {
	out := map[string][]byte{"index.html": []byte("<h1>" + word + "</h1>"), "404.html": []byte("nothing here")}
	for i := range n {
		out[fmt.Sprintf("p%d/index.html", i)] = []byte(fmt.Sprintf("page %d", i))
	}
	return out
}

// put asks for the address and puts a set there.
func put(ctx context.Context, c *Cloudflare, p Pages, say func(string, int64, int64)) (Online, error) {
	at, err := c.AddressOf(ctx, p.Account, p.Name, "")
	if err != nil {
		return Online{}, err
	}
	p.At = at
	return c.PutPages(ctx, p, say)
}

func set(files map[string][]byte) Pages {
	return Pages{Account: acct, Name: "bakery", App: appID, Files: files, Headers: "/*\n  X-Content-Type-Options: nosniff\n"}
}

func TestPagesGoOnlineAndOnlyWhatChangedGoesAgain(t *testing.T) {
	s, c := newSky(t)
	var told []string
	on, err := put(t.Context(), c, set(someFiles(7, "one")), func(what string, done, of int64) {
		told = append(told, fmt.Sprintf("%s %d %d", what, done, of))
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.Home, "app-") || on.Site != "https://bakery."+s.Home+".workers.dev" {
		t.Errorf("it is at %s, of an account called %s: an app's name must not be the account's", on.Site, s.Home)
	}
	if s.Sent != 9 || !s.Scripts["bakery"].Open || on.Version != "v0" || on.Build == "" {
		t.Errorf("%d files went, open %v, %+v", s.Sent, s.Scripts["bakery"].Open, on)
	}
	// Somebody who types the address without https is kept on it from then on.
	for _, rule := range []string{"\n  Strict-Transport-Security: max-age=31536000\n", "\n  Content-Security-Policy: upgrade-insecure-requests\n", "\n  X-Content-Type-Options: nosniff\n"} {
		if got := s.Scripts["bakery"].Headers; !strings.Contains(got, rule) {
			t.Errorf("no %q in the rules:\n%s", rule, got)
		}
	}
	if last := told[len(told)-2]; !strings.HasPrefix(last, PagesOpening) || told[len(told)-1] != PagesLooking+" 0 0" {
		t.Errorf("it said %q", told)
	}
	if k := s.Kinds[assetOf("index.html", []byte("<h1>one</h1>")).Hash]; k != "text/html; charset=utf-8" {
		t.Errorf("the page is given out as %q", k)
	}
	// Nothing changed: nothing goes, and the mark is the same.
	again, err := put(t.Context(), c, set(someFiles(7, "one")), quiet)
	if err != nil || s.Sent != 9 || again.Build != on.Build {
		t.Errorf("the same set sent %d more files, build %s then %s: %v", s.Sent-9, on.Build, again.Build, err)
	}
	two, err := put(t.Context(), c, set(someFiles(7, "two")), quiet)
	if err != nil || s.Sent != 10 || two.Build == on.Build {
		t.Errorf("one changed page sent %d files: %v", s.Sent-9, err)
	}
	// And back to the first.
	if err := c.BackTo(t.Context(), on, appID); err != nil {
		t.Fatal(err)
	}
	if got := s.Files[s.Scripts["bakery"].Versions[s.Scripts["bakery"].Live]["/index.html"]]; string(got) != "<h1>one</h1>" {
		t.Errorf("going back shows %q", got)
	}
}

// Wherever the line is cut, before a request arrives or after it was done,
// what visitors see is the old set or the new one, whole.
func TestACutLineLeavesTheOldPagesOrTheNewOnesWhole(t *testing.T) {
	run := func(cut func(*pretend.Cloudflare, int, int)) (calls int) {
		for at := 1; ; at++ {
			s, c := newSky(t)
			s.Home = "mine"
			if _, err := put(t.Context(), c, set(someFiles(5, "old")), quiet); err != nil {
				t.Fatal(err)
			}
			from := s.Calls
			for i := range 6 { // gone for good: more often than it is asked again
				cut(s, from+at, i)
			}
			_, err := put(t.Context(), c, set(someFiles(5, "new")), quiet)
			it := s.Scripts["bakery"]
			page := string(s.Files[it.Versions[it.Live]["/index.html"]])
			if err == nil && page != "<h1>new</h1>" {
				t.Errorf("cut at %d: it says it is online and shows %q", at, page)
			}
			if len(it.Versions[it.Live]) != 7 || !it.Open {
				t.Errorf("cut at %d: %d of 7 pages are there, open %v", at, len(it.Versions[it.Live]), it.Open)
			}
			clear(s.LostBefore)
			clear(s.LostNow)
			if _, err := put(t.Context(), c, set(someFiles(5, "new")), quiet); err != nil {
				t.Errorf("cut at %d: trying again: %v", at, err)
			}
			if at > s.Calls-from || at > 14 {
				return at
			}
		}
	}
	if n := run(func(s *pretend.Cloudflare, at, i int) { s.LostBefore[at+i] = true }); n < 8 {
		t.Errorf("only %d places were tried", n)
	}
	run(func(s *pretend.Cloudflare, at, i int) { s.LostNow[at+i] = true })
	// Once is mended without anybody hearing of it.
	for at := 1; at < 10; at++ {
		s, c := newSky(t)
		s.LostNow[at], s.LostBefore[at+1] = true, true
		if _, err := put(t.Context(), c, set(someFiles(5, "x")), quiet); err != nil {
			t.Errorf("one lost answer at %d: %v", at, err)
		}
	}
}

func TestAnotherProgramOfTheNameIsNeverTouched(t *testing.T) {
	s, c := newSky(t)
	s.Home = "mine"
	theirs := &pretend.Script{Tags: []string{"quilzo", Tag("ffffffffffffffff")}, Open: true, Versions: []map[string]string{{"/index.html": "x"}}, Build: []string{"b"}}
	s.Scripts["bakery"] = theirs
	if _, err := put(t.Context(), c, set(someFiles(1, "x")), quiet); !errors.Is(err, ErrTaken) {
		t.Errorf("a name somebody else has: %v", err)
	}
	if err := c.TakeDown(t.Context(), Online{Account: acct, Name: "bakery"}, appID); !errors.Is(err, ErrTaken) {
		t.Errorf("taking down somebody else's: %v", err)
	}
	if err := c.BackTo(t.Context(), Online{Account: acct, Name: "bakery", Version: "v0"}, appID); !errors.Is(err, ErrTaken) {
		t.Errorf("turning back somebody else's: %v", err)
	}
	if s.Scripts["bakery"] != theirs || len(theirs.Versions) != 1 || !theirs.Open || s.Sent != 0 {
		t.Error("it was touched")
	}
	for _, bad := range []string{"", "../x", "Bakery", "a b", strings.Repeat("a", 64)} {
		p := set(someFiles(1, "x"))
		p.Name = bad
		if _, err := put(t.Context(), c, p, quiet); err == nil {
			t.Errorf("%q was taken for a name", bad)
		}
	}
}

func TestPagesAreTakenDownAndStayDown(t *testing.T) {
	s, c := newSky(t)
	on, err := put(t.Context(), c, set(someFiles(1, "x")), quiet)
	if err != nil {
		t.Fatal(err)
	}
	s.Scripts["other"] = &pretend.Script{}
	s.LostNow[s.Calls+3] = true // the answer to the taking away
	if err := c.TakeDown(t.Context(), on, appID); err != nil {
		t.Fatal(err)
	}
	if s.Scripts["bakery"] != nil || s.Scripts["other"] == nil {
		t.Error("it is still there, or something else is not")
	}
	if err := c.TakeDown(t.Context(), on, appID); err != nil {
		t.Errorf("taking down what is gone: %v", err)
	}
	if err := c.BackTo(t.Context(), on, appID); err == nil {
		t.Error("what was taken away answered again")
	}
}

func TestABusyCloudflareIsAskedAgainAndARefusalIsNot(t *testing.T) {
	s, c := newSky(t)
	s.Busy, s.Expire = 3, 2
	if _, err := put(t.Context(), c, set(someFiles(6, "x")), quiet); err != nil {
		t.Fatal(err)
	}
	c.token = "wrong"
	before := s.Calls
	var p *Problem
	if _, err := put(t.Context(), c, set(someFiles(6, "x")), quiet); !errors.As(err, &p) || !p.KeyEnded() || s.Calls != before+1 {
		t.Errorf("a token that is not taken was used %d times: %v", s.Calls-before, err)
	}
}

func TestStoppingStops(t *testing.T) {
	s, c := newSky(t)
	ctx, stop := context.WithCancel(t.Context())
	_, err := put(ctx, c, set(someFiles(30, "x")), func(what string, done, of int64) {
		if what == PagesSending && done > 0 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) || len(s.Scripts) != 0 {
		t.Errorf("stopped while sending: %v, and %d programs are there", err, len(s.Scripts))
	}
}

func TestWhatCannotBeAnAddressDoesNotGo(t *testing.T) {
	_, c := newSky(t)
	for _, bad := range []string{"../up", "/two", "a//b", "a\\b", "a?b", "x/../y", "new\nline", ""} {
		if _, err := put(t.Context(), c, set(map[string][]byte{bad: nil}), quiet); err == nil {
			t.Errorf("%q went up", bad)
		}
	}
	if _, err := put(t.Context(), c, set(map[string][]byte{"film.mp4": make([]byte, MostBytes+1)}), quiet); err == nil {
		t.Error("a file larger than Cloudflare takes was sent")
	}
	if _, err := put(t.Context(), c, set(nil), quiet); err == nil {
		t.Error("nothing was put online")
	}
}
