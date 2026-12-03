// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
)

// Review says which pages have no provenance before Publish is pressed,
// with the link to record it and the reason box, as the refusal does.
// It showed accessibility and not this, so an editor learnt of the
// Article 50 gate only by being refused, and each page stops being named
// once its provenance is recorded.
func TestReviewShowsPagesWithNoProvenanceBeforePublishing(t *testing.T) {
	srv, token := setup(t)

	body := get(t, srv, "/review", token).Body.String()
	for _, want := range []string{
		"2 pages have no usable provenance",
		"<code>about</code>", "<code>index</code>",
		`<a href="/provenance">Record it</a>`,
		`name="reason"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("Review, before Publish, does not show %q:\n%s", want, body)
		}
	}

	if w := postForm(t, srv, "/provenance/set", token, "page=about&source=humanEdits"); w.Code != http.StatusSeeOther {
		t.Fatalf("recording provenance for about answered %d: %s", w.Code, w.Body.String())
	}
	body = get(t, srv, "/review", token).Body.String()
	if !strings.Contains(body, "1 page has no usable provenance") || !strings.Contains(body, "<code>index</code>") {
		t.Errorf("Review no longer names index, which has no provenance yet:\n%s", body)
	}
	if strings.Contains(body, "<code>about</code>") {
		t.Errorf("Review still names about after its provenance was recorded:\n%s", body)
	}

	if w := postForm(t, srv, "/provenance/set", token, "page=index&source=trainedAlgorithmicMedia&model=m1"); w.Code != http.StatusSeeOther {
		t.Fatalf("recording provenance for index answered %d: %s", w.Code, w.Body.String())
	}
	body = get(t, srv, "/review", token).Body.String()
	if strings.Contains(body, "no usable provenance") || strings.Contains(body, `name="reason"`) {
		t.Errorf("Review still warns, or asks for a reason, with every page's provenance recorded:\n%s", body)
	}
	// And Publish agrees with what Review said: nothing to waive.
	if w := postForm(t, srv, "/publish", token, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Published") {
		t.Errorf("a publish Review showed nothing blocking answered %d: %s", w.Code, w.Body.String())
	}
}

// A provenance check that cannot run is said on Review, as an accessibility
// check that cannot run is. An empty list would read as every page
// carrying its mark.
func TestReviewSaysWhenTheProvenanceCheckCannotRun(t *testing.T) {
	srv, token := setup(t)
	srv.LoadProvenance = func() (*provenance.Index, error) {
		return nil, errors.New("provenance.json: unexpected end of JSON input")
	}
	body := get(t, srv, "/review", token).Body.String()
	if !strings.Contains(body, "The provenance check could not run") ||
		!strings.Contains(body, "unexpected end of JSON input") {
		t.Errorf("Review does not say the provenance check could not run:\n%s", body)
	}
}

// The pages with no provenance are the whole draft, not only what changed,
// so one the session may not read is counted and not named, as Review's
// list of changes counts it.
func TestReviewCountsAnUnmarkedPageOutOfReachAndDoesNotNameIt(t *testing.T) {
	srv, token := setup(t)
	pages := map[string]any{
		"index":           map[string]any{"title": "Home", "body": "Welcome."},
		"redundancy-plan": map[string]any{"title": "Who goes", "body": "Not yet announced."},
	}
	if _, err := site.SaveDraft(srv.Store, pages, "second", "test"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "editor", Role: auth.RoleReader,
		Resource: "/redundancy-plan", Deny: true}); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/review", token).Body.String()
	if strings.Contains(body, "redundancy") ||
		!strings.Contains(body, "<code>index</code>") ||
		!strings.Contains(body, "And 1 page you may not read has no usable provenance either.") {
		t.Errorf("Review names an unmarked page out of reach, or does not count it:\n%s", body)
	}
}

// A refusal past the provenance gate, on the same screen, still shows the
// pages with no provenance and the reason box. It was drawn without them,
// so pressing its Publish button again was refused for the provenance it
// had not shown.
func TestARefusalPastTheProvenanceGateStillShowsIt(t *testing.T) {
	srv, token := setup(t)
	srv.CheckTypes = func(map[string]any) []schema.Failure {
		return []schema.Failure{{Page: "about", Type: "person"}}
	}
	w := postForm(t, srv, "/publish", token, "reason=written+by+us")
	body := w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "do not satisfy the type") {
		t.Fatalf("not the type refusal: %d %s", w.Code, body)
	}
	if !strings.Contains(body, "2 pages have no usable provenance") || !strings.Contains(body, `name="reason"`) {
		t.Errorf("the type refusal leaves out the provenance the next press needs a reason for:\n%s", body)
	}
}
