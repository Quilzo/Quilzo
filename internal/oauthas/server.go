// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package oauthas

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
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
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
)

// Grant is one person's consent for one app.
type Grant struct {
	ID         string    `json:"id"`
	Principal  string    `json:"principal"`
	Client     string    `json:"client"`
	ClientName string    `json:"client_name"`
	Scopes     []string  `json:"scopes"`
	Resource   string    `json:"resource"`
	Created    time.Time `json:"created"`
	Expires    time.Time `json:"expires"`
	LastUsed   time.Time `json:"last_used,omitzero"`
	// Vouched says the person agreed in a session a passkey or single
	// sign-on proved, which is what a lockdown lets through.
	Vouched bool `json:"vouched,omitempty"`
	// Refresh is the hash of the refresh token in force; Spent begin the
	// hashes of ones already rotated away (spentPrint characters of each),
	// kept to recognise a copy.
	Refresh string   `json:"refresh"`
	Spent   []string `json:"spent,omitempty"`
	// Ended is when it was revoked or ended, why, and by whom.
	Ended    time.Time `json:"ended,omitzero"`
	EndedBy  string    `json:"ended_by,omitempty"`
	EndedWhy string    `json:"ended_why,omitempty"`
}

// Live reports whether the grant may still be used.
func (g Grant) Live(now time.Time) bool { return g.Ended.IsZero() && now.Before(g.Expires) }

// Store is the grants and registered clients, kept under root/oauth.
type Store struct {
	Dir string
	mu  sync.Mutex
}

type grantsFile struct {
	Grants []Grant `json:"grants"`
}

type clientsFile struct {
	Clients []Client `json:"clients"`
	// Hosts are the hosts whose apps may connect by metadata document.
	Hosts []string `json:"hosts,omitempty"`
}

const (
	maxGrants = 10000
	keepEnded = 30 * 24 * time.Hour
	// maxSpent is how many spent refresh tokens a grant remembers, and
	// spentPrint how much of each hash: a month of a token an hour, five
	// times over, in under a hundred kilobytes.
	//
	// Twenty were kept, whole. Whoever copied an app's refresh token and
	// used it first had only to refresh twenty times, less than a day at
	// one an hour, before the app came back with its own: that was then
	// "unknown" and not a copy, the app asked its person to connect again,
	// and the copy went on refreshing for the rest of the month.
	maxSpent   = 4096
	spentPrint = 16
)

func (s *Store) read(name string, v any) error {
	b, err := atomicfile.Read(filepath.Join(s.Dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (s *Store) write(name string, v any) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.Dir, name), b, 0o600)
}

// Grants lists them all.
func (s *Store) Grants() ([]Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var f grantsFile
	err := s.read("grants.json", &f)
	return f.Grants, err
}

// holdFile holds the file name for a change to it, against every process
// with the store open: the admin server and quilzo apps each open their
// own Store, and a change reads the file and writes it back. Under this
// process's lock alone, a refresh that read the grants before quilzo apps
// disconnect ended one wrote it back live, and the app stayed connected.
func (s *Store) holdFile(name string) (func(), error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	return atomicfile.Lock(filepath.Join(s.Dir, name+".lock"))
}

func (s *Store) changeGrants(now time.Time, fn func(*grantsFile) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	done, err := s.holdFile("grants.json")
	if err != nil {
		return err
	}
	defer done()
	var f grantsFile
	if err := s.read("grants.json", &f); err != nil {
		return err
	}
	if err := fn(&f); err != nil {
		return err
	}
	kept := f.Grants[:0]
	for _, g := range f.Grants {
		end := g.Ended
		if end.IsZero() && now.After(g.Expires) {
			end = g.Expires
		}
		if !end.IsZero() && now.Sub(end) > keepEnded {
			continue // forgotten a month after it ended; the audit log keeps it
		}
		kept = append(kept, g)
	}
	f.Grants = kept
	return s.write("grants.json", &f)
}

// Clients lists the registered clients and the allowed hosts.
func (s *Store) Clients() ([]Client, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var f clientsFile
	err := s.read("clients.json", &f)
	return f.Clients, f.Hosts, err
}

// ChangeClients changes the registered clients and allowed hosts.
func (s *Store) ChangeClients(fn func(clients *[]Client, hosts *[]string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	done, err := s.holdFile("clients.json")
	if err != nil {
		return err
	}
	defer done()
	var f clientsFile
	if err := s.read("clients.json", &f); err != nil {
		return err
	}
	if err := fn(&f.Clients, &f.Hosts); err != nil {
		return err
	}
	return s.write("clients.json", &f)
}

// CheckHost checks a host an administrator wants to allow.
func CheckHost(h string) error {
	if h == "*" {
		return nil
	}
	if h == "" || len(h) > 253 || strings.ToLower(h) != h || strings.ContainsAny(h, "/?#@ \t") {
		return fmt.Errorf("%q is not a host like claude.ai or app.example.com", h)
	}
	if _, err := url.Parse("https://" + h + "/x"); err != nil {
		return fmt.Errorf("%q is not a host", h)
	}
	return nil
}

// Tokens is where access tokens are issued and revoked.
type Tokens interface {
	Issue(g Grant, role auth.Role, ttl time.Duration, now time.Time) (string, error)
	RevokeGrant(id string) error
	// GrantOf is the grant an access token was issued under and the app it
	// was issued to, or empty for a secret that is no app's access token.
	GrantOf(token string) (grant, client string)
}

// Server is the authorization server.
type Server struct {
	Config    func() Config
	Store     *Store
	Directory *Directory
	Tokens    Tokens
	// Admit is asked before tokens are issued from a grant, so a lockdown
	// stops a connected app refreshing its way past it.
	Admit func(g Grant, now time.Time) error
	// Record writes to the audit log.
	Record func(action, principal string, detail map[string]string)
	Now    func() time.Time

	mu      sync.Mutex
	pending map[string]*Pending
	codes   map[string]*issuedCode
	used    map[string]usedCode
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) record(action, principal string, detail map[string]string) {
	if s.Record != nil {
		s.Record(action, principal, detail)
	}
}

// Request is a validated authorization request.
type Request struct {
	Client      Client
	RedirectURI string
	State       string
	Challenge   string
	Scopes      []string
	Resource    string
}

// Pending is a request a person is looking at.
type Pending struct {
	ID        string
	Request   Request
	Principal string
	Until     time.Time
}

type issuedCode struct {
	grant     Grant
	redirect  string
	challenge string
	until     time.Time
}

type usedCode struct {
	grant string
	until time.Time
	// twice is set when it comes a second time, for the first redemption
	// to see if it is still making the connection.
	twice bool
}

// AuthError is a request that cannot be sent back to the app, because
// where to send it is the thing that failed. It is shown to the person.
type AuthError struct{ Why string }

func (e *AuthError) Error() string { return e.Why }

// RedirectError is one the app is told about at its redirect address.
type RedirectError struct {
	Redirect, State, Code, Description string
}

func (e *RedirectError) Error() string { return e.Description }

// Parse validates an authorization request, in the order that keeps a bad
// redirect address from ever receiving anything.
func (s *Server) Parse(ctx context.Context, q url.Values) (Request, error) {
	cfg := s.Config()
	for _, k := range []string{"client_id", "redirect_uri", "response_type", "state", "code_challenge", "code_challenge_method", "scope", "resource"} {
		if len(q[k]) > 1 {
			return Request{}, &AuthError{Why: fmt.Sprintf("%s was given more than once", k)}
		}
	}
	id := q.Get("client_id")
	if id == "" {
		return Request{}, &AuthError{Why: "the app did not say who it is (client_id)"}
	}
	client, err := s.Directory.Resolve(ctx, cfg, id, s.now())
	if err != nil {
		return Request{}, err
	}
	redirect := q.Get("redirect_uri")
	if redirect == "" || !RedirectMatches(client.RedirectURIs, redirect) {
		return Request{}, &AuthError{Why: "the address the app asked to return to is not one it registered"}
	}
	state := q.Get("state")
	fail := func(code, why string) (Request, error) {
		return Request{}, &RedirectError{Redirect: redirect, State: state, Code: code, Description: why}
	}
	if len(state) > 512 {
		return fail("invalid_request", "state is longer than 512 characters")
	}
	if q.Get("response_type") != "code" {
		return fail("unsupported_response_type", "only response_type=code is offered")
	}
	challenge := q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || !validChallenge(challenge) {
		return fail("invalid_request", "PKCE with S256 is required: code_challenge and code_challenge_method=S256")
	}
	resource, ok := cfg.CanonicalResource(q.Get("resource"))
	if !ok {
		return fail("invalid_target", "resource must name this server's agent interface, "+cfg.Resource())
	}
	scopes, err := normScopes(q.Get("scope"))
	if err != nil {
		return fail("invalid_scope", err.Error())
	}
	if len(scopes) == 0 {
		scopes = []string{DefaultScope}
	}
	return Request{Client: client, RedirectURI: redirect, State: state, Challenge: challenge,
		Scopes: scopes, Resource: resource}, nil
}

func validChallenge(c string) bool {
	if len(c) != 43 {
		return false
	}
	for i := 0; i < len(c); i++ {
		ch := c[i]
		if !(ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

func validVerifier(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for i := 0; i < len(v); i++ {
		ch := v[i]
		if !(ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || strings.IndexByte("-._~", ch) >= 0) {
			return false
		}
	}
	return true
}

// Hold keeps a validated request for the person deciding, bound to them.
func (s *Server) Hold(req Request, principal string) (*Pending, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = map[string]*Pending{}
	}
	for k, p := range s.pending {
		if now.After(p.Until) {
			delete(s.pending, k)
		}
	}
	if len(s.pending) >= 1000 {
		return nil, errors.New("too many sign-ins for apps are waiting; try again in a few minutes")
	}
	p := &Pending{ID: newID("ar_"), Request: req, Principal: principal, Until: now.Add(pendingTTL)}
	s.pending[p.ID] = p
	return p, nil
}

// Take returns a held request, once, to the person it was held for.
func (s *Server) Take(id, principal string) (*Pending, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[id]
	if !ok || now.After(p.Until) {
		delete(s.pending, id)
		return nil, &AuthError{Why: "that request has expired; start again from the app"}
	}
	// Used once, whoever uses it: a request that reaches somebody other
	// than the person it was shown to has been passed around, and is not
	// left for anybody to finish.
	delete(s.pending, id)
	if p.Principal != principal {
		return nil, &AuthError{Why: "that request was shown to somebody else"}
	}
	return p, nil
}

// Approve records the person's consent and returns where to send them: the
// app's redirect address with a code.
func (s *Server) Approve(p *Pending, scopes []string, vouched bool) (string, error) {
	now := s.now()
	cfg := s.Config()
	g := Grant{ID: newID("gr_"), Principal: p.Principal, Client: p.Request.Client.ID,
		ClientName: p.Request.Client.Name, Scopes: scopes, Resource: p.Request.Resource,
		Created: now, Expires: now.Add(cfg.grantTTL()), Vouched: vouched}
	code, err := newSecret("qzac_")
	if err != nil {
		return "", err
	}
	// The grant is written when the code is redeemed: a code never used
	// leaves nothing behind but this line.
	s.mu.Lock()
	if s.codes == nil {
		s.codes = map[string]*issuedCode{}
	}
	for k, c := range s.codes {
		if now.After(c.until) {
			delete(s.codes, k)
		}
	}
	if len(s.codes) >= 1000 {
		s.mu.Unlock()
		return "", errors.New("too many sign-ins for apps are in progress; try again in a minute")
	}
	s.codes[hashOf(code)] = &issuedCode{grant: g, redirect: p.Request.RedirectURI,
		challenge: p.Request.Challenge, until: now.Add(codeTTL)}
	s.mu.Unlock()
	s.record("oauth.consent", p.Principal, map[string]string{"client": g.Client, "app": g.ClientName,
		"scopes": strings.Join(scopes, " "), "redirect": p.Request.RedirectURI})
	return withParams(p.Request.RedirectURI, url.Values{"code": {code}, "state": nonEmpty(p.Request.State), "iss": {cfg.Issuer}}), nil
}

// Deny returns where to send a person who said no.
func (s *Server) Deny(p *Pending) string {
	s.record("oauth.declined", p.Principal, map[string]string{"client": p.Request.Client.ID, "app": p.Request.Client.Name})
	return ErrorRedirect(&RedirectError{Redirect: p.Request.RedirectURI, State: p.Request.State,
		Code: "access_denied", Description: "the person declined"}, s.Config().Issuer)
}

// ErrorRedirect is where an app is told a request failed.
func ErrorRedirect(e *RedirectError, issuer string) string {
	return withParams(e.Redirect, url.Values{"error": {e.Code}, "error_description": {e.Description},
		"state": nonEmpty(e.State), "iss": {issuer}})
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

func withParams(base string, add url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, vs := range add {
		for _, v := range vs {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// tokenError is an RFC 6749 error from the token endpoint.
type tokenError struct {
	status      int
	code, about string
}

func (e *tokenError) Error() string { return e.about }

func badRequest(code, about string) *tokenError {
	return &tokenError{status: http.StatusBadRequest, code: code, about: about}
}

// Token is the token endpoint.
func (s *Server) Token(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		h.Set("Allow", "POST")
		writeTokenError(w, &tokenError{status: http.StatusMethodNotAllowed, code: "invalid_request", about: "POST only"})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		writeTokenError(w, badRequest("invalid_request", "the body is application/x-www-form-urlencoded"))
		return
	}
	if r.Header.Get("Authorization") != "" {
		// No client here has a secret; one presented is a client
		// configured for another server.
		writeTokenError(w, &tokenError{status: http.StatusUnauthorized, code: "invalid_client", about: "clients here are public and present no credentials"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeTokenError(w, badRequest("invalid_request", "the body could not be read"))
		return
	}
	if len(r.URL.RawQuery) > 0 {
		writeTokenError(w, badRequest("invalid_request", "parameters go in the body, not the address"))
		return
	}
	for k, v := range r.PostForm {
		if len(v) > 1 {
			writeTokenError(w, badRequest("invalid_request", k+" was given more than once"))
			return
		}
	}
	var resp map[string]any
	var err error
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		resp, err = s.redeem(r.PostForm)
	case "refresh_token":
		resp, err = s.refresh(r.PostForm)
	default:
		err = badRequest("unsupported_grant_type", "the grant types are authorization_code and refresh_token")
	}
	if err != nil {
		var te *tokenError
		if !errors.As(err, &te) {
			te = &tokenError{status: http.StatusInternalServerError, code: "server_error", about: err.Error()}
		}
		writeTokenError(w, te)
		return
	}
	h.Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func writeTokenError(w http.ResponseWriter, e *tokenError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": e.code, "error_description": e.about})
}

func (s *Server) redeem(f url.Values) (map[string]any, error) {
	now := s.now()
	code := f.Get("code")
	key := hashOf(code)
	s.mu.Lock()
	c, ok := s.codes[key]
	delete(s.codes, key)
	if !ok {
		if u, seen := s.used[key]; seen && now.Before(u.until) {
			// A code redeemed twice: the second is a copy, and the tokens
			// the first got are no safer than the code was. The first may
			// be at work still, with no connection yet to end, so it is
			// left word as well.
			u.twice = true
			s.used[key] = u
			s.mu.Unlock()
			_ = s.End(u.grant, "", "an authorization code was used twice")
			return nil, badRequest("invalid_grant", "that code was already used")
		}
		s.mu.Unlock()
		return nil, badRequest("invalid_grant", "the code is unknown or has expired")
	}
	if s.used == nil {
		s.used = map[string]usedCode{}
	}
	for k, u := range s.used {
		if now.After(u.until) {
			delete(s.used, k)
		}
	}
	s.used[key] = usedCode{grant: c.grant.ID, until: now.Add(10 * time.Minute)}
	s.mu.Unlock()

	if now.After(c.until) {
		return nil, badRequest("invalid_grant", "the code has expired")
	}
	if f.Get("client_id") != c.grant.Client {
		return nil, badRequest("invalid_grant", "the code was issued to another app")
	}
	if f.Get("redirect_uri") != c.redirect {
		return nil, badRequest("invalid_grant", "redirect_uri is not the one the code was issued for")
	}
	cfg := s.Config()
	if res := f.Get("resource"); res != "" && !resourceCovered(cfg, c.grant, res) {
		return nil, badRequest("invalid_target", "resource is not the endpoint this app was given access to, "+
			grantResource(cfg, c.grant))
	}
	verifier := f.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	if !validVerifier(verifier) ||
		subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(c.challenge)) != 1 {
		return nil, badRequest("invalid_grant", "code_verifier does not match the code_challenge")
	}
	g := c.grant
	if err := s.stillAdmitted(cfg, g.Client); err != nil {
		return nil, err
	}
	if s.Admit != nil {
		if err := s.Admit(g, now); err != nil {
			return nil, badRequest("invalid_grant", err.Error())
		}
	}
	refresh, err := newSecret("qzrt_")
	if err != nil {
		return nil, err
	}
	g.Refresh, g.LastUsed = hashOf(refresh), now
	access := ""
	err = s.Store.changeGrants(now, func(f *grantsFile) error {
		// Asked under the store's lock, which whoever comes with a copy of
		// the code waits for to end the connection.
		s.mu.Lock()
		twice := s.used[key].twice
		s.mu.Unlock()
		if twice {
			return badRequest("invalid_grant", "that code was already used")
		}
		// A new consent replaces the person's earlier one for the app.
		for i := range f.Grants {
			old := &f.Grants[i]
			if old.Principal == g.Principal && old.Client == g.Client && old.Ended.IsZero() {
				old.Ended, old.EndedBy, old.EndedWhy = now, g.Principal, "replaced by a new consent"
				if s.Tokens != nil {
					_ = s.Tokens.RevokeGrant(old.ID)
				}
			}
		}
		live := 0
		for _, x := range f.Grants {
			if x.Live(now) {
				live++
			}
		}
		if live >= maxGrants {
			return &tokenError{status: http.StatusServiceUnavailable, code: "temporarily_unavailable", about: "too many apps are connected"}
		}
		f.Grants = append(f.Grants, g)
		// Issued here, as a refresh does it: issued once the connection was
		// kept, it could follow the connection's end, and nothing then took
		// it back.
		access, err = s.issue(cfg, g, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.record("oauth.connected", g.Principal, map[string]string{"client": g.Client, "app": g.ClientName,
		"grant": g.ID, "scopes": strings.Join(g.Scopes, " ")})
	return s.tokenResponse(g, access, refresh), nil
}

// stillAdmitted refuses a code whose app an administrator has stopped
// admitting since the request was made: its host is no longer allowed, or
// it is no longer on the register. Removing a host or an app ends the
// connections in the store, and a consent still waiting for the person, or
// a code the app had not yet redeemed, was in none. Redeemed afterwards it
// became a connection all the same, whose access token worked for an hour
// after the screen said the host's apps could no longer connect, and whose
// refresh token, for a registered app, worked for the rest of the grant.
func (s *Server) stillAdmitted(cfg Config, client string) error {
	if IsMetadataURL(client) {
		if h := (Client{ID: client}).Host(); !cfg.HostAllowed(h) {
			return badRequest("invalid_grant", "apps from "+h+" are no longer allowed to connect here")
		}
		return nil
	}
	var registered []Client
	if s.Directory != nil && s.Directory.Registered != nil {
		var err error
		if registered, err = s.Directory.Registered(); err != nil {
			return err
		}
	}
	for _, c := range registered {
		if c.ID == client {
			return nil
		}
	}
	return badRequest("invalid_grant", "this app is no longer registered here; connect it again once it is")
}

// issue is given the configuration rather than asking for it, because a
// refresh issues inside the grant store's lock and the server reads its
// configuration from that store under the same lock.
func (s *Server) issue(cfg Config, g Grant, now time.Time) (string, error) {
	if s.Tokens == nil {
		return "", errors.New("no token store")
	}
	return s.Tokens.Issue(g, RoleFor(g.Scopes), cfg.accessTTL(), now)
}

func (s *Server) tokenResponse(g Grant, access, refresh string) map[string]any {
	return map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(s.Config().accessTTL().Seconds()),
		"refresh_token": refresh,
		"scope":         strings.Join(g.Scopes, " "),
	}
}

// printOf is what Grant.Spent keeps of a hash; one kept whole, before only
// its beginning was, is compared by its beginning too.
func printOf(hash string) string { return hash[:min(len(hash), spentPrint)] }

func (s *Server) refresh(f url.Values) (map[string]any, error) {
	now := s.now()
	presented := hashOf(f.Get("refresh_token"))
	clientID := f.Get("client_id")
	var out Grant
	var access, refresh string
	var reused string
	// Read once, before the grant store's lock is taken: the server keeps
	// the allowed hosts in that store and reads them under the same lock,
	// so asking for the configuration inside it waited for ever, and every
	// refresh, and everything after it that touched the store, hung.
	cfg := s.Config()
	err := s.Store.changeGrants(now, func(file *grantsFile) error {
		for i := range file.Grants {
			g := &file.Grants[i]
			for _, spent := range g.Spent {
				if g.Ended.IsZero() && subtle.ConstantTimeCompare([]byte(printOf(spent)), []byte(printOf(presented))) == 1 {
					// A rotated refresh token used again: either the app or a
					// thief has a copy, and nobody can tell which. The grant
					// ends; the person connects the app again.
					g.Ended, g.EndedBy, g.EndedWhy = now, "", "a refresh token was used twice"
					reused = g.ID
					return nil
				}
			}
			if subtle.ConstantTimeCompare([]byte(g.Refresh), []byte(presented)) != 1 {
				continue
			}
			if !g.Live(now) {
				return badRequest("invalid_grant", "this connection has ended; connect the app again")
			}
			if clientID != g.Client {
				return badRequest("invalid_grant", "the refresh token was issued to another app")
			}
			// The app's host is asked again at every refresh, not only at
			// consent, so a host an administrator removed stops refreshing
			// even if the sweep that ends its connections missed one.
			if h := (Client{ID: g.Client}).Host(); IsMetadataURL(g.Client) && !cfg.HostAllowed(h) {
				return badRequest("invalid_grant", "apps from "+h+" are no longer allowed to connect here")
			}
			if res := f.Get("resource"); res != "" && !resourceCovered(cfg, *g, res) {
				return badRequest("invalid_target", "resource is not the endpoint this app was given access to, "+
					grantResource(cfg, *g))
			}
			// Asking for less narrows the access token issued now and not
			// the grant (RFC 6749 section 6): writing it into the grant
			// once took away for good what the person had agreed to.
			scopes := g.Scopes
			if sc := f.Get("scope"); sc != "" {
				asked, err := normScopes(sc)
				if err != nil {
					return badRequest("invalid_scope", err.Error())
				}
				if len(asked) == 0 {
					return badRequest("invalid_scope", "the scope names none of "+strings.Join(g.Scopes, ", ")+
						"; leave it out for everything the connection holds")
				}
				for _, a := range asked {
					if !slices.Contains(g.Scopes, a) {
						return badRequest("invalid_scope", "a refresh cannot add "+a+"; the person has to agree to it")
					}
				}
				scopes = asked
			}
			if s.Admit != nil {
				if err := s.Admit(*g, now); err != nil {
					return badRequest("invalid_grant", err.Error())
				}
			}
			next, err := newSecret("qzrt_")
			if err != nil {
				return err
			}
			g.Spent = append(g.Spent, printOf(g.Refresh))
			if len(g.Spent) > maxSpent {
				g.Spent = g.Spent[len(g.Spent)-maxSpent:]
			}
			g.Refresh, g.LastUsed = hashOf(next), now
			out, refresh = *g, next
			out.Scopes = scopes
			// Issued before the rotation is kept, which a failure here
			// stops: a refresh token spent on an answer the app never had
			// made its retry look like a copy, and ended the grant.
			if access, err = s.issue(cfg, out, now); err != nil {
				return err
			}
			return nil
		}
		return badRequest("invalid_grant", "the refresh token is unknown")
	})
	if reused != "" {
		if s.Tokens != nil {
			_ = s.Tokens.RevokeGrant(reused)
		}
		s.record("oauth.refresh-reused", "", map[string]string{"grant": reused})
		return nil, badRequest("invalid_grant", "that refresh token was already used; connect the app again")
	}
	if err != nil {
		return nil, err
	}
	return s.tokenResponse(out, access, refresh), nil
}

// Revoke is the revocation endpoint (RFC 7009): a refresh token, or an
// access token, ends its grant when the app it was issued to presents it.
// It answers 200 whatever it was given, as the RFC asks, so it says
// nothing about which tokens exist.
//
// Only a refresh token was looked for. An app signing out by revoking the
// access token it used, which the RFC lets it, was answered 200 and nothing
// was revoked: the access token kept working at /mcp and the refresh token
// kept refreshing, while the app believed it was disconnected. Revoking an
// access token may end its grant too (RFC 7009 section 2.1), and does here,
// so either token means the same: this app, for this person, no longer.
func (s *Server) Revoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeTokenError(w, badRequest("invalid_request", "the body could not be read"))
		return
	}
	presented := hashOf(r.PostForm.Get("token"))
	client := r.PostForm.Get("client_id")
	// Asked before the grant store's lock is taken, as refresh reads the
	// configuration: the token store is another lock.
	access := ""
	if s.Tokens != nil {
		if id, issuedTo := s.Tokens.GrantOf(r.PostForm.Get("token")); id != "" && issuedTo == client {
			access = id
		}
	}
	var grant Grant
	err := s.Store.changeGrants(s.now(), func(f *grantsFile) error {
		for i := range f.Grants {
			g := &f.Grants[i]
			if g.Client == client && g.Ended.IsZero() &&
				(subtle.ConstantTimeCompare([]byte(g.Refresh), []byte(presented)) == 1 || (access != "" && g.ID == access)) {
				g.Ended, g.EndedBy, g.EndedWhy = s.now(), "app", "the app disconnected"
				grant = *g
			}
		}
		return nil
	})
	if err != nil {
		// Not revoked, so not said to be: the app asks again (RFC 7009
		// section 2.2.1).
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if grant.ID != "" {
		if s.Tokens != nil {
			_ = s.Tokens.RevokeGrant(grant.ID)
		}
		s.record("oauth.disconnected", grant.Principal, map[string]string{"client": grant.Client, "grant": grant.ID, "by": "app"})
	}
	w.WriteHeader(http.StatusOK)
}

// ErrNoConnection is an id that names no connection in force, for
// errors.Is: the command line exits 4 for it, "not found", as the help
// documents, where `quilzo apps disconnect` of an id nobody has exited 1.
var ErrNoConnection = errors.New("no connection")

// End ends a grant: a person disconnecting an app, or an administrator.
func (s *Server) End(id, by, why string) error {
	n, err := s.endWhere(func(g Grant, _ time.Time) bool { return g.ID == id && g.Ended.IsZero() }, by, why)
	if err == nil && n == 0 {
		return fmt.Errorf("%w %s is in force", ErrNoConnection, id)
	}
	return err
}

// EndWhere ends every grant in force that match chooses: an app removed
// from the register, or a host no longer allowed, takes its connections
// with it.
func (s *Server) EndWhere(match func(Grant) bool, by, why string) (int, error) {
	return s.endWhere(func(g Grant, now time.Time) bool { return g.Live(now) && match(g) }, by, why)
}

// endWhere ends the grants match chooses, and says so when it could not. A
// connection whose end was not written goes on: its app has a refresh token
// that works for months. The error was dropped, so with a full disk the
// answer, and the log, said it had ended.
func (s *Server) endWhere(match func(Grant, time.Time) bool, by, why string) (int, error) {
	now := s.now()
	var ended []Grant
	err := s.Store.changeGrants(now, func(f *grantsFile) error {
		for i := range f.Grants {
			g := &f.Grants[i]
			if match(*g, now) {
				g.Ended, g.EndedBy, g.EndedWhy = now, by, why
				ended = append(ended, *g)
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("the connections were not ended, and still work: %w", err)
	}
	var kept []error
	for _, g := range ended {
		if s.Tokens != nil {
			if err := s.Tokens.RevokeGrant(g.ID); err != nil {
				kept = append(kept, fmt.Errorf("connection %s has ended, and the token it is using now works until it runs out: %w", g.ID, err))
			}
		}
		s.record("oauth.disconnected", g.Principal, map[string]string{"client": g.Client, "grant": g.ID, "by": by, "why": why})
	}
	return len(ended), errors.Join(kept...)
}

// FromHost chooses, for EndWhere, the grants of apps published from host,
// or every grant when host is "*". It is the one matcher the Connected apps
// screen and the command line share: each once compared Client.Host with
// the host exactly, so removing app.example.com missed an app admitted
// under a client_id that spelled it APP.example.com.
func FromHost(host string) func(Grant) bool {
	host = strings.ToLower(host)
	return func(g Grant) bool { return host == "*" || (Client{ID: g.Client}).Host() == host }
}

// grantResource is the endpoint a grant was given for: the one it names,
// or the whole interface for a grant made before grants named theirs.
func grantResource(cfg Config, g Grant) string {
	if g.Resource == "" {
		return cfg.Resource()
	}
	return g.Resource
}

// resourceCovered reports whether a resource asked for at the token
// endpoint is one the grant covers (Config.Covers): asking there never
// widens what the person agreed to.
func resourceCovered(cfg Config, g Grant, asked string) bool {
	canon, ok := cfg.CanonicalResource(asked)
	return ok && cfg.Covers(grantResource(cfg, g), canon)
}
