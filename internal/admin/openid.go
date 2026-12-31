// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/oidc"
)

// OpenID is the OpenID Connect provider as the sign-in uses it and the
// Single sign-on screen sets it up.
type OpenID struct {
	// State is the provider as it is set up now, and whether people can
	// sign in through it.
	State func() OpenIDState
	// Check completes settings from the screen and says what is wrong with
	// them; reached is the address the person's browser is using.
	Check func(s *oidc.Setup, reached string) error
	// KeepSecret seals the client secret for the provider it belongs to.
	KeepSecret func(s oidc.Setup, secret string, by Actor) error
}

// OpenIDState is what OpenID.State answers.
type OpenIDState struct {
	// Setup is what was set up, or nil.
	Setup *oidc.Setup
	// In signs people in, or is nil, and Why says why it cannot.
	In  *OIDC
	Why string
	// NoSecret says the client secret is not here, so nobody could ever
	// have signed in.
	NoSecret bool
	// Redirect is where the provider sends people back to.
	Redirect string
	// Unread is why the settings could not be read.
	Unread error
}

// openID is the provider's state, for a server with or without the hook.
func (s *Server) openID() OpenIDState {
	if s.OpenID != nil && s.OpenID.State != nil {
		return s.OpenID.State()
	}
	if s.OIDC == nil {
		return OpenIDState{}
	}
	set := &oidc.Setup{ClientID: s.OIDC.ClientID, Claim: s.OIDC.Claim, Domains: s.OIDC.Domains}
	if s.OIDC.Provider != nil {
		set.Issuer = s.OIDC.Provider.Discovery.Issuer
	}
	return OpenIDState{Setup: set, In: s.OIDC, Redirect: s.OIDC.RedirectURI}
}

// oidcNow is the provider people can sign in through now, or nil.
func (s *Server) oidcNow() *OIDC { return s.openID().In }

// name is what the sign-in calls the provider: its own name, or where it is.
func (st OpenIDState) name() string {
	if st.In != nil && st.In.Label != "" {
		return st.In.Label
	}
	if st.Setup == nil {
		return "your organisation"
	}
	if l := st.Setup.Label(); l != "" {
		return l
	}
	if u, err := url.Parse(st.Setup.Issuer); err == nil && u.Host != "" {
		return u.Host
	}
	return "your organisation"
}

// ssoChange makes a change to the identity providers, or has it wait for a
// second administrator (dual.SSO), and says which.
func (s *Server) ssoChange(p principal, ch dual.SSOChange, done string) (string, error) {
	if s.SAML == nil || s.SAML.Change == nil {
		return "", errors.New("identity providers cannot be changed here")
	}
	waits := true
	if s.SAML.Waits != nil {
		var err error
		if waits, err = s.SAML.Waits(ch); err != nil {
			return "", err
		}
	}
	if waits {
		apply, msg, err := s.proposeSecond(p, dual.SSO, ch.What(), ch, "")
		if err != nil {
			return "", err
		}
		if !apply {
			return strings.ToUpper(msg[:1]) + msg[1:] + " It is on Team.", nil
		}
	}
	return done, s.SAML.Change(ch, p.Name)
}

// openIDForm is the OpenID Connect part of the Single sign-on screen:
// saved, with the client secret kept beside it, or the secret alone.
func (s *Server) openIDForm(r *http.Request, p principal) (string, error) {
	if s.OpenID == nil || s.OpenID.Check == nil || s.OpenID.KeepSecret == nil {
		return "", errors.New("this server has no OpenID Connect")
	}
	list := func(name string) []string {
		return strings.FieldsFunc(r.FormValue(name), func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\r' })
	}
	next := oidc.Setup{Provider: r.FormValue("provider"), Issuer: r.FormValue("issuer"), ClientID: r.FormValue("client_id"),
		Tenant: r.FormValue("tenant"), RedirectURI: r.FormValue("redirect_uri"), Claim: r.FormValue("claim"),
		Domains: list("domains"), RequireVerifiedEmail: r.FormValue("allow_unverified") != "on",
		Required: r.FormValue("required") == "on", BreakGlass: list("break_glass"),
		MFAACR: list("mfa_acr"), PhishingACR: list("phishing_acr")}
	if err := s.OpenID.Check(&next, s.ownOrigin(r)); err != nil {
		return "", err
	}
	st := s.openID()
	secret := strings.TrimSpace(r.FormValue("client_secret"))
	same := st.Setup != nil && sameSetup(*st.Setup, next)
	if secret != "" {
		// Before the rest is approved: it is sealed for this provider alone,
		// and a request shows what it asks for to whoever decides it, which
		// a secret must never be in.
		if err := s.OpenID.KeepSecret(next, secret, p.actor()); err != nil {
			return "", err
		}
		if same {
			return "The client secret is kept. It is never shown again.", nil
		}
	}
	if same {
		return "Nothing changed.", nil
	}
	return s.ssoChange(p, dual.SSOChange{OIDC: &next}, "Saved. Give the provider the address below, then try signing in.")
}

func sameSetup(a, b oidc.Setup) bool {
	return dual.SSOChange{OIDC: &a}.Equal(dual.SSOChange{OIDC: &b})
}
