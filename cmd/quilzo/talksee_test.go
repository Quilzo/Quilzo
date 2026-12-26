// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/site"
)

// A page nobody has published is used and drawn as a visitor would have
// it, and the site is as it was after.
func TestAnUnpublishedPageIsUsedAndDrawn(t *testing.T) {
	chrome := testChromium(t)
	root, tpl := builtSite(t)
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	draft, live := s.GetRef(site.RefDraft), s.GetRef(site.RefLive)
	pages, err := pagesOrNone(s, draft)
	if err != nil {
		t.Fatal(err)
	}
	pages["only-here"] = map[string]any{"title": "Seen by nobody yet", "sections": []any{
		map[string]any{"cta": map[string]any{"title": "Come in", "body": "A page in the making.", "cta_label": "Go to the front", "cta_href": "/"}},
	}}
	pages["broken"] = map[string]any{"title": "Broken", "layout": "no-such-layout"}
	by := admin.Actor{Name: "dana", Role: auth.RoleAdmin, Scope: "/"}
	said, err := usePage(root, s, tpl, pages, "only-here", []buildchat.Doing{{Press: "Go to the front"}, {Fill: "No such field", Value: "x"}}, by, "stand-in")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/only-here answered 200", "Seen by nobody yet", "1. ", "2. ", "not done"} {
		if !strings.Contains(said, want) {
			t.Errorf("%q is not in:\n%s", want, said)
		}
	}
	if said, err = usePage(root, s, tpl, pages, "broken", nil, by, "stand-in"); err != nil || !strings.Contains(said, "500") || !strings.Contains(said, "no-such-layout") {
		t.Errorf("a page that cannot be made does not say why: %v\n%s", err, said)
	}
	// A part put on a page whose layout draws none is found, not lost.
	if err := os.WriteFile(filepath.Join(tpl, "bare.html"), []byte("<!doctype html><title>{{ page.title }}</title><h1>{{ page.title }}</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	pages["hidden"] = map[string]any{"title": "Hidden", "layout": "bare", "sections": []any{
		map[string]any{"cta": map[string]any{"title": "Come in", "body": "x", "cta_label": "Go", "cta_href": "/"}}}}
	tried, err := trySite(root, s, tpl, pages, []string{"only-here", "hidden"})
	if err != nil {
		t.Fatal(err)
	}
	unseen := []string{}
	for _, f := range tried.Found {
		if f.Fix && strings.Contains(f.Detail, "sections nobody sees") {
			unseen = append(unseen, f.Page+" "+f.Detail)
		}
	}
	if len(unseen) != 1 || !strings.HasPrefix(unseen[0], "hidden ") || !strings.Contains(unseen[0], "These do: page") {
		t.Errorf("hidden parts found: %q", unseen)
	}
	browserTestLaunch = func(ctx context.Context) (*cdp.Browser, error) {
		return cdp.Launch(ctx, cdp.Options{Path: chrome, Profile: filepath.Join(t.TempDir(), "p"), Stderr: io.Discard})
	}
	t.Cleanup(func() { browserTestLaunch = nil })
	for _, phone := range []bool{false, true} {
		pic, err := seePage(context.Background(), root, s, tpl, pages, "only-here", phone, 1)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(pic.Image))
		if err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{false: cdp.DefaultWidth, true: browser.PhoneWidth}[phone]; img.Bounds().Dx() != want || pic.Part != 1 || pic.Parts < 1 {
			t.Errorf("phone %v: %v, part %d of %d", phone, img.Bounds(), pic.Part, pic.Parts)
		}
	}
	browserTestLaunch = func(context.Context) (*cdp.Browser, error) { return nil, errors.New("it would not start") }
	if _, err := seePage(context.Background(), root, s, tpl, pages, "only-here", false, 1); err == nil || !strings.Contains(err.Error(), "would not start") {
		t.Errorf("a browser that did not start: %v", err)
	}
	if s.GetRef(site.RefDraft) != draft || s.GetRef(site.RefLive) != live {
		t.Error("trying a page moved the site")
	}
}
