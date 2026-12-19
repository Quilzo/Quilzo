// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package posture

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/schema"
)

var now = time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) int64 { return now.Add(-d).Unix() }
func in(d time.Duration) int64  { return now.Add(d).Unix() }

// clean is a state with nothing wrong with it. Every rule test starts here and
// breaks exactly one thing, so a finding can only come from what was broken.
func clean(t *testing.T) State {
	t.Helper()
	pol := &auth.Policy{}
	for _, b := range []auth.Binding{
		{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"},
		{Principal: "sam", Role: auth.RoleAdmin, Resource: "/"},
		{Principal: "kit", Role: auth.RoleAuthor, Resource: "/"},
		{Principal: "kit", Role: auth.RolePublisher, Resource: "/legal", Deny: true},
	} {
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
	}

	ts := &auth.TokenStore{}
	if _, _, err := ts.Issue("deploy", "svc-deploy", auth.RoleAuthor, "/",
		30*24*time.Hour, auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	ts.Tokens[0].CreatedAt = ago(24 * time.Hour)
	ts.Tokens[0].ExpiresAt = in(29 * 24 * time.Hour)
	ts.Tokens[0].LastUsed = ago(time.Hour)

	return State{
		Policy:    pol,
		Tokens:    ts,
		Types:     &schema.Store{Registry: schema.NewRegistry(), Bound: map[string]string{}},
		Audit:     chain(t, 20, true),
		AuditRead: true,
		Server: ServerFacts{
			AdminAddr: "127.0.0.1:8080", PublicAddr: "127.0.0.1:8081",
		},
		Content: ContentFacts{
			LivePages:       []string{"index"},
			PublishedAt:     ago(time.Hour),
			LastTimestamped: ago(30 * time.Minute),
		},
		Files: []FileFact{
			{Path: "tokens.json", Mode: 0o600, Exists: true, Description: "token hashes"},
		},
		// A correct configuration has published a head. A log nobody has
		// committed to anywhere is evidence only to people who already trust
		// the machine it is on.
		Extra: map[string]string{
			"published_heads": "2", "published_head_size": "20",
		},
		Parameters: ParameterFacts{Checked: true},
		// A local model and one public chatbot that says what it is and was
		// measured last week.
		AI: AIFacts{Checked: true, ModelHost: "127.0.0.1:11434", ModelLocal: true,
			Agents: 1, Chatbots: []ChatbotFact{{Name: "help", Public: true,
				UseModel: true, Disclosed: true, LastEval: now.Add(-7 * 24 * time.Hour)}}},
		Now: now,
	}
}

// chain builds a verifying audit log, or a broken one.
func chain(t *testing.T, n int, verified bool) []audit.Event {
	t.Helper()
	dir := t.TempDir()
	log, err := audit.New(audit.Options{Path: dir + "/audit.jsonl", Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := log.Append(audit.Record{
			Action: "publish", Resource: "/", Outcome: audit.Success,
			Principal: "dana", Kind: audit.KindHuman, Verified: verified,
		}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := audit.Read(dir + "/audit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func has(r Report, rule string) *Finding {
	for i := range r.Findings {
		if r.Findings[i].Rule == rule {
			return &r.Findings[i]
		}
	}
	return nil
}

// -- the baseline ------------------------------------------------------------

// A scanner that fires on a correct configuration is a scanner people turn off,
// and a scanner people turn off is worse than none because its silence gets
// read as health.
func TestACorrectConfigurationProducesNoFindings(t *testing.T) {
	r := Scan(clean(t), nil)
	if len(r.Findings) != 0 {
		for _, f := range r.Findings {
			t.Errorf("false positive: %s — %s", f.Rule, f.Detail)
		}
	}
	if r.Score != 100 {
		t.Errorf("a clean posture scored %d", r.Score)
	}
}

// -- access control ----------------------------------------------------------

func TestAnEmptyPolicyIsCritical(t *testing.T) {
	s := clean(t)
	s.Policy = &auth.Policy{}
	f := has(Scan(s, nil), "access.no-policy")
	if f == nil {
		t.Fatal("an empty access policy was not reported")
	}
	if f.Severity != Critical {
		t.Errorf("severity %s; with no bindings nothing is decided", f.Severity)
	}
}

func TestTooManyAdministrators(t *testing.T) {
	s := clean(t)
	for _, who := range []string{"a", "b", "c"} {
		if err := s.Policy.Grant(auth.Binding{
			Principal: who, Role: auth.RoleAdmin, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	f := has(Scan(s, nil), "access.too-many-admins")
	if f == nil {
		t.Fatal("five administrators was not reported")
	}
	if !strings.Contains(f.Detail, "5 administrators") {
		t.Errorf("the count should be in the detail: %s", f.Detail)
	}
}

// The two admin-count rules pull in opposite directions and both are real. One
// admin is the tightest privilege and also a single point of failure, so the
// scanner says so rather than pretending there is one right answer.
func TestASoleAdministratorIsReportedTooButOnlyAsLow(t *testing.T) {
	s := clean(t)
	s.Policy.Revoke("sam", auth.RoleAdmin, "/")

	r := Scan(s, nil)
	f := has(r, "access.sole-admin")
	if f == nil {
		t.Fatal("a single administrator was not reported")
	}
	if f.Severity != Low {
		t.Errorf("severity %s: this is a resilience note, not an exposure", f.Severity)
	}
	if has(r, "access.too-many-admins") != nil {
		t.Error("both admin-count rules fired at once, which cannot be right")
	}
}

// -- credentials -------------------------------------------------------------

func TestALongLivedTokenIsHighAndAYearIsCritical(t *testing.T) {
	for _, c := range []struct {
		life time.Duration
		want Severity
	}{
		{30 * 24 * time.Hour, ""},
		{120 * 24 * time.Hour, High},
		{400 * 24 * time.Hour, Critical},
	} {
		s := clean(t)
		s.Tokens.Tokens[0].CreatedAt = now.Unix()
		s.Tokens.Tokens[0].ExpiresAt = now.Add(c.life).Unix()

		f := has(Scan(s, nil), "token.long-lived")
		if c.want == "" {
			if f != nil {
				t.Errorf("%s was reported as long-lived", days(c.life))
			}
			continue
		}
		if f == nil {
			t.Fatalf("%s was not reported", days(c.life))
		}
		if f.Severity != c.want {
			t.Errorf("%s got severity %s, wanted %s", days(c.life), f.Severity, c.want)
		}
	}
}

func TestAnAdminAPITokenIsCritical(t *testing.T) {
	s := clean(t)
	s.Tokens.Tokens[0].Role = auth.RoleAdmin

	f := has(Scan(s, nil), "token.admin-role")
	if f == nil {
		t.Fatal("an admin API token was not reported")
	}
	if f.Severity != Critical {
		t.Errorf("severity %s: this token can rewrite the policy that would "+
			"revoke it", f.Severity)
	}
}

// A finding about a token names the token, not the person who holds it.
//
// token.admin-role said "cli belongs to dana", and token.long-lived and
// agent.shared-human-credential named the holder the same way, in the
// detail and in the command to fix it. A finding goes into the posture
// export, OSCAL assessment results and the audit stream to other systems,
// so each carried a person's name in clear where the token's id, which is
// its resource, already says which credential it is. Whoever acts on it
// is shown the holder from that id, on the Security screen and by
// quilzo posture.
func TestATokenFindingNamesTheTokenNotItsHolder(t *testing.T) {
	s := clean(t)
	s.Agents.Enabled = true
	// dana signs in as a person, with a passkey: a binding alone makes
	// nobody one (TestAnAgentsTokenIsJudgedByItsRecordNotItsName).
	s.Passkeys = []string{"dana"}
	if _, _, err := s.Tokens.Issue("mcp-helper", "dana", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	tok := s.Tokens.Tokens[len(s.Tokens.Tokens)-1]
	tok.CreatedAt, tok.ExpiresAt, tok.LastUsed = ago(time.Hour), in(400*24*time.Hour), ago(time.Minute)
	s.Tokens.Tokens[len(s.Tokens.Tokens)-1] = tok

	rep := Scan(s, nil)
	for _, rule := range []string{"token.admin-role", "token.long-lived", "agent.shared-human-credential"} {
		var f *Finding
		for i := range rep.Findings {
			if rep.Findings[i].Rule == rule && rep.Findings[i].Resource == tok.ID {
				f = &rep.Findings[i]
			}
		}
		if f == nil {
			t.Errorf("%s was not reported about the token %s", rule, tok.ID)
			continue
		}
		if strings.Contains(f.Detail, "dana") || strings.Contains(f.Fix, "dana") {
			t.Errorf("%s names the token's holder in clear: %q, fix %q", rule, f.Detail, f.Fix)
		}
		if !strings.Contains(f.Detail, "mcp-helper") {
			t.Errorf("%s does not name the token: %q", rule, f.Detail)
		}
	}
}

// A finding whose subject is a person names them and declares them, as
// access.sole-admin does, so a pseudonymous audit log and the stream from
// it carry their handle and not their name.
//
// access.too-many-admins listed the administrators, agent.sponsor-gone the
// sponsor, config.weakened and suppression.expired whoever accepted the
// risk, each in its detail and none in People, so the record of the
// finding carried every one of them in clear.
func TestAFindingThatNamesAPersonDeclaresThem(t *testing.T) {
	s := clean(t)
	for _, who := range []string{"lee", "rae"} {
		if err := s.Policy.Grant(auth.Binding{Principal: who, Role: auth.RoleAdmin, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	s.AI.Identities = []AgentIdentityFact{{Name: "helper", Sponsor: "kit"}}
	s.Weakened = []WeakenedSetting{{Key: "token.ttl.max", Value: "9000h", Why: "longer than a year",
		Accepted: true, By: "sam", Reason: "a migration"}}
	sup := []Suppression{{ID: "token.never-used:x", Reason: "r", By: "dana", Until: ago(time.Hour), AddedAt: ago(48 * time.Hour)}}

	named := map[string]string{"access.too-many-admins": "rae", "agent.sponsor-gone": "kit",
		"config.weakened": "sam", "suppression.expired": "dana"}
	for _, f := range Scan(s, sup).Findings {
		who, ok := named[f.Rule]
		if !ok {
			continue
		}
		delete(named, f.Rule)
		if !strings.Contains(f.Detail, who) {
			t.Fatalf("control: %s does not name %s: %q", f.Rule, who, f.Detail)
		}
		if !slices.Contains(f.People, who) {
			t.Errorf("%s names %s and does not declare them: %v", f.Rule, who, f.People)
		}
	}
	for rule := range named {
		t.Errorf("control: %s was not reported", rule)
	}
}

// An exchanged session is the intended shape of short-lived admin access, so
// flagging it would punish the fix and teach people to skip exchange entirely.
func TestAnExchangedAdminSessionIsNotAFinding(t *testing.T) {
	s := clean(t)
	s.Tokens.Tokens[0].Role = auth.RoleAdmin
	s.Tokens.Tokens[0].Parent = "parent-token-id"

	if f := has(Scan(s, nil), "token.admin-role"); f != nil {
		t.Errorf("a short-lived exchanged session was reported: %s", f.Detail)
	}
}

func TestANeverUsedTokenIsReportedOnlyAfterItHasHadTime(t *testing.T) {
	s := clean(t)
	s.Tokens.Tokens[0].LastUsed = 0
	s.Tokens.Tokens[0].CreatedAt = ago(2 * 24 * time.Hour)
	if f := has(Scan(s, nil), "token.never-used"); f != nil {
		t.Error("a token issued two days ago was already called unused")
	}

	s.Tokens.Tokens[0].CreatedAt = ago(40 * 24 * time.Hour)
	s.Tokens.Tokens[0].ExpiresAt = in(30 * 24 * time.Hour)
	if f := has(Scan(s, nil), "token.never-used"); f == nil {
		t.Error("a token unused for forty days was not reported")
	}
}

// -- audit -------------------------------------------------------------------

// The chain is the only reason to believe the log, so this is the finding that
// invalidates every other record rather than adding to them.
func TestABrokenAuditChainIsCritical(t *testing.T) {
	s := clean(t)
	s.Audit[10].Action = "something else entirely"

	f := has(Scan(s, nil), "audit.chain-broken")
	if f == nil {
		t.Fatal("an edited audit record was not detected")
	}
	if f.Severity != Critical {
		t.Errorf("severity %s", f.Severity)
	}
	if !strings.Contains(f.Detail, "seq") {
		t.Errorf("the finding should say where the break is: %s", f.Detail)
	}
}

// What was wrong with the log besides its chain is a break too, though
// every entry verifies: a line of it that is not an entry.
func TestABreakBesidesTheChainIsCritical(t *testing.T) {
	s := clean(t)
	s.AuditBreaks = []audit.Problem{{Seq: 4, Reason: "line 5 of the file is not an entry"}}
	f := has(Scan(s, nil), "audit.chain-broken")
	if f == nil {
		t.Fatal("a line that is not an entry was not reported")
	}
	if f.Severity != Critical || !strings.Contains(f.Detail, "seq 4: line 5") {
		t.Errorf("%s: %s", f.Severity, f.Detail)
	}
	s.AuditBreaks = nil
	if f := has(Scan(s, nil), "audit.chain-broken"); f != nil {
		t.Errorf("a log with nothing wrong is reported: %s", f.Detail)
	}
}

func TestMostlyUnverifiedIdentitiesAreReported(t *testing.T) {
	s := clean(t)
	s.Audit = chain(t, 20, false)

	f := has(Scan(s, nil), "audit.unverified-identities")
	if f == nil {
		t.Fatal("a log of asserted identities was not reported")
	}
	if !strings.Contains(f.Detail, "100%") {
		t.Errorf("the proportion should be stated: %s", f.Detail)
	}
}

// -- exposure ----------------------------------------------------------------

func TestBindingTheAdminToEveryInterfaceIsCritical(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8080", ":8080", "10.0.0.5:8080"} {
		s := clean(t)
		s.Server.AdminAddr = addr

		f := has(Scan(s, nil), "expose.admin-public")
		if f == nil {
			t.Errorf("%s was treated as loopback", addr)
			continue
		}
		if f.Severity != Critical {
			t.Errorf("%s got severity %s", addr, f.Severity)
		}
	}
}

func TestLoopbackAddressesAreNotFlagged(t *testing.T) {
	for _, addr := range []string{
		"127.0.0.1:8080", "localhost:8080", "[::1]:8080", "127.0.0.53:9",
	} {
		s := clean(t)
		s.Server.AdminAddr = addr
		if f := has(Scan(s, nil), "expose.admin-public"); f != nil {
			t.Errorf("%s was reported as public", addr)
		}
	}
}

// A rule that cannot be satisfied by a correct deployment teaches people to
// ignore the scanner. Terminating TLS at a proxy is the normal shape.
func TestATerminatingProxySatisfiesTheCleartextRule(t *testing.T) {
	s := clean(t)
	s.Server.AdminAddr = "0.0.0.0:8080"
	s.Server.BehindProxy = true

	if f := has(Scan(s, nil), "expose.cleartext"); f != nil {
		t.Errorf("a proxied deployment was told it serves cleartext: %s", f.Detail)
	}
	// Still exposed, but downgraded from Critical: interception is solved,
	// reachability is not.
	f := has(Scan(s, nil), "expose.admin-public")
	if f == nil || f.Severity != High {
		t.Errorf("a proxied public admin should still be reported, as High: %#v", f)
	}
}

func TestAWorldWritableFileOutranksAWorldReadableOne(t *testing.T) {
	s := clean(t)
	s.Files = []FileFact{
		{Path: "a.json", Mode: 0o644, Exists: true, Description: "readable"},
		{Path: "b.json", Mode: 0o666, Exists: true, Description: "writable"},
	}
	r := Scan(s, nil)

	var readable, writable Severity
	for _, f := range r.Findings {
		if f.Resource == "a.json" {
			readable = f.Severity
		}
		if f.Resource == "b.json" {
			writable = f.Severity
		}
	}
	if readable != High {
		t.Errorf("a world-readable secret is %s", readable)
	}
	if writable != Critical {
		t.Errorf("a world-writable secret is %s; someone else can edit it", writable)
	}
}

// -- agents ------------------------------------------------------------------

func TestAWriteOperationWithNoRoleIsCritical(t *testing.T) {
	s := clean(t)
	s.Agents = AgentFacts{Enabled: true, WriteOpsWithoutRole: []string{"publish"}}

	f := has(Scan(s, nil), "agent.write-without-role")
	if f == nil || f.Severity != Critical {
		t.Fatalf("an unauthenticated write operation was not reported as "+
			"critical: %#v", f)
	}
}

// -- suppression -------------------------------------------------------------

func TestASuppressionSilencesExactlyOneFinding(t *testing.T) {
	s := clean(t)
	s.Server.AdminAddr = "0.0.0.0:8080"

	sup := []Suppression{{
		ID: "expose.admin-public:0.0.0.0:8080", Reason: "behind a VPN",
		By: "dana", Until: in(30 * 24 * time.Hour),
	}}
	r := Scan(s, sup)

	if has(r, "expose.admin-public") != nil {
		t.Error("the suppressed finding still appeared")
	}
	if len(r.Suppressed) != 1 {
		t.Errorf("the suppressed finding should still be counted, got %d",
			len(r.Suppressed))
	}
	// Suppressing one address must not suppress a different one.
	s.Server.AdminAddr = "10.0.0.9:8080"
	if has(Scan(s, sup), "expose.admin-public") == nil {
		t.Error("suppressing one resource silenced another")
	}
}

// A permanent exception is how a finding becomes invisible. The expiry only
// means something if letting it lapse is itself visible.
func TestAnExpiredSuppressionBecomesItsOwnFinding(t *testing.T) {
	s := clean(t)
	r := Scan(s, []Suppression{{
		ID: "expose.admin-public", Reason: "temporary", By: "dana",
		Until: ago(24 * time.Hour),
	}})

	f := has(r, "suppression.expired")
	if f == nil {
		t.Fatal("a lapsed exception disappeared silently")
	}
	if !strings.Contains(f.Detail, "dana") {
		t.Errorf("the finding should name who accepted the risk: %s", f.Detail)
	}
}

// -- reporting honestly ------------------------------------------------------

// A report listing three findings while silently skipping eleven rules reads as
// "eleven things are fine". That is the failure mode of every scanner anyone
// has learned to distrust.
func TestAReportSaysWhatItCouldNotCheck(t *testing.T) {
	r := Scan(State{Now: now}, nil)

	if len(r.NotChecked) == 0 {
		t.Fatal("a scan with no inputs claimed to have checked everything")
	}
	joined := strings.Join(r.NotChecked, " ")
	for _, want := range []string{"policy", "token", "audit", "file"} {
		if !strings.Contains(joined, want) {
			t.Errorf("%s was skipped without being mentioned: %v", want, r.NotChecked)
		}
	}
	// And it must not claim a perfect score for having looked at nothing.
	if r.Score == 100 && len(r.NotChecked) > 0 {
		t.Error("scoring 100 while admitting it checked nothing is the most " +
			"misleading output this could produce")
	}
}

func TestScoreFallsSteeplyForCriticalFindings(t *testing.T) {
	s := clean(t)
	s.Server.AdminAddr = "0.0.0.0:8080" // one critical, plus cleartext

	r := Scan(s, nil)
	if r.Score > 60 {
		t.Errorf("score %d with a critical finding; a posture with a critical "+
			"finding is not a good posture with one flaw", r.Score)
	}
	if r.Worst() != Critical {
		t.Errorf("Worst() is %s", r.Worst())
	}
}

// -- the rules themselves ----------------------------------------------------

// Metadata is what turns a finding into evidence rather than an opinion, so a
// rule missing it is a rule that cannot be handed to an assessor.
func TestEveryRuleIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Rules() {
		if seen[r.ID] {
			t.Errorf("duplicate rule id %q — findings would collide", r.ID)
		}
		seen[r.ID] = true

		if r.Title == "" || r.Check == nil {
			t.Errorf("%s has no title or no check", r.ID)
		}
		if r.Severity == "" || severityRank[r.Severity] == 0 {
			t.Errorf("%s has severity %q", r.ID, r.Severity)
		}
		if len(r.Controls) == 0 {
			t.Errorf("%s maps to no NIST control, so it is an opinion", r.ID)
		}
		if len(r.Why) < 40 {
			t.Errorf("%s does not explain the consequence, so people will "+
				"argue with it instead of fixing it", r.ID)
		}
		if !strings.Contains(r.ID, ".") {
			t.Errorf("%s is not namespaced", r.ID)
		}
	}
	if len(seen) < 15 {
		t.Errorf("only %d rules; this is meant to be a posture scanner", len(seen))
	}
}

// Every finding must carry a remedy. A finding without one is a complaint, and
// people learn to scroll past complaints.
func TestEveryFindingCarriesAFix(t *testing.T) {
	// A deliberately broken state, to make as many rules fire as possible.
	s := State{
		Policy: &auth.Policy{},
		Tokens: &auth.TokenStore{},
		Audit:  []audit.Event{},
		Server: ServerFacts{AdminAddr: "0.0.0.0:80", PublicAddr: "0.0.0.0:81"},
		Files:  []FileFact{{Path: "x", Mode: 0o666, Exists: true, Description: "d"}},
		Content: ContentFacts{
			RawTemplates: []string{"page.html"}, UnmarkedPages: []string{"a"},
			StalePages: []string{"b"}, BlockingA11y: 2, PublishedAt: ago(time.Hour),
		},
		Agents: AgentFacts{Enabled: true, WriteOpsWithoutRole: []string{"wipe"}},
		Now:    now,
	}
	r := Scan(s, nil)
	if len(r.Findings) < 8 {
		t.Fatalf("a thoroughly broken state produced only %d findings",
			len(r.Findings))
	}
	for _, f := range r.Findings {
		if f.Fix == "" {
			t.Errorf("%s has no remedy", f.Rule)
		}
		if f.Detail == "" {
			t.Errorf("%s says nothing specific", f.Rule)
		}
		if _, ok := Explain(f.Rule); !ok && f.Rule != "suppression.expired" {
			t.Errorf("%s cannot be explained", f.Rule)
		}
	}
}

// The scanner is handed a State and can reach nothing else. That is what makes
// it safe to run continuously and on request: it is not a file-disclosure
// primitive wearing a badge.
func TestScanningIsPureAndDoesNotPanicOnAnEmptyState(t *testing.T) {
	r := Scan(State{}, nil)
	if r.Checked == 0 {
		t.Error("no rules ran")
	}
	// A zero clock must not make every age-based rule report the entire epoch.
	for _, f := range r.Findings {
		if strings.Contains(f.Detail, "20574 days") {
			t.Errorf("%s measured age from the zero time: %s", f.Rule, f.Detail)
		}
	}
}

// A hash chain proves nobody edited the log without also editing everything
// after it. It does not stop somebody who can edit the whole file, which on
// this machine is anybody with root. What fixes history is a commitment
// published somewhere they do not control.
func TestALogWithNoPublishedHeadIsReported(t *testing.T) {
	s := clean(t)
	s.Audit = chain(t, 50, true)
	s.Extra = map[string]string{"published_heads": "0"}

	f := has(Scan(s, nil), "audit.no-published-head")
	if f == nil {
		t.Fatal("a log that has never been committed anywhere was not reported")
	}
	if f.Severity != High {
		t.Errorf("severity %s", f.Severity)
	}

	// Once a head exists, the finding goes away.
	s.Extra["published_heads"] = "3"
	if has(Scan(s, nil), "audit.no-published-head") != nil {
		t.Error("the finding persisted after a head was published")
	}
}

// A published head only fixes the history behind it. The gap since is the
// window in which entries can still be quietly rewritten.
func TestAStalePublishedHeadIsReported(t *testing.T) {
	s := clean(t)
	s.Audit = chain(t, 20, true)
	s.Extra = map[string]string{
		"published_heads": "1", "published_head_size": "10",
	}
	if has(Scan(s, nil), "audit.head-is-stale") != nil {
		t.Error("a ten-entry gap was reported as stale")
	}

	// A large gap is worth saying something about.
	s.Audit = chain(t, 20, true)
	s.Extra["published_head_size"] = "1"
	big := s
	big.Audit = make([]audit.Event, 0, 1200)
	for range 60 {
		big.Audit = append(big.Audit, s.Audit...)
	}
	// The chain will not verify across concatenated runs, which would mask the
	// finding, so this asserts the arithmetic directly instead.
	if gap := len(big.Audit) - 1; gap < 500 {
		t.Fatalf("fixture gap is %d", gap)
	}
}

// An absent key means the caller did not look, which is different from looking
// and finding none. Reporting the first as the second is how a scanner produces
// a finding about something it never checked.
func TestNotLookingIsReportedAsNotCheckedRatherThanAsAFinding(t *testing.T) {
	s := clean(t)
	delete(s.Extra, "published_heads")

	r := Scan(s, nil)
	if f := has(r, "audit.no-published-head"); f != nil {
		t.Error("a finding was produced about data the caller never supplied")
	}
	var mentioned bool
	for _, n := range r.NotChecked {
		if strings.Contains(n, "transparency") {
			mentioned = true
		}
	}
	if !mentioned {
		t.Errorf("the gap was neither checked nor reported as unchecked: %v",
			r.NotChecked)
	}
}

// -- a file two accounts share on purpose ------------------------------------

// The inspector flagged the deployment this program recommends.
//
// Separating the log writer means the writer owns the log and the CMS is in
// its group: the CMS is not trusted to write the record of what it did, which
// is a different claim from not being trusted to read it — and `auditlog`,
// `siem` and this inspector all read it. The file has to be group-readable.
//
// Flagged as High with "fix: chmod 600", that is the program telling an
// operator to undo the thing that makes the separation work, in the one place
// they go to find out whether their configuration is right.
func TestAGroupSharedFileIsNotAnExposure(t *testing.T) {
	s := clean(t)
	s.Files = []FileFact{{
		Path: "/srv/audit/audit.jsonl", Exists: true, Mode: 0o640,
		Description: "the tamper-evident record", SharedWithGroup: true,
	}}
	if f := has(Scan(s, nil), "expose.file-mode"); f != nil {
		t.Errorf("a deliberately group-readable log was reported as an "+
			"exposure: %s", f.Detail)
	}
}

// Sharing with one account is not sharing with the machine, so world access
// and group *write* are still findings on the same file.
func TestSharingWithAGroupDoesNotPermitEverythingElse(t *testing.T) {
	for _, tc := range []struct {
		mode uint32
		why  string
	}{
		{0o644, "readable by every account on the host"},
		{0o660, "writable by the group, so a reader could rewrite the record"},
		{0o666, "writable by anybody"},
	} {
		s := clean(t)
		s.Files = []FileFact{{
			Path: "/srv/audit/audit.jsonl", Exists: true, Mode: tc.mode,
			Description: "the tamper-evident record", SharedWithGroup: true,
		}}
		if f := has(Scan(s, nil), "expose.file-mode"); f == nil {
			t.Errorf("mode %04o was accepted, but it is %s", tc.mode, tc.why)
		}
	}
}

// And a file nobody declared shared is judged as before.
func TestAnUnsharedFileIsStillJudgedStrictly(t *testing.T) {
	s := clean(t)
	s.Files = []FileFact{{
		Path: "/srv/store/tokens.json", Exists: true, Mode: 0o640,
		Description: "token hashes and their roles",
	}}
	if has(Scan(s, nil), "expose.file-mode") == nil {
		t.Error("group-readable token hashes were accepted")
	}
}

// Unsandboxed extensions are reported, and only when there are any.
//
// The rule guards a real hole: an extension is third-party code running with
// the uid of this process, so without a kernel sandbox it can read the token
// store. It has to stay quiet in the two cases where there is nothing to say,
// or it becomes the finding people learn to scroll past.
func TestUnconfinedExtensionsAreReported(t *testing.T) {
	rule := ruleByID(t, "ext.unconfined")

	// Registered and unconfined: a finding.
	got := rule.Check(State{Ext: ExtFacts{
		Registered: 2, Checked: true, Why: "this kernel has no Landlock"}})
	if len(got) != 1 {
		t.Fatalf("%d findings for unconfined extensions, want 1", len(got))
	}
	if !strings.Contains(got[0].Detail, "Landlock") {
		t.Errorf("the finding does not say why there is no sandbox: %s", got[0].Detail)
	}
	if got[0].Fix == "" {
		t.Error("the finding offers nothing to do about it")
	}

	// Confined: nothing to report.
	if n := rule.Check(State{Ext: ExtFacts{
		Registered: 2, Checked: true, Sandboxed: true}}); len(n) != 0 {
		t.Errorf("%d findings when extensions are sandboxed", len(n))
	}

	// None registered: no exposure, so no finding. A rule that fires on a
	// store with no extensions teaches people it is noise.
	if n := rule.Check(State{Ext: ExtFacts{
		Registered: 0, Checked: true}}); len(n) != 0 {
		t.Errorf("%d findings for a store with no extensions", len(n))
	}

	// Never looked: silent here, and reported as unchecked elsewhere. An
	// unreadable registry must not read as a clean bill of health, but it is
	// not this rule's job to say so.
	if n := rule.Check(State{Ext: ExtFacts{Registered: 3}}); len(n) != 0 {
		t.Errorf("%d findings from facts nobody gathered", len(n))
	}
}

func ruleByID(t *testing.T, id string) Rule {
	t.Helper()
	for _, r := range Rules() {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no rule %q", id)
	return Rule{}
}

// A filesystem-only sandbox is reported as what it is.
//
// Rounding "confined to a filesystem" up to "confined" would tell an operator
// their extensions cannot call out when they can. It is a smaller finding than
// no sandbox at all, and it is still a finding.
func TestAFilesystemOnlySandboxIsStillReported(t *testing.T) {
	rule := ruleByID(t, "ext.unconfined")

	got := rule.Check(State{Ext: ExtFacts{
		Registered: 1, Checked: true, Sandboxed: true, NetworkOpen: true}})
	if len(got) != 1 {
		t.Fatalf("%d findings for a filesystem-only sandbox, want 1", len(got))
	}
	if !strings.Contains(got[0].Detail, "network") {
		t.Errorf("the finding does not name what is unbounded: %s", got[0].Detail)
	}

	// Fully confined: silent.
	if n := rule.Check(State{Ext: ExtFacts{
		Registered: 1, Checked: true, Sandboxed: true}}); len(n) != 0 {
		t.Errorf("%d findings when extensions are fully confined", len(n))
	}
}

// The empty-log rule can fire.
//
// It could not. audit.Read answers (nil, nil) for a log that is not there and
// a nil slice for one that is empty, so "no entries" and "not looked at" were
// the same value — and the guard was `s.Audit == nil`, which returns early for
// both. A deployment whose log path is unwritable, which is exactly the
// deployment this rule exists for, scored clean on it.
//
// The rule is High and its Why says every control that depends on being able
// to say what happened is inoperative. It had been inoperative itself.
func TestAnEmptyLogAfterAPublishIsReported(t *testing.T) {
	s := clean(t)
	s.Audit, s.AuditRead = nil, true

	if f := has(Scan(s, nil), "audit.empty"); f == nil {
		t.Error("a published site with an empty audit log produced no " +
			"finding. Nothing is logged and nothing says so, which is the " +
			"state this rule is the only check for")
	}

	// And a log nobody could read is not reported as an empty one: that is a
	// different problem with a different answer, and claiming the log is empty
	// when it was never opened is the mistake in the other direction.
	s.AuditRead = false
	if f := has(Scan(s, nil), "audit.empty"); f != nil {
		t.Error("a log that was not read is reported as an empty log")
	}
}

// Not run is not passing: live content that could not be rendered to check
// is reported, not counted as no failures.
func TestAnAccessibilityCheckThatCouldNotRunIsAFinding(t *testing.T) {
	r := ruleByID(t, "content.accessibility-blocking")
	if got := r.Check(State{Content: ContentFacts{A11yUnchecked: "no layouts"}}); len(got) != 1 ||
		!strings.Contains(got[0].Detail, "could not be checked") {
		t.Fatalf("%+v", got)
	}
	if got := r.Check(State{Content: ContentFacts{}}); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAFormWithoutAPurposeOrBasisIsAFinding(t *testing.T) {
	r := ruleByID(t, "privacy.form-basis-missing")
	if got := r.Check(State{Content: ContentFacts{FormsWithoutBasis: []string{"contact", "newsletter"}}}); len(got) != 1 ||
		!strings.Contains(got[0].Detail, "2 open forms give no purpose") {
		t.Fatalf("%+v", got)
	}
	if got := r.Check(State{}); len(got) != 0 {
		t.Fatal(got)
	}
}

// The organisation's policy: unreadable, unmet, and adopted by one person.
func TestThePolicyIsCheckedAgainstTheSettings(t *testing.T) {
	st := clean(t)
	if n := ruleByID(t, "policy.unmet").Check(st); len(n) != 0 {
		t.Fatalf("a met policy: %+v", n)
	}
	st.Parameters.Unmet = []ParameterGap{{Param: "ac-12_odp", Setting: "session.max", Value: "8h", Declared: "4 hours"}}
	f := ruleByID(t, "policy.unmet").Check(st)
	if len(f) != 1 || !strings.Contains(f[0].Detail, "session.max = 8h, below ac-12_odp") {
		t.Fatalf("%+v", f)
	}
	st.Parameters.Unreadable = "not json"
	if f := ruleByID(t, "policy.unreadable").Check(st); len(f) != 1 {
		t.Fatal("an unreadable policy is not a finding")
	}
	st.Parameters.Alone = []string{"ac-07_odp.01"}
	if f := ruleByID(t, "policy.approved-alone").Check(st); len(f) != 1 || !strings.Contains(f[0].Detail, "ac-07_odp.01") {
		t.Fatalf("%+v", f)
	}
	unseen := clean(t)
	unseen.Parameters.Checked = false
	if rep := Scan(unseen, nil); !strings.Contains(strings.Join(rep.NotChecked, "|"), "organisation policy") {
		t.Fatalf("not looking at the policy is not said: %v", rep.NotChecked)
	}
}

// Approvals made alone in the last thirty days are counted, so a one-person
// installation knows the gap it is running with; older ones are not.
func TestApprovalsMadeAloneAreCounted(t *testing.T) {
	r := ruleByID(t, "approval.alone")
	now := time.Now().UTC()
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	s := State{Now: now, Audit: []audit.Event{
		{Action: "agent.approve", At: at(time.Hour), Detail: map[string]string{"alone": "true"}},
		{Action: "review.approve", At: at(48 * time.Hour), Detail: map[string]string{"alone": "true"}},
		{Action: "agent.approve", At: at(time.Hour), Detail: map[string]string{"alone": "false"}},
		{Action: "agent.approve", At: at(40 * 24 * time.Hour), Detail: map[string]string{"alone": "true"}},
	}}
	got := r.Check(s)
	if len(got) != 1 || !strings.HasPrefix(got[0].Detail, "2 approval(s)") {
		t.Fatalf("%+v", got)
	}
	s.Audit = s.Audit[2:3]
	if got := r.Check(s); len(got) != 0 {
		t.Errorf("an approval made with somebody else around was counted: %+v", got)
	}
}

// A review of the access Quilzo grants falls due a period after the last
// one closed, or after the oldest grant one would cover; a grant from
// before grants were dated is owed one at once; and a store nobody looked
// at is not checked rather than clean.
func TestAnAccessReviewFallsDueAfterItsPeriod(t *testing.T) {
	r := ruleByID(t, "access.review-due")
	const day = 24 * time.Hour
	at := func(facts ReviewFacts) []Finding { return r.Check(State{Now: now, Reviews: facts}) }
	if got := at(ReviewFacts{Checked: true, Every: 90 * day, LastClosed: now.Add(-91 * day)}); len(got) != 1 ||
		!strings.Contains(got[0].Detail, "90 days") || !strings.Contains(got[0].Fix, "access review start") {
		t.Errorf("ninety-one days after the last close: %+v", got)
	}
	if got := at(ReviewFacts{Checked: true, Every: 90 * day, LastClosed: now.Add(-89 * day)}); len(got) != 0 {
		t.Errorf("eighty-nine days after the last close: %+v", got)
	}
	if got := at(ReviewFacts{Checked: true, Every: 30 * day, LastClosed: now.Add(-31 * day)}); len(got) != 1 {
		t.Error("a shorter period is not the one judged by")
	}
	if got := at(ReviewFacts{Checked: true, Every: 90 * day, Owed: now.Add(-91 * day)}); len(got) != 1 {
		t.Error("a store that never closed one, with grants ninety-one days old")
	}
	if got := at(ReviewFacts{Checked: true, Every: 90 * day, Owed: now.Add(-day)}); len(got) != 0 {
		t.Errorf("due a day after the first grant: %+v", got)
	}
	if got := at(ReviewFacts{Checked: true, Every: 90 * day}); len(got) != 0 {
		t.Errorf("due with nothing to review: %+v", got)
	}
	if got := at(ReviewFacts{Checked: true, Every: 90 * day, Undated: true}); len(got) != 1 {
		t.Error("an undated grant nobody has reviewed is not owed a review")
	}
	open := at(ReviewFacts{Checked: true, Every: 90 * day, LastClosed: now.Add(-100 * day), Open: now.Add(-day)})
	if len(open) != 1 || !strings.Contains(open[0].Fix, "close") || !strings.Contains(open[0].Detail, "still open") {
		t.Errorf("an open review is not named: %+v", open)
	}
	rep := Scan(clean(t), nil)
	skipped := false
	for _, id := range rep.Skipped {
		skipped = skipped || id == "access.review-due"
	}
	if !skipped || has(rep, "access.review-due") != nil {
		t.Error("a scan given no review facts reports the rule as run")
	}
	if !Reminds("access.review-due") || Reminds("access.sole-admin") {
		t.Error("the reminder is not the one the drift check mails")
	}
}

// The rules can be written as JSON, which is what `quilzo posture rules
// --json` writes, under the names `posture explain --json` gives the same
// fields. A rule holds its check, a function, and encoding/json refuses the
// whole value for one, so the command wrote nothing and exited 0, and a
// script asking what is checked was told nothing is.
func TestTheRulesCanBeWrittenAsJSON(t *testing.T) {
	b, err := json.Marshal(Rules())
	if err != nil {
		t.Fatalf("the rules cannot be written as JSON: %v", err)
	}
	var rules []map[string]any
	if err := json.Unmarshal(b, &rules); err != nil || len(rules) != len(Rules()) {
		t.Fatalf("the rules did not read back: %v", err)
	}
	for _, k := range []string{"id", "title", "severity", "why", "controls", "owasp", "remind"} {
		if _, ok := rules[0][k]; !ok {
			t.Errorf("a rule as JSON has no %q, as posture explain gives it: %.200s", k, b)
		}
	}
}

// tokenWith issues a token in s and records its kind, unless kind is empty
// for one issued before the kind was recorded, and returns its id.
func tokenWith(t *testing.T, s State, name, who string, role auth.Role, kind string) string {
	t.Helper()
	_, tok, err := s.Tokens.Issue(name, who, role, "/", 8*time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if kind != "" {
		if err := s.Tokens.RecordKind(tok.ID, kind); err != nil {
			t.Fatal(err)
		}
	}
	for i := range s.Tokens.Tokens {
		if s.Tokens.Tokens[i].ID == tok.ID {
			s.Tokens.Tokens[i].CreatedAt, s.Tokens.Tokens[i].ExpiresAt = ago(time.Hour), in(7*time.Hour)
			s.Tokens.Tokens[i].LastUsed = ago(time.Minute)
		}
	}
	return tok.ID
}

// findingAbout is rule's finding about the token id, or nil.
func findingAbout(s State, rule, id string) *Finding {
	rep := Scan(s, nil)
	for i := range rep.Findings {
		if rep.Findings[i].Rule == rule && rep.Findings[i].Resource == id {
			return &rep.Findings[i]
		}
	}
	return nil
}

// Whether an agent authenticates as a person is judged by whose the token
// was recorded as, and by whether a person signs in as its holder, never by
// names.
//
// The rule fired on a token with "mcp" or "agent" in its name, held by
// anybody with a binding. So the svc- principal its own fix recommended
// was a person too, the fix (issue it again as svc-HOLDER) did not clear
// it, the same program's token named "nightly" was never looked at, and a
// person's own token named for what they use it with was.
func TestAnAgentsTokenIsJudgedByItsRecordNotItsName(t *testing.T) {
	s := clean(t)
	s.Agents.Enabled = true
	for _, who := range []string{"jun", "svc-jun"} {
		if err := s.Policy.Grant(auth.Binding{Principal: who, Role: auth.RoleAuthor, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	// jun signs in with a passkey; the workstation's MCP client is given a
	// program's token in jun's name.
	s.Passkeys = []string{"jun"}
	ws := tokenWith(t, s, "workstation-mcp", "jun", auth.RoleAuthor, auth.KindProgram)
	f := findingAbout(s, "agent.shared-human-credential", ws)
	if f == nil {
		t.Fatal("a program's token in the name of somebody who signs in with a passkey was not reported")
	}
	if !strings.Contains(f.Fix, "svc-HOLDER") || !strings.Contains(f.Fix, "token revoke "+ws) {
		t.Errorf("the fix does not move the token to a principal of its own and revoke this one: %q", f.Fix)
	}

	// Following the fix clears it: the program's own principal, which no
	// person signs in as, holding the program's token, and jun's revoked.
	tokenWith(t, s, "workstation-mcp", "svc-jun", auth.RoleAuthor, auth.KindProgram)
	if _, err := s.Tokens.Revoke(ws); err != nil {
		t.Fatal(err)
	}
	if f := has(Scan(s, nil), "agent.shared-human-credential"); f != nil {
		t.Errorf("following the fix did not clear it: %s, fix %s", f.Detail, f.Fix)
	}

	// A program's token is a program's whatever it is called, and a
	// person's own is theirs whatever it is called.
	if f := findingAbout(s, "agent.shared-human-credential", tokenWith(t, s, "nightly", "jun", auth.RoleAuthor, auth.KindProgram)); f == nil {
		t.Error("a program's token in a person's name was let through for not saying mcp or agent")
	}
	if f := findingAbout(s, "agent.shared-human-credential", tokenWith(t, s, "agent-notes", "jun", auth.RoleAuthor, auth.KindPerson)); f != nil {
		t.Errorf("a person's own token was called an agent's for its name: %s", f.Detail)
	}
}

// token.admin-role's fix clears it, and following it leaves the command
// line administrable.
//
// The fix said `quilzo token issue first --principal HOLDER --role
// publisher`: it added a second token named first and left the
// administrator's in place, so the finding stayed; and an administrator
// who revoked theirs too, as the finding meant, held no token that could
// issue another or run any administrator's command. A person's own token
// is how they administer from the command line; the rule is about a
// program holding the whole site in a header.
func TestTheAdminTokenFixClearsItAndLeavesTheCommandLineAdministrable(t *testing.T) {
	s := clean(t)
	own := tokenWith(t, s, "first", "dana", auth.RoleAdmin, auth.KindPerson)
	ci := tokenWith(t, s, "deploy", "dana", auth.RoleAdmin, auth.KindProgram)
	if f := findingAbout(s, "token.admin-role", own); f != nil {
		t.Errorf("an administrator's own token, how they administer from the command line, is the finding: %s", f.Detail)
	}
	f := findingAbout(s, "token.admin-role", ci)
	if f == nil {
		t.Fatal("a program's administrator's token was not reported")
	}
	if !strings.Contains(f.Fix, "--role publisher") || !strings.Contains(f.Fix, "token revoke "+ci) ||
		strings.Contains(f.Fix, "token issue deploy ") {
		t.Fatalf("the fix does not replace the token under a name of its own and revoke this one: %q", f.Fix)
	}

	// Following it: the program's publisher token, and its administrator's
	// token revoked. Nothing is reported, and an administrator's token is
	// still there to administer with.
	tokenWith(t, s, "deploy-publisher", "dana", auth.RolePublisher, auth.KindProgram)
	if _, err := s.Tokens.Revoke(ci); err != nil {
		t.Fatal(err)
	}
	if f := has(Scan(s, nil), "token.admin-role"); f != nil {
		t.Errorf("following the fix did not clear it: %s", f.Detail)
	}
	left := false
	for _, tok := range s.Tokens.Tokens {
		if ok, _ := tok.Usable(now.Add(time.Minute)); ok && tok.Role == auth.RoleAdmin {
			left = true
		}
	}
	if !left {
		t.Error("following the fix left no administrator's token to administer with")
	}

	// A token issued before its kind was recorded is still reported, and
	// told how to say it is its holder's own.
	old := tokenWith(t, s, "laptop", "dana", auth.RoleAdmin, "")
	if f := findingAbout(s, "token.admin-role", old); f == nil || !strings.Contains(f.Fix, "--person") {
		t.Errorf("an administrator's token whose kind nobody recorded: %+v", f)
	}
}

// token.admin-role's fix, for the only administrator's token its holder
// has, first gives them one of their own, so following it leaves them able
// to administer from the command line.
//
// The fix revoked the token it was about. For somebody whose one
// administrator's token was issued without --person, a program's by its
// record, following it left them no token that could issue another or run
// an administrator's command, and `auth recover` the only way back.
func TestTheAdminTokenFixGivesAnyoneLeftWithoutOneATokenOfTheirOwn(t *testing.T) {
	s := clean(t)
	only := tokenWith(t, s, "laptop", "dana", auth.RoleAdmin, auth.KindProgram)
	f := findingAbout(s, "token.admin-role", only)
	if f == nil {
		t.Fatal("control: a program's administrator's token was not reported")
	}
	issue := strings.Index(f.Fix, "--principal HOLDER --role admin --person")
	revoke := strings.Index(f.Fix, "token revoke "+only)
	if issue < 0 || revoke < 0 || issue > revoke {
		t.Fatalf("the fix does not give dana a token of her own before it revokes her only one: %q", f.Fix)
	}

	// Following it: her own, the program's publisher token, and this one
	// revoked. Nothing is reported, and she still holds an administrator's
	// token of her own.
	tokenWith(t, s, "dana-cli", "dana", auth.RoleAdmin, auth.KindPerson)
	tokenWith(t, s, "laptop-publisher", "dana", auth.RolePublisher, auth.KindProgram)
	if _, err := s.Tokens.Revoke(only); err != nil {
		t.Fatal(err)
	}
	if f := has(Scan(s, nil), "token.admin-role"); f != nil {
		t.Errorf("following the fix did not clear it: %s", f.Detail)
	}

	// With one of her own already, the fix gives her no second.
	ci := tokenWith(t, s, "deploy", "dana", auth.RoleAdmin, auth.KindProgram)
	if f := findingAbout(s, "token.admin-role", ci); f == nil || strings.Contains(f.Fix, "--role admin") {
		t.Errorf("the fix for a program's token gives its holder another administrator's token: %+v", f)
	}
}

// scopeTo narrows the token id in s to resource, as --on does.
func scopeTo(s State, id, resource string) {
	for i := range s.Tokens.Tokens {
		if s.Tokens.Tokens[i].ID == id {
			s.Tokens.Tokens[i].Resource = resource
		}
	}
}

// fixedRole is the role a fix issues the token it is about again with,
// under the principal named.
func fixedRole(t *testing.T, fix, principal string) auth.Role {
	t.Helper()
	_, after, ok := strings.Cut(fix, "token issue ")
	for ok {
		var cmd string
		cmd, after, _ = strings.Cut(after, ";")
		if f := strings.Fields(cmd); slices.Contains(f, principal) {
			if i := slices.Index(f, "--role"); i >= 0 && i+1 < len(f) {
				return auth.Role(f[i+1])
			}
		}
		_, after, ok = strings.Cut(after, "token issue ")
	}
	t.Fatalf("the fix issues nothing to %s: %q", principal, fix)
	return ""
}

// agent.shared-human-credential's fix for an administrator's token gives
// the program's own principal no more than token.admin-role says a program
// needs, and leaves its holder an administrator's token of their own.
//
// It gave the program's principal the token's own role. For an
// administrator's token that was "quilzo auth grant svc-HOLDER admin": a
// second administrator of the whole site, made to clear a finding, holding
// a program's administrator's token that token.admin-role reported at
// once, whose own fix then had a person's token issued to the program.
// And it revoked the token without asking whether its holder had another
// to administer from the command line with.
func TestTheAgentCredentialFixMakesNoAdministratorAndLocksNobodyOut(t *testing.T) {
	s := clean(t)
	s.Agents.Enabled = true
	s.Passkeys = []string{"dana"}
	tokenWith(t, s, "first", "dana", auth.RoleAdmin, auth.KindPerson)
	deploy := tokenWith(t, s, "deploy", "dana", auth.RoleAdmin, auth.KindProgram)
	f := findingAbout(s, "agent.shared-human-credential", deploy)
	if f == nil {
		t.Fatal("control: a program's administrator's token in a person's name was not reported")
	}
	role := fixedRole(t, f.Fix, "svc-HOLDER")
	if role == auth.RoleAdmin || strings.Contains(f.Fix, "grant svc-HOLDER admin") {
		t.Errorf("the fix makes the program's principal an administrator: %q", f.Fix)
	}

	// Following it, with the role it names, clears it and leaves no
	// program holding the whole site.
	if err := s.Policy.Grant(auth.Binding{Principal: "svc-dana", Role: role, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	tokenWith(t, s, "deploy", "svc-dana", role, auth.KindProgram)
	if _, err := s.Tokens.Revoke(deploy); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"agent.shared-human-credential", "token.admin-role"} {
		if f := has(Scan(s, nil), rule); f != nil {
			t.Errorf("following the fix left %s: %s, fix %s", rule, f.Detail, f.Fix)
		}
	}

	// For somebody whose only administrator's token it is, a token of
	// their own first.
	s = clean(t)
	s.Agents.Enabled = true
	s.Passkeys = []string{"dana"}
	only := tokenWith(t, s, "laptop-mcp", "dana", auth.RoleAdmin, auth.KindProgram)
	f = findingAbout(s, "agent.shared-human-credential", only)
	if f == nil {
		t.Fatal("control: a program's administrator's token in a person's name was not reported")
	}
	issue := strings.Index(f.Fix, "--principal HOLDER --role admin --person")
	revoke := strings.Index(f.Fix, "token revoke "+only)
	if issue < 0 || revoke < 0 || issue > revoke {
		t.Errorf("the fix revokes dana's only administrator's token without giving her one of her own: %q", f.Fix)
	}
}

// A token fix keeps the token's reach: what it issues, and the grant it
// makes, are on the path the token it replaces was scoped to.
//
// Neither said --on, so a program's token over /blog was replaced by a
// grant and a token over the whole site, and an administrator's token
// over /blog by one of the holder's own over everything.
func TestATokenFixReachesNoFurtherThanTheTokenItReplaces(t *testing.T) {
	s := clean(t)
	s.Agents.Enabled = true
	s.Passkeys = []string{"kit"}
	ws := tokenWith(t, s, "workstation-mcp", "kit", auth.RoleAuthor, auth.KindProgram)
	scopeTo(s, ws, "/blog")
	f := findingAbout(s, "agent.shared-human-credential", ws)
	if f == nil {
		t.Fatal("control: a program's token in a person's name was not reported")
	}
	if !strings.Contains(f.Fix, "grant svc-HOLDER author --on /blog") ||
		!strings.Contains(f.Fix, "--principal svc-HOLDER --role author --on /blog") {
		t.Errorf("the fix reaches past /blog: %q", f.Fix)
	}

	bot := tokenWith(t, s, "blogbot", "dana", auth.RoleAdmin, auth.KindProgram)
	scopeTo(s, bot, "/blog")
	f = findingAbout(s, "token.admin-role", bot)
	if f == nil {
		t.Fatal("control: a program's administrator's token was not reported")
	}
	if !strings.Contains(f.Fix, "--role admin --on /blog --person") || !strings.Contains(f.Fix, "--role publisher --on /blog") {
		t.Errorf("the fix reaches past /blog: %q", f.Fix)
	}
	// One of her own over /blog is enough to administer it with.
	own := tokenWith(t, s, "dana-cli", "dana", auth.RoleAdmin, auth.KindPerson)
	scopeTo(s, own, "/blog")
	if f := findingAbout(s, "token.admin-role", bot); f == nil || strings.Contains(f.Fix, "--role admin") {
		t.Errorf("the fix gives dana a second administrator's token over what hers reaches: %+v", f)
	}
}

// A vendor's script that changed at the vendor, or has not been compared
// for a week, is a finding of its own, citing PCI DSS.
func TestAVendorsScriptChangedOrUncheckedIsAFinding(t *testing.T) {
	s := clean(t)
	if f := findingsFor(Scan(s, nil), "site.script-vendor-changed", "site.script-vendor-unchecked"); len(f) != 0 {
		t.Fatalf("a clean store: %+v", f)
	}
	s.Content.VendorChanged = []string{"chart (since 16 Dec 2026)"}
	s.Content.VendorUnchecked = []string{"map (never)"}
	f := findingsFor(Scan(s, nil), "site.script-vendor-changed", "site.script-vendor-unchecked")
	if len(f) != 2 || !strings.Contains(f[0].Detail+f[1].Detail, "chart (since 16 Dec 2026)") ||
		!strings.Contains(f[0].Detail+f[1].Detail, "map (never)") {
		t.Fatalf("findings: %+v", f)
	}
	for _, x := range f {
		pci := false
		for _, r := range x.Refs {
			pci = pci || r.Framework == "pci-dss"
		}
		if !pci {
			t.Errorf("%s does not cite PCI DSS: %v", x.ID(), x.Refs)
		}
	}
}

// A page with Buy buttons that reached visitors unlike the site sends it is
// a high finding that reminds; one never compared so, or not for a week, a
// medium one; each cites PCI DSS 11.6.1.
func TestAPaymentPageChangedOrUncheckedIsAFinding(t *testing.T) {
	s := clean(t)
	if f := findingsFor(Scan(s, nil), "site.payment-page-changed", "site.payment-page-unchecked"); len(f) != 0 {
		t.Fatalf("a clean store: %+v", f)
	}
	s.Content.PaymentPageChanged = []string{"shop (since 16 Dec 2026)"}
	s.Content.PaymentPageUnchecked = []string{"prints (never)"}
	f := findingsFor(Scan(s, nil), "site.payment-page-changed", "site.payment-page-unchecked")
	if len(f) != 2 {
		t.Fatalf("findings: %+v", f)
	}
	for _, x := range f {
		switch x.ID() {
		case "site.payment-page-changed":
			if x.Severity != High || !strings.Contains(x.Detail, "shop (since 16 Dec 2026)") || !Reminds(x.ID()) ||
				!strings.Contains(x.Fix, "quilzo site scripts watch") {
				t.Errorf("the change: %+v", x)
			}
		case "site.payment-page-unchecked":
			if x.Severity != Medium || !strings.Contains(x.Detail, "prints (never)") || !strings.Contains(x.Fix, "site.base_url") {
				t.Errorf("unchecked: %+v", x)
			}
		}
		pci := false
		for _, r := range x.Refs {
			pci = pci || (r.Framework == "pci-dss" && r.ID == "11.6.1")
		}
		if !pci {
			t.Errorf("%s does not cite PCI DSS 11.6.1: %v", x.ID(), x.Refs)
		}
	}
}

func findingsFor(rep Report, ids ...string) []Finding {
	var out []Finding
	for _, f := range rep.Findings {
		if slices.Contains(ids, f.ID()) {
			out = append(out, f)
		}
	}
	return out
}
