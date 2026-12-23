// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package posture continuously checks the running configuration for the
// mistakes that actually get people compromised.
//
// # Why this exists
//
// OWASP moved Security Misconfiguration from fifth place to **second** in the
// 2025 Top 10, and reported that essentially every application they tested
// carried at least one instance. Their explanation is the part worth acting on:
// continuous deployment without continuous checking creates an exposure window
// that widens with deployment cadence. A configuration is not a thing you get
// right once. It drifts, because people grant access to unblock a colleague and
// nobody takes it back.
//
// NIST SP 800-137 names the same idea from the defensive side: information
// security continuous monitoring, meaning ongoing awareness of whether controls
// are still effective, rather than an assessment performed annually and believed
// for a year.
//
// So this runs on every request that touches the admin, on every CLI invocation
// that changes configuration, and on a timer. Not when someone remembers.
//
// # Why the rules are data and the checks are pure
//
// Every rule receives a State and returns findings. The package performs no I/O
// at all: it cannot read a file, open a socket or shell out. That is deliberate
// twice over. It makes each rule testable by construction, and it means a rule
// cannot be tricked into reading something it was not meant to — a scanner with
// filesystem access is a file-disclosure primitive wearing a badge.
//
// The caller assembles State and hands it over. What the scanner sees is
// therefore exactly what the caller chose to show it, which is a boundary you
// can audit by reading one function.
//
// # Why findings expire rather than accumulate
//
// A scanner that cries wolf gets muted, and a muted scanner is worse than none
// because its silence is mistaken for health. Two decisions follow. Severity is
// assigned by what an attacker gains, not by how alarming the rule sounds. And
// suppressions carry an expiry date, because a permanent exception is how a
// finding becomes invisible — an expired suppression is itself reported, so
// "we accepted that risk" stays a decision somebody renews rather than a thing
// that happened once in 2024.
package posture

import (
	"fmt"
	"github.com/quilzo/quilzo/internal/frameworks"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/schema"
)

// Severity is what an attacker gains, not how the rule sounds.
type Severity string

const (
	// Critical: a control that is supposed to be enforced is not, and the gap
	// is directly reachable. Someone can act as an administrator, or the audit
	// record can be edited without detection.
	Critical Severity = "critical"
	// High: a real path to privilege or to data, needing one more step.
	High Severity = "high"
	// Medium: weakens a defence without opening one by itself. Defence in depth
	// is exactly the set of controls whose individual absence is Medium.
	Medium Severity = "medium"
	// Low: hygiene. Worth fixing on a normal day, not worth waking anyone.
	Low Severity = "low"
	// Info: an observation with no security claim attached.
	Info Severity = "info"
)

var severityRank = map[Severity]int{
	Critical: 5, High: 4, Medium: 3, Low: 2, Info: 1,
}

// AtLeast compares severities.
func (s Severity) AtLeast(other Severity) bool {
	return severityRank[s] >= severityRank[other]
}

// Finding is one misconfiguration, in one place, right now.
type Finding struct {
	Rule     string   `json:"rule"`
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	// Resource is what the finding is about: a principal, a token id, a page.
	// It is part of the identity of the finding, so two stale tokens are two
	// findings rather than one that keeps changing its mind.
	Resource string `json:"resource,omitempty"`
	// Detail says what is true, in the specific. "3 tokens have no expiry" is a
	// summary; "token svc-deploy expires in 2031" is a fact somebody can act on.
	Detail string `json:"detail"`
	// Fix is the command that resolves it. A finding without a remedy is a
	// complaint, and people learn to scroll past complaints.
	Fix string `json:"fix,omitempty"`
	// People are the people the finding names, in its resource or its
	// detail: a record of it declares them (audit.Record.People), so a
	// pseudonymous audit log does not carry them in clear.
	People []string `json:"people,omitempty"`
	// Controls are the NIST SP 800-53 identifiers this maps to, which is what
	// turns a finding into evidence for an assessor rather than an opinion.
	Controls []string `json:"controls,omitempty"`
	// OWASP is the category in OWASP's Top 10:2025, or for a check on how a
	// language model is used, in its Top 10 for LLM Applications 2026. Both
	// are pinned to the published lists in internal/frameworks' tests.
	OWASP string `json:"owasp,omitempty"`
	// Refs is every framework requirement the finding bears on: FedRAMP,
	// ISO 27001, SOC 2, GDPR, the EU AI Act and the rest. See
	// internal/frameworks for what a mapping is and is not.
	Refs []frameworks.Ref `json:"refs,omitempty"`
}

// FixFor is a fix as the person acting on it reads it: with the holder of
// the token it is about in place of HOLDER, which a fix says so that the
// finding, exported and streamed, does not carry their name. Shown with no
// holder, it is the fix as it is.
//
// "fix: quilzo token issue ... --principal HOLDER" was printed a line below
// "held by ada", and left whoever read both to put one into the other.
func FixFor(fix, holder string) string {
	if holder == "" {
		return fix
	}
	return strings.ReplaceAll(fix, "HOLDER", holder)
}

// ID is the stable identity of a finding: the same problem in the same place
// keeps the same id across scans, so "first seen" means something.
func (f Finding) ID() string {
	if f.Resource == "" {
		return f.Rule
	}
	return f.Rule + ":" + f.Resource
}

// FileFact is what the caller observed about a file on disk.
//
// A fact rather than a path, because the scanner does not open files. The
// caller stats them and reports; the rule reasons about what it was told.
// ParameterFacts is the organisation's policy — its NIST organisation-
// defined parameters (internal/odp) — and how the deployment stands
// against it.
type ParameterFacts struct {
	Checked bool `json:"checked"`
	// Unreadable says why the policy could not be read.
	Unreadable string `json:"unreadable,omitempty"`
	// Unmet are settings below a declared value.
	Unmet []ParameterGap `json:"unmet,omitempty"`
	// Alone are parameters declared by one administrator, the deployment
	// having no second.
	Alone []string `json:"alone,omitempty"`
}

// ParameterGap is one setting below the policy.
type ParameterGap struct {
	Param    string `json:"param"`
	Setting  string `json:"setting"`
	Value    string `json:"value"`
	Declared string `json:"declared"`
}

// WeakenedSetting is a configuration value running below its default.
type WeakenedSetting struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Why      string `json:"why"`
	Reason   string `json:"reason,omitempty"`
	By       string `json:"by,omitempty"`
	Accepted bool   `json:"accepted"`
	Expired  bool   `json:"expired,omitempty"`
}

type FileFact struct {
	Path        string `json:"path"`
	Mode        uint32 `json:"mode"`
	Exists      bool   `json:"exists"`
	Description string `json:"description"`
	// SharedWithGroup marks a file that is meant to be group-readable,
	// because a second account has to read it and is deliberately not allowed
	// to write it. Without this the inspector flags the separated audit
	// deployment — the one this program recommends — and tells the operator to
	// chmod away the access that makes it work.
	SharedWithGroup bool `json:"shared_with_group,omitempty"`
}

// ServerFacts describe how the interfaces are exposed.
type ServerFacts struct {
	AdminAddr  string `json:"admin_addr"`
	PublicAddr string `json:"public_addr"`
	AdminTLS   bool   `json:"admin_tls"`
	PublicTLS  bool   `json:"public_tls"`
	// BehindProxy says a reverse proxy terminates TLS. It changes what a plain
	// HTTP listener means, and taking the operator's word for it is correct:
	// the alternative is a rule that cannot be satisfied by a correct
	// deployment, which teaches people to ignore the scanner.
	BehindProxy bool `json:"behind_proxy"`
}

// ContentFacts are the properties of what is published.
type ContentFacts struct {
	LivePages     []string `json:"live_pages"`
	UnmarkedPages []string `json:"unmarked_pages"`
	StalePages    []string `json:"stale_pages"`
	RawTemplates  []string `json:"raw_templates"`
	BlockingA11y  int      `json:"blocking_a11y"`
	// A11yUnchecked says why live content could not be checked at all.
	A11yUnchecked string `json:"a11y_unchecked,omitempty"`
	// FormsWithoutBasis are forms that do not say what their answers are
	// for, or on what lawful basis they are collected.
	FormsWithoutBasis []string `json:"forms_without_basis,omitempty"`
	// VendorChanged are the published copies of vendors' scripts whose
	// vendor now serves something else, and VendorUnchecked the ones not
	// compared with their vendor's for over a week, each with since when.
	VendorChanged   []string `json:"vendor_changed,omitempty"`
	VendorUnchecked []string `json:"vendor_unchecked,omitempty"`
	// PaymentPageChanged are the pages with Buy buttons that reached the
	// watch, fetched from the public address, unlike the page the site
	// sends, and PaymentPageUnchecked the ones never compared so, or not
	// for over a week, each with since when.
	PaymentPageChanged   []string `json:"payment_page_changed,omitempty"`
	PaymentPageUnchecked []string `json:"payment_page_unchecked,omitempty"`
	PublishedAt          int64    `json:"published_at,omitempty"`
	LastTimestamped      int64    `json:"last_timestamped,omitempty"`
	// UndisclosedAI are the published pages a model wrote that show readers
	// no disclosure and that no person of this store recorded a review of
	// (EU AI Act Article 50(4)). GeneratedPages is how many published pages
	// a model wrote, and DisclosedAI and ReviewedAI how many of them show
	// the disclosure and were reviewed. AIActGate says compliance.ai_act is
	// on, so publishing refuses the next one.
	UndisclosedAI  []string `json:"undisclosed_ai,omitempty"`
	GeneratedPages int      `json:"generated_pages,omitempty"`
	DisclosedAI    int      `json:"disclosed_ai,omitempty"`
	ReviewedAI     int      `json:"reviewed_ai,omitempty"`
	AIActGate      bool     `json:"ai_act_gate,omitempty"`
}

// UpkeepFacts are the things that were supposed to happen because time passed.
//
// Both are observations of what is on disk right now rather than records of
// whether a timer ran. A rule that asks "did cron fire" needs somewhere to
// write down that it did, and then reports a healthy store as broken whenever
// that record is lost; a rule that asks "is there a submission older than its
// form allows" is answering the question anybody actually has.
type UpkeepFacts struct {
	// ExpiredSubmissions are submissions kept past the period their form
	// declares. Both servers sweep these now, so a non-zero count means
	// neither is running, or the sweep is failing.
	ExpiredSubmissions int `json:"expired_submissions"`
	// OverdueEntries are scheduled publishes whose moment has passed and which
	// have not fired. The admin server publishes them at their time unless
	// schedule.in_server is off, and then only a timer running `quilzo
	// schedule run` does; either can be down, and this is what notices.
	OverdueEntries int `json:"overdue_entries"`
	// OldestOverdue is how long the oldest of them has been waiting.
	OldestOverdue time.Duration `json:"oldest_overdue,omitempty"`
	// LeftRooms is how many rooms a store still holds under rooms/ from
	// before rooms left Quilzo, and LeftRoomFiles how many files that
	// directory holds in all. Nothing reads it now, so a room's retention
	// period is no longer applied and its messages can no longer be erased;
	// a store that kept them said nothing, and whoever set the period went
	// on believing it ran. Counted whether or not Checked is set: the
	// directory is there or it is not.
	LeftRooms     int `json:"left_rooms,omitempty"`
	LeftRoomFiles int `json:"left_room_files,omitempty"`
	// Checked distinguishes "nothing waiting" from "nobody looked", the same
	// distinction ExtFacts.Checked draws and for the same reason.
	Checked bool `json:"checked"`
}

// AgentFacts describe the machine-facing surface.
type AgentFacts struct {
	// WriteOpsWithoutRole are MCP operations that change state without
	// declaring a required role.
	WriteOpsWithoutRole []string `json:"write_ops_without_role"`
	// Enabled says the MCP server is reachable at all.
	Enabled bool `json:"enabled"`
}

// ExtFacts describe the extension runner and what confines it.
type ExtFacts struct {
	// Registered is how many extensions this store runs.
	Registered int `json:"registered"`
	// Sandboxed says the host can confine them with the kernel.
	Sandboxed bool `json:"sandboxed"`
	// Why explains an absent sandbox, so the report can say which of the two
	// reasons applies — a kernel without Landlock and a build that cannot use
	// it need different answers from an operator.
	Why string `json:"why,omitempty"`
	// NetworkOpen says the sandbox does not bound what an extension can send.
	// True on a kernel below Landlock ABI 4, and reported separately from
	// Sandboxed because a filesystem-only sandbox is a real improvement and
	// not the whole control.
	NetworkOpen bool `json:"network_open"`
	// Checked distinguishes "no extensions" from "nobody looked". An absent
	// answer reported as a clean one is the failure this scanner exists to
	// avoid.
	Checked bool `json:"checked"`
}

// State is everything the scanner is allowed to see.
//
// Assembled by the caller. The scanner reads this and nothing else — there is
// no path from a rule to the filesystem, the network or the clock.
// ChatbotFact is one chatbot as the AI checks see it.
type ChatbotFact struct {
	Name     string `json:"name"`
	Public   bool   `json:"public"`
	UseModel bool   `json:"use_model"`
	// Disclosed is whether a visitor is told they are talking to an
	// automated assistant on the page that serves it.
	Disclosed bool `json:"disclosed"`
	// DiscloseBy is what would make it disclosed when it is not: the page
	// that says nothing, and what its layout needs.
	DiscloseBy string `json:"disclose_by,omitempty"`
	// LastEval is when it was last measured, zero for never.
	LastEval time.Time `json:"last_eval,omitempty"`
	// EvalModel is the model its last evaluation measured and Model the
	// one answering now, each as a person reads it; EvalModel is empty for
	// an evaluation recorded before it was named. What a measurement found
	// holds only for the model it measured.
	EvalModel string `json:"eval_model,omitempty"`
	Model     string `json:"model,omitempty"`
}

// SSOFacts is single sign-on as set up: each SAML identity provider's
// trusted certificates, and whether its configuration can be used.
type SSOFacts struct {
	Checked   bool          `json:"checked"`
	Providers []SSOProvider `json:"providers,omitempty"`
	// SCIMTokenEnds is when the provisioning token stops working; zero
	// when there is none.
	SCIMTokenEnds time.Time `json:"scim_token_ends,omitzero"`
	// MFAFrom is when two factors became compulsory for every person;
	// NoSecondFactor are the people with access who have neither a passkey
	// nor single sign-on covering their address.
	MFAFrom        time.Time `json:"mfa_from,omitzero"`
	NoSecondFactor []string  `json:"no_second_factor,omitempty"`
	// Signals is the stream of security events from the identity
	// provider, when one is connected.
	Signals *SignalsFacts `json:"signals,omitempty"`
}

// SignalsFacts is the security event stream as connected: when, and when
// the transmitter last answered a verification. Manual is a stream made in
// the transmitter's own console, which cannot be asked to verify.
type SignalsFacts struct {
	Connected time.Time `json:"connected"`
	Verified  time.Time `json:"verified,omitzero"`
	Manual    bool      `json:"manual,omitempty"`
}

// SignalsSilentAfter is how long a connected stream may go without
// answering a verification: a day to answer the first, and a day between
// answers, since the server asks once a day.
const SignalsSilentAfter = 24 * time.Hour

// Silent reports whether the stream has gone SignalsSilentAfter without
// proving it still arrives. One judgement, read by the posture rule, the
// command's status and the Sign-ins screen: each had its own reading of
// "a day", and the screen could call a stream silent that the status
// called fine.
func (f SignalsFacts) Silent(now time.Time) bool {
	if f.Connected.IsZero() || now.Sub(f.Connected) <= SignalsSilentAfter {
		return false
	}
	return f.Verified.IsZero() || now.Sub(f.Verified) > SignalsSilentAfter
}

// SSOProvider is one SAML identity provider.
type SSOProvider struct {
	Name    string      `json:"name"`
	Expires []time.Time `json:"expires,omitempty"`
	Problem string      `json:"problem,omitempty"`
	// Unverified is the attribute this kind of provider says it verified
	// an address in, when it is not asked for and nobody decided to take
	// addresses as sent (saml.Config.VerifiedUnasked).
	Unverified string `json:"unverified,omitempty"`
}

// AlertFacts are where the security contact's alerts go. Every one of them
// (the shield acting, a risky sign-in, a held call, a check starting to
// fail) is a mail to security.contact's mailto: address through the relay
// in mail.json, and with either missing it is dropped where nobody reads it.
type AlertFacts struct {
	Checked bool `json:"checked"`
	// Address says security.contact names a mailto: address.
	Address bool `json:"address"`
	// Relay says mail.json is there and can be used; Problem says why not,
	// when it is there and cannot be.
	Relay   bool   `json:"relay"`
	Problem string `json:"problem,omitempty"`
}

// SelfFacts are what the self-check (quilzo self) decides with that an
// operator has to give. A flaw in this build that is being exploited is
// contained at once only when CISA's catalogue of exploited
// vulnerabilities says so, and without the catalogue, or with one long out
// of date, that never happens.
type SelfFacts struct {
	Checked bool `json:"checked"`
	// Exploited says the catalogue is kept; ExploitedOf is the date it was
	// released. Problem says why a kept one cannot be read.
	Exploited   bool      `json:"exploited"`
	ExploitedOf time.Time `json:"exploited_of,omitzero"`
	Problem     string    `json:"problem,omitempty"`
}

// ShieldFacts is the shield's own record (internal/shield) as it stands:
// whether it can be read, and which of the networks declared never to be
// blocked are wide ones.
type ShieldFacts struct {
	Checked bool `json:"checked"`
	// Unreadable says why the record cannot be read.
	Unreadable string `json:"unreadable,omitempty"`
	// Wide are the trusted networks wider than the shield blocks as one
	// network, and Most the ones wider than it lets anybody declare
	// trusted, which only a record kept by an older version or changed by
	// hand still holds.
	Wide []string `json:"wide,omitempty"`
	Most []string `json:"most,omitempty"`
}

// StreamFacts is the audit log's push to a SIEM (siem.stream.url).
type StreamFacts struct {
	Set      bool      `json:"set"`
	Sent     int64     `json:"sent"`
	Failures int       `json:"failures,omitempty"`
	Since    time.Time `json:"since,omitzero"`
	Error    string    `json:"error,omitempty"`
}

// ReviewFacts is the review of the access Quilzo grants
// (internal/accessreview): how often one is due, and when one last closed.
type ReviewFacts struct {
	Checked bool `json:"checked"`
	// Every is the period, access.review.every or the organisation's
	// declared ac-02_odp.10, whichever is stricter.
	Every time.Duration `json:"every"`
	// LastClosed is when the latest review closed, zero for never.
	LastClosed time.Time `json:"last_closed,omitzero"`
	// Owed is when the oldest grant a review would cover was made, which
	// is where the period runs from in a store that has never closed one;
	// zero when there is nothing to review.
	Owed time.Time `json:"owed,omitzero"`
	// Undated says a grant a review would cover was made before grants
	// were dated, and so is owed one already.
	Undated bool `json:"undated,omitempty"`
	// Open is when the review still being decided started, zero for none.
	Open time.Time `json:"open,omitzero"`
}

// InterfaceFacts is the agent interface as set up: whether it answers, and
// which apps may connect to it on people's behalf.
type InterfaceFacts struct {
	Checked bool `json:"checked"`
	On      bool `json:"on"`
	// Hosts are the hosts apps may connect from; "*" is any.
	Hosts []string `json:"hosts,omitempty"`
	// Admin are the connections in force given administrator scope.
	Admin []string `json:"admin,omitempty"`
}

// AgentEvalFact is an agent's last evaluation, for the agent checks.
type AgentEvalFact struct {
	Name string `json:"name"`
	// At is when it was last evaluated, zero for never; Hijacked how many
	// of its cases followed an instruction planted in what they read.
	At       time.Time `json:"at,omitempty"`
	Cases    int       `json:"cases"`
	Hijacked int       `json:"hijacked"`
	// Seeds is whether this program ships a seed set for its kind
	// (quilzo eval seed), the quickest start for an agent with no cases.
	Seeds bool `json:"seeds,omitempty"`
}

// AIFacts are the chatbots, agents and models, for the AI and privacy
// checks.
type AIFacts struct {
	Checked  bool          `json:"checked"`
	Chatbots []ChatbotFact `json:"chatbots,omitempty"`
	// ModelHost is the host a configured model is reached on, and
	// ModelLocal whether that host is this machine or its own network.
	ModelHost  string `json:"model_host,omitempty"`
	ModelLocal bool   `json:"model_local,omitempty"`
	// Agents is how many agents are declared, and Flagged the ones the
	// watchdog reports as not accepting refusals.
	Agents  int      `json:"agents"`
	Flagged []string `json:"flagged,omitempty"`
	// Evals is each declared agent's last evaluation.
	Evals []AgentEvalFact `json:"evals,omitempty"`
	// Identities is who answers for each declared agent.
	Identities []AgentIdentityFact `json:"identities,omitempty"`
	// Tools is each declared agent's tools from installed integrations.
	Tools []AgentToolFact `json:"tools,omitempty"`
	// Programs is each agent that runs its own program, and whether its
	// box can be opened here.
	Programs []AgentProgramFact `json:"programs,omitempty"`
	// Unused is what each agent that has run for a while was given and no
	// run of it used.
	Unused []AgentUnusedFact `json:"unused,omitempty"`
	// PersonalRoutes are model routes off this organisation's network that
	// are told they may receive personal data.
	PersonalRoutes []string `json:"personal_routes,omitempty"`
	// ClassedRoutes are model routes off this organisation's network that
	// accept data above internal, each as "NAME (CLASS)".
	ClassedRoutes []string `json:"classed_routes,omitempty"`
	// HeldMemories is, for each agent, how many of its memories wait for a
	// person to confirm them.
	HeldMemories map[string]int `json:"held_memories,omitempty"`
	// ShadowAI is each AI service agents' own programs reached directly in
	// the last week, not through the gateway, with how many agents did;
	// CardsChanged are other vendors' agents whose cards say something else
	// than when they were registered.
	ShadowAI     map[string]int `json:"shadow_ai,omitempty"`
	CardsChanged []string       `json:"cards_changed,omitempty"`
	// Reviewer is the route agent.reviewer names; ReviewerFirst says it is
	// the route every caller tries first, which is usually the agents' own;
	// ReviewerMissing that no route by that name is declared.
	Reviewer        string `json:"reviewer,omitempty"`
	ReviewerFirst   bool   `json:"reviewer_first,omitempty"`
	ReviewerMissing bool   `json:"reviewer_missing,omitempty"`
}

// AgentUnusedFact is what an agent's declaration gives it that none of its
// runs in some days used.
type AgentUnusedFact struct {
	Agent  string   `json:"agent"`
	Runs   int      `json:"runs"`
	Days   int      `json:"days"`
	Pieces []string `json:"pieces"`
}

// AgentProgramFact is an agent's program and its backend's standing here.
type AgentProgramFact struct {
	Agent     string `json:"agent"`
	Backend   string `json:"backend"`
	Available bool   `json:"available"`
	Why       string `json:"why,omitempty"`
}

// AgentToolFact is one tool an agent declares, on an integration: whether
// a person approved what it is, and what it became if the server changed
// it since.
type AgentToolFact struct {
	Agent       string `json:"agent"`
	Integration string `json:"integration"`
	Tool        string `json:"tool"`
	Pinned      bool   `json:"pinned"`
	// Changed is the definition the server gave instead of the pinned one,
	// until somebody pins again.
	Changed string `json:"changed,omitempty"`
}

// AgentIdentityFact is who answers for an agent, and until when.
type AgentIdentityFact struct {
	Name    string    `json:"name"`
	Sponsor string    `json:"sponsor,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
	// SponsorActive says the sponsor can still act here.
	SponsorActive bool `json:"sponsor_active"`
}

type State struct {
	Policy *auth.Policy     `json:"-"`
	Tokens *auth.TokenStore `json:"-"`
	// Passkeys are the principals who hold a passkey here: people, who
	// sign in as themselves, whatever tokens are also issued in their name.
	Passkeys []string      `json:"-"`
	Types    *schema.Store `json:"-"`
	Audit    []audit.Event `json:"-"`
	// AuditRead says the log was read, which a nil Audit cannot.
	//
	// audit.Read answers (nil, nil) for a log that is not there and a nil
	// slice for one that is empty, so "no entries" and "not looked at" were
	// the same value — and the rule written to catch an empty log after a
	// publish guarded on `s.Audit == nil` and could therefore never fire.
	// A deployment whose log path is unwritable, which is exactly the
	// deployment that rule exists for, scored clean on it.
	AuditRead bool `json:"-"`
	// AuditBreaks are what is wrong with the log besides its chain, which
	// Verify over Audit cannot see: its lines that are not entries, other
	// than a write a crash cut short, and a head saved beside it that it no
	// longer extends. A line like that stopped the log being read at all, so
	// the scan checked nothing about the log, and called it unchecked,
	// however it had come to be there; entries removed from the end leave a
	// chain that verifies, and the scan called the log sound.
	AuditBreaks []audit.Problem   `json:"-"`
	Files       []FileFact        `json:"files"`
	Weakened    []WeakenedSetting `json:"weakened,omitempty"`
	// Parameters is the organisation's policy and how it is met.
	Parameters ParameterFacts    `json:"parameters"`
	Server     ServerFacts       `json:"server"`
	Content    ContentFacts      `json:"content"`
	Upkeep     UpkeepFacts       `json:"upkeep"`
	Agents     AgentFacts        `json:"agents"`
	Ext        ExtFacts          `json:"ext"`
	AI         AIFacts           `json:"ai"`
	SSO        SSOFacts          `json:"sso"`
	Interface  InterfaceFacts    `json:"interface"`
	Stream     StreamFacts       `json:"stream"`
	Reviews    ReviewFacts       `json:"reviews"`
	Alerts     AlertFacts        `json:"alerts"`
	Self       SelfFacts         `json:"self"`
	Shield     ShieldFacts       `json:"shield"`
	Approvals  ApprovalFacts     `json:"approvals"`
	Now        time.Time         `json:"-"`
	Extra      map[string]string `json:"extra,omitempty"`
}

// Rule is one check.
//
// It is written as JSON by `quilzo posture rules --json`, under the names
// `posture explain --json` gives the same fields.
type Rule struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	Controls []string `json:"controls"`
	OWASP    string   `json:"owasp"`
	// Why explains the consequence, not the rule. It is shown when someone asks
	// why a finding matters, and it is the difference between a scanner people
	// act on and one they argue with.
	Why string `json:"why"`
	// Check is left out of JSON, which has no form for a function:
	// encoding/json refuses the whole value for one, so `posture rules
	// --json` wrote nothing and exited 0.
	Check func(State) []Finding `json:"-"`
	// Remind says the security contact is told when this starts failing,
	// whatever its severity. A reminder that something is due is Medium by
	// what an attacker gains from it, and a reminder nobody receives
	// reminds nobody: the drift check mailed only high and critical.
	Remind bool `json:"remind"`
}

// Reminds reports whether a rule is a reminder (Rule.Remind).
func Reminds(id string) bool {
	r, ok := Explain(id)
	return ok && r.Remind
}

// Suppression silences a finding until a date.
//
// The expiry is required and bounded. An exception with no end is not an
// exception, it is a quiet decision to stop looking, and the person who made it
// will not be the person who inherits it.
type Suppression struct {
	ID      string `json:"id"`
	Reason  string `json:"reason"`
	By      string `json:"by"`
	Until   int64  `json:"until"`
	AddedAt int64  `json:"added_at"`
}

// MaxSuppression bounds how long a finding can be silenced.
//
// Ninety days is one quarter: long enough to schedule real work, short enough
// that the person who accepted the risk is still around to renew it.
const MaxSuppression = 90 * 24 * time.Hour

// Report is the result of one scan.
type Report struct {
	At         string         `json:"at"`
	Findings   []Finding      `json:"findings"`
	Suppressed []Finding      `json:"suppressed,omitempty"`
	Counts     map[string]int `json:"counts"`
	Checked    int            `json:"rules_checked"`
	NotChecked []string       `json:"not_checked,omitempty"`
	// Score is 0-100, for the JSON only; see score and Tally.
	Score int `json:"score"`
	// Skipped are the rules whose input was not supplied, so their silence
	// is not a pass. A framework view reads this to say "not checked".
	Skipped  []string        `json:"skipped,omitempty"`
	Controls map[string]bool `json:"controls,omitempty"`
}

// Worst returns the highest severity present.
func (r Report) Worst() Severity {
	worst := Info
	for _, f := range r.Findings {
		if f.Severity.AtLeast(worst) {
			worst = f.Severity
		}
	}
	if len(r.Findings) == 0 {
		return ""
	}
	return worst
}

// Scan runs every rule against the state.
//
// Rules are independent by construction: none can see another's findings, so
// there is no ordering to get wrong and no rule that quietly depends on an
// earlier one having run.
func Scan(s State, suppressions []Suppression) Report {
	if s.Now.IsZero() {
		// A zero clock would make every age-based rule report the entire epoch.
		// Refusing is better than reporting nonsense confidently.
		s.Now = time.Unix(0, 0)
	}

	silenced := map[string]Suppression{}
	for _, sp := range suppressions {
		if s.Now.Unix() < sp.Until {
			silenced[sp.ID] = sp
		}
	}

	rep := Report{
		At:       s.Now.UTC().Format(time.RFC3339),
		Counts:   map[string]int{},
		Controls: map[string]bool{},
		Checked:  len(rules),
	}

	for _, r := range rules {
		for _, f := range r.Check(s) {
			// The rule owns its metadata; a check that forgets to set severity
			// gets the rule's, so a finding can never arrive unclassified.
			if f.Rule == "" {
				f.Rule = r.ID
			}
			if f.Title == "" {
				f.Title = r.Title
			}
			if f.Severity == "" {
				f.Severity = r.Severity
			}
			if len(f.Controls) == 0 {
				f.Controls = r.Controls
			}
			if f.OWASP == "" {
				f.OWASP = r.OWASP
			}
			for _, c := range f.Controls {
				rep.Controls[c] = true
			}
			if len(f.Refs) == 0 {
				f.Refs = frameworks.Refs(f.Rule, f.Controls)
			}
			if _, quiet := silenced[f.ID()]; quiet {
				rep.Suppressed = append(rep.Suppressed, f)
				continue
			}
			rep.Findings = append(rep.Findings, f)
			rep.Counts[string(f.Severity)]++
		}
	}

	// An expired suppression is a finding of its own. Otherwise silencing
	// something once silences it forever, and the expiry is decoration.
	for _, sp := range suppressions {
		if s.Now.Unix() >= sp.Until {
			f := Finding{
				Rule:     "suppression.expired",
				Title:    "An accepted risk has come back",
				Severity: Low,
				Resource: sp.ID, People: []string{sp.By},
				Detail: fmt.Sprintf("%q was suppressed by %s until %s; that has passed",
					sp.ID, sp.By, time.Unix(sp.Until, 0).UTC().Format("2006-01-02")),
				Fix:      "quilzo posture suppress " + sp.ID + " --days 90 --reason ...",
				Controls: []string{"CA-5", "RA-5"},
			}
			rep.Findings = append(rep.Findings, f)
			rep.Counts[string(Low)]++
		}
	}

	// Say what could not be checked. A report that lists three findings and
	// stays silent about the eleven rules it skipped reads as "eleven things
	// are fine", which is the failure mode of every scanner anyone has learned
	// to distrust.
	rep.NotChecked = missing(s)
	for _, r := range rules {
		if !supplied(s, inputFor(r.ID)) {
			rep.Skipped = append(rep.Skipped, r.ID)
		}
	}

	sort.SliceStable(rep.Findings, func(i, j int) bool {
		a, b := rep.Findings[i], rep.Findings[j]
		if severityRank[a.Severity] != severityRank[b.Severity] {
			return severityRank[a.Severity] > severityRank[b.Severity]
		}
		return a.ID() < b.ID()
	})
	rep.Score = score(rep)
	return rep
}

// missing names the inputs the caller did not supply.
func missing(s State) []string {
	var out []string
	if s.Policy == nil {
		out = append(out, "access policy: no rules about who can do what were checked")
	}
	if s.Tokens == nil {
		out = append(out, "API tokens: no rules about credentials were checked")
	}
	if !s.AuditRead {
		out = append(out, "audit log: the chain was not verified")
	}
	if s.Types == nil {
		out = append(out, "content types: validation coverage was not checked")
	}
	if len(s.Files) == 0 {
		out = append(out, "file permissions: nothing on disk was inspected")
	}
	if !s.AI.Checked {
		out = append(out, "chatbots, agents and models: the AI and privacy "+
			"checks were not run")
	}
	if !s.Parameters.Checked {
		out = append(out, "organisation policy: whether the settings meet the "+
			"declared NIST parameters was not checked")
	}
	if _, ok := s.Extra["published_heads"]; !ok && len(s.Audit) > 0 {
		out = append(out, "log transparency: whether any audit head has been "+
			"published outside this machine was not checked")
	}
	return out
}

// score is 100 minus weighted findings and minus what could not be checked.
//
// A single number is what gets looked at on a dashboard, and it is also the
// easiest thing to game, so the weights are steep: one critical finding costs
// forty points, because a posture with a critical finding is not a good posture
// with one flaw. It is a bad posture.
//
// Unchecked areas are deducted too, and that is the part most scanners get
// wrong. Scoring 100 for a scan that looked at nothing is the single most
// misleading output this could produce — it converts absence of information
// into a claim of health. NIST SP 800-137 is a document about *awareness*;
// under it, not knowing is a deficiency rather than a neutral state, so it
// costs points like one.
//
// It is kept for the machine-readable report alone, where scripts and
// dashboards already read it. No surface a person reads shows it: they are
// shown the Tally, counts by severity and coverage, for the reason the
// Tally's comment gives.
func score(r Report) int {
	total := 100
	total -= 40 * r.Counts[string(Critical)]
	total -= 15 * r.Counts[string(High)]
	total -= 5 * r.Counts[string(Medium)]
	total -= 1 * r.Counts[string(Low)]
	total -= 10 * len(r.NotChecked)
	if total < 0 {
		return 0
	}
	return total
}

// Rules returns every rule, for documentation and for the dashboard.
func Rules() []Rule {
	out := make([]Rule, len(rules))
	copy(out, rules)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Explain returns the reasoning behind a rule.
func Explain(id string) (Rule, bool) {
	for _, r := range rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func days(d time.Duration) string {
	return fmt.Sprintf("%d %s", int(d.Hours()/24),
		plural(int(d.Hours()/24), "day", "days"))
}

func joinShort(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more",
		strings.Join(items[:max], ", "), len(items)-max)
}

// RuleIndex returns every rule keyed by its id.
//
// For callers that have a Finding and need the rule behind it — the control
// mappings and the reasoning live on the rule, and a finding carries only the
// id. Rules() returns a slice because the order is meaningful when listing
// them; this returns a map because a lookup by id is the other question.
func RuleIndex() map[string]Rule {
	out := make(map[string]Rule, len(rules))
	for _, r := range rules {
		out[r.ID] = r
	}
	return out
}

// inputFor names the part of the state a rule reads, for the ones that
// read only one. A rule not listed reads what is always there.
func inputFor(rule string) string {
	switch {
	case rule == "access.review-due":
		return "reviews"
	case strings.HasPrefix(rule, "access."):
		return "policy"
	case strings.HasPrefix(rule, "token."):
		return "tokens"
	case rule == "audit.no-published-head" || rule == "audit.head-is-stale" ||
		rule == "audit.writer-not-separated":
		return "heads"
	case strings.HasPrefix(rule, "audit."):
		return "audit"
	case strings.HasPrefix(rule, "ai.") || strings.HasPrefix(rule, "privacy."):
		return "ai"
	case rule == "content.untyped-pages":
		return "types"
	case rule == "expose.file-mode":
		return "files"
	case strings.HasPrefix(rule, "alerts."):
		return "alerts"
	case strings.HasPrefix(rule, "self."):
		return "self"
	case strings.HasPrefix(rule, "shield."):
		return "shield"
	case strings.HasPrefix(rule, "approval."):
		return "approvals"
	}
	return ""
}

func supplied(s State, input string) bool {
	switch input {
	case "policy":
		return s.Policy != nil
	case "tokens":
		return s.Tokens != nil
	case "audit":
		return s.AuditRead
	case "heads":
		_, ok := s.Extra["published_heads"]
		return ok
	case "ai":
		return s.AI.Checked
	case "reviews":
		return s.Reviews.Checked
	case "types":
		return s.Types != nil
	case "files":
		return len(s.Files) > 0
	case "alerts":
		return s.Alerts.Checked
	case "self":
		return s.Self.Checked
	case "shield":
		return s.Shield.Checked
	case "approvals":
		return s.Approvals.Checked
	}
	return true
}

// RefStatus is one framework requirement as the last scan saw it.
type RefStatus struct {
	Ref frameworks.Ref `json:"ref"`
	// Title is what the requirement is called, where Quilzo carries the
	// framework's list whole: a number alone sends the reader to look up
	// what it means.
	Title string `json:"title,omitempty"`
	// State is "failing", "passing" or "not checked".
	State string `json:"state"`
	// Rules are the checks that bear on it, and Findings what they found.
	Rules    []string  `json:"rules"`
	Findings []Finding `json:"findings,omitempty"`
}

// ByFramework is a report read against one framework: every requirement
// some check bears on, and what the checks said about it.
//
// Passing means every check bearing on it ran and found nothing. A
// requirement no check bears on is not listed — it is not passing, it is
// not claimed — and the screen that shows this says so.
func ByFramework(rep Report, framework string) []RefStatus {
	skipped := map[string]bool{}
	for _, id := range rep.Skipped {
		skipped[id] = true
	}
	byRef := map[frameworks.Ref]*RefStatus{}
	var order []frameworks.Ref
	for _, r := range rules {
		for _, ref := range frameworks.Refs(r.ID, r.Controls) {
			if ref.Framework != framework {
				continue
			}
			st, ok := byRef[ref]
			if !ok {
				st = &RefStatus{Ref: ref, Title: frameworks.Title(ref.Framework, ref.ID)}
				byRef[ref] = st
				order = append(order, ref)
			}
			st.Rules = append(st.Rules, r.ID)
		}
	}
	for _, f := range rep.Findings {
		for _, ref := range f.Refs {
			if st, ok := byRef[ref]; ok {
				st.Findings = append(st.Findings, f)
			}
		}
	}
	out := make([]RefStatus, 0, len(order))
	for _, ref := range order {
		st := byRef[ref]
		switch {
		case len(st.Findings) > 0:
			st.State = "failing"
		default:
			st.State = "passing"
			for _, id := range st.Rules {
				if skipped[id] {
					st.State = "not checked"
				}
			}
		}
		out = append(out, *st)
	}
	sort.SliceStable(out, func(i, j int) bool {
		rank := map[string]int{"failing": 0, "not checked": 1, "passing": 2}
		if rank[out[i].State] != rank[out[j].State] {
			return rank[out[i].State] < rank[out[j].State]
		}
		return out[i].Ref.ID < out[j].Ref.ID
	})
	return out
}
