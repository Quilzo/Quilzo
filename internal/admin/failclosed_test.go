// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

// A gate that cannot run refuses, rather than exiting like a gate that passed.
//
// Both of these came back as an empty slice on every error — an unreadable
// provenance index, a draft that would not read, a page that would not
// assemble, a template that would not render. An empty slice reads to the
// caller as "nothing is wrong", so the publish handler reported zero blocking
// failures and zero unmarked pages over content it had never looked at, wrote
// an audit entry affirming a clean publish, and put it up.
//
// Corrupting the provenance index was therefore the way to publish unmarked
// AI content through the browser, which is the one surface an editor uses and
// the one most likely to be publishing what an assistant wrote.
//
// The command line has refused on a gate error for as long as somebody has
// been looking, and says why: "publishing would claim a check that did not
// happen".
func TestAGateThatCannotRunRefusesTheBrowserToo(t *testing.T) {
	t.Run("provenance", func(t *testing.T) {
		srv, token := setup(t)
		srv.LoadProvenance = func() (*provenance.Index, error) {
			return nil, errors.New("provenance.json is not valid JSON")
		}

		w := postForm(t, srv, "/publish", token, "reason=anything at all")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("publishing with an unreadable provenance index answered "+
				"%d, want 422. Corrupting that file is then the way to "+
				"publish unmarked content", w.Code)
		}
		if !strings.Contains(w.Body.String(), "could not run") {
			t.Error("the refusal does not say the check could not run, so it " +
				"reads as a finding somebody could argue with")
		}
	})

	// Unreadable menus were no broken links, so a publish went ahead over
	// menu entries nobody had looked at. Refused now, and a reason does not
	// clear it: there is no finding to take responsibility for.
	t.Run("navigation", func(t *testing.T) {
		srv, token := setup(t)
		srv.Structure = &Structure{Menus: func() (*menu.Set, error) {
			return nil, errors.New("menus.json: unexpected end of JSON input")
		}}
		live := srv.Store.GetRef(site.RefLive)

		w := postForm(t, srv, "/publish", token, "reason=anything at all")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("publishing with unreadable menus answered %d, want 422. "+
				"A menus file nobody can read is then a way to publish menu "+
				"entries that point at nothing", w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, "The navigation check could not run") ||
			!strings.Contains(body, "unexpected end of JSON input") {
			t.Errorf("the refusal does not say the navigation check could not "+
				"run, or why:\n%s", body)
		}
		if got := srv.Store.GetRef(site.RefLive); got != live {
			t.Errorf("live moved from %q to %q on a refusal", live, got)
		}
	})

	t.Run("accessibility", func(t *testing.T) {
		srv, _ := setup(t)
		// A page asking for a layout this site has not got. It renders to
		// nothing for a reader, and used to contribute nothing to the count.
		pages, err := site.PagesAt(srv.Store, site.RefDraft)
		if err != nil {
			t.Fatal(err)
		}
		pages["broken"] = map[string]any{
			"title": "Broken", "body": "x", "layout": "not-a-layout"}
		if _, err := site.SaveDraft(srv.Store, pages, "add a broken layout",
			"test"); err != nil {
			t.Fatal(err)
		}

		reports, err := srv.checkAll(srv.Store.GetRef(site.RefDraft))
		if err != nil {
			t.Fatalf("the check errored rather than reporting the page: %v", err)
		}
		found := false
		for _, r := range reports {
			for _, f := range r.Findings {
				if f.Rule == "layout-not-found" {
					found = true
				}
			}
		}
		if !found {
			t.Error("a page naming a layout this site has not got produced no " +
				"finding. It renders to nothing for a reader, and the comment " +
				"here said it was reported as a blocking finding while the " +
				"code skipped it")
		}
	})
}

// Menus that cannot be read are said on Review, as an accessibility or
// provenance check that cannot run is, rather than left for the refusal
// after Publish is pressed.
func TestReviewSaysWhenTheNavigationCheckCannotRun(t *testing.T) {
	srv, token := setup(t)
	srv.Structure = &Structure{Menus: func() (*menu.Set, error) {
		return nil, errors.New("menus.json: unexpected end of JSON input")
	}}
	body := get(t, srv, "/review", token).Body.String()
	if !strings.Contains(body, "The navigation check could not run") ||
		!strings.Contains(body, "unexpected end of JSON input") {
		t.Errorf("Review does not say the navigation check could not run:\n%s", body)
	}
}

// Menus that can be read are not an error: an entry pointing at a page
// that is not going live is still refused, and still cleared by a reason.
// The menus are now read with the checks that can fail to run, ahead of
// where this refusal is drawn.
func TestABrokenMenuEntryIsStillRefusedAndStillWaived(t *testing.T) {
	srv, token := setup(t)
	set := &menu.Set{}
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "c", Label: "Contact", Kind: menu.Page, Target: "contact"},
	}}); err != nil {
		t.Fatal(err)
	}
	srv.Structure = &Structure{Menus: func() (*menu.Set, error) { return set, nil }}
	// Provenance recorded, so the refusal is the menu's and not Article 50's.
	for _, form := range []string{"page=about&source=humanEdits", "page=index&source=humanEdits"} {
		if w := postForm(t, srv, "/provenance/set", token, form); w.Code != http.StatusSeeOther {
			t.Fatalf("recording provenance (%s) answered %d: %s", form, w.Code, w.Body.String())
		}
	}

	if body := get(t, srv, "/review", token).Body.String(); strings.Contains(body, "could not run") {
		t.Errorf("Review says a check could not run over menus that read:\n%s", body)
	}
	w := postForm(t, srv, "/publish", token, "")
	if w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "not being published") ||
		!strings.Contains(w.Body.String(), "Contact") {
		t.Fatalf("a menu entry pointing at nothing was not refused: %d %s", w.Code, w.Body.String())
	}
	w = postForm(t, srv, "/publish", token, "reason=contact+goes+up+tomorrow")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "broken-links") {
		t.Errorf("a reason did not clear the broken menu entry, or was not "+
			"recorded against it: %d %s", w.Code, w.Body.String())
	}
}

// A server with no template directory is not a failed check.
//
// It is a store that renders somewhere else, which the command line treats as
// the one legitimate reason to turn this gate off. Refusing here would leave
// that deployment with no way to publish at all.
func TestAServerWithNoLayoutsStillPublishes(t *testing.T) {
	srv, token := setup(t)
	srv.Layouts = render.Layouts{}

	w := postForm(t, srv, "/publish", token, "reason=nothing renders here")
	if w.Code != http.StatusOK {
		t.Errorf("publishing from a server with no templates answered %d; a "+
			"store that renders elsewhere has no way to publish at all", w.Code)
	}
}
