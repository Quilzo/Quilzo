// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/oidc"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/vault"
)

// Signing in through an OpenID Connect provider, while Quilzo runs.
//
// The provider was reached once, as Quilzo started, and Quilzo did not start
// without it or without the client secret in its environment. So the day the
// provider was down nobody could use their passkey either, a store opened
// from a backup did not start, and one put online, where there is no
// environment to put the secret in, never did.

// oidcTry is how long after a provider could not be used it is tried again,
// and oidcWait how long a page waits for the first answer.
const oidcTry, oidcWait = time.Minute, 3 * time.Second

// oidcSignIn is the provider people sign in through, as it is set up now.
type oidcSignIn struct {
	root string
	// every is oidcTry; a test does not wait that long.
	every time.Duration

	mu    sync.Mutex
	mark  [32]byte // what in and why were made from
	in    *admin.OIDC
	why   string
	said  string // the last trouble recorded
	tried time.Time
	going chan struct{} // closed when the try going on has ended
}

func newOIDCSignIn(root string) *oidcSignIn { return &oidcSignIn{root: root, every: oidcTry} }

// state is the provider as it is set up and whether people can sign in
// through it, trying it when it is time to. A page waits a moment for a
// provider just set up, and never for one that did not answer before.
func (o *oidcSignIn) state() admin.OpenIDState {
	cfg, err := loadOIDC(o.root)
	if err != nil {
		return admin.OpenIDState{Unread: err}
	}
	st := admin.OpenIDState{Setup: cfg}
	if cfg == nil {
		return st
	}
	st.Redirect = oidcRedirect(o.root, cfg)
	st.NoSecret = !oidcSecretKept(o.root, cfg)
	mark := o.marked(cfg)
	o.mu.Lock()
	fresh := mark != o.mark
	if o.going == nil && (fresh || o.in == nil && time.Since(o.tried) >= o.every) {
		o.going, o.tried = make(chan struct{}), time.Now()
		if fresh {
			o.mark, o.in, o.why = mark, nil, ""
		}
		go o.try(cfg, mark, o.going)
	}
	going, first := o.going, o.in == nil && o.why == ""
	o.mu.Unlock()
	if going != nil && first {
		select {
		case <-going:
		case <-time.After(oidcWait):
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	st.In, st.Why = o.in, o.why
	if st.In == nil && st.Why == "" {
		st.Why = "it has not answered yet"
	}
	return st
}

// marked is a digest of all that a sign-in through the provider is made
// from, so a change made anywhere is noticed.
func (o *oidcSignIn) marked(cfg *oidc.Setup) [32]byte {
	set, _ := json.Marshal(cfg)
	kept, _ := atomicfile.Read(oidcSecretPath(o.root))
	reach := ""
	if c, err := loadConfig(o.root); err == nil {
		reach = c.Raw("sso.reach")
	}
	all, _ := json.Marshal([]string{string(set), string(kept), os.Getenv(oidcSecretEnv), oidcRedirect(o.root, cfg), reach})
	return sha256.Sum256(all)
}

func (o *oidcSignIn) try(cfg *oidc.Setup, mark [32]byte, done chan struct{}) {
	in, err := reachOIDC(o.root, cfg)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.going = nil
	defer close(done)
	if mark != o.mark {
		return // It was changed meanwhile, and the next look tries that.
	}
	was := o.said
	o.in, o.why, o.said = in, "", ""
	if err != nil {
		o.why = plaintext.Clip(err.Error(), 600, "…")
		o.said = o.why
		time.AfterFunc(o.every, func() { o.state() })
	}
	// Once for each trouble, not every minute of it.
	if o.said == was {
		if err == nil && was == "" {
			fmt.Fprintf(os.Stderr, "  %ssign-in via %s%s\n", noteDim, cfg.Issuer, noteReset)
		}
		return
	}
	rec := audit.Record{Action: "signin.oidc.ready", Resource: "/", Outcome: audit.Success, Principal: "quilzo",
		Kind: audit.KindService, Verified: true, Detail: map[string]string{"issuer": cfg.Issuer}}
	if err != nil {
		rec.Action, rec.Outcome, rec.Detail["why"] = "signin.oidc.unavailable", audit.Failure, o.why
		fmt.Fprintf(os.Stderr, "  %snobody can sign in via %s now: %s\n  it is tried again every minute; passkeys and tokens work%s\n",
			noteYellow, cfg.Issuer, o.why, noteReset)
	} else {
		fmt.Fprintf(os.Stderr, "  %ssign-in via %s works again%s\n", noteDim, cfg.Issuer, noteReset)
	}
	record(o.root, rec)
}

// discoverOIDC reads what a provider offers and its signing keys. A
// variable, so a test can be the provider.
var discoverOIDC = func(ctx context.Context, issuer string, client *fetch.Client) (*oidc.Provider, error) {
	p, err := oidc.Discover(ctx, issuer, client)
	if err != nil {
		return nil, fmt.Errorf("the identity provider cannot be reached: %w", err)
	}
	if err := p.Warm(ctx); err != nil {
		return nil, fmt.Errorf("the identity provider's signing keys cannot be read: %w", err)
	}
	return p, nil
}

// reachOIDC is the provider ready to sign people in, or why it is not.
func reachOIDC(root string, cfg *oidc.Setup) (*admin.OIDC, error) {
	secret, err := oidcSecret(root, cfg)
	if err != nil {
		return nil, err
	}
	redirect := oidcRedirect(root, cfg)
	if redirect == "" {
		return nil, errors.New("it could not send people back here: set the admin's own address, admin.base_url, in All settings")
	}
	sso, err := ssoClient(root)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	provider, err := discoverOIDC(ctx, cfg.Issuer, sso)
	if err != nil {
		return nil, ssoReachHint(err)
	}
	in := &admin.OIDC{Provider: provider, ClientID: cfg.ClientID, Secret: secret, RedirectURI: redirect, Claim: cfg.Claim,
		RequireVerifiedEmail: cfg.RequireVerifiedEmail, Label: cfg.Label(), Tenant: cfg.Tenant, Domains: cfg.Domains,
		MFAACR: cfg.MFAACR, PhishingACR: cfg.PhishingACR}
	if cfg.Provider == "google" {
		in.HostedDomains = cfg.Domains
	}
	return in, nil
}

// openIDHooks are the provider for the admin's sign-in and its screens.
func openIDHooks(root string) *admin.OpenID {
	o := newOIDCSignIn(root)
	go o.state() // So the first page to ask need not wait.
	return &admin.OpenID{
		State: o.state,
		Check: func(s *oidc.Setup, reached string) error {
			// Its own address where it has one, which moves with it, and
			// otherwise the one the person is using.
			if s.RedirectURI == "" && mustConfig(root).Raw("admin.base_url") == "" && reached != "" {
				s.RedirectURI = strings.TrimRight(reached, "/") + oidc.CallbackPath
			}
			return checkOIDC(root, s)
		},
		KeepSecret: func(s oidc.Setup, secret string, by admin.Actor) error {
			return keepOIDCSecret(root, &s, secret, sessionCaller(by))
		},
	}
}

// oidcRedirect is where the provider sends people back to: what was set, or
// this admin's own address, or "" where that is not known. An address on
// this computer is not kept to once the admin has one of its own.
func oidcRedirect(root string, cfg *oidc.Setup) string {
	base := strings.TrimRight(mustConfig(root).Raw("admin.base_url"), "/")
	if cfg.RedirectURI != "" && (base == "" || !onThisComputer(cfg.RedirectURI) || onThisComputer(base)) {
		return cfg.RedirectURI
	}
	if base == "" {
		return ""
	}
	return base + oidc.CallbackPath
}

func onThisComputer(addr string) bool {
	u, err := url.Parse(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// -- the client secret -------------------------------------------------------

func oidcSecretPath(root string) string { return filepath.Join(root, "oidc-secret.json") }

// oidcSealed are the client secrets kept, sealed as an agent's credentials
// are (credentialkeys.go), each for the one application at the one provider
// it was given for. A provider changed to another is not sent the secret of
// the one before, and one waiting for a second administrator has its own.
type oidcSealed map[string]oidcSealedOne

type oidcSealedOne struct {
	Sealed json.RawMessage `json:"sealed"`
	secretKept
}

func oidcSecretFor(cfg *oidc.Setup) string { return cfg.Issuer + " " + cfg.ClientID }

func oidcSecretAAD(key string) []byte { return []byte("oidc-secret/" + key) }

func loadOIDCSecrets(root string) (oidcSealed, error) {
	f := oidcSealed{}
	if err := loadJSON(oidcSecretPath(root), &f); err != nil {
		return nil, err
	}
	return f, nil
}

// oidcSecret is the client secret for cfg: from the environment, so a
// deployment that gives it there keeps it out of the store, and otherwise
// the one kept.
func oidcSecret(root string, cfg *oidc.Setup) (string, error) {
	if v := os.Getenv(oidcSecretEnv); v != "" {
		return v, nil
	}
	f, err := loadOIDCSecrets(root)
	if err != nil {
		return "", fmt.Errorf("its client secret cannot be read: %w", err)
	}
	key := oidcSecretFor(cfg)
	one, ok := f[key]
	if !ok {
		return "", errors.New("its client secret is not here: give it on Single sign-on")
	}
	kr, err := credentialReader(root)
	if err == nil && kr == nil {
		err = errors.New("the key it is sealed with is not here")
	}
	var b []byte
	if err == nil {
		var s *vault.Sealed
		if s, err = vault.Unmarshal(one.Sealed); err == nil {
			b, err = kr.Open(s, oidcSecretAAD(key))
		}
	}
	if err != nil {
		return "", fmt.Errorf("its client secret cannot be opened (%w): give it again on Single sign-on", err)
	}
	return string(b), nil
}

// oidcSecretKept reports whether there is a secret for cfg here.
func oidcSecretKept(root string, cfg *oidc.Setup) bool {
	if os.Getenv(oidcSecretEnv) != "" {
		return true
	}
	f, err := loadOIDCSecrets(root)
	return err == nil && len(f[oidcSecretFor(cfg)].Sealed) > 0
}

// keepOIDCSecret seals the client secret for cfg.
func keepOIDCSecret(root string, cfg *oidc.Setup, value string, by *Caller) error {
	value, err := checkSecretValue(strings.TrimSpace(value))
	if err != nil {
		return err
	}
	kr, err := credentialKeys(root, true)
	if err != nil {
		return err
	}
	key := oidcSecretFor(cfg)
	s, err := kr.Seal([]byte(value), oidcSecretAAD(key))
	if err != nil {
		return err
	}
	raw, err := vault.Marshal(s)
	if err != nil {
		return err
	}
	if err := changeOIDCSecrets(root, func(f oidcSealed) {
		f[key] = oidcSealedOne{Sealed: raw, secretKept: secretKept{By: by.Name, At: time.Now().UTC()}}
	}); err != nil {
		return err
	}
	return recordE(root, by.auditRecord("oidc.secret", "/", audit.Success,
		map[string]string{"issuer": cfg.Issuer, "client": cfg.ClientID}))
}

// changeOIDCSecrets changes the secrets kept, one change at a time.
func changeOIDCSecrets(root string, change func(oidcSealed)) error {
	unlock, err := atomicfile.Lock(oidcSecretPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := loadOIDCSecrets(root)
	if err != nil {
		return err
	}
	change(f)
	if len(f) == 0 {
		err := os.Remove(oidcSecretPath(root))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return saveJSON(oidcSecretPath(root), f)
}
