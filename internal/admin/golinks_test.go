// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/qr"
)

func linksOver(set *golink.Set) *LinkHooks {
	return &LinkHooks{
		Now: func(int) (LinksNow, error) {
			var now LinksNow
			for _, l := range set.Links {
				now.Links = append(now.Links, LinkRow{Link: l, Address: "https://harts.example/go/" + l.Name, Came: 12, Did: 3})
			}
			return now, nil
		},
		Add: func(name, title, to string, _ Actor) (golink.Link, error) {
			return set.Add(name, title, to, time.Now())
		},
		Remove: func(name string, _ Actor) error { return set.Remove(name) },
		Code: func(name, as string) ([]byte, error) {
			l, ok := set.Get(name)
			if !ok {
				return nil, golink.ErrNone
			}
			c, err := qr.Encode("https://harts.example/go/" + l.Name)
			if err != nil {
				return nil, err
			}
			if as == "png" {
				return c.PNG(400)
			}
			return []byte(c.SVG("Code for " + l.Title)), nil
		},
	}
}

func TestLinksScreen(t *testing.T) {
	srv, token := setup(t)
	set := &golink.Set{}
	srv.Links = linksOver(set)
	do := func(v url.Values) (int, string, *url.URL) {
		t.Helper()
		res := postForm(t, srv, "/links/do", token, v.Encode())
		at, _ := url.Parse(res.Header().Get("Location"))
		return res.Code, res.Body.String(), at
	}
	if code, _, _ := do(url.Values{"do": {"add"}, "title": {`The "window" <b>`}, "to": {"/book"}}); code != http.StatusSeeOther || len(set.Links) != 1 {
		t.Fatalf("making one: %d %+v", code, set.Links)
	}
	name := set.Links[0].Name
	page := get(t, srv, "/links", token).Body.String()
	whole(t, page)
	for _, want := range []string{"The &#34;window&#34; &lt;b&gt;", "https://harts.example/go/" + name, "12 visitors", "3 of them booked", `aria-label="Code for The &quot;window&quot; &lt;b&gt;"`} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	// What cannot be kept is there to put right.
	if _, body, _ := do(url.Values{"do": {"add"}, "title": {"Elsewhere"}, "to": {"https://evil.example"}}); !strings.Contains(body, `value="Elsewhere"`) || !strings.Contains(body, "a page of this site") {
		t.Error("a link to another site is not refused with what was typed kept")
	}
	if _, _, at := do(url.Values{"do": {"change"}, "name": {name}, "title": {"The window"}, "to": {"/"}}); at.Query().Get("e") != "" || set.Links[0].To != "/" || set.Links[0].Name != name {
		t.Errorf("changing it: %v %+v", at, set.Links)
	}
	for as, kind := range map[string]string{"svg": "image/svg+xml", "png": "image/png"} {
		res := get(t, srv, "/links/code?name="+name+"&as="+as, token)
		if res.Code != http.StatusOK || res.Header().Get("Content-Type") != kind || !strings.Contains(res.Header().Get("Content-Disposition"), name+"."+as) {
			t.Errorf("the code as %s: %d %v", as, res.Code, res.Header())
		}
	}
	for _, bad := range []string{"name=nobody&as=png", "name=" + name + "&as=gif", ""} {
		if res := get(t, srv, "/links/code?"+bad, token); res.Code != http.StatusNotFound {
			t.Errorf("a code for %q: %d", bad, res.Code)
		}
	}
	if _, _, at := do(url.Values{"do": {"remove"}, "name": {name}}); at.Query().Get("e") != "" || len(set.Links) != 0 {
		t.Errorf("removing it: %v", at)
	}
	if _, _, at := do(url.Values{"do": {"remove"}, "name": {name}}); at.Query().Get("e") == "" {
		t.Error("removing it twice is not said")
	}
	if code, _, _ := do(url.Values{"do": {"else"}}); code != http.StatusBadRequest {
		t.Errorf("an action there is none of: %d", code)
	}
}

func TestAnalyticsSaysWhereBuyersCameFrom(t *testing.T) {
	srv, token := setup(t)
	srv.Analytics = &Analytics{
		Read: func(int) ([]analytics.Day, error) {
			return []analytics.Day{{Date: "2026-12-30", Views: 3, Visitors: 2}}, nil
		},
		Buyers: func([]analytics.Day) ([]analytics.SourceRow, string) {
			return []analytics.SourceRow{{Title: "your link “Window”", Visitors: 9, Booked: 2}}, ""
		},
	}
	if page := get(t, srv, "/analytics", token).Body.String(); !strings.Contains(page, "your link “Window”") || !strings.Contains(page, "Too few") {
		t.Error("the screen does not say where they came from, or that they are few")
	}
	srv.Analytics.Buyers = func([]analytics.Day) ([]analytics.SourceRow, string) {
		return []analytics.SourceRow{{Title: "maps", Visitors: 9, Booked: 12}}, "Nearly all came from maps."
	}
	if page := get(t, srv, "/analytics", token).Body.String(); !strings.Contains(page, "Nearly all came from maps.") || strings.Contains(page, "Too few") {
		t.Error("the sentence is not there")
	}
}
