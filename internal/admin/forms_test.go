// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
)

// Declaring a form keeps what was ticked.
//
// The create branch built its first field by hand with three of the seven
// inputs the panel sends, so one screen with one form posting to one route
// disagreed with itself about what a field is. Ticking "Sensitive" while
// creating a form stored Sensitive:false — personal data in the submissions
// listing the operator had just asked to keep it out of — and choosing
// "choice" with the choices typed in stored none of them, after which Validate
// refused the form for having no choices, naming the ones they had typed.
func TestDeclaringAFormKeepsWhatWasTicked(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/forms/save",
		strings.NewReader("form=contact&label=Contact&notice=we+reply&"+
			"field=topic&field_label=Topic&field_kind=choice&"+
			"choices=sales,+support&required=1&sensitive=1&"+
			"field_help=pick+one"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	f := formFieldFromRequest(r)
	if !f.Required {
		t.Error("Required was ticked and the field is not required")
	}
	if !f.Sensitive {
		t.Error("Sensitive was ticked and the field is not sensitive, so " +
			"personal data appears in the listing it was meant to stay out of")
	}
	if len(f.Choices) != 2 || f.Choices[0] != "sales" || f.Choices[1] != "support" {
		t.Errorf("the choices were dropped: %v", f.Choices)
	}
	if f.Help != "pick one" {
		t.Errorf("the help text was dropped: %q", f.Help)
	}
}

// The builder keeps when a field is asked, and asks it of everybody when
// nothing says otherwise.
func TestTheFormBuilderKeepsWhenAFieldIsAsked(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/forms/save",
		strings.NewReader("form=contact&field=order&field_label=Order&field_kind=line&"+
			"when_field=topic&when_is=Returns"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	f := formFieldFromRequest(r)
	if f.When == nil || f.When.Field != "topic" || f.When.Is != "Returns" {
		t.Fatalf("%+v", f.When)
	}
	r = httptest.NewRequest(http.MethodPost, "/forms/save",
		strings.NewReader("form=contact&field=name&field_label=Name&field_kind=line&when_field=+"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if f := formFieldFromRequest(r); f.When != nil {
		t.Fatalf("a blank condition kept: %+v", f.When)
	}
}

// What a form says once it is sent, and the page it sends the person to,
// are set where the form is: when it is declared, and on a form declared
// before. The list says which.
func TestAFormIsToldWhatToDoOnceSent(t *testing.T) {
	srv, token := fullyWired(t)
	set := &form.Set{}
	srv.Forms = wiredForms(t, set)
	w := postForm(t, srv, "/forms/save", token, url.Values{"form": {"contact"}, "notice": {"we reply"},
		"thanks": {"Merci, nous répondons sous deux jours."}, "field": {"name"}, "field_label": {"Name"},
		"field_kind": {"line"}}.Encode())
	if w.Code != http.StatusSeeOther {
		t.Fatalf("declaring the form answered %d: %s", w.Code, w.Body.String())
	}
	f, ok := set.Get("contact")
	if !ok || f.Thanks != "Merci, nous répondons sous deux jours." || f.Next != "" {
		t.Fatalf("declared as %+v", f)
	}
	postForm(t, srv, "/forms/save", token, url.Values{"form": {"contact"}, "next": {"/merci"}}.Encode())
	if f, _ = set.Get("contact"); f.Next != "merci" {
		t.Fatalf("the page to send people to is %q", f.Next)
	}
	if body := get(t, srv, "/forms", token).Body.String(); !strings.Contains(body, `once sent, goes to <a href="/page/merci">merci</a>`) {
		t.Errorf("the list does not say where the form sends people:\n%s", body)
	}
	w = postForm(t, srv, "/forms/save", token, url.Values{"form": {"contact"}, "next": {"https://evil.example/"}}.Encode())
	if f, _ = set.Get("contact"); f.Next != "merci" {
		t.Fatalf("a page that cannot be one was taken: %q (%d)", f.Next, w.Code)
	}
}
