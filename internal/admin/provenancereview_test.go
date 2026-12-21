// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
)

// article50Setup is setup with the homepage recorded as a model's, bound to
// the draft, and the Article 50 hook judging the draft as cmd/quilzo's
// does: no layout shows the disclosure here, and editor is the store's
// one person. on is compliance.ai_act.
func article50Setup(t *testing.T, on bool) (*Server, string) {
	t.Helper()
	srv, token := setup(t)
	if err := srv.ChangeProvenance(func(idx *provenance.Index) error {
		return idx.Set("index", provenance.Record{ContentHash: draftHash(t, srv, "index"),
			SourceType: provenance.TrainedAlgorithmicMedia, Model: "a model", Author: "editor"})
	}); err != nil {
		t.Fatal(err)
	}
	srv.Article50 = func(commit string) (bool, []provenance.Standing, error) {
		idx, err := srv.LoadProvenance()
		if err != nil {
			return false, nil, err
		}
		ids, err := site.PageIDsAt(srv.Store, commit)
		if err != nil {
			return false, nil, err
		}
		return on, provenance.Judge(idx, ids, func(string) bool { return false },
			func(name string) bool { return name == "editor" }), nil
	}
	if srv.Passkeys == nil {
		srv.Passkeys = &Passkeys{}
	}
	return srv, token
}

func draftHash(t *testing.T, srv *Server, page string) string {
	t.Helper()
	ids, err := site.PageIDsAt(srv.Store, srv.Store.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	return ids[page]
}

// reviewWithPasskey is the button on Provenance: a challenge over the page
// as the draft has it, and the passkey's signature over it.
func reviewWithPasskey(t *testing.T, srv *Server, token, page, note string) *httptest.ResponseRecorder {
	t.Helper()
	key := newFake(t, "provenance-"+page+"-"+time.Now().Format("150405.000000000"))
	key.register(t, srv, token)
	ch, ap := reviewURLs(page)
	c := postJSON(t, srv, ch, token, nil)
	if c.Code != http.StatusOK {
		return c
	}
	challenge, _ := decodeBody(t, c)["challenge"].(string)
	body := key.assert(t, challenge)
	body["note"] = note
	return postJSON(t, srv, ap, token, body)
}

// With compliance.ai_act on, Review says which pages Publish will refuse
// under Article 50(4) before anybody presses it, and says nothing of them
// once a person has reviewed them; off, it says nothing.
func TestReviewSaysWhatTheAIActGateWillRefuse(t *testing.T) {
	const one = "page a model wrote shows"
	srv, token := article50Setup(t, false)
	if body := get(t, srv, "/review", token).Body.String(); strings.Contains(body, one) {
		t.Fatal("Review warned of the AI Act gate with compliance.ai_act off")
	}

	srv, token = article50Setup(t, true)
	body := get(t, srv, "/review", token).Body.String()
	if !strings.Contains(body, one) || !strings.Contains(body, "<li>index</li>") ||
		!strings.Contains(body, `href="/provenance"`) {
		t.Fatalf("Review does not say the homepage will be refused:\n%s", firstLines(body, 120))
	}

	if w := reviewWithPasskey(t, srv, token, "index", "read it"); w.Code != http.StatusOK {
		t.Fatalf("the review was not taken: %d %s", w.Code, w.Body.String())
	}
	if body := get(t, srv, "/review", token).Body.String(); strings.Contains(body, one) {
		t.Fatal("Review still warns of a page a person has reviewed")
	}
}

// On Provenance, somebody who may publish the page reviews it with their
// passkey over the page as it is, and the record says who, when and what
// they said. A signature taken before the page changed reviews nothing,
// and neither does a form posted with no passkey, or a reader.
func TestTheReviewButtonTakesAPasskeyOverThePage(t *testing.T) {
	srv, token := article50Setup(t, true)
	body := get(t, srv, "/provenance", token).Body.String()
	for _, want := range []string{"I reviewed index and take editorial responsibility",
		`data-challenge="/provenance/review/challenge?page=index"`, "data-ceremony", "nobody has reviewed it"} {
		if !strings.Contains(body, want) {
			t.Fatalf("Provenance does not offer %q:\n%s", want, firstLines(body, 160))
		}
	}
	if r := a11y.Check("/provenance", body); r.Blocks() {
		t.Fatalf("Provenance, with its review buttons, fails the checks it enforces on content: %+v", r.Findings)
	}

	// With no script, nothing signs, and nothing is recorded.
	_, ap := reviewURLs("index")
	if w := postFormAuth(t, srv, token, ap, url.Values{"note": {"read it"}}); w.Code == http.StatusOK {
		t.Fatalf("a review was taken with no passkey: %d", w.Code)
	}
	if r := recordOf(t, srv, "index"); r.ReviewedBy != "" {
		t.Fatalf("a review with no passkey was recorded: %+v", r)
	}

	// Signed before the page changed, it reviews nothing.
	key := newFake(t, "early")
	key.register(t, srv, token)
	ch, _ := reviewURLs("index")
	c := postJSON(t, srv, ch, token, nil)
	challenge, _ := decodeBody(t, c)["challenge"].(string)
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["index"] = map[string]any{"title": "Home", "body": "Welcome, again."}
	if _, err := site.SaveDraft(srv.Store, pages, "an edit", "editor"); err != nil {
		t.Fatal(err)
	}
	if err := srv.ChangeProvenance(func(idx *provenance.Index) error {
		return idx.Set("index", provenance.Record{ContentHash: draftHash(t, srv, "index"),
			SourceType: provenance.TrainedAlgorithmicMedia, Model: "a model", Author: "editor"})
	}); err != nil {
		t.Fatal(err)
	}
	if w := postJSON(t, srv, ap, token, key.assert(t, challenge)); w.Code != http.StatusConflict {
		t.Fatalf("a passkey that signed the page before it changed reviewed it after: %d %s", w.Code, w.Body.String())
	}
	if r := recordOf(t, srv, "index"); r.ReviewedBy != "" {
		t.Fatalf("a review of the earlier page was recorded: %+v", r)
	}

	// As it is now, it is reviewed.
	if w := reviewWithPasskey(t, srv, token, "index", "  checked every claim  "); w.Code != http.StatusOK {
		t.Fatalf("the review was not taken: %d %s", w.Code, w.Body.String())
	}
	r := recordOf(t, srv, "index")
	if r.ReviewedBy != "editor" || r.ReviewedAt == 0 || r.ReviewNote != "checked every claim" ||
		r.ContentHash != draftHash(t, srv, "index") {
		t.Fatalf("the review recorded %+v", r)
	}
	if body := get(t, srv, "/provenance", token).Body.String(); !strings.Contains(body, "by editor") {
		t.Errorf("Provenance does not say who reviewed the page:\n%s", firstLines(body, 160))
	}

	// A reader may not take responsibility for publishing anything.
	if err := srv.Policy.Grant(auth.Binding{Principal: "reader", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := srv.Tokens.IssueSession("r", "reader", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := postJSON(t, srv, ch, secret, nil); w.Code != http.StatusForbidden {
		t.Errorf("a reader was offered a challenge to review a page: %d", w.Code)
	}
}

func recordOf(t *testing.T, srv *Server, page string) provenance.Record {
	t.Helper()
	idx, err := srv.LoadProvenance()
	if err != nil {
		t.Fatal(err)
	}
	r, _ := idx.Get(page)
	return r
}
