// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package dual

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/oidc"
	"github.com/quilzo/quilzo/internal/saml"
)

// SSO is an identity provider added or changed, or one people have to use
// taken away. Whoever holds a provider's key can sign anybody in as
// anybody, administrators too, so one administrator who could name a
// provider of their own held every way in there is.
//
// Taking away one that nobody has to use stays one person's: it only shuts
// a way in, and on the day its key is stolen that must not wait.
const SSO = "sso"

// SSOChange is an SSO request: the provider as it will be, one of SAML and
// OIDC, or the one taken away.
type SSOChange struct {
	SAML *saml.Config `json:"saml,omitempty"`
	OIDC *oidc.Setup  `json:"oidc,omitempty"`
	// Remove names the SAML provider taken away, or is "oidc".
	Remove string `json:"remove,omitempty"`
}

// What is the change in words, with what whoever approves it has to
// compare: where people are sent, whose word is taken, and for whom. It
// names no person, because a record copies it in clear; who is left out of
// a rule is Exempt.
func (c SSOChange) What() string {
	switch {
	case c.SAML != nil:
		p := c.SAML
		name := p.Name
		if p.Label != "" {
			name = p.Label + " (" + p.Name + ")"
		}
		keys := []string{}
		certs, _ := p.Certificates()
		for _, k := range certs {
			keys = append(keys, saml.Fingerprint(k))
		}
		what := fmt.Sprintf("let %s sign people in: %s, at %s, by the key %s; %s", name, p.EntityID, p.SSOURL,
			strings.Join(keys, " or "), whom(p.Domains, p.Required, len(p.BreakGlass)))
		if p.AllowUnverified {
			what += "; it takes addresses nobody verified"
		}
		return what + proves(p.MFAContexts, p.PhishingContexts)
	case c.OIDC != nil:
		p := c.OIDC
		name := p.Label()
		if name == "" {
			name = "your organisation's provider"
		}
		what := fmt.Sprintf("let %s sign people in: %s, as the application %s; %s", name, p.Issuer, p.ClientID,
			whom(p.Domains, p.Required, len(p.BreakGlass)))
		if p.Claim == "email" && !p.RequireVerifiedEmail {
			what += "; it takes addresses nobody verified"
		}
		return what + proves(p.MFAACR, p.PhishingACR)
	}
	return "stop signing people in through " + c.Remove + ", which people have to use now"
}

// proves is which of its answers count as two factors here, and so spare
// somebody their passkey.
func proves(two, unphished []string) string {
	all := slices.Concat(two, unphished)
	if len(all) == 0 {
		return ""
	}
	return "; two factors were used when it says " + strings.Join(all, " or ")
}

func whom(domains []string, required bool, exempt int) string {
	if len(domains) == 0 {
		return "for anybody who has access here"
	}
	s := "for " + strings.Join(domains, ", ")
	if required {
		s += fmt.Sprintf(", whose people may then sign in no other way, except %d", exempt)
	}
	return s
}

// Exempt is who may still sign in another way when a provider becomes the
// only one, as whoever decides the request reads them; beside What, as
// Approvers is.
func (r Request) Exempt() string {
	ch, err := ReadSSO(r)
	switch {
	case err != nil:
		return ""
	case ch.SAML != nil && ch.SAML.Required:
		return strings.Join(ch.SAML.BreakGlass, ", ")
	case ch.OIDC != nil && ch.OIDC.Required:
		return strings.Join(ch.OIDC.BreakGlass, ", ")
	}
	return ""
}

// ReadSSO is the change an SSO request asks for.
func ReadSSO(r Request) (SSOChange, error) {
	var ch SSOChange
	if r.Kind != SSO {
		return ch, fmt.Errorf("request %s is a %s", r.ID, r.Kind)
	}
	return ch, json.Unmarshal(r.Payload, &ch)
}

// Equal reports whether two changes would leave the same thing.
func (c SSOChange) Equal(d SSOChange) bool {
	a, aerr := json.Marshal(c)
	b, berr := json.Marshal(d)
	return aerr == nil && berr == nil && string(a) == string(b)
}
