// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/waiting"
)

// decideSigned stands for the command line's approvals in these tests: it
// takes a passkey's assertion over the decision's hash, and refuses any
// other, as approval.Approvals.Decide does after checking the signature,
// which the server has already checked (passkeyProof).
func decideSigned(d approval.Decision, _ approval.Person, proof approval.Proof, _ Actor) (*approval.Decided, error) {
	if proof.Passkey == nil {
		return nil, errors.New("no passkey signed it")
	}
	if _, of, err := approval.ChallengeFor(proof.Passkey.Challenge); err != nil || of != d.Digest() {
		return nil, fmt.Errorf("%w (%w): the passkey signed %s, not %s", approval.ErrRefused, approval.ErrOtherSurface, of, d.Digest())
	}
	return &approval.Decided{Surface: d.Digest(), Evidence: register.Digest("sha256:" + strings.Repeat("e", 64)), Method: "passkey"}, nil
}

// signedAny is an approval over whatever a request is, for a test that
// approves on the store itself and is not about the hash.
func signedAny() dual.Bound {
	d := register.Digest("sha256:" + strings.Repeat("e", 64))
	return dual.Bound{Surface: d, Evidence: d, Shows: func(dual.Request) (register.Digest, error) { return d, nil }}
}

// heldSigned stands for approval.Holds: a request approved here carries
// the hash it was approved over.
func heldSigned(r dual.Request) error {
	if r.Surface == "" || r.Evidence == "" {
		return errors.New("nothing was approved: an approval is a signature over the hash of what was shown")
	}
	return nil
}

// approveOnPeople is the person holding token approving request id on
// People with a passkey, as the page's script does: a challenge over the
// request's hash, signed. The challenge's answer comes back when it was
// refused.
func approveOnPeople(t *testing.T, srv *Server, token, id string) *httptest.ResponseRecorder {
	t.Helper()
	if srv.Passkeys == nil {
		srv.Passkeys = &Passkeys{}
	}
	key := newFake(t, "people-"+strconv.Itoa(len(srv.Passkeys.Credentials)))
	key.register(t, srv, token)
	w := postJSON(t, srv, "/people/pending/challenge?id="+url.QueryEscape(id), token, nil)
	if w.Code != http.StatusOK {
		return w
	}
	challenge, _ := decodeBody(t, w)["challenge"].(string)
	return postJSON(t, srv, "/people/pending/approve?id="+url.QueryEscape(id), token, key.assert(t, challenge))
}

// On the People screen, making somebody an administrator waits for a
// second administrator, who sees it there and approves it; whoever asked
// may only withdraw it.
func TestMakingAnAdministratorOnTheScreenTakesTwo(t *testing.T) {
	srv, editor := setup(t)
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	lee, _, err := srv.Tokens.IssueSession("lee", "lee", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	w := postForm(t, srv, "/people/grant", editor, url.Values{"principal": {"pat"}, "role": {"admin"}, "resource": {"/"}}.Encode())
	if loc, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(loc, "waits for a second administrator") {
		t.Fatalf("granting: %d %s", w.Code, loc)
	}
	if srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("pat became an administrator on one administrator's word")
	}
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 {
		t.Fatalf("pending: %+v", pend)
	}
	mine := get(t, srv, "/people", editor).Body.String()
	if !strings.Contains(mine, "Waiting for a second administrator") || strings.Contains(mine, `value="approve"`) ||
		!strings.Contains(mine, `value="withdraw"`) {
		t.Error("the asker is offered the wrong buttons")
	}
	if !strings.Contains(get(t, srv, "/people", lee).Body.String(), `value="approve"`) {
		t.Fatal("another administrator is not offered to approve")
	}
	approveOnPeople(t, srv, editor, pend[0].ID)
	if srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("the asker approved their own request")
	}
	approveOnPeople(t, srv, lee, pend[0].ID)
	if !srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("approved, and pat is not an administrator")
	}
}

// A weaker setting from the Settings screen waits too, and is made when
// approved; the only administrator makes theirs at once.
func TestAWeakerSettingOnTheScreenTakesTwo(t *testing.T) {
	srv, editor := setup(t)
	// Read and written as bytes, as the file is: a change the handler
	// makes and does not save is not seen by the next read.
	saved := []byte("{}")
	srv.Settings = &Settings{
		Load: func() (*config.Config, error) { return config.Parse(saved) },
		Save: func(c *config.Config) error { b, err := c.Bytes(); saved = b; return err }}
	weaken := url.Values{"key": {"publish.require_a11y"}, "value": {"false"}, "reason": {"a migration"}}.Encode()
	if w := postForm(t, srv, "/settings/save", editor, weaken); w.Code != http.StatusSeeOther {
		t.Fatalf("alone: %d", w.Code)
	}
	cfg, _ := srv.Settings.Load()
	if cfg.Bool("publish.require_a11y") {
		t.Fatal("the only administrator could not weaken a setting")
	}
	saved = []byte("{}")
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	postForm(t, srv, "/settings/save", editor, weaken)
	if cfg, _ := srv.Settings.Load(); !cfg.Bool("publish.require_a11y") {
		t.Fatal("a weaker setting took effect on one administrator's word")
	}
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 || pend[0].Kind != dual.Setting {
		t.Fatalf("pending: %+v", pend)
	}
	lee, _, _ := srv.Tokens.IssueSession("lee", "lee", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	approveOnPeople(t, srv, lee, pend[0].ID)
	if cfg, _ := srv.Settings.Load(); cfg.Bool("publish.require_a11y") {
		t.Fatal("approved, and the setting did not change")
	}
}

// On People, the administrator left after removing the other does not
// approve alone for a day, and is told why and until when; a second
// administrator ends the wait.
//
// One administrator may remove another, and the only administrator
// approves alone. Together they were one administrator approving anything
// alone: the editor asked for pat to be made an administrator, removed lee,
// who would have decided it, and approved it as the only one left.
func TestRemovingTheOtherAdministratorOnTheScreenDoesNotLetTheOneLeftApproveAlone(t *testing.T) {
	srv, editor := setup(t)
	var refused []map[string]string
	srv.Audit = func(action, _ string, detail map[string]string) {
		if action == "dual.alone-refused" {
			refused = append(refused, detail)
		}
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	postForm(t, srv, "/people/grant", editor, url.Values{"principal": {"pat"}, "role": {"admin"}, "resource": {"/"}}.Encode())
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 {
		t.Fatalf("pending: %+v", pend)
	}
	postForm(t, srv, "/people/revoke", editor, url.Values{"principal": {"lee"}, "role": {"admin"}, "resource": {"/"}}.Encode())
	if srv.Policy.Evaluate("lee", auth.ActGrant, "/").Allowed {
		t.Fatal("control: lee was not removed")
	}

	w := approveOnPeople(t, srv, editor, pend[0].ID)
	if srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("the editor removed the other administrator and approved their own request alone")
	}
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "until") {
		t.Errorf("the refusal does not say why and until when: %d %s", w.Code, w.Body.String())
	}
	if len(refused) == 0 || refused[0]["subject"] != "lee" || refused[0]["until"] == "" {
		t.Errorf("the refusal was not recorded with the removal it follows: %v", refused)
	}
	if strings.Contains(get(t, srv, "/people", editor).Body.String(), `value="approve"`) {
		t.Error("the only administrator is still offered to approve their own request")
	}
	// A change they ask for now waits as well.
	postForm(t, srv, "/people/grant", editor, url.Values{"principal": {"kim"}, "role": {"admin"}, "resource": {"/"}}.Encode())
	if srv.Policy.Evaluate("kim", auth.ActGrant, "/").Allowed {
		t.Fatal("an administrator was made alone a moment after the other was removed")
	}

	// sam is made an administrator as the identity provider makes one, by
	// a group already mapped, and approves.
	if err := srv.changePolicy(func(p *auth.Policy) error {
		return p.Grant(auth.Binding{Principal: "sam", Role: auth.RoleAdmin, Resource: "/"})
	}); err != nil {
		t.Fatal(err)
	}
	if rm, err := srv.Dual.Store.Settling(time.Now()); err != nil || rm != nil {
		t.Fatalf("two administrators again, and the wait goes on: %+v %v", rm, err)
	}
	sam, _, _ := srv.Tokens.IssueSession("sam", "sam", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	approveOnPeople(t, srv, sam, pend[0].ID)
	if !srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("a second administrator could not approve")
	}
}

// How many approvals publishing needs, set on the Settings screen, is
// decided as `quilzo config set review.required_approvals` and `quilzo
// review require` decide it: an administrator's, more at once, fewer when
// a second administrator agrees, and not alone for a day after the other
// administrator was removed. An author may not change it at all.
//
// `review require` asked an author's edit-draft and no second
// administrator, so an author set the count to zero; this is the screen
// held to the same rule.
func TestTheApprovalCountOnTheSettingsScreenIsDecidedAsOnTheCommandLine(t *testing.T) {
	srv, editor := setup(t)
	saved := []byte("{}")
	srv.Settings = &Settings{
		Load: func() (*config.Config, error) { return config.Parse(saved) },
		Save: func(c *config.Config) error { b, err := c.Bytes(); saved = b; return err }}
	count := func() int {
		cfg, err := srv.Settings.Load()
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Int("review.required_approvals")
	}
	set := func(token, value string) *httptest.ResponseRecorder {
		return postForm(t, srv, "/settings/save", token,
			url.Values{"key": {"review.required_approvals"}, "value": {value}}.Encode())
	}
	for _, b := range []auth.Binding{{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"},
		{Principal: "carol", Role: auth.RoleAuthor, Resource: "/"}} {
		if err := srv.Policy.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	lee, _, _ := srv.Tokens.IssueSession("lee", "lee", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	carol, _, _ := srv.Tokens.IssueSession("carol", "carol", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)

	if set(editor, "2"); count() != 2 {
		t.Fatal("raising the count waited")
	}
	if w := set(carol, "0"); w.Code != http.StatusForbidden || count() != 2 {
		t.Fatalf("an author changed the count: %d, now %d", w.Code, count())
	}
	for _, value := range []string{"1", "0"} {
		w := set(editor, value)
		if loc, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(loc, "waits for a second administrator") {
			t.Errorf("lowering to %s: %s", value, loc)
		}
		if count() != 2 {
			t.Fatalf("lowered to %s on one administrator's word", value)
		}
		pend, _ := srv.Dual.Store.Pending(time.Now())
		if len(pend) != 1 || pend[0].Kind != dual.Setting {
			t.Fatalf("pending: %+v", pend)
		}
		postForm(t, srv, "/people/pending", lee, url.Values{"id": {pend[0].ID}, "do": {"decline"}}.Encode())
	}
	if set(editor, "3"); count() != 3 {
		t.Fatal("raising the count waited with two administrators")
	}

	// The administrator left after removing the other does not lower it
	// alone for a day.
	postForm(t, srv, "/people/revoke", editor, url.Values{"principal": {"lee"}, "role": {"admin"}, "resource": {"/"}}.Encode())
	w := set(editor, "0")
	if count() != 3 {
		t.Fatal("the count was lowered alone a moment after the other administrator was removed")
	}
	if loc, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(loc, "until") {
		t.Errorf("the refusal does not say why and until when: %s", loc)
	}
}

// People says whom a request to change whose approval counts would count
// approvals from. It showed "to somebody the list in force does not name"
// and no more, so the second administrator approved somebody's approval
// counting without being told whose.
func TestPeopleSaysWhoseApprovalARequestWouldCount(t *testing.T) {
	srv, editor := setup(t)
	if _, err := srv.Dual.Store.Propose(dual.Approval,
		"review require 1, from the 2 named: whose approval counts, to somebody the list in force does not name",
		dual.ApprovalChange{Required: 1, Approvers: []string{"lee", "sam"}}, "", "lee", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if page := get(t, srv, "/people", editor).Body.String(); !strings.Contains(page, "lee, sam") {
		t.Error("People does not say whose approval the request would count")
	}
}

// A request waiting for a second administrator is approved on People with
// the approver's passkey over the hash of exactly that change, shown beside
// the button; with the page's script off the console's way is given, with
// the hash; a request edited after the challenge is refused, and nothing
// changes; and Approvals links it to where it is decided.
//
// Approving was a button naming the request's ID, and the change made was
// whatever the request held when the click arrived.
func TestARequestIsApprovedOnPeopleOverItsHash(t *testing.T) {
	srv, editor := setup(t)
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	lee, _, err := srv.Tokens.IssueSession("lee", "lee", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	postForm(t, srv, "/people/grant", editor, url.Values{"principal": {"pat"}, "role": {"admin"}, "resource": {"/"}}.Encode())
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 {
		t.Fatalf("pending: %+v", pend)
	}
	r := pend[0]
	d, err := waiting.DualDecision(r)
	if err != nil {
		t.Fatal(err)
	}
	hash := string(d.Digest())

	page := get(t, srv, "/people", lee)
	body := page.Body.String()
	for _, want := range []string{`id="pending-` + r.ID + `"`, `title="` + hash + `"`, "Approve with my passkey",
		`data-challenge="/people/pending/challenge?id=` + r.ID + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("People lacks %q", want)
		}
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'nonce-") {
		t.Errorf("People's policy does not let the ceremony run: %s", csp)
	}
	if ap := get(t, srv, "/approvals", lee).Body.String(); !strings.Contains(ap, `href="/people#pending-`+r.ID+`"`) {
		t.Error("Approvals does not link the request to where it is decided")
	}

	off := postForm(t, srv, "/people/pending", lee, url.Values{"id": {r.ID}, "do": {"approve"}}.Encode())
	if off.Code != http.StatusUnprocessableEntity || !strings.Contains(off.Body.String(), "quilzo pending approve "+r.ID+" --surface "+hash) {
		t.Fatalf("approving with the script off answered %d\n%s", off.Code, firstLines(off.Body.String(), 20))
	}
	if srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("approving with the script off made the change")
	}

	// Signed, and then the request is edited before the approval arrives:
	// the passkey signed what was shown, and that is not what would be made.
	srv.Passkeys = &Passkeys{}
	key := newFake(t, "lee-key")
	key.register(t, srv, lee)
	start := decodeBody(t, postJSON(t, srv, "/people/pending/challenge?id="+r.ID, lee, nil))
	challenge, _ := start["challenge"].(string)
	if purpose, of, err := approval.ChallengeFor(challenge); err != nil || purpose != approval.ForDecision || string(of) != hash {
		t.Fatalf("the challenge is not over the request's hash: %v %v %v", purpose, of, err)
	}
	raw, err := os.ReadFile(srv.Dual.Store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srv.Dual.Store.Path, []byte(strings.Replace(string(raw), `"pat"`, `"kim"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := postJSON(t, srv, "/people/pending/approve?id="+r.ID, lee, key.assert(t, challenge)); w.Code != http.StatusForbidden {
		t.Fatalf("an approval of what the request was answered %d: %s", w.Code, w.Body.String())
	}
	if srv.Policy.Evaluate("kim", auth.ActGrant, "/").Allowed || srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatal("a request edited after it was shown was made")
	}
	if err := os.WriteFile(srv.Dual.Store.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	start = decodeBody(t, postJSON(t, srv, "/people/pending/challenge?id="+r.ID, lee, nil))
	challenge, _ = start["challenge"].(string)
	w := postJSON(t, srv, "/people/pending/approve?id="+r.ID, lee, key.assert(t, challenge))
	if w.Code != http.StatusOK {
		t.Fatalf("approving answered %d: %s", w.Code, w.Body.String())
	}
	done := decodeBody(t, w)
	if done["surface"] != hash || !srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed {
		t.Fatalf("approved, answered %v, and pat is an administrator: %v", done, srv.Policy.Evaluate("pat", auth.ActGrant, "/").Allowed)
	}
	if next, _ := done["next"].(string); !strings.HasPrefix(next, "/people?") {
		t.Errorf("after approving, the page goes to %q", next)
	}
	if got, _ := srv.Dual.Store.Get(r.ID); string(got.Surface) != hash || got.Evidence == "" {
		t.Errorf("the request does not keep what was approved: %+v", got)
	}
}
