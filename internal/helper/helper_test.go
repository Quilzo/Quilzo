// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// office is one online Quilzo, answering over http.
type office struct {
	*Hub
	srv  *httptest.Server
	here atomic.Bool
	mu   sync.Mutex
	log  []string
}

func newOffice(t *testing.T) *office {
	t.Helper()
	o := &office{}
	o.here.Store(true)
	o.Hub = &Hub{Path: filepath.Join(t.TempDir(), "computers.json"), Here: o.here.Load, Site: func() string { return "Rose bakery" },
		PickUp: 3 * time.Second, Quiet: 1200 * time.Millisecond,
		Record: func(action string, c Computer, ok bool, d map[string]string) {
			o.mu.Lock()
			defer o.mu.Unlock()
			b, _ := json.Marshal(d)
			o.log = append(o.log, action+" "+c.Name+" "+string(b))
		}}
	o.srv = httptest.NewServer(o.Hub)
	t.Cleanup(o.srv.Close)
	return o
}

// join joins a new computer that does what do does, asking until the test is
// over or stop is called.
type joined struct {
	Pair
	line  *Line
	stop  context.CancelFunc
	ended chan error
}

func (o *office) join(t *testing.T, name string, may []string, do func(context.Context, Pair, Job) (any, error)) *joined {
	t.Helper()
	code, _, err := o.NewCode("rose")
	if err != nil {
		t.Fatal(err)
	}
	kept := Pairs{Path: filepath.Join(t.TempDir(), "helping.json")}
	p, err := kept.Join(t.Context(), o.srv.Client(), o.srv.URL, code, name, "rose", may)
	if err != nil {
		t.Fatal(err)
	}
	j := &joined{Pair: p, line: &Line{Pair: p, Client: &http.Client{}, Kept: kept, Do: do}}
	if do != nil {
		j.run(t)
	}
	return j
}

func (j *joined) run(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	j.stop, j.ended = stop, make(chan error, 1)
	go func() { j.ended <- j.line.Work(ctx) }()
	t.Cleanup(stop)
}

func echo(_ context.Context, p Pair, j Job) (any, error) {
	return map[string]string{"by": p.Host(), "said": string(j.In)}, nil
}

func (o *office) saw(t *testing.T, name string) {
	t.Helper()
	for range 100 {
		list, err := o.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.Name == name && c.Now {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never asked for work", name)
}

func TestAJobIsDoneByTheComputerThatMay(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	if err := o.Can(Commands); !errors.Is(err, ErrNone) {
		t.Fatalf("with none joined: %v", err)
	}
	o.join(t, "laptop", []string{Browser}, func(context.Context, Pair, Job) (any, error) { return "laptop", nil })
	o.join(t, "desk", []string{Commands, "everything"}, func(context.Context, Pair, Job) (any, error) { return "desk", nil })
	o.saw(t, "laptop")
	o.saw(t, "desk")
	for need, who := range map[string]string{Browser: "laptop", Commands: "desk"} {
		var got string
		if _, err := o.Do(t.Context(), Ask{Need: need, Kind: Act, Long: time.Minute}, "x", &got); err != nil || got != who {
			t.Errorf("%s was done by %q: %v", need, got, err)
		}
	}
	var not NotLet
	if err := o.Can(Models); !errors.As(err, &not) || !strings.Contains(err.Error(), "chosen on the computer") {
		t.Errorf("what neither may do: %v", err)
	}
	// What was sent is in no line of the log.
	if _, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute, Detail: map[string]string{"op": "shell_run"}}, "a private thing", nil); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(o.log, "\n")
	if strings.Contains(all, "private") || !strings.Contains(all, `computer.job desk {"kind":"act","op":"shell_run"`) {
		t.Errorf("the log says\n%s", all)
	}
}

func TestACodeWorksOnceAndNotForLong(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	now := time.Now()
	o.Now = func() time.Time { return now }
	code, ends, err := o.NewCode("rose")
	if err != nil || ends.Sub(now).Round(time.Second) != 10*time.Minute || len(code) != 14 {
		t.Fatalf("%q until %s: %v", code, ends, err)
	}
	if b, _ := os.ReadFile(o.Path); bytes.Contains(b, []byte(code)) || bytes.Contains(b, []byte(strings.ReplaceAll(code, "-", ""))) {
		t.Error("the code is kept as it is")
	}
	// Asked what it is for, as often as somebody likes and in any case.
	for _, c := range []string{code, strings.ToLower(code), strings.ReplaceAll(code, "-", " ")} {
		if got, err := Peek(t.Context(), http.DefaultClient, o.srv.URL, c); err != nil || got.Site != "Rose bakery" {
			t.Errorf("%q is for %+v: %v", c, got, err)
		}
	}
	kept := Pairs{Path: filepath.Join(t.TempDir(), "helping.json")}
	join := func(c string) error {
		_, err := kept.Join(t.Context(), http.DefaultClient, o.srv.URL, c, "laptop", "rose", nil)
		return err
	}
	if err := join("AAAA-BBBB-CCCC"); err == nil {
		t.Error("a guess joined a computer")
	}
	now = now.Add(11 * time.Minute)
	if err := join(code); err == nil {
		t.Error("a code of eleven minutes ago works")
	}
	if code, _, err = o.NewCode("rose"); err != nil {
		t.Fatal(err)
	}
	other, _, _ := o.NewCode("rose")
	if err := join(code); err == nil {
		t.Error("a code works after another was made in its place")
	}
	if err := join(other); err != nil {
		t.Fatal(err)
	}
	// Somebody who saw it being typed comes second.
	if err := join(other); err == nil {
		t.Error("a code works twice")
	}
	if list, _ := o.List(); len(list) != 1 {
		t.Errorf("%d computers are joined", len(list))
	}
	if b, _ := os.ReadFile(o.Path); bytes.Contains(b, []byte("hash")) {
		t.Error("the used code is still kept")
	}
}

// signed is a request as a computer makes it, for a test to change.
func signed(t *testing.T, l *Line, path string, body any) (*http.Request, []byte) {
	t.Helper()
	var got *http.Request
	var sent []byte
	c := l.Client
	l.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		got = r
		sent, _ = io.ReadAll(r.Body)
		return nil, errors.New("not sent")
	})}
	_ = l.post(t.Context(), path, body, nil)
	l.Client = c
	return got, sent
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func send(t *testing.T, r *http.Request, body []byte) (int, refusal) {
	t.Helper()
	r = r.Clone(t.Context())
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var no refusal
	_ = json.NewDecoder(resp.Body).Decode(&no)
	return resp.StatusCode, no
}

func TestOnlyTheKeyOfThePairIsAnswered(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.here.Store(false)
	j := o.join(t, "laptop", nil, nil)
	time.Sleep(1100 * time.Millisecond) // past the second the office began in
	mine, body := signed(t, j.line, NextPath, asking{})
	if code, no := send(t, mine, body); code != http.StatusOK {
		t.Fatalf("the pair's own request is answered %d %+v", code, no)
	}
	// Taken down on its way and sent again.
	if code, _ := send(t, mine, body); code != http.StatusUnauthorized {
		t.Errorf("sent twice, it is answered %d", code)
	}
	fresh := func(path string, change func(r *http.Request, body []byte) []byte) int {
		r, b := signed(t, j.line, path, asking{})
		code, _ := send(t, r, change(r, b))
		return code
	}
	for what, change := range map[string]func(*http.Request, []byte) []byte{
		"another body": func(_ *http.Request, _ []byte) []byte { return []byte(`{"last":5}`) },
		"another address": func(r *http.Request, b []byte) []byte {
			r.URL.Path = LeavePath
			return b
		},
		"no signature": func(r *http.Request, b []byte) []byte {
			r.Header.Del("Signature")
			r.Header.Del("Signature-Input")
			return b
		},
		"less signed than was": func(r *http.Request, b []byte) []byte {
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), ` "content-digest"`, "", 1))
			return b
		},
		"another word": func(r *http.Request, b []byte) []byte { r.Header.Set(onceHeader, strings.Repeat("a", 32)); return b },
	} {
		if code := fresh(NextPath, change); code != http.StatusUnauthorized {
			t.Errorf("%s: %d", what, code)
		}
	}
	// A key made by somebody else, under this one's name and its own.
	_, theirs, _ := ed25519.GenerateKey(nil)
	thief := &Line{Pair: Pair{Address: o.srv.URL, Key: theirs}, Client: http.DefaultClient}
	if err := thief.post(t.Context(), NextPath, asking{}, new(given)); !errors.Is(err, ErrGone) {
		t.Errorf("a key nobody joined: %v", err)
	}
	r, b := signed(t, thief, NextPath, asking{})
	r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), thief.Pair.ID(), j.ID(), 1))
	if code, _ := send(t, r, b); code != http.StatusUnauthorized {
		t.Errorf("another key under this name: %d", code)
	}
	// A signature from before the office was started again: what that office
	// remembered is gone, so it is not taken, whatever it was used for.
	old, body := signed(t, j.line, NextPath, asking{})
	again := &Hub{Path: o.Path}
	srv := httptest.NewServer(again)
	defer srv.Close()
	time.Sleep(1100 * time.Millisecond)
	_, _ = again.List()
	old.URL.Host = strings.TrimPrefix(srv.URL, "http://")
	if code, _ := send(t, old, body); code != http.StatusUnauthorized {
		t.Errorf("from before the office started: %d", code)
	}
	// The computer itself gets through, by signing again.
	j.line.Pair.Address = srv.URL
	if err := j.line.post(t.Context(), NextPath, asking{}, new(given)); err != nil {
		t.Errorf("the computer after the office was started again: %v", err)
	}
}

func TestAClockThatIsWrongIsPutRight(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.Now = func() time.Time { return time.Now().Add(-3 * time.Hour) }
	j := o.join(t, "laptop", []string{Commands}, echo)
	o.saw(t, "laptop")
	var got map[string]string
	if _, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, 7, &got); err != nil || got["said"] != "7" {
		t.Errorf("%v %v (off by %s)", got, err, j.line.skew)
	}
}

// evil is an office that gives whatever it likes.
func evil(t *testing.T, give func(n int) given) *httptest.Server {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != NextPath {
			reply(w, http.StatusOK, struct{}{})
			return
		}
		i := int(n.Add(1))
		if i > 8 {
			reply(w, http.StatusGone, refusal{Error: "over", Gone: true})
			return
		}
		reply(w, http.StatusOK, give(i))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAComputerDoesNoJobTwiceAndNoneThatIsLate(t *testing.T) {
	t.Parallel()
	now := time.Now()
	job := func(n int64, by time.Duration) Job { return Job{N: n, By: now.Add(by), Long: 5, Kind: Act} }
	srv := evil(t, func(i int) given {
		g := given{Now: now}
		switch i {
		case 1:
			g.Jobs = []Job{job(10, time.Minute), job(10, time.Minute)}
		case 2:
			g.Jobs = []Job{job(10, time.Minute), job(9, time.Minute), job(-1, time.Minute)}
		case 3:
			g.Jobs = []Job{job(11, -time.Second), job(12, 0)}
		case 4:
			g.Jobs = []Job{job(13, time.Minute)}
			g.Now = time.Time{}
		case 5:
			g.Jobs = []Job{job(14, time.Minute)}
		}
		return g
	})
	_, key, _ := ed25519.GenerateKey(nil)
	p := Pair{Address: srv.URL, Key: key}
	kept := Pairs{Path: filepath.Join(t.TempDir(), "helping.json")}
	if err := kept.put(p); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var did []int64
	work := func() error {
		l := &Line{Pair: p, Client: http.DefaultClient, Kept: kept, Do: func(_ context.Context, _ Pair, j Job) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			did = append(did, j.N)
			return nil, nil
		}}
		return l.Work(t.Context())
	}
	if err := work(); !errors.Is(err, ErrGone) {
		t.Fatalf("the line ended with %v", err)
	}
	if len(did) != 2 || did[0]+did[1] != 24 {
		t.Errorf("it did %v, and 10 and 14 were to be done, once each", did)
	}
	// And not after it was started again either: the number is kept.
	if all, _ := kept.All(); len(all) != 1 || all[0].Last != 14 {
		t.Errorf("it kept %+v", all)
	}
	if err := kept.Change(p.ID(), func(p *Pair) { p.Last = 20 }); err != nil {
		t.Fatal(err)
	}
	did = nil
	if err := work(); len(did) != 0 {
		t.Errorf("after 20 it did %v: %v", did, err)
	}
}

func TestAnAnswerIsTakenOnceAndOnlyFromWhoWasAsked(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	started, let := make(chan int64, 1), make(chan struct{})
	slow := o.join(t, "laptop", []string{Commands}, func(_ context.Context, _ Pair, j Job) (any, error) {
		started <- j.N
		<-let
		return "the first", nil
	})
	other := o.join(t, "desk", []string{Browser}, nil)
	o.saw(t, "laptop")
	got, failed := "", error(nil)
	over := make(chan struct{})
	go func() {
		defer close(over)
		_, failed = o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, &got)
	}()
	n := <-started
	// Another computer answers for it, and is not heard.
	if err := other.line.post(t.Context(), AnswerPath, answer{N: n, Out: json.RawMessage(`"from the desk"`)}, new(struct{})); err != nil {
		t.Fatal(err)
	}
	close(let)
	<-over
	if got != "the first" || failed != nil {
		t.Fatalf("it came to %q: %v", got, failed)
	}
	// And again, by the one that was asked, for a job that is over.
	if err := slow.line.post(t.Context(), AnswerPath, answer{N: n, Out: json.RawMessage(`"a second"`)}, new(struct{})); err != nil {
		t.Fatal(err)
	}
	if got != "the first" {
		t.Errorf("a second answer was taken: %q", got)
	}
}

func TestTakingAComputerAwayEndsItAtOnce(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	started, ended := make(chan struct{}), make(chan struct{})
	j := o.join(t, "laptop", []string{Commands}, func(ctx context.Context, _ Pair, _ Job) (any, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	})
	o.saw(t, "laptop")
	over := make(chan error, 1)
	go func() {
		_, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, nil)
		over <- err
	}()
	<-started
	if _, err := o.Remove(j.ID()); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]<-chan struct{}{"what it was doing": ended} {
		select {
		case <-c:
		case <-time.After(3 * time.Second):
			t.Errorf("%s went on", what)
		}
	}
	if err := <-over; err == nil || !strings.Contains(err.Error(), "taken away") {
		t.Errorf("the job ended with %v", err)
	}
	if err := <-j.ended; !errors.Is(err, ErrGone) {
		t.Errorf("the line ended with %v", err)
	}
	if err := j.line.post(t.Context(), NextPath, asking{}, new(given)); !errors.Is(err, ErrGone) {
		t.Errorf("its key is answered: %v", err)
	}
	if err := o.Can(Commands); !errors.Is(err, ErrNone) {
		t.Errorf("after it: %v", err)
	}
}

func TestAComputerThatLeavesIsForgottenAtBothEnds(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	j := o.join(t, "laptop", nil, nil)
	if err := j.line.Kept.Leave(t.Context(), http.DefaultClient, j.Pair); err != nil {
		t.Fatal(err)
	}
	list, _ := o.List()
	if all, _ := j.line.Kept.All(); len(list) != 0 || len(all) != 0 {
		t.Errorf("the office has %v and the computer %v", list, all)
	}
}

func TestAComputerThatGoesToSleepInTheMiddle(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	started := make(chan struct{})
	stopped := make(chan struct{})
	j := o.join(t, "laptop", []string{Commands}, func(ctx context.Context, _ Pair, _ Job) (any, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	// Asleep, nothing it sends arrives and nothing sent to it does.
	var asleep atomic.Bool
	base := http.DefaultTransport
	j.stop()
	<-j.ended
	j.line.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if asleep.Load() {
			return nil, errors.New("asleep")
		}
		ctx, cancel := context.WithCancel(r.Context())
		go func() {
			for !asleep.Load() && ctx.Err() == nil {
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		return base.RoundTrip(r.WithContext(ctx))
	})}
	j.run(t)
	o.saw(t, "laptop")
	over := make(chan error, 1)
	go func() {
		_, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, nil)
		over <- err
	}()
	<-started
	asleep.Store(true)
	var gone NoAnswer
	if err := <-over; !errors.As(err, &gone) || !gone.Begun || !strings.Contains(err.Error(), "may have been done") {
		t.Errorf("the job ended with %v", err)
	}
	// Awake again, it is told that nobody waits for that any more.
	asleep.Store(false)
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Error("it went on with a job nobody waits for")
	}
}

func TestAJobNeverTakenSaysTheComputerIsOff(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.join(t, "laptop", []string{Commands}, nil)
	var gone NoAnswer
	if _, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, nil); !errors.As(err, &gone) || gone.Begun {
		t.Errorf("%v", err)
	}
	// And is not offered what it does until it is heard from.
	if err := o.Can(Commands); !errors.As(err, &gone) {
		t.Errorf("after that: %v", err)
	}
}

// The office rests when nobody is there, so a computer is not kept waiting on
// the line then: it is told when to come back. What is asked meanwhile waits.
func TestAComputerRestsWhileNobodyIsThere(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.here.Store(false)
	j := o.join(t, "laptop", []string{Commands}, nil)
	var got given
	began := time.Now()
	if err := j.line.post(t.Context(), NextPath, asking{May: j.May}, &got); err != nil || got.Wait != 120 || time.Since(began) > 3*time.Second {
		t.Fatalf("it was told %+v after %s: %v", got, time.Since(began), err)
	}
	if a := (24 * time.Hour / Rest); a != 720 {
		t.Errorf("a resting computer asks %d times a day, and the numbers in helper.go say 720", a)
	}
	// Somebody comes: the line is held, and a job is on it at once.
	o.here.Store(true)
	did := make(chan given, 1)
	go func() {
		var got given
		_ = j.line.post(context.Background(), NextPath, asking{May: j.May}, &got)
		did <- got
	}()
	time.Sleep(100 * time.Millisecond)
	select {
	case g := <-did:
		t.Fatalf("the line was not held: %+v", g)
	default:
	}
	go func() {
		_, _ = o.Do(context.Background(), Ask{Need: Commands, Kind: Act, Long: time.Second}, "now", nil)
	}()
	select {
	case g := <-did:
		if len(g.Jobs) != 1 || string(g.Jobs[0].In) != `"now"` {
			t.Errorf("it got %+v", g)
		}
	case <-time.After(3 * time.Second):
		t.Error("the job did not reach it")
	}
}

// One that was on its way when the connection broke is given again, and one
// that was begun is not.
func TestAJobLostOnTheWayIsGivenAgain(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	j := o.join(t, "laptop", []string{Commands}, nil)
	over := make(chan error, 1)
	go func() {
		_, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, nil)
		over <- err
	}()
	ask := func(a asking) given {
		a.May = j.May
		var got given
		if err := j.line.post(t.Context(), NextPath, a, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := ask(asking{})
	if len(first.Jobs) != 1 {
		t.Fatalf("%+v", first)
	}
	n := first.Jobs[0].N
	if again := ask(asking{Last: n - 1}); len(again.Jobs) != 1 || again.Jobs[0].N != n {
		t.Errorf("never received, it was not given again: %+v", again)
	}
	go func() { _ = j.line.post(context.Background(), NextPath, asking{Last: n, May: j.May}, new(given)) }()
	if err := <-over; err == nil || !strings.Contains(err.Error(), "started again") {
		t.Errorf("begun and lost, it ended with %v", err)
	}
}

func TestPagesAreShownOnlyToTheComputerDrawingThem(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	a := o.join(t, "laptop", []string{Browser}, nil)
	b := o.join(t, "desk", nil, nil)
	n, on, end, err := o.Open(Browser, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = io.WriteString(w, r.Method+" "+r.URL.String())
	}))
	if err != nil || on != a.ID() {
		t.Fatalf("%s: %v", on, err)
	}
	ask := func(l *Line, method, at string) (int, string) {
		w := httptest.NewRecorder()
		l.Site(n).ServeHTTP(w, httptest.NewRequest(method, at, nil))
		return w.Code, w.Body.String()
	}
	if code, body := ask(a.line, "GET", "/about?x=1"); code != 200 || body != "GET /about?x=1" {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := ask(a.line, "POST", "/form/contact"); code != http.StatusForbidden {
		t.Errorf("a page being drawn sent something: %d", code)
	}
	if code, body := ask(b.line, "GET", "/about"); code == 200 {
		t.Errorf("the other computer read %s", body)
	}
	end()
	if code, _ := ask(a.line, "GET", "/about"); code == 200 {
		t.Error("it is answered after the drawing was over")
	}
}

func TestAComputerThatLiesIsBounded(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	var say atomic.Value
	say.Store(answer{})
	j := o.join(t, "laptop\x1b[2J\n"+strings.Repeat("x", 500), []string{Commands}, nil)
	if list, _ := o.List(); strings.ContainsAny(list[0].Name, "\x1b\n") || len([]rune(list[0].Name)) > MaxName+1 {
		t.Errorf("its name is %q", list[0].Name)
	}
	do := func(a answer) error {
		go func() {
			var got given
			if err := j.line.post(context.Background(), NextPath, asking{May: j.May}, &got); err == nil && len(got.Jobs) > 0 {
				a.N = got.Jobs[0].N
				_ = j.line.post(context.Background(), AnswerPath, a, new(struct{}))
			}
		}()
		var out struct{ Text string }
		_, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, &out)
		return err
	}
	if err := do(answer{Err: strings.Repeat("no ", 1<<18)}); err == nil || len(err.Error()) > 4100 {
		t.Errorf("an endless refusal is %d long", len(err.Error()))
	}
	if err := do(answer{Out: json.RawMessage(`[1,2]`)}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("another shape: %v", err)
	}
	big := bytes.Repeat([]byte("a"), MaxBody+1)
	if err := j.line.post(t.Context(), AnswerPath, answer{Err: string(big)}, new(struct{})); err == nil {
		t.Error("an answer of more than it may be was read")
	}
}

func TestAnAddressIsHTTPS(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"office.example.com": "https://office.example.com", " https://Office.Example.com/people?x=1 ": "https://office.example.com",
		"http://127.0.0.1:8080": "http://127.0.0.1:8080", "http://localhost:8080/": "http://localhost:8080",
		"http://office.example.com": "", "http://192.168.1.4": "", "ftp://x.example": "", "https://rose:pass@x.example": "", "": "",
	} {
		if got, err := Address(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q is %q: %v", in, got, err)
		}
	}
}

func TestWhatIsTickedHoldsAtOnce(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	var lets atomic.Bool
	j := o.join(t, "laptop", []string{Commands}, func(_ context.Context, p Pair, _ Job) (any, error) {
		lets.Store(p.Lets(Commands))
		return nil, nil
	})
	o.saw(t, "laptop")
	if err := j.line.Kept.Change(j.ID(), func(p *Pair) { p.May = nil }); err != nil {
		t.Fatal(err)
	}
	// The office was told nothing yet, and asks.
	if _, err := o.Do(t.Context(), Ask{Need: Commands, Kind: Act, Long: time.Minute}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if lets.Load() {
		t.Error("the job was done by what was ticked before")
	}
	var f pairsFile
	b, _ := atomicfile.Read(j.line.Kept.Path)
	if err := json.Unmarshal(b, &f); err != nil || len(f.Helping) != 1 {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(j.line.Kept.Path); fi.Mode().Perm() != 0o600 {
		t.Errorf("the key is kept with %v", fi.Mode())
	}
}
