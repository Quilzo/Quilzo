// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
)

// Mail: which server letters go out by, and one letter to try it.

// MailHooks reach how mail is set up.
type MailHooks struct {
	Now  func() MailNow
	Set  func(ask MailAsk, by Actor) error
	Stop func(by Actor) error
	// Test sends one letter, and answers with what the server said where it
	// would not take it.
	Test func(to string, by Actor) error
}

// MailNow is how it is set up. The password is said to be there, and is on no
// page and in no answer.
type MailNow struct {
	On       bool   `json:"on"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	From     string `json:"from,omitempty"`
	Username string `json:"username,omitempty"`
	Password bool   `json:"password_kept"`
	Problem  string `json:"problem,omitempty"`
	// Ports are the ones to choose from, the usual one first.
	Ports []int `json:"-"`
}

// MailAsk is what the form asks for. No password keeps the one there is, for
// the same server and name.
type MailAsk struct {
	Host, From, Username, Password string
	Port                           int
}

func (s *Server) handleMail(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Mail == nil {
		s.unwired(w, r, p, "Mail", "mail")
		return
	}
	q := r.URL.Query()
	s.showMail(w, r, p, s.Mail.Now(), q.Get("m"), q.Get("e"))
}

func (s *Server) showMail(w http.ResponseWriter, r *http.Request, p principal, now MailNow, message, problem string) {
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, "mail.html", map[string]any{"Title": "Mail", "Nav": "mail", "Principal": p,
		"Now": now, "Message": message, "Error": problem})
}

// handleMailDo saves the server, tries it, or forgets it.
func (s *Server) handleMailDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Mail == nil {
		http.NotFound(w, r)
		return
	}
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	said, err := "", error(nil)
	switch r.PostFormValue("do") {
	case "save":
		ask := MailAsk{Host: v("host"), From: v("from"), Username: v("username"), Password: r.PostFormValue("password")}
		ask.Port, _ = strconv.Atoi(v("port"))
		if err = s.Mail.Set(ask, p.actor()); err != nil {
			// What was typed is there to put right, all but the password.
			now := s.Mail.Now()
			now.Host, now.Port, now.From, now.Username = ask.Host, ask.Port, ask.From, ask.Username
			s.showMail(w, r, p, now, "", asNotice(err.Error()))
			return
		}
		said = "Saved. Send yourself a test to see that it works."
	case "test":
		if err = s.Mail.Test(v("to"), p.actor()); err == nil {
			said = "The mail server took a test for " + v("to") + ". If it does not arrive, look in the spam folder."
		}
	case "off":
		if err = s.Mail.Stop(p.actor()); err == nil {
			said = "Mail is off, and the server and its password are forgotten."
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	q := url.Values{"m": {said}}
	if err != nil {
		q = url.Values{"e": {asNotice(err.Error())}}
	}
	http.Redirect(w, r, "/mail?"+q.Encode(), http.StatusSeeOther)
}
