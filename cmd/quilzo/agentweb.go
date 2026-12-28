// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/web"
	"github.com/quilzo/quilzo/internal/websearch"
)

// A run's reach onto the web without a browser (internal/web): reading an
// address through the client that refuses private addresses, and searching
// through the provider agents.search names, with its key sealed.

// holdsWeb reports whether a manifest holds any of the web's capabilities.
func holdsWeb(m agent.Manifest) bool {
	for _, c := range m.Capabilities {
		if agent.IsWeb(c) {
			return true
		}
	}
	return false
}

// webClient reaches the web for an agent, and only the public one.
func webClient() *fetch.Client { return fetch.For("agent-web") }

// webGet reads an address for an agent: a variable so a test can stand in
// for the web. Every address a redirect leads to is put to hop, which holds
// it to the agent's declaration, before anything is sent there.
var webGet = func(ctx context.Context, address string, hop func(*url.URL) error) (web.Page, error) {
	c := webClient()
	c.Limits = fetch.Limits{MaxBytes: web.MaxFetched, Timeout: 20 * time.Second, MaxRedirects: 3}
	c.Redirect = hop
	r, err := c.Get(ctx, address)
	if err != nil {
		return web.Page{}, err
	}
	return web.Page{URL: r.FinalURL, ContentType: r.ContentType, Body: r.Body}, nil
}

// webSearchDo asks a search provider: a variable so a test can stand in for
// one. A provider on the operator's own network is reached there and only
// there; every other only at a public address.
var webSearchDo = func(local bool) websearch.Do {
	return func(ctx context.Context, method, address string, body []byte, headers map[string]string) (int, []byte, error) {
		c := fetch.For("agent-search")
		c.Limits = fetch.Limits{MaxBytes: 2 << 20, Timeout: 20 * time.Second}
		if local {
			c.Reach = fetch.OnThisNetwork
		}
		r, err := c.Do(ctx, method, address, body, headers)
		if err != nil {
			return 0, nil, err
		}
		return r.Status, r.Body, nil
	}
}

// newWebDriver is a run's web driver. Each host it reads from is in the log,
// against the run, as those its other ways out reach are.
func newWebDriver(root string, m agent.Manifest, sess *agent.Session, caller *Caller, model assist.Model, runID string) *web.Driver {
	d := &web.Driver{Session: sess, Get: webGet, Reached: func(host string) {
		detail := map[string]string{"agent": m.Name, "host": host, "port": "443", "method": "GET", "via": "web"}
		if runID != "" {
			detail["run"] = runID
		}
		record(root, actorRecord(caller, "agent.egress", audit.Success, m, model, detail))
	}}
	cfg := mustConfig(root)
	if p, ok := websearch.Get(strings.TrimSpace(cfg.Raw("agents.search"))); ok {
		d.Search, d.Do, d.Base = p, webSearchDo(p.Local), cfg.Raw("agents.search_url")
		d.Key = func() (string, error) { return readSecret(root, p.Secret()) }
	}
	return d
}
