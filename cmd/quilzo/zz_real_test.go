package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/letterbox"
)

type zzCount struct {
	r   *runtime
	n   int
	cut int // every so many answers get lost
}

func (c *zzCount) RoundTrip(q *http.Request) (*http.Response, error) {
	c.n++
	resp, err := c.r.RoundTrip(q)
	if err == nil && c.cut > 0 && c.n%c.cut == 0 {
		resp.Body.Close()
		return nil, fmt.Errorf("the line broke")
	}
	return resp, err
}

func TestZZReal(t *testing.T) {
	s := openBoxShop(t)
	letterbox.Waits.Open, letterbox.Waits.Ready, letterbox.Waits.Longest = 2100*time.Millisecond, 20*time.Second, time.Second
	r := aRuntime(t)
	r.sky.Home = "mine"
	r.putAt(s.keys)
	line := &zzCount{r: r}
	through(t, line)
	s.who.Line = r
	at := time.Now()
	if got := s.look(); got.Messages+got.Bookings+got.Unreadable != 0 {
		t.Errorf("empty: %+v", got)
	}
	t.Logf("first look with the trial letter: %v, %d questions", time.Since(at), line.n)
	if st := s.state(); !st.Tested || st.Problem != "" {
		t.Fatalf("%+v", st)
	}
	s.who.Open("/contact", "news.example", "flyer")
	s.who.Stamp = s.who.Ask("/1/hello", map[string]any{"page": "/", "count": false}, nil).Stamp
	time.Sleep(2100 * time.Millisecond)
	var ids []string
	for i := range 700 {
		ids = append(ids, s.writes(fmt.Sprintf("message %d ü", i)))
	}
	var nums, codes []string
	free := s.who.Free("cut", "")
	for _, d := range free.Days {
		for _, x := range d.Times[:min(5, len(d.Times))] {
			n, c := s.books(time.Unix(x.At, 0), "Ben")
			nums, codes = append(nums, n), append(codes, c)
		}
	}
	line.cut = 3
	at, line.n = time.Now(), 0
	fails := 0
	for {
		got, err := fetchLetters(t.Context(), s.root)
		t.Logf("look: %+v %v", got, err)
		if err == nil {
			break
		}
		if fails++; fails > 20 {
			t.Fatal("never")
		}
	}
	t.Logf("700 messages and %d bookings on a line that loses every third answer: %v, %d questions, %d looks failed", len(nums), time.Since(at), line.n, fails)
	line.cut = 0
	all := s.messages()
	if len(all) != 700 {
		t.Errorf("%d messages are here", len(all))
	}
	for _, m := range all {
		if !slices.Contains(ids, m.ID) || m.Junk != "" {
			t.Errorf("%+v", m)
		}
	}
	for _, n := range nums {
		if x, err := s.book().Find(n); err != nil || !x.Live() {
			t.Errorf("%s: %+v %v", n, x, err)
		}
	}
	if d := s.today(); d.Views != 1 || d.Links["flyer"] != 1 {
		t.Errorf("came %+v", d)
	}
	// A copy of everything here, made now.
	old := filepath.Join(t.TempDir(), "old")
	s.is(os.CopyFS(old, os.DirFS(s.root)))
	// Afterwards: cancel, forget, ring, block, and the runtime dies between.
	if said := s.who.Cancel(nums[0], codes[0]); said.State != "cancelled" {
		t.Errorf("%+v", said)
	}
	s.is(cancelBooking(s.root, nums[1], false, s.by))
	s.is(cancelBooking(s.root, nums[2], true, s.by))
	subs, err := openSubmissions(s.root)
	s.is(err)
	s.is(subs.Delete("contact", ids[0]))
	rang, _, err := addBooking(s.root, booking.ByHand{Service: "cut", Start: tenIn(20), Who: booking.Details{Name: "Dev", Phone: "0999"}}, s.by)
	s.is(err)
	_, _, err = blockTime(s.root, tenIn(21), tenIn(21).Add(2*time.Hour), "the dentist", s.by)
	s.is(err)
	more := s.writes("after the copy")
	s.look()
	_ = r.run.Process.Kill()
	_ = r.run.Wait()
	r.start()
	s.look()
	from := tenIn(20).Format(time.DateOnly)
	if said := s.who.Free("cut", from); offers(said, tenIn(20)) || offers(said, tenIn(21).Add(time.Hour)) || !offers(said, tenIn(20).Add(time.Hour)) {
		t.Errorf("free: %+v", said)
	}
	for i, want := range []string{"cancelled", "cancelled", "cancelled", "booked"} {
		if said := s.who.Mine(nums[i], codes[i]); said.State != want {
			t.Errorf("%d is %+v", i, said)
		}
	}
	// The old copy on this computer catches up.
	new := s.root
	s.root = old
	got, err := fetchLetters(t.Context(), old)
	t.Logf("the old copy: %+v %v", got, err)
	all = s.messages()
	has := func(id string) bool {
		for _, m := range all {
			if m.ID == id {
				return true
			}
		}
		return false
	}
	if len(all) != 700 || has(ids[0]) || !has(more) {
		t.Errorf("the old copy has %d messages, the deleted %v, the new %v", len(all), has(ids[0]), has(more))
	}
	for i, live := range []bool{false, false, false, true} {
		if x, err := s.book().Find(nums[i]); err != nil || x.Live() != live {
			t.Errorf("old copy, %d: %+v %v", i, x, err)
		}
	}
	if x, err := s.book().Find(rang.ID); err != nil || !x.Live() {
		t.Errorf("the one who rang: %+v %v", x, err)
	}
	if who, err := s.book().ReadDetails(rang.ID); err != nil || who.Name != "Dev" {
		t.Errorf("who rang: %+v %v", who, err)
	}
	if _, err := s.book().ReadDetails(nums[2]); err == nil {
		t.Error("the forgotten one is known in the old copy")
	}
	s.root = new
	if got := s.look(); got.Messages+got.Bookings+got.Cancelled != 0 {
		t.Errorf("after the old copy looked: %+v", got)
	}
	if strings.Contains(fmt.Sprint(s.state().Problem), " ") {
		t.Errorf("%+v", s.state().Problem)
	}
}
