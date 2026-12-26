// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/api"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/vector"
)

// contentAPI puts the content API in front of the public site. It is nil in a
// program that holds the public part alone (commandline.go): it answers people
// with tokens for the store, which that part does not have.
var contentAPI func(root string, f siteFlags, s *store.Store, serving site.Env, sh *shieldHost, public http.Handler) (http.Handler, error)

// withContentAPI is the site with the content API at /api/.
//
// The API shares the listener but not the routing. Mounted apart from
// the public site because it is a different product with different
// authentication, and interleaving them would mean one mistake in the
// public handler reaching authenticated endpoints.
func withContentAPI(root string, f siteFlags, s *store.Store, serving site.Env, sh *shieldHost,
	public http.Handler) (http.Handler, error) {
	// The vector index is built from what is live at the same moments as the
	// search index. Rebuilding per request would embed every page to answer
	// one query, so it is rebuilt once per publish, when it is next asked for.
	var vecIndex *vector.Index
	var vecMu sync.Mutex
	if live := s.GetRef(serving.Ref); live != "" {
		if pages, err := site.PagesAt(s, live); err == nil {
			vecIndex = vector.Build(live, site.WithBlocks(pages), search.Tokenise)
			vp, vt := vecIndex.Size()
			fmt.Fprintf(os.Stderr, "  %svectors: %d page(s), %d term(s), model %s%s\n",
				noteDim, vp, vt, vecIndex.Model, noteReset)
		}
	}
	pol, perr := loadPolicy(root)
	toks, terr := loadTokens(root)
	if perr != nil || terr != nil {
		return nil, fmt.Errorf("the API needs an access policy and a token store")
	}
	cfg, cerr := loadConfig(root)
	if cerr != nil {
		return nil, cerr
	}
	apiSrv := &api.Server{
		Origin: siteOrigin(cfg.Raw("site.base_url")),
		Store:  s, Policy: pol, Tokens: sh.gate(toks),
		Once:       keysAt(root),
		OnBadToken: sh.badToken,
		Shield:     func() (time.Time, bool) { return sh.off("api") },
		Writable:   f.apiWritable,
		Limits: api.Limits{
			PerMinute: cfg.Int("api.rate.per_minute"),
			Burst:     cfg.Int("api.rate.burst"),
		},
		// The two limits the settings table offered and nothing read.
		// See internal/api/limits.go.
		MaxPage:      cfg.Int("api.page.max"),
		MaxBody:      cfg.Int("api.body.max_bytes"),
		Throttle:     throttle.New(throttlePolicy(cfg)),
		ReloadTokens: tokenReloader(root, toks),
		// The access rules too: a grant revoked on the command line
		// stops working here without waiting for a restart.
		ReloadPolicy: policyReloader(root, pol),
		Tokenise:     search.Tokenise,
		Vectors: func() *vector.Index {
			live := s.GetRef(serving.Ref)
			vecMu.Lock()
			defer vecMu.Unlock()
			if live == "" || (vecIndex != nil && vecIndex.Commit == live) {
				return vecIndex
			}
			if pages, perr := site.PagesAt(s, live); perr == nil {
				vecIndex = vector.Build(live, pages, search.Tokenise)
			}
			return vecIndex
		},
		OnAuthFailure: func(source string, failures int) {
			// The reaction ASVS 5.0 asks for above five failures an hour.
			// An audit record rather than an email, because this program
			// does not send email and a control that claims to notify
			// somebody and does not is worse than one that does not claim.
			record(root, audit.Record{
				Action: "auth.failures", Resource: "/api",
				Outcome: audit.Denied, Principal: source,
				// Unknown, not service: nobody proved who they were, which is
				// what failing to authenticate means. The identifier is the
				// address the attempts came from.
				Kind: audit.KindUnknown,
				Detail: map[string]string{
					"failures": fmt.Sprintf("%d", failures),
					"surface":  "api",
				},
			})
		},
		Types: func() (*schema.Store, error) { return schema.Load(root) },
		OnWrite: func(principal, page, commit string) {
			record(root, audit.Record{
				Action: "api.write", Resource: "/" + page,
				Outcome: audit.Success, Principal: principal,
				// Verified: the caller presented a token that
				// authenticated. This is the one place that word is fully
				// earned outside a sign-in.
				Kind: audit.KindService, Verified: true,
				Detail: map[string]string{"commit": commit},
			})
		},
	}
	apiHandler := apiSrv.Handler()
	both := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		public.ServeHTTP(w, r)
	})

	mode := "read-only"
	if f.apiWritable {
		mode = "writable"
	}
	fmt.Fprintf(os.Stderr, "  %sapi: /api/v1, %s%s\n", noteDim, mode, noteReset)
	if f.apiWritable {
		// If-None-Match: * named beside If-Match, because If-Match: *
		// is true only of a page that exists (RFC 9110 §13.1.1) and no
		// longer creates one: this said every write needs If-Match, and
		// a page made by it was refused 412.
		fmt.Fprintf(os.Stderr, "  %severy write needs If-Match, or "+
			"If-None-Match: * to create a page, and goes through the same "+
			"content-type gate as the CLI%s\n", noteDim, noteReset)
	}
	return both, nil
}
