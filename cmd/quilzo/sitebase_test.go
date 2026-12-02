// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crypto/tls"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/render"
	"net/http"
	"net/http/httptest"
)

// Finding STACK-F11. The reference compose gives the site
// --base-url https://DOMAIN:PORT, the port being the one Caddy is published
// on, so the sitemap and canonical links are right on any port; on 443 they
// named :443. The site's address leaves out the scheme's own port.
func TestTheSiteBaseURLLeavesOutTheSchemesOwnPort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w = out.New(false)
	root := filepath.Join(t.TempDir(), "st")
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	design := &Design{Layouts: render.OneLayout(`<!doctype html><title>x</title>`)}
	for flag, want := range map[string]string{
		"https://localhost:443":   "https://localhost",
		"https://localhost:18543": "https://localhost:18543",
	} {
		st, err := siteFor(root, design, siteOpts{BaseURL: flag})
		if err != nil {
			t.Fatal(err)
		}
		if st.BaseURL != want {
			t.Errorf("--base-url %s: the site is at %s, want %s", flag, st.BaseURL, want)
		}
	}
}

// An export given the site's address with its scheme's own port names the
// site without it, as the site and site.base_url do (config.SiteBase).
// `quilzo export wxr --base-url https://example.org:443` wrote
// https://example.org:443/... into the channel and every item's link.
func TestAnExportLeavesOutTheSchemesOwnPort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w = out.New(false)
	root := filepath.Join(t.TempDir(), "st")
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	putDraftPage(t, root, "about-us", map[string]any{"title": "About us"})
	dir := filepath.Join(t.TempDir(), "export")
	if err := cmdExport(root, []string{"wxr", "--to", dir, "--ref", "draft", "--base-url", "https://example.org:443"}); err != nil {
		t.Fatal(err)
	}
	var found bool
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(body), "example.org:443") {
			t.Errorf("%s names the site with :443", strings.TrimPrefix(path, dir))
		}
		found = found || strings.Contains(string(body), "https://example.org/")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Error("no file of the export names the site at https://example.org/")
	}
}

// Behind a proxy that ends TLS, the site's API takes the scheme of
// site.base_url for a request to its host, so a DPoP proof signed for the
// address a pipeline used is a proof for this request; a request to any
// other host keeps its own scheme, and with no base address there is no
// hook.
func TestTheSitesOriginBehindAProxyIsItsBaseAddress(t *testing.T) {
	o := siteOrigin("https://trust.example.org/")
	req := func(host string, secure bool) *http.Request {
		r := httptest.NewRequest("POST", "http://"+host+"/api/v1/evidence/import", nil)
		r.Host = host
		if secure {
			r.TLS = &tls.ConnectionState{}
		}
		return r
	}
	if got := o(req("trust.example.org", false)); got != "https://trust.example.org" {
		t.Errorf("the base host behind a proxy: %s", got)
	}
	if got := o(req("10.0.0.5:8090", false)); got != "http://10.0.0.5:8090" {
		t.Errorf("another host: %s", got)
	}
	if siteOrigin("") != nil || siteOrigin("not a url") != nil {
		t.Error("an origin hook with no base address")
	}
}
