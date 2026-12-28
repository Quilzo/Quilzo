// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
)

// What every visitor meets the moment it is changed, with no draft in
// between, takes the right to publish. An author took a link out of the menu
// of a live site by it.
func TestWhatVisitorsSeeAtOnceTakesTheRightToPublish(t *testing.T) {
	srv, tok := scoped(t, auth.Binding{Principal: "jun", Role: auth.RoleAuthor, Resource: "/"},
		auth.Binding{Principal: "pat", Role: auth.RolePublisher, Resource: "/"})
	srv.Languages = &Languages{Load: func() (*i18n.Config, error) { return nil, nil }, Save: func(*i18n.Config) error { return nil }}
	for path, form := range map[string]string{
		"/structure/menu":             "menu=main&label=Main",
		"/structure/menu/item/remove": "menu=main&id=a",
		"/structure/vocabulary":       "vocabulary=topics&label=Topics",
		"/structure/term/remove":      "vocabulary=topics&term=a",
		"/listings/save":              "name=news",
		"/listings/remove":            "name=news",
		"/languages/add":              "locale=fr",
		"/forms/close":                "form=contact",
	} {
		if w := postForm(t, srv, path, tok["jun"], form); w.Code != http.StatusForbidden {
			t.Errorf("an author at %s: %d", path, w.Code)
		}
		if w := postForm(t, srv, path, tok["pat"], form); w.Code == http.StatusForbidden {
			t.Errorf("a publisher at %s: %d", path, w.Code)
		}
	}
}

// A picture on the live site is not deleted from under it.
func TestAPictureVisitorsSeeIsNotDeleted(t *testing.T) {
	srv, tok := admins(t, "dana")
	lib, err := medialib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	used := true
	srv.Media = &Media{Library: func() (*medialib.Library, error) { return lib, nil }, Options: func() media.Options { return media.Options{} },
		InUse: func(string) (bool, error) { return used, nil }}
	w := postForm(t, srv, "/media/delete", tok["dana"], "id=abc")
	if to := w.Header().Get("Location"); !strings.Contains(to, "live+site") && !strings.Contains(to, "live%20site") {
		t.Errorf("a picture in use: %d %q", w.Code, to)
	}
	used = false
	if to := postForm(t, srv, "/media/delete", tok["dana"], "id=abc").Header().Get("Location"); strings.Contains(to, "live") {
		t.Errorf("one that is not: %q", to)
	}
}
