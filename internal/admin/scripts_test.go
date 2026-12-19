// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
)

// The Scripts screen shows each script's declaration and its code, as text,
// and approves the one the person read, by its digest; an author reads it
// and approves nothing.
func TestTheScriptsScreen(t *testing.T) {
	srv, token := setup(t)
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	list := ScriptList{On: true, Scripts: []ScriptRow{
		{Name: "calc", Purpose: "works out repayments", Runs: "boxed", Consent: "necessary", Digest: "sha256-calc",
			Connects: []string{"https://rates.example"}, Bytes: 40, State: "not approved",
			Code: `document.body.innerHTML = "</pre><b>not markup</b>"`},
		{Name: "tag", Purpose: "counts visits", Runs: "page", On: []string{"pricing"}, Consent: "statistics",
			Digest: "sha256-tag", State: "runs for visitors who agree to statistics scripts", Running: true,
			Approved: true, ApprovedBy: []string{"dana", "sam"}, ApprovedAt: &at, Code: "window.counted = 1"},
		{Name: "broken", State: "wrong", Problem: "a script needs a purpose"},
	}}
	var drafts []bool
	var approved [][3]string
	var revoked []string
	srv.Scripts = &Scripts{
		List: func(draft bool, _ Actor) (ScriptList, error) { drafts = append(drafts, draft); return list, nil },
		Approve: func(name, digest, why string, _ Actor) (bool, error) {
			approved = append(approved, [3]string{name, digest, why})
			if digest != "sha256-"+name {
				return false, errors.New(name + " has changed since it was read")
			}
			return name != "tag", nil
		},
		Revoke: func(name string, _ Actor) error { revoked = append(revoked, name); return nil },
	}

	page := get(t, srv, "/scripts", token).Body.String()
	whole(t, page)
	for _, want := range []string{"works out repayments", "https://rates.example", "in a frame of its own",
		"on the page, on <code>pricing</code>", "dana and sam", "statistics: it runs only for visitors who agree",
		`&lt;/pre&gt;&lt;b&gt;not markup&lt;/b&gt;`, `name="digest" value="sha256-calc"`, "a script needs a purpose",
		"Take the approval back", "The site's scripts are on."} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen lacks %s", want)
		}
	}
	if strings.Contains(page, `<b>not markup</b>`) {
		t.Error("a script's code was drawn as markup")
	}
	if strings.Count(page, `value="approve"`) != 1 {
		t.Error("approval is offered for a script that runs, or one that is wrong")
	}
	if len(drafts) != 1 || !drafts[0] {
		t.Errorf("the screen did not show the draft first: %v", drafts)
	}
	if get(t, srv, "/scripts?published=1", token); len(drafts) != 2 || drafts[1] {
		t.Errorf("asking for what is published listed %v", drafts)
	}

	code, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"approve"}, "name": {"calc"},
		"digest": {"sha256-calc"}, "reason": {"the repayments page"}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "approved") || approved[0] != [3]string{"calc", "sha256-calc", "the repayments page"} {
		t.Errorf("approving went %d to %q: %v", code, loc, approved)
	}
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"approve"}, "name": {"tag"},
		"digest": {"sha256-tag"}}); !strings.Contains(loc, "second+administrator") {
		t.Errorf("a page script's approval went to %q", loc)
	}
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"approve"}, "name": {"calc"},
		"digest": {"sha256-old"}}); !strings.Contains(loc, "e=") || !strings.Contains(loc, "changed") {
		t.Errorf("approving a changed script went to %q", loc)
	}
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"revoke"}, "name": {"tag"}}); !strings.Contains(loc, "no+longer+runs") ||
		len(revoked) != 1 {
		t.Errorf("taking back went to %q: %v", loc, revoked)
	}
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"delete"}, "name": {"tag"}}); !strings.Contains(loc, "e=") {
		t.Errorf("an unknown change went to %q", loc)
	}
	if w := get(t, srv, "/scripts/change", token); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET of the change answered %d", w.Code)
	}

	if err := srv.Policy.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	rae, _, err := srv.Tokens.IssueSession("rae", "rae", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if page := get(t, srv, "/scripts", rae).Body.String(); !strings.Contains(page, "works out repayments") ||
		strings.Contains(page, `value="approve"`) || strings.Contains(page, `value="revoke"`) {
		t.Error("an author is offered approval, or cannot read the scripts")
	}
	before := len(approved)
	if code, _ := postFormLoc(t, srv, rae, "/scripts/change", url.Values{"op": {"approve"}, "name": {"calc"},
		"digest": {"sha256-calc"}}); code != http.StatusForbidden || len(approved) != before {
		t.Errorf("an author approved a script: %d", code)
	}

	srv.Scripts = nil
	if page := get(t, srv, "/scripts", token).Body.String(); !strings.Contains(page, "started without the site") {
		t.Error("a build without scripts does not say so")
	}
}
