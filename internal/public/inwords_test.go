// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/markup"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/starter"
)

// What this program says on a page is in the page's language, or marked as
// the English it is: on the page, its form, the form come back, and the page
// of a site in one language whose layout says which.
func TestAPageInAnotherLanguageSpeaksIt(t *testing.T) {
	now, err := starter.Layouts()
	if err != nil {
		t.Fatal(err)
	}
	st, _ := withOrder(t, now["page"])
	order := map[string]any{"title": "Order", "form": "order"}
	if _, err := site.SaveDraft(st.Store, map[string]any{"index": map[string]any{"title": "Home"}, "order": order,
		"fr/order": order, "sv/order": order, "ar/order": order}, "languages", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	st.Locales = &i18n.Config{Default: "en", Locales: []i18n.Locale{"en", "fr", "sv", "ar"}}
	for path, want := range map[string][]string{
		"/order":    {`>Skip to main content</a>`, `>Your name</label>`},
		"/fr/order": {`>Aller au contenu principal</a>`, `>Votre nom</label>`, `Téléphone <span class="hint">(facultatif)</span></label>`, `>Envoyer</button>`},
		"/ar/order": {`>انتقل إلى المحتوى الرئيسي</a>`, `>إرسال</button>`},
		"/sv/order": {`><span lang="en" dir="ltr">Skip to main content</span></a>`},
	} {
		body := get(st, path, nil).Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s does not say %s", path, w)
			}
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/form/order", strings.NewReader(written(map[string]string{"name": "Zoé"}).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "http://example.com/fr/order")
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	back := w.Body.String()
	for _, w := range []string{"Pas encore envoyé.", "Ce n’est pas une adresse e-mail complète.", `value="Zoé"`} {
		if !strings.Contains(back, w) {
			t.Errorf("the form come back does not say %s", w)
		}
	}
	if w := get(st, "/fr/nothing", nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Page not found") {
		t.Errorf("on an English site a page that is not there answered %d", w.Code)
	}

	// In one language, which its layout says.
	st.Locales = nil
	st.Layouts = render.OneLayout(strings.Replace(now["page"], `lang="{{ page.lang | default:en }}"`, `lang="es"`, 1))
	if body := get(st, "/order", nil).Body.String(); !strings.Contains(body, ">Saltar al contenido principal</a>") {
		t.Error("a site in one language is not spoken in it")
	}
}

// The same form in two places is one tool: a browser takes a name once.
func TestTheSameFormTwiceIsOneTool(t *testing.T) {
	st := toolSite(t)
	form := `<form method="get" action="/search"><input name="q"></form>`
	if out := st.annotateTools(form + form); strings.Count(out, "toolname=") != 1 {
		t.Errorf("a tool's name is written twice:\n%s", out)
	}
	own := `<form method="get" action="/x" toolname="search-site"></form>`
	if out := st.annotateTools(own + form); strings.Count(out, "toolname=") != 1 {
		t.Errorf("a name the owner gave is given again:\n%s", out)
	}
}

// A drawn page has no id twice, whatever stands on it twice.
func TestAFormInTwoPlacesHasItsOwnNames(t *testing.T) {
	now, err := starter.Layouts()
	if err != nil {
		t.Fatal(err)
	}
	st, _ := withOrder(t, strings.Replace(now["page"], "</main>", "{% if form %}<form method=\"post\" action=\"/form/order\"><label for=\"f-name\">Name</label><input id=\"f-name\" name=\"name\"></form>{% end %}</main>", 1))
	body := get(st, "/order", nil).Body.String()
	seen := map[string]bool{}
	for p := range markup.Pieces(body) {
		if id := tagAttrs(body[p.From:p.To])["id"]; p.Kind == markup.Open && id != "" {
			if seen[id] {
				t.Errorf("%s is the name of two things", id)
			}
			seen[id] = true
		}
	}
	if !strings.Contains(body, `<label for="f-name-2">Name</label><input id="f-name-2" name="name"`) {
		t.Error("the second form's label is not for its own box")
	}
}
