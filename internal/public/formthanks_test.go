// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/site"
)

// withThanks is withForm, with what its form does once it is sent.
func withThanks(t *testing.T, thanks, next string) *Site {
	t.Helper()
	st, _ := withForm(t)
	set, err := st.Forms.Set()
	if err != nil {
		t.Fatal(err)
	}
	f := set.Forms[0]
	f.Thanks, f.Next = thanks, next
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	st.Forms.Set = func() (*form.Set, error) { return &form.Set{Forms: []form.Form{f}}, nil }
	return st
}

// A form that names a page to send the person to, once sent, sends them
// there: a page of the site, in its design and its language. The page it
// showed instead was the one page of the site in neither.
func TestASentFormGoesToThePageItNames(t *testing.T) {
	st := withThanks(t, "", "thanks")
	// Not published yet: the plain page, rather than a 404 after a message
	// that was sent.
	if w := post(t, st, "/form/contact", good()); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), "Your message has been received.") {
		t.Fatalf("with the page it names unpublished: %d %s", w.Code, w.Body.String())
	}
	if _, err := site.SaveDraft(st.Store, map[string]any{
		"index":  map[string]any{"title": "Home", "form": "contact"},
		"thanks": map[string]any{"title": "Merci", "body": "Nous répondons sous deux jours."},
	}, "thanks", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	w := post(t, st, "/form/contact", good())
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/thanks" {
		t.Fatalf("answered %d, Location %q", w.Code, w.Header().Get("Location"))
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control is %q", cc)
	}
	// A refused one is told why, where it was sent from, as before.
	bad := good()
	bad.Del("name")
	if w := post(t, st, "/form/contact", bad); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a refused submission answered %d", w.Code)
	}
}

// The plain page says the form's own thanks in the site's language, and the
// words this program wrote in it too, or marked as the English they are where
// it has none. It said "Thank you" on every site and declared it English
// whatever it said.
func TestASentFormSaysItsOwnThanksInTheSitesLanguage(t *testing.T) {
	st := withThanks(t, "Merci, nous répondons sous deux jours.", "")
	st.Locales = &i18n.Config{Default: "fr", Locales: []i18n.Locale{"fr", "en"}}
	body := post(t, st, "/form/contact", good()).Body.String()
	for _, want := range []string{`<html lang="fr" dir="ltr">`, `<p>Merci, nous répondons sous deux jours.</p>`,
		`<h1>Merci</h1>`, `<a href="/">Retour au site</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s is not in %s", want, body)
		}
	}
	st.Locales = &i18n.Config{Default: "sv", Locales: []i18n.Locale{"sv", "en"}}
	body = post(t, st, "/form/contact", good()).Body.String()
	for _, want := range []string{`<h1 lang="en" dir="ltr">Thank you</h1>`, `<a href="/" lang="en" dir="ltr">Back to the site</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s is not in %s", want, body)
		}
	}
	// An English site is not told its own words are English.
	st.Locales = nil
	if body := post(t, st, "/form/contact", good()).Body.String(); strings.Contains(body, ` lang="en" dir="ltr">Thank`) ||
		!strings.Contains(body, `<html lang="en" dir="ltr">`) {
		t.Errorf("on an English site: %s", body)
	}
}

// What a form does once sent is checked when it is declared: a page that
// cannot be one is refused, so a form is never an open redirect, and
// thanks is a sentence or two.
func TestWhatAFormDoesOnceSentIsChecked(t *testing.T) {
	base := form.Form{Name: "contact", Notice: "Kept 90 days.",
		Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line}}}
	for _, next := range []string{"//evil.example", "https://evil.example/", "../admin", "a b", "/thanks"} {
		f := base
		f.Next = next
		if err := f.Validate(); err == nil {
			t.Errorf("a form sending people to %q was accepted", next)
		}
	}
	f := base
	f.Thanks = strings.Repeat("x", form.MaxThanks+1)
	if err := f.Validate(); err == nil {
		t.Error("a thanks over the bound was accepted")
	}
	f.Thanks, f.Next = "Thank you.", "help/thanks"
	if err := f.Validate(); err != nil {
		t.Errorf("a nested page and a sentence: %v", err)
	}
}
