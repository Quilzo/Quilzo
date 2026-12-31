// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Setup is the provider an organisation signs in through, as an
// administrator set it up (oidc.json).
//
// The client secret is not in it: it is sealed beside it, or comes from the
// environment, so this can be shown, copied and approved.
type Setup struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
	// RedirectURI is where the provider sends the browser back; empty is
	// this admin's own address, wherever that is.
	RedirectURI string `json:"redirect_uri"`
	// Claim is which claim becomes the quilzo principal. Defaults to email,
	// because that is what an access policy is written in terms of — but sub is
	// the stable one, and an operator whose provider recycles addresses should
	// say so.
	Claim string `json:"claim"`
	// RequireVerifiedEmail refuses a sign-in whose email the provider has not
	// verified. On by default: an unverified address is a claim by whoever
	// signed up, and mapping it to a principal lets them choose who to be.
	RequireVerifiedEmail bool `json:"require_verified_email"`
	// Provider is google or microsoft when configured from a preset, which
	// switches on that provider's own check: hd for Google, tid and the
	// sign-in name for Microsoft.
	Provider string `json:"provider,omitempty"`
	// Domains are the organisation's domains: the Workspace domains a
	// Google token must be managed by, or the domains a Microsoft sign-in
	// name must be in.
	Domains []string `json:"domains,omitempty"`
	// Tenant is the Entra tenant's identifier.
	Tenant string `json:"tenant,omitempty"`
	// MFAACR are the acr values that mean the provider used more than one
	// factor, asked for on every sign-in; an amr naming mfa says so without
	// them.
	MFAACR []string `json:"mfa_acr,omitempty"`
	// PhishingACR are the acr values that mean the provider used a method
	// that cannot be phished, which whoever approves a decision needs; an
	// amr naming hwk, phr or phrh says so without them.
	PhishingACR []string `json:"phishing_acr,omitempty"`
	// Required means people in Domains must sign in this way; a pasted
	// token or a passkey is refused for them, except for BreakGlass.
	Required   bool     `json:"required,omitempty"`
	BreakGlass []string `json:"break_glass,omitempty"`
}

// CallbackPath is where the provider sends the browser back, under the
// admin's address.
const CallbackPath = "/auth/callback"

var (
	reDomain = lazyre.New(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	reTenant = lazyre.New(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Label is what the sign-in button calls a preset, or empty.
func (s *Setup) Label() string {
	switch s.Provider {
	case "google":
		return "Google"
	case "microsoft":
		return "Microsoft"
	}
	return ""
}

// Complete fills in what a preset decides, puts the rest in the form it is
// compared in, and says what is wrong with it. Whether the issuer may be
// reached is the caller's to ask.
func (s *Setup) Complete() error {
	s.Issuer = strings.TrimSuffix(strings.TrimSpace(s.Issuer), "/")
	s.ClientID, s.RedirectURI = strings.TrimSpace(s.ClientID), strings.TrimSpace(s.RedirectURI)
	s.Tenant = strings.ToLower(strings.TrimSpace(s.Tenant))
	s.Domains = tidy(s.Domains, true)
	s.BreakGlass = tidy(s.BreakGlass, true)
	s.MFAACR, s.PhishingACR = tidy(s.MFAACR, false), tidy(s.PhishingACR, false)
	for _, d := range s.Domains {
		if !reDomain.MatchString(d) {
			return fmt.Errorf("%q is not a domain, such as example.com", d)
		}
	}
	switch s.Provider {
	case "":
	case "google":
		// Google's issuer is one for every account in the world, so the
		// domain is what makes a sign-in this organisation's.
		if len(s.Domains) == 0 {
			return errors.New("Google needs your organisation's domain: the " +
				"Workspace domain whose accounts may sign in. Without it " +
				"any Google account carrying a matching address would do, " +
				"including a personal one somebody kept after leaving")
		}
		s.Issuer, s.Claim, s.Tenant = "https://accounts.google.com", "email", ""
		s.RequireVerifiedEmail = true
	case "microsoft":
		if !reTenant.MatchString(s.Tenant) {
			return errors.New("Microsoft needs your tenant's ID, a long number with four " +
				"dashes from the Entra admin centre. Not common, " +
				"organizations or consumers: those accept every tenant's " +
				"accounts, and not a domain name, whose issuer does not match")
		}
		s.Issuer = "https://login.microsoftonline.com/" + s.Tenant + "/v2.0"
		s.Claim = "preferred_username"
	default:
		return errors.New("the provider is google or microsoft; any other is named by its issuer's address")
	}
	if s.Claim == "" {
		s.Claim = "email"
	}
	switch s.Claim {
	case "email", "sub", "preferred_username":
	default:
		return fmt.Errorf("a person is named by their email or their sub; %q is not a claim this "+
			"maps to a principal", s.Claim)
	}
	if s.Issuer == "" || s.ClientID == "" {
		return errors.New("the provider's address and the client ID it gave you are needed")
	}
	if s.RedirectURI != "" {
		if u, err := url.Parse(s.RedirectURI); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("%q is not an address the provider can send people back to", s.RedirectURI)
		}
	}
	if !s.Required {
		return nil
	}
	switch {
	case len(s.Domains) == 0:
		return errors.New("making this the only way in needs the domains it is for")
	case s.Claim == "sub":
		return errors.New("making this the only way in needs people to be named by their address, which sub is not")
	case len(s.BreakGlass) == 0:
		// The day the provider does not answer, or its secret has run out.
		return errors.New("making this the only way in needs at least one person who may still use a passkey, " +
			"for the day the provider does not answer")
	}
	return nil
}

// tidy is a list as it was meant: trimmed, without what is empty or twice.
func tidy(in []string, lower bool) []string {
	var out []string
	for _, v := range in {
		if v = strings.TrimSpace(v); lower {
			v = strings.ToLower(v)
		}
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// Owns reports whether address is in one of the organisation's domains.
func (s *Setup) Owns(address string) bool {
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(address)), "@")
	return ok && slices.Contains(s.Domains, domain)
}

// MustUse reports whether somebody may sign in this way only.
func (s *Setup) MustUse(address string) bool {
	return s.Required && s.Owns(address) &&
		!slices.ContainsFunc(s.BreakGlass, func(b string) bool { return strings.EqualFold(b, strings.TrimSpace(address)) })
}
