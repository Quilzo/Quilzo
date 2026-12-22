// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/provenance"
)

// languagesSetup is a site in English and French with one translation, and
// what the screen's hooks were asked.
type languagesAsked struct {
	reviews   []string // "by stored note keys"
	drafts    []string
	reviewers []string
	glossary  []string
	also      []string
	tr        Translation
}

func languagesSetup(t *testing.T) (*Server, string, *languagesAsked) {
	t.Helper()
	srv, token := setup(t)
	if srv.Passkeys == nil {
		srv.Passkeys = &Passkeys{}
	}
	cfg := i18n.NewConfig("en")
	if err := cfg.Add("fr"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetTerm(i18n.Term{Term: "Quilzo"}); err != nil {
		t.Fatal(err)
	}
	cfg.Reviewers = map[i18n.Locale]string{"fr": "editor"}
	did := &languagesAsked{tr: Translation{Page: "index", Locale: "fr", Stored: "fr/index", Hash: "0123456789abcdef",
		Drafted: "1 sentence(s) from the memory, 2 by small", Reviewer: "editor", Blocked: true,
		Findings: []TranslationFinding{{Key: "body | Quilzo | ", Text: `body drops "Quilzo"`, Says: "Kilzo <b>"}}}}
	srv.Languages = &Languages{
		Load: func() (*i18n.Config, error) { return cfg, nil },
		Save: func(*i18n.Config) error { return nil },
		Hashes: func() (map[string]string, error) {
			return map[string]string{"index": "abc123", "fr/index": did.tr.Hash, "about": "aaa"}, nil
		},
		Translations: func() ([]Translation, error) { return []Translation{did.tr}, nil },
		Translate: func(_ context.Context, by Actor, page string, l i18n.Locale) (string, error) {
			if page == "refused" {
				return "", errors.New("it holds a person's words")
			}
			did.drafts = append(did.drafts, by.Name+" "+page+" "+string(l))
			return "drafted.", nil
		},
		Review: func(by Actor, tr Translation, note string, seen []string) (string, error) {
			did.reviews = append(did.reviews, strings.Join(append([]string{by.Name, tr.Stored, tr.Hash, note}, seen...), " / "))
			return "Reviewed.", nil
		},
		AlsoReviewed: func(by Actor, stored, hash, note string) (string, string) {
			did.also = append(did.also, by.Name+" "+stored)
			return "", "lee reviews it"
		},
		SetReviewer: func(by Actor, l i18n.Locale, name string) (string, error) {
			did.reviewers = append(did.reviewers, by.Name+" "+string(l)+" "+name)
			return "named.", nil
		},
		ChangeGlossary: func(by Actor, verb string, tm i18n.Term) (string, error) {
			did.glossary = append(did.glossary, strings.Join([]string{by.Name, verb, tm.Term, string(tm.Locale), tm.As}, "/"))
			return "changed.", nil
		},
	}
	return srv, token, did
}

// reviewTranslationWith is the button on Languages: a challenge over the
// translation as shown, and the passkey's signature over it.
func reviewTranslationWith(t *testing.T, srv *Server, token string, tr Translation, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	key := newFake(t, "translation-"+time.Now().Format("150405.000000000"))
	key.register(t, srv, token)
	ch, ap := tr.reviewURLs()
	c := postJSON(t, srv, ch, token, nil)
	if c.Code != http.StatusOK {
		return c
	}
	challenge, _ := decodeBody(t, c)["challenge"].(string)
	signed := key.assert(t, challenge)
	for k, v := range body {
		signed[k] = v
	}
	return postJSON(t, srv, ap, token, signed)
}

// The screen shows what drafted a translation, whose review it waits for
// and what the glossary finds, and offers its reviewer the passkey.
func TestLanguagesOffersItsReviewerTheReview(t *testing.T) {
	srv, token, did := languagesSetup(t)
	body := get(t, srv, "/languages", token).Body.String()
	for _, want := range []string{"2 by small", "waits for editor", `body drops &#34;Quilzo&#34;`, "Kilzo &lt;b&gt;",
		"I read fr/index and approve it", `value="accept-glossary" required`, `data-ceremony="translation"`,
		"/languages/review/challenge?of=sha256", "Draft about in fr", "Remove Quilzo", `href="/preview/fr/index"`} {
		if !strings.Contains(body, want) {
			t.Errorf("Languages does not show %q", want)
		}
	}
	if r := a11y.Check("/languages", body); r.Blocks() {
		t.Errorf("Languages fails the checks it enforces on content: %+v", r.Findings)
	}

	// Somebody else's to review: said, and no button.
	did.tr.Reviewer = "lee"
	if body = get(t, srv, "/languages", token).Body.String(); strings.Contains(body, "data-ceremony") ||
		!strings.Contains(body, "waits for lee") {
		t.Error("a review was offered to somebody who is not the reviewer")
	}
	if w := reviewTranslationWith(t, srv, token, did.tr, map[string]any{"outcome": acceptGlossary}); w.Code != http.StatusForbidden {
		t.Errorf("somebody who is not the reviewer: %d %s", w.Code, w.Body.String())
	}
	if len(did.reviews) != 0 {
		t.Errorf("recorded %q", did.reviews)
	}
}

// The screen says of each translation what a publish would do with it: one
// reviewed with its findings accepted asks for nothing more, one with a
// finding since then asks again, and one live as it is waits for nobody.
func TestLanguagesSaysWhatAPublishWouldDo(t *testing.T) {
	srv, token, did := languagesSetup(t)
	show := func() string { return get(t, srv, "/languages", token).Body.String() }

	did.tr.Reviewed, did.tr.Blocked, did.tr.Findings[0].Accepted = "editor", false, true
	if body := show(); !strings.Contains(body, "accepted in the review") || strings.Contains(body, "data-ceremony") ||
		strings.Contains(body, "not published as it is") {
		t.Error("a translation reviewed with its findings accepted is still asked about")
	}
	did.tr.Findings = append(did.tr.Findings, TranslationFinding{Key: "body | basket | ", Text: "body does not say panier"})
	did.tr.Blocked = true
	if body := show(); strings.Count(body, "accepted in the review") != 1 || !strings.Contains(body, "data-ceremony") {
		t.Error("a finding the review never saw is not asked about")
	}
	did.tr.Reviewed, did.tr.Blocked, did.tr.Live = "", false, true
	if body := show(); strings.Contains(body, "waits for") || strings.Contains(body, "not published as it is") ||
		!strings.Contains(body, "live as it is") {
		t.Error("a translation live as it is is shown as one a publish would refuse")
	}

	if !strings.Contains(show(), `<th scope="col">Draft</th>`) {
		t.Error("no Draft column while a page is missing")
	}
	srv.Languages.Hashes = func() (map[string]string, error) {
		return map[string]string{"index": "abc123"}, nil
	}
	srv.Languages.Translate = nil
	if strings.Contains(show(), `<th scope="col">Draft</th>`) {
		t.Error("a Draft column with nothing to draft in it")
	}
}

// A review is the passkey's signature over the translation and the
// findings as they were shown; anything else records nothing.
func TestATranslationsReviewIsWhatThePasskeySigned(t *testing.T) {
	srv, token, did := languagesSetup(t)
	shown := did.tr

	if w := reviewTranslationWith(t, srv, token, shown, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a finding not said to be read: %d %s", w.Code, w.Body.String())
	}
	_, ap := shown.reviewURLs()
	if w := postFormAuth(t, srv, token, ap, url.Values{"note": {"read it"}}); w.Code == http.StatusOK {
		t.Errorf("with no passkey: %d", w.Code)
	}
	// Changed since the screen was drawn: the page, or what is found in it.
	did.tr.Hash = "fedcba"
	if w := reviewTranslationWith(t, srv, token, shown, map[string]any{"outcome": acceptGlossary}); w.Code != http.StatusConflict {
		t.Errorf("a page that changed: %d %s", w.Code, w.Body.String())
	}
	did.tr.Hash = shown.Hash
	did.tr.Findings = append(slices.Clone(shown.Findings), TranslationFinding{Key: "title | desk | bureau"})
	if w := reviewTranslationWith(t, srv, token, shown, map[string]any{"outcome": acceptGlossary}); w.Code != http.StatusConflict {
		t.Errorf("a finding that was not shown: %d %s", w.Code, w.Body.String())
	}
	did.tr = shown

	// Changed between the challenge and the signature.
	key := newFake(t, "early")
	key.register(t, srv, token)
	ch, ap := shown.reviewURLs()
	challenge, _ := decodeBody(t, postJSON(t, srv, ch, token, nil))["challenge"].(string)
	did.tr.Hash = "fedcba"
	_, late := did.tr.reviewURLs()
	signed := key.assert(t, challenge)
	signed["outcome"] = acceptGlossary
	for _, to := range []string{ap, late} {
		if w := postJSON(t, srv, to, token, signed); w.Code != http.StatusConflict {
			t.Errorf("signed before it changed: %d %s", w.Code, w.Body.String())
		}
	}
	did.tr = shown
	if len(did.reviews) != 0 {
		t.Fatalf("recorded %q", did.reviews)
	}

	if w := reviewTranslationWith(t, srv, token, shown, map[string]any{"outcome": acceptGlossary, "note": " read both "}); w.Code != http.StatusOK {
		t.Fatalf("the review was not taken: %d %s", w.Code, w.Body.String())
	}
	if want := []string{"editor / fr/index / 0123456789abcdef / read both / body | Quilzo | "}; !slices.Equal(did.reviews, want) {
		t.Errorf("recorded %q", did.reviews)
	}
}

// The forms do what the console does, for whoever may: a reader drafts,
// names and changes nothing, and is shown no page kept from them.
func TestLanguagesFormsAskWhoMay(t *testing.T) {
	srv, _, did := languagesSetup(t)
	admin, _, err := srv.Tokens.IssueSession("a", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []auth.Binding{{Principal: "reader", Role: auth.RoleReader, Resource: "/"},
		{Principal: "reader", Role: auth.RoleReader, Resource: "/index", Deny: true}} {
		if err := srv.Policy.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	reader, _, err := srv.Tokens.IssueSession("r", "reader", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	forms := map[string]url.Values{
		"/languages/translate": {"page": {"about"}, "locale": {"fr"}},
		"/languages/reviewer":  {"locale": {"fr"}, "name": {"lee"}},
		"/languages/glossary":  {"term": {"basket"}, "locale": {"fr"}, "as": {"panier"}},
	}
	for to, f := range forms {
		if w := postFormAuth(t, srv, reader, to, f); w.Code != http.StatusForbidden {
			t.Errorf("a reader at %s: %d", to, w.Code)
		}
	}
	if len(did.drafts)+len(did.reviewers)+len(did.glossary) != 0 {
		t.Fatalf("a reader changed something: %+v", did)
	}
	if body := get(t, srv, "/languages", reader).Body.String(); strings.Contains(body, ">index<") ||
		strings.Contains(body, "fr/index") || !strings.Contains(body, ">about<") {
		t.Errorf("a page a deny keeps from a reader is on Languages:\n%s", body)
	}
	for to, f := range forms {
		if w := postFormAuth(t, srv, admin, to, f); w.Code != http.StatusSeeOther {
			t.Errorf("an administrator at %s: %d %s", to, w.Code, w.Body.String())
		}
	}
	postFormAuth(t, srv, admin, "/languages/glossary", url.Values{"term": {"Quilzo"}})
	postFormAuth(t, srv, admin, "/languages/glossary", url.Values{"do": {"remove"}, "term": {"Quilzo"}, "as": {"x"}})
	if !slices.Equal(did.drafts, []string{"editor about fr"}) || !slices.Equal(did.reviewers, []string{"editor fr lee"}) ||
		!slices.Equal(did.glossary, []string{"editor/set/basket/fr/panier", "editor/keep/Quilzo//", "editor/remove/Quilzo//"}) {
		t.Errorf("asked %+v", did)
	}
	w := postFormAuth(t, srv, admin, "/languages/translate", url.Values{"page": {"refused"}, "locale": {"fr"}})
	if to := w.Header().Get("Location"); !strings.Contains(to, "e=it+holds") {
		t.Errorf("a refusal was not said: %s", to)
	}
}

// A review on Provenance is the translation's too, and says what is left
// where it cannot be.
func TestAReviewOnProvenanceReachesTheTranslation(t *testing.T) {
	srv, token := article50Setup(t, true)
	lang, _, did := languagesSetup(t)
	srv.Languages = lang.Languages
	w := reviewWithPasskey(t, srv, token, "index", "read it")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "not yet reviewed as a translation: lee reviews it") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(did.also, []string{"editor index"}) {
		t.Errorf("asked %q", did.also)
	}
	if r := recordOf(t, srv, "index"); r.ReviewedBy != "editor" || r.SourceType != provenance.TrainedAlgorithmicMedia {
		t.Errorf("recorded %+v", r)
	}
}
