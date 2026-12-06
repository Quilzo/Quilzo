// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/waiting"
)

// defaultStorePolicy is the approval policy of a store nobody configured:
// no count of approvals, and a person approves what a model wrote, always
// (cmd/quilzo loadApprovalPolicy).
func defaultStorePolicy() (collab.Policy, error) {
	return collab.Policy{RequireHumanForAI: true}, nil
}

// draftWrittenBy commits a draft with this message and returns it.
func draftWrittenBy(t *testing.T, srv *Server, message string) string {
	t.Helper()
	pages := map[string]any{
		"index": map[string]any{"title": "Rewritten", "body": "A model's homepage."},
		"about": map[string]any{"title": "About", "body": "Who we are."},
	}
	if _, err := site.SaveDraft(srv.Store, pages, message, "writer"); err != nil {
		t.Fatal(err)
	}
	return srv.Store.GetRef(site.RefDraft)
}

// A model's draft in a store with no approval count set does not go live
// from Review → Publish until a person approves it.
//
// The command line and the machine interface refused it: a person approves
// what a model wrote, whatever the count, and nothing turns that off. The
// browser asked about approvals only when the count was above zero, which
// on a store nobody configured it never is, so Publish put an agent's
// draft live with nobody having read it — on the surface the rule matters
// most on, since that is where people publish.
func TestTheBrowserRefusesToPublishAModelsDraftNobodyApproved(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		srv, token := setup(t)
		draft := draftWrittenBy(t, srv, collab.AgentPrefix+"rewrote the homepage")
		// The proposal the command line would make for these bytes, or
		// none at all, as a store that never offered the draft has.
		prop := &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "ai",
			CreatedAt: time.Now().Unix(), Message: collab.AgentPrefix + "rewrote the homepage"}
		srv.Approvals = &Approvals{
			Policy: defaultStorePolicy,
			Current: func() (*collab.Proposal, error) {
				if !recorded {
					return nil, nil
				}
				return prop, nil
			},
			Save:   func(p *collab.Proposal) error { prop = p; return nil },
			KindOf: func(string) string { return "human" },
		}

		w := postForm(t, srv, "/publish", token, "reason=go")
		if live := srv.Store.GetRef(site.RefLive); live != "" {
			t.Fatalf("a model's draft went live from the browser with no person's approval "+
				"(proposal recorded: %v)", recorded)
		}
		if body := w.Body.String(); !strings.Contains(body, "person") {
			t.Errorf("the refusal does not say a person's approval is what is needed "+
				"(proposal recorded: %v):\n%s", recorded, body)
		}
		page := get(t, srv, "/review", token).Body.String()
		if !strings.Contains(page, "A model wrote this change") && recorded {
			t.Error("the review screen does not say a model wrote the change it refused")
		}
		if !strings.Contains(page, `action="/review/propose"`) && !recorded {
			t.Error("the review screen does not offer the model's draft for review")
		}

		if !recorded {
			continue
		}

		// A person approving it is the way through.
		if w := approveReviewOnScreen(t, srv, token, "read it"); w.Code >= 400 {
			t.Fatalf("approving answered %d", w.Code)
		}
		if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code != http.StatusOK {
			t.Fatalf("a model's draft a person approved was refused (%d):\n%s", w.Code, w.Body)
		}
		if live := srv.Store.GetRef(site.RefLive); live != draft {
			t.Fatalf("live is %q, not the approved draft %q", live, draft)
		}
	}
}

// A person's own draft in that store still publishes with nobody else
// asked, and the review screen does not ask for an approval it does not
// need: the rule is about what a model wrote, and one person running their
// own site must not find they can no longer publish their own words.
func TestAPersonsDraftStillPublishesWithNoApprovalCountSet(t *testing.T) {
	srv, token := setup(t)
	draft := draftWrittenBy(t, srv, "fixed a typo")
	srv.Approvals = &Approvals{
		Policy: defaultStorePolicy,
		Current: func() (*collab.Proposal, error) {
			return &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "human"}, nil
		},
		Save:   func(*collab.Proposal) error { return nil },
		KindOf: func(string) string { return "human" },
	}
	if page := get(t, srv, "/review", token).Body.String(); strings.Contains(page, "<h2>Approval</h2>") {
		t.Error("the review screen asks for an approval a person's own draft does not need")
	}
	if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code != http.StatusOK {
		t.Fatalf("a person's draft was refused (%d):\n%s", w.Code, w.Body)
	}
	if live := srv.Store.GetRef(site.RefLive); live != draft {
		t.Fatalf("live is %q, not the draft %q", live, draft)
	}
}

// An approval policy the server cannot read refuses the publish and says
// so on the review screen, rather than reading as "nothing is required".
func TestTheReviewScreenSaysTheApprovalPolicyCouldNotBeRead(t *testing.T) {
	srv, token := setup(t)
	srv.Approvals = &Approvals{
		Policy: func() (collab.Policy, error) {
			return collab.Policy{}, errors.New("approval.json: unexpected end of JSON input")
		},
		Current: func() (*collab.Proposal, error) { return nil, nil },
		Save:    func(*collab.Proposal) error { return nil },
	}
	w := postForm(t, srv, "/publish", token, "reason=go")
	if live := srv.Store.GetRef(site.RefLive); live != "" {
		t.Fatal("the browser published with an approval policy it could not read")
	}
	if !strings.Contains(w.Body.String(), "approval policy could not be read") {
		t.Errorf("the refusal does not say why:\n%s", w.Body)
	}
	if page := get(t, srv, "/review", token).Body.String(); !strings.Contains(page, "approval policy could not be read") {
		t.Error("the review screen does not say the approval policy could not be read")
	}
}

// A model's change in the draft does not go live from Review → Publish
// because a person committed something after it, and offering that draft
// for review offers it as a model's.
//
// The browser asked only the draft's newest commit who wrote it. An agent
// rewrote the homepage, a person then fixed a typo on About, and the
// newest commit was the person's: no approval was asked for with no count
// set, a proposal for the draft was made as the person's, and Publish put
// the agent's homepage live with nobody having read it.
func TestTheBrowserRefusesAModelsChangeUnderAPersonsLaterCommit(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		srv, token := setup(t)
		agents := draftWrittenBy(t, srv, collab.AgentPrefix+"rewrote the homepage")
		pages, err := site.PagesAt(srv.Store, site.RefDraft)
		if err != nil {
			t.Fatal(err)
		}
		pages["about"] = map[string]any{"title": "About", "body": "Who we are, spelt right."}
		if _, err := site.SaveDraft(srv.Store, pages, "fixed a typo", "writer"); err != nil {
			t.Fatal(err)
		}
		draft := srv.Store.GetRef(site.RefDraft)
		// A proposal recorded as the person's, as one made by reading the
		// newest commit was, or none at all.
		prop := &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "human",
			CreatedAt: time.Now().Unix(), Message: "fixed a typo"}
		srv.Approvals = &Approvals{
			Policy: defaultStorePolicy,
			Current: func() (*collab.Proposal, error) {
				if !recorded {
					return nil, nil
				}
				return prop, nil
			},
			Save:   func(p *collab.Proposal) error { prop = p; return nil },
			KindOf: func(string) string { return "human" },
		}

		w := postForm(t, srv, "/publish", token, "reason=go")
		if live := srv.Store.GetRef(site.RefLive); live != "" {
			t.Fatalf("a model's change went live from the browser because a person committed "+
				"after it (proposal recorded: %v)", recorded)
		}
		if body := w.Body.String(); !strings.Contains(body, "person") {
			t.Errorf("the refusal does not say a person's approval is what is needed "+
				"(proposal recorded: %v):\n%s", recorded, body)
		}
		page := get(t, srv, "/review", token).Body.String()
		if !strings.Contains(page, "A model wrote this change") && recorded {
			t.Error("the review screen does not say a model wrote some of what it refused")
		}
		if recorded && !strings.Contains(page, agents[:12]) {
			t.Errorf("the review screen does not name the model's change %s", agents[:12])
		}

		if !recorded {
			// Offered for review from this screen, it is offered as a
			// model's, whoever presses the button.
			if w := postForm(t, srv, "/review/propose", token, "message=please+read"); w.Code >= 400 {
				t.Fatalf("proposing answered %d", w.Code)
			}
			if prop.AuthorKind != "ai" {
				t.Fatalf("a draft holding a model's change was proposed as %q", prop.AuthorKind)
			}
			continue
		}

		// A person approving it is the way through.
		if w := approveReviewOnScreen(t, srv, token, "read it"); w.Code >= 400 {
			t.Fatalf("approving answered %d", w.Code)
		}
		if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code != http.StatusOK {
			t.Fatalf("a draft a person approved was refused (%d):\n%s", w.Code, w.Body)
		}
		if live := srv.Store.GetRef(site.RefLive); live != draft {
			t.Fatalf("live is %q, not the approved draft %q", live, draft)
		}

		// A person's change after that, with no model's change since what
		// is live, publishes with nobody else asked.
		pages["about"] = map[string]any{"title": "About", "body": "Who we are, spelt right twice."}
		if _, err := site.SaveDraft(srv.Store, pages, "fixed another typo", "writer"); err != nil {
			t.Fatal(err)
		}
		mine := srv.Store.GetRef(site.RefDraft)
		srv.Approvals.Current = func() (*collab.Proposal, error) {
			return &collab.Proposal{Content: mine, Author: "writer", AuthorKind: "human"}, nil
		}
		if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code != http.StatusOK {
			t.Fatalf("a person's change after an approved one was refused (%d):\n%s", w.Code, w.Body)
		}
		if live := srv.Store.GetRef(site.RefLive); live != mine {
			t.Fatalf("live is %q, not the person's draft %q", live, mine)
		}
	}
}

// Re-offering a draft for review after a model wrote some of it offers it
// as a model's, though the proposal it moves on from was a person's.
//
// Rebase moved the proposal to the new draft and kept its kind, so a
// person's proposal, re-offered once an agent had changed the draft under
// a later typo fix of theirs, still said "human": the webhook told nobody
// a model's work was waiting, and the person whose agent run wrote it was
// not held to the rule for approving that.
func TestReofferingADraftAModelWroteSomeOfOffersItAsAModels(t *testing.T) {
	srv, token := setup(t)
	before := srv.Store.GetRef(site.RefDraft)
	draftWrittenBy(t, srv, collab.AgentPrefix+"rewrote the homepage")
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["about"] = map[string]any{"title": "About", "body": "Who we are, spelt right."}
	if _, err := site.SaveDraft(srv.Store, pages, "fixed a typo", "writer"); err != nil {
		t.Fatal(err)
	}
	prop := &collab.Proposal{Content: before, Author: "writer", AuthorKind: "human",
		CreatedAt: time.Now().Unix(), Message: "the first draft"}
	srv.Approvals = &Approvals{
		Policy:  defaultStorePolicy,
		Current: func() (*collab.Proposal, error) { return prop, nil },
		Save:    func(p *collab.Proposal) error { prop = p; return nil },
		KindOf:  func(string) string { return "human" },
	}
	if w := postForm(t, srv, "/review/propose", token, "message=please+read"); w.Code >= 400 {
		t.Fatalf("proposing answered %d", w.Code)
	}
	if prop.Content != srv.Store.GetRef(site.RefDraft) {
		t.Fatal("the proposal did not move to the draft")
	}
	if prop.AuthorKind != "ai" {
		t.Fatalf("a draft holding a model's change was re-offered as %q", prop.AuthorKind)
	}
}

// Offering somebody else's change for review leaves it theirs: whoever
// presses Propose is not who wrote it.
//
// Propose moved the proposal onto the draft under the name of whoever
// pressed it, and every rule about who may approve a change reads that
// name. So editor offered dana's change for review, and with one approval
// asked dana approved her own change as though editor had written it, and
// it went live with nobody else having read it. The command line names a
// proposal by who wrote its commits (cmd/quilzo proposalFor), and so does
// the stand-in here, which is what Current hands this screen.
func TestOfferingSomebodysChangeForReviewLeavesItTheirs(t *testing.T) {
	for _, offered := range []string{"as it is", "moved on from older bytes"} {
		t.Run(offered, func(t *testing.T) {
			srv, editor := setup(t)
			if err := srv.Policy.Grant(auth.Binding{Principal: "dana", Role: auth.RoleAdmin,
				Resource: "/"}); err != nil {
				t.Fatal(err)
			}
			dana, _, err := srv.Tokens.IssueSession("dana", "dana", auth.RoleAdmin, "/", time.Hour,
				auth.RoleAdmin, auth.MethodPasskey)
			if err != nil {
				t.Fatal(err)
			}
			before := srv.Store.GetRef(site.RefDraft)
			pages := map[string]any{"pricing": map[string]any{"title": "Prices", "body": "cheap"}}
			if _, err := site.SaveDraft(srv.Store, pages, "the prices", "dana"); err != nil {
				t.Fatal(err)
			}
			draft := srv.Store.GetRef(site.RefDraft)

			// What Current hands the screen: the proposal for the draft,
			// named by who wrote it, or, moved on from, one for older bytes.
			prop := &collab.Proposal{Content: draft, Author: "dana", AuthorKind: "human", CreatedAt: 1}
			if offered != "as it is" {
				prop = &collab.Proposal{Content: before, Author: "test", AuthorKind: "human", CreatedAt: 1}
			}
			srv.Approvals = &Approvals{
				Policy: func() (collab.Policy, error) {
					return collab.Policy{Required: 1, RequireHumanForAI: true}, nil
				},
				Current: func() (*collab.Proposal, error) { return prop, nil },
				Save:    func(p *collab.Proposal) error { prop = p; return nil },
				KindOf:  func(string) string { return "human" },
			}

			if w := postForm(t, srv, "/review/propose", editor, "message=please+read"); w.Code >= 400 {
				t.Fatalf("proposing answered %d", w.Code)
			}
			if prop.Content != draft {
				t.Fatal("the proposal did not move to the draft")
			}
			if prop.Author != "dana" {
				t.Errorf("offering dana's change for review made it %s's", prop.Author)
			}
			approveReviewOnScreen(t, srv, dana, "mine")
			pol, _ := srv.Approvals.Policy()
			if d := pol.Evaluate(*prop, srv.Approvals.KindOf, time.Now()); d.Allowed {
				t.Fatalf("dana approved her own change, offered for review by editor, and it would "+
					"publish: %s", d.Reason)
			}
			// Editor, who offered it and did not write it, is somebody else.
			approveReviewOnScreen(t, srv, editor, "read it")
			if d := pol.Evaluate(*prop, srv.Approvals.KindOf, time.Now()); !d.Allowed {
				t.Errorf("editor's approval of dana's change did not let it through: %s", d.Reason)
			}
		})
	}
}

// With approvers named, the review screen offers the approval to them and
// tells anybody else why it is not offered. It asked only who may publish,
// so it offered the approval to somebody the list leaves out, and theirs
// was recorded and counted for nothing.
func TestTheReviewScreenOffersTheApprovalToTheApproversNamed(t *testing.T) {
	srv, token := setup(t)
	draft := draftWrittenBy(t, srv, "opening hours")
	approvers := []string{"lee"}
	srv.Approvals = &Approvals{
		Policy: func() (collab.Policy, error) {
			return collab.Policy{Required: 1, Approvers: approvers, RequireHumanForAI: true}, nil
		},
		Current: func() (*collab.Proposal, error) {
			return &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "human"}, nil
		},
		Save:   func(*collab.Proposal) error { return nil },
		KindOf: func(string) string { return "human" },
	}
	page := get(t, srv, "/review", token).Body.String()
	if strings.Contains(page, "quilzo review approve --surface") {
		t.Error("the editor, whom the approvers do not name, is offered to approve")
	}
	if !strings.Contains(page, "approvals from lee") {
		t.Error("the screen does not say whose approval counts")
	}
	approvers = []string{"editor", "lee"}
	if page := get(t, srv, "/review", token).Body.String(); !strings.Contains(page, "quilzo review approve --surface") {
		t.Error("the editor, whom the approvers name, is not offered to approve")
	}
}

// An approval posted by somebody the approvers leave out is refused, as
// the screen does not offer it: the button being absent is presentation,
// and the post recorded an approval that counted for nothing.
func TestAnApprovalPostedBySomebodyTheApproversLeaveOutIsRefused(t *testing.T) {
	srv, token := setup(t)
	draft := draftWrittenBy(t, srv, "opening hours")
	saved := 0
	srv.Approvals = &Approvals{
		Policy: func() (collab.Policy, error) {
			return collab.Policy{Required: 1, Approvers: []string{"lee"}, RequireHumanForAI: true}, nil
		},
		Current: func() (*collab.Proposal, error) {
			return &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "human"}, nil
		},
		Save:   func(*collab.Proposal) error { saved++; return nil },
		KindOf: func(string) string { return "human" },
	}
	w := approveReviewOnScreen(t, srv, token, "read it")
	if saved != 0 || w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "lee") {
		t.Errorf("the editor, whom the approvers leave out, approved: saved %d, %d %s", saved, w.Code, w.Body.String())
	}
}

// Publishing from the browser takes the design with it, a change to the
// design alone included, and says so.
//
// The Design screen says a design change is served from the next publish,
// and with no page changed the publish moved nothing, said "0 changes are
// now live", and the site went on serving the old design.
func TestPublishingFromTheBrowserTakesTheDesign(t *testing.T) {
	srv, token := setup(t)
	if w := postForm(t, srv, "/publish", token, "reason=go"); w.Code != http.StatusOK {
		t.Fatalf("the first publish (%d):\n%s", w.Code, w.Body)
	}
	marked := 0
	srv.DesignSet = &Design{Published: func(string) (bool, func(), error) { marked++; return true, func() {}, nil }}
	w := postForm(t, srv, "/publish", token, "reason=go")
	if w.Code != http.StatusOK || marked != 1 {
		t.Fatalf("publishing a changed design (%d, recorded %d times):\n%s", w.Code, marked, w.Body)
	}
	if body := w.Body.String(); !strings.Contains(body, "The design is live now") {
		t.Errorf("a publish of the design alone said:\n%s", body)
	}
}

// A person's approval in the browser of a page a model wrote is the review
// its mark says happened, as on the command line. The publish gate asked
// for a person to approve it, Review recorded the approval, and the page
// was served with ai-human-reviewed false.
func TestApprovingAModelsPageInTheBrowserMarksItReviewed(t *testing.T) {
	srv, token := setup(t)
	draft := draftWrittenBy(t, srv, collab.AgentPrefix+"rewrote the homepage")
	ids, err := site.PageIDsAt(srv.Store, draft)
	if err != nil {
		t.Fatal(err)
	}
	idx := provenance.NewIndex()
	if err := idx.Set("index", provenance.Record{ContentHash: ids["index"],
		SourceType: provenance.TrainedAlgorithmicMedia, Author: "writer"}); err != nil {
		t.Fatal(err)
	}
	srv.LoadProvenance = func() (*provenance.Index, error) { return idx, nil }
	srv.ChangeProvenance = func(change func(*provenance.Index) error) error { return change(idx) }
	prop := &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "ai",
		CreatedAt: time.Now().Unix(), Message: collab.AgentPrefix + "rewrote the homepage"}
	srv.Approvals = &Approvals{
		Policy:  defaultStorePolicy,
		Current: func() (*collab.Proposal, error) { return prop, nil },
		Save:    func(p *collab.Proposal) error { prop = p; return nil },
		KindOf:  func(string) string { return "human" },
	}
	if w := approveReviewOnScreen(t, srv, token, "read it"); w.Code >= 400 {
		t.Fatalf("approving answered %d", w.Code)
	}
	if rec, _ := idx.Get("index"); rec.ReviewedBy != "editor" {
		t.Errorf("approved by editor, the model's page is marked %+v", rec)
	}
}

// approveReviewOnScreen is the person holding token approving the change
// on Review with a passkey, as the page's script does: a challenge over
// the change's hash, signed, with the note beside it. The challenge's
// answer comes back when it was refused.
func approveReviewOnScreen(t *testing.T, srv *Server, token, note string) *httptest.ResponseRecorder {
	t.Helper()
	if srv.Approvals.Decide == nil {
		srv.Approvals.Decide = decideSigned
	}
	if srv.Passkeys == nil {
		srv.Passkeys = &Passkeys{}
	}
	key := newFake(t, "review-"+strconv.Itoa(len(srv.Passkeys.Credentials)))
	key.register(t, srv, token)
	w := postJSON(t, srv, "/review/approval/challenge", token, nil)
	if w.Code != http.StatusOK {
		return w
	}
	challenge, _ := decodeBody(t, w)["challenge"].(string)
	body := key.assert(t, challenge)
	body["note"] = note
	return postJSON(t, srv, "/review/approval/approve", token, body)
}

// On Review a person's passkey signs the hash of the change as it is
// proposed, and the approval saved carries that hash; a challenge taken
// for the change before it read otherwise approves nothing once it does.
// The screen recorded whatever note and name came with the post.
func TestAReviewIsApprovedOnTheScreenOverItsHash(t *testing.T) {
	srv, token := setup(t)
	draft := draftWrittenBy(t, srv, "opening hours")
	message := "opening hours"
	var saved []*collab.Proposal
	srv.Approvals = &Approvals{
		Policy: func() (collab.Policy, error) { return collab.Policy{Required: 1}, nil },
		Current: func() (*collab.Proposal, error) {
			return &collab.Proposal{Content: draft, Author: "writer", AuthorKind: "human", Message: message}, nil
		},
		Save:   func(p *collab.Proposal) error { saved = append(saved, p); return nil },
		KindOf: func(string) string { return "human" },
	}
	w := approveReviewOnScreen(t, srv, token, "read it")
	if w.Code != http.StatusOK || len(saved) != 1 {
		t.Fatalf("the approval on Review was not taken: %d %s", w.Code, w.Body.String())
	}
	d, err := waiting.ReviewDecision(collab.Proposal{Content: draft, Author: "writer", AuthorKind: "human", Message: message})
	if err != nil {
		t.Fatal(err)
	}
	if a := saved[0].Approvals; len(a) != 1 || a[0].Surface != string(d.Digest()) || !a[0].Holds || a[0].Note != "read it" {
		t.Fatalf("the approval saved is not over the change's hash: %+v", a)
	}

	saved = nil
	key := newFake(t, "moved")
	key.register(t, srv, token)
	c := postJSON(t, srv, "/review/approval/challenge", token, nil)
	if c.Code != http.StatusOK {
		t.Fatal(c.Body.String())
	}
	challenge, _ := decodeBody(t, c)["challenge"].(string)
	message = "opening hours, and the prices"
	if w := postJSON(t, srv, "/review/approval/approve", token, key.assert(t, challenge)); w.Code == http.StatusOK || len(saved) != 0 {
		t.Fatalf("a passkey that signed the change before it moved approved it after: %d %s", w.Code, w.Body.String())
	}
}
