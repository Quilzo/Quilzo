// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
)

// A page for members is a yes or a no in the editor, whether or not it has a
// type, and whatever is sent for it but a clear no keeps it closed.
func TestAPageForMembersIsAYesOrNo(t *testing.T) {
	for _, typed := range []bool{false, true} {
		srv, token := setup(t)
		name := "staff"
		if typed {
			withTypes(t, srv)
			name = "index"
		}
		put := func(v any) {
			t.Helper()
			pages, err := site.PagesAt(srv.Store, site.RefDraft)
			if err != nil {
				t.Fatal(err)
			}
			pages[name] = map[string]any{"title": "Staff", "body": "The key.", "members_only": v, "featured": true}
			if _, err := site.SaveDraft(srv.Store, pages, "staff", "test"); err != nil {
				t.Fatal(err)
			}
		}
		saved := func(sent string) any {
			t.Helper()
			form := url.Values{"__name": {name}, "__base": {srv.Store.GetRef(site.RefDraft)},
				"title": {"Staff"}, "body": {"The key."}, "members_only": {sent}, "featured": {"No"}}
			if w := save(t, srv, token, form); w.Code != http.StatusSeeOther {
				t.Fatalf("the save answered %d: %s", w.Code, w.Body.String())
			}
			pages, _ := site.PagesAt(srv.Store, site.RefDraft)
			body := pages[name].(map[string]any)
			if body["featured"] != false {
				t.Errorf("featured is %#v after No", body["featured"])
			}
			return body["members_only"]
		}
		for _, held := range []any{true, "True", "yes"} {
			put(held)
			page := get(t, srv, "/page/"+name, token).Body.String()
			if !strings.Contains(page, `<select id="f-members_only"`) || !strings.Contains(page, `<option value="Yes" selected>`) {
				t.Errorf("typed %v: a page holding %#v is not drawn as a yes", typed, held)
			}
		}
		for sent, want := range map[string]any{"Yes": true, "True": true, "yes": true, "yess": true,
			"No": false, "false": false, "": nil} {
			put(true)
			if got := saved(sent); got != want {
				t.Errorf("typed %v: %q is stored as %#v, want %#v", typed, sent, got, want)
			}
		}
	}
}
