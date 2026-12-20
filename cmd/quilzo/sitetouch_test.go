// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// touchSite serves fixed pages, as the site would.
func touchSite(pages map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	})
}

const touchHead = `<!doctype html><html lang="en"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width, initial-scale=1"><title>T</title>`

// A row of links 16 pixels square, side by side, fails, each by a selector
// that finds it and its size as laid out; targets of 44 pixels pass, and
// so does a link inside a sentence, which WCAG excepts. So does a link 16
// pixels tall and wider than 24 with room around it: a circle 24 pixels
// across on each meets no other (WCAG's spacing exception).
func TestTouchFindsSmallTargetsAndPassesLargeOnes(t *testing.T) {
	exe := testChromium(t)
	site := touchSite(map[string]string{
		"/small": touchHead + `<style>nav a{display:inline-block;width:16px;height:16px;overflow:hidden;font-size:12px}` +
			`footer a{display:inline-block;width:60px;height:16px;margin:0 8px}</style>` +
			`</head><body><nav id="top"><a href="/a">One</a><a href="/b">Two</a><a href="/c">Three</a></nav>` +
			`<p>Read <a href="/terms">the terms</a> before you start, which say what this is for.</p>` +
			`<footer><a href="/x">Spaced</a></footer></body></html>`,
		"/large": touchHead + `<style>a,button{display:inline-block;min-width:44px;min-height:44px;line-height:44px;margin:4px}</style>` +
			`</head><body><nav><a href="/a">One</a><a href="/b">Two</a></nav><button>Go</button>` +
			`<p>Read <a href="/terms">the terms</a> before you start, which say what this is for.</p></body></html>`,
	})
	r := checkTouch(context.Background(), exe, "", site, []string{"/small", "/large"})
	if !r.Checked {
		t.Fatalf("not checked: %s", r.Why)
	}
	if r.OK || len(r.Pages) != 2 {
		t.Fatalf("%+v", r)
	}
	small, large := r.Pages[0], r.Pages[1]
	if len(small.Small) != 3 {
		t.Fatalf("the small page: %+v", small)
	}
	for _, s := range small.Small {
		if !strings.HasPrefix(s.Selector, "#top > a") || s.Height != 16 || s.Width != 16 {
			t.Errorf("a small target: %+v", s)
		}
	}
	if !strings.Contains(small.Small[1].Selector, "nth-of-type(2)") {
		t.Errorf("the second link is not told from the first: %q", small.Small[1].Selector)
	}
	if len(large.Small) != 0 || large.Viewport != "" || len(large.Hover) != 0 {
		t.Errorf("the large page fails: %+v", large)
	}
	if line := r.Line(); !strings.Contains(line, "3 targets smaller than 24 by 24 pixels") {
		t.Errorf("the line is %q", line)
	}
	// As --json gives it.
	b, _ := json.Marshal(r)
	if !strings.Contains(string(b), `"selector":"#top \u003e a:nth-of-type(1)"`) {
		t.Errorf("%s", b)
	}

	ok := checkTouch(context.Background(), exe, "", site, []string{"/large"})
	if !ok.OK || !strings.HasPrefix(ok.Line(), "works by touch") {
		t.Errorf("44 pixels fails: %+v", ok)
	}
}

// A menu shown only on hover, a viewport that stops zoom, and a page with
// none are each named; a menu that also opens on focus is not.
func TestTouchFindsHoverOnlyMenusAndPagesThatCannotZoom(t *testing.T) {
	exe := testChromium(t)
	menu := `<style>a{display:inline-block;padding:14px}.m ul{display:none}.m:hover ul{display:block}` +
		`.f ul{display:none}.f:hover ul,.f:focus-within ul{display:block}</style></head><body>` +
		`<ul><li class="m"><a href="/x">Menu</a><ul><li><a href="/y">Inside</a></li></ul></li>` +
		`<li class="f"><a href="/x2">Other</a><ul><li><a href="/y2">Inside</a></li></ul></li></ul></body></html>`
	site := touchSite(map[string]string{
		"/hover":   touchHead + menu,
		"/nozoom":  `<!doctype html><html><head><meta name="viewport" content="width=device-width, user-scalable=no"></head><body><p>Hi</p></body></html>`,
		"/nometa":  `<!doctype html><html><head></head><body><p>Hi</p></body></html>`,
		"/limited": `<!doctype html><html><head><meta name="viewport" content="width=device-width, maximum-scale=1"></head><body><p>Hi</p></body></html>`,
	})
	r := checkTouch(context.Background(), exe, "", site, []string{"/hover", "/nozoom", "/nometa", "/limited", "/gone"})
	if !r.Checked || r.OK {
		t.Fatalf("%+v", r)
	}
	if h := r.Pages[0].Hover; len(h) != 1 || h[0] != ".m:hover ul" {
		t.Errorf("hover only: %q", h)
	}
	for i, want := range []string{"user-scalable=no", "no viewport meta tag", "maximum-scale=1"} {
		if v := r.Pages[i+1].Viewport; !strings.Contains(v, want) {
			t.Errorf("%s: %q", r.Pages[i+1].Path, v)
		}
	}
	if p := r.Pages[4]; p.Problem != "the site answers 404" {
		t.Errorf("a page that is not there: %+v", p)
	}
}

// Without a browser the line says so, and site check still answers.
func TestTouchIsNotCheckedWithoutABrowser(t *testing.T) {
	root, design := builtSite(t)
	c, err := checkSite(root, design)
	if err != nil {
		t.Fatal(err)
	}
	if c.Touch == nil || c.Touch.Checked || !strings.Contains(c.Touch.Line(), "no browser") {
		t.Fatalf("%+v", c.Touch)
	}
}
