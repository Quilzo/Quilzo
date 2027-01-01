// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Signing in to Cloudflare, in the person's own browser.
//
// Cloudflare asks them there whether Quilzo may, and sends the browser back to
// this computer with a code (OAuth 2.1, RFC 8252). Quilzo never sees their
// password. It listens for that one answer, for five minutes at most, where
// only this computer reaches it.
//
// Other programs here, and any page open in the browser, can knock at that
// door as well. They do not know the mark (state) that the right answer
// carries. And a code is worth nothing without the word that was made with it
// and never left this program (PKCE), so one that somebody caught buys
// nothing.

// ClientID is what Cloudflare calls Quilzo. While it is empty nobody can sign
// in, and a token is the only way. Every copy of Quilzo has the same one, and
// it is no secret.
var ClientID = "c850196dfeed25ece90d21d3e8e23b59"

const (
	// SignInScopes is what Quilzo asks to be allowed: to put pages and their
	// letterbox there and take them down again, to give the pages an address
	// of the owner's own, to read which accounts and which such addresses
	// there are, and to stay connected. They are the names Cloudflare shows
	// beside the ClientID, and one that is not registered there ends every
	// sign-in. With workers-scripts.edit only what is there already can be
	// changed: a new web app is refused, tried on 1 January 2027.
	SignInScopes = "workers-scripts.admin workers-routes.write account-settings.read zone.read offline_access"

	authorizeAt = "https://dash.cloudflare.com/oauth2/auth"
	tokenAt     = "https://dash.cloudflare.com/oauth2/token"
	revokeAt    = "https://dash.cloudflare.com/oauth2/revoke"

	signInFor = 5 * time.Minute
)

// ReturnAddresses are where the browser may come back to, tried in this order.
// Cloudflare sends it only to an address it was told of beforehand, letter for
// letter: these are registered there with the ClientID, and none can be
// changed here alone. Their ports lie below those Windows and Linux hand out
// by themselves, and far apart, for Windows sets whole rows of them aside.
var ReturnAddresses = []string{
	"http://127.0.0.1:17829/connected",
	"http://127.0.0.1:23817/connected",
	"http://127.0.0.1:29173/connected",
}

const returnPath = "/connected"

// hostOf is the computer and port of a return address.
func hostOf(address string) string {
	return strings.TrimSuffix(strings.TrimPrefix(address, "http://"), returnPath)
}

// How a sign-in ends without a connection.
var (
	ErrRefused = errors.New("you said no at Cloudflare, so nothing was connected")
	ErrLate    = errors.New("Quilzo waited five minutes for Cloudflare's answer and then stopped. Press Connect to try again")
	ErrStopped = errors.New("connecting was stopped")
	ErrPorts   = errors.New("another program on this computer is in the way of the sign-in. Restart the computer and try again, or connect with a key")

	errOdd = errors.New("Cloudflare's answer was not understood. Try to connect again")
)

// SignIn is one that is going on.
type SignIn struct {
	veiled
	// Address is Cloudflare's page, to be opened in the person's own browser.
	Address string `json:"-"`

	k                       *Keeper
	client, state, verifier string
	back                    string // the return address it listens on
	door                    net.Listener
	ctx                     context.Context // ends with the sign-in
	halt                    context.CancelFunc
	done                    chan struct{}

	mu       sync.Mutex
	answered bool // the right answer came, and no other is taken
	ended    bool
	conn     Connection
	err      error
}

// CanSignIn says whether Start can work. UseToken always can.
func (k *Keeper) CanSignIn() bool { return ClientID != "" }

// Start listens for Cloudflare's answer, and gives the address to open. The
// sign-in outlives ctx: it goes on until it is answered, is stopped (Cancel,
// or the ctx of Wait), or five minutes are over. One that was going on is
// stopped.
func (k *Keeper) Start(ctx context.Context) (*SignIn, error) {
	if !k.CanSignIn() {
		return nil, errors.New("this Quilzo cannot sign in at Cloudflare yet. Connect with a key")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	k.begin.Lock()
	defer k.begin.Unlock()
	k.stopSigning()
	s := &SignIn{k: k, client: ClientID, state: mark(), verifier: mark(), done: make(chan struct{})}
	if err := s.listen(); err != nil {
		return nil, err
	}
	s.ctx, s.halt = context.WithCancel(context.WithoutCancel(ctx))
	sum := sha256.Sum256([]byte(s.verifier))
	s.Address = authorizeAt + "?" + strings.ReplaceAll(url.Values{
		"response_type": {"code"}, "client_id": {s.client}, "redirect_uri": {s.back},
		"scope": {SignInScopes}, "state": {s.state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}.Encode(), "+", "%20") // a space is one either way, and this one everybody reads as that
	k.mu.Lock()
	k.signing = s
	k.mu.Unlock()
	// Nothing is written down of what goes wrong with a request: its address
	// has the code in it.
	srv := &http.Server{Handler: http.HandlerFunc(s.answer), ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout: mendFor + 10*time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	srv.SetKeepAlivesEnabled(false)
	go func() { _ = srv.Serve(s.door) }()
	go s.watch(srv, k.clock())
	return s, nil
}

// stopSigning stops a sign-in that is going on, and drops a choice that waits.
func (k *Keeper) stopSigning() {
	k.mu.Lock()
	s, c := k.signing, k.choice
	k.signing, k.choice = nil, nil
	k.mu.Unlock()
	if s != nil {
		s.Cancel()
	}
	if c != nil {
		k.end(c.it)
	}
}

// mark is 32 bytes nobody can guess, as text for an address.
func mark() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // which never fails: Go ends the program first
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *SignIn) listen() error {
	taken := []error{ErrPorts}
	for _, back := range s.k.returns {
		door, err := net.Listen("tcp4", hostOf(back))
		if err == nil {
			s.door, s.back = door, back
			return nil
		}
		taken = append(taken, err)
	}
	return &plainly{ErrPorts.Error(), errors.Join(taken...)}
}

// Wait gives the connection, or why there is none. When ctx ends first the
// sign-in is stopped.
func (s *SignIn) Wait(ctx context.Context) (Connection, error) {
	select {
	case <-s.done:
	case <-ctx.Done():
		s.Cancel()
		if errors.Is(s.err, ErrStopped) {
			return Connection{}, &plainly{ErrStopped.Error(), errors.Join(ErrStopped, ctx.Err())}
		}
	}
	return s.conn, s.err
}

// Cancel stops the sign-in and has the port free when it returns. One that has
// ended stays as it ended.
func (s *SignIn) Cancel() {
	s.halt() // first, for whoever has s.mu may be waiting for something
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.end(Connection{}, ErrStopped)
	}
}

// end is called once, by whoever has s.mu.
func (s *SignIn) end(conn Connection, err error) {
	s.ended, s.conn, s.err = true, conn, err
	s.halt()
	_ = s.door.Close()
	close(s.done)
}

// watch ends a sign-in nobody answers. The time is taken in two ways: one
// clock may stand still while a laptop sleeps, and the other can be set back.
func (s *SignIn) watch(srv *http.Server, began time.Time) {
	step := s.k.most / 300
	tick := time.NewTicker(step)
	defer tick.Stop()
	for start := time.Now(); ; {
		select {
		case <-tick.C:
			if max(time.Since(start), s.k.clock().Sub(began)) < s.k.most-step {
				continue
			}
			s.mu.Lock()
			if !s.answered && !s.ended {
				s.end(Connection{}, ErrLate)
			}
			s.mu.Unlock()
		case <-s.done:
			// The browser still gets its page.
			ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			_ = srv.Shutdown(ctx)
			_ = srv.Close()
			return
		}
	}
}

// answer is the door: what is not the one answer it is open for changes
// nothing.
func (s *SignIn) answer(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.Method != http.MethodGet || r.Host != hostOf(s.back) || r.URL.Host != "" ||
		r.URL.EscapedPath() != returnPath || len(q["state"]) != 1 ||
		subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(s.state)) != 1 || !s.take() {
		page(w, http.StatusNotFound, "This is not what Quilzo is waiting for. You can close this page.")
		return
	}
	err = s.finish(q)
	switch several := (*Several)(nil); {
	case err == nil:
		page(w, http.StatusOK, "Connected. You can close this page and go back to Quilzo.")
	case errors.As(err, &several):
		page(w, http.StatusOK, "Almost done. Close this page, go back to Quilzo and choose your account.")
	default:
		page(w, http.StatusOK, "Not connected. You can close this page and go back to Quilzo.")
	}
}

// take has the first right answer be the only one, and closes the door behind
// it.
func (s *SignIn) take() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answered || s.ended {
		return false
	}
	s.answered = true
	_ = s.door.Close()
	return true
}

func (s *SignIn) finish(q url.Values) error {
	ctx, stop := context.WithTimeout(s.ctx, mendFor)
	defer stop()
	h, of, err := s.redeem(ctx, q)
	// From here until it is kept nobody can stop it: either it was stopped
	// before, or it is connected.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return s.err
	}
	var conn Connection
	if err == nil {
		conn, err = s.k.settle(ctx, h, of)
	}
	if err != nil && s.ctx.Err() != nil {
		conn, err = Connection{}, ErrStopped
	}
	s.end(conn, err)
	return err
}

// redeem gives Cloudflare the code, for keys that last.
func (s *SignIn) redeem(ctx context.Context, q url.Values) (held, []Account, error) {
	switch why := q.Get("error"); {
	case why == "access_denied":
		return held{}, nil, ErrRefused
	case why != "":
		return held{}, nil, errors.New("Cloudflare could not connect you just now. Try again in a few minutes")
	case len(q["code"]) != 1 || !isKey(q.Get("code")):
		return held{}, nil, errOdd
	}
	h := held{How: BySignIn, Client: s.client}
	at := s.k.clock()
	g, err := s.k.trade(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"redirect_uri": {s.back}, "client_id": {s.client}, "code_verifier": {s.verifier}})
	if err != nil {
		return held{}, nil, err
	}
	if h.take(g, at); h.Refresh == "" {
		return held{}, nil, errors.New("Cloudflare let Quilzo in for a short time only. Connect again, and allow all it asks for")
	}
	of, err := s.k.reach(ctx, h.Access)
	if p := (*Problem)(nil); errors.As(err, &p) {
		err = &plainly{"Cloudflare did not say which account is yours. Try to connect again", err}
	}
	return h, of, err
}

// grant is what Cloudflare gives for a code, or for a key that is due.
type grant struct {
	veiled
	access, refresh string
	lasts           time.Duration
}

// noGrant is Cloudflare giving none, by the word it has for why (RFC 6749,
// 5.2). What else it says is left out, for that is not for the person.
type noGrant struct {
	why string
	p   Problem
}

func (n *noGrant) Unwrap() error { return &n.p }

func (n *noGrant) Error() string {
	switch {
	case n.why == "invalid_client", n.why == "unauthorized_client":
		return "Cloudflare does not know this Quilzo any more. Get the newest Quilzo, or connect with a key"
	case n.p.Status == http.StatusTooManyRequests, n.p.Status >= 500:
		return "Cloudflare is busy just now. Try again in a few minutes"
	}
	return "Cloudflare did not take this sign-in. Try to connect again"
}

// isSpent is a code or a key for renewing that Cloudflare takes no more.
func isSpent(err error) bool {
	n := (*noGrant)(nil)
	return errors.As(err, &n) && n.why == "invalid_grant"
}

// trade gives Cloudflare a code or a key, and gets new keys for it.
func (k *Keeper) trade(ctx context.Context, form url.Values) (grant, error) {
	return steady(ctx, func() (grant, error) {
		b, err := k.post(ctx, tokenAt, form)
		if err != nil {
			return grant{}, err
		}
		var got struct {
			Access  string      `json:"access_token"`
			Refresh string      `json:"refresh_token"`
			Type    string      `json:"token_type"`
			Lasts   json.Number `json:"expires_in"`
		}
		if json.Unmarshal(b, &got) != nil || !isKey(got.Access) || got.Refresh != "" && !isKey(got.Refresh) ||
			got.Type != "" && !strings.EqualFold(got.Type, "bearer") {
			return grant{}, errOdd
		}
		n, _ := got.Lasts.Float64()
		if n <= 0 {
			n = 600 // it did not say, so it is asked again soon
		}
		return grant{access: got.Access, refresh: got.Refresh, lasts: time.Duration(min(n, 24*3600) * float64(time.Second))}, nil
	})
}

// tell has Cloudflare end a sign-in, and all the keys that came of it.
func (k *Keeper) tell(ctx context.Context, refresh, client string) error {
	_, err := steady(ctx, func() ([]byte, error) {
		return k.post(ctx, revokeAt, url.Values{"token": {refresh}, "token_type_hint": {"refresh_token"}, "client_id": {client}})
	})
	return err
}

// post sends a form with a secret in it, to that address and no other: a
// redirect is not followed.
func (k *Keeper) post(ctx context.Context, at string, form url.Values) ([]byte, error) {
	ctx, stop := context.WithTimeout(ctx, each)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, at, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "quilzo")
	c := *k.HTTP
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return nil, unreached(err)
	}
	defer resp.Body.Close()
	const most = 64 << 10
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, unreached(err)
	}
	if len(b) > most {
		return nil, errOdd
	}
	if resp.StatusCode/100 == 2 {
		return b, nil
	}
	var no struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &no)
	return nil, &noGrant{no.Error, Problem{Status: resp.StatusCode, After: afterOf(resp.Header)}}
}

// look is the whole of how the page in the browser looks.
const look = "body{font:1.5rem/1.5 system-ui,sans-serif;max-width:30rem;margin:20vh auto;padding:0 1.5rem;" +
	"color:#1b1b1b;background:#fff}@media(prefers-color-scheme:dark){body{color:#eee;background:#161616}}"

// page is what the browser ends on: one sentence. Nothing of the request is in
// it, and it can load nothing and be shown inside nothing.
func page(w http.ResponseWriter, status int, sentence string) {
	sum := sha256.Sum256([]byte(look))
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+
		"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	fmt.Fprintf(w, "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><title>Quilzo</title>"+
		"<meta name=\"viewport\" content=\"width=device-width\"><style>%s</style></head><body><p>%s</p></body></html>\n", look, sentence)
}
