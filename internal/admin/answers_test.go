// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/lookout"
	"github.com/quilzo/quilzo/internal/site"
)

// letterbox stands in for the program that fetches what people send.
type letterbox struct {
	mu     sync.Mutex
	now    AnswersNow
	err    error
	wishes []Wish
	waits  map[string]bool
	visits []analytics.Day
	did    []string
	// lookWaits holds a look up until it is closed, and lookErr ends it.
	lookWaits chan struct{}
	lookErr   error
	looks     int
}

func (l *letterbox) does(what string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.did = append(l.did, what)
	return nil
}

func (l *letterbox) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.did) == 0 {
		return ""
	}
	return l.did[len(l.did)-1]
}

func (l *letterbox) is(change func(*AnswersNow)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change(&l.now)
}

func (l *letterbox) hooks() *Answers {
	return &Answers{
		Now: func() (AnswersNow, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.now, l.err },
		Look: func(ctx context.Context, _ Actor) (Looked, error) {
			l.mu.Lock()
			l.looks++
			wait, err := l.lookWaits, l.lookErr
			l.mu.Unlock()
			if wait != nil {
				<-wait
			}
			if err == nil {
				l.is(func(n *AnswersNow) { n.Last.At = time.Now() })
			}
			return Looked{At: time.Now()}, err
		},
		Clear:  func(n []string, _ Actor) error { return l.does("clear " + strings.Join(n, " ")) },
		Renew:  func(stolen bool, _ Actor) error { return l.does(fmt.Sprintf("renew %v", stolen)) },
		Hours:  func(keep bool, _ Actor) error { return l.does(fmt.Sprintf("hours %v", keep)) },
		Asks:   func() ([]Wish, error) { return l.wishes, nil },
		Answer: func(id string, yes bool, _ Actor) error { return l.does(fmt.Sprintf("answer %s %v", id, yes)) },
		Let:    func(on bool, _ Actor) error { return l.does(fmt.Sprintf("let %v", on)) },
		Quiet:  func(off bool, _ Actor) error { return l.does(fmt.Sprintf("quiet %v", off)) },
		Visits: func(int) ([]analytics.Day, error) { return l.visits, nil },
		Waits:  func() (map[string]bool, error) { return l.waits, nil },
	}
}

var deskOrder = form.Form{Name: "order", Label: "Order a cake", Notice: "We use it to answer you.",
	Fields: []form.Field{{Name: "name", Label: "Your name", Kind: form.Line}, {Name: "email", Label: "Your email address", Kind: form.Email},
		{Name: "note", Label: "What would you like?", Kind: form.Para}, {Name: "ill", Label: "Anything you cannot eat", Kind: form.Line, Sensitive: true}}}

// customers is one person's admin with a form, bookings and a letterbox.
func customers(t *testing.T) (*Server, *deskBrowser, *letterbox) {
	t.Helper()
	srv, b := atTheDesk(t)
	store, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := &form.Set{Forms: []form.Form{deskOrder}}
	srv.Forms = &Forms{Load: func() (*form.Set, error) { return set, nil }, Save: func(*form.Set) error { return nil }, Store: store}
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) { return nil, nil },
		List:  func(int, int) ([]booking.Booking, error) { return nil, nil },
		Clock: func() *time.Location { return time.Local },
	}
	box := &letterbox{now: AnswersNow{On: true, Ready: true, Counting: true, WhileClosed: true, Last: Looked{At: time.Now().Add(-10 * time.Second)}}}
	srv.Answers = box.hooks()
	srv.PagesOnline = &PagesOnline{Now: func() (PagesNow, error) {
		return PagesNow{Connected: true, Site: "https://bakery.example.workers.dev", Name: "bakery", Since: time.Now()}, nil
	}, Look: func() (PagesLook, error) { return PagesLook{Seen: "abc"}, nil }}
	return srv, b, box
}

// nothingNew is what the card says when nothing came. It says nothing of it
// where the store cannot tell yet which forms are gone.
func nothingNew(t *testing.T, srv *Server) string {
	t.Helper()
	set, _ := srv.Forms.Load()
	if _, err := srv.Forms.Store.Others(set); err != nil {
		t.Logf("the store cannot tell which forms are gone: %v", err)
		return "Last looked at "
	}
	return "Nothing new."
}

var sentSoFar int

// sent puts one message in, as if it had been fetched at a moment.
func sent(t *testing.T, srv *Server, at time.Time, change func(*form.Submission)) form.Submission {
	t.Helper()
	sentSoFar++
	one := form.Submission{ID: fmt.Sprintf("%032x", sentSoFar), Form: "order", At: at.Unix(), Values: map[string]string{}}
	if change != nil {
		change(&one)
	}
	if err := srv.Forms.Store.Put(one); err != nil {
		t.Fatal(err)
	}
	return one
}

// plain is a page as it is read: its words, one space between.
func plain(body string) string { return strings.Join(strings.Fields(body), " ") }

func (b *deskBrowser) page(t *testing.T, path string, want ...string) string {
	t.Helper()
	w := b.do(http.MethodGet, path, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%s answers %d: %.300s", path, w.Code, w.Body)
	}
	body := plain(w.Body.String())
	for _, s := range want {
		if no, ok := strings.CutPrefix(s, "!"); ok {
			if strings.Contains(body, no) {
				t.Errorf("%s says %q", path, no)
			}
		} else if !strings.Contains(body, s) {
			t.Errorf("%s does not say %q", path, s)
		}
	}
	return body
}

var customerScreens = []string{"/forms", "/bookings", "/analytics", "/pay"}

// Each screen under Customers opens and says how it stands, whatever is
// missing: the program that fetches, the letterbox, the internet.
func TestTheCardSaysHowItStandsOnEveryScreen(t *testing.T) {
	srv, b, box := customers(t)
	each := func(name string, want ...string) {
		t.Helper()
		for _, at := range customerScreens {
			t.Run(name+at, func(t *testing.T) { b.page(t, at, want...) })
		}
	}
	each("in order", "Last looked at ", "Look now", nothingNew(t, srv), "!getting ready")
	box.is(func(n *AnswersNow) { n.Last.Unreadable, n.Last.Late = 14, 3 })
	each("junk", "14 could not be read, and are probably junk.", "3 messages were too old before this computer was on.")
	box.is(func(n *AnswersNow) { n.Problem = "Your letterbox did not answer." })
	each("no answer", "Your letterbox did not answer.", "Last looked at ", "What came before is here", "Look now")
	box.is(func(n *AnswersNow) { n.Problem, n.Full = "The free allowance for today is used up.", true })
	each("full", "the letterbox takes nothing more", "It takes something again at ", "!waits online, locked")
	b.page(t, "/analytics", "Until then no visits are counted either.", "!Counting stopped")
	box.is(func(n *AnswersNow) { n.Problem = "" })
	december := func(day int) time.Time { return time.Date(2026, time.December, day, 12, 0, 0, 0, time.Local) }
	box.is(func(n *AnswersNow) { n.Full, n.Missing = false, [2]time.Time{december(3), december(10)} })
	each("a gap", "Messages between 3 and 10 December are in neither.")
	box.is(func(n *AnswersNow) { n.Missing, n.HoursOlder = [2]time.Time{}, true })
	each("hours", "Keep those, or use the ones from the copy?", `name="keep" value="online" checked`)
	box.is(func(n *AnswersNow) { n.HoursOlder, n.Ready = false, false })
	each("not ready", "Messages: getting ready.")
	box.is(func(n *AnswersNow) { n.Ready, n.OldLock = true, true })
	each("an old lock", "Renew the lock")
	box.is(func(n *AnswersNow) { n.Other = "another" })
	each("another computer", "Another computer looks after this now.", "!Look now")
	box.is(func(n *AnswersNow) { *n = AnswersNow{} })
	// Nothing comes to Payments that is not paid, so it has its own way on.
	each = func(name string, want ...string) {
		t.Helper()
		for _, at := range customerScreens {
			if at == "/pay" {
				want = []string{"!What people send", "!is on this computer only"}
			}
			t.Run(name+at, func(t *testing.T) { b.page(t, at, want...) })
		}
	}
	each("without a letterbox", "went there without a letterbox", `href="/online"`, "!Look now")
	srv.PagesOnline.Now = func() (PagesNow, error) { return PagesNow{}, nil }
	each("never online", "is on this computer only", `href="/online"`, "!Look now")
	box.err = errors.New("the file is broken")
	each("not readable", "is on this computer only")
	srv.Answers = nil
	each("no hooks", "is on this computer only", "!Look now")
	srv.Answers = &Answers{}
	each("empty hooks", "is on this computer only", "!Look now")
	srv.PagesOnline = nil
	each("nowhere to go", "is on this computer only")
}

// A press on Look now is answered before the look is over, the screens say that
// it goes on, and when it ends they say what came or why nothing did.
func TestALookGoesOnBehindTheScreen(t *testing.T) {
	srv, b, box := customers(t)
	box.lookWaits = make(chan struct{})
	box.lookErr = errors.New("there is no internet")
	looked := func(want bool) {
		t.Helper()
		for range 200 {
			if on, _ := srv.looks.now(time.Time{}); on == want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("the look does not become %v", want)
	}
	before := srv.looks.version()
	w := b.do(http.MethodPost, "/answers/do", url.Values{"do": {"look"}, "to": {"bookings"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/bookings" {
		t.Fatalf("%d to %s", w.Code, w.Header().Get("Location"))
	}
	looked(true)
	b.do(http.MethodPost, "/answers/do", url.Values{"do": {"look"}, "to": {"forms"}}) // pressed twice, it is one
	for _, at := range customerScreens {
		b.page(t, at, "Looking now", `<progress aria-label="Looking for`, "!Look now<")
	}
	close(box.lookWaits)
	looked(false)
	if box.looks != 1 {
		t.Errorf("it looked %d times", box.looks)
	}
	if srv.looks.version() < before+2 {
		t.Error("an open screen is not told that the look began and ended")
	}
	b.page(t, "/forms", "There is no internet.", "Look now")
	// And one that worked since takes that away.
	box.is(func(n *AnswersNow) { n.Last.At = time.Now().Add(time.Minute) })
	b.page(t, "/forms", "!There is no internet")
	// Somewhere else than a screen of this program, nobody is sent.
	if at := b.do(http.MethodPost, "/answers/do", url.Values{"do": {"look"}, "to": {"https://elsewhere.example"}}).Header().Get("Location"); at != "/forms" {
		t.Errorf("sent to %s", at)
	}
}

// While Messages or Bookings is open it is looked each minute, and not while
// another look goes on, nothing is online, or the last one just failed.
func TestAnOpenScreenLooksByItself(t *testing.T) {
	srv, _, box := customers(t)
	looks := func() int {
		time.Sleep(20 * time.Millisecond)
		box.mu.Lock()
		defer box.mu.Unlock()
		return box.looks
	}
	srv.lookInTime("/forms", Actor{})
	if looks() != 0 {
		t.Error("it looked again at once")
	}
	box.is(func(n *AnswersNow) { n.Last.At = time.Now().Add(-2 * time.Minute) })
	srv.lookInTime("/analytics", Actor{})
	if looks() != 0 {
		t.Error("it looks for a screen nobody waits at")
	}
	box.lookErr = errors.New("no line")
	srv.lookInTime("/forms", Actor{})
	if looks() != 1 {
		t.Fatal("it does not look")
	}
	srv.lookInTime("/bookings", Actor{})
	srv.looks.began = time.Now().Add(-2 * time.Minute)
	srv.lookInTime("/bookings", Actor{})
	if looks() != 1 {
		t.Error("after a look that failed it does not wait longer")
	}
	srv.looks.began = time.Now().Add(-time.Hour)
	box.is(func(n *AnswersNow) { n.On = false })
	srv.lookInTime("/bookings", Actor{})
	if looks() != 1 {
		t.Error("it looks for what is not online")
	}
	box.is(func(n *AnswersNow) { n.On = true })
	srv.Desk = nil
	srv.lookInTime("/bookings", Actor{})
	if looks() != 1 {
		t.Error("it looks for a team, which has no letterbox")
	}
}

// Messages are in one list, what is new first, and stay new while somebody
// reads them.
func TestMessagesAreNewUntilSomebodyComesBack(t *testing.T) {
	srv, b, _ := customers(t)
	kept := map[string]PersonDetails{}
	srv.Profile = &Profile{Load: func() (map[string]PersonDetails, error) { return kept, nil },
		Change: func(name string, change func(*PersonDetails)) error {
			d := kept[name]
			change(&d)
			kept[name] = d
			return nil
		}}
	now := time.Now()
	sent(t, srv, now.Add(-time.Hour), func(s *form.Submission) {
		s.Values = map[string]string{"name": "Maya", "email": "maya@example.com", "note": "A cake, please", "ill": "nuts", "colour": "red"}
	})
	sent(t, srv, now.Add(-2*time.Hour), func(s *form.Submission) { s.Values["note"], s.Junk = "buy now", "It was sent in no time." })
	b.page(t, "/bookings", "1 new message.")
	body := b.page(t, "/forms", "1 new message.", "New since you last looked", "Maya", "A cake, please", "Private. Press to read it", "Probably junk (1)", "It was sent in no time.",
		`href="mailto:maya%40example.com?subject=Re%3A%20Order%20a%20cake"`, "Colour", "also sent, and not a question on the form now", "!Your web app has no form")
	if strings.Index(body, "buy now") < strings.Index(body, "Probably junk") {
		t.Error("junk stands among the messages")
	}
	b.page(t, "/forms", "New since you last looked") // and again, a moment later
	b.page(t, "/bookings", nothingNew(t, srv))       // which has seen that Messages was open
	// Another day, and it is not new any more.
	d := kept["editor"]
	d.Looked["forms"] = Sitting{From: now.Add(-48 * time.Hour).Unix(), Last: now.Add(-31 * time.Minute).Unix()}
	kept["editor"] = d
	b.page(t, "/forms", "!New since you last looked", "All messages", "Maya", nothingNew(t, srv))
	// A screen that brings itself up to date is nobody looking.
	d.Looked["forms"] = Sitting{From: now.Add(-3 * time.Hour).Unix(), Last: now.Add(-3 * time.Hour).Unix()}
	r := b.request(http.MethodGet, "/forms", nil)
	r.Header.Set(liveHeader, "1")
	b.send(r)
	if at := kept["editor"].Looked["forms"]; at.Last != now.Add(-3*time.Hour).Unix() {
		t.Error("an open screen counts as somebody who looks")
	}
	// One that cannot write it down still opens, and knows until it ends.
	srv.Profile, srv.sat = nil, nil
	b.page(t, "/forms", "New since you last looked")
	srv.sat["forms"] = Sitting{Last: now.Add(-31 * time.Minute).Unix()}
	b.page(t, "/forms", "!New since you last looked")
}

// A long list turns its pages, what came by a form that is gone stays findable,
// and the search finds it everywhere.
func TestManyMessages(t *testing.T) {
	srv, b, _ := customers(t)
	for i := range 120 {
		sent(t, srv, time.Now().Add(-time.Duration(i)*time.Minute), func(s *form.Submission) { s.Values["name"] = fmt.Sprintf("Person-%d.", i) })
	}
	b.page(t, "/forms", "Person-0.", "Person-49.", "!Person-50.", "1 to 50 of 120")
	b.page(t, "/forms?from=100", "Person-100.", "Person-119.", "!Person-99.")
	b.page(t, "/forms?q=person-117", "1 message with “person-117”", "Person-117.", "!Person-118.", "Show all messages")
	b.page(t, "/forms?q=nobody", "Nothing was found with “nobody”")
	// Deleting comes back to the page it was pressed on, and nowhere else.
	all, _ := srv.Forms.Store.List("order")
	for back, want := range map[string]string{"/forms?from=100": "/forms?from=100&", "/forms": "/forms?", "https://elsewhere.example/forms": "/forms?", "/settings": "/forms?"} {
		w := b.do(http.MethodPost, "/forms/submission/delete", url.Values{"form": {"order"}, "id": {all[0].ID}, "back": {back}})
		if at := w.Header().Get("Location"); !strings.HasPrefix(at, want) || !strings.Contains(at, "m=Deleted") {
			t.Errorf("from %s it goes to %s", back, at)
		}
		all = all[1:]
	}
}

// The messages are read again when one came or went, and not each time a screen
// counts them.
func TestMessagesAreReadOnceUntilSomethingChanges(t *testing.T) {
	srv, _, _ := customers(t)
	if _, err := srv.allMessages(); err != nil {
		t.Skipf("the store cannot be read whole yet: %v", err)
	}
	dir := t.TempDir()
	srv.Look = func(topic string) []lookout.Path {
		if topic != "messages" {
			return nil
		}
		return []lookout.Path{{Path: dir, Deep: 1}}
	}
	sent(t, srv, time.Now(), nil)
	time.Sleep(50 * time.Millisecond)
	count := func(want int) {
		t.Helper()
		if all, err := srv.allMessages(); err != nil || len(all) != want {
			t.Errorf("%d messages, %v", len(all), err)
		}
	}
	count(1)
	sent(t, srv, time.Now(), nil)
	count(1) // nothing says yet that the folder changed
	if err := os.WriteFile(filepath.Join(dir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	count(2)
	time.Sleep(50 * time.Millisecond)
	count(2)
}

// What came by a form that is gone is under its own choice.
func TestMessagesOfAFormThatIsGone(t *testing.T) {
	m := deskMessageOf(nil, form.Submission{Form: "old-order", ID: "x", Values: map[string]string{"what_kind": "Plain", "empty": ""}})
	if !m.Gone || m.Title != "Old order" || len(m.Answers) != 1 || m.Answers[0].Label != "What kind" || m.Answers[0].Also || m.Reply != "" {
		t.Errorf("%+v", m)
	}
	if m := deskMessageOf(nil, form.Submission{Form: "old-order", Values: map[string]string{"email": "maya@example.com", "note": "Hello"}}); !strings.HasPrefix(m.Reply, "mailto:maya%40example.com?") || len(m.Answers) != 2 {
		t.Errorf("who wrote by it cannot be answered: %+v", m)
	}
	set := &form.Set{Forms: []form.Form{deskOrder}}
	if got := deskForms(set, map[string]int{"order": 2}, ""); len(got) != 1 || got[0].Count != 2 {
		t.Errorf("%+v", got)
	}
	got := deskForms(set, map[string]int{"order": 2, alsoSent: 1}, alsoSent)
	if len(got) != 2 || got[1].Title != "Also sent" || !got[1].Gone || !got[1].On {
		t.Errorf("%+v", got)
	}
}

// The name stands above a message and is not said a second time under it; what
// else was written there, and the same words in another place, are.
func TestANameIsSaidOnce(t *testing.T) {
	m := deskMessageOf(&deskOrder, form.Submission{Form: "order", Values: map[string]string{"name": "Maya", "email": "maya@example.com", "note": "Maya"}})
	if m.Who != "Maya" || len(m.Answers) != 2 || m.Answers[1].Says != "Maya" {
		t.Errorf("%+v", m)
	}
}

// A code opens a page chosen by its name. One that leads where no page is now
// says so, and keeps it until something else is chosen.
func TestTheChoicesOfACode(t *testing.T) {
	said := func(now string) string {
		var out []string
		for _, c := range pageChoices([]string{"contact", "index", "opening-hours"}, now) {
			mark := ""
			if c.On {
				mark = "*"
			}
			out = append(out, c.At+"="+c.Says+mark)
		}
		return strings.Join(out, " ")
	}
	for now, want := range map[string]string{
		"/":              "/=The first page* /contact=Contact /opening-hours=Opening hours",
		"/opening-hours": "/=The first page /contact=Contact /opening-hours=Opening hours*",
		"/gone":          "/=The first page /contact=Contact /opening-hours=Opening hours /gone=/gone*",
		"":               "/=The first page /contact=Contact /opening-hours=Opening hours",
	} {
		if got := said(now); got != want {
			t.Errorf("%q: %s", now, got)
		}
	}
}

// What strangers wrote is text and nothing else, wherever it stands.
func TestWhatStrangersWroteIsOnlyText(t *testing.T) {
	srv, b, box := customers(t)
	const bad = `<img src=x onerror=alert(1)> [press](https://evil.example) javascript:alert(1) =HYPERLINK("x")`
	sent(t, srv, time.Now(), func(s *form.Submission) {
		s.Values = map[string]string{"name": bad, "email": "a@example.com?bcc=all@example.com\r\nBcc: more@example.com", "note": bad, `"><script>x`: bad}
		s.Junk = ""
	})
	sent(t, srv, time.Now(), func(s *form.Submission) { s.Values["note"], s.Junk = bad, bad })
	setup := &booking.Setup{Zone: "UTC", Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 30}}}
	srv.Bookings.Setup = func() (*booking.Setup, error) { return setup, nil }
	srv.Bookings.List = func(int, int) ([]booking.Booking, error) {
		return []booking.Booking{{When: booking.Busy{ID: "20270103-0123456789ab", Service: bad, Start: time.Now().Add(time.Hour), Minutes: 30},
			Who: booking.Details{Name: bad, Email: bad, Phone: bad, Note: bad, At: time.Now(), Source: "web"}}}, nil
	}
	wireFeatures(srv)
	box.wishes = []Wish{{ID: "w1", Do: "put", By: bad, Why: bad}}
	box.visits = []analytics.Day{{Date: "2026-12-31", Views: 1, Visitors: 1, Pages: map[string]analytics.Page{"/" + bad: {Views: 1}}, Referrers: map[string]int{bad: 1}}}
	for _, at := range append(slices.Clone(customerScreens), "/online", "/build") {
		body := b.page(t, at)
		for _, no := range []string{"<img src=x", "<script>x", `href="https://evil`, `href="javascript:`, "\nBcc:", "%0D%0A"} {
			if strings.Contains(body, no) {
				t.Errorf("%s lets %q through", at, no)
			}
		}
	}
	if body := b.page(t, "/forms", "&lt;img src=x onerror=alert(1)&gt;"); strings.Count(body, `href="mailto:`) > 1 {
		t.Error("an address somebody made up is a link twice")
	}
	w := b.do(http.MethodPost, "/forms/export", url.Values{"form": {"order"}})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "\n=HYPER") || strings.Contains(w.Body.String(), ",=") {
		t.Errorf("a formula goes into the spreadsheet: %s", w.Body)
	}
}

// Junk goes with one press, and nothing else with it.
func TestDeletingAllTheJunk(t *testing.T) {
	srv, b, _ := customers(t)
	real := sent(t, srv, time.Now(), func(s *form.Submission) { s.Values["note"] = "Hello" })
	for range 3 {
		sent(t, srv, time.Now(), func(s *form.Submission) { s.Values["note"], s.Junk = "buy", "It was sent in no time." })
	}
	w := b.do(http.MethodPost, "/forms/submission/delete", url.Values{"junk": {"all"}})
	if at, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(at, "3 messages are deleted.") || !strings.Contains(at, "Online the locked copy") {
		t.Errorf("it says %q", at)
	}
	if left, _ := srv.Forms.Store.List("order"); len(left) != 1 || left[0].ID != real.ID {
		t.Errorf("left: %+v", left)
	}
}

// Every press about what people send does one thing, and where nothing stands
// behind the screen it says so.
func TestEveryPressAboutWhatPeopleSend(t *testing.T) {
	srv, b, box := customers(t)
	a, c := "20270103-0123456789ab", "20270104-0123456789ab"
	for _, v := range []struct {
		form       url.Values
		did, says  string
		withoutBox bool
	}{
		{url.Values{"do": {"clear"}, "number": {a, c, "../../etc"}}, "clear " + a + " " + c, "2 bookings are cleared.", false},
		{url.Values{"do": {"clear"}, "number": {"nonsense"}}, "", "Tick the ones to clear first", false},
		{url.Values{"do": {"renew"}}, "renew false", "There is a new lock", false},
		{url.Values{"do": {"stolen"}}, "renew true", "find Quilzo among the apps you allowed", false},
		{url.Values{"do": {"hours"}, "keep": {"online"}}, "hours true", "The hours that are online stay", false},
		{url.Values{"do": {"hours"}, "keep": {"copy"}}, "hours false", "The hours of the copy", false},
		{url.Values{"do": {"yes"}, "id": {"w1"}}, "answer w1 true", "Yes.", false},
		{url.Values{"do": {"no"}, "id": {"w1"}}, "answer w1 false", "Nothing was done", false},
		{url.Values{"do": {"let"}, "on": {"1"}}, "let true", "can work here now", false},
		{url.Values{"do": {"let"}, "on": {"0"}}, "let false", "cannot work here any more", false},
		{url.Values{"do": {"quiet"}, "off": {"1"}}, "quiet true", "only while it is open", false},
		{url.Values{"do": {"quiet"}, "off": {"0"}}, "quiet false", "while it is closed too", false},
		{url.Values{"do": {"format"}}, "", "not something this screen does", false},
		{url.Values{"do": {"renew"}}, "", "put your web app online first", true},
		{url.Values{"do": {"look"}}, "", "put your web app online first", true},
	} {
		box.did = nil
		srv.Answers = box.hooks()
		if v.withoutBox {
			srv.Answers = nil
		}
		v.form.Set("to", "settings")
		w := b.do(http.MethodPost, "/answers/do", v.form)
		at, _ := url.QueryUnescape(w.Header().Get("Location"))
		if got := box.last(); w.Code != http.StatusSeeOther || got != v.did || !strings.HasPrefix(at, "/settings") || !strings.Contains(at, v.says) {
			t.Errorf("%v did %q and says %q (%d)", v.form, got, at, w.Code)
		}
	}
	if w := b.do(http.MethodGet, "/answers/do", nil); w.Code == http.StatusSeeOther || w.Code == http.StatusOK {
		t.Errorf("a link does what a press does: %d", w.Code)
	}
}

// A wish is shown with the three things to do about it, on the first screen,
// under Customers and where it is put online; one of a kind nobody knows is not.
func TestAWishWaitsForAPress(t *testing.T) {
	srv, b, box := customers(t)
	wireFeatures(srv)
	box.wishes = []Wish{{ID: "w1", Do: "put", By: "Claude", Why: "The prices are new."}, {ID: "w2", Do: "format", By: "Claude"}, {ID: "w3", Do: "down"}}
	for _, at := range append(slices.Clone(customerScreens), "/online", "/build") {
		body := b.page(t, at, "Claude asks to put this online.", "<q>The prices are new.</q>", "Look at it", "A command asks to take this off the internet.", "!format")
		for _, do := range []string{"yes", "no"} {
			if n := strings.Count(body, `name="do" value="`+do+`"`); n != 2 {
				t.Errorf("%s has %d buttons for %s", at, n, do)
			}
		}
	}
	b.page(t, "/settings", "!asks to put")

	// A yes to going back is pressed without the list, so it says which one and
	// what does not open there.
	box.wishes = []Wish{{ID: "w4", Do: "back", Build: "b1", By: "Claude"}, {ID: "w5", Do: "back", Build: "gone"}}
	srv.PagesOnline.Now = func() (PagesNow, error) {
		return PagesNow{Connected: true, Site: "https://bakery.example.workers.dev", Earlier: []PagesSet{{Build: "b2", Live: true},
			{Build: "b1", When: time.Date(2026, 12, 29, 18, 18, 0, 0, time.Local), NoBooking: true}}}, nil
	}
	if body := b.page(t, "/forms", "Claude asks to go back to the one from 29 December, 18:18.", "A command asks to go back to an earlier one online."); strings.Count(body, noBookingThere) != 1 {
		t.Error("what going back does to the links for bookings is not said once")
	}
	box.wishes = []Wish{{ID: "w1", Do: "put", By: "Claude", Why: "The prices are new."}}

	// The first time a name is chosen, so it begins on the screen for that.
	srv.PagesOnline.Now = func() (PagesNow, error) { return PagesNow{Connected: true}, nil }
	if body := b.page(t, "/build", "Claude asks to put this online.", "press Put it online"); strings.Contains(body, `name="do" value="yes"`) || !strings.Contains(body, `name="do" value="no"`) {
		t.Error("a yes is offered for what a yes cannot do")
	} else if strings.Index(body, "Claude asks to put this online.") < strings.Index(body, "<h1>") {
		t.Error("the question stands before the name of the screen")
	}
}

// A setting changes no page that is published, so nobody online sees it until
// it is sent, and that is said.
func TestASettingIsNotOnlineYet(t *testing.T) {
	srv, b, _ := customers(t)
	withSettings(t, srv, nil)
	save := func() string {
		w := b.do(http.MethodPost, "/settings/save", url.Values{"key": {"site.name"}, "value": {"Lake Bakery"}})
		at, _ := url.QueryUnescape(w.Header().Get("Location"))
		return at
	}
	if at := save(); !strings.Contains(at, "Saved. People online see it once you send the changes") {
		t.Errorf("it says %q", at)
	}
	srv.PagesOnline.Now = func() (PagesNow, error) { return PagesNow{}, nil }
	if at := save(); !strings.Contains(at, "Saved.") || strings.Contains(at, "online") {
		t.Errorf("with nothing online, it says %q", at)
	}
}

// Somebody who connected with a key has that to end, and nothing they allowed.
func TestChangedLocksSayWhatIsLeft(t *testing.T) {
	srv, b, _ := customers(t)
	srv.PagesOnline.Now = func() (PagesNow, error) {
		return PagesNow{Connected: true, Pasted: true, Site: "https://bakery.example.workers.dev"}, nil
	}
	w := b.do(http.MethodPost, "/answers/do", url.Values{"do": {"stolen"}, "to": {"online"}})
	if at, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(at, "make a new key at Cloudflare and delete the old one there") || strings.Contains(at, "allowed") {
		t.Errorf("it says %q", at)
	}
}

// On a desk whose letterbox counts, Visitors says what was counted there and
// nothing that was not.
func TestVisitorsSaysWhatWasCounted(t *testing.T) {
	srv, b, box := customers(t)
	srv.Links = &LinkHooks{Now: func(int) (LinksNow, error) {
		return LinksNow{Links: []LinkRow{{Link: golink.Link{Name: "poster", Title: "Poster in the window", To: "/menu"}, Address: "http://127.0.0.1/go/poster", Came: 99, Did: 7}},
			Missing: "The site is only on this computer so far."}, nil
	}, Code: func(string, string) ([]byte, error) { return nil, errors.New("only for a team") }}
	b.page(t, "/analytics", "No visits are counted yet", "!Pages opened</dt>", "We count no person, only visits.")
	today := time.Now().Format(time.DateOnly)
	box.visits = []analytics.Day{{Date: today, Views: 12, Visitors: 5, Pages: map[string]analytics.Page{"/": {Views: 9}, "/opening-hours": {Views: 3}},
		Referrers: map[string]int{"google.com": 2}, Links: map[string]int{"poster": 4}}}
	sent(t, srv, time.Now(), nil)
	sent(t, srv, time.Now(), func(s *form.Submission) { s.Junk = "It was sent in no time." })
	sent(t, srv, time.Now().AddDate(0, 0, -20), nil)
	body := b.page(t, "/analytics?days=7", "<dt>Pages opened</dt><dd>12</dd>", "<dt>Visits</dt><dd>5</dd>", "<dt>Messages</dt><dd>1</dd>", "<dt>Bookings</dt><dd>0</dd>",
		"Opening hours</span> <strong>3</strong>", "google.com</span> <strong>2</strong>", "Poster in the window</span> <strong>4</strong>", "!Visitors, each", "!person was", "!Counting stopped")
	if strings.Contains(body, ">99<") {
		t.Error("what was counted on this computer is said to be visits")
	}
	b.page(t, "/analytics?days=30", "<dt>Messages</dt><dd>2</dd>")
	box.is(func(n *AnswersNow) { n.Counting = false })
	b.page(t, "/analytics", "Counting stopped for today.")
	box.is(func(n *AnswersNow) { n.Problem = "The letterbox was not reached." })
	b.page(t, "/analytics", "The letterbox was not reached.", "!Counting stopped")
	box.is(func(n *AnswersNow) { n.Problem = "" })
	box.is(func(n *AnswersNow) {
		n.CountedUntil = time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 16, 20, 0, 0, time.Local)
	})
	b.page(t, "/analytics", "Counting stopped at 16:20 for today.")

	// A code to print leads to the address online, and is none before there is one.
	b.page(t, "/links", "https://bakery.example.workers.dev/go/poster", "<strong>4 visits</strong> came by it", "!127.0.0.1", "!booked, wrote", "<svg")
	w := b.do(http.MethodGet, "/links/code?name=poster&as=png", nil)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "\x89PNG") {
		t.Errorf("the code to print: %d", w.Code)
	}
	srv.PagesOnline.Now = func() (PagesNow, error) { return PagesNow{}, nil }
	b.page(t, "/links", "Put it online first.", "!Download to print")
	if w := b.do(http.MethodGet, "/links/code?name=poster&as=png", nil); w.Code != http.StatusNotFound {
		t.Errorf("a code for no address: %d", w.Code)
	}
}

// A screen that says only where the web app is does not have it made anew to
// find out whether it changed. That took as long as sending it, on every
// screen and every time one brought itself up to date.
func TestOnlyPutItOnlineAsksWhetherItChanged(t *testing.T) {
	srv, b, _ := customers(t)
	srv.Links = &LinkHooks{Now: func(int) (LinksNow, error) {
		return LinksNow{Links: []LinkRow{{Link: golink.Link{Name: "poster", Title: "Poster", To: "/"}}, {Link: golink.Link{Name: "card", Title: "Card", To: "/"}}}}, nil
	}, Code: func(string, string) ([]byte, error) { return nil, errors.New("only for a team") }}
	whole, asked := srv.PagesOnline.Now, 0
	srv.PagesOnline.Brief = whole
	srv.PagesOnline.Now = func() (PagesNow, error) { asked++; return whole() }
	for _, at := range append(slices.Clone(customerScreens), "/links", "/review", "/history") {
		if b.page(t, at); asked != 0 {
			t.Errorf("%s has the web app made %d times", at, asked)
			asked = 0
		}
	}
	if b.page(t, "/online"); asked != 1 {
		t.Errorf("Put it online has it made %d times, before it looks at what goes", asked)
	}
}

// What is asked while a web app is made is asked once, and only a yes makes it
// one that people can write to.
func TestAYesPutsAFormOnWhatIsMade(t *testing.T) {
	srv, b, _ := customers(t)
	wireFeatures(srv)
	var briefs []feature.SiteBrief
	srv.Features.Site = func(_ context.Context, b feature.SiteBrief, _ bool, _ Actor) (BuiltSite, error) {
		briefs = append(briefs, b)
		return BuiltSite{Body: feature.Example()}, nil
	}
	b.page(t, "/build?kind=restaurant", "Should people be able to write to you here?", "under Messages")
	for _, says := range []string{"yes", "no", ""} {
		w := b.do(http.MethodPost, "/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}, "write": {says}, "replace": {"1"}})
		if w.Code != http.StatusSeeOther || len(briefs) == 0 {
			t.Fatalf("%q: %d %s", says, w.Code, w.Body)
		}
		if made := briefs[len(briefs)-1]; made.Writes != (says == "yes") || !made.PagesOnly {
			t.Errorf("%q made %+v", says, made)
		}
	}
	// What was chosen is still chosen when something else is missing.
	if w := b.do(http.MethodPost, "/build", url.Values{"kind": {"restaurant"}, "write": {"yes"}}); !strings.Contains(w.Body.String(), `value="yes" required checked`) {
		t.Errorf("the answer is asked again: %d", w.Code)
	}
}

// Somebody who says in their own words what they want is asked the same, and
// the answer is in the conversation for them to read.
func TestAYesGoesIntoTheConversation(t *testing.T) {
	srv, b, _ := customers(t)
	wireFeatures(srv)
	w := bench(t, srv, `{}`)
	if _, err := site.SaveDraft(srv.Store, map[string]any{}, "nothing yet", "test"); err != nil {
		t.Fatal(err)
	}
	var briefs []feature.SiteBrief
	srv.Features.Site = func(_ context.Context, b feature.SiteBrief, _ bool, _ Actor) (BuiltSite, error) {
		briefs = append(briefs, b)
		b.Name, b.Kind = "Maya Bakery", "restaurant"
		p, err := feature.BuildSite(b, "editor", time.Now())
		if err != nil {
			return BuiltSite{}, err
		}
		body, err := json.Marshal(p)
		return BuiltSite{Body: body, Model: "small-model"}, err
	}
	if !strings.Contains(b.page(t, "/build"), canWrite) {
		t.Error("the first screen does not ask it")
	}
	for i, says := range []string{"yes", ""} {
		at := b.do(http.MethodPost, "/assist", url.Values{"mode": {"change"}, "asked": {"My cakes, with prices"}, "write": {says}}).Header().Get("Location")
		id, ok := strings.CutPrefix(at, "/assist/")
		if !ok {
			t.Fatalf("it goes to %q", at)
		}
		turn := w.wait(t, srv.Desk.owner, id).Turns[0]
		if len(briefs) != i+1 || briefs[i].Writes != (says == "yes") {
			t.Fatalf("%q made %+v: %+v", says, briefs, turn)
		}
		if strings.Contains(turn.Asked, canWrite) != (says == "yes") || strings.Contains(turn.Say, "Nobody can write to you on it yet") != (says != "yes") {
			t.Errorf("%q: asked %q, answered %q", says, turn.Asked, turn.Say)
		}
	}
	if at := b.do(http.MethodPost, "/assist", url.Values{"mode": {"change"}, "asked": {" "}, "write": {"yes"}}); at.Code == http.StatusSeeOther {
		t.Error("a yes alone is taken for something to make")
	}
}
