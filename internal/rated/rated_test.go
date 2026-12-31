// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package rated

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

const who = "0123456789abcdef01234567"

// ask is a link's two halves.
func ask(t *testing.T, s Store, about, of string) (id, token string) {
	t.Helper()
	link, err := s.Ask(about, "Haircut", of, who, now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	id, token, _ = strings.Cut(link, "/")
	return id, token
}

func say(t *testing.T, s Store, about, of string, said Said) string {
	t.Helper()
	id, token := ask(t, s, about, of)
	if _, _, err := s.Say(id, token, said, now); err != nil {
		t.Fatal(err)
	}
	return id
}

// Only the link sent for a booking says anything about it, once, and whoever
// holds it can change it and take it back.
func TestOneForEachBooking(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	id, token := ask(t, s, "20261213-aa", "service:cut")
	for _, bad := range [][2]string{{id, ""}, {id, token + "x"}, {ID("20261213-bb"), token}, {"../../etc/passwd", token}, {id[:10], token}} {
		if _, _, err := s.Say(bad[0], bad[1], Said{Stars: 5}, now); !errors.Is(err, ErrNoEntry) {
			t.Errorf("%q %q: %v", bad[0], bad[1], err)
		}
	}
	if all, _ := s.All(); len(all) != 0 {
		t.Error("asked, and counted")
	}
	for _, stars := range []int{0, -1, 6} {
		if _, _, err := s.Say(id, token, Said{Stars: stars}, now); !errors.Is(err, ErrStars) {
			t.Errorf("%d stars: %v", stars, err)
		}
	}
	if _, _, err := s.Say(id, token, Said{Stars: 5, Words: strings.Repeat("é", MaxWords+1)}, now); !errors.Is(err, ErrLong) {
		t.Errorf("too long: %v", err)
	}
	e, first, err := s.Say(id, token, Said{Stars: 5, Words: " Lovely.\r\n\r\nWill come again. ", Name: "  Ann\nExample "}, now)
	if err != nil || !first || e.Said.Words != "Lovely.\n\nWill come again." || e.Said.Name != "Ann Example" {
		t.Errorf("%+v %v %v", e.Said, first, err)
	}
	later := now.Add(200 * 24 * time.Hour)
	e, first, err = s.Say(id, token, Said{Stars: 2, Words: "It fell out."}, later)
	if err != nil || first || !e.Said.At.Equal(now) || !e.Said.Changed.Equal(later) {
		t.Errorf("changed: %+v %v %v", e.Said, first, err)
	}
	if all, _ := s.All(); len(all) != 1 || all[0].Said.Stars != 2 {
		t.Errorf("after a change there are %d", len(all))
	}
	// Asking again about the same thing takes nothing away.
	if _, err := s.Ask("20261213-aa", "Haircut", "", who, now, now); err == nil {
		t.Error("asked again, over what was said")
	}
	if _, err := s.TakeBack(id, token, later); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.All(); len(all) != 0 {
		t.Error("taken back, and there")
	}
	if _, _, err := s.Say(id, token, Said{Stars: 3}, later.Add(time.Hour)); err != nil {
		t.Errorf("said again after taking it back: %v", err)
	}
}

func TestALinkNobodyUsesEnds(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	id, token := ask(t, s, "a", "")
	kept := say(t, s, "b", "", Said{Stars: 4})
	// A new letter's link replaces the one that was never used.
	again, second := ask(t, s, "a", "")
	if again != id {
		t.Fatal("two for one booking")
	}
	if _, err := s.Open(id, token, now); !errors.Is(err, ErrNoEntry) {
		t.Error("both links work")
	}
	if _, err := s.Open(id, second, now.Add(Keep)); !errors.Is(err, ErrNoEntry) {
		t.Error("a link works for ever")
	}
	if n, err := s.Expire(now.Add(Keep)); n != 1 || err != nil {
		t.Errorf("%d let go, %v", n, err)
	}
	if all, _ := s.All(); len(all) != 1 || all[0].ID != kept {
		t.Error("what was said was let go with the links")
	}
}

func TestWhoeverSaysNoMoreIsNotAsked(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	id, token := ask(t, s, "a", "")
	if s.Stopped(who) {
		t.Fatal("stopped before they said so")
	}
	if err := s.Stop(id, "wrong", now); err == nil || s.Stopped(who) {
		t.Error("stopped by somebody else")
	}
	if err := s.Stop(id, token, now); err != nil || !s.Stopped(who) || s.Stopped(strings.Repeat("a", 24)) || s.Stopped("../x") {
		t.Errorf("%v", err)
	}
	if got, err := s.By(who); len(got) != 1 || err != nil {
		t.Errorf("by them: %v %v", got, err)
	}
	if err := s.Forget(id); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(id); !errors.Is(err, ErrNoEntry) {
		t.Errorf("forgotten twice: %v", err)
	}
}

// The words of one can be kept off the page for a reason that is given, and
// its stars are counted whatever anybody does.
func TestNothingIsGainedByHiding(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	bad := say(t, s, "a", "service:cut", Said{Stars: 1, Words: "Awful. Ring Ben on 0113.", Name: "Cat"})
	say(t, s, "b", "service:cut", Said{Stars: 5, Words: "Wonderful."})
	say(t, s, "c", "offer:mug", Said{Stars: 5})
	all, err := s.All()
	if err != nil {
		t.Fatal(err)
	}
	var a Answers
	for _, why := range []string{"bad", "wrong", "rude to us"} {
		if _, err := a.With(bad, func(x *Answer) error { x.Hidden = why; return nil }); err == nil || !strings.Contains(err.Error(), "no reason") {
			t.Errorf("hidden because it is %q: %v", why, err)
		}
	}
	a, err = a.With(bad, func(x *Answer) error { x.Hidden, x.Words = "private", "We are sorry, Cat."; return nil })
	if err != nil {
		t.Fatal(err)
	}
	got := Shown(all, a, "cut", 10, "Hair", time.UTC)
	if got["average"] != "3.0" || got["from"] != "2 customers" {
		t.Errorf("%v from %v", got["average"], got["from"])
	}
	plain := got["plain"].(string)
	if strings.Contains(plain, "0113") || !strings.Contains(plain, "private details") || !strings.Contains(plain, "1 out of 5, A customer,") || !strings.Contains(plain, "Hair answered: We are sorry, Cat.") || !strings.Contains(plain, "Wonderful.") {
		t.Errorf("shown:\n%s", plain)
	}
	if got := Shown(all, a, "", 1, "Hair", time.UTC); got["average"] != "3.7" || len(got["rows"].([]any)) != 1 {
		t.Errorf("all of them: %v, %v", got["average"], got["rows"])
	}
	if Shown(all, a, "nothing", 10, "Hair", time.UTC) != nil || Shown(nil, nil, "", 10, "Hair", time.UTC) != nil {
		t.Error("something is shown where nobody said anything")
	}
	if a, err = a.With(bad, func(x *Answer) error { *x = Answer{}; return nil }); err != nil || len(a) != 0 {
		t.Errorf("an answer taken back is kept: %v %v", a, err)
	}
}

// The figure is what they gave, to the nearest tenth, and five only when
// everybody gave five.
func TestTheAverage(t *testing.T) {
	for _, c := range []struct {
		stars []int
		want  string
	}{{nil, ""}, {[]int{5}, "5.0"}, {[]int{4, 5}, "4.5"}, {[]int{1, 1, 2}, "1.3"}, {[]int{5, 5, 4}, "4.7"}} {
		var all []Entry
		for i, n := range c.stars {
			all = append(all, Entry{ID: fmt.Sprint(i), Said: &Said{Stars: n}})
		}
		if got := Sum(all, "").Average(); got != c.want {
			t.Errorf("%v: %s", c.stars, got)
		}
	}
	var many []Entry
	for range 99 {
		many = append(many, Entry{Said: &Said{Stars: 5}})
	}
	if got := Sum(append(many, Entry{Said: &Said{Stars: 4}}), "").Average(); got != "4.9" {
		t.Errorf("99 fives and a four: %s", got)
	}
	if Stars(3) != "★★★☆☆" || Stars(9) != "★★★★★" {
		t.Error(Stars(3))
	}
}

// Whoever did not come says nothing of it by their link, may still ask for no
// more letters, and says it once it is put right.
func TestALinkIsShutAndOpened(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	id, token := ask(t, s, "a", "")
	if err := s.Shut("a", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Shut("nothing", true); err != nil {
		t.Errorf("one never asked about: %v", err)
	}
	if e, err := s.Open(id, token, now); err != nil || !e.Shut {
		t.Errorf("%+v %v", e, err)
	}
	if _, _, err := s.Say(id, token, Said{Stars: 1}, now); !errors.Is(err, ErrNoEntry) {
		t.Errorf("said by somebody who was not there: %v", err)
	}
	if err := s.Shut("a", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Say(id, token, Said{Stars: 5}, now); err != nil {
		t.Errorf("put right, and still shut: %v", err)
	}
	// What was said is not shut away.
	if err := s.Shut("a", true); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.All(); len(all) != 1 || all[0].Shut {
		t.Errorf("%+v", all)
	}
}

// One that cannot be read is said to be there, and one that is gone is gone.
func TestADamagedReviewIsNamed(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	id := say(t, s, "a", "", Said{Stars: 4})
	say(t, s, "b", "", Said{Stars: 4})
	if err := os.WriteFile(filepath.Join(s.Dir, id+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if bad, err := s.Unread(); err != nil || len(bad) != 1 || bad[0] != id {
		t.Errorf("%v %v", bad, err)
	}
	if s.Gone(id) || !s.Gone(ID("never")) {
		t.Error("damaged is taken for gone, or gone for damaged")
	}
}

// Taken back and said again is another review: what the owner answered was
// about the first.
func TestAnAnswerToWhatWasTakenBack(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	id, token := ask(t, s, "a", "")
	if _, _, err := s.Say(id, token, Said{Stars: 5, Words: "Lovely."}, now); err != nil {
		t.Fatal(err)
	}
	answers := Answers{id: {Words: "So glad!", At: now.Add(time.Hour)}}
	if _, err := s.TakeBack(id, token, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Say(id, token, Said{Stars: 1, Words: "They burned my ear."}, now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	all, _ := s.All()
	if got := Shown(all, answers, "", 6, "Hair", time.UTC)["plain"].(string); !strings.Contains(got, "Before this was changed, Hair answered") {
		t.Errorf("the old answer stands under new words: %s", got)
	}
}
