// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/winkeep"
)

const (
	acct2  = "bbbbccccddddeeeeffff000011112222"
	pasted = "cfut_Abcdefghijklmnopqrstuvwxyz0123456789-_AB"
	quilzo = "quilzo-client"
)

// bank is Cloudflare as somebody who signs in there meets it: it gives a new
// key for renewing each time, and takes the one before back.
type bank struct {
	t  *testing.T
	mu sync.Mutex

	accounts []Account
	tokens   map[string]bool // pasted ones it takes
	access   map[string]bool // those it gave
	refresh  string          // the one that renews
	before   string          // and the one before it
	client   string
	lasts    any

	challenge, back string // of the page that was opened

	n                       int
	trades, renewals, asked int
	revoked                 []string
	secrets                 []string // all it ever gave
	kind                    bool     // whether the key before renews once more
	lost                    int      // how many answers of the token address are lost
	down                    bool
	hook                    func(r *http.Request)
	instead                 func(r *http.Request) *http.Response
	echo                    bool // says the key in its refusal
	codes                   map[string]bool
}

func (b *bank) RoundTrip(r *http.Request) (*http.Response, error) {
	if b.hook != nil {
		b.hook(r)
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.down {
		return nil, errors.New("no route to host")
	}
	if r.URL.Scheme != "https" || r.Header.Get("User-Agent") != "quilzo" {
		b.t.Errorf("asked %s as %q", r.URL, r.Header.Get("User-Agent"))
	}
	if b.instead != nil {
		if resp := b.instead(r); resp != nil {
			return resp, nil
		}
	}
	w := httptest.NewRecorder()
	switch r.URL.Host + r.URL.Path {
	case "dash.cloudflare.com/oauth2/token":
		b.token(w, r)
		if b.lost > 0 {
			b.lost--
			return nil, errors.New("connection reset")
		}
	case "dash.cloudflare.com/oauth2/revoke":
		b.form(r)
		b.revoked = append(b.revoked, r.PostForm.Get("token"))
		b.refresh, b.before = "", ""
	case "api.cloudflare.com/client/v4/accounts":
		b.asked++
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !b.access[key] && !b.tokens[key] {
			said := "Invalid API Token"
			if b.echo {
				said += " " + key
			}
			w.WriteHeader(401)
			fmt.Fprintf(w, `{"success":false,"errors":[{"code":1000,"message":%q}]}`, said)
			break
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": b.accounts})
	default:
		b.t.Errorf("%s is no address of Cloudflare's", r.URL)
	}
	return w.Result(), nil
}

func (b *bank) form(r *http.Request) {
	if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" ||
		r.PostForm.Get("client_id") != quilzo || r.PostForm.Has("client_secret") {
		b.t.Errorf("%s was sent %v", r.URL, r.PostForm)
	}
}

func (b *bank) token(w http.ResponseWriter, r *http.Request) {
	b.form(r)
	no := func() {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"it is spent"}`)
	}
	switch f := r.PostForm; f.Get("grant_type") {
	case "authorization_code":
		b.trades++
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		code := f.Get("code")
		if b.codes[code] || base64.RawURLEncoding.EncodeToString(sum[:]) != b.challenge || f.Get("redirect_uri") != b.back {
			no()
			return
		}
		b.codes[code] = true
	case "refresh_token":
		b.renewals++
		got := f.Get("refresh_token")
		if got == "" || got != b.refresh && !(b.kind && got == b.before) {
			no()
			return
		}
	default:
		b.t.Errorf("asked for %v", f)
	}
	b.n++
	b.before, b.refresh = b.refresh, fmt.Sprintf("refresh-key-%d", b.n)
	key := fmt.Sprintf("access-key-%d", b.n)
	b.access = map[string]bool{key: true}
	b.secrets = append(b.secrets, key, b.refresh)
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": key, "refresh_token": b.refresh, "token_type": "bearer",
		"expires_in": b.lasts, "scope": SignInScopes})
}

func (b *bank) counts() (trades, renewals, asked int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.trades, b.renewals, b.asked
}

// hand is a clock that is set by hand.
type hand struct {
	mu sync.Mutex
	t  time.Time
}

func (h *hand) now() time.Time     { h.mu.Lock(); defer h.mu.Unlock(); return h.t }
func (h *hand) on(d time.Duration) { h.mu.Lock(); defer h.mu.Unlock(); h.t = h.t.Add(d) }

func newBank(t *testing.T) (*bank, *Keeper, *hand) {
	t.Helper()
	quick(t)
	was := ClientID
	ClientID = quilzo
	t.Cleanup(func() { ClientID = was })
	b := &bank{t: t, accounts: []Account{{acct, "Asha's shop"}}, tokens: map[string]bool{pasted: true},
		access: map[string]bool{}, codes: map[string]bool{}, lasts: 3600}
	clock := &hand{t: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
	return b, b.keeper(filepath.Join(t.TempDir(), "state", "cloudflare"), clock), clock
}

// keeper is a Quilzo on this computer that has its connection in file.
func (b *bank) keeper(file string, clock *hand) *Keeper {
	k := OpenKeeper(file, winkeep.New(filepath.Dir(file)))
	k.HTTP = &http.Client{Transport: b}
	k.clock = clock.now
	k.returns = nil
	for range 3 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			b.t.Fatal(err)
		}
		defer l.Close()
		k.returns = append(k.returns, "http://"+l.Addr().String()+returnPath)
	}
	return k
}

// open is the person's browser opening the address, and gives where to go back
// to and with which mark.
func (b *bank) open(s *SignIn) (back, state string) {
	b.t.Helper()
	u, err := url.Parse(s.Address)
	if err != nil {
		b.t.Fatal(err)
	}
	q := u.Query()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.challenge, b.back = q.Get("code_challenge"), q.Get("redirect_uri")
	return b.back, q.Get("state")
}

// yes is the person pressing yes there. It gives the page they end on.
func (b *bank) yes(s *SignIn) string {
	back, state := b.open(s)
	_, body := b.visit(back + "?" + url.Values{"code": {"the-code-" + state[:5]}, "state": {state}, "scope": {SignInScopes}}.Encode())
	return body
}

func (b *bank) visit(address string) (*http.Response, string) {
	b.t.Helper()
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 20 * time.Second}
	resp, err := c.Get(address)
	if err != nil {
		b.t.Fatalf("the browser: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func begin(t *testing.T, k *Keeper) *SignIn {
	t.Helper()
	s, err := k.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Cancel)
	return s
}

// connected signs in from beginning to end.
func (b *bank) connected(k *Keeper) Connection {
	b.t.Helper()
	s := begin(b.t, k)
	page := b.yes(s)
	c, err := s.Wait(b.t.Context())
	if err != nil || !strings.Contains(page, "Connected. You can close this page and go back to Quilzo.") {
		b.t.Fatalf("%v, and the page says %s", err, page)
	}
	return c
}

// isFree fails unless somebody else can listen there now.
func isFree(t *testing.T, back string) {
	t.Helper()
	l, err := net.Listen("tcp4", hostOf(back))
	if err != nil {
		t.Fatalf("the port is still taken: %v", err)
	}
	l.Close()
}

func TestSomebodyConnectsOnce(t *testing.T) {
	b, k, clock := newBank(t)
	if _, ok := k.Now(); ok {
		t.Fatal("connected before anybody did")
	}
	if _, _, err := k.Client(t.Context()); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	s := begin(t, k)
	u, _ := url.Parse(s.Address)
	q := u.Query()
	if !strings.HasPrefix(s.Address, "https://dash.cloudflare.com/oauth2/auth?") || strings.Contains(s.Address, "+") ||
		q.Get("scope") != "workers-scripts.admin workers-routes.write account-settings.read zone.read offline_access" || q.Get("client_id") != quilzo ||
		q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || len(q.Get("state")) != 43 ||
		q.Get("redirect_uri") != k.returns[0] || strings.Contains(s.Address, s.verifier) {
		t.Fatal(s.Address)
	}
	back, state := b.open(s)
	resp, body := b.visit(back + "?code=the-code&state=" + state)
	h := resp.Header
	if resp.StatusCode != 200 || !strings.Contains(body, "<p>Connected. You can close this page and go back to Quilzo.</p>") ||
		strings.Contains(body, "the-code") || strings.Contains(body, state) || h.Get("Cache-Control") != "no-store" ||
		h.Get("Referrer-Policy") != "no-referrer" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'; style-src 'sha256-") {
		t.Fatal(resp, body)
	}
	c, err := s.Wait(t.Context())
	want := Connection{Account: acct, Name: "Asha's shop", How: BySignIn, Since: clock.now()}
	if err != nil || c != want {
		t.Fatal(c, err)
	}
	isFree(t, back)
	// It is there for the next Quilzo too, and nothing in the file tells it.
	for _, k := range []*Keeper{k, b.keeper(k.file, clock)} {
		if c, ok := k.Now(); !ok || c != want {
			t.Fatal(c, ok)
		}
		cf, c, err := k.Client(t.Context())
		if err != nil || c != want {
			t.Fatal(c, err)
		}
		if got, err := cf.Accounts(t.Context()); err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
	}
	kept, err := os.ReadFile(k.file)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range append(b.secrets, acct, "Asha") {
		if strings.Contains(string(kept), s) {
			t.Errorf("the file shows %q", s)
		}
	}
	if fi, _ := os.Stat(k.file); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Error(fi.Mode())
	}
	if trades, renewals, _ := b.counts(); trades != 1 || renewals != 0 {
		t.Error(trades, renewals)
	}
}

func TestNoIsNo(t *testing.T) {
	b, k, _ := newBank(t)
	for why, want := range map[string]string{"access_denied": ErrRefused.Error(), "server_error": "Cloudflare could not connect you just now. Try again in a few minutes"} {
		s := begin(t, k)
		back, state := b.open(s)
		if resp, _ := b.visit(back + "?error=" + why); resp.StatusCode != 404 {
			t.Error("a no from nobody was taken")
		}
		_, body := b.visit(back + "?error=" + why + "&error_description=%3Cb%3Ehello&state=" + state)
		_, err := s.Wait(t.Context())
		if err == nil || err.Error() != want || !strings.Contains(body, "Not connected.") || strings.Contains(body, "hello") {
			t.Error(why, err, body)
		}
		isFree(t, back)
	}
	if trades, _, _ := b.counts(); trades != 0 {
		t.Error("Cloudflare was asked for keys")
	}
}

func TestOnlyTheRightAnswerCounts(t *testing.T) {
	b, k, _ := newBank(t)
	s := begin(t, k)
	back, state := b.open(s)
	host := hostOf(back)
	wrong := mark()
	for _, ask := range []string{
		"GET /connected?code=x HTTP/1.1\r\nHost: " + host,
		"GET /connected?code=x&state= HTTP/1.1\r\nHost: " + host,
		"GET /connected?code=x&state=" + wrong + " HTTP/1.1\r\nHost: " + host,
		"GET /connected?code=x&state=" + state[:42] + " HTTP/1.1\r\nHost: " + host,
		"GET /connected?code=x&state=" + state + "&state=" + wrong + " HTTP/1.1\r\nHost: " + host,
		"GET /connected?code=x;&state=" + state + " HTTP/1.1\r\nHost: " + host,
		"GET /connected/?code=x&state=" + state + " HTTP/1.1\r\nHost: " + host,
		"GET /%63onnected?code=x&state=" + state + " HTTP/1.1\r\nHost: " + host,
		"GET /?code=x&state=" + state + " HTTP/1.1\r\nHost: " + host,
		"HEAD /connected?code=x&state=" + state + " HTTP/1.1\r\nHost: " + host,
		"POST /connected?code=x&state=" + state + " HTTP/1.1\r\nContent-Length: 0\r\nHost: " + host,
		"GET /connected?code=x&state=" + state + " HTTP/1.1\r\nHost: evil.example",
		"GET /connected?code=x&state=" + state + " HTTP/1.1\r\nHost: localhost:" + host[strings.Index(host, ":")+1:],
		"GET http://" + host + "/connected?code=x&state=" + state + " HTTP/1.1\r\nHost: " + host,
	} {
		c, err := net.Dial("tcp4", host)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(c, ask+"\r\nConnection: close\r\n\r\n")
		said, _ := io.ReadAll(c)
		c.Close()
		if line, _, _ := strings.Cut(string(said), "\r\n"); line != "HTTP/1.1 404 Not Found" || strings.Contains(string(said), state[:42]) {
			t.Errorf("%s\n%s", ask, said)
		}
	}
	select {
	case <-s.done:
		t.Fatal("a wrong answer ended it")
	default:
	}
	if trades, _, _ := b.counts(); trades != 0 {
		t.Fatal("a wrong answer was taken to Cloudflare")
	}
	b.yes(s)
	if _, err := s.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyOneAnswerCounts(t *testing.T) {
	b, k, _ := newBank(t)
	s := begin(t, k)
	back, state := b.open(s)
	// One that was let in before the right answer came.
	early, err := net.Dial("tcp4", hostOf(back))
	if err != nil {
		t.Fatal(err)
	}
	defer early.Close()
	fmt.Fprintf(early, "GET /connected?code=another&state=%s HTTP/1.1\r\nHost: %s\r\n", state, hostOf(back))
	time.Sleep(20 * time.Millisecond)
	at, on := make(chan bool), make(chan bool)
	var once sync.Once
	b.hook = func(*http.Request) { once.Do(func() { at <- true; <-on }) }
	page := make(chan string)
	go func() { page <- b.yes(s) }()
	<-at
	fmt.Fprint(early, "\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(early), nil)
	if err != nil || resp.StatusCode != 404 {
		t.Error(resp, err)
	}
	if c, err := net.Dial("tcp4", hostOf(back)); err == nil {
		c.Close()
		t.Error("it still listens after the answer")
	}
	on <- true
	if p := <-page; !strings.Contains(p, "Connected.") {
		t.Error(p)
	}
	if _, err := s.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if trades, _, _ := b.counts(); trades != 1 {
		t.Error(trades)
	}
}

func TestNobodyAnswers(t *testing.T) {
	_, k, clock := newBank(t)
	if k.most != 5*time.Minute {
		t.Fatal(k.most)
	}
	k.most = 300 * time.Millisecond
	s := begin(t, k)
	if _, err := s.Wait(t.Context()); err != ErrLate {
		t.Fatal(err)
	}
	isFree(t, s.back)
	// The computer slept: only the clock on the wall went on.
	k.most = time.Minute
	s = begin(t, k)
	clock.on(2 * time.Minute)
	start := time.Now()
	if _, err := s.Wait(t.Context()); err != ErrLate || time.Since(start) > 10*time.Second {
		t.Fatal(err, time.Since(start))
	}
	isFree(t, s.back)
}

func TestOtherProgramsOnThePorts(t *testing.T) {
	b, k, _ := newBank(t)
	var held []net.Listener
	take := func(back string) {
		l, err := net.Listen("tcp4", hostOf(back))
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, l)
	}
	take(k.returns[0])
	s := begin(t, k)
	if back, _ := b.open(s); back != k.returns[1] {
		t.Fatal(back)
	}
	b.yes(s)
	if _, err := s.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	take(k.returns[1])
	take(k.returns[2])
	if _, err := k.Start(t.Context()); !errors.Is(err, ErrPorts) || err.Error() != ErrPorts.Error() {
		t.Fatal(err)
	}
	for _, l := range held {
		l.Close()
	}
	begin(t, k)
}

func TestStoppingFreesThePort(t *testing.T) {
	b, k, _ := newBank(t)
	s := begin(t, k)
	s.Cancel()
	isFree(t, s.back)
	if _, err := s.Wait(t.Context()); err != ErrStopped {
		t.Fatal(err)
	}
	s.Cancel()

	s = begin(t, k)
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if _, err := s.Wait(ctx); !errors.Is(err, ErrStopped) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	isFree(t, s.back)

	// The second takes the place, and the port, of the first.
	first := begin(t, k)
	second := begin(t, k)
	if _, err := first.Wait(t.Context()); err != ErrStopped || second.back != first.back || second.state == first.state {
		t.Fatal(err)
	}
	b.yes(second)
	if _, err := second.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := k.Disconnect(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Stopped while Cloudflare is asked: nothing is kept.
	s = begin(t, k)
	at := make(chan bool)
	b.hook = func(r *http.Request) { at <- true; <-r.Context().Done() }
	page := make(chan string)
	go func() { page <- b.yes(s) }()
	<-at
	s.Cancel()
	if _, err := s.Wait(t.Context()); err != ErrStopped {
		t.Fatal(err)
	}
	if p := <-page; !strings.Contains(p, "Not connected.") {
		t.Error(p)
	}
	b.hook = nil
	if _, ok := k.Now(); ok {
		t.Fatal("it was kept all the same")
	}
}

func TestSeveralAccountsAreChosenFrom(t *testing.T) {
	b, k, clock := newBank(t)
	b.accounts = append(b.accounts, Account{acct2, " Work\n\u202e"})
	s := begin(t, k)
	if p := b.yes(s); !strings.Contains(p, "choose your account") {
		t.Error(p)
	}
	_, err := s.Wait(t.Context())
	several := (*Several)(nil)
	if !errors.As(err, &several) || len(several.Accounts) != 2 || several.Accounts[1] != (Account{acct2, "Work"}) {
		t.Fatal(err)
	}
	if _, ok := k.Now(); ok {
		t.Fatal("connected before one was chosen")
	}
	if _, err := k.Choose(t.Context(), appID); err == nil {
		t.Fatal("chose one that is not there")
	}
	clock.on(2 * time.Hour)
	if c, err := k.Choose(t.Context(), acct2); err != nil || c.Account != acct2 || c.Name != "Work" || c.How != BySignIn {
		t.Fatal(c, err)
	}
	if _, c, err := k.Client(t.Context()); err != nil || c.Account != acct2 {
		t.Fatal(c, err)
	}
	if _, err := k.Choose(t.Context(), acct); err == nil {
		t.Fatal("chose twice")
	}
	// The same with a token, and what was there stays until one is chosen.
	if _, err := k.UseToken(t.Context(), pasted); !errors.As(err, &several) {
		t.Fatal(err)
	}
	if c, _ := k.Now(); c.How != BySignIn {
		t.Fatal(c)
	}
	if c, err := k.Choose(t.Context(), acct); err != nil || c.How != ByToken {
		t.Fatal(c, err)
	}
	b.accounts = nil
	s = begin(t, k)
	b.yes(s)
	if _, err := s.Wait(t.Context()); err == nil || !strings.Contains(err.Error(), "no Cloudflare account") {
		t.Fatal(err)
	}
	if _, err := k.UseToken(t.Context(), pasted); err == nil || !strings.Contains(err.Error(), "no account") {
		t.Fatal(err)
	}
	if c, ok := k.Now(); !ok || c.How != ByToken {
		t.Fatal("what was there is gone")
	}
}

func TestASignInThatCloudflareSpoils(t *testing.T) {
	b, k, _ := newBank(t)
	try := func() error {
		t.Helper()
		s := begin(t, k)
		if p := b.yes(s); !strings.Contains(p, "Not connected.") {
			t.Error(p)
		}
		_, err := s.Wait(t.Context())
		if _, ok := k.Now(); ok {
			t.Error("it was kept")
		}
		return err
	}
	// The answer with the keys is lost, and the code is spent.
	b.lost = 1
	if err := try(); err == nil || err.Error() != "Cloudflare did not take this sign-in. Try to connect again" {
		t.Error(err)
	}
	answer := func(status int, h http.Header, body string) {
		b.instead = func(r *http.Request) *http.Response {
			if r.URL.Host != "dash.cloudflare.com" {
				t.Errorf("went on to %s", r.URL)
			}
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}
		}
	}
	for _, c := range []struct {
		status int
		h      http.Header
		body   string
		want   string
	}{
		{307, http.Header{"Location": {"https://evil.example/?a=b"}}, "", "did not take this sign-in"},
		{200, nil, "<html>", "not understood"},
		{200, nil, `{"access_token":"a b","refresh_token":"r"}`, "not understood"},
		{200, nil, `{"access_token":"a","refresh_token":"r","token_type":"mac"}`, "not understood"},
		{200, nil, `{"access_token":"a","token_type":"bearer","expires_in":3600}`, "short time only"},
		{200, nil, `{"access_token":"` + strings.Repeat("a", 70<<10) + `"}`, "not understood"},
		{401, nil, `{"error":"invalid_client"}`, "does not know this Quilzo"},
		{503, nil, `oh`, "busy"},
	} {
		answer(c.status, c.h, c.body)
		if err := try(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d %.60s: %v", c.status, c.body, err)
		}
	}
	b.instead, b.down = nil, true
	if err := try(); err == nil || !strings.Contains(err.Error(), "online") {
		t.Error(err)
	}
}

// What is registered at Cloudflare has to stay as it is here.
func TestWhatIsRegisteredAtCloudflare(t *testing.T) {
	want := []string{"http://127.0.0.1:17829/connected", "http://127.0.0.1:23817/connected", "http://127.0.0.1:29173/connected"}
	k := OpenKeeper(filepath.Join(t.TempDir(), "c"), winkeep.New(t.TempDir()))
	if fmt.Sprint(ReturnAddresses) != fmt.Sprint(want) || fmt.Sprint(k.returns) != fmt.Sprint(want) {
		t.Fatal("the return addresses changed: register the new ones first, or nobody can sign in")
	}
	if SignInScopes != "workers-scripts.admin workers-routes.write account-settings.read zone.read offline_access" {
		t.Fatal(SignInScopes)
	}
	if hostOf(want[0]) != "127.0.0.1:17829" {
		t.Fatal(hostOf(want[0]))
	}
	if ClientID != "c850196dfeed25ece90d21d3e8e23b59" || !k.CanSignIn() {
		t.Fatal("Quilzo is registered there under another name")
	}
	as := ClientID
	ClientID = ""
	t.Cleanup(func() { ClientID = as })
	if _, err := k.Start(t.Context()); err == nil || k.CanSignIn() {
		t.Fatal("signs in as nobody")
	}
	// The real way there takes no detour and reaches nothing on this computer.
	if k.HTTP.CheckRedirect == nil || k.HTTP.Transport == nil || !strings.HasPrefix(k.api, "https://api.cloudflare.com/") {
		t.Fatal("the real way there is not the guarded one")
	}
}
