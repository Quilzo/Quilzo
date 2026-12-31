// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package dual

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/register"
)

// signed is an approval over whatever a request is, for the tests of the
// rule of two people, which are not about the hash.
func signed() Bound {
	d := register.Digest("sha256:" + strings.Repeat("ab", 32))
	return Bound{Surface: d, Evidence: d, Shows: func(Request) (register.Digest, error) { return d, nil }}
}

// An approval is bound to what its approver was shown: the store holds the
// request, as it stands when the approval is written, to the hash signed,
// and keeps the hash and the evidence on it. A request changed since, and
// an approval with no hash, are refused, and nothing is approved.
func TestAnApprovalIsBoundToWhatWasShown(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Now()
	r, err := s.Propose(Setting, "allow inline script", SettingChange{Key: "site.js", Value: "on"}, "", "dana", false, now)
	if err != nil {
		t.Fatal(err)
	}
	shown := register.Digest("sha256:" + strings.Repeat("01", 32))
	shows := func(got Request) (register.Digest, error) {
		var flat bytes.Buffer
		if json.Compact(&flat, got.Payload) == nil && flat.String() == `{"key":"site.js","value":"on"}` {
			return shown, nil
		}
		return register.Digest("sha256:" + strings.Repeat("02", 32)), nil
	}
	if _, err := s.Approve(r.ID, "lee", false, Bound{}, now); !errors.Is(err, ErrRefused) {
		t.Errorf("an approval with no hash was not refused: %v", err)
	}
	other := Bound{Surface: register.Digest("sha256:" + strings.Repeat("03", 32)), Evidence: shown, Shows: shows}
	if _, err := s.Approve(r.ID, "lee", false, other, now); !errors.Is(err, ErrChanged) || !errors.Is(err, ErrRefused) {
		t.Errorf("an approval of something else was not refused as a change: %v", err)
	}
	if got, _ := s.Get(r.ID); got.State != Waiting || got.Surface != "" {
		t.Fatalf("a refused approval changed the request: %+v", got)
	}
	got, err := s.Approve(r.ID, "lee", false, Bound{Surface: shown, Evidence: "sha256:" + register.Digest(strings.Repeat("04", 32)), Shows: shows}, now)
	if err != nil || got.State != Done || got.Surface != shown || got.Evidence == "" {
		t.Fatalf("approving what was shown: %+v %v", got, err)
	}
	if kept, _ := s.Get(r.ID); kept.Surface != shown || kept.Evidence != got.Evidence {
		t.Errorf("the approval's hash and evidence were not kept: %+v", kept)
	}
	if err := MayApprove(got, "kim", false, now); err == nil {
		t.Error("a request already approved may be approved again")
	}
}

// One administrator proposes and another approves; nobody approves their
// own, unless they are the only one, and then the record says so.
func TestAChangeWaitsForASecondAdministrator(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	r, err := s.Propose(Grant, "make pat an administrator", map[string]string{"who": "pat"}, "on call", "dana", false, now)
	if err != nil || r.State != Waiting {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := s.Approve(r.ID, "dana", false, signed(), now); err == nil {
		t.Fatal("dana approved her own request")
	}
	if got, err := s.Approve(r.ID, "lee", false, signed(), now); err != nil || got.State != Done || got.DecidedBy != "lee" || got.Alone {
		t.Fatalf("lee approving: %+v %v", got, err)
	}
	if _, err := s.Approve(r.ID, "lee", false, signed(), now); err == nil {
		t.Error("a request was decided twice")
	}

	solo, _ := s.Propose(Setting, "weaken x", nil, "", "dana", true, now)
	if solo.State != Done || !solo.Alone || StateWords(solo, now) != "approved alone by dana" {
		t.Errorf("alone: %+v", solo)
	}

	late, _ := s.Propose(AuditLog, "move the log", nil, "", "dana", false, now)
	if _, err := s.Approve(late.ID, "lee", false, signed(), now.Add(Wait+time.Minute)); err == nil {
		t.Error("an expired request was approved")
	}
	declined, _ := s.Propose(Grant, "x", nil, "", "dana", false, now)
	if got, _ := s.Decline(declined.ID, "lee", now); got.State != Declined {
		t.Errorf("declined: %+v", got)
	}
	if pend, _ := s.Pending(now); len(pend) != 1 || pend[0].ID != late.ID {
		t.Errorf("pending: %+v", pend)
	}
}

// An approved token is issued only to whoever asked, once, within a day.
func TestAnApprovedTokenIsRedeemedOnceByWhoeverAsked(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	r, _ := s.Propose(Token, "an admin token for deploy", nil, "", "dana", false, now)
	if _, err := s.Redeem(r.ID, "dana", now); err == nil {
		t.Fatal("a token was issued before anybody approved it")
	}
	if got, _ := s.Approve(r.ID, "lee", false, signed(), now); got.State != Approved {
		t.Fatalf("approved: %+v", got)
	}
	if _, err := s.Redeem(r.ID, "lee", now); err == nil {
		t.Error("the approver received the token")
	}
	if _, err := s.Redeem(r.ID, "dana", now.Add(Redeem+time.Minute)); err == nil {
		t.Error("a token was issued days after it was approved")
	}
	if got, err := s.Redeem(r.ID, "dana", now.Add(time.Hour)); err != nil || got.State != Done {
		t.Fatalf("redeeming: %+v %v", got, err)
	}
	if _, err := s.Redeem(r.ID, "dana", now.Add(time.Hour)); err == nil {
		t.Error("a token was issued twice")
	}
	other, _ := s.Propose(Token, "x", nil, "", "dana", false, now)
	if _, err := s.Withdraw(other.ID, "lee", now); err == nil {
		t.Error("somebody else withdrew dana's request")
	}
	if got, err := s.Withdraw(other.ID, "dana", now); err != nil || got.State != Withdrawn {
		t.Errorf("withdrawing: %+v %v", got, err)
	}
}

// A group mapped to admin, or to a job that holds admin anywhere, makes
// administrators; one mapped to anything less does not. A day written after
// what a mapping grants (scim.MappedUntil) does not hide what that is.
func TestWhichMappingsMakeAdministrators(t *testing.T) {
	for to, want := range map[string]bool{
		"admin": true, "analyst": true, "compliance": true,
		"publisher": false, "reader": false, "support": false, "auditor": false,
		"approve": false, "Admin": false, "": false,
		"auditor until 2026-12-31": false, "analyst until 2026-12-31": true, "admin until soon": true,
	} {
		if got := MapsToAdministrator(to); got != want {
			t.Errorf("%q makes administrators: %v, want %v", to, got, want)
		}
	}
}

// An enrolment link is received the way a token is: approved, it waits
// for whoever asked, and only they receive it, once. Marked done on
// approval, as other kinds are, its secret would never reach anybody.
func TestAnApprovedEnrolmentLinkWaitsForWhoeverAsked(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	r, _ := s.Propose(Enrol, "a passkey enrolment link for lee", EnrolChange{Principal: "lee"}, "", "dana", false, now)
	if r.About()["for"] != "lee" {
		t.Errorf("about: %v", r.About())
	}
	if got, _ := s.Approve(r.ID, "lee", false, signed(), now); got.State != Approved {
		t.Fatalf("approved: %+v", got)
	}
	if _, err := s.Redeem(r.ID, "lee", now); err == nil {
		t.Fatal("the approver received the link")
	}
	if got, err := s.Redeem(r.ID, "dana", now); err != nil || got.State != Done {
		t.Fatalf("redeem: %+v %v", got, err)
	}
	if _, err := s.Redeem(r.ID, "dana", now); err == nil {
		t.Error("a link was received twice")
	}
}

// After an administrator stops being one, the one left waits a day before
// approving alone, and a second administrator ends the wait at once.
func TestARemovedAdministratorStartsADaysWait(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	set := func(names ...string) map[string]bool {
		out := map[string]bool{}
		for _, n := range names {
			out[n] = true
		}
		return out
	}
	settling := func(now time.Time) *Removal {
		t.Helper()
		rm, err := s.Settling(now)
		if err != nil {
			t.Fatal(err)
		}
		return rm
	}

	// One administrator, and somebody else's access going: nothing waits.
	if err := s.NoteAdministrators(set("dana"), set("dana"), at); err != nil || settling(at) != nil {
		t.Fatalf("a store with one administrator waits: %v", err)
	}
	if err := s.NoteAdministrators(set("dana"), set(), at); err != nil || settling(at) != nil {
		t.Fatalf("a store that never had two waits: %v", err)
	}

	if err := s.NoteAdministrators(set("dana", "lee"), set("dana"), at); err != nil {
		t.Fatal(err)
	}
	rm := settling(at.Add(23 * time.Hour))
	if rm == nil || rm.Principal != "lee" || !rm.Until().Equal(at.Add(Settle)) {
		t.Fatalf("23 hours after lee was removed: %+v", rm)
	}
	if !strings.Contains(rm.Refusal(), "until 09:00 UTC on 4 Nov 2026") {
		t.Errorf("the refusal does not say until when: %s", rm.Refusal())
	}
	if rm := settling(at.Add(Settle)); rm != nil {
		t.Fatalf("a day after the removal, still waiting: %+v", rm)
	}

	// Two again ends it; one again starts another day.
	if err := s.NoteAdministrators(set("dana"), set("dana", "sam"), at.Add(time.Hour)); err != nil || settling(at.Add(time.Hour)) != nil {
		t.Fatalf("two administrators again, and still waiting: %v", err)
	}
	if err := s.NoteAdministrators(set("dana", "sam"), set("dana"), at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rm := settling(at.Add(25 * time.Hour)); rm == nil || rm.Principal != "sam" {
		t.Fatalf("the second removal started no wait of its own: %+v", rm)
	}
	// The record is kept with the requests, and a request written after it
	// keeps it.
	if _, err := s.Propose(Grant, "x", nil, "", "dana", false, at.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rm := settling(at.Add(3 * time.Hour)); rm == nil {
		t.Fatal("writing a request lost the removal")
	}
}

// Whoever asked is not the second administrator for their own request
// under another spelling of their name: another case, spaces around it, or
// a mailto: in front.
func TestTheProposerIsNotTheirOwnSecondAdministratorWhateverTheSpelling(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	r, err := s.Propose(Grant, "make pat an administrator", map[string]string{"who": "pat"}, "on call", "Dana", false, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, by := range []string{"dana", " DANA ", "mailto:dana"} {
		if got, err := s.Approve(r.ID, by, false, signed(), now); err == nil {
			t.Fatalf("%q approved Dana's request as somebody else: %+v", by, got)
		}
	}
	got, err := s.Approve(r.ID, "mailto:dana", true, signed(), now)
	if err != nil || !got.Alone {
		t.Fatalf("the only administrator approving their own request: %+v %v", got, err)
	}
}

// An administrator holds a way in when a token of theirs works, or when
// one made since they became an administrator was used or was a sign-in:
// revoking it, or its running out, does not make their next one their
// first. One that stopped working unused, or from before they were an
// administrator, was never an administrator's way in.
func TestAWayInIsOneThatWorksOrWasAnAdministratorsToUse(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	granted := now.Add(-24 * time.Hour)
	pol := &auth.Policy{}
	for _, who := range []string{"ada", "theo"} {
		if err := pol.Grant(auth.Binding{Principal: who, Role: auth.RoleAdmin, Resource: "/", GrantedAt: granted.Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	tok := func(made, ends, used time.Time, change func(*auth.Token)) []auth.Token {
		t := auth.Token{Principal: "Theo", Role: auth.RoleAdmin, Resource: "/", CreatedAt: made.Unix(), ExpiresAt: ends.Unix()}
		if !used.IsZero() {
			t.LastUsed = used.Unix()
		}
		if change != nil {
			change(&t)
		}
		return []auth.Token{t}
	}
	hour := time.Hour
	for name, c := range map[string]struct {
		tokens []auth.Token
		want   bool
	}{
		"nothing":                        {nil, false},
		"somebody else's":                {[]auth.Token{{Principal: "ada", CreatedAt: now.Unix(), ExpiresAt: now.Add(hour).Unix()}}, false},
		"one that works, unused":         {tok(now.Add(-hour), now.Add(hour), time.Time{}, nil), true},
		"used, then revoked":             {tok(now.Add(-hour), now.Add(hour), now, func(t *auth.Token) { t.Revoked = true }), true},
		"used, then run out":             {tok(now.Add(-2*hour), now.Add(-hour), now.Add(-90*time.Minute), nil), true},
		"a sign-in that ended":           {tok(now.Add(-2*hour), now.Add(-hour), time.Time{}, func(t *auth.Token) { t.Session = true }), true},
		"run out unused":                 {tok(now.Add(-2*hour), now.Add(-hour), time.Time{}, nil), false},
		"revoked unused":                 {tok(now.Add(-hour), now.Add(hour), time.Time{}, func(t *auth.Token) { t.Revoked = true }), false},
		"used before they were made one": {tok(granted.Add(-2*hour), granted.Add(-hour), granted.Add(-90*time.Minute), nil), false},
		// An analyst's, who administered an area and was then made an
		// administrator of the site: it is the one they have acted with
		// since, and revoking it did not make their next one their first.
		"from before, used since, then revoked": {tok(granted.Add(-2*hour), now.Add(hour), now.Add(-hour), func(t *auth.Token) { t.Revoked = true }), true},
		"from before, used since, then run out": {tok(granted.Add(-2*hour), now.Add(-time.Minute), now.Add(-hour), nil), true},
		"a sign-in from before, ended":          {tok(granted.Add(-2*hour), granted.Add(-hour), time.Time{}, func(t *auth.Token) { t.Session = true }), false},
	} {
		if got := WayIn(pol, c.tokens, "theo", now); got != c.want {
			t.Errorf("%s: a way in is %v, want %v", name, got, c.want)
		}
	}
	// With no day on the grant, everything they ever used counts.
	undated := &auth.Policy{Bindings: []auth.Binding{{Principal: "theo", Role: auth.RoleAdmin, Resource: "/"}}}
	if !WayIn(undated, tok(granted.Add(-2*hour), granted.Add(-hour), granted.Add(-90*time.Minute), nil), "theo", now) {
		t.Error("a grant with no day on it let an old token go uncounted")
	}
}

// A way in is a credential its holder could approve a request with. A
// token is a ceiling, so one that carries less than an administrator's
// role, reaches only part of the site or refuses every write never made
// its holder a second administrator, however alive it is and however much
// it has been used.
//
// Any token of theirs counted. Theo, an author with a token for the command
// line, was made an administrator, and the link that would add his passkey
// then waited for a second administrator: the only other one was Theo,
// whose token is refused "this credential carries author and grant needs
// admin". So did a token narrower than his role, issued after the grant.
func TestAWayInIsOneAnAdministratorCouldApproveWith(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	pol := &auth.Policy{}
	for _, who := range []string{"ada", "theo"} {
		if err := pol.Grant(auth.Binding{Principal: who, Role: auth.RoleAdmin, Resource: "/",
			GrantedAt: now.Add(-24 * time.Hour).Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	held := func(change func(*auth.Token)) []auth.Token {
		// Made since the grant, used, and still working.
		t := auth.Token{Principal: "theo", Role: auth.RoleAdmin, Resource: "/", CreatedAt: now.Add(-time.Hour).Unix(),
			ExpiresAt: now.Add(time.Hour).Unix(), LastUsed: now.Add(-time.Minute).Unix()}
		change(&t)
		return []auth.Token{t}
	}
	for name, c := range map[string]struct {
		change func(*auth.Token)
		want   bool
	}{
		"an administrator's over the whole site": {func(*auth.Token) {}, true},
		"an administrator's with no path on it":  {func(t *auth.Token) { t.Resource = "" }, true},
		"an author's":                            {func(t *auth.Token) { t.Role = auth.RoleAuthor }, false},
		"a publisher's sign-in exchanged from it": {func(t *auth.Token) {
			t.Role, t.Parent = auth.RolePublisher, "parent"
		}, false},
		"an administrator's over /blog alone":    {func(t *auth.Token) { t.Resource = "/blog" }, false},
		"an administrator's that refuses writes": {func(t *auth.Token) { t.Scope = auth.Scope{ReadOnly: true} }, false},
	} {
		if got := WayIn(pol, held(c.change), "theo", now); got != c.want {
			t.Errorf("%s: a way in is %v, want %v", name, got, c.want)
		}
	}
}

// What stands in the way of somebody's first way in is the asker's
// requests they would decide, and not a way in for them: an enrolment link
// for them or a token as them, which gives the asker nothing the first way
// in does not. Counted, each ask refused alone was left waiting in the way
// of the next.
func TestAWayInForTheSubjectIsNotARequestTheyWouldDecide(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	for _, r := range []struct {
		kind    string
		payload any
		by      string
	}{
		{Enrol, EnrolChange{Principal: "Theo"}, "ada"},
		{Token, TokenChange{Args: []string{"theo-cli", "--principal", "theo", "--role", "admin"}}, "ada"},
		{Token, TokenChange{Args: []string{"lee-cli", "--principal=lee", "--role", "admin"}}, "ada"},
		{Grant, GrantChange{Bindings: []auth.Binding{{Principal: "theo", Role: auth.RoleAdmin, Resource: "/blog"}}}, "ada"},
		{Setting, nil, "theo"},
	} {
		if _, err := s.Propose(r.kind, "x", r.payload, "", r.by, false, now); err != nil {
			t.Fatal(err)
		}
	}
	open, err := s.OpenBy("Ada", "theo", now)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, r := range open {
		kinds = append(kinds, r.Kind+" "+r.About()["for"]+r.About()["subject"])
	}
	if want := []string{Token + " lee", Grant + " theo"}; !slices.Equal(kinds, want) {
		t.Errorf("ada's requests theo would decide are %v, want %v", kinds, want)
	}
	if late, _ := s.OpenBy("ada", "theo", now.Add(Wait+time.Minute)); len(late) != 0 {
		t.Errorf("requests that are over still stand in the way: %+v", late)
	}
}

// Single sign-on could sign somebody in when their name is one it takes:
// an address in its domains, any address when it has none, and any name at
// all when it names people by something that is not an address.
func TestWhoSingleSignOnCouldSignIn(t *testing.T) {
	for _, c := range []struct {
		sso  SingleSignOn
		name string
		want bool
	}{
		{SAML([]string{"northwind.example"}), "lee@northwind.example", true},
		{SAML([]string{"northwind.example"}), "Lee@Northwind.Example", true},
		{SAML([]string{"northwind.example"}), "lee@elsewhere.example", false},
		{SAML([]string{"northwind.example"}), "lee", false},
		{SAML(nil), "lee", true},
		{SAML(nil), "lee@anywhere.example", true},
		{OpenIDConnect("email", []string{"northwind.example"}), "lee@elsewhere.example", true},
		{OpenIDConnect("email", nil), "lee", false},
		{OpenIDConnect("", nil), "lee@northwind.example", true},
		{OpenIDConnect("preferred_username", []string{"northwind.example"}), "lee@northwind.example", true},
		{OpenIDConnect("preferred_username", []string{"northwind.example"}), "lee@elsewhere.example", false},
		{OpenIDConnect("sub", []string{"northwind.example"}), "248289761001", true},
		{OpenIDConnect("sub", nil), "lee@elsewhere.example", true},
	} {
		if got := c.sso.Covers(c.name); got != c.want {
			t.Errorf("%+v could sign %q in: %v, want %v", c.sso, c.name, got, c.want)
		}
	}
}

// Somebody who stops being able to approve a kind of decision, where two
// could and fewer than two now can, starts the day in which the one left
// does not approve alone, as an administrator leaving does; a set that
// still has two, or never had two, does not. Two administrators again ends
// an administrator's removal and not a decider's.
func TestADeciderLeavingStartsTheDay(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	set := func(names ...string) map[string]bool {
		out := map[string]bool{}
		for _, n := range names {
			out[n] = true
		}
		return out
	}
	risk := "accept-risk on /@compliance/sec_risk"
	for name, c := range map[string]struct{ before, after map[string]bool }{
		"three to two":   {set("ana", "bo", "cy"), set("ana", "bo")},
		"one to none":    {set("ana"), set()},
		"one more added": {set("ana"), set("ana", "bo")},
	} {
		if err := s.NoteDeciders(map[string]map[string]bool{risk: c.before}, map[string]map[string]bool{risk: c.after}, now); err != nil {
			t.Fatal(err)
		}
		if rm, _ := s.Settling(now); rm != nil {
			t.Fatalf("%s started the day: %+v", name, rm)
		}
	}
	if err := s.NoteDeciders(map[string]map[string]bool{risk: set("ana", "bo")}, map[string]map[string]bool{risk: set("ana")}, now); err != nil {
		t.Fatal(err)
	}
	rm, err := s.Settling(now.Add(time.Hour))
	if err != nil || rm == nil || rm.Principal != "bo" || rm.What != risk {
		t.Fatalf("two deciders to one: %+v %v", rm, err)
	}
	if why := rm.Refusal(); !strings.Contains(why, "could "+risk+" stopped being able to") {
		t.Errorf("the refusal says %q", why)
	}
	if rm.Detail()["removed_from"] != risk {
		t.Errorf("the record of a refusal does not say what was lost: %v", rm.Detail())
	}
	if err := s.NoteAdministrators(set("x"), set("x", "y"), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rm, _ := s.Settling(now.Add(2 * time.Hour)); rm == nil {
		t.Error("two administrators again ended a decider's day")
	}
	if rm, _ := s.Settling(now.Add(Settle + time.Minute)); rm != nil {
		t.Error("the day did not end")
	}
}

// A boolean said as on waits for a second administrator wherever true does:
// the value is judged as it will be stored, not as it was typed.
func TestOnWaitsForASecondAdministratorLikeTrue(t *testing.T) {
	c := config.New()
	for _, v := range []string{"true", "on", "yes", "Enabled"} {
		if second, _ := SettingNeedsSecond(c, "models.remote", v); !second {
			t.Errorf("models.remote %q went ahead without a second administrator", v)
		}
	}
	if second, _ := SettingNeedsSecond(c, "models.remote", "off"); second {
		t.Error("switching the gateway off waited for a second administrator")
	}
}

// Somebody with a way in from one administrator alone is theirs while
// another could have agreed to it, and for a day after the last other one
// was removed, or removing them would be the way round. With one
// administrator from the start, what they give counts.
func TestAWayInFromOneOfTwoAdministratorsIsTheirs(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	giver := func(pol *auth.Policy, by string, at time.Time) string {
		t.Helper()
		who, err := s.LoneGiver(pol, by, at)
		if err != nil {
			t.Fatal(err)
		}
		return who
	}
	one, two := &auth.Policy{}, &auth.Policy{}
	for pol, names := range map[*auth.Policy][]string{one: {"dana"}, two: {"dana", "lee"}} {
		for _, n := range names {
			if err := pol.Grant(auth.Binding{Principal: n, Role: auth.RoleAdmin, Resource: "/"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if giver(one, "dana", now) != "" || giver(two, "", now) != "" || giver(two, "dana", now) != "dana" {
		t.Error("alone, by two, or with another there: one of them is wrong")
	}
	if err := s.NoteAdministrators(Administrators(two), Administrators(one), now); err != nil {
		t.Fatal(err)
	}
	if giver(one, "dana", now.Add(time.Hour)) != "dana" || giver(one, "dana", now.Add(Settle+time.Hour)) != "" {
		t.Error("the day after the other administrator was removed is not kept")
	}
}
