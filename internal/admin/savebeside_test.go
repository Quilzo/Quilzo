// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
)

// TestTwoPeopleOnTwoPagesAreInNobodysWay: a form opened before somebody else
// changed another page is saved, with theirs kept, and one whose own page was
// changed since is not.
func TestTwoPeopleOnTwoPagesAreInNobodysWay(t *testing.T) {
	srv, token := changeSite(t)
	draft := func() string { return srv.Store.GetRef(site.RefDraft) }
	other := func(page, title string) {
		t.Helper()
		pages := draftPages(t, srv)
		m := map[string]any{"title": title}
		pages[page] = m
		if _, err := site.SaveDraft(srv.Store, pages, "somebody else's", "bo"); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		does, to string
		form     url.Values
		base     string
		own      string
	}{
		{"saving a page", "/save", url.Values{"__name": {"about"}, "title": {"About us"}, "body": {"Who we are."}}, "__base", "about"},
		{"adding a part", "/sections/edit", url.Values{"page": {"index"}, "do": {"add"}, "kind": {"quote"}}, "base", "index"},
		{"removing a page", "/page/delete", url.Values{"name": {"about"}}, "base", "about"},
	} {
		c.form.Set(c.base, draft())
		other("news", c.does)
		if w := postForm(t, srv, c.to, token, c.form.Encode()); w.Code != http.StatusSeeOther {
			t.Errorf("%s after somebody changed another page answered %d", c.does, w.Code)
		}
		if got := valueAt(t, srv, "news", "title"); got != c.does {
			t.Errorf("%s lost what somebody else wrote: %v", c.does, got)
		}
		other(c.own, "Theirs")
		was := draft()
		if w := postForm(t, srv, c.to, token, c.form.Encode()); w.Code != http.StatusConflict || draft() != was {
			t.Errorf("%s after somebody changed the same page answered %d", c.does, w.Code)
		}
		other(c.own, "Mine again")
	}
}
