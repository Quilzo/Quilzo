// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/store"
)

// asJob signs in as somebody holding one job and nothing else.
func asJob(t *testing.T, job string) (*Server, string) {
	t.Helper()
	srv, _ := fullyWired(t)
	j, ok := auth.JobNamed(job)
	if !ok {
		t.Fatalf("no job %q", job)
	}
	pol := &auth.Policy{}
	top := auth.RoleReader
	for _, b := range j.Bindings {
		b.Principal = "worker"
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
		if b.Role.AtLeast(top) {
			top = b.Role
		}
	}
	ts := &auth.TokenStore{}
	secret, _, err := ts.IssueSession("test", "worker", top, "/", time.Hour, top, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	srv.Policy, srv.Tokens = pol, ts
	return srv, secret
}

// Each job opens its own screens and no others.
func TestAJobOpensItsScreensAndNoOthers(t *testing.T) {
	for _, c := range []struct {
		job       string
		open      []string
		closed    []string
		firstStop string
	}{
		{"analyst",
			[]string{"/security/shield", "/security/signins", "/logs"},
			[]string{"/people", "/access", "/settings", "/page/index", "/security", "/security/frameworks", "/inbox", "/members"},
			"/security/shield"},
		{"compliance",
			[]string{"/programme/posture", "/programme/risks", "/security", "/security/frameworks", "/logs"},
			[]string{"/security/shield", "/security/signins", "/people", "/page/index", "/inbox"},
			"/programme/posture"},
		{"auditor",
			[]string{"/programme/posture", "/programme/decisions", "/security", "/security/frameworks", "/security/rules", "/security/integrity", "/security/inventory", "/security/scan", "/security/agents", "/logs"},
			[]string{"/security/shield", "/security/signins", "/people", "/access", "/page/index", "/inbox", "/boards", "/members"},
			"/programme/posture"},
		// The Shield and Sign-ins screens are for operating them, and the
		// inbox and boards for answering and moderating: internal audit
		// reads the shield's state from the command line and the API.
		{"internal-audit",
			[]string{"/security", "/security/frameworks", "/security/agents", "/logs", "/page/index"},
			[]string{"/people", "/access", "/settings", "/meetings", "/security/shield", "/security/signins", "/inbox", "/boards"},
			""},
		{"support",
			[]string{"/inbox", "/boards"},
			[]string{"/security/shield", "/security", "/logs", "/people", "/page/index", "/members"},
			"/inbox"},
	} {
		t.Run(c.job, func(t *testing.T) {
			srv, token := asJob(t, c.job)
			for _, path := range c.open {
				if w := get(t, srv, path, token); w.Code != http.StatusOK {
					t.Errorf("%s cannot open %s: %d", c.job, path, w.Code)
				}
			}
			for _, path := range c.closed {
				if w := get(t, srv, path, token); w.Code == http.StatusOK {
					t.Errorf("%s opened %s", c.job, path)
				}
			}
			w := get(t, srv, "/", token)
			if c.firstStop == "" {
				if w.Code != http.StatusOK {
					t.Errorf("the front door refused %s: %d", c.job, w.Code)
				}
				return
			}
			if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), c.firstStop) {
				t.Errorf("the front door sent %s to %d %q", c.job, w.Code, w.Header().Get("Location"))
			}
		})
	}
}

// Granting is a whole-site decision, whatever area somebody administers.
func TestAnAreaAdministratorCannotGrant(t *testing.T) {
	srv, token := asJob(t, "analyst")
	w := postForm(t, srv, "/people/grant", token, "principal=mallory&role=admin&resource=/")
	if w.Code == http.StatusSeeOther || w.Code == http.StatusOK {
		if srv.Policy.Evaluate("mallory", auth.ActView, "/").Allowed {
			t.Fatal("an analyst granted somebody the whole site")
		}
	}
	w = postForm(t, srv, "/people/grant", token, "principal=mallory&role=admin&resource=/@security")
	if srv.Policy.Evaluate("mallory", auth.ActView, auth.AreaSecurity).Allowed {
		t.Error("an analyst granted somebody their own area")
	}
}

// The Team screen grants a job, with an end, and shows it.
func TestThePeopleScreenGrantsAJobUntilADay(t *testing.T) {
	srv, token := setup(t)
	day := time.Now().AddDate(0, 0, 14).Format("2006-01-02")
	postForm(t, srv, "/people/grant", token, "new_principal=lee&role=job%3Asupport&until="+day)
	if !srv.Policy.Evaluate("lee", auth.ActEditDraft, auth.AreaInbox).Allowed ||
		srv.Policy.Evaluate("lee", auth.ActEditDraft, "/index").Allowed {
		t.Fatal("the support job was not granted as its areas alone")
	}
	for _, b := range srv.Policy.Bindings {
		if b.Principal == "lee" && b.Expires == 0 {
			t.Errorf("a grant with an end day never ends: %+v", b)
		}
	}
	if body := get(t, srv, "/people", token).Body.String(); !strings.Contains(body, "until ") {
		t.Error("the Team screen does not say when the grant ends")
	}
	// A day already gone is refused, not granted forever.
	postForm(t, srv, "/people/grant", token, "new_principal=old&role=reader&until=2020-01-01")
	if srv.Policy.Evaluate("old", auth.ActView, "/").Allowed {
		t.Error("a grant ending in the past was made")
	}
}

// An auditor reads the evidence and changes none of it.
func TestAnAuditorReadsEvidenceAndChangesNothing(t *testing.T) {
	srv, token := asJob(t, "auditor")
	body := get(t, srv, "/security/integrity", token).Body.String()
	if strings.Contains(body, `action="/security/verify"`) {
		t.Error("an auditor is offered verifying the store")
	}
	if w := postForm(t, srv, "/security/verify", token, ""); w.Code != http.StatusForbidden {
		t.Errorf("an auditor verified the store: %d", w.Code)
	}
}

// A reader over the whole site reads pages, not the audit log or the
// posture: the guarded areas need administrator over the site.
func TestAReaderOverTheSiteDoesNotReadTheLogOrThePosture(t *testing.T) {
	srv, token := asRole(t, auth.RoleReader)
	for _, path := range []string{"/logs", "/security", "/security/frameworks", "/security/integrity"} {
		if w := get(t, srv, path, token); w.Code == http.StatusOK {
			t.Errorf("a reader opened %s", path)
		}
	}
}

// An auditor's access has to end: the Team screen will not grant it for ever.
func TestTheAuditorJobIsOnlyGrantedUntilADay(t *testing.T) {
	srv, token := setup(t)
	postForm(t, srv, "/people/grant", token, "new_principal=assessor&role=job%3Aauditor")
	if srv.Policy.Evaluate("assessor", auth.ActView, auth.AreaLog).Allowed {
		t.Fatal("an auditor was granted with no end")
	}
	day := time.Now().AddDate(0, 0, 30).Format("2006-01-02")
	postForm(t, srv, "/people/grant", token, "new_principal=assessor&role=job%3Aauditor&until="+day)
	if !srv.Policy.Evaluate("assessor", auth.ActView, auth.AreaLog).Allowed {
		t.Error("an auditor with an end day was not granted")
	}
}

// A permission is granted from the Team screen like a role, shown as a
// permission, and removed the same way.
func TestAPermissionIsGrantedAndRemovedOnThePeopleScreen(t *testing.T) {
	srv, token := setup(t)
	w := postForm(t, srv, "/people/grant", token, "principal=ria&role=permission:approve&resource=/@agents/newsletter")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if !srv.Policy.Evaluate("ria", auth.ActApprove, auth.AgentResource("newsletter")).Allowed ||
		srv.Policy.Evaluate("ria", auth.ActView, "/").Allowed {
		t.Fatal("the grant was not one permission on one agent")
	}
	body := get(t, srv, "/people", token).Body.String()
	if !strings.Contains(body, `approve <span class="hint">permission</span>`) || !strings.Contains(body, "<code>/@agents/newsletter</code>") ||
		!strings.Contains(body, "permission:install-features") {
		t.Errorf("the screen does not show or offer permissions")
	}
	postForm(t, srv, "/people/grant", token, "principal=ria&role=permission:fly&resource=/")
	if srv.Policy.Evaluate("ria", auth.ActInstall, "/").Allowed {
		t.Error("a made-up permission granted something")
	}
	postForm(t, srv, "/people/revoke", token, "principal=ria&role=approve&resource=/@agents/newsletter")
	if srv.Policy.Evaluate("ria", auth.ActApprove, auth.AgentResource("newsletter")).Allowed {
		t.Error("the permission was not removed")
	}
}

// A permission granted alone works through the person's own session, whose
// credential carries only their role; an administrator's credential capped
// to reader does not gain what their role gives.
func TestAPermissionWorksThroughThePersonsOwnSession(t *testing.T) {
	srv, _ := setup(t)
	srv.Policy.Grant(auth.Binding{Principal: "ria", Role: auth.RoleReader, Resource: "/"})
	srv.Policy.Grant(auth.Binding{Principal: "ria", Permission: auth.ActInstall, Resource: "/"})
	tok, _, err := srv.Tokens.IssueSession("ria", "ria", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/make", tok); w.Code == http.StatusForbidden {
		t.Errorf("install-features did not open Make: %d", w.Code)
	}
	if w := get(t, srv, "/people", tok); w.Code != http.StatusForbidden {
		t.Errorf("install-features opened People: %d", w.Code)
	}
	capped, _, err := srv.Tokens.IssueSession("capped", "editor", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/make", capped); w.Code != http.StatusForbidden {
		t.Errorf("an administrator's reader credential opened Make: %d", w.Code)
	}
}

// The Records screen shows somebody granted one collection that collection,
// and refuses their writes to another; it is in their menu.
func TestTheDataScreenShowsOnlyTheCollectionsGranted(t *testing.T) {
	srv, _ := setup(t)
	tree := ""
	for _, c := range []string{"samples", "payroll"} {
		next, _, err := collection.Put(srv.Store, tree, c, collection.Record{ID: strings.Repeat("b", 32),
			Fields: map[string]any{"name": c}}, time.Now(), nil)
		if err != nil {
			t.Fatal(err)
		}
		tree = next
	}
	var wrote []string
	srv.Data = &Data{Tree: func(*store.Store) (string, error) { return tree, nil },
		Commit: func(_ *store.Store, next, msg, by string) error { wrote = append(wrote, msg); return nil }}
	srv.Policy.Grant(auth.Binding{Principal: "tech", Role: auth.RoleAuthor, Resource: auth.DataResource("samples")})
	tok, _, err := srv.Tokens.IssueSession("tech", "tech", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/records", tok).Body.String()
	if !strings.Contains(body, "samples") || strings.Contains(body, "payroll") || !strings.Contains(body, `href="/records"`) {
		t.Errorf("the Records screen shows the wrong collections")
	}
	if get(t, srv, "/records?c=payroll", tok).Body.String() == "" {
		t.Fatal("no answer")
	}
	if w := postForm(t, srv, "/records/save", tok, "collection=payroll&fields=%7B%22name%22%3A%22x%22%7D"); w.Code != http.StatusForbidden {
		t.Errorf("a write to another collection answered %d", w.Code)
	}
	if w := postForm(t, srv, "/records/save", tok, "collection=samples&fields=%7B%22name%22%3A%22x%22%7D"); w.Code == http.StatusForbidden {
		t.Errorf("a write to the granted collection was refused")
	}
}

// A role an installed feature declares is offered, granted and removed on
// the Team screen as one thing, and shown as the role it is.
func TestARoleInAnAppIsGrantedAndRemovedAsOne(t *testing.T) {
	srv, token := setup(t)
	srv.AppRoles = func() ([]auth.AppRole, error) {
		return []auth.AppRole{{Name: "lab-samples/technician", Title: "Lab technician",
			Grants: []string{"reads and writes the records in \"samples\"", "reads the page \"samples\""},
			Bindings: []auth.Binding{{Role: auth.RoleAuthor, Resource: auth.DataResource("samples")},
				{Role: auth.RoleReader, Resource: "/samples"}}}}, nil
	}
	if !strings.Contains(get(t, srv, "/people", token).Body.String(), `value="app:lab-samples/technician"`) {
		t.Error("the role is not offered")
	}
	if w := postForm(t, srv, "/people/grant", token, "principal=tess&role=app:lab-samples/technician&resource=/"); w.Code != http.StatusSeeOther {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if !srv.Policy.Holds("tess", "lab-samples/technician") ||
		!srv.Policy.Evaluate("tess", auth.ActEditDraft, auth.DataResource("samples")).Allowed ||
		srv.Policy.Evaluate("tess", auth.ActEditDraft, "/samples").Allowed {
		t.Fatal("the grant is not the role")
	}
	body := get(t, srv, "/people", token).Body.String()
	if strings.Count(body, `lab-samples/technician <span class="hint">role in an app</span>`) != 1 ||
		!strings.Contains(body, "<code>author on /@data/samples</code>, <code>reader on /samples</code>") {
		t.Errorf("the role is not shown as one row")
	}
	if w := postForm(t, srv, "/people/grant", token, "principal=tess&role=app:lab-samples/cleaner&resource=/"); w.Code != http.StatusSeeOther ||
		len(srv.Policy.Snapshot()) != 3 {
		t.Errorf("a role nobody declares was granted: %+v", srv.Policy.Snapshot())
	}
	postForm(t, srv, "/people/revoke", token, "principal=tess&role=app:lab-samples/technician&resource=/@data/samples")
	if srv.Policy.Holds("tess", "lab-samples/technician") || srv.Policy.Evaluate("tess", auth.ActView, "/samples").Allowed {
		t.Error("removing the role left part of it")
	}
}

// Internal audit reads the protection screens and changes nothing on them.
func TestInternalAuditChangesNothing(t *testing.T) {
	srv, token := asJob(t, "internal-audit")
	for _, path := range []string{"/security/shield/freeze", "/security/verify", "/people/grant"} {
		if w := postForm(t, srv, path, token, "principal=mallory&role=admin&resource=/"); w.Code == http.StatusSeeOther || w.Code == http.StatusOK {
			t.Errorf("internal audit changed %s: %d", path, w.Code)
		}
	}
	if srv.Policy.Evaluate("mallory", auth.ActView, "/").Allowed {
		t.Error("internal audit granted somebody access")
	}
}

// The Team screen grants a guest for a time, says so, and refuses a
// guest made more than a guest.
func TestThePeopleScreenGrantsAGuest(t *testing.T) {
	srv, token := setup(t)
	// A second administrator, so making somebody an administrator would
	// wait for one: a guest made one is refused before it is proposed.
	if err := srv.Policy.Grant(auth.Binding{Principal: "sam", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().AddDate(0, 0, 30).Format("2006-01-02")
	postForm(t, srv, "/people/grant", token, "new_principal=ana&role=job%3Aauditor&guest=on&until="+day)
	if _, guest := srv.Policy.GuestUntil("ana", time.Now()); !guest || !srv.Policy.Evaluate("ana", auth.ActView, auth.AreaLog).Allowed {
		t.Fatal("the auditor was not granted as a guest")
	}
	if body := get(t, srv, "/people", token).Body.String(); !strings.Contains(body, "guest until ") || !strings.Contains(body, "as a guest") {
		t.Error("the Team screen does not say who is a guest")
	}
	w := postForm(t, srv, "/people/grant", token, "new_principal=ivy&role=reader&resource=/docs&guest=on&until="+day)
	if body := get(t, srv, w.Header().Get("Location"), token).Body.String(); !strings.Contains(body, "as a guest until") {
		t.Error("the Team screen does not say who is a guest")
	}
	for _, c := range []struct{ form, want string }{
		{"new_principal=fay&role=author&resource=/blog&guest=on", "choose the day in Until"},
		{"new_principal=fay&role=admin&resource=/&guest=on&until=" + day, "never publishes or administers"},
		{"principal=ana&role=author&resource=/", "a guest here until"},
	} {
		w := postForm(t, srv, "/people/grant", token, c.form)
		if srv.Policy.Evaluate("fay", auth.ActView, "/").Allowed || srv.Policy.Evaluate("ana", auth.ActEditDraft, "/index").Allowed {
			t.Errorf("%s was granted", c.form)
		}
		if body := get(t, srv, w.Header().Get("Location"), token).Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("%s: the screen does not say %q", c.form, c.want)
		}
	}
	if pending, _ := srv.Dual.Store.Pending(time.Now()); len(pending) > 0 {
		t.Error("a guest made an administrator waited for a second administrator before being refused")
	}
}
