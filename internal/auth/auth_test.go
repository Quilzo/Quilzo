// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Access control fails silently. A hole grants something nobody asked for and
// nothing reports it, so these lean on the negative cases: what must *not* be
// allowed, and what must *not* be issuable.

func TestLadderIncludesEverythingBelow(t *testing.T) {
	if !RoleAdmin.AtLeast(RoleReader) {
		t.Error("admin should include reader")
	}
	if RoleAuthor.AtLeast(RolePublisher) {
		t.Error("author must not include publisher — that is the boundary that matters")
	}
	if RoleNone.AtLeast(RoleReader) {
		t.Error("no binding must not imply read access")
	}
}

func TestGrantsInheritDownTheTree(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAuthor, Resource: "/blog"}))

	if d := p.Evaluate("sam", ActEditDraft, "/blog/2026/post"); !d.Allowed {
		t.Errorf("a grant on /blog should cover a page beneath it: %s", d.Reason)
	}
	if d := p.Evaluate("sam", ActEditDraft, "/legal"); d.Allowed {
		t.Error("a grant on /blog must not reach /legal")
	}
}

// Prefix matching is the obvious implementation and it is wrong: "/blog" would
// cover "/blog-drafts", granting access to a resource nobody named.
func TestSiblingPathsAreNotCovered(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAuthor, Resource: "/blog"}))
	if d := p.Evaluate("sam", ActEditDraft, "/blog-drafts/x"); d.Allowed {
		t.Error("/blog must not cover /blog-drafts")
	}
}

func TestPublishIsTheBoundary(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAuthor, Resource: "/"}))

	if d := p.Evaluate("sam", ActEditDraft, "/x"); !d.Allowed {
		t.Errorf("an author should write drafts: %s", d.Reason)
	}
	d := p.Evaluate("sam", ActPublish, "/x")
	if d.Allowed {
		t.Fatal("an author must not publish")
	}
	if !strings.Contains(d.Reason, "needs publisher") {
		t.Errorf("the refusal should name what is missing, got %q", d.Reason)
	}
}

// The GCP footgun this deliberately does not reproduce: inheritance there is
// additive and cannot be revoked from below, which forces the broad grant.
func TestDenyWinsAnywhereInTheTree(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RolePublisher, Resource: "/"}))
	must(t, p.Grant(Binding{Principal: "sam", Role: RolePublisher, Resource: "/legal", Deny: true}))

	if d := p.Evaluate("sam", ActPublish, "/blog/post"); !d.Allowed {
		t.Errorf("the site-wide grant should still work elsewhere: %s", d.Reason)
	}
	d := p.Evaluate("sam", ActPublish, "/legal/terms")
	if d.Allowed {
		t.Fatal("a deny on /legal must beat a grant on /")
	}
	if !strings.Contains(d.Reason, "denied") {
		t.Errorf("the reason should say it was denied, got %q", d.Reason)
	}
}

// Denying a rung must not leave the rungs above it open, or the deny closes
// nothing.
func TestDenyingALowRoleAlsoBlocksHigherOnes(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAdmin, Resource: "/"}))
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAuthor, Resource: "/secret", Deny: true}))

	if d := p.Evaluate("sam", ActPublish, "/secret/x"); d.Allowed {
		t.Error("denying author on /secret must also stop publishing there")
	}
}

// The case the first implementation got wrong, and that no test caught: a deny
// must be as narrow as it was written. Denying the ability to publish is not
// the same as denying the ability to look.
func TestDenyingAHighRoleLeavesLowerActionsAlone(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "dana", Role: RolePublisher, Resource: "/"}))
	must(t, p.Grant(Binding{Principal: "dana", Role: RolePublisher, Resource: "/legal", Deny: true}))

	if d := p.Evaluate("dana", ActPublish, "/legal/terms"); d.Allowed {
		t.Error("the deny should stop publishing")
	}
	if d := p.Evaluate("dana", ActView, "/legal/terms"); !d.Allowed {
		t.Errorf("denying publish must not remove read access: %s", d.Reason)
	}
	if d := p.Evaluate("dana", ActEditDraft, "/legal/terms"); !d.Allowed {
		t.Errorf("denying publish must not stop drafting: %s", d.Reason)
	}
}

func TestNoBindingMeansNoAccess(t *testing.T) {
	p := &Policy{}
	if d := p.Evaluate("stranger", ActView, "/"); d.Allowed {
		t.Error("default must be deny")
	}
}

func TestUnknownActionIsRefused(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAdmin, Resource: "/"}))
	d := p.Evaluate("sam", Action("delete-everything"), "/")
	if d.Allowed {
		t.Error("an unknown action must not be allowed, even for an admin")
	}
}

// The feature that makes this usable: an answer you can act on.
func TestDecisionExplainsItself(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleAuthor, Resource: "/blog"}))
	d := p.Evaluate("sam", ActEditDraft, "/blog/post")

	if d.Binding == nil {
		t.Fatal("the deciding binding should be returned")
	}
	if d.Binding.Resource != "/blog" {
		t.Errorf("wrong binding cited: %v", d.Binding)
	}
	if len(d.Trail) == 0 {
		t.Error("the trail should show what was considered")
	}
	if !strings.Contains(d.Reason, "/blog") {
		t.Errorf("the reason should name where the grant came from, got %q", d.Reason)
	}
}

func TestPathsNormalise(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "sam", Role: RoleReader, Resource: "blog/"}))
	if d := p.Evaluate("sam", ActView, "/blog"); !d.Allowed {
		t.Errorf("blog/ and /blog are the same place: %s", d.Reason)
	}
	if err := p.Grant(Binding{Principal: "sam", Role: RoleReader, Resource: "/blog"}); err == nil {
		t.Error("the same binding written differently should be refused as a duplicate")
	}
}

// -- tokens ------------------------------------------------------------------

func TestTokenIsShownOnceAndStoredHashed(t *testing.T) {
	ts := &TokenStore{}
	secret, tok, err := ts.Issue("ci", "sam", RoleAuthor, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, TokenPrefix) {
		t.Errorf("tokens need a prefix so scanners can spot a leak, got %q", secret)
	}
	if strings.Contains(tok.Hash, secret) || tok.Hash == secret {
		t.Fatal("the secret must not be recoverable from the stored record")
	}
	if len(secret) < 40 {
		t.Errorf("token looks too short to be 256 bits: %d chars", len(secret))
	}
}

func TestTokenCannotExceedItsIssuer(t *testing.T) {
	ts := &TokenStore{}
	_, _, err := ts.Issue("escalate", "sam", RoleAdmin, "/", time.Hour, RolePublisher)
	if err == nil {
		t.Fatal("a publisher must not mint an admin token")
	}
	if !strings.Contains(err.Error(), "does not create more") {
		t.Errorf("the refusal should explain why, got %q", err)
	}
}

func TestTokenMustExpire(t *testing.T) {
	ts := &TokenStore{}
	if _, _, err := ts.Issue("forever", "sam", RoleAuthor, "/", 0, RoleAdmin); err == nil {
		t.Fatal("a token with no expiry should be refused")
	}
}

func TestAuthenticateRejectsTheWrongToken(t *testing.T) {
	ts := &TokenStore{}
	secret, _, err := ts.Issue("ci", "sam", RoleAuthor, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	if _, err := ts.Authenticate(secret, now); err != nil {
		t.Fatalf("the real token should work: %v", err)
	}
	if _, err := ts.Authenticate(secret+"x", now); err == nil {
		t.Error("a modified token must not authenticate")
	}
	if _, err := ts.Authenticate("not-a-token", now); err == nil {
		t.Error("something without the prefix must not authenticate")
	}
}

func TestExpiredAndRevokedTokensStopWorking(t *testing.T) {
	ts := &TokenStore{}
	secret, tok, err := ts.Issue("short", "sam", RoleAuthor, "/", time.Minute, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}

	later := time.Now().Add(2 * time.Minute)
	if _, err := ts.Authenticate(secret, later); err == nil {
		t.Error("an expired token must not authenticate")
	} else if !strings.Contains(err.Error(), "expired") {
		t.Errorf("the error should say it expired, got %q", err)
	}

	fresh, tok2, _ := ts.Issue("live", "sam", RoleAuthor, "/", time.Hour, RoleAdmin)
	_, rerr := ts.Revoke(tok2.ID)
	must(t, rerr)
	if _, err := ts.Authenticate(fresh, time.Now()); err == nil {
		t.Error("a revoked token must not authenticate")
	}
	if _, err := ts.Revoke(tok.ID); err != nil {
		t.Errorf("revoking an expired token should still work: %v", err)
	}
	// One nobody issued is named as not there, for the command line's 4.
	if _, err := ts.Revoke("nope"); !errors.Is(err, ErrNoToken) || err.Error() != "no token nope" {
		t.Errorf("revoking a token nobody issued: %v", err)
	}
}

func TestLastUsedIsRecorded(t *testing.T) {
	ts := &TokenStore{}
	secret, _, _ := ts.Issue("ci", "sam", RoleAuthor, "/", time.Hour, RoleAdmin)
	if ts.Tokens[0].LastUsed != 0 {
		t.Fatal("a fresh token has not been used")
	}
	now := time.Now()
	if _, err := ts.Authenticate(secret, now); err != nil {
		t.Fatal(err)
	}
	if ts.Tokens[0].LastUsed != now.Unix() {
		t.Error("use should be recorded, so an unused credential can be found later")
	}
}

func TestStaleFindsForgottenTokens(t *testing.T) {
	ts := &TokenStore{}
	_, _, _ = ts.Issue("old", "sam", RoleAuthor, "/", 90*24*time.Hour, RoleAdmin)
	ts.Tokens[0].CreatedAt = time.Now().Add(-60 * 24 * time.Hour).Unix()

	stale := ts.Stale(time.Now(), 30*24*time.Hour)
	if len(stale) != 1 {
		t.Errorf("a token unused for 60 days should be reported stale, got %d", len(stale))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// -- exchange ----------------------------------------------------------------

// The point of a session: what you store and what you use stop being the same
// object, so exposure of the second is bounded by a clock.
func TestExchangeMintsAShortLivedSession(t *testing.T) {
	ts := &TokenStore{}
	parent, _, err := ts.Issue("ci", "alice", RolePublisher, "/", 720*time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	secret, sess, err := ts.Exchange(parent, RoleNone, "", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if secret == parent {
		t.Fatal("a session must be a different credential")
	}
	if !sess.IsSession() {
		t.Error("a session should know its parent")
	}
	if d := time.Unix(sess.ExpiresAt, 0).Sub(now); d > DefaultSessionTTL+time.Second {
		t.Errorf("session lives %s, expected about %s", d, DefaultSessionTTL)
	}
	if _, err := ts.Authenticate(secret, now); err != nil {
		t.Errorf("the session should authenticate: %v", err)
	}
}

// A session narrows or stays the same. Widening would be an escalation path
// wearing the clothes of a convenience.
func TestASessionCannotWiden(t *testing.T) {
	ts := &TokenStore{}
	parent, _, _ := ts.Issue("ci", "alice", RoleAuthor, "/blog", 720*time.Hour, RoleAdmin)
	now := time.Now()

	if _, _, err := ts.Exchange(parent, RolePublisher, "", 0, now); err == nil {
		t.Error("a session must not carry more than its parent")
	}
	if _, _, err := ts.Exchange(parent, RoleNone, "/", 0, now); err == nil {
		t.Error("a session must not reach outside its parent's scope")
	}
	// Narrowing is fine, and is the reason to exchange at all.
	if _, sess, err := ts.Exchange(parent, RoleReader, "/blog/post", 0, now); err != nil {
		t.Errorf("narrowing should be allowed: %v", err)
	} else if sess.Role != RoleReader || sess.Resource != "/blog/post" {
		t.Errorf("the narrowed session is wrong: %+v", sess)
	}
}

func TestSessionLifetimeIsCapped(t *testing.T) {
	ts := &TokenStore{}
	parent, _, _ := ts.Issue("ci", "alice", RolePublisher, "/", 720*time.Hour, RoleAdmin)
	now := time.Now()

	if _, _, err := ts.Exchange(parent, RoleNone, "", 30*24*time.Hour, now); err == nil {
		t.Error("a session lasting a month is not a session")
	}

	// And never past the parent, or it outlives the credential it came from.
	short, _, _ := ts.Issue("short", "alice", RolePublisher, "/", 5*time.Minute, RoleAdmin)
	_, sess, err := ts.Exchange(short, RoleNone, "", time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if time.Unix(sess.ExpiresAt, 0).After(now.Add(6 * time.Minute)) {
		t.Error("the session outlived its parent")
	}
}

func TestASessionCannotBeExchangedAgain(t *testing.T) {
	ts := &TokenStore{}
	parent, _, _ := ts.Issue("ci", "alice", RolePublisher, "/", 720*time.Hour, RoleAdmin)
	now := time.Now()
	sessSecret, _, _ := ts.Exchange(parent, RoleNone, "", 0, now)

	// Chaining would let a session re-mint itself just before expiry and so
	// outlive both its parent and any revocation of it.
	if _, _, err := ts.Exchange(sessSecret, RoleNone, "", 0, now); err == nil {
		t.Error("a session should not be exchangeable")
	}
}

// Revocation that leaves sessions running is not revocation.
func TestRevokingAParentKillsItsSessions(t *testing.T) {
	ts := &TokenStore{}
	parentSecret, parent, _ := ts.Issue("ci", "alice", RolePublisher, "/", 720*time.Hour, RoleAdmin)
	now := time.Now()

	a, _, _ := ts.Exchange(parentSecret, RoleNone, "", 0, now)
	b, _, _ := ts.Exchange(parentSecret, RoleNone, "", 0, now)

	for _, s := range []string{a, b} {
		if _, err := ts.Authenticate(s, now); err != nil {
			t.Fatalf("session should work before revocation: %v", err)
		}
	}

	n, err := ts.Revoke(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("expected 2 sessions revoked, got %d", n)
	}
	for _, s := range []string{a, b} {
		if _, err := ts.Authenticate(s, now); err == nil {
			t.Error("a session outlived the revocation of its parent")
		}
	}
}

// Anywhere is the question a list screen has to ask.
//
// Asking the other one — "may you do this on /" — is how a scoped grant became
// a way to lock somebody out: covers("/blog", "/") is false, so every
// page-shaped screen in the browser refused an author granted author on /blog
// the list of the pages they were granted.
func TestAnywhereIsTrueForAScopedGrantAndFalseWithoutOne(t *testing.T) {
	p := &Policy{}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.Grant(Binding{Principal: "bea", Role: RoleAuthor, Resource: "/blog"}))
	must(p.Grant(Binding{Principal: "cal", Role: RoleReader, Resource: "/blog"}))

	if p.Evaluate("bea", ActEditDraft, "/").Allowed {
		t.Fatal("the premise is wrong: a /blog author is allowed on /")
	}
	if !p.Anywhere("bea", ActEditDraft) {
		t.Error("an author scoped to /blog may edit nothing anywhere, which " +
			"shuts them out of every screen that lists pages")
	}
	if p.Anywhere("cal", ActEditDraft) {
		t.Error("a reader may edit somewhere")
	}
	if p.Anywhere("nobody", ActView) {
		t.Error("a principal with no binding may view somewhere")
	}
}

// A deny is honoured here too, because this asks Evaluate rather than
// re-deriving the rules.
func TestAnywhereHonoursADenyThatCoversTheGrant(t *testing.T) {
	p := &Policy{}
	if err := p.Grant(Binding{
		Principal: "bea", Role: RoleAuthor, Resource: "/blog"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Grant(Binding{Principal: "bea", Role: RoleAuthor,
		Resource: "/blog", Deny: true}); err != nil {
		t.Fatal(err)
	}
	if p.Anywhere("bea", ActEditDraft) {
		t.Error("a deny covering the only grant still answers yes, so a " +
			"screen opens for somebody the policy refuses everywhere")
	}
}

// The grant that remains outside a narrower deny still counts.
func TestAnywhereFindsTheGrantADenyDoesNotReach(t *testing.T) {
	p := &Policy{}
	for _, b := range []Binding{
		{Principal: "bea", Role: RoleAuthor, Resource: "/"},
		{Principal: "bea", Role: RoleAuthor, Resource: "/legal", Deny: true},
	} {
		if err := p.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	if !p.Anywhere("bea", ActEditDraft) {
		t.Error("a deny on /legal removed the site-wide grant everywhere else")
	}
}

// A session waiting to prove its person authenticates nowhere: the error
// says why, and only a caller that asks for it learns who it is.
func TestASteppedUpSessionIsRefusedEverywhere(t *testing.T) {
	ts := &TokenStore{}
	secret, tok, err := ts.IssueSession("s", "ada", RoleAdmin, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.RequireStepUp(tok.ID, "Sydney, moments after London"); err != nil {
		t.Fatal(err)
	}
	got, err := ts.Authenticate(secret, time.Now())
	if !errors.Is(err, ErrStepUp) || got == nil || got.Principal != "ada" {
		t.Fatalf("a stepped-up session authenticated: %v %v", got, err)
	}
	if err := ts.ClearStepUp(tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Authenticate(secret, time.Now()); err != nil {
		t.Errorf("once it proved its person it is still refused: %v", err)
	}
	// Only sessions can be stepped up; a token is not a sign-in.
	plain, _, _ := ts.Issue("ci", "bot", RoleAuthor, "/", time.Hour, RoleAdmin)
	for _, tk := range ts.Snapshot() {
		if tk.Principal == "bot" {
			if err := ts.RequireStepUp(tk.ID, "x"); err == nil {
				t.Error("a token that is not a session was stepped up")
			}
		}
	}
	_ = plain
}

func TestUnknownTellsAGuessFromALateCredential(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	secret, tok, err := ts.Issue("t", "dana", RoleAdmin, "", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts.Authenticate("qz_"+strings.Repeat("a", 52), now)
	if !Unknown(err) || err.Error() != "no such token" {
		t.Fatalf("a guess: %v", err)
	}
	if _, err = ts.Authenticate("hunter2", now); !Unknown(err) || err.Error() != "that is not a quilzo token (they start with qz_)" {
		t.Fatalf("not a token: %v", err)
	}
	if _, err = ts.Authenticate(secret, time.Now().Add(2*time.Hour)); err == nil || Unknown(err) {
		t.Fatalf("expired: %v", err)
	}
	ts.Revoke(tok.ID)
	if _, err = ts.Authenticate(secret, now); err == nil || Unknown(err) {
		t.Fatalf("revoked: %v", err)
	}
	if Unknown(nil) {
		t.Fatal("no error is unknown")
	}
}

func TestALockdownRefusesWhatWasMadeBeforeItEvenAsANewSession(t *testing.T) {
	ts := &TokenStore{}
	old, _, err := ts.Issue("laptop", "dana", RoleAdmin, "", 30*24*time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now().Add(time.Second).Unix()
	locked := func(c Credential) error {
		if !c.Vouched && c.Issued < began {
			return ErrLockedDown
		}
		return nil
	}
	// A session exchanged before the lockdown, from the old token.
	sessSecret, _, err := ts.Exchange(old, RoleNone, "", time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	passkey, _, err := ts.IssueSession("passkey:dana", "dana", RoleAdmin, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	ts.Admit = locked
	if _, err := ts.Authenticate(old, time.Now()); !errors.Is(err, ErrLockedDown) {
		t.Fatalf("the old token: %v", err)
	}
	if _, err := ts.Authenticate(sessSecret, time.Now()); !errors.Is(err, ErrLockedDown) {
		t.Fatalf("its session: %v", err)
	}
	// Exchanging it now cannot launder it into a session made after.
	if _, _, err := ts.Exchange(old, RoleNone, "", time.Hour, time.Now()); !errors.Is(err, ErrLockedDown) {
		t.Fatalf("exchanged during the lockdown: %v", err)
	}
	if _, err := ts.Authenticate(passkey, time.Now()); err != nil {
		t.Fatalf("a passkey session was refused: %v", err)
	}
	ts.Admit = nil
	fresh, _, err := ts.Issue("after", "dana", RoleAdmin, "", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	ts.Admit = func(c Credential) error {
		if !c.Vouched && c.Issued < began-10 {
			return ErrLockedDown
		}
		return nil
	}
	if _, err := ts.Authenticate(fresh, time.Now()); err != nil {
		t.Fatalf("a token made since: %v", err)
	}
	// Refusals are not guesses.
	ts.Admit = locked
	if _, err := ts.Authenticate(old, time.Now()); Unknown(err) {
		t.Fatal("a locked-out credential counted as a guess")
	}
}

func TestASessionEndedLongAgoIsStillNotAGuess(t *testing.T) {
	ts := &TokenStore{}
	parent, _, err := ts.Issue("laptop", "dana", RoleAdmin, "", 30*24*time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	sess, _, err := ts.Exchange(parent, RoleNone, "", 15*time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Two days on, the session is pruned when anything is issued.
	later := time.Now().Add(48 * time.Hour)
	ts.pruneSessions(later)
	_, err = ts.Authenticate(sess, later)
	if err == nil || Unknown(err) || !strings.Contains(err.Error(), "ended") {
		t.Fatalf("a pruned session: %v", err)
	}
	for _, e := range ts.Ended {
		if len(e.Print) != endedPrint {
			t.Fatal("more than a fingerprint was kept")
		}
	}
	// A month after that, it is forgotten.
	ts.pruneSessions(later.Add(31 * 24 * time.Hour))
	if _, err := ts.Authenticate(sess, later.Add(31*24*time.Hour)); !Unknown(err) {
		t.Fatalf("remembered forever: %v", err)
	}
}

// An app's token works at the one resource it was issued for, and nowhere
// else: not at the admin, the API or a terminal, and not as a way to mint
// a session that would work there.
func TestAnAudienceBoundTokenWorksOnlyAtItsResource(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	const mcp = "https://admin.example.org/mcp"
	secret, tok, err := ts.IssueForGrant("dana", RoleAuthor, Scope{}, "https://app.example/c.json", "gr_1", mcp, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Session || tok.Audience != mcp || tok.Grant != "gr_1" || tok.Name != "app https://app.example/c.json" {
		t.Fatalf("%+v", tok)
	}
	if got, err := ts.AuthenticateFor(secret, mcp, now); err != nil || got.Principal != "dana" || got.Role != RoleAuthor {
		t.Fatalf("at its resource: %v", err)
	}
	for _, resource := range []string{"", "https://admin.example.org/api", "https://other.example/mcp"} {
		if _, err := ts.AuthenticateFor(secret, resource, now); !errors.Is(err, ErrAudience) {
			t.Errorf("at %q: %v", resource, err)
		}
	}
	if _, err := ts.Authenticate(secret, now); !errors.Is(err, ErrAudience) || Unknown(err) {
		t.Fatalf("Authenticate: %v", err)
	}
	if _, _, err := ts.Exchange(secret, RoleReader, "/", time.Minute, now); !errors.Is(err, ErrAudience) {
		t.Fatalf("exchanged for a session: %v", err)
	}
	// An ordinary token is accepted at the resource too: Quilzo issued it
	// for Quilzo.
	plain, _, _ := ts.Issue("cli", "dana", RoleAdmin, "/", time.Hour, RoleAdmin)
	if _, err := ts.AuthenticateFor(plain, mcp, now); err != nil {
		t.Fatalf("an ordinary token at the interface: %v", err)
	}
	// Revoking the grant revokes what was issued under it, and only that.
	other, _, _ := ts.IssueForGrant("dana", RoleReader, Scope{}, "c2", "gr_2", mcp, time.Hour, now)
	if n := ts.RevokeGrant("gr_1"); n != 1 {
		t.Fatalf("revoked %d", n)
	}
	if _, err := ts.AuthenticateFor(secret, mcp, now); err == nil {
		t.Fatal("a revoked grant's token worked")
	}
	if _, err := ts.AuthenticateFor(other, mcp, now); err != nil {
		t.Fatalf("another grant's token: %v", err)
	}
	if ts.RevokeGrant("") != 0 {
		t.Fatal("an empty grant id revoked something")
	}
	// The revocation endpoint finds an app's access token's grant, revoked
	// or not, and no grant for any other secret: a person's own token is
	// not an app's to revoke there.
	if g, c := ts.GrantOf(secret); g != "gr_1" || c != "https://app.example/c.json" {
		t.Errorf("an app's access token is of %q, %q", g, c)
	}
	for what, s := range map[string]string{"a person's own token": plain,
		"a token nobody issued": "qz_" + strings.Repeat("a", 52), "nonsense": "nonsense", "nothing": ""} {
		if g, c := ts.GrantOf(s); g != "" || c != "" {
			t.Errorf("%s is of %q, %q", what, g, c)
		}
	}
}

// A rate limit counts a token under the credential that lasts: an app's
// access tokens under its connection, a session under the token it was
// exchanged from, and any other token under itself.
//
// Each was counted under its own id, and both are minted at will: an app's
// at every refresh, a session at every exchange. So each was a caller the
// limit had never seen, with a whole burst to spend.
func TestARateIsCountedUnderTheCredentialThatLasts(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	key := func(secret string) string {
		t.Helper()
		tok, err := ts.AuthenticateFor(secret, "https://cms.example/mcp", now)
		if err != nil {
			t.Fatal(err)
		}
		return tok.RateKey()
	}
	app := func(grant string) string {
		t.Helper()
		secret, _, err := ts.IssueForGrant("dana", RoleReader, Scope{}, "https://app.example/c.json", grant,
			"https://cms.example/mcp", time.Hour, now)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	if a, b, c := key(app("gr_1")), key(app("gr_1")), key(app("gr_2")); a != b || a == c {
		t.Errorf("two tokens of one connection are counted under %q and %q, and another connection's under %q", a, b, c)
	}
	own, parent, err := ts.Issue("ci", "dana", RoleReader, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		session, _, err := ts.Exchange(own, RoleReader, "/", time.Minute, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := key(session); got != parent.ID || got != key(own) {
			t.Errorf("a session of token %s is counted under %q", parent.ID, got)
		}
	}
	other, _, err := ts.Issue("cli", "dana", RoleReader, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if key(other) == key(own) {
		t.Error("two tokens of one person are counted together")
	}
}

func TestAppTokensAreBoundedAndSweptAway(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	for name, issue := range map[string]func() error{
		"no client": func() error {
			_, _, err := ts.IssueForGrant("d", RoleReader, Scope{}, "", "g", "r", time.Hour, now)
			return err
		},
		"no grant": func() error {
			_, _, err := ts.IssueForGrant("d", RoleReader, Scope{}, "c", "", "r", time.Hour, now)
			return err
		},
		"no audience": func() error {
			_, _, err := ts.IssueForGrant("d", RoleReader, Scope{}, "c", "g", "", time.Hour, now)
			return err
		},
		"too long": func() error {
			_, _, err := ts.IssueForGrant("d", RoleReader, Scope{}, "c", "g", "r", MaxSessionTTL+time.Minute, now)
			return err
		},
		"no role": func() error {
			_, _, err := ts.IssueForGrant("d", RoleNone, Scope{}, "c", "g", "r", time.Hour, now)
			return err
		},
	} {
		if issue() == nil {
			t.Errorf("%s: issued", name)
		}
	}
	old := now.Add(-3 * 24 * time.Hour)
	ts.IssueForGrant("d", RoleReader, Scope{}, "c", "g", "r", time.Hour, old)
	ts.IssueForGrant("d", RoleReader, Scope{}, "c", "g", "r", time.Hour, now)
	n := 0
	for _, tk := range ts.Snapshot() {
		if tk.Grant == "g" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("an app's token long expired was kept: %d", n)
	}
}

// Writing a copy of the token store read before a revocation does not undo
// it, and a token either copy added is kept.
func TestMergingTokenStoresNeverUndoesARevocation(t *testing.T) {
	now := time.Now()
	stored := &TokenStore{}
	_, kept, err := stored.Issue("ci", "dana", RoleAdmin, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	// The admin read the store, then the command line revoked the token and
	// issued another.
	mine := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if _, err := stored.Revoke(kept.ID); err != nil {
		t.Fatal(err)
	}
	_, other, err := stored.Issue("cli", "sam", RoleAdmin, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	// Meanwhile the admin signed somebody in.
	_, session, err := mine.IssueSession("session", "rae", RoleReader, "/", time.Hour, RoleReader)
	if err != nil {
		t.Fatal(err)
	}
	mine.MergeInto(stored, now)
	byID := map[string]Token{}
	for _, tk := range stored.Snapshot() {
		byID[tk.ID] = tk
	}
	if !byID[kept.ID].Revoked {
		t.Error("the admin's stale copy brought a revoked token back to life")
	}
	if _, ok := byID[other.ID]; !ok {
		t.Error("a token issued elsewhere was lost")
	}
	if _, ok := byID[session.ID]; !ok {
		t.Error("the admin's new session was lost")
	}
}

// A step-up asked for in one copy of the store is not undone by writing
// another copy read before it, and a step-up cleared in a copy that saw it
// stays cleared. The receiver of the identity provider's security events
// holds a person's sessions in the file while the admin keeps its own copy:
// the admin's next sign-in wrote that copy back, and the hold was gone.
func TestMergingTokenStoresNeverUndoesAStepUp(t *testing.T) {
	now := time.Now()
	stored := &TokenStore{}
	_, s, err := stored.IssueSession("passkey:ada", "ada", RoleAuthor, "/", time.Hour, RoleAdmin, MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	stale := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if n := stored.RequireStepUpFor("ada", "their credential was reported compromised", now); n != 1 {
		t.Fatalf("held %d", n)
	}
	// The admin, which read the store before that, signs somebody else in
	// and writes its copy.
	if _, _, err := stale.IssueSession("oidc:rae", "rae", RoleReader, "/", time.Hour, RoleReader, MethodSSO); err != nil {
		t.Fatal(err)
	}
	stale.MergeInto(stored, now)
	stepUp := func(ts *TokenStore) string {
		for _, tk := range ts.Snapshot() {
			if tk.ID == s.ID {
				return tk.StepUp
			}
		}
		return "missing"
	}
	if got := stepUp(stored); got != "their credential was reported compromised" {
		t.Fatalf("a stale copy written back undid the step-up: %q", got)
	}

	// Ada proves it is her, in a copy that saw the hold; a copy from before
	// the hold, written after, does not bring it back.
	fresh := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	older := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if err := fresh.ClearStepUp(s.ID); err != nil {
		t.Fatal(err)
	}
	fresh.MergeInto(stored, now)
	older.MergeInto(stored, now)
	if got := stepUp(stored); got != "" {
		t.Fatalf("the step-up she passed came back: %q", got)
	}

	// And a hold asked for after she passed is a new one, which stands.
	again := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if n := stored.RequireStepUpFor("ada", "reported again", now); n != 1 {
		t.Fatalf("held %d", n)
	}
	again.MergeInto(stored, now)
	if got := stepUp(stored); got != "reported again" {
		t.Fatalf("the second hold was undone: %q", got)
	}
}

// A session marked as one somebody signed in to the admin with stays
// marked when a copy of the store read before the mark is written.
//
// The copy being written says what was meant for everything the merge
// does not name, so a command line that read the store, and saved it
// after the admin marked a pasted session, wrote the session back
// unmarked: a server that keeps no idle clock took it again. A mark is
// only ever set, as a revocation is.
func TestMergingTokenStoresNeverUnmarksASignIn(t *testing.T) {
	now := time.Now()
	stored := &TokenStore{}
	parent, _, err := stored.Issue("ci", "dana", RoleAdmin, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	secret, sess, err := stored.Exchange(parent, RoleNone, "", time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	stale := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if err := stored.MarkSignIn(sess.ID); err != nil {
		t.Fatal(err)
	}
	stale.MergeInto(stored, now)
	if tok, err := stored.Authenticate(secret, now); err != nil || !tok.SignedIn() {
		t.Fatalf("a stale copy written back unmarked the session: %v", err)
	}
	// And a copy that holds the mark gives it to a store that does not.
	marked := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	fresh := &TokenStore{Tokens: append([]Token(nil), stale.Tokens...)}
	marked.MergeInto(fresh, now)
	if tok, err := fresh.Authenticate(secret, now); err != nil || !tok.SignedIn() {
		t.Fatalf("the mark was not written: %v", err)
	}
}

// Authorization schemes are case-insensitive (RFC 9110 section 11.1), and
// every reader of the header reads it here.
func TestPresentedReadsTheSchemeInAnyCase(t *testing.T) {
	for header, want := range map[string][2]string{
		"Bearer qz_a":     {"qz_a", "Bearer"},
		"bearer qz_a":     {"qz_a", "Bearer"},
		"BEARER   qz_a  ": {"qz_a", "Bearer"},
		"DPoP qz_b":       {"qz_b", "DPoP"},
		"dpop qz_b":       {"qz_b", "DPoP"},
		"DPOP qz_b":       {"qz_b", "DPoP"},
		"Bearer":          {"", "Bearer"},
		"Basic qz_a":      {"", ""},
		"qz_a":            {"", ""},
		"Bearerqz_a":      {"", ""},
		"":                {"", ""},
	} {
		if tok, scheme := Presented(header); tok != want[0] || scheme != want[1] {
			t.Errorf("%q: %q %q", header, tok, scheme)
		}
	}
}

// The role somebody holds on a path leaves out a grant that has ended, and
// within a path counts what they hold on anything inside it; a token is
// shown as the lesser of its own role and that.
//
// A grant that had ended still counted, so a token took by default, and
// was allowed to name, a role its holder had only until yesterday. And a
// token was held to the role on the path it names, so one over the whole
// site was shown as an author's for somebody who publishes /blog.
func TestTheStrongestRoleIsOneStillHeldAndWithinAPathCountsInsideIt(t *testing.T) {
	p := &Policy{}
	ended := time.Now().Add(-time.Hour).Unix()
	for _, b := range []Binding{
		{Principal: "kim", Role: RoleAuthor, Resource: "/"},
		{Principal: "kim", Role: RolePublisher, Resource: "/blog"},
		{Principal: "kim", Role: RoleAdmin, Resource: "/", Deny: true},
		{Principal: "ana", Role: RoleAdmin, Resource: AreaSecurity},
		{Principal: "tam", Role: RoleReader, Resource: "/"},
		{Principal: "tam", Role: RolePublisher, Resource: "/", Expires: ended, Note: "cover"},
	} {
		// Appended, as an ended grant beside a live one is in a policy.
		p.Bindings = append(p.Bindings, b)
	}
	for _, c := range []struct {
		who, on        string
		held, within   Role
		token, carries Role
	}{
		{"kim", "/", RoleAuthor, RolePublisher, RolePublisher, RolePublisher},
		{"kim", "/", RoleAuthor, RolePublisher, RoleAdmin, RolePublisher},
		{"kim", "/blog", RolePublisher, RolePublisher, RoleReader, RoleReader},
		{"kim", "/blog/2026", RolePublisher, RolePublisher, RolePublisher, RolePublisher},
		{"kim", "/blogroll", RoleAuthor, RoleAuthor, RolePublisher, RoleAuthor},
		{"ana", "/", RoleNone, RoleAdmin, RoleAdmin, RoleAdmin},
		{"ana", "/blog", RoleNone, RoleNone, RoleAuthor, RoleAuthor},
		{"tam", "/", RoleReader, RoleReader, RolePublisher, RoleReader},
		{"nobody", "/", RoleNone, RoleNone, RoleAdmin, RoleAdmin},
	} {
		if got := p.StrongestRole(c.who, c.on); got != c.held {
			t.Errorf("%s holds %q on %s, want %q", c.who, got, c.on, c.held)
		}
		if got := p.StrongestWithin(c.who, c.on); got != c.within {
			t.Errorf("%s holds %q within %s, want %q", c.who, got, c.on, c.within)
		}
		if got := p.Carries(c.who, c.token, c.on); got != c.carries {
			t.Errorf("%s's %s token on %s carries %q, want %q", c.who, c.token, c.on, got, c.carries)
		}
	}
}

// The part of the site a credential reaches is no wider than its holder's
// roles there: the path it names when a role covers it, the narrowest path
// holding the roles inside it, and nothing when they hold roles only
// elsewhere. Somebody granted no role keeps the credential's path.
//
// A run was bounded at the token's path alone, so a token over the whole
// site for an author of /about ran an agent that wrote the returns page.
func TestThePartOfTheSiteHeldIsNoWiderThanTheRolesGranted(t *testing.T) {
	ended := time.Now().Add(-time.Hour).Unix()
	p := &Policy{Bindings: []Binding{
		{Principal: "dana", Role: RoleAuthor, Resource: "/about"},
		{Principal: "dana", Permission: ActRunAgents, Resource: AreaAgents},
		{Principal: "dana", Role: RoleAdmin, Resource: "/", Deny: true},
		{Principal: "dana", Role: RolePublisher, Resource: "/returns", Expires: ended},
		{Principal: "kim", Role: RoleAuthor, Resource: "/docs/setup"},
		{Principal: "kim", Role: RoleAuthor, Resource: "/docs/api/v2"},
		{Principal: "lee", Role: RoleAuthor, Resource: "/about"},
		{Principal: "lee", Role: RoleAuthor, Resource: "/blog"},
		{Principal: "ana", Role: RoleAdmin, Resource: AreaSecurity},
		{Principal: "sam", Role: RoleAdmin, Resource: "/"},
		{Principal: "pat", Permission: ActRunAgents, Resource: AreaAgents},
	}}
	for _, c := range []struct{ who, on, part string }{
		{"dana", "/", "/about"},
		{"dana", "", "/about"},
		{"dana", "/about/team", "/about/team"},
		{"dana", "/returns", ""},
		{"kim", "/", "/docs"},
		{"kim", "/docs/api", "/docs/api/v2"},
		{"lee", "/", "/"},
		{"ana", "/", AreaSecurity},
		{"ana", "/blog", ""},
		{"sam", "/blog", "/blog"},
		{"pat", "/blog", "/blog"},
		{"nobody", "/blog", "/blog"},
	} {
		if got := p.PartWithin(c.who, c.on); got != c.part {
			t.Errorf("%s within %q holds %q, want %q", c.who, c.on, got, c.part)
		}
	}
}

// The role held throughout a part of the site is the one granted on it or
// above it, below a role or permission denied there: not a role granted on
// only some of it, a grant that has ended, a permission, or a role a
// guarded area does not let reach it.
//
// A run is one role over one part, and was bounded at the highest held
// anywhere in it, so a reader of the site who is an author of /about ran
// an agent that wrote the returns page as an author.
func TestTheRoleHeldThroughoutAPartIsOneHeldOnEveryPageOfIt(t *testing.T) {
	ended := time.Now().Add(-time.Hour).Unix()
	p := &Policy{Bindings: []Binding{
		{Principal: "dana", Role: RoleReader, Resource: "/"},
		{Principal: "dana", Role: RoleAuthor, Resource: "/about"},
		{Principal: "lee", Role: RoleAuthor, Resource: "/about"},
		{Principal: "lee", Role: RoleAuthor, Resource: "/blog"},
		{Principal: "ana", Role: RoleAdmin, Resource: "/"},
		{Principal: "ana", Role: RoleAuthor, Resource: "/", Deny: true},
		{Principal: "kim", Role: RoleAdmin, Resource: "/"},
		{Principal: "kim", Role: RolePublisher, Resource: "/legal", Deny: true},
		{Principal: "lou", Role: RoleAdmin, Resource: "/"},
		{Principal: "lou", Permission: ActPublish, Resource: "/", Deny: true},
		{Principal: "pat", Permission: ActRunAgents, Resource: AreaAgents},
		{Principal: "pat", Permission: ActPublish, Resource: "/"},
		{Principal: "sam", Role: RoleAdmin, Resource: "/", Expires: ended},
	}}
	for _, c := range []struct {
		who, on string
		held    Role
	}{
		{"dana", "/", RoleReader},
		{"dana", "/about", RoleAuthor},
		{"dana", "/about/team", RoleAuthor},
		{"dana", AreaSecurity, RoleNone},
		{"lee", "/", RoleNone},
		{"lee", "/blog", RoleAuthor},
		{"ana", "/", RoleReader},
		{"ana", "/blog", RoleReader},
		// A role denied only inside the part is not one it can leave out.
		{"kim", "/", RoleAdmin},
		{"kim", "/legal", RoleAuthor},
		{"lou", "/", RoleAuthor},
		{"pat", "/", RoleNone},
		{"sam", "/", RoleNone},
		{"nobody", "/", RoleNone},
	} {
		if got := p.HeldThroughout(c.who, c.on); got != c.held {
			t.Errorf("%s holds %q throughout %s, want %q", c.who, got, c.on, c.held)
		}
	}
}

// Where a resource accepts another's tokens too (a gateway of the agent
// interface accepts the interface's), a token for the wider one works
// there, and a token for the narrower one works only there: one asked for
// a gateway is refused at /mcp and at another gateway.
func TestAnAudienceAcceptedAlsoIsNeverWidened(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	const mcp, gw = "https://admin.example.org/mcp", "https://admin.example.org/mcp/gateway/tracker"
	wide, _, err := ts.IssueForGrant("dana", RoleReader, Scope{}, "c1", "gr_1", mcp, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	narrow, _, err := ts.IssueForGrant("dana", RoleReader, Scope{}, "c2", "gr_2", gw, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.AuthenticateFor(wide, gw, now, mcp); err != nil {
		t.Errorf("the interface's token at its gateway: %v", err)
	}
	if _, err := ts.AuthenticateFor(narrow, gw, now, mcp); err != nil {
		t.Errorf("the gateway's token at the gateway: %v", err)
	}
	for _, at := range []struct{ resource, also string }{{mcp, ""}, {"https://admin.example.org/mcp/gateway/other", mcp}} {
		var also []string
		if at.also != "" {
			also = []string{at.also}
		}
		if _, err := ts.AuthenticateFor(narrow, at.resource, now, also...); !errors.Is(err, ErrAudience) {
			t.Errorf("the gateway's token at %s: %v", at.resource, err)
		}
	}
	if _, err := ts.AuthenticateFor(wide, gw, now); !errors.Is(err, ErrAudience) {
		t.Errorf("the interface's token where only the gateway's is accepted: %v", err)
	}
}

// A person's name may have a space in it, and nothing round it or
// unprintable in it: two names that read the same, or a name that rewrites
// the line of the log it is printed on, are refused when they are granted.
// So are the names this program signs its own grants with: what somebody
// called scim granted was left out of every access review.
func TestAPrincipalIsANameAPersonCanRead(t *testing.T) {
	for _, ok := range []string{"dana", "Dana Reyes", "dana@example.com", "Zoë Ångström"} {
		if err := ValidPrincipal(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "  ", " dana", "dana ", "dana\nadmin", "dana\x1b[2J", "scim", "Signals", strings.Repeat("d", 255)} {
		if err := ValidPrincipal(bad); err == nil {
			t.Errorf("%q was taken for a principal", bad)
		}
		p := &Policy{}
		if err := p.Grant(Binding{Principal: bad, Role: RoleAuthor, Resource: "/"}); err == nil {
			t.Errorf("%q was granted a role", bad)
		}
	}
}
