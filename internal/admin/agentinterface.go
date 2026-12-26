// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/a2a"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dpop"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/oauthas"
	"github.com/quilzo/quilzo/internal/sameorigin"
	"github.com/quilzo/quilzo/internal/throttle"
)

// The agent interface, as the admin serves it.
//
// Quilzo is what agents run against: the interface at /mcp is how any of
// them, wherever it runs and whoever made it, reads and changes what Quilzo
// holds, under the same access policy, shield and audit log as a person at
// this screen. An app connects on a person's behalf by OAuth (see
// internal/oauthas): the person signs in here as they always do, agrees to
// what the app may do, and the app gets a token that works at /mcp and
// nowhere else.
//
// Off until an administrator turns it on (mcp.remote). An interface reached
// from outside is a decision, not a default.

// AgentInterface is what the admin needs to serve it.
type AgentInterface struct {
	// Enabled says whether the interface answers at all.
	Enabled func() bool
	// Config is the OAuth configuration; false when the admin's own address
	// (admin.base_url) is not set, so nothing can be advertised and only
	// Quilzo's own tokens are accepted.
	Config func() (oauthas.Config, bool)
	OAuth  *oauthas.Server
	// Build makes the server answering one caller; Called is told about
	// every tool call, for the audit log.
	Build  func(r *http.Request, c *mcp.Caller) (*mcp.Server, error)
	Called func(r *http.Request, c *mcp.Caller, tool, operation string, err *mcp.Error)
	// Limit says whether a caller may make another request now, and if not
	// how long until it may, at every door of the interface: /mcp, a
	// gateway, a browser grant and A2A. Nil limits nothing.
	Limit func(c *mcp.Caller) (bool, time.Duration)
	// Docs is the manual's page about it.
	Docs string
	// Receipt is every call made through one connection, with proofs of
	// inclusion and a signed head: what the person it acted for keeps.
	Receipt func(connection string) ([]byte, error)
	// Offered says whether an integration is offered through the gateway,
	// and Gateway makes the server answering one caller for it.
	Offered func(name string) bool
	Gateway func(r *http.Request, c *mcp.Caller, name string) (*mcp.Server, error)
	// BrowserOffered says a browser grant is offered under a name, and
	// Browser makes the server answering one caller for it: Quilzo's own
	// governed browser, at /mcp/browser/NAME.
	BrowserOffered func(name string) bool
	Browser        func(r *http.Request, c *mcp.Caller, name string) (*mcp.Server, error)
	// Credential accepts an agent credential with its proof in place of a
	// token at a browser grant: the agent, within its sponsor's authority,
	// on the one grant it carries. url is the request's own address, which
	// the proof must name. Nil accepts none.
	Credential func(r *http.Request, token, url, grant string) (auth.Token, error)
	// CredentialKeys is the public half of the key credentials are issued
	// with, as a JSON Web Key Set, for anybody checking one.
	CredentialKeys func() ([]byte, error)
	// Tasks says whether other agents may hand tasks over A2A 1.0, and A2A
	// answers them for one caller.
	Tasks func() bool
	A2A   func(c *mcp.Caller) a2a.Host
}

func (s *Server) interfaceOn() (oauthas.Config, bool, bool) {
	ai := s.Interface
	if ai == nil || ai.Enabled == nil || !ai.Enabled() {
		return oauthas.Config{}, false, false
	}
	if ai.Config == nil {
		return oauthas.Config{}, false, true
	}
	cfg, ok := ai.Config()
	return cfg, ok && ai.OAuth != nil, true
}

// handleMCP is the interface itself.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, on := s.interfaceOn()
	if !on {
		http.NotFound(w, r)
		return
	}
	if s.shieldedOff(w, "mcp") {
		return
	}
	resource, metadata, scope := "", "", ""
	if oauth {
		resource, metadata, scope = cfg.Resource(), cfg.MetadataURL(), oauthas.DefaultScope
	}
	page := s.pageOrigin(r, cfg, oauth)
	e := &mcp.Endpoint{
		Metadata: metadata, DefaultScope: scope, DPoP: dpop.AlgorithmNames(),
		Authenticate: func(r *http.Request, token string) (*mcp.Caller, error) {
			return s.interfaceCaller(r, token, resource)
		},
		Build:      s.Interface.Build,
		Called:     s.Interface.Called,
		Allow:      s.interfaceAllow,
		SameOrigin: func(o string) bool { return sameorigin.Same(o, page) },
	}
	e.ServeHTTP(w, r)
}

// interfaceAllow is the interface's limit on how fast one caller may go.
//
// /mcp had none. The reader token the content API cut off after a burst of
// twenty got two hundred concurrent whole-site exports here, and this is
// the door to model calls and outbound fetches as well, so nothing bounded
// what one credential could make the server do or spend.
func (s *Server) interfaceAllow(_ *http.Request, c *mcp.Caller) (bool, time.Duration) {
	if s.Interface == nil || s.Interface.Limit == nil {
		return true, 0
	}
	return s.Interface.Limit(c)
}

// interfaceCaller authenticates a bearer token at the interface: through
// the same throttle as every other door, with failures told to the shield.
// handleGateway is the governed MCP gateway: a company's MCP server, as
// Quilzo offers it, at /mcp/gateway/NAME. The same tokens and app
// connections as /mcp, which it is part of.
func (s *Server) handleGateway(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, on := s.interfaceOn()
	name := strings.TrimPrefix(r.URL.Path, "/mcp/gateway/")
	if !on || s.Interface.Gateway == nil || s.Interface.Offered == nil || !gatewayName.MatchString(name) || !s.Interface.Offered(name) {
		http.NotFound(w, r)
		return
	}
	if s.shieldedOff(w, "mcp") {
		return
	}
	// Its own metadata, for its own address: a client connecting here was
	// sent to /mcp's, whose resource is not this, which RFC 9728 says it
	// must not use. A token for the interface works here as at /mcp, and
	// one asked for this gateway works here and nowhere else.
	resource, metadata, scope := "", "", ""
	var also []string
	if oauth {
		resource, metadata, scope = cfg.Issuer+"/mcp/gateway/"+name, cfg.MetadataURLAt("/mcp/gateway/"+name), oauthas.DefaultScope
		also = []string{cfg.Resource()}
	}
	page := s.pageOrigin(r, cfg, oauth)
	e := &mcp.Endpoint{
		Metadata: metadata, DefaultScope: scope, DPoP: dpop.AlgorithmNames(),
		Authenticate: func(r *http.Request, token string) (*mcp.Caller, error) {
			return s.interfaceCaller(r, token, resource, also...)
		},
		Build: func(r *http.Request, c *mcp.Caller) (*mcp.Server, error) {
			return s.Interface.Gateway(r, c, name)
		},
		Allow:      s.interfaceAllow,
		SameOrigin: func(o string) bool { return sameorigin.Same(o, page) },
	}
	e.ServeHTTP(w, r)
}

// handleBrowserMCP offers Quilzo's own governed browser to another
// vendor's agent at /mcp/browser/NAME: the same tokens and app
// connections as the rest of the machine interface, one grant a person
// declared, every call checked and recorded, and a press that commits to
// something waiting for a person exactly as a gateway tool does.
func (s *Server) handleBrowserMCP(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, on := s.interfaceOn()
	name := strings.TrimPrefix(r.URL.Path, "/mcp/browser/")
	if !on || s.Interface.Browser == nil || s.Interface.BrowserOffered == nil ||
		!gatewayName.MatchString(name) || !s.Interface.BrowserOffered(name) {
		http.NotFound(w, r)
		return
	}
	if s.shieldedOff(w, "mcp") {
		return
	}
	// Its own metadata, as the gateway's is.
	resource, metadata, scope := "", "", ""
	var also []string
	if oauth {
		resource, metadata, scope = cfg.Issuer+"/mcp/browser/"+name, cfg.MetadataURLAt("/mcp/browser/"+name), oauthas.DefaultScope
		also = []string{cfg.Resource()}
	}
	own, page := s.ownOrigin(r), s.pageOrigin(r, cfg, oauth)
	e := &mcp.Endpoint{
		// DPoP offered in a refusal, as /mcp and the gateway offer it: a
		// key-bound token is taken here too, through interfaceCaller, and a
		// refusal that said "Bearer" alone did not tell its client so.
		Metadata: metadata, DefaultScope: scope, DPoP: dpop.AlgorithmNames(),
		Authenticate: func(r *http.Request, token string) (*mcp.Caller, error) {
			// An agent credential is a compact JWS; a token is not.
			if s.Interface.Credential != nil && strings.Count(token, ".") == 2 && strings.HasPrefix(token, "eyJ") {
				tok, err := s.Interface.Credential(r, token, own+r.URL.Path, name)
				if err != nil {
					if s.Throttle != nil {
						s.Throttle.Fail(throttle.Subject{Source: sourceOf(r)})
					}
					return nil, err
				}
				return &mcp.Caller{Principal: tok.Principal, Client: tok.Client, Data: tok}, nil
			}
			return s.interfaceCaller(r, token, resource, also...)
		},
		Build: func(r *http.Request, c *mcp.Caller) (*mcp.Server, error) {
			return s.Interface.Browser(r, c, name)
		},
		Allow:      s.interfaceAllow,
		SameOrigin: func(o string) bool { return sameorigin.Same(o, page) },
	}
	e.ServeHTTP(w, r)
}

// handleA2A takes tasks from other agents, over A2A 1.0: the same tokens
// and app connections as /mcp.
func (s *Server) handleA2A(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, on := s.interfaceOn()
	if !on || s.Interface.A2A == nil || s.Interface.Tasks == nil || !s.Interface.Tasks() {
		http.NotFound(w, r)
		return
	}
	if s.shieldedOff(w, "mcp") {
		return
	}
	// By Origin alone, as the transport has it at /mcp (mcp.Endpoint): a
	// request with none is not a page's, and a page's is this admin's
	// (pageOrigin).
	if !sameorigin.Check(r, s.pageOrigin(r, cfg, oauth), sameorigin.Policy{OriginOnly: true, Missing: true}) {
		http.Error(w, "not from another site's page", http.StatusForbidden)
		return
	}
	resource := ""
	if oauth {
		resource = cfg.Resource()
	}
	token, _ := authzToken(r)
	extra := ""
	if oauth {
		extra = `, resource_metadata="` + cfg.MetadataURL() + `"`
	}
	if token == "" || len(r.Header.Values("Authorization")) != 1 || r.URL.Query().Has("access_token") {
		tokenChallenge(w, extra, nil)
		http.Error(w, "a bearer token in the Authorization header", http.StatusUnauthorized)
		return
	}
	c, err := s.interfaceCaller(r, token, resource)
	if err != nil {
		tokenChallenge(w, "", err)
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	if ok, wait := s.interfaceAllow(r, c); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait/time.Second)+1))
		http.Error(w, "too many requests with this token", http.StatusTooManyRequests)
		return
	}
	s.Interface.A2A(c).Serve(w, r)
}

// gatewayName is the name a gateway or a browser grant is reached by, one
// rule with the authorization server's, which takes their addresses as
// resources (oauthas.Endpoint).
var gatewayName = oauthas.EndpointName

func (s *Server) interfaceCaller(r *http.Request, token, resource string, also ...string) (*mcp.Caller, error) {
	if s.ReloadTokens != nil {
		s.ReloadTokens()
	}
	// And the credentials as they are stored now, as every screen re-reads
	// them (storedTokens).
	//
	// ReloadTokens alone was not enough. It keeps current the store the
	// server was started with, which the content API reads, but the first
	// screen anybody opens runs refresh, which takes a copy read from disk as
	// s.Tokens, and nothing kept that copy current here. So a token issued on
	// the command line was "no such token" at /mcp, and a token revoked there
	// kept working at /mcp, until somebody happened to open a screen.
	toks := s.storedTokens()
	if toks == nil {
		return nil, errors.New("no token store")
	}
	// The throttle refuses failures, not the address: a throttled request is
	// still authenticated, and a valid token is let through, as at the
	// content API and the screens (see requireAuth).
	//
	// This refused before looking. Every client behind one address (a NAT,
	// an office proxy, Docker's port publishing) shares its count, so six
	// bad tokens from one of them and a valid token from any other was
	// "too many failed attempts from this address" for up to fifteen
	// minutes. Found on the reference stack, where every client is one
	// address.
	sub := throttle.Subject{Source: sourceOf(r)}
	var throttled *throttle.Decision
	if s.Throttle != nil {
		if d := s.Throttle.Check(sub); !d.Allowed {
			throttled = &d
		}
	}
	var tok *auth.Token
	var err error
	if _, scheme := authzToken(r); scheme == "DPoP" {
		// A token bound to a key, with the proof that this request was made
		// by the key: checked before the token is looked at, so a request
		// with a stolen token and no key costs a signature check, and spent
		// once the token is accepted, as proofOf says why.
		var proof dpop.Proof
		if proof, err = s.proofOf(r, token); err == nil {
			if tok, err = toks.AuthenticateProved(token, resource, proof.Thumbprint, time.Now(), also...); err == nil {
				err = s.proofs.Spend(proof, time.Now())
			}
		}
	} else {
		tok, err = toks.AuthenticateFor(token, resource, time.Now(), also...)
	}
	if err != nil {
		if s.OnBadToken != nil {
			s.OnBadToken(r, token, err)
		}
		// A real credential refused during a lockdown is told so, with
		// when it ends, and is not counted: it guessed nothing, as the
		// content API and the screens already answer it. Counted, a
		// client polling with a token made before the lockdown throttled
		// its own address within six calls, and was told "too many
		// failed attempts from this address" from then on.
		if errors.Is(err, auth.ErrLockedDown) {
			return nil, err
		}
		// Refused for trying too often, and not counted again: the
		// address is already being slowed down.
		if throttled != nil {
			return nil, errors.New("too many failed attempts from this address. " + throttled.Why)
		}
		if s.Throttle != nil {
			if d, alert := s.Throttle.Fail(sub); alert && s.OnAuthFailure != nil {
				s.OnAuthFailure(sub.Source, d.Failures)
			}
		}
		if errors.Is(err, auth.ErrStepUp) {
			return nil, errors.New("this session must confirm it is its person first: sign in to the admin")
		}
		return nil, err
	}
	if s.Throttle != nil {
		s.Throttle.Succeed(throttle.Subject{Principal: tok.Principal})
	}
	// A person's sign-in session carried here is idle as it is at the
	// screens (IdleEnded): it never was, so a session nobody used lasted
	// at /mcp for the whole of session.max.
	if s.IdleEnded(r, tok) {
		return nil, errors.New("this session was signed out after a while unused; sign in again")
	}
	if s.OnTokenUsed != nil {
		s.OnTokenUsed(*tok)
	}
	return &mcp.Caller{Principal: tok.Principal, Client: tok.Client, Data: *tok}, nil
}

// storedTokens is the credential store as it is stored now, for a door
// that decides by a token alone: read as refresh reads it, and kept by the
// request that asked rather than put in s.Tokens.
//
// /mcp and the token exchange ran refresh, which puts what it read in
// s.Tokens, the field every other request reads. An MCP client calls several
// tools at once, so each call wrote what the others were reading, a data
// race; and an exchange could mint its token into one copy and save the copy
// a request beside it had put in its place, which lacked the token.
func (s *Server) storedTokens() *auth.TokenStore {
	if s.Reload != nil {
		if _, toks, err := s.Reload(); err == nil && toks != nil {
			return toks
		}
	}
	return s.Tokens
}

// storedRules is the access rules and the credentials as they are stored
// now, read once, for a door that decides by a token alone and also asks
// who its person is (IdleEnded): storedTokens, with the rules beside it.
// Either falls back to what this server holds when it cannot be read, as
// storedTokens does.
func (s *Server) storedRules() (*auth.Policy, *auth.TokenStore) {
	var pol *auth.Policy
	var toks *auth.TokenStore
	if s.Reload != nil {
		if p, t, err := s.Reload(); err == nil {
			pol, toks = p, t
		}
	}
	if pol == nil {
		pol = s.Policy
	}
	if toks == nil {
		toks = s.Tokens
	}
	return pol, toks
}

// OwnOrigin is this admin's origin as the request reached it (ownOrigin),
// for the content API it mounts, which takes the session cookie from this
// admin's own pages and must agree with them which those are.
func (s *Server) OwnOrigin(r *http.Request) string { return s.ownOrigin(r) }

// ownOrigin is this admin's origin as the request reached it.
func (s *Server) ownOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || s.behindTLSProxy() {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// pageOrigin is the origin of the pages the agent interface takes requests
// from: the admin's own address as admin.base_url names it, which is the
// OAuth issuer, and only when it is not set the address the request
// reached (ownOrigin).
//
// Every door of the interface took its origin from the Host header alone,
// with the issuer beside it. A page on a name pointed at this machine (DNS
// rebinding) sends that name as both Host and Origin, so it was the
// admin's own page, and the transport's one check against rebinding let
// it through, although base_url said where the admin really is.
func (s *Server) pageOrigin(r *http.Request, cfg oauthas.Config, oauth bool) string {
	if oauth {
		return cfg.Issuer
	}
	return s.ownOrigin(r)
}

func writeMetadata(w http.ResponseWriter, r *http.Request, doc map[string]any) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_ = json.NewEncoder(w).Encode(doc)
}

// handleResourceMetadata is the RFC 9728 document of the interface, and of
// each gateway and browser grant it offers, at its own address.
func (s *Server) handleResourceMetadata(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, _ := s.interfaceOn()
	if !oauth {
		http.NotFound(w, r)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/.well-known/oauth-protected-resource")
	if path == "" {
		path = "/mcp"
	}
	offered := path == "/mcp"
	if name, ok := strings.CutPrefix(path, "/mcp/gateway/"); ok {
		offered = s.Interface.Gateway != nil && s.Interface.Offered != nil && s.Interface.Offered(name)
	}
	if name, ok := strings.CutPrefix(path, "/mcp/browser/"); ok {
		offered = s.Interface.Browser != nil && s.Interface.BrowserOffered != nil && s.Interface.BrowserOffered(name)
	}
	if !offered || !oauthas.Endpoint(path) {
		http.NotFound(w, r)
		return
	}
	writeMetadata(w, r, cfg.ResourceMetadataAt(path, s.Interface.Docs))
}

// handleServerMetadata is the authorization server's RFC 8414 document.
func (s *Server) handleServerMetadata(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, _ := s.interfaceOn()
	if !oauth {
		http.NotFound(w, r)
		return
	}
	writeMetadata(w, r, cfg.AuthorizationMetadata(s.Interface.Docs))
}

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	if _, oauth, _ := s.interfaceOn(); !oauth {
		http.NotFound(w, r)
		return
	}
	// Under the shield with the machine interface it exists for: a token
	// minted while the interface is off is a credential that starts working
	// the moment the shield lifts, and issuing one then is quietly defying
	// the switch. Revoking stays open, as ending things should.
	if s.shieldedOff(w, "mcp") {
		return
	}
	s.Interface.OAuth.Token(w, r)
}

func (s *Server) handleOAuthRevoke(w http.ResponseWriter, r *http.Request) {
	if _, oauth, _ := s.interfaceOn(); !oauth {
		http.NotFound(w, r)
		return
	}
	s.Interface.OAuth.Revoke(w, r)
}

// The page a person returns to after signing in, when they were on their
// way to agree to an app. Only that page: a cookie that could send somebody
// anywhere after sign-in would be an open redirect with a session attached.
const nextCookie = "quilzo_next"

func validNext(p string) bool {
	return strings.HasPrefix(p, "/oauth/authorize?") && len(p) <= 4096 &&
		!strings.ContainsAny(p, "\\\r\n")
}

// authorizeAgain is where to send somebody back to, rebuilt from a request
// validNext accepted: the path is this program's own and only the query is
// carried over, so the redirect stays on this origin whatever it held.
func authorizeAgain(p string) string {
	return "/oauth/authorize?" + strings.TrimPrefix(p, "/oauth/authorize?")
}

func (s *Server) rememberNext(w http.ResponseWriter, r *http.Request, p string) {
	if !validNext(p) {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: nextCookie, Value: base64.RawURLEncoding.EncodeToString([]byte(p)),
		Path: "/", MaxAge: 600, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || s.behindTLSProxy()})
}

// takeNext returns, once, where a person who just signed in was going.
func (s *Server) takeNext(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(nextCookie)
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{Name: nextCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || s.behindTLSProxy()})
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || !validNext(string(b)) {
		return ""
	}
	return string(b)
}

// roleActions are the actions each scope's role is checked with.
var roleActions = map[auth.Role]auth.Action{
	auth.RoleReader: auth.ActView, auth.RoleAuthor: auth.ActEditDraft,
	auth.RolePublisher: auth.ActPublish, auth.RoleAdmin: auth.ActGrant,
}

// scopesFor are the scopes a person may give an app: what their role
// reaches across the whole site, and what the credential they signed in
// with reaches. An app is never given more than the person.
func (s *Server) scopesFor(p principal) []string {
	var out []string
	for _, sc := range oauthas.Scopes {
		act := roleActions[sc.Role]
		if s.Policy == nil || !s.Policy.Evaluate(p.Name, act, "/").Allowed {
			continue
		}
		if auth.CheckCredential(p.Role, p.Scope, p.Limits, act, "/") != nil {
			continue
		}
		out = append(out, sc.Name)
	}
	return out
}

// vouched reports whether this session was proved by a passkey or single
// sign-on, which is what a lockdown lets through.
func (s *Server) vouched(p principal) bool {
	if s.Tokens == nil {
		return false
	}
	for _, t := range s.Tokens.Snapshot() {
		if t.ID == p.TokenID {
			return t.Session
		}
	}
	return false
}

type scopeChoice struct {
	Name, What string
	Offered    bool
}

// handleAuthorize is where a person agrees, or does not, to an app.
func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	cfg, oauth, _ := s.interfaceOn()
	if !oauth {
		http.NotFound(w, r)
		return
	}
	// As the token endpoint: no new consents while the interface is off.
	if s.shieldedOff(w, "mcp") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method == http.MethodGet {
		if _, err := s.authenticate(r); err != nil {
			// The session cookie is SameSite=Strict, so somebody arriving
			// from the app's site looks signed out even when they are not.
			// One hop through this page is a navigation from this site,
			// which carries it.
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				s.render(w, r, "signin.html", map[string]any{"Title": "Sign in",
					"Continue": ssoProviderRow{Label: "the app's request", Href: r.URL.RequestURI()}})
				return
			}
			s.rememberNext(w, r, r.URL.RequestURI())
		}
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Here now, so the way back is spent: it must not send them here again
	// from the next page they open.
	s.takeNext(w, r)
	ai := s.Interface
	page := func(status int, data map[string]any) {
		data["Title"] = "Connect an app"
		data["Principal"] = p
		data["Status"] = status
		s.render(w, r, "oauth.html", data)
	}
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			page(http.StatusBadRequest, map[string]any{"Mode": "error", "Why": "The form could not be read."})
			return
		}
		pend, err := ai.OAuth.Take(r.PostForm.Get("request"), p.Name)
		if err != nil {
			page(http.StatusBadRequest, map[string]any{"Mode": "error", "Why": err.Error()})
			return
		}
		to := ""
		if r.PostForm.Get("decision") == "allow" {
			allowed := map[string]bool{}
			for _, n := range s.scopesFor(p) {
				allowed[n] = true
			}
			var chosen []string
			for _, n := range pend.Request.Scopes {
				if allowed[n] && slices.Contains(r.PostForm["scope"], n) {
					chosen = append(chosen, n)
				}
			}
			if len(chosen) == 0 {
				to = ai.OAuth.Deny(pend)
			} else if to, err = ai.OAuth.Approve(pend, chosen, s.vouched(p)); err != nil {
				page(http.StatusServiceUnavailable, map[string]any{"Mode": "error", "Why": err.Error()})
				return
			}
		} else {
			to = ai.OAuth.Deny(pend)
		}
		// Not a redirect: the admin's policy allows forms to submit only to
		// this site, and a browser holds every hop of a submission to that.
		page(http.StatusOK, map[string]any{"Mode": "onward", "Onward": to, "Refresh": "0;url=" + to,
			"Host": hostOf(pend.Request.RedirectURI)})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}

	req, err := ai.OAuth.Parse(r.Context(), r.URL.Query())
	var re *oauthas.RedirectError
	var na *oauthas.NotAllowed
	switch {
	case errors.As(err, &re):
		// The return address was proved before anything was found wrong,
		// so the app is told there, as OAuth expects.
		http.Redirect(w, r, oauthas.ErrorRedirect(re, cfg.Issuer), http.StatusSeeOther)
		return
	case errors.As(err, &na):
		page(http.StatusForbidden, map[string]any{"Mode": "notallowed", "Host": na.Host,
			"CanAllow": s.Policy != nil && s.Policy.Evaluate(p.Name, auth.ActGrant, "/").Allowed &&
				auth.CheckCredential(p.Role, p.Scope, p.Limits, auth.ActGrant, "/") == nil,
			"Return": r.URL.RequestURI()})
		return
	case err != nil:
		page(http.StatusBadRequest, map[string]any{"Mode": "error", "Why": err.Error()})
		return
	}
	if (p.Scope != "" && p.Scope != "/") || !p.Limits.Empty() {
		page(http.StatusForbidden, map[string]any{"Mode": "error", "Why": "You signed in with a credential limited to part of the site. " +
			"Sign in with your passkey or single sign-on to connect an app."})
		return
	}
	offered := map[string]bool{}
	for _, n := range s.scopesFor(p) {
		offered[n] = true
	}
	var choices []scopeChoice
	someOffered := false
	for _, n := range req.Scopes {
		for _, sc := range oauthas.Scopes {
			if sc.Name == n {
				choices = append(choices, scopeChoice{Name: n, What: sc.What, Offered: offered[n]})
				someOffered = someOffered || offered[n]
			}
		}
	}
	if !someOffered {
		page(http.StatusForbidden, map[string]any{"Mode": "error", "Why": "The app asks for access you do not have yourself, so you cannot give it."})
		return
	}
	pend, err := ai.OAuth.Hold(req, p.Name)
	if err != nil {
		page(http.StatusServiceUnavailable, map[string]any{"Mode": "error", "Why": err.Error()})
		return
	}
	redirect, _ := url.Parse(req.RedirectURI)
	page(http.StatusOK, map[string]any{"Mode": "consent", "Request": pend.ID, "App": req.Client,
		"Publisher": req.Client.Host(), "Returns": redirect.Host,
		"Local":   redirect.Scheme == "http" && oauthas.Loopback(redirect.Hostname()),
		"Choices": choices, "Resource": req.Resource})
}

func (s *Server) saveTokens() {
	if s.SaveTokens != nil && s.Tokens != nil {
		_ = s.SaveTokens(s.Tokens)
	}
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return ""
}

type appRow struct {
	oauthas.Grant
	Mine bool
}

// handleApps lists the apps connected on a person's behalf, and for an
// administrator everybody's, with what may connect.
func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	cfg, oauth, on := s.interfaceOn()
	admin := s.Policy != nil && s.Policy.Evaluate(p.Name, auth.ActGrant, "/").Allowed &&
		auth.CheckCredential(p.Role, p.Scope, p.Limits, auth.ActGrant, "/") == nil
	data := map[string]any{"Nav": "apps", "Title": "Connected apps", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"On": on, "OAuth": oauth, "Admin": admin}
	if s.Interface != nil {
		data["Docs"] = s.Interface.Docs
		data["Receipts"] = s.Interface.Receipt != nil
	}
	if on {
		if oauth {
			data["Endpoint"] = cfg.Resource()
		} else {
			data["Endpoint"] = s.ownOrigin(r) + "/mcp"
		}
	}
	if s.Interface != nil && s.Interface.OAuth != nil {
		grants, err := s.Interface.OAuth.Store.Grants()
		if err != nil {
			data["Error"] = err.Error()
		}
		now := time.Now()
		var rows []appRow
		for _, g := range grants {
			if !g.Live(now) || (!admin && g.Principal != p.Name) {
				continue
			}
			rows = append(rows, appRow{Grant: g, Mine: g.Principal == p.Name})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Created.After(rows[j].Created) })
		data["Apps"] = rows
		if admin {
			clients, hosts, err := s.Interface.OAuth.Store.Clients()
			if err != nil {
				data["Error"] = err.Error()
			}
			data["Registered"], data["Hosts"] = clients, hosts
		}
	}
	s.render(w, r, "apps.html", data)
}

// handleAppsReceipt gives a connection's receipt to the person it acted
// for, or to an administrator: a file to keep, which checks anywhere with
// the store's published keys.
func (s *Server) handleAppsReceipt(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if s.Interface == nil || s.Interface.OAuth == nil || s.Interface.Receipt == nil {
		http.NotFound(w, r)
		return
	}
	id := r.URL.Query().Get("id")
	grants, err := s.Interface.OAuth.Store.Grants()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	admin := s.Policy != nil && s.Policy.Evaluate(p.Name, auth.ActGrant, "/").Allowed &&
		auth.CheckCredential(p.Role, p.Scope, p.Limits, auth.ActGrant, "/") == nil
	var found *oauthas.Grant
	for i := range grants {
		if grants[i].ID == id && (admin || grants[i].Principal == p.Name) {
			found = &grants[i]
		}
	}
	// Somebody else's connection and no connection at all look the same.
	if found == nil {
		http.Redirect(w, r, "/apps?e="+url.QueryEscape("no connection of yours has that id"), http.StatusSeeOther)
		return
	}
	body, err := s.Interface.Receipt(found.ID)
	if err != nil {
		http.Redirect(w, r, "/apps?e="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if s.Audit != nil {
		s.Audit("oauth.receipt", "/apps", map[string]string{"by": p.Name, "grant": found.ID, "client": found.Client})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="receipt-`+found.ID+`.json"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// handleAppsAct changes connected apps: disconnecting one's own (or, for an
// administrator, anybody's), and what may connect.
func (s *Server) handleAppsAct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if s.Interface == nil || s.Interface.OAuth == nil {
		http.NotFound(w, r)
		return
	}
	oa := s.Interface.OAuth
	back := func(e, m string) {
		v := url.Values{}
		if e != "" {
			v.Set("e", e)
		}
		if m != "" {
			v.Set("m", m)
		}
		http.Redirect(w, r, "/apps?"+v.Encode(), http.StatusSeeOther)
	}
	action := r.FormValue("action")
	if action == "disconnect" {
		id := r.FormValue("grant")
		grants, err := oa.Store.Grants()
		if err != nil {
			back(err.Error(), "")
			return
		}
		for _, g := range grants {
			if g.ID != id {
				continue
			}
			if g.Principal != p.Name && !s.can(w, r, p, auth.ActGrant, "/") {
				return
			}
			if err := oa.End(id, p.Name, "disconnected on the Connected apps screen"); err != nil {
				back(err.Error(), "")
				return
			}
			s.saveTokens()
			back("", g.ClientName+" is disconnected. Its tokens stopped working at once.")
			return
		}
		back("No such connection.", "")
		return
	}
	// Everything else decides what may connect at all.
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	switch action {
	case "allow-host", "remove-host":
		host := strings.ToLower(strings.TrimSpace(r.FormValue("host")))
		if err := oauthas.CheckHost(host); err != nil {
			back(err.Error(), "")
			return
		}
		err := oa.Store.ChangeClients(func(_ *[]oauthas.Client, hosts *[]string) error {
			var keep []string
			for _, h := range *hosts {
				if h != host {
					keep = append(keep, h)
				}
			}
			if action == "allow-host" {
				keep = append(keep, host)
			}
			sort.Strings(keep)
			*hosts = keep
			return nil
		})
		if err != nil {
			back(err.Error(), "")
			return
		}
		oa.Directory.Forget()
		s.audit("oauth."+action, "/", map[string]string{"by": p.Name, "host": host})
		if ret := r.FormValue("return"); action == "allow-host" && validNext(ret) {
			http.Redirect(w, r, authorizeAgain(ret), http.StatusSeeOther)
			return
		}
		if action == "allow-host" {
			back("", "Apps from "+host+" may now ask people to connect.")
			return
		}
		n, err := oa.EndWhere(oauthas.FromHost(host), p.Name, "apps from "+host+" are no longer allowed")
		s.saveTokens()
		if err != nil {
			back("Apps from "+host+" can no longer connect, but "+err.Error(), "")
			return
		}
		back("", "Apps from "+host+" can no longer connect, and "+countOf(n, "connection", "connections")+" from there ended.")
	case "register":
		redirects := strings.Fields(r.FormValue("redirects"))
		c, err := oauthas.NewRegistered(r.FormValue("name"), redirects, p.Name, time.Now())
		if err != nil {
			back(err.Error(), "")
			return
		}
		if err := oa.Store.ChangeClients(func(cs *[]oauthas.Client, _ *[]string) error {
			if len(*cs) >= 200 {
				return errors.New("200 registered apps is the limit")
			}
			*cs = append(*cs, c)
			return nil
		}); err != nil {
			back(err.Error(), "")
			return
		}
		s.audit("oauth.app-registered", "/", map[string]string{"by": p.Name, "client": c.ID, "app": c.Name,
			"redirects": strings.Join(redirects, " ")})
		back("", "Registered "+c.Name+". Its client_id is "+c.ID+".")
	case "unregister":
		id := r.FormValue("client")
		removed := false
		err := oa.Store.ChangeClients(func(cs *[]oauthas.Client, _ *[]string) error {
			var keep []oauthas.Client
			for _, c := range *cs {
				if c.ID == id {
					removed = true
					continue
				}
				keep = append(keep, c)
			}
			*cs = keep
			return nil
		})
		if err != nil {
			back("The app could not be removed: "+err.Error(), "")
			return
		}
		if !removed {
			back("No such app.", "")
			return
		}
		s.audit("oauth.app-removed", "/", map[string]string{"by": p.Name, "client": id})
		n, err := oa.EndWhere(func(g oauthas.Grant) bool { return g.Client == id }, p.Name, "the app was removed from the register")
		s.saveTokens()
		if err != nil {
			back("The app was removed, but "+err.Error(), "")
			return
		}
		back("", "Removed, and "+countOf(n, "connection", "connections")+" ended.")
	default:
		back("That is not something this screen does.", "")
	}
}

// handleCredentialKeys publishes the public keys agent credentials are
// issued with, so anybody can check one: /.well-known/agent-credentials.json.
func (s *Server) handleCredentialKeys(w http.ResponseWriter, r *http.Request) {
	if s.Interface == nil || s.Interface.CredentialKeys == nil {
		http.NotFound(w, r)
		return
	}
	b, err := s.Interface.CredentialKeys()
	if err != nil {
		http.Error(w, "the keys could not be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/jwk-set+json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(b)
}
