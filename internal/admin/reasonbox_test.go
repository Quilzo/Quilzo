// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
)

// recordProvenance records every page in the draft as written by a
// person, so the provenance gate is not the one a test meets.
func recordProvenance(t *testing.T, srv *Server, token string) {
	t.Helper()
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	for name := range pages {
		if w := postForm(t, srv, "/provenance/set", token, "page="+name+"&source=humanEdits"); w.Code != http.StatusSeeOther {
			t.Fatalf("recording provenance for %s answered %d: %s", name, w.Code, w.Body.String())
		}
	}
}

// A publish refused for a page already past its date asks for a reason,
// and the screen gives somewhere to write one.
//
// The box was drawn only for blocking accessibility failures and pages
// with no provenance, so this refusal said to give a reason on a screen
// with no field for it, its Publish button was refused the same way
// again, and the gate could not be waived from the browser at all.
func TestAPageAlreadyExpiredCanBeGivenAReason(t *testing.T) {
	srv, token := setup(t)
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["oldoffer"] = map[string]any{"title": "Old offer", "body": "Ten per cent off.", "expires": "2026-01-01T00:00:00Z"}
	if _, err := site.SaveDraft(srv.Store, pages, "an offer", "test"); err != nil {
		t.Fatal(err)
	}
	recordProvenance(t, srv, token)

	// Review says so, with the box, before the button is pressed.
	body := get(t, srv, "/review", token).Body.String()
	if !strings.Contains(body, "already past the date") || !strings.Contains(body, "<li>oldoffer expired at") ||
		!strings.Contains(body, `name="reason"`) {
		t.Errorf("Review, before Publish, does not show the expired page and the reason box:\n%s", body)
	}

	w := postForm(t, srv, "/publish", token, "")
	body = w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "already past the date") {
		t.Fatalf("not the expiry refusal: %d %s", w.Code, body)
	}
	if !strings.Contains(body, `name="reason"`) {
		t.Errorf("the expiry refusal asks for a reason and has no field for one:\n%s", body)
	}

	w = postForm(t, srv, "/publish", token, "reason=the+offer+page+is+kept+for+the+record")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Published") {
		t.Errorf("a reason did not clear the expiry gate: %d %s", w.Code, w.Body.String())
	}
}

// A publish refused for a menu entry pointing at a page that is not
// going live asks for a reason, and the screen gives somewhere to write
// one, as for a page already expired.
func TestABrokenMenuLinkCanBeGivenAReason(t *testing.T) {
	srv, token := setup(t)
	set := &menu.Set{}
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "a", Label: "Pricing", Kind: menu.Page, Target: "pricing"},
	}}); err != nil {
		t.Fatal(err)
	}
	srv.Structure = &Structure{Menus: func() (*menu.Set, error) { return set, nil }}
	recordProvenance(t, srv, token)

	body := get(t, srv, "/review", token).Body.String()
	if !strings.Contains(body, "1 navigation entry points") || !strings.Contains(body, `name="reason"`) {
		t.Errorf("Review, before Publish, does not show the broken link and the reason box:\n%s", body)
	}

	w := postForm(t, srv, "/publish", token, "")
	body = w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "1 navigation entry points at pages that are not being published") {
		t.Fatalf("not the broken-link refusal: %d %s", w.Code, body)
	}
	if !strings.Contains(body, `name="reason"`) {
		t.Errorf("the broken-link refusal asks for a reason and has no field for one:\n%s", body)
	}

	w = postForm(t, srv, "/publish", token, "reason=pricing+goes+up+tomorrow")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Published") {
		t.Errorf("a reason did not clear the broken-link gate: %d %s", w.Code, w.Body.String())
	}
}

// A page already past its date that the session may not read is counted
// on Review and not named, as Review's list of changes counts it.
func TestReviewCountsAnExpiredPageOutOfReachAndDoesNotNameIt(t *testing.T) {
	srv, token := setup(t)
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["redundancy-notice"] = map[string]any{"title": "Notice", "body": "Not yet announced.", "expires": "2026-01-01T00:00:00Z"}
	if _, err := site.SaveDraft(srv.Store, pages, "a notice", "test"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "editor", Role: auth.RoleReader,
		Resource: "/redundancy-notice", Deny: true}); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/review", token).Body.String()
	if strings.Contains(body, "redundancy") || !strings.Contains(body, "1 page you may not read is") {
		t.Errorf("Review names an expired page out of reach, or does not count it:\n%s", body)
	}
}

// A refusal past the expiry and broken-link gates, on the same screen,
// still shows what they found and the reason box, as one past the
// provenance gate does: pressing its Publish button again needs them.
func TestARefusalPastTheExpiryAndLinkGatesStillShowsThem(t *testing.T) {
	srv, token := setup(t)
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["oldoffer"] = map[string]any{"title": "Old offer", "body": "Ten per cent off.", "expires": "2026-01-01T00:00:00Z"}
	if _, err := site.SaveDraft(srv.Store, pages, "an offer", "test"); err != nil {
		t.Fatal(err)
	}
	set := &menu.Set{}
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "a", Label: "Pricing", Kind: menu.Page, Target: "pricing"},
	}}); err != nil {
		t.Fatal(err)
	}
	srv.Structure = &Structure{Menus: func() (*menu.Set, error) { return set, nil }}
	recordProvenance(t, srv, token)
	srv.CheckTypes = func(map[string]any) []schema.Failure {
		return []schema.Failure{{Page: "about", Type: "person"}}
	}

	w := postForm(t, srv, "/publish", token, "reason=both+on+purpose")
	body := w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "do not satisfy the type") {
		t.Fatalf("not the type refusal: %d %s", w.Code, body)
	}
	for _, want := range []string{"<li>oldoffer expired at", "1 navigation entry points", `name="reason"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the type refusal leaves out %q, which the next press needs a reason for:\n%s", want, body)
		}
	}
}
