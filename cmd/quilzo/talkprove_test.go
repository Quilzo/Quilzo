// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/site"
)

// A site as Quilzo builds one passes the last check, on both screens, and
// each thing that does not work for its visitors is found and named.
func TestAChangeIsProvedAsItsVisitorsWouldUseIt(t *testing.T) {
	chrome := testChromium(t)
	root, tpl := tryingSite(t)
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := pagesOrNone(s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("browser.path", chrome, "the test's browser", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	browserTestLaunch = func(ctx context.Context) (*cdp.Browser, error) {
		return cdp.Launch(ctx, cdp.Options{Path: chrome, Profile: filepath.Join(t.TempDir(), "p"), Stderr: io.Discard})
	}
	t.Cleanup(func() { browserTestLaunch = nil })
	by := admin.Actor{Name: "dana", Role: auth.RoleAdmin, Scope: "/"}
	prove := func(names ...string) []string {
		t.Helper()
		got, err := proveSite(context.Background(), root, s, tpl, pages, names, by, "stand-in")
		if err != nil {
			t.Fatal(err)
		}
		if !got.Drawn {
			t.Errorf("%v were not drawn", names)
		}
		var out []string
		for _, f := range got.Found {
			if !f.Fix {
				f.Detail = "for the person: " + f.Detail
			}
			out = append(out, f.Page+" "+f.Detail)
		}
		return out
	}
	names := slices.Sorted(maps.Keys(pages))
	for batch := range slices.Chunk(names, maxTried) {
		if got := prove(batch...); len(got) > 0 {
			t.Errorf("a site that is right: %q", got)
		}
	}

	// A form whose layout leaves out what every form needs is refused by
	// the site, however well it is filled in.
	if err := os.WriteFile(filepath.Join(tpl, "spoiled.html"), []byte(`<!doctype html><html lang="en"><meta name=viewport content="width=device-width"><title>{{ page.title }}</title><h1>{{ page.title }}</h1>
<form method="post" action="/form/contact"><label>Your name <input name="name" required></label><button>Send</button></form>`), 0o644); err != nil {
		t.Fatal(err)
	}
	cta := func(m map[string]any) []any { return []any{map[string]any{"cta": m}} }
	pages["spoiled"] = map[string]any{"title": "Write to us", "layout": "spoiled"}
	pages["no-form"] = map[string]any{"title": "Ask us", "form": "never-made", "sections": cta(map[string]any{"title": "Ask", "body": "Do.", "cta_label": "Home", "cta_href": "/"})}
	pages["idle"] = map[string]any{"title": "Idle", "sections": cta(map[string]any{"title": "Come in", "body": "Do.", "cta_label": "Book now", "cta_href": "#nowhere"})}
	pages["pictures"] = map[string]any{"title": "Pictures", "sections": []any{map[string]any{"split": map[string]any{"title": "See", "paragraphs": []any{"It."},
		"image": "/media/gone", "alt": "Gone"}}}}
	pages["for-members"] = map[string]any{"title": "Only for members", "members_only": true, "sections": cta(map[string]any{"title": "Come in", "body": "Do.", "cta_label": "Rules", "cta_href": "#none"})}
	got := prove("spoiled", "no-form", "idle", "pictures", "for-members")
	for _, want := range []string{"spoiled has a form that does not take an answer: sending it answers 422", "no-form is to have the form “never-made”",
		"idle has “Book now” to press", "pictures shows a picture that is not there: /media/gone", "for-members has “Rules” to press"} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Errorf("%q is not in %q", want, got)
		}
	}
	if len(got) != 5 {
		t.Errorf("and there is more: %q", got)
	}

	// With accounts off nobody can open a page for members, which is the
	// owner's to know and not the model's to mend.
	if err := cfg.Set("site.members", "off", "", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	delete(pages["for-members"].(map[string]any), "sections")
	if got = prove("for-members"); len(got) != 1 || !strings.HasPrefix(got[0], "for-members for the person: is for people with an account, and accounts are off") {
		t.Errorf("%q", got)
	}

	// The draft is as it was, and nobody who only visits can have any of it.
	if now, _ := pagesOrNone(s, s.GetRef(site.RefDraft)); now["spoiled"] != nil {
		t.Error("what was tried is in the draft")
	}
}
