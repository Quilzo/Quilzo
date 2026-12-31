// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/oidc"
)

// The identity providers people sign in through, SAML and OpenID Connect,
// changed in one place, whichever screen or command asks: a second
// administrator approves one added or changed (dual.SSO).

// changeSSO asks for a change to the identity providers and, where nobody
// else has to approve it, makes it. It reports whether it was made.
func changeSSO(root string, c *Caller, ch dual.SSOChange) (bool, error) {
	if err := authorise(root, c, auth.ActGrant, "/"); err != nil {
		return false, fmt.Errorf("single sign-on decides who can become an administrator, "+
			"so it is for an administrator of the whole site: %w", err)
	}
	waits, err := ssoWaits(root, ch)
	if err != nil {
		return false, err
	}
	if waits {
		apply, err := proposeSecond(root, c, dual.SSO, ch.What(), ch, "")
		if err != nil || !apply {
			return false, err
		}
	}
	return true, applySSO(root, ch, c, nil)
}

// ssoWaits reports whether a change to the identity providers takes a
// second administrator: every one but taking away a provider nobody has to
// use (dual.SSO).
func ssoWaits(root string, ch dual.SSOChange) (bool, error) {
	if ch.Remove == "" {
		return true, nil
	}
	if ch.Remove == "oidc" {
		cfg, err := loadOIDC(root)
		if err != nil || cfg == nil {
			// One that cannot be read signs nobody in and holds nobody to it.
			return false, nil
		}
		return cfg.Required, nil
	}
	p, err := findSAML(root, ch.Remove)
	if err != nil {
		return false, err
	}
	return p.Required, nil
}

// applySSO makes a change to the identity providers and records it, as by,
// with who else had a part in it (about).
func applySSO(root string, ch dual.SSOChange, by *Caller, about map[string]string) error {
	said := func(action string, d map[string]string) error {
		maps.Copy(d, about)
		return recordE(root, by.auditRecord(action, "/", audit.Success, d))
	}
	switch {
	case ch.SAML != nil:
		c := *ch.SAML
		if err := saveSAML(root, c); err != nil {
			return err
		}
		return said("saml.add", map[string]string{
			"provider": c.Name, "entity": c.EntityID, "certs": fmt.Sprint(len(c.Certs)),
			"domains": strings.Join(c.Domains, ","), "required": fmt.Sprint(c.Required),
			"verified_attribute": c.VerifiedAttribute, "allow_unverified": fmt.Sprint(c.AllowUnverified)})
	case ch.OIDC != nil:
		c := *ch.OIDC
		if err := checkOIDC(root, &c); err != nil {
			return err
		}
		if err := saveJSON(oidcPath(root), &c); err != nil {
			return err
		}
		// The secret of the provider before this one is of no more use.
		if err := changeOIDCSecrets(root, func(f oidcSealed) {
			maps.DeleteFunc(f, func(key string, _ oidcSealedOne) bool { return key != oidcSecretFor(&c) })
		}); err != nil {
			return err
		}
		return said("oidc.configure", map[string]string{
			"issuer": c.Issuer, "client": c.ClientID, "claim": c.Claim,
			"provider": c.Provider, "domains": strings.Join(c.Domains, ","), "required": fmt.Sprint(c.Required),
			"mfa_acr": strings.Join(c.MFAACR, " "), "phishing_acr": strings.Join(c.PhishingACR, " ")})
	case ch.Remove == "oidc":
		if err := os.Remove(oidcPath(root)); errors.Is(err, os.ErrNotExist) {
			return errNotFound{errors.New("no OpenID Connect provider is set up")}
		} else if err != nil {
			return err
		}
		if err := changeOIDCSecrets(root, func(f oidcSealed) { clear(f) }); err != nil {
			return err
		}
		return said("oidc.remove", map[string]string{})
	case ch.Remove != "":
		if err := removeSAML(root, ch.Remove); err != nil {
			return err
		}
		return said("saml.remove", map[string]string{"provider": ch.Remove})
	}
	return errors.New("this request changes no identity provider")
}

// checkOIDC completes a provider's settings and says what is wrong with
// them, down to whether its address may be reached from here.
func checkOIDC(root string, cfg *oidc.Setup) error {
	if err := cfg.Complete(); err != nil {
		return err
	}
	if oidcRedirect(root, cfg) == "" {
		return errors.New("say where the provider sends people back to, with --redirect-uri https://cms.example" +
			oidc.CallbackPath + ", or set admin.base_url")
	}
	sso, err := ssoClient(root)
	if err != nil {
		return err
	}
	if _, err := sso.ValidateURL(cfg.Issuer); err != nil {
		return ssoReachHint(fmt.Errorf("the provider's address is not usable: %w", err))
	}
	return nil
}

func oidcRemove(root string) error {
	if _, err := os.Stat(oidcPath(root)); err != nil {
		return errNotFound{errors.New("no OpenID Connect provider is set up")}
	}
	done, err := changeSSO(root, resolveCaller(root, ""), dual.SSOChange{Remove: "oidc"})
	if err != nil || !done {
		return err
	}
	if w.JSON(map[string]any{"removed": true}) {
		return nil
	}
	w.Human("removed; nobody can sign in through it\n")
	return nil
}

// oidcSecretCmd is `quilzo oidc secret`: the client secret, read as every
// credential is and sealed for the provider it belongs to: the one set up,
// or, before there is one, the one waiting for a second administrator.
func oidcSecretCmd(root string, args []string) error {
	fs := flag.NewFlagSet("secret", flag.ContinueOnError)
	clientID := fs.String("client-id", "", "the application it is for, when another provider waits to be approved")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	all, err := oidcSetups(root)
	if err != nil {
		return err
	}
	var cfg *oidc.Setup
	for _, c := range all {
		if cfg == nil && (*clientID == "" || c.ClientID == *clientID) {
			cfg = c
		}
	}
	if cfg == nil {
		return errNotFound{errors.New("no such provider is set up or waiting to be: quilzo oidc configure first")}
	}
	value, err := secretValue()
	if err != nil {
		return err
	}
	if err := keepOIDCSecret(root, cfg, value, caller); err != nil {
		return err
	}
	if w.JSON(map[string]any{"kept": true, "issuer": cfg.Issuer, "client_id": cfg.ClientID}) {
		return nil
	}
	w.Human("the client secret for %s is kept, sealed. It is never shown again.\n", cfg.Issuer)
	if os.Getenv(oidcSecretEnv) != "" {
		w.Human("  %s%s is set in this environment, and wins over the sealed one while it is%s\n", yellow, oidcSecretEnv, reset)
	}
	return nil
}

// oidcSetups are the provider set up and those waiting for a second
// administrator, in that order.
func oidcSetups(root string) ([]*oidc.Setup, error) {
	cfg, err := loadOIDC(root)
	if err != nil {
		return nil, err
	}
	var out []*oidc.Setup
	if cfg != nil {
		out = append(out, cfg)
	}
	pend, err := dualStore(root).Pending(time.Now())
	if err != nil {
		return nil, err
	}
	for _, r := range pend {
		if ch, err := dual.ReadSSO(r); err == nil && ch.OIDC != nil {
			out = append(out, ch.OIDC)
		}
	}
	return out, nil
}
