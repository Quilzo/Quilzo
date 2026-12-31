// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/enrol"
	"github.com/quilzo/quilzo/internal/site"
)

// writtenBy is a server with two administrators, editor and lee, kim who
// may publish, and a change editor wrote waiting for one approval; and what
// the log is told.
func writtenBy(t *testing.T, required int) (*Server, string, *collab.Proposal, *[]map[string]string) {
	t.Helper()
	srv, editor := fullyWired(t)
	srv.Enrol = &enrol.Store{Path: filepath.Join(t.TempDir(), "enrolments.json")}
	for who, role := range map[string]auth.Role{"lee": auth.RoleAdmin, "kim": auth.RolePublisher} {
		if err := srv.Policy.Grant(auth.Binding{Principal: who, Role: role, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	prop := &collab.Proposal{Content: draftWrittenBy(t, srv, "opening hours"), Author: "editor",
		AuthorKind: "human", CreatedAt: time.Now().Unix()}
	srv.Approvals = &Approvals{
		Policy:  func() (collab.Policy, error) { return collab.Policy{Required: required, RequireHumanForAI: true}, nil },
		Current: func() (*collab.Proposal, error) { p := *prop; return &p, nil },
		Save:    func(p *collab.Proposal) error { *prop = *p; return nil },
		KindOf:  func(string) string { return "human" },
		Decide:  decideSigned,
	}
	var logged []map[string]string
	srv.Audit = func(action, _ string, d map[string]string) {
		e := map[string]string{"action": action}
		for k, v := range d {
			e[k] = v
		}
		logged = append(logged, e)
	}
	return srv, editor, prop, &logged
}

// With no approvals asked for, one administrator gives kim a passkey link,
// and kim's passkey carries who gave it. Once a change needs an approval,
// kim's does not count for that administrator's own change, and a new link
// waits for the other administrator; the one they agree to counts.
func TestThePasskeyAnAuthorGaveOutDoesNotApproveTheirChange(t *testing.T) {
	srv, editor, prop, _ := writtenBy(t, 1)
	open := srv.Approvals.Policy
	srv.Approvals.Policy = func() (collab.Policy, error) { return collab.Policy{}, nil }
	secret := linkIn(postForm(t, srv, "/people/enrol", editor, "principal=kim").Body.String())
	if secret == "" {
		t.Fatal("with no approvals asked for, a link for a publisher waited")
	}
	srv.Approvals.Policy = open
	key := newFake(t, "kim-key")
	first := key.enrol(t, srv, secret)
	if first.Code != http.StatusOK || srv.Passkeys.Credentials[0].GivenBy != "editor" {
		t.Fatalf("enrolling: %d, %+v", first.Code, srv.Passkeys.Credentials)
	}
	kim := cookieFrom(first)
	if page := get(t, srv, "/review", kim).Body.String(); !strings.Contains(page, "ask another administrator for a new link") {
		t.Error("Review does not say why kim's approval would not count")
	}
	if w := approveReviewOnScreen(t, srv, kim, "fine"); w.Code != http.StatusForbidden || len(prop.Approvals) != 0 {
		t.Fatalf("the author's own link approved their change: %d %s", w.Code, w.Body)
	}

	w := postForm(t, srv, "/people/enrol", editor, "principal=kim")
	if linkIn(w.Body.String()) != "" || !strings.Contains(w.Header().Get("Location"), "waits+for+a+second+administrator") {
		t.Fatalf("a link for somebody who may approve did not wait: %d %s", w.Code, w.Header().Get("Location"))
	}
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 || pend[0].Kind != dual.Enrol {
		t.Fatalf("waiting: %+v", pend)
	}
	lee, _, err := srv.Tokens.IssueSession("lee", "lee", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	approveOnPeople(t, srv, lee, pend[0].ID)
	secret = linkIn(postForm(t, srv, "/people/pending", editor, "do=receive&id="+pend[0].ID).Body.String())
	if secret == "" {
		t.Fatal("the link lee agreed to was not received")
	}
	second := newFake(t, "kim-second").enrol(t, srv, secret)
	if second.Code != http.StatusOK {
		t.Fatalf("enrolling: %d %s", second.Code, second.Body)
	}
	if w := approveReviewOnScreen(t, srv, cookieFrom(second), "read it"); w.Code != http.StatusOK || len(prop.Approvals) != 1 {
		t.Fatalf("kim's approval with the link lee agreed to: %d %s", w.Code, w.Body)
	}
}

// A refused approval in the browser is in the log as refused, and in
// nobody's words but a code for whose change it was.
func TestARefusedApprovalInTheBrowserIsLoggedAsRefused(t *testing.T) {
	srv, editor, prop, logged := writtenBy(t, 1)
	key := newFake(t, "editor-key")
	key.register(t, srv, editor)
	*logged = nil
	if w := postJSON(t, srv, "/review/approval/approve", editor, key.assert(t, "any")); w.Code != http.StatusForbidden || len(prop.Approvals) != 0 {
		t.Fatalf("the author approved: %d %s", w.Code, w.Body)
	}
	if len(*logged) != 1 {
		t.Fatalf("logged: %v", *logged)
	}
	e := (*logged)[0]
	if e["action"] != "review.approve" || e["outcome"] != "denied" || e["author"] != "editor" || strings.Contains(e["reason"], "editor") {
		t.Errorf("logged: %v", e)
	}
}

// Turning a protection off that is on asks for a reason on Settings, by
// setting it or by resetting it, and waits for a second administrator.
func TestTurningAProtectionOffOnSettingsTakesTwo(t *testing.T) {
	srv, editor := setup(t)
	saved := []byte(`{"values":{"agents.go_live":"true"}}`)
	srv.Settings = &Settings{
		Load: func() (*config.Config, error) { return config.Parse(saved) },
		Save: func(c *config.Config) error { b, err := c.Bytes(); saved = b; return err }}
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	on := func() bool { c, _ := srv.Settings.Load(); return c.Bool("agents.go_live") }
	for _, form := range []url.Values{{"value": {"false"}}, {"reset": {"1"}}} {
		form.Set("key", "agents.go_live")
		w := postForm(t, srv, "/settings/save", editor, form.Encode())
		if loc, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(loc, "supply a reason") || !on() {
			t.Fatalf("%v with no reason: %s", form, loc)
		}
	}
	postForm(t, srv, "/settings/save", editor, url.Values{"key": {"agents.go_live"}, "reset": {"1"}, "reason": {"no agents now"}}.Encode())
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 || !on() {
		t.Fatalf("one administrator turned it off alone: %+v", pend)
	}
	lee, _, _ := srv.Tokens.IssueSession("lee", "lee", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	approveOnPeople(t, srv, lee, pend[0].ID)
	if on() {
		t.Fatal("approved, and it is still on")
	}
	if page := get(t, srv, "/settings", editor).Body.String(); !strings.Contains(page, "no agents now") {
		t.Error("Settings does not say it was turned off, and why")
	}
}

// Going past staging says why, apart from the reason that waives a check:
// one given for the first must not do for the second.
func TestSkippingStagingOnTheScreenSaysWhy(t *testing.T) {
	srv, token := fullyWired(t)
	envs := &site.Envs{Environments: []site.Env{
		{Name: "test", Ref: "env-test", Order: 25}, {Name: "staging", Ref: "env-staging", Order: 50},
		{Name: "production", Ref: site.RefLive, Order: 100, Production: true}}}
	srv.Publishing.Envs = func() (*site.Envs, error) { return envs, nil }
	var logged []map[string]string
	srv.Audit = func(_, _ string, d map[string]string) { logged = append(logged, d) }
	promote := func(to string, more url.Values) string {
		form := url.Values{"from": {"draft"}, "to": {to}, "skip": {"1"}}
		for k, v := range more {
			form[k] = v
		}
		w := postForm(t, srv, "/publishing/promote", token, form.Encode())
		loc, _ := url.QueryUnescape(w.Header().Get("Location"))
		return loc + w.Body.String()
	}
	if said := promote("staging", nil); !strings.Contains(said, "goes past test") || srv.Store.GetRef("env-staging") != "" {
		t.Fatalf("test was skipped with nobody saying why: %s", said)
	}
	if said := promote("staging", url.Values{"skip_reason": {"the shop opens at noon"}}); srv.Store.GetRef("env-staging") == "" {
		t.Fatalf("with a reason: %s", said)
	}
	if last := logged[len(logged)-1]; last["why"] != "the shop opens at noon" {
		t.Errorf("logged: %v", last)
	}
	said := promote("production", url.Values{"skip_reason": {"the shop opens at noon"}})
	if srv.Store.GetRef(site.RefLive) != "" {
		t.Fatal("the reason for going past staging put pages live that a check refuses")
	}
	if !strings.Contains(said, `name="skip_reason" value="the shop opens at noon"`) {
		t.Error("the refusal loses why staging is skipped")
	}
}

// Somebody whose name reads like another's is said to, on the request for a
// second administrator and beside their name on Team; and a name with a
// mark nobody sees is refused before anybody is asked.
func TestTeamSaysWhenTwoNamesReadTheSame(t *testing.T) {
	srv, editor := setup(t)
	for _, who := range []string{"lee", "ravi"} {
		if err := srv.Policy.Grant(auth.Binding{Principal: who, Role: auth.RoleAdmin, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	grant := func(who, role string) string {
		w := postForm(t, srv, "/people/grant", editor, url.Values{"new_principal": {who}, "role": {role}, "resource": {"/"}}.Encode())
		loc, _ := url.QueryUnescape(w.Header().Get("Location"))
		return loc
	}
	if said := grant("\u202eivar", "admin"); !strings.Contains(said, "nobody can see") {
		t.Errorf("a name with a mark nobody sees: %s", said)
	}
	if page := get(t, srv, "/people", editor).Body.String(); strings.Contains(page, "looks like") {
		t.Error("nobody's name reads like another's, and Team says one does")
	}
	grant("rav\u0456", "admin")
	const like = "looks like ravi, who is somebody else here"
	if page := get(t, srv, "/people", editor).Body.String(); !strings.Contains(page, like) {
		t.Error("the request does not say the name looks like ravi")
	}
	if said := grant("Ravi", "author"); !strings.Contains(said, like) {
		t.Errorf("granting Ravi says: %s", said)
	}
	if n := strings.Count(get(t, srv, "/people", editor).Body.String(), like); n < 2 {
		t.Errorf("Team says it %d time(s)", n)
	}
}

// The log is narrowed to the days between two, both included, keeps them on
// the next page, and says so of a day it could not read.
func TestTheLogIsNarrowedByDay(t *testing.T) {
	var events []audit.Event
	for i, at := range []string{"2026-12-01T23:59:59Z", "2026-12-02T00:00:00Z", "2026-12-03T12:00:00Z", "2026-12-04T00:00:00Z"} {
		events = append(events, audit.Event{Seq: int64(i + 1), At: at, Action: "publish", Outcome: audit.Success, Principal: "dana"})
	}
	s, tok := logServer(t, events, true)
	page, _ := getLogs(t, s, tok, "?from=2026-12-02&to=2026-12-03")
	if !strings.Contains(page, "2 of 4 entries") || !strings.Contains(page, `value="2026-12-02"`) {
		t.Error("from the 2nd to the 3rd is not two entries of four")
	}
	page, _ = getLogs(t, s, tok, "?from=last+week")
	if !strings.Contains(page, "4 of 4 entries") || !strings.Contains(page, "has been left out") {
		t.Error("a day that is not one is not left out and said")
	}
	if strings.Contains(page, "#export-log") {
		t.Error("the page points to an export this server has not")
	}
	s.Integrations = &Integrations{Events: func() ([]audit.Event, error) { return nil, nil }}
	if page, _ = getLogs(t, s, tok, ""); !strings.Contains(page, `href="/integrations#export-log"`) {
		t.Error("the page does not say where the log is downloaded")
	}
}
