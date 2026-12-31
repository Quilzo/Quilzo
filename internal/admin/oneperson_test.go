// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
)

// wireOnePerson gives the screen a person with something of every sort, and
// answers with what was erased.
func wireOnePerson(srv *Server) *[]string {
	var erased []string
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	srv.OnePerson = &OnePerson{
		Named: func(words string, _ Actor) (PeopleNamed, error) {
			if words == "nobody at all" {
				return PeopleNamed{}, nil
			}
			return PeopleNamed{People: []PersonNamed{{Address: "ana@example.com", Names: []string{"Ana <b>"}, Things: 3}}, More: 4,
				Nameless: []PersonThing{{What: "a booking for a wash", At: at, Href: "/bookings", On: "Bookings"}}}, nil
		},
		Kept: func(addr string, _ Actor) (PersonKept, error) {
			if addr == "new@example.com" {
				return PersonKept{Address: addr}, nil
			}
			return PersonKept{Address: addr, All: 2, Notes: []string{"The log keeps a code."},
				Accounts: []PersonAccount{{ID: "m1", Name: "Ana", Joined: "3 November 2026", Same: true}},
				Stores: []PersonStore{{Key: "forms", Title: "Sent through a form", Things: []PersonThing{
					{What: "a form submission", Kept: "30 days after it was sent", Why: "to answer", At: at, Until: at.AddDate(0, 1, 0),
						Says: []PersonSaid{{"Message", "<script>alert(1)</script>"}}, Files: []string{"dog.png"}},
					{What: "1 form submission that could not be read", Why: "damaged on the disk", Unread: true}}}}}, nil
		},
		Take: func(addr string, data bool, _ Actor) ([]byte, error) { return []byte("all of it"), nil },
		Erase: func(addr, basis string, _ Actor) (PersonGone, error) {
			erased = append(erased, addr+" "+basis)
			return PersonGone{Erased: []PersonErased{{"Bookings", 2}}, Failed: []string{"Newsletter"},
				Unread: []PersonThing{{What: "a post that could not be read"}}, Waits: "/register/approvals/item/x", Alone: true}, nil
		},
		Link: func(string, string, Actor) error { return nil },
	}
	return &erased
}

// Every face of the screen is whole and accessible, and what a stranger sent
// is only ever text on it.
func TestEverythingAboutOnePersonIsAccessibleAtEachStep(t *testing.T) {
	srv, token := setup(t)
	erased := wireOnePerson(srv)
	for form, want := range map[string]string{
		"do=look&who=ana":                                "Who is it?",
		"do=look&who=nobody+at+all":                      "Nobody was found",
		"do=look&who=ana%40example.com":                  "dog.png",
		"do=look&who=new%40example.com":                  "Nothing is kept about new@example.com",
		"do=ask&who=ana%40example.com":                   "Yes, erase it all",
		"do=erase&who=ana%40example.com&basis=request":   "Not all of it could be erased",
		"do=link&who=ana%40example.com&account=m1":       "That account is theirs",
		"do=erase&who=ana%40example.com&basis=somewords": "Nothing was erased yet",
		"do=look&who=+":                                  "Type their mail address",
	} {
		res := postForm(t, srv, "/person", token, form)
		body := res.Body.String()
		if !strings.Contains(body, want) || strings.Contains(body, "<!-- render error:") || strings.Contains(body, "<script>alert") {
			t.Errorf("%s answered %d without %q", form, res.Code, want)
		}
		for _, f := range a11y.Check("/person", body).Findings {
			if f.Severity == a11y.Blocking {
				t.Errorf("%s: %s (%s): %s", form, f.Rule, f.Criterion, f.Detail)
			}
		}
	}
	if len(*erased) != 1 || (*erased)[0] != "ana@example.com request" {
		t.Errorf("erased: %q", *erased)
	}
	// Who was asked about is in no address: not in a link, and not in what a
	// browser is sent on to.
	if body := postForm(t, srv, "/person", token, "do=look&who=ana%40example.com").Body.String(); strings.Contains(body, "?who=") {
		t.Error("a link carries the address of the person")
	}
	res := postForm(t, srv, "/person", token, "do=take&who=ana%40example.com")
	if d := res.Header().Get("Content-Disposition"); !strings.Contains(d, "attachment") || strings.Contains(d, "ana") || res.Body.String() != "all of it" {
		t.Errorf("the download is %q, %d", d, res.Code)
	}
}

// A program is answered nothing about anybody, whatever it was given.
func TestAProgramIsToldNothingAboutAPerson(t *testing.T) {
	srv, _ := setup(t)
	erased := wireOnePerson(srv)
	srv.MFAFrom = time.Now().Add(time.Hour)
	secret, _, err := srv.Tokens.Issue("ci", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{"do=look&who=ana%40example.com", "do=take&who=ana%40example.com", "do=erase&who=ana%40example.com&basis=request"} {
		res := postForm(t, srv, "/person", secret, form)
		if res.Code != http.StatusForbidden || strings.Contains(res.Body.String(), "dog.png") || len(*erased) > 0 {
			t.Errorf("%s with a program's token answered %d", form, res.Code)
		}
	}
}
