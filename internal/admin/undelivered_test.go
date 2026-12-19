// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/auth"
)

// The Integrations screen lists writes that did not get through, and an
// administrator takes one off once it is settled; nobody else can.
func TestUndeliveredWritesAreShownAndSettled(t *testing.T) {
	srv, token := setup(t)
	list := []agentexec.Undelivered{{At: time.Now(), Agent: "errands", Run: "run-1", Step: 3, Integration: "crm",
		Tool: "createContact", Key: "qz-abc", Error: "crm answered 503"}}
	var dismissed []int
	srv.Integrations = &Integrations{
		Undelivered: func() ([]agentexec.Undelivered, error) { return list, nil },
		Dismiss:     func(n int, by string) error { dismissed = append(dismissed, n); return nil },
	}
	body := get(t, srv, "/integrations", token).Body.String()
	for _, want := range []string{"Writes that did not get through", "createContact", "qz-abc", "crm answered 503", "run run-1, step 3"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if _, loc := postFormLoc(t, srv, token, "/integrations/undelivered", url.Values{"n": {"1"}}); refused(loc) || len(dismissed) != 1 || dismissed[0] != 1 {
		t.Fatalf("%s %v", loc, dismissed)
	}
	editor, etoken := asRole(t, auth.RolePublisher)
	editor.Integrations = srv.Integrations
	postFormLoc(t, editor, etoken, "/integrations/undelivered", url.Values{"n": {"1"}})
	if len(dismissed) != 1 {
		t.Fatal("a publisher took one off the list")
	}
}

// One that may have been done says so, and is sent again from the screen
// with its key: where the far side keeps no keys only once the person says
// they looked, and by an administrator alone.
func TestAnUndeliveredWriteIsSentAgainWithItsKey(t *testing.T) {
	srv, token := setup(t)
	list := []agentexec.Undelivered{
		{At: time.Now(), Agent: "errands", Run: "run-1", Step: 3, Integration: "crm", Tool: "createContact",
			Key: "qz-abc", Error: "crm: context deadline exceeded", InDoubt: true},
		{At: time.Now(), Agent: "errands", Run: "run-1", Step: 5, Integration: "billing", Tool: "charge",
			Key: "qz-def", Error: "billing answered 504", InDoubt: true, KeepsKeys: true},
		{At: time.Now(), Agent: "errands", Integration: "crm", Tool: "createContact", Error: "crm answered 503"},
	}
	type sent struct {
		key     string
		checked bool
		by      string
	}
	var resent []sent
	srv.Integrations = &Integrations{
		Undelivered: func() ([]agentexec.Undelivered, error) { return list, nil },
		Resend: func(key string, checked bool, by Actor) (string, error) {
			resent = append(resent, sent{key, checked, by.Name})
			return "ok", nil
		},
	}
	body := get(t, srv, "/integrations", token).Body.String()
	if strings.Count(body, `action="/integrations/undelivered/resend"`) != 2 {
		t.Fatalf("a write that names no run, or none at all, offered to send again:\n%s", body)
	}
	if strings.Count(body, `name="checked"`) != 1 || !strings.Contains(body, "I looked at crm and it was not done") ||
		!strings.Contains(body, "it may have been done all the same") {
		t.Fatalf("the screen does not say what sending it again needs:\n%s", body)
	}
	if _, loc := postFormLoc(t, srv, token, "/integrations/undelivered/resend",
		url.Values{"key": {"qz-abc"}, "checked": {"1"}}); refused(loc) || len(resent) != 1 ||
		resent[0] != (sent{"qz-abc", true, resent[0].by}) || resent[0].by == "" {
		t.Fatalf("%s %+v", loc, resent)
	}
	editor, etoken := asRole(t, auth.RolePublisher)
	editor.Integrations = srv.Integrations
	postFormLoc(t, editor, etoken, "/integrations/undelivered/resend", url.Values{"key": {"qz-def"}})
	if len(resent) != 1 {
		t.Fatal("a publisher sent a write again")
	}
}
