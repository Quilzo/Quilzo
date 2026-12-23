// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/a2a"
	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/oauthas"
	"github.com/quilzo/quilzo/internal/rate"
	"github.com/quilzo/quilzo/internal/store"
)

// The agent interface, wired: Quilzo as the thing agents run against.
//
// Every agent, wherever it runs and whoever wrote it, reaches what Quilzo
// holds through one interface, the way every program on a machine reaches
// its files through the kernel: the same operations, the same access
// policy, the same shield and the same audit log, whether the caller is a
// person's terminal, an AI app on their laptop or an agent in somebody
// else's sandbox. This file connects the admin's /mcp to the operations
// the command line's MCP server already has (buildMCP), and gives apps a
// way to connect on a person's behalf (internal/oauthas).

func oauthDir(root string) string { return filepath.Join(root, "oauth") }

// configCache reads the settings at most every two seconds, for things
// asked on every request.
type configCache struct {
	root string
	mu   sync.Mutex
	cfg  *config.Config
	at   time.Time
}

func (c *configCache) get() *config.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg == nil || time.Since(c.at) > 2*time.Second {
		c.cfg, c.at = mustConfig(c.root), time.Now()
	}
	return c.cfg
}

// grantTokens issues apps' access tokens into the admin's token store.
type grantTokens struct{ srv *admin.Server }

func (g grantTokens) Issue(gr oauthas.Grant, role auth.Role, ttl time.Duration, now time.Time) (string, error) {
	if g.srv.Tokens == nil {
		return "", errors.New("no token store")
	}
	secret, _, err := g.srv.Tokens.IssueForGrant(gr.Principal, role, auth.Scope{}, gr.Client, gr.ID, gr.Resource, ttl, now)
	if err != nil {
		return "", err
	}
	if g.srv.SaveTokens != nil {
		if err := g.srv.SaveTokens(g.srv.Tokens); err != nil {
			return "", fmt.Errorf("the token could not be stored: %w", err)
		}
	}
	return secret, nil
}

func (g grantTokens) RevokeGrant(id string) error {
	if g.srv.Tokens == nil {
		return nil
	}
	if g.srv.Tokens.RevokeGrant(id) > 0 && g.srv.SaveTokens != nil {
		return g.srv.SaveTokens(g.srv.Tokens)
	}
	return nil
}

func (g grantTokens) GrantOf(token string) (string, string) {
	if g.srv.Tokens == nil {
		return "", ""
	}
	return g.srv.Tokens.GrantOf(token)
}

// admitGrant is asked before a connected app is given tokens. Somebody
// whose access ended (an identity provider's suspension, a deny) gets
// nothing more through an app they connected before it; and a lockdown
// holds connected apps too: a grant from before it that no passkey or
// single sign-on vouched for gets no new tokens.
func admitGrant(root string, sh *shieldHost) func(oauthas.Grant, time.Time) error {
	return func(g oauthas.Grant, now time.Time) error {
		if !hasStanding(root, g.Principal) {
			return errors.New("the person who connected this app no longer has access here")
		}
		if sh == nil {
			return nil
		}
		return sh.admit(auth.Credential{ID: g.ID, Issued: g.Created.Unix(), Vouched: g.Vouched})
	}
}

// appFetcher reads an app's metadata document: https, never inside the
// network, no redirects, five kilobytes at most.
func appFetcher(ctx context.Context, url string) ([]byte, time.Duration, error) {
	c := fetch.New()
	c.Purpose = "apps"
	c.UserAgent = "quilzo/1 (+agent interface)"
	c.Limits = fetch.Limits{MaxBytes: 5 << 10, Timeout: 10 * time.Second, MaxRedirects: -1}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := c.GetAccepting(ctx, url, "application/json")
	if err != nil {
		return nil, 0, err
	}
	if res.Status != http.StatusOK {
		return nil, 0, fmt.Errorf("it answered %d", res.Status)
	}
	if res.Truncated {
		return nil, 0, errors.New("it is more than five kilobytes")
	}
	// Kept an hour: within the bounds the directory applies, and long
	// enough that a busy app is not fetched on every sign-in.
	return res.Body, time.Hour, nil
}

// wireInterface connects the admin's agent interface.
func wireInterface(root string, s *store.Store, srv *admin.Server, sh *shieldHost, tplDir string) {
	cc := &configCache{root: root}
	ostore := &oauthas.Store{Dir: oauthDir(root)}
	cfgOf := func() (oauthas.Config, bool) {
		base := cc.get().Raw("admin.base_url")
		if oauthas.CheckIssuer(base) != nil {
			return oauthas.Config{}, false
		}
		_, hosts, _ := ostore.Clients()
		return oauthas.Config{Issuer: base, Hosts: hosts}, true
	}
	oa := &oauthas.Server{
		Config: func() oauthas.Config { c, _ := cfgOf(); return c },
		Store:  ostore,
		Directory: &oauthas.Directory{
			Registered: func() ([]oauthas.Client, error) { c, _, err := ostore.Clients(); return c, err },
			Fetch:      appFetcher,
		},
		Tokens: grantTokens{srv: srv},
		Admit:  admitGrant(root, sh),
		Record: func(action, principal string, d map[string]string) {
			kind, verified := audit.KindHuman, true
			if principal == "" {
				principal, kind, verified = "oauth", audit.KindService, true
			}
			record(root, audit.Record{Action: action, Resource: "/mcp", Outcome: audit.Success,
				Principal: principal, Kind: kind, Verified: verified, Detail: d})
		},
	}
	limit := interfaceRate(cc.get())
	srv.Interface = &admin.AgentInterface{
		Enabled: func() bool { return cc.get().Bool("mcp.remote") },
		Config:  cfgOf,
		OAuth:   oa,
		Docs:    admin.DocURL("agent-interface"),
		Limit: func(c *mcp.Caller) (bool, time.Duration) {
			return limit.Allow(interfaceRateKey(c), time.Now())
		},
		Receipt: func(connection string) ([]byte, error) {
			rf, err := buildAppReceipt(root, connection, time.Now())
			if err != nil {
				return nil, err
			}
			return json.MarshalIndent(rf, "", " ")
		},
		Build: func(r *http.Request, c *mcp.Caller) (*mcp.Server, error) {
			tok, ok := c.Data.(auth.Token)
			if !ok {
				return nil, errors.New("the caller was not established")
			}
			return buildMCP(root, s, remoteCaller(tok), tplDir), nil
		},
		Offered:        func(name string) bool { _, ok := gatewayOffered(root, name); return ok },
		BrowserOffered: func(name string) bool { _, _, ok := browserGrantOffered(root, name); return ok },
		Credential: func(r *http.Request, token, url, grant string) (auth.Token, error) {
			return credentialCaller(root, r, token, url, grant)
		},
		CredentialKeys: func() ([]byte, error) {
			if _, err := credIssuer(root); err != nil {
				return nil, err
			}
			return atomicfile.Read(credKeysPath(root))
		},
		Browser: func(r *http.Request, c *mcp.Caller, name string) (*mcp.Server, error) {
			tok, ok := c.Data.(auth.Token)
			if !ok {
				return nil, errors.New("the caller was not established")
			}
			return browserMCPServer(r, root, name, tok)
		},
		Tasks: func() bool { return cc.get().Bool("a2a.tasks") },
		A2A:   func(c *mcp.Caller) a2a.Host { return a2aHost(root, c) },
		Gateway: func(r *http.Request, c *mcp.Caller, name string) (*mcp.Server, error) {
			tok, ok := c.Data.(auth.Token)
			if !ok {
				return nil, errors.New("the caller was not established")
			}
			return gatewayServer(r, root, name, tok)
		},
		// Every call, reads included: an agent's reading is how it decides
		// what to do, and the record of an incident starts with what it read.
		Called: func(r *http.Request, c *mcp.Caller, tool, op string, rerr *mcp.Error) {
			record(root, appCallRecord(c, tool, op, rerr))
		},
	}
	srv.ModelDoor = modelDoor(root, cc)
	srv.Brief = todayBrief(root, cc)
	srv.Ask = todayAsk(root, cc)
	srv.Federation = federation(root)
	srv.ActorStanding = actorStanding(root)
}

// interfaceRate is how fast one credential (interfaceRateKey) may call the
// agent interface: the content API's budget, api.rate.per_minute after a
// burst of api.rate.burst, read when the server starts as /api/v1 reads it.
//
// A count of its own rather than the API's, so an integration busy on one
// is not stopped on the other, and the same numbers, because the settings
// say they are what one token may ask of this server and the interface had
// no limit at all: the reader token /api/v1 cut off after twenty requests
// was given two hundred concurrent exports of the whole site here.
func interfaceRate(cfg *config.Config) *rate.Limiter {
	per, burst := cfg.Int("api.rate.per_minute"), cfg.Int("api.rate.burst")
	if per < 1 {
		per = 120
	}
	if burst < 1 {
		burst = 20
	}
	return &rate.Limiter{Every: time.Minute / time.Duration(per), Burst: burst, MaxKeys: 65536}
}

// interfaceRateKey is whose allowance a call at the agent interface is
// counted against: the credential that lasts, and not each token minted
// from it (auth.Token's RateKey), or the person, for a caller with no
// token to count by.
//
// It was each token. An app is given a new access token at every refresh,
// so refreshing was a fresh burst, and six refreshes in a third of a
// second gave one connection six bursts; exchanging a token for sessions
// did the same.
func interfaceRateKey(c *mcp.Caller) string {
	if tok, ok := c.Data.(auth.Token); ok && tok.ID != "" {
		return tok.RateKey()
	}
	return "principal:" + c.Principal
}

// appCallRecord is the record of one call at the agent interface. It is
// recorded as the client, acting for the person: the person is who it acts
// for, and the client is what acted (interfaceClient). Which model an app
// runs is its own business and not something it reports, so the app
// stands in for it.
func appCallRecord(c *mcp.Caller, tool, op string, rerr *mcp.Error) audit.Record {
	d := map[string]string{}
	// Which connection: what an administrator suspends or ends when one
	// app misbehaves for one person, and what a receipt is of; or which of
	// a person's own tokens, which is what they revoke.
	if tok, ok := c.Data.(auth.Token); ok {
		if tok.Grant != "" {
			d["grant"] = tok.Grant
		}
		noteCredential(d, tok)
	}
	tok, _ := c.Data.(auth.Token)
	who, model := interfaceClient(c.Principal, c.Client, tok.Actor)
	return interfaceCallRecord(who, model, c.Principal, true, d, tool, op, rerr)
}

// stdioCallRecord is the record of one call to `quilzo mcp` on standard
// input: the record a call over HTTP gets, for the person whose token the
// client was started with, and saying so when no token vouched for them.
func stdioCallRecord(c *Caller, tool, op string, rerr *mcp.Error) audit.Record {
	d := map[string]string{}
	if !c.Verified {
		d["identity"] = "unverified: " + c.Why
	}
	who, model := interfaceClient(c.Name, "", c.Actor)
	return interfaceCallRecord(who, model, c.Name, c.Verified, noteActor(d, c), tool, op, rerr)
}

// interfaceCallRecord is the record of one tools/call at the agent
// interface, over HTTP or on standard input: the same record on both, so
// what a client read and what it was refused is in the log whichever way
// it connected.
//
// Bounded, whatever the call carried. The tool and operation are names the
// request gave, and a refusal quotes what it was asked about: this stored
// both whole, so a reader's read_page naming a page just under the 2 MiB
// body limit added 2 MB to the log with each request, 39 MB in a second and
// a half, in the log that verify, /logs and every export read whole. Clipped
// as an agent's own records are (actionRecord).
func interfaceCallRecord(who, model, person string, verified bool, d map[string]string,
	tool, op string, rerr *mcp.Error) audit.Record {

	outcome := audit.Success
	d["tool"], d["on_behalf_of"] = clip(tool, 100), person
	if op != "" {
		d["operation"] = clip(op, 100)
	}
	if rerr != nil {
		outcome, d["error"] = audit.Denied, clip(rerr.Message, 300)
		if rerr.Code != mcp.CodeRefused {
			outcome = audit.Failure
		}
	}
	return audit.Record{Action: "mcp.call", Resource: "/mcp", Outcome: outcome,
		Principal: who, Kind: audit.KindAI, Model: model, Verified: verified, Detail: d}
}

// interfaceClient is who an act at the agent interface is recorded as
// done by, and the model recorded as deciding it: the app, for a token an
// app was given through OAuth, and otherwise the person whose own token
// the client holds, with mcp-client for the model, since which model a
// person's own client runs is not something it says.
//
// Every call made with a person's own token was recorded as one principal,
// mcp-client, so the agent watch saw thirteen people's clients finding out
// what they might do as one agent with five hundred refusals, the shield
// case it opened named nobody, and a client that really would not stop
// could not be told from the rest. The gateway, the governed browser and
// A2A recorded the same calls as the person acting by hand, so the agent
// watch, which reads what models do, never saw them at all. Recorded under
// the person, as kind ai, as the operations' own records already were
// (Caller.auditRecord), each person's client is its own agent wherever it
// called, and a case says whose it was.
//
// An agent acting for the person (auth.Delegate) is the model: it is what
// decided the call, and the person is who it acted for.
func interfaceClient(person, client, actor string) (principal, model string) {
	switch {
	case actor != "":
		return person, actor
	case client != "":
		return "app:" + client, client
	}
	return person, "mcp-client"
}

// appOf is the app a record's model names: nothing for a client holding a
// person's own token, which interfaceClient records with mcp-client for the
// model, and the model door with model-client. Read as an app's name, every
// person's client was one app, drawn calling every tool anybody called.
func appOf(model string) string {
	if model == "mcp-client" || model == "model-client" {
		return ""
	}
	return model
}

// noteCredential names, in a record's detail, the person's own token a
// call was made with, when no app was given it: what they revoke when
// their client misbehaves, and what tells two of one person's clients
// apart. A session exchanged from a token is named by that token, whose
// revocation ends it.
func noteCredential(d map[string]string, tok auth.Token) {
	if tok.Grant != "" || tok.Client != "" {
		return
	}
	id := tok.Parent
	if id == "" {
		id = tok.ID
	}
	if id != "" {
		d["credential"] = id
	}
	if tok.Actor != "" {
		d["act"] = tok.Actor
	}
}

// noteActor adds the agent acting for the caller's person to a record's
// detail, when one is: under act, which the log keeps as it keeps a
// person (audit.IdentityKeys).
func noteActor(d map[string]string, c *Caller) map[string]string {
	if c.Actor != "" {
		d["act"] = c.Actor
	}
	return d
}

// remoteCaller is the caller a token at the agent interface stands for:
// the person it acts for, with the token's own limits, recorded as a model
// acting, because that is what calls an interface built for agents. The
// model is the app, when the token was given to one (interfaceClient).
func remoteCaller(tok auth.Token) *Caller {
	life, bound := tok.Assurance()
	_, model := interfaceClient(tok.Principal, tok.Client, "")
	return withActor(&Caller{Name: tok.Principal, Role: tok.Role, Scope: tok.Resource, Limits: tok.Scope,
		Kind: audit.KindAI, Model: model, Client: tok.Client, Verified: true, Remote: true, Grant: tok.Grant,
		Bound: bound, Life: life}, tok)
}

// shortLived is how long a bearer token may last and still do what is
// risky from another machine: an app's consented access token, a CI job's
// token, or a session exchanged from one of those or from a bound token.
// A session exchanged from a long-lived bearer token is judged by that
// token (auth.Token.Assurance).
const shortLived = time.Hour

// riskyNeedsProof refuses a risky operation to a token that is worth
// stealing. What a stolen bearer token can do is what its holder could:
// publishing, rolling back, granting, managing tokens and agents and
// installing are the acts somebody else should not be able to replay
// from a copied token. Those need the token bound to the program's key
// and proved on the request, or a token short enough that a copy expires
// before it is found. Reading and drafting do not: they are what most
// clients do, with tokens they cannot bind.
func riskyNeedsProof(root string, c *Caller, need auth.Role) error {
	if !need.AtLeast(auth.RolePublisher) || c.Bound || (c.Life > 0 && c.Life <= shortLived) {
		return nil
	}
	if !mustConfig(root).Bool("token.proof_for_risky") {
		return nil
	}
	return fmt.Errorf("this needs %s, and from another machine that takes a token bound to the program's key "+
		"(DPoP) or one that lasts an hour or less; this is a bearer token that lasts %s, or a session exchanged "+
		"from one, which is worth as much to whoever copies it. Bind a key (quilzo token keygen, then quilzo "+
		"token issue --key), connect as an app, or let a CI job sign in as itself (quilzo trust add)",
		need, c.Life.Round(time.Hour))
}

// remoteRefusal is what the agent interface adds to the command line's
// checks: it never serves a store with no access policy, and a token an
// app was given that is too small for an operation is answered with the
// scope that would reach it, so the app can ask the person for more.
func remoteRefusal(root string, c *Caller, need auth.Role) error {
	inUse, err := policyInUse(root)
	if err != nil {
		return err
	}
	if !inUse {
		return errors.New("the agent interface serves only a store with an access policy: grant somebody a role first (quilzo auth grant)")
	}
	if c.Grant != "" && !c.Role.AtLeast(need) {
		return &mcp.ScopeError{Scope: oauthas.ScopeFor(need),
			Reason: fmt.Sprintf("this app was given %s access, and this needs %s", c.Role, need)}
	}
	return riskyNeedsProof(root, c, need)
}

// interfaceAddress says where the interface is, for messages.
func interfaceAddress(cfg *config.Config) string {
	if base := cfg.Raw("admin.base_url"); base != "" {
		return strings.TrimSuffix(base, "/") + "/mcp"
	}
	return "/mcp on the admin"
}
