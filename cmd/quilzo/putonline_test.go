// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// One press puts it online, from the window to the account and back, with the
// whole studio in a program of its own and a Cloudflare that is not one.

const (
	studioSkyEnv  = "QUILZO_TEST_STUDIO_SKY"
	studioKeysEnv = "QUILZO_TEST_STUDIO_KEYS"
)

// underAPretendSky has a program that a test started ask the test for
// Cloudflare, and keep its key where the test says (TestMain).
func underAPretendSky() {
	at := os.Getenv(studioSkyEnv)
	if at == "" {
		return
	}
	through := &http.Client{Transport: toTheTest{at}}
	cloudHTTP, boxHTTP = through, through
	cloudKeyFile = func() (string, error) { return filepath.Join(os.Getenv(studioKeysEnv), "cloudflare.key"), nil }
	cloudput.Waits.Fresh, cloudput.Waits.Look, cloudput.Waits.Pause = 0, 2*time.Second, time.Millisecond
	letterbox.Waits.Open, letterbox.Waits.Pause, letterbox.Waits.Longest, letterbox.Waits.Ready = 0, time.Millisecond, time.Millisecond, 50*time.Millisecond
	edgePause, boxReadySoon, pagesGoOn = time.Millisecond, 50*time.Millisecond, 200*time.Millisecond
}

// onePress is a web app in the studio, and the Cloudflare it meets.
type onePress struct {
	*oneDeskRun
	t   *testing.T
	sky *pretend.Cloudflare
	// wire says of a request whether it arrives, and holds it if it likes.
	wire atomic.Pointer[func(*http.Request) pretend.When]
}

func startsUnder(t *testing.T) *onePress {
	t.Helper()
	humanOut(t)
	p := &onePress{t: t, sky: pretend.New(t)}
	p.sky.Key = strings.Repeat("k", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Scheme, r.URL.Host = "https", r.Header.Get("X-For")
		when := pretend.Never
		if wire := p.wire.Load(); wire != nil {
			when = (*wire)(r)
		}
		if when == pretend.Before {
			panic(http.ErrAbortHandler)
		}
		resp, err := p.sky.RoundTrip(r)
		if err != nil || when == pretend.After {
			panic(http.ErrAbortHandler)
		}
		defer resp.Body.Close()
		maps.Copy(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(studioSkyEnv, srv.URL)
	t.Setenv(studioKeysEnv, t.TempDir())
	p.oneDeskRun = insideStudio(t, t.TempDir())
	p.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Hill Bakery"}})
	(&sellingDesk{oneDeskRun: p.oneDeskRun}).puts("name", "Plum cake", "price", "£4.50")
	return p
}

// under changes or reads something of that Cloudflare, which is asked from
// another program meanwhile: its own lock is taken after the one and before
// the other.
func (p *onePress) under(do func(sky *pretend.Cloudflare)) {
	p.sky.Says("", "")
	do(p.sky)
	p.sky.Says("", "")
}

// sent is how many sets ever went there.
func (p *onePress) sent() (n int) {
	p.under(func(sky *pretend.Cloudflare) { n = len(sky.Scripts["hill-bakery"].Versions) })
	return n
}

// breaks has every line be as the test says, until mended.
func (p *onePress) breaks(wire func(*http.Request) pretend.When) { p.wire.Store(&wire) }
func (p *onePress) mended()                                      { p.wire.Store(nil) }

var isSeen = regexp.MustCompile(`name="seen" value="([^"]*)"`)

// reads is a screen, its address and its words.
func (p *onePress) reads(path string) (at, page, words string) {
	p.t.Helper()
	code, at, page := p.get(path)
	if code != http.StatusOK {
		p.t.Fatalf("%s answers %d: %.300s", path, code, wordsIn(page))
	}
	return at, page, wordsIn(page)
}

// ends waits until nothing goes there any more, and reads what it says.
func (p *onePress) ends() string {
	p.t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, page, words := p.reads("/online"); !strings.Contains(page, `value="stop"`) {
			return words
		}
	}
	p.t.Fatal("it never ends")
	return ""
}

// isThere puts it online the first time, with a key instead of the browser.
func (p *onePress) isThere() {
	p.t.Helper()
	p.publish(nil)
	p.press("/online/do", url.Values{"do": {"cancel"}})
	if _, _, page := p.press("/online/do", url.Values{"do": {"token"}, "token": {p.sky.Key}}); !strings.Contains(wordsIn(page), "Cloudflare is connected") {
		p.t.Fatalf("the key is not taken: %.400s", wordsIn(page))
	}
	_, page, _ := p.reads("/online")
	p.press("/online/do", url.Values{"do": {"put"}, "name": {"hill-bakery"}, "seen": {isSeen.FindStringSubmatch(page)[1]}})
	if said := p.ends(); !strings.Contains(said, "It is online") || !p.sky.Says("hill-bakery", "Plum cake") {
		p.t.Fatalf("the first press: %.500s", said)
	}
}

// writes changes the first line of the first page.
func (p *onePress) writes(words string) {
	p.t.Helper()
	if !p.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {words}}) {
		p.t.Fatal("it is not kept")
	}
}

// pressNow is the one button, with what the screen showed: where it leads.
func (p *onePress) pressNow() (at, words string) {
	p.t.Helper()
	_, page, said := p.reads("/review")
	m := shownNow.FindStringSubmatch(page)
	if m == nil {
		p.t.Fatalf("there is no button: %.400s", said)
	}
	_, at, page = p.press("/publish", url.Values{"shown": {m[1]}})
	return at, wordsIn(page)
}

func (p *onePress) store() *store.Store {
	p.t.Helper()
	s, err := store.Open(filepath.Join(p.dir, ".quilzo"))
	if err != nil {
		p.t.Fatal(err)
	}
	return s
}

// The first press keeps a version and opens Cloudflare, without a page between
// that only says to go on. Nothing is asked of Cloudflare before they agreed.
func TestTheFirstPressOpensCloudflare(t *testing.T) {
	p := startsUnder(t)
	if at, _, words := p.reads("/online"); at != "/review" || !strings.Contains(words, "Your browser opens at Cloudflare") {
		t.Errorf("the menu leads to %s: %.300s", at, words)
	}
	at, words := p.pressNow()
	if at != "/online?kept=1" || !strings.Contains(words, "Cloudflare is open in your browser") || strings.Contains(words, "Connect Cloudflare") {
		t.Errorf("the press leads to %s: %.300s", at, words)
	}
	if said := p.line(t); !strings.Contains(said, `"browse":"https://dash.cloudflare.com/`) {
		t.Errorf("the window hears %.200s", said)
	}
	p.under(func(sky *pretend.Cloudflare) {
		if sky.Calls != 0 {
			t.Errorf("Cloudflare was asked %d things before anybody agreed", sky.Calls)
		}
	})
	if s := p.store(); s.GetRef(site.RefLive) == "" || !strings.Contains(saysAll(t, s, site.RefDraft), menuHours) {
		t.Error("the press kept nothing, or took a question away")
	}
	// Pressed once more while it waits, it opens no second one.
	if _, words := p.pressTwice(); !strings.Contains(words, "Cloudflare is open in your browser") {
		t.Errorf("pressed again: %.300s", words)
	}
	// They close the browser, and come back tomorrow.
	p.press("/online/do", url.Values{"do": {"cancel"}})
	if at, _, words := p.reads("/online"); at != "/online" || !strings.Contains(words, "Connect Cloudflare") {
		t.Errorf("later: %s %.300s", at, words)
	}
}

// pressTwice sends the same press again, as somebody does who sees nothing
// happen.
func (p *onePress) pressTwice() (at, words string) {
	p.t.Helper()
	_, at, page := p.press("/publish", url.Values{"shown": {"what-it-was"}})
	return at, wordsIn(page)
}

// Once it is online the same button sends the change, says first what people
// will see differently, and has nothing more to ask.
func TestTheSameButtonSendsTheChange(t *testing.T) {
	p := startsUnder(t)
	p.isThere()
	p.writes("Bread from six in the morning.")
	_, _, home := p.reads("/build")
	if !strings.Contains(home, "Put the change online") || strings.Contains(home, "Put it online") {
		t.Errorf("the first screen says %.600s", home)
	}
	if _, _, review := p.reads("/review"); !strings.Contains(review, "What people will see differently") || !strings.Contains(review, "first page") {
		t.Errorf("before the press: %.600s", review)
	}
	if at, _ := p.pressNow(); at != "/online?kept=1" {
		t.Errorf("the press leads to %s", at)
	}
	if said := p.ends(); !strings.Contains(said, "The changes are online") || !p.sky.Says("hill-bakery", "Bread from six in the morning.") {
		t.Errorf("after it: %.500s", said)
	}
	if got := saysAll(t, p.store(), site.RefDraft); !strings.Contains(got, menuHours) {
		t.Error("the questions are gone from their own pages")
	}

	// Nothing is new: the button is not there, and a press of before does
	// nothing, and says so.
	sent := p.sent()
	if _, _, home := p.reads("/build"); strings.Contains(home, "Put the change online") || !strings.Contains(home, "It is online") {
		t.Errorf("with nothing new, the first screen says %.600s", home)
	}
	if at, words := p.pressTwice(); !strings.HasPrefix(at, "/online") || !strings.Contains(words, "People see what you see here.") {
		t.Errorf("with nothing new, the press leads to %s: %.400s", at, words)
	}
	p.ends()
	if now := p.sent(); now != sent {
		t.Errorf("nothing was new, and it was sent %d times more", now-sent)
	}
}

// What people will see differently is said by what each page is called, in any
// letters, also once it is taken away. A form that people still have before them
// cannot be thrown away first: what they write would go nowhere.
func TestWhatChangesIsCalledByItsName(t *testing.T) {
	p := startsUnder(t)
	p.isThere()
	nepali := "मेनु र मूल्य"
	_, at, _ := p.press("/pages/new", url.Values{"title": {nepali}, "menu": {"1"}})
	u, err := url.Parse(at)
	if err != nil {
		t.Fatal(err)
	}
	p.press("/forms/save", url.Values{"label": {"Order a cake"}, "notice": {"We read it and delete it after a month."}, "field_label": {"Which one"}, "field_kind": {"line"}})
	p.press("/change", url.Values{"page": {"contact"}, "do": {"about"}, "what": {"form"}, "value": {"order_a_cake"}})
	if _, _, said := p.reads("/review"); !strings.Contains(said, "A new page: “"+nepali+"”") {
		t.Errorf("a new page: %.600s", said)
	}
	_, page, _ := p.reads("/review")
	_, at, page = p.press("/publish", url.Values{"shown": {shownNow.FindStringSubmatch(page)[1]}, "what": {"card:email"}, "value0": {"hello@example.org"}})
	if at != "/online?kept=1" {
		t.Fatalf("the press leads to %s: %.1200s", at, wordsIn(page))
	}
	if said := p.ends(); !strings.Contains(said, "The changes are online") {
		t.Fatalf("it says %.900s", said)
	}

	p.press("/pages/bulk", url.Values{"confirm-remove": {"1"}, "page": {u.Query().Get("page")}})
	if _, _, said := p.reads("/review"); !strings.Contains(said, "“"+nepali+"” is taken away") {
		t.Errorf("a page taken away: %.600s", said)
	}
	p.press("/change", url.Values{"page": {"contact"}, "do": {"about"}, "what": {"form"}, "value": {""}})
	gone := func() string {
		_, _, page := p.press("/forms/save", url.Values{"do": {"gone"}, "form": {"order_a_cake"}})
		return wordsIn(page)
	}
	if said := gone(); !strings.Contains(said, "People still see it on the page “Contact”. Put the change online first") {
		t.Errorf("a form that people see: %.400s", said)
	}
	p.pressNow()
	p.ends()
	if said := gone(); !strings.Contains(said, "“Order a cake” is taken away.") {
		t.Errorf("a form that nobody sees any more: %.400s", said)
	}
}

// There is no line, or Cloudflare has trouble: people go on seeing what they
// saw, what was made is kept, and one press sends it.
func TestWithoutALineNothingIsLost(t *testing.T) {
	for name, c := range map[string]struct {
		breaks func(p *onePress)
		says   string
	}{
		"the line is gone": {func(p *onePress) { p.breaks(noLine) }, "line"},
		"Cloudflare does not answer": {func(p *onePress) {
			p.under(func(sky *pretend.Cloudflare) {
				sky.Meanwhile = func(*http.Request) int { return http.StatusServiceUnavailable }
			})
		}, "Cloudflare"},
	} {
		t.Run(name, func(t *testing.T) {
			p := startsUnder(t)
			p.isThere()
			p.writes("Open on Sunday too.")
			c.breaks(p)
			p.pressNow()
			said := p.ends()
			if !strings.Contains(said, "It did not work") || !strings.Contains(said, c.says) || !strings.Contains(said, "People still see the one from") {
				t.Errorf("it says %.700s", said)
			}
			t.Logf("it says: %.700s", said)
			if p.sky.Says("hill-bakery", "Open on Sunday too.") || !p.sky.Says("hill-bakery", "Plum cake") {
				t.Error("people see something else")
			}
			p.mended()
			p.under(func(sky *pretend.Cloudflare) { sky.Meanwhile = nil })
			_, page, _ := p.reads("/online")
			m := isSeen.FindStringSubmatch(page)
			if m == nil {
				t.Fatalf("there is nothing to press: %.600s", wordsIn(page))
			}
			p.press("/online/do", url.Values{"do": {"put"}, "seen": {m[1]}})
			if said := p.ends(); !strings.Contains(said, "The changes are online") || !p.sky.Says("hill-bakery", "Open on Sunday too.") {
				t.Errorf("pressed again: %.500s", said)
			}
		})
	}
}

// The computer stops in the middle of it, at every step there is. What was
// pressed for is online after the next start, or the screen says that it was
// not finished and has the button for it; the pages are whole either way.
func TestTheComputerStopsInTheMiddle(t *testing.T) {
	p := startsUnder(t)
	p.isThere()
	for i, step := range []string{"first", "assets-upload-session", "/scripts/hill-bakery ", "/deployments", "workers.dev"} {
		words := "Words number " + strings.TrimSpace(step) + "."
		p.writes(words)
		reached, free := make(chan struct{}), make(chan struct{})
		var once sync.Once
		p.breaks(func(r *http.Request) pretend.When {
			if step != "first" && !strings.Contains(r.URL.Host+r.URL.Path+" ", step) {
				return pretend.Never
			}
			once.Do(func() { close(reached) })
			<-free
			return pretend.Before
		})
		p.pressNow()
		select {
		case <-reached:
		case <-time.After(30 * time.Second):
			p.under(func(sky *pretend.Cloudflare) { t.Errorf("%s is never asked: %q", step, sky.Log) })
			close(free)
			p.mended()
			continue
		}
		p.falls(t)
		close(free)
		p.mended()
		p.oneDeskRun = insideStudio(t, p.dir)
		time.Sleep(time.Second) // longer than it waits after a start
		said := p.ends()
		if strings.Contains(said, "This was not finished") {
			_, page, _ := p.reads("/online")
			p.press("/online/do", url.Values{"do": {"put"}, "seen": {isSeen.FindStringSubmatch(page)[1]}})
			said = p.ends()
		}
		if !p.sky.Says("hill-bakery", words) {
			t.Errorf("%d, %s: people do not see it, and it says %.500s", i, step, said)
		}
		if _, _, now := p.reads("/online"); !strings.Contains(now, "People see what you see here.") {
			t.Errorf("%d, %s: it says %.500s", i, step, now)
		}
		if got := saysAll(t, p.store(), site.RefDraft); !strings.Contains(got, menuHours) || !strings.Contains(got, words) {
			t.Errorf("%d, %s: their own pages are not as they were", i, step)
		}
	}
}

// Two windows press at once: it goes once, both are told how it stands, and
// neither reads that something went wrong.
func TestTwoWindowsPressAtOnce(t *testing.T) {
	p := startsUnder(t)
	p.isThere()
	p.writes("Closed in August.")
	before := p.sent()
	_, page, _ := p.reads("/review")
	form := url.Values{"shown": {shownNow.FindStringSubmatch(page)[1]}}
	var both sync.WaitGroup
	said := make([]string, 2)
	for i := range said {
		both.Go(func() {
			_, at, page := p.press("/publish", form)
			said[i] = at + " " + wordsIn(page)
		})
	}
	both.Wait()
	for _, s := range said {
		if !strings.HasPrefix(s, "/online?kept=1") || strings.Contains(s, "did not") || strings.Contains(s, "went wrong") {
			t.Errorf("a window reads %.500s", s)
		}
	}
	if s := p.ends(); !p.sky.Says("hill-bakery", "Closed in August.") {
		t.Errorf("it is not there: %.400s", s)
	}
	if n := p.sent() - before; n != 1 {
		t.Errorf("it was sent %d times", n)
	}

	// One window changed something after the other opened the screen. What it
	// shows is not what would go, so it is shown again and nothing goes.
	p.writes("Closed in July.")
	_, page, _ = p.reads("/review")
	old := url.Values{"shown": {shownNow.FindStringSubmatch(page)[1]}}
	p.writes("Closed in July and August.")
	code, _, page := p.press("/publish", old)
	if words := wordsIn(page); code != http.StatusConflict || !strings.Contains(words, "something changed while this page was open") && !strings.Contains(words, "Something changed while this page was open") {
		t.Errorf("the older window reads %d %.400s", code, words)
	}
	if p.sky.Says("hill-bakery", "Closed in July") {
		t.Error("what nobody looked at went online")
	}
}

// What takes long is said, and can be stopped.
func TestWhatTakesLongIsSaid(t *testing.T) {
	o, sky, root, by := isOnline(t)
	was := slowAfter
	slowAfter = 0
	t.Cleanup(func() { slowAfter = was })
	free := make(chan struct{})
	sky.Meanwhile = func(*http.Request) int { <-free; return 0 }
	homeIs(t, root, "Second words")
	if _, err := o.published(by); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if n := isNow(t, o); n.Run == nil || !n.Run.Slow {
		t.Errorf("it waits, and says %+v", n.Run)
	}
	slowAfter = time.Hour
	if n := isNow(t, o); n.Run == nil || n.Run.Slow {
		t.Errorf("it has only begun, and says %+v", n.Run)
	}
	close(free)
	if run := over(t, o); run.Slow || run.Problem != "" {
		t.Errorf("at the end: %+v", run)
	}
}
