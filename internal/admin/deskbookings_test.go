// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
)

// shop is hours on every day of the week, and one thing to book.
func shop() *booking.Setup {
	s := &booking.Setup{Zone: "UTC", NoticeHours: 24, Week: map[string][]booking.Span{}, Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 30}}}
	for _, d := range booking.Days {
		s.Week[d] = []booking.Span{{From: "09:00", To: "17:00"}}
	}
	return s
}

// booked is one made online, on a day from now at an hour.
func booked(n, days, hour int, name string, made time.Duration) booking.Booking {
	day := time.Now().UTC().AddDate(0, 0, days)
	at := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, time.UTC)
	return booking.Booking{When: booking.Busy{ID: fmt.Sprintf("20270101-%012x", n), Service: "cut", Start: at, Minutes: 30, Until: at.Add(30 * time.Minute)},
		Who: booking.Details{Name: name, Email: "a@example.com", Phone: "+977 980 1234567", At: time.Now().Add(-made), Source: "web"}}
}

// The first setup gives somebody a day to hear of a booking, because their
// computer may be off for a night.
func TestTheFirstSetupGivesADaysNotice(t *testing.T) {
	srv, b, _ := customers(t)
	body := b.page(t, "/bookings", "Nobody can book with you yet", `name="notice" type="number" min="0" max="720" value="24"`, "!Deposits are in", "!under <a href=\"/found\"", "Not online yet: letters to people who wrote or booked and deposits for bookings.")
	whole(t, body)
	// What everybody has to say comes first, and the rest is folded away.
	if hours, first, fold, rest := strings.Index(body, `id="bk-week-mon"`), strings.Index(body, `id="svc-title-0"`), strings.Index(body, "<summary>More: days you are closed"), strings.Index(body, `id="bk-closed"`); hours < 0 || first < hours || fold < first || rest < fold {
		t.Errorf("the hours are at %d, the first service at %d, the fold at %d and what is in it at %d", hours, first, fold, rest)
	}
	if !strings.Contains(body, "Nobody can book less than 24 hours before.") {
		t.Error("the notice is folded away, and nothing says it")
	}
	if strings.Contains(body, "svc-name-") {
		t.Error("one person is asked for a short name for links")
	}
	// The clock nobody has named is the computer's own, which the window puts
	// in. One that is known stays.
	const guess = ` data-zone-here`
	if !strings.Contains(body, guess) {
		t.Error("everybody is booked by the clock of another country")
	}
	srv.Bookings.First = func() *booking.Setup { return &booking.Setup{Zone: "Asia/Kathmandu"} }
	if body := b.page(t, "/bookings", `value="Asia/Kathmandu"`); strings.Contains(body, guess) {
		t.Error("a clock somebody has named is taken from them")
	}
	srv.Bookings.First = nil
	w := b.do(http.MethodPost, "/bookings/act", url.Values{"do": {"setup"}, "zone": {"Mars/Base"}})
	if strings.Contains(w.Body.String(), guess) {
		t.Errorf("what somebody typed is replaced: %d", w.Code)
	}
	const open = `<details class="pages-more" open><summary>More: days`
	if strings.Contains(w.Body.String(), open) {
		t.Error("what is folded away is open, and nothing is wrong in it")
	}
	w = b.do(http.MethodPost, "/bookings/act", url.Values{"do": {"setup"}, "zone": {"UTC"}, "closed": {"at Christmas"}})
	if body := w.Body.String(); !strings.Contains(body, open) || !strings.Contains(body, `id="bk-closed-error"`) {
		t.Errorf("what is wrong is folded away: %d", w.Code)
	}
}

// Bookings say what somebody cannot know from a calendar: who was booked before
// this computer knew, whom two things were promised to, what is not online yet,
// and what is outside the hours they have now.
func TestBookingsSayWhatACalendarDoesNot(t *testing.T) {
	srv, b, box := customers(t)
	setup := shop()
	late, early := booked(1, -1, 10, "Maya", 30*time.Hour), booked(2, 3, 18, "Ravi", 2*time.Hour)
	mine, block := booked(3, 4, 10, "Sita", time.Hour), booked(4, 4, 12, "", time.Hour)
	mine.Who.Source, block.Who.Source, block.When.Blocked, block.Who.Note = booking.Here, booking.Here, true, "Dentist"
	gone := booked(5, 5, 10, "Anil", 40*time.Hour)
	when := time.Now().Add(-time.Minute)
	gone.When.Cancelled, gone.When.By = &when, "visitor"
	day := booked(6, 6, 0, "", time.Hour)
	day.Who.Source, day.When.Blocked, day.When.Minutes = booking.Here, true, 24*60
	list := []booking.Booking{late, early, mine, block, gone, day}
	srv.Bookings.Setup = func() (*booking.Setup, error) { return setup, nil }
	srv.Bookings.List = func(back, ahead int) ([]booking.Booking, error) {
		if back < 30 || ahead < 365 {
			t.Errorf("it reads %d days back and %d ahead", back, ahead)
		}
		return list, nil
	}
	srv.Bookings.Add = func(booking.ByHand, Actor) (bool, error) { return false, nil }
	srv.Bookings.Block = func(time.Time, time.Time, string, Actor) (int, error) { return 0, nil }
	srv.Bookings.Crossed = func(from, to time.Time) ([][]booking.Booking, error) {
		return [][]booking.Booking{{early, mine}}, nil
	}
	box.waits = map[string]bool{mine.When.ID: true}
	b.page(t, "/analytics", "2 new bookings, 1 booking cancelled.")
	body := b.page(t, "/bookings",
		"This was yesterday at 10:00. Did you see them?", "Call Maya", `href="tel:&#43;9779801234567"`,
		"Two people have 18:00 on ", "Call one of them",
		"1 booking made before is outside your new hours.", "outside your hours",
		"Kept here. It goes online when there is internet. Until then people can still book it.", "Online too.",
		"Dentist", "Nobody can book this", "12:00 <span>to 12:30</span>", ">All day</p>", "they cancelled", "Tell Ravi yourself: nothing is sent to them.",
		"Add a booking yourself", "Block a time", "The last 30 days", "Your hours, and what people can book", "!bookings came very fast")
	whole(t, body)
	if strings.Count(body, "Online too.") != 2 || strings.Count(body, "Kept here.") != 1 {
		t.Error("what was made online is said to be there too, or what was made here is said twice")
	}
	// Nothing is claimed of what nobody can know.
	srv.Answers.Waits = nil
	b.page(t, "/bookings", "!Online too.", "!Kept here.")
	srv.Answers = nil
	b.page(t, "/bookings", "!Online too.", "!Kept here.", "Ravi")
}

// What was booked or given up online while this computer was off is new when it
// gets here, also where somebody looked at the calendar in between. Told by
// when it was done, it was never said, and nobody was asked whether they saw
// the one whose time had gone by.
func TestABookingIsNewWhenItGetsHere(t *testing.T) {
	srv, b, _ := customers(t)
	var list []booking.Booking
	srv.Bookings.Setup = func() (*booking.Setup, error) { return shop(), nil }
	srv.Bookings.List = func(int, int) ([]booking.Booking, error) { return list, nil }
	b.page(t, "/bookings", "!Maya")
	srv.sat["bookings"] = Sitting{From: time.Now().Add(-time.Hour).Unix(), Last: time.Now().Add(-time.Hour).Unix()}

	missed, coming, off := booked(1, -1, 10, "Maya", 40*time.Hour), booked(2, 3, 11, "Ravi", 3*time.Hour), booked(3, 4, 10, "Anil", 50*time.Hour)
	gave := time.Now().Add(-2 * time.Hour)
	off.When.Cancelled, off.When.By = &gave, "visitor"
	list = []booking.Booking{missed, coming, off}
	b.page(t, "/analytics", nothingNew(t, srv))
	now := time.Now()
	for i := range list {
		list[i].When.Came = &now
	}
	b.page(t, "/analytics", "2 new bookings, 1 booking cancelled.")
	b.page(t, "/bookings", "This was yesterday at 10:00. Did you see them?", "Call Maya")
}

// Bookings that came faster than people book are offered to be cleared, each
// with a tick that can be taken away.
func TestAFloodOfBookingsIsClearedWithOnePress(t *testing.T) {
	srv, b, box := customers(t)
	var list []booking.Booking
	for i := range 40 {
		x := booked(i, 2+i/8, 9+i%8, fmt.Sprintf("Bot-%d.", i), 20*time.Hour-time.Duration(i)*time.Second)
		list = append(list, x)
	}
	slow := booked(90, 9, 10, "Maya", 3*time.Hour)
	list = append(list, slow)
	srv.Bookings.Setup = func() (*booking.Setup, error) { return shop(), nil }
	srv.Bookings.List = func(int, int) ([]booking.Booking, error) { return list, nil }
	body := b.page(t, "/bookings", "40 bookings came very fast", "Clear these 40 bookings")
	if strings.Count(body, `name="number"`) != 40 || strings.Contains(body, `name="number" value="`+slow.When.ID) {
		t.Error("the list to clear has somebody in it who booked as people do")
	}
	w := b.do(http.MethodPost, "/answers/do", url.Values{"do": {"clear"}, "to": {"bookings"}, "number": {list[0].When.ID, list[1].When.ID}})
	if at := w.Header().Get("Location"); !strings.HasPrefix(at, "/bookings?") || !strings.Contains(at, "m=2+bookings+are+cleared") || box.last() != "clear "+list[0].When.ID+" "+list[1].When.ID {
		t.Errorf("%s, %s", at, box.last())
	}
	list = list[:floodOf-1]
	b.page(t, "/bookings", "!came very fast")
}

// A long list of bookings turns its pages too.
func TestManyBookingsTurnTheirPages(t *testing.T) {
	srv, b, _ := customers(t)
	var list []booking.Booking
	for i := range 70 {
		list = append(list, booked(i, 1+i, 10, fmt.Sprintf("Person-%d.", i), time.Duration(i)*48*time.Hour))
	}
	srv.Bookings.Setup = func() (*booking.Setup, error) { return shop(), nil }
	srv.Bookings.List = func(int, int) ([]booking.Booking, error) { return list, nil }
	b.page(t, "/bookings", "Person-0.", "Person-49.", "!Person-50.", "1 to 50 of 70")
	b.page(t, "/bookings?from=50", "Person-50.", "Person-69.", "!Person-49.")
}

// What was done to a booking here holds online with the next look, which begins
// at once; with nothing online nothing is said of it.
func TestAChangeHereIsSaidToReachTheCalendarOnline(t *testing.T) {
	srv, b, box := customers(t)
	srv.Bookings.Setup = func() (*booking.Setup, error) { return shop(), nil }
	srv.Bookings.Cancel = func(string, bool, Actor) error { return nil }
	cancel := func() string {
		at, _ := url.QueryUnescape(b.do(http.MethodPost, "/bookings/act", url.Values{"do": {"cancel"}, "id": {"20270101-0123456789ab"}}).Header().Get("Location"))
		return at
	}
	if at := cancel(); !strings.Contains(at, "Cancelled. The time is free again. Online it holds after the next look.") {
		t.Errorf("it says %q", at)
	}
	time.Sleep(20 * time.Millisecond)
	box.mu.Lock()
	looks := box.looks
	box.mu.Unlock()
	if looks != 1 {
		t.Errorf("it looked %d times", looks)
	}
	box.is(func(n *AnswersNow) { n.On = false })
	if at := cancel(); strings.Contains(at, "Online") {
		t.Errorf("with nothing online it says %q", at)
	}
}

// Within the hours means the whole of it, on the day's own hours.
func TestWithinTheHours(t *testing.T) {
	s := shop()
	day := time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)
	s.Closed = []string{"2027-03-02"}
	at := func(d, h, m int) booking.Busy {
		return booking.Busy{Start: day.AddDate(0, 0, d).Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute), Minutes: 30}
	}
	for _, v := range []struct {
		d, h, m int
		want    bool
	}{{0, 9, 0, true}, {0, 16, 30, true}, {0, 16, 45, false}, {0, 8, 45, false}, {1, 10, 0, false}, {2, 10, 0, true}} {
		if got := withinHours(s, at(v.d, v.h, v.m), time.UTC); got != v.want {
			t.Errorf("day %d at %d:%02d: %v", v.d, v.h, v.m, got)
		}
	}
}

// A day is said as somebody says it.
func TestSaidDays(t *testing.T) {
	now := time.Date(2027, time.January, 6, 9, 0, 0, 0, time.UTC) // a Wednesday
	for _, v := range []struct {
		t    time.Time
		want string
	}{
		{time.Date(2027, time.January, 6, 8, 0, 0, 0, time.UTC), "at 08:00"},
		{time.Date(2027, time.January, 5, 23, 59, 0, 0, time.UTC), "yesterday at 23:59"},
		{time.Date(2027, time.January, 1, 8, 0, 0, 0, time.UTC), "on Friday at 08:00"},
		{time.Date(2026, time.December, 30, 8, 0, 0, 0, time.UTC), "on 30 December 2026 at 08:00"},
	} {
		if got := saidWhen(v.t, now); got != v.want {
			t.Errorf("%s is said %q, not %q", v.t, got, v.want)
		}
	}
	d := func(m time.Month, day int) time.Time { return time.Date(2026, m, day, 0, 0, 0, 0, time.UTC) }
	for _, v := range []struct {
		from, until time.Time
		want        string
	}{{d(12, 3), d(12, 10), "between 3 and 10 December"}, {d(11, 28), d(12, 2), "between 28 November and 2 December"}, {d(12, 3), d(12, 3), "of 3 December"}} {
		if got := saidBetween(v.from, v.until); got != v.want {
			t.Errorf("%q, not %q", got, v.want)
		}
	}
}
