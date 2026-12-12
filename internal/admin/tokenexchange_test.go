// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dpop"
	"github.com/quilzo/quilzo/internal/federate"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/oidc"
)

func programKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := dpop.PublicJWK(&k.PublicKey)
	thumb, _ := dpop.Thumbprint(pub)
	return k, thumb
}

func proved(t *testing.T, key *ecdsa.PrivateKey, method, url, token string) string {
	t.Helper()
	p, err := dpop.Prove(key, method, url, token, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A token bound to a key works at the agent interface only with a fresh
// proof by that key, once, and nowhere as a bearer token.
func TestABoundTokenNeedsAProofByItsKey(t *testing.T) {
	r := newIfaceRig(t)
	key, thumb := programKey(t)
	secret, tok, err := r.srv.Tokens.IssueSession("program", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.srv.Tokens.BindKey(tok.ID, thumb); err != nil {
		t.Fatal(err)
	}
	if w := r.mcpCall(t, secret); w.Code != http.StatusUnauthorized ||
		!strings.Contains(strings.Join(w.Header().Values("WWW-Authenticate"), " "), "DPoP") {
		t.Fatalf("a bound token worked as a bearer token: %d %v", w.Code, w.Header())
	}
	call := func(proof string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"quilzo_read","arguments":{"operation":"whoami"},` +
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", "quilzo_read")
		req.Header.Set("Authorization", "DPoP "+secret)
		req.Header.Set("DPoP", proof)
		w := httptest.NewRecorder()
		r.srv.Handler().ServeHTTP(w, req)
		return w
	}
	good := proved(t, key, "POST", "http://example.com/mcp", secret)
	if w := call(good); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "you are editor") {
		t.Fatalf("a bound token with its proof was refused: %d %s", w.Code, w.Body)
	}
	if w := call(good); w.Code != http.StatusUnauthorized {
		t.Error("a proof was used twice")
	}
	other, _ := programKey(t)
	if w := call(proved(t, other, "POST", "http://example.com/mcp", secret)); w.Code != http.StatusUnauthorized {
		t.Error("another key's proof was accepted")
	}
	if w := call(proved(t, key, "POST", "http://example.com/a2a", secret)); w.Code != http.StatusUnauthorized {
		t.Error("a proof for another address was accepted")
	}
	if w := get(t, r.srv, "/today", secret); w.Code == http.StatusOK {
		t.Error("a bound token opened the admin")
	}
}

func exchange(t *testing.T, srv *Server, form url.Values, proof string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/token/exchange", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if proof != "" {
		req.Header.Set("DPoP", proof)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

// A token is exchanged for a narrower one that lasts minutes, bound to the
// key that proved when one did; it never widens.
func TestATokenIsExchangedForANarrowerShortOne(t *testing.T) {
	srv, token := tokenSignIn(t)
	form := url.Values{"grant_type": {grantTokenExchange}, "subject_token": {token},
		"subject_token_type": {typeAccessToken}, "scope": {"reader"}, "resource": {"/about"}}
	w := exchange(t, srv, form, "")
	var got exchangeAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got.TokenType != "Bearer" || got.ExpiresIn > int64(auth.DefaultSessionTTL/time.Second) || got.IssuedTokenType != typeAccessToken {
		t.Errorf("%+v", got)
	}
	short, err := srv.Tokens.Authenticate(got.AccessToken, time.Now())
	if err != nil || short.Role != auth.RoleReader || short.Resource != "/about" {
		t.Fatalf("%+v %v", short, err)
	}
	key, thumb := programKey(t)
	w = exchange(t, srv, form, proved(t, key, "POST", "http://example.com/token/exchange", ""))
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.TokenType != "DPoP" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, err := srv.Tokens.Authenticate(got.AccessToken, time.Now()); !errors.Is(err, auth.ErrKeyBound) {
		t.Errorf("the bound session worked as a bearer token: %v", err)
	}
	if _, err := srv.Tokens.AuthenticateProved(got.AccessToken, "", thumb, time.Now()); err != nil {
		t.Errorf("the bound session does not answer to its key: %v", err)
	}
	form.Set("scope", "admin")
	reader := url.Values{"grant_type": {grantTokenExchange}, "subject_token": {short.ID}, "subject_token_type": {typeAccessToken}}
	if w := exchange(t, srv, reader, ""); w.Code == http.StatusOK {
		t.Error("something that is not a token was exchanged")
	}
	if w := exchange(t, srv, url.Values{"grant_type": {"password"}}, ""); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "unsupported_grant_type") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

type oneRSA struct{ k crypto.PublicKey }

func (k oneRSA) Key(string) (crypto.PublicKey, error) { return k.k, nil }

// A CI job's identity token, from an issuer and repository a trust names,
// is exchanged for a token the trust says it may have, once.
func TestACIJobExchangesItsIdentityToken(t *testing.T) {
	srv, _ := setup(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv.Federation = &Federation{
		Trusts: func() ([]federate.Trust, error) {
			return []federate.Trust{{Name: "docs-ci", Issuer: federate.GitHub, Audience: "https://admin.example",
				Claims: map[string]string{"repository": "octo/docs"}, Principal: "ci:docs", Role: auth.RoleAuthor,
				Resource: "/docs", TTL: "15m"}}, nil
		},
		Keys: func(context.Context, string) (oidc.KeySource, []oidc.Algorithm, error) {
			return oneRSA{&key.PublicKey}, []oidc.Algorithm{oidc.RS256}, nil
		},
	}
	now := time.Now()
	n := 0
	sign := func(repo string) string {
		n++
		h, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT"})
		c, _ := json.Marshal(map[string]any{"iss": federate.GitHub, "aud": "https://admin.example",
			"repository": repo, "ref": "refs/heads/main", "run_id": "42", "jti": "j-" + repo + string(rune('a'+n)),
			"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(5 * time.Minute).Unix()})
		in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
		sum := sha256.Sum256([]byte(in))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		return in + "." + base64.RawURLEncoding.EncodeToString(sig)
	}
	form := func(assertion string) url.Values {
		return url.Values{"grant_type": {grantTokenExchange}, "subject_token": {assertion}, "subject_token_type": {typeIDToken}}
	}
	job := sign("octo/docs")
	w := exchange(t, srv, form(job), "")
	var got exchangeAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	tok, err := srv.Tokens.Authenticate(got.AccessToken, time.Now())
	if err != nil || tok.Principal != "ci:docs" || tok.Role != auth.RoleAuthor || tok.Resource != "/docs" ||
		got.ExpiresIn > 15*60 || !strings.Contains(tok.Name, "run 42") {
		t.Fatalf("%+v %+v %v", got, tok, err)
	}
	if w := exchange(t, srv, form(job), ""); w.Code != http.StatusBadRequest {
		t.Error("a job's token was exchanged twice")
	}
	if w := exchange(t, srv, form(sign("octo/payroll")), ""); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "invalid_grant") {
		t.Errorf("another repository's job was admitted: %d %s", w.Code, w.Body)
	}
	wide := form(sign("octo/docs-wide"))
	wide.Set("subject_token", sign("octo/docs"))
	wide.Set("resource", "/legal")
	if w := exchange(t, srv, wide, ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_target") {
		t.Errorf("a job reached outside its trust: %d %s", w.Code, w.Body)
	}
}

// Authorization schemes are case-insensitive (RFC 9110 section 11.1). The
// admin matched "Bearer " and "DPoP " exactly, so a client that wrote
// "dpop" with a fresh proof was sent down the bearer path and refused as
// key-bound, a refusal the throttle counted against its address and the
// shield was told of as a bad token; "bearer" at /a2a or an admin page was a
// 401 the same way.
func TestTheAuthorizationSchemeIsReadInAnyCase(t *testing.T) {
	r := newIfaceRig(t)
	var bad []string
	r.srv.OnBadToken = func(_ *http.Request, _ string, err error) { bad = append(bad, err.Error()) }
	key, thumb := programKey(t)
	secret, tok, err := r.srv.Tokens.IssueSession("program", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.srv.Tokens.BindKey(tok.ID, thumb); err != nil {
		t.Fatal(err)
	}
	call := func(authorization, proof string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"quilzo_read","arguments":{"operation":"whoami"},` +
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", "quilzo_read")
		req.Header.Set("Authorization", authorization)
		if proof != "" {
			req.Header.Set("DPoP", proof)
		}
		w := httptest.NewRecorder()
		r.srv.Handler().ServeHTTP(w, req)
		return w
	}
	for _, scheme := range []string{"DPoP", "dpop", "DPOP"} {
		w := call(scheme+" "+secret, proved(t, key, "POST", "http://example.com/mcp", secret))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "you are editor") {
			t.Errorf("scheme %q: %d %s", scheme, w.Code, w.Body)
		}
	}
	for _, scheme := range []string{"bearer", "BEARER"} {
		if w := call(scheme+" "+r.token, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "you are editor") {
			t.Errorf("scheme %q at /mcp: %d %s", scheme, w.Code, w.Body)
		}
		req := httptest.NewRequest(http.MethodGet, "/today", nil)
		req.Header.Set("Authorization", scheme+" "+r.token)
		w := httptest.NewRecorder()
		r.srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("scheme %q at an admin page: %d", scheme, w.Code)
		}
	}
	if len(bad) != 0 {
		t.Errorf("counted as bad tokens: %v", bad)
	}
}

// Anybody can make a valid DPoP proof with a key of their own, and the
// proofs remembered against replay are bounded. A proof was remembered
// before the token it came with was looked at, so proofs sent with tokens
// that were refused, at /mcp or at the token exchange, filled the bound,
// and from then on every key-bound client's fresh proof was refused as used
// before. A proof is spent only once its token is accepted, and is still
// good once.
func TestRefusedTokensCannotFillTheProofsRemembered(t *testing.T) {
	r := newIfaceRig(t)
	r.srv.Throttle = nil
	r.srv.proofs = dpop.NewReplays(4)
	key, thumb := programKey(t)
	secret, tok, err := r.srv.Tokens.IssueSession("program", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.srv.Tokens.BindKey(tok.ID, thumb); err != nil {
		t.Fatal(err)
	}
	parent, _, err := r.srv.Tokens.Issue("cli", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	call := func(token, proof string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"quilzo_read","arguments":{"operation":"whoami"},` +
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", "quilzo_read")
		req.Header.Set("Authorization", "DPoP "+token)
		req.Header.Set("DPoP", proof)
		w := httptest.NewRecorder()
		r.srv.Handler().ServeHTTP(w, req)
		return w
	}
	form := func(subject string) url.Values {
		return url.Values{"grant_type": {grantTokenExchange}, "subject_token": {subject},
			"subject_token_type": {typeAccessToken}, "scope": {"reader"}}
	}
	for i := 0; i < 8; i++ {
		junk, _ := programKey(t)
		bogus := "qz_" + strings.Repeat(string(rune('a'+i)), 52)
		if w := call(bogus, proved(t, junk, "POST", "http://example.com/mcp", bogus)); w.Code != http.StatusUnauthorized {
			t.Fatalf("a token nobody issued: %d", w.Code)
		}
		if w := exchange(t, r.srv, form(bogus), proved(t, junk, "POST", "http://example.com/token/exchange", "")); w.Code != http.StatusBadRequest {
			t.Fatalf("a token nobody issued was exchanged: %d", w.Code)
		}
	}
	good := proved(t, key, "POST", "http://example.com/mcp", secret)
	if w := call(secret, good); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "you are editor") {
		t.Errorf("the program's own fresh proof, after proofs sent with refused tokens: %d %s", w.Code, w.Body)
	}
	if w := call(secret, good); w.Code != http.StatusUnauthorized {
		t.Error("a proof was used twice at /mcp")
	}
	proof := proved(t, key, "POST", "http://example.com/token/exchange", "")
	if w := exchange(t, r.srv, form(parent), proof); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"DPoP"`) {
		t.Errorf("an exchange with a fresh proof, after proofs sent with refused tokens: %d %s", w.Code, w.Body)
	}
	before := len(r.srv.Tokens.Snapshot())
	if w := exchange(t, r.srv, form(parent), proof); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_dpop_proof") {
		t.Errorf("a proof was used twice at the token exchange: %d %s", w.Code, w.Body)
	}
	for _, x := range r.srv.Tokens.Snapshot()[before:] {
		if !x.Revoked {
			t.Errorf("the exchange refused for its proof left a token in force: %+v", x)
		}
	}
}

// An agent acting for a person exchanges the person's delegation with its
// own token for one that carries both, bounded by what the agent stands
// for; the screens refuse what it makes, which is for programs.
func TestAnAgentExchangesADelegationForATokenCarryingBoth(t *testing.T) {
	srv, _ := tokenSignIn(t)
	del, _, err := srv.Tokens.IssueDelegation("editor", "agent/drafter", auth.RoleAuthor, "/", auth.Scope{}, time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	own, _, err := srv.Tokens.Issue("drafter's", "agent/drafter", auth.RolePublisher, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	srv.ActorStanding = func(actor string) (auth.Role, string, error) {
		if actor != "agent/drafter" {
			t.Errorf("standing asked of %s", actor)
		}
		return auth.RoleAuthor, "/blog", nil
	}
	var recs []audit.Record
	srv.AuditRecord = func(r audit.Record) error { recs = append(recs, r); return nil }
	form := url.Values{"grant_type": {grantTokenExchange}, "subject_token": {del}, "subject_token_type": {typeAccessToken},
		"actor_token": {own}, "actor_token_type": {typeAccessToken}}
	w := exchange(t, srv, form, "")
	if len(recs) != 1 || recs[0].Principal != "editor" || recs[0].Kind != audit.KindAI || recs[0].Model != "agent/drafter" ||
		recs[0].Detail["act"] != "agent/drafter" || recs[0].Detail["how"] != "delegated" {
		t.Errorf("the exchange's record: %+v", recs)
	}
	// A program's own exchange is a program's, not a person signing in.
	recs = nil
	if w := exchange(t, srv, url.Values{"grant_type": {grantTokenExchange}, "subject_token": {own},
		"subject_token_type": {typeAccessToken}}, ""); w.Code != http.StatusOK || len(recs) != 1 || recs[0].Kind != audit.KindService {
		t.Errorf("a program's exchange: %d %+v", w.Code, recs)
	}
	var got exchangeAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	tok, err := srv.Tokens.Authenticate(got.AccessToken, time.Now())
	if err != nil || tok.Principal != "editor" || tok.Actor != "agent/drafter" || tok.Role != auth.RoleAuthor || tok.Resource != "/blog" {
		t.Fatalf("%+v %v", tok, err)
	}
	if r := get(t, srv, "/", got.AccessToken); r.Code == http.StatusOK {
		t.Error("the screens took an agent acting for a person")
	}
	asked := 0
	srv.ModelDoor = &ModelDoor{Enabled: func() bool { return true },
		Models: func(*mcp.Caller) []string { return []string{"quilzo"} },
		Chat: func(*http.Request, *mcp.Caller, string, string, assist.ChatRequest) (assist.ChatReply, error) {
			asked++
			return assist.ChatReply{}, nil
		}}
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(openaiBody))
	req.Header.Set("Authorization", "Bearer "+got.AccessToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || asked != 0 {
		t.Errorf("the model gateway, for an agent acting for a person: %d %s, asked %d", rec.Code, rec.Body, asked)
	}

	for name, c := range map[string]struct {
		change func(url.Values)
		want   string
	}{
		"no actor type":            {func(f url.Values) { f.Del("actor_token_type") }, "actor_token_type"},
		"a delegation as itself":   {func(f url.Values) { f.Del("actor_token"); f.Del("actor_token_type") }, "not itself a credential"},
		"the person's own token":   {func(f url.Values) { f.Set("subject_token", own) }, "lets nobody act"},
		"an identity token as one": {func(f url.Values) { f.Set("subject_token_type", typeIDToken) }, "delegation as the subject_token"},
	} {
		f := url.Values{}
		for k, v := range form {
			f[k] = v
		}
		c.change(f)
		if w := exchange(t, srv, f, ""); w.Code == http.StatusOK || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	srv.ActorStanding = func(string) (auth.Role, string, error) { return auth.RoleNone, "", nil }
	if w := exchange(t, srv, form, ""); w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "holds nothing here of its own") {
		t.Errorf("an agent granted nothing: %d %s", w.Code, w.Body)
	}
}
