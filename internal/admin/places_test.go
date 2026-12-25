// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
)

// tabsIn is the addresses across the top of a screen, and the one marked as
// the screen itself.
func tabsIn(body string) (paths []string, current string) {
	i := strings.Index(body, `<nav class="tabs"`)
	if i < 0 {
		return nil, ""
	}
	strip := body[i : i+strings.Index(body[i:], "</nav>")]
	for _, m := range regexp.MustCompile(`<a href="([^"]+)"( aria-current="page")?>`).FindAllStringSubmatch(strip, -1) {
		paths = append(paths, m[1])
		if m[2] != "" {
			current += m[1]
		}
	}
	return paths, current
}

// The menu is five places and few entries, and every other screen is a tab
// of one of them: opened, it shows what is beside it and which it is, and
// the menu shows where that is.
func TestEveryScreenIsInTheMenuOrATabOfWhatIs(t *testing.T) {
	if len(groups) != 5 {
		t.Errorf("the menu has %d places", len(groups))
	}
	srv, token := fullyWired(t)
	entries, tabs := 0, 0
	for _, sub := range subjectsOf(destinations) {
		entries++
		var want []string
		for _, d := range sub.Screens {
			want = append(want, d.Path)
			if d.Group != sub.Screens[0].Group {
				t.Errorf("%s is in %s and beside a screen in %s", d.Path, d.Group, sub.Screens[0].Group)
			}
			if (d.Beside == "") != (d.Key == sub.Key) {
				t.Errorf("%s is beside %q, which is not a screen the menu names", d.Path, d.Beside)
			}
		}
		for _, d := range sub.Screens {
			if d.Key == "playground" {
				continue // its own document; see TestOpeningANavEntryMarksIt
			}
			body := get(t, srv, d.Path, token).Body.String()
			got, here := tabsIn(body)
			if len(want) == 1 {
				if got != nil {
					t.Errorf("%s is alone in its subject and has tabs %q", d.Path, got)
				}
				continue
			}
			tabs++
			if !slices.Equal(got, want) || here != d.Path {
				t.Errorf("%s shows the tabs %q with %q marked; they are %q", d.Path, got, here, want)
			}
			mark := "true"
			if d.Key == sub.Key {
				mark = "page"
			}
			if !strings.Contains(body, `<a href="`+want[0]+`" aria-current="`+mark+`" data-others=`) {
				t.Errorf("on %s the menu does not mark %s", d.Path, want[0])
			}
		}
	}
	if entries > 26 || tabs < 25 {
		t.Errorf("%d entries and %d tabs: the menu is a list again", entries, tabs)
	}
}

// A screen below one of a subject's has the way up to it, and no tabs, which
// would say it is one of them.
func TestAScreenBelowASubjectHasNoTabs(t *testing.T) {
	srv, token := fullyWired(t)
	body := get(t, srv, "/agents/new", token).Body.String()
	if got, _ := tabsIn(body); got != nil || !strings.Contains(body, `class="crumbs"`) {
		t.Errorf("tabs %q on a screen below one", got)
	}
}

// Somebody who may not open the screen a subject is named after finds the
// subject under the first they may, and no word of the other.
func TestASubjectIsNamedForWhatSomebodyMayOpen(t *testing.T) {
	srv, token := asRole(t, auth.RoleAuthor)
	body := get(t, srv, "/assistants", token).Body.String()
	if !strings.Contains(body, `<a href="/assistants" aria-current="page"`) || strings.Contains(body, `href="/agents"`) || strings.Contains(body, "/agents&#34;") {
		t.Error("an author's menu does not have Chatbots, or has Jobs, which they cannot open")
	}
	if got, _ := tabsIn(body); slices.Contains(got, "/agents") {
		t.Errorf("an author is shown the tabs %q", got)
	}
}

// A place opens on the first screen in it, in the order somebody chose, and
// an order from before the menu was folded still means what it can.
func TestAPlaceOpensOnItsFirstScreen(t *testing.T) {
	srv, token := fullyWired(t)
	open := func(order string) string {
		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if order != "" {
			req.AddCookie(&http.Cookie{Name: NavOrderCookie, Value: url.QueryEscape(order)})
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		m := regexp.MustCompile(`<h2><a href="([^"]+)">(?:<svg.*?</svg>)?<span>Build</span>`).FindStringSubmatch(rec.Body.String())
		if m == nil {
			t.Fatal("no Build in the menu")
		}
		return m[1]
	}
	if got := open(""); got != "/assist" {
		t.Errorf("Build opens on %q", got)
	}
	if got := open("today,skills,media,pages,design"); got != "/media" {
		t.Errorf("Build opens on %q for somebody who put Media first", got)
	}
}

// A subject opens on the screen it is named after, wherever a module put it
// among its tabs.
func TestASubjectOpensOnTheScreenItIsNamedAfter(t *testing.T) {
	got := subjectsOf([]destination{{Key: "register-evidence", Beside: "register"}, {Key: "pages"}, {Key: "register"}, {Key: "register-sources", Beside: "register"}})
	if len(got) != 2 || got[0].Key != "register" || len(got[0].Screens) != 3 || got[0].Screens[0].Key != "register" {
		t.Errorf("%+v", got)
	}
}
