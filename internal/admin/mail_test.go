// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Mail shows how it is set up without the password, saves it, tries it and
// forgets it.
func TestMailScreen(t *testing.T) {
	srv, token := setup(t)
	now := MailNow{On: true, Host: "smtp.example.org", Port: 465, From: "hello@example.org", Username: "shop", Password: true, Ports: []int{587, 465}}
	var asked MailAsk
	var tried string
	off := false
	srv.Mail = &MailHooks{
		Now: func() MailNow { return now },
		Set: func(a MailAsk, _ Actor) error {
			if asked = a; a.Host == "" {
				return errors.New("give the mail server's name")
			}
			return nil
		},
		Test: func(to string, _ Actor) error { tried = to; return nil },
		Stop: func(Actor) error { off = true; return nil },
	}
	page := get(t, srv, "/mail", token)
	if page.Header().Get("Cache-Control") != "no-store" {
		t.Error("the page is kept by a browser")
	}
	for _, want := range []string{`value="smtp.example.org"`, `<option value="465" selected>`, `value="hello@example.org"`, "One is kept", "Send a test", "Stop sending mail"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("no %q on the page", want)
		}
	}
	res := postForm(t, srv, "/mail/do", token, url.Values{"do": {"save"}, "host": {" smtp.other.example "}, "port": {"587"}, "from": {"a@other.example"}, "username": {"u"}, "password": {" p w "}}.Encode())
	if res.Code != http.StatusSeeOther || asked != (MailAsk{Host: "smtp.other.example", Port: 587, From: "a@other.example", Username: "u", Password: " p w "}) {
		t.Errorf("saving: %d, %+v", res.Code, asked)
	}
	// Refused, it is there to put right, all but the password.
	res = postForm(t, srv, "/mail/do", token, url.Values{"do": {"save"}, "from": {"typed@other.example"}, "password": {"not-to-be-shown"}}.Encode())
	if b := res.Body.String(); !strings.Contains(b, "typed@other.example") || !strings.Contains(b, "Give the mail server") || strings.Contains(b, "not-to-be-shown") {
		t.Errorf("refused: %d", res.Code)
	}
	postForm(t, srv, "/mail/do", token, url.Values{"do": {"test"}, "to": {"me@example.org"}}.Encode())
	postForm(t, srv, "/mail/do", token, url.Values{"do": {"off"}}.Encode())
	if tried != "me@example.org" || !off {
		t.Errorf("tried %q, off %v", tried, off)
	}
	if res := postForm(t, srv, "/mail/do", token, url.Values{"do": {"else"}}.Encode()); res.Code != http.StatusBadRequest {
		t.Errorf("an action there is none of: %d", res.Code)
	}
}
