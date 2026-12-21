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
	"github.com/quilzo/quilzo/internal/site"
)

// The Scripts screen shows each script's declaration and its code, as text,
// with what the lint saw under it and whether a model drafted it, and
// approves the one the person read, by its digest; an author reads it and
// approves nothing.
func TestTheScriptsScreen(t *testing.T) {
	srv, token := setup(t)
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	list := ScriptList{On: true, Scripts: []ScriptRow{
		{Name: "calc", Purpose: "works out repayments", Runs: "boxed", Consent: "necessary", Digest: "sha256-calc",
			Connects: []string{"https://rates.example"}, Bytes: 40, State: "not approved",
			Code: `document.body.innerHTML = "</pre><b>not markup</b>"`, Drafted: "drafted by a model",
			Lint: []site.LintFinding{
				{Kind: site.LintCannot, What: "cannot use document.cookie: a box is at an opaque origin", Line: 3},
				{Kind: site.LintLook, What: "writes text as markup (innerHTML =)", Line: 1, Also: []int{4}},
				{Kind: site.LintLook, What: "sends data to https://rates.example (connects)"}}},
		{Name: "tag", Purpose: "counts visits", Runs: "page", On: []string{"pricing"}, Consent: "statistics",
			Digest: "sha256-tag", State: "runs for visitors who agree to statistics scripts", Running: true,
			Approved: true, ApprovedBy: []string{"dana", "sam"}, ApprovedAt: &at, Code: "window.counted = 1"},
		{Name: "broken", State: "wrong", Problem: "a script needs a purpose"},
		{Name: "chart", Purpose: "draws the price chart", Runs: "boxed", Consent: "necessary", Digest: "sha256-chart",
			From: "https://cdn.example/chart.js", Vendor: "the vendor's copy is different, since 14 Dec 2026 09:00",
			State: "not approved", Code: "draw()"},
		{Name: "tags", Purpose: "the marketing tags", Runs: "page", On: []string{"*"}, Consent: "marketing", Digest: "sha256-tags",
			Loads: []string{"https://tags.example"}, Two: true, State: "not approved", Code: "load()"},
	}}
	var drafts []bool
	var approved [][3]string
	var revoked, fetched []string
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
		Fetch: func(name string, _ Actor) (bool, error) {
			fetched = append(fetched, name)
			if name != "chart" {
				return false, errors.New(name + " says no vendor it is a copy of")
			}
			return len(fetched) == 1, nil
		},
	}

	page := get(t, srv, "/scripts", token).Body.String()
	whole(t, page)
	for _, want := range []string{"works out repayments", "https://rates.example", "in a frame of its own",
		"on the page, on <code>pricing</code>", "dana and sam", "statistics: it runs only for visitors who agree",
		`&lt;/pre&gt;&lt;b&gt;not markup&lt;/b&gt;`, `name="digest" value="sha256-calc"`, "a script needs a purpose",
		"Take the approval back", "The site's scripts are on.",
		"<code>https://cdn.example/chart.js</code>. the vendor&#39;s copy is different, since 14 Dec 2026 09:00",
		"<code>https://tags.example</code> <span class=\"tag tag-warn\">not pinned</span>",
		`<span class="tag tag-warn">drafted by a model</span> Read every line before approving it`,
		`<span class="tag tag-bad">cannot</span> cannot use document.cookie: a box is at an opaque origin <span class="hint">(line 3)</span>`,
		`<span class="tag tag-warn">look</span> writes text as markup (innerHTML =) <span class="hint">(line 1, and 4)</span>`,
		`sends data to https://rates.example (connects) <span class="hint">(its declaration)</span>`,
		"The lint saw nothing to point at"} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen lacks %s", want)
		}
	}
	if strings.Count(page, "drafted by a model") != 1 {
		t.Error("a script nobody said a model drafted is marked as one")
	}
	if strings.Contains(page, `<b>not markup</b>`) {
		t.Error("a script's code was drawn as markup")
	}
	if strings.Count(page, `value="approve"`) != 3 {
		t.Error("approval is offered for a script that runs, or one that is wrong")
	}
	if strings.Count(page, `value="fetch"`) != 1 || strings.Count(page, "Approve, and ask a second administrator") != 1 {
		t.Error("the vendor's copy is offered for other than the copy, or the loader is approved by one")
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
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"fetch"}, "name": {"chart"}}); !strings.Contains(loc, "is+in+the+draft") {
		t.Errorf("taking the vendor's copy went to %q", loc)
	}
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"fetch"}, "name": {"chart"}}); !strings.Contains(loc, "already") {
		t.Errorf("taking the vendor's copy again went to %q", loc)
	}
	if _, loc := postFormLoc(t, srv, token, "/scripts/change", url.Values{"op": {"fetch"}, "name": {"calc"}}); !strings.Contains(loc, "e=") {
		t.Errorf("taking a vendor's copy of a script that is none went to %q", loc)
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
	// An author edits the draft, and taking a vendor's copy into it is an
	// edit: what it brings runs nowhere until an administrator approves it.
	if _, loc := postFormLoc(t, srv, rae, "/scripts/change", url.Values{"op": {"fetch"}, "name": {"chart"}}); !strings.Contains(loc, "m=") ||
		fetched[len(fetched)-1] != "chart" {
		t.Errorf("an author taking the vendor's copy went to %q", loc)
	}

	srv.Scripts = nil
	if page := get(t, srv, "/scripts", token).Body.String(); !strings.Contains(page, "started without the site") {
		t.Error("a build without scripts does not say so")
	}
}
