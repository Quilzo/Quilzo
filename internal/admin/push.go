// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
)

// Notifications (app.push), on the Newsletter screen: how many asked for
// them, the drafts agents wrote, and a form to send one. Sending takes a
// person signed in with a passkey: a notification reaches everybody who
// asked at once and cannot be taken back, so neither a program's token
// nor a session signed in with one alone sends it.

// PushHooks are what the screen asks of notifications.
type PushHooks struct {
	Status func() (PushView, error)
	// Send sends one, new or a draft, and says how many took it of how
	// many were sent it; a reason sends past the day's limit.
	Send    func(title, body, url, draft, reason string, by Actor) (delivered, to int, err error)
	Dismiss func(id string, by Actor) error
}

// PushView is what the screen shows.
type PushView struct {
	On                             bool
	Subscribers, SentToday, PerDay int
	Problem                        string
	Drafts                         []PushDraft
	Sent                           []PushSent
}

// PushDraft is a notification waiting for a person.
type PushDraft struct{ ID, Title, Body, URL, Note, By string }

// PushSent is one that went, counted.
type PushSent struct {
	When, Title, By, Forced        string
	To, Delivered, Dropped, Failed int
}

// byPasskey says the request is a person's, signed in with a passkey in
// this browser.
func byPasskey(p principal) bool {
	return p.Session && !p.Bearer && slices.Contains(p.Methods, auth.MethodPasskey)
}

// pushAct sends or dismisses a notification.
func (s *Server) pushAct(w http.ResponseWriter, r *http.Request, p principal, do string) {
	if s.Push == nil {
		http.NotFound(w, r)
		return
	}
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	if !byPasskey(p) {
		newsletterBack(w, r, "", errors.New("a notification is sent by a person signed in here with a passkey; "+
			"sign in with yours, or send it with quilzo app push send"))
		return
	}
	if do == "push-dismiss" {
		newsletterBack(w, r, "Dismissed.", s.Push.Dismiss(r.FormValue("draft"), p.actor()))
		return
	}
	if r.FormValue("sure") != "1" {
		newsletterBack(w, r, "", errors.New("tick the box to say it goes to everybody who asked: a notification cannot be taken back"))
		return
	}
	reason := ""
	if r.FormValue("force") == "1" {
		reason = strings.TrimSpace(r.FormValue("reason"))
		if reason == "" {
			newsletterBack(w, r, "", errors.New("say why this one cannot wait for tomorrow"))
			return
		}
	}
	got, to, err := s.Push.Send(r.FormValue("title"), r.FormValue("body"), r.FormValue("url"), r.FormValue("draft"),
		reason, p.actor())
	newsletterBack(w, r, fmt.Sprintf("Sent. %d of %d took it.", got, to), err)
}
