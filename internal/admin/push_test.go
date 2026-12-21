// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/url"
	"strings"
	"testing"
)

// A notification is sent from the Newsletter screen by a person signed in
// with a passkey, who says they know it cannot be taken back; the same
// administrator's token, sent by a program, sends nothing.
func TestANotificationIsSentOnlyFromAPasskeySession(t *testing.T) {
	srv, session := setup(t)
	var sent []string
	srv.Push = &PushHooks{
		Status: func() (PushView, error) { return PushView{On: true, Subscribers: 4, PerDay: 3}, nil },
		Send: func(title, body, u, draft, reason string, by Actor) (int, int, error) {
			sent = append(sent, title+"|"+by.Name)
			return 4, 4, nil
		},
		Dismiss: func(string, Actor) error { return nil },
	}
	page := get(t, srv, "/newsletter", session).Body.String()
	if !strings.Contains(page, `id="nl-push"`) || !strings.Contains(page, "4 asked for them") {
		t.Fatalf("the screen has no notifications:\n%s", page)
	}
	form := url.Values{"do": {"push-send"}, "title": {"Open on Sunday"}, "sure": {"1"}}
	// The session's secret, sent as a program sends it.
	w := postForm(t, srv, "/newsletter/act", session, form.Encode())
	if len(sent) != 0 || !strings.Contains(w.Header().Get("Location"), "passkey") {
		t.Fatalf("a bearer credential sent it: %d %s", w.Code, w.Header().Get("Location"))
	}
	unsure := url.Values{"do": {"push-send"}, "title": {"Open on Sunday"}}
	if w := postFormAs(t, srv, "/newsletter/act", session, unsure); len(sent) != 0 || !strings.Contains(w.Header().Get("Location"), "tick") {
		t.Errorf("sent without the box ticked: %s", w.Header().Get("Location"))
	}
	w = postFormAs(t, srv, "/newsletter/act", session, form)
	if len(sent) != 1 || sent[0] != "Open on Sunday|editor" || !strings.Contains(w.Header().Get("Location"), "Sent") {
		t.Errorf("a passkey session did not send it: %v %s", sent, w.Header().Get("Location"))
	}
}
