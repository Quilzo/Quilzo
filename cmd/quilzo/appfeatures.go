// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/webpush"
)

// What the installed app does beyond installing, each off until it is
// turned on (the app.* settings), and what `quilzo site check` says of
// each: whether it is on, and whether it is set up so it works.

// appFeature is one of them, as site check reports it.
type appFeature struct {
	// Name is what it is, in a word or two; Setting turns it on.
	Name    string `json:"name"`
	Setting string `json:"setting"`
	On      bool   `json:"on"`
	// Ready says that, on, it is set up so it works; Says what it does,
	// or what stops it.
	Ready bool   `json:"ready"`
	Says  string `json:"says"`
}

// androidApp is the store app the settings name, nil when they name none,
// and an error when what they name does not check.
func androidApp(cfg *config.Config) (*public.AndroidApp, error) {
	pkg := strings.TrimSpace(cfg.Raw("app.android.package"))
	prints := strings.TrimSpace(cfg.Raw("app.android.sha256_fingerprints"))
	if pkg == "" && prints == "" {
		return nil, nil
	}
	if pkg == "" {
		return nil, fmt.Errorf("app.android.sha256_fingerprints is set and app.android.package is not, " +
			"so the statement would name no app")
	}
	if err := config.AndroidPackage(pkg); err != nil {
		return nil, err
	}
	fp, err := config.AndroidFingerprints(prints)
	if err != nil {
		return nil, err
	}
	if len(fp) == 0 {
		return nil, fmt.Errorf("app.android.package is set and app.android.sha256_fingerprints is not, so " +
			"the phone could not tell the app is the site's")
	}
	return &public.AndroidApp{Package: pkg, Fingerprints: fp}, nil
}

// appFeatures says, of each app feature, whether it is on and set up.
func appFeatures(root string, st *public.Site) []appFeature {
	cfg, err := loadConfig(root)
	if err != nil {
		cfg = config.New()
	}
	var out []appFeature

	store := appFeature{Name: "store app", Setting: "app.android.package"}
	app, aerr := androidApp(cfg)
	switch {
	case aerr != nil:
		store.On, store.Says = true, aerr.Error()+"; no statement is served"
	case app == nil:
		store.Says = "off: no Android app opens the site full screen"
	default:
		store.On, store.Ready = true, true
		store.Says = fmt.Sprintf("%s, signed with %s, named at %s", app.Package,
			plural(len(app.Fingerprints), "a certificate", fmt.Sprintf("%d certificates", len(app.Fingerprints))), public.AssetLinksPath)
		if base := strings.TrimSpace(st.BaseURL); !strings.HasPrefix(base, "https://") {
			store.Ready = false
			store.Says += "; a phone reads it only over https, and site.base_url is " +
				map[bool]string{true: "not set", false: base}[base == ""]
		}
	}
	out = append(out, store)

	push := appFeature{Name: "push", Setting: "app.push", On: cfg.Bool("app.push")}
	switch {
	case !push.On:
		push.Says = "off: no notifications are offered"
	case st.Push == nil:
		push.Says = "on, and not offered: the site's key cannot be had; run quilzo site --prepare as the store's owner"
	case !strings.HasPrefix(strings.TrimSpace(st.BaseURL), "https://"):
		push.Says = "on, and not working: a browser subscribes only on https, and a push service is told the site's " +
			"https address as who sends; set site.base_url"
	default:
		subs, _ := pushSubs(root).All()
		push.Ready = true
		push.Says = fmt.Sprintf("offered at %s; %d asked for them", public.NotificationsPath, len(webpush.ForAll(subs)))
	}
	out = append(out, push)

	forms := appFeature{Name: "offline forms", Setting: "app.offline_forms", On: cfg.Bool("app.offline_forms")}
	switch {
	case !forms.On:
		forms.Says = "off: a form sent with no connection fails, as on any site"
	case st.Forms == nil:
		forms.Ready = true
		forms.Says = "on, with nothing to keep: the site has no forms of its own"
	case !strings.HasPrefix(strings.TrimSpace(st.BaseURL), "https://") &&
		!strings.HasPrefix(strings.TrimSpace(st.BaseURL), "http://localhost"):
		forms.Says = "on, and not working: a browser runs the service worker only on https; set site.base_url"
	default:
		forms.Ready = true
		forms.Says = "a form sent to /form/ with no connection is kept on the device and sent when it returns; " +
			"bookings, accounts, the newsletter, payment, forms with a file and forms with a field marked sensitive are not"
	}
	out = append(out, forms)
	return out
}
