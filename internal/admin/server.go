// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package admin serves the editing interface.
//
// # Why this is server-rendered HTML
//
// ATAG 2.0 says the plain thing out loud: a web-based authoring tool "may rely
// on user agent features such as keyboard navigation, find functions, display
// preferences, and undo features" to meet its criteria. A form-and-links admin
// inherits all of that from the browser, correctly, for nothing. A single-page
// app reimplements each one and usually gets at least one wrong — focus after
// navigation, the back button, find-in-page across virtualised lists.
//
// The other reasons point the same way. quilzo is one static binary in a
// scratch image with no dependencies; adding a JavaScript build would bring a
// node toolchain, several hundred transitive packages, and a bundle larger than
// the entire program. For a CMS whose argument is that nothing in it executes,
// shipping a framework to render a form would be an odd thing to do.
//
// So: HTML over HTTP, forms that work with scripting disabled, and no build
// step. Progressive enhancement, not degradation.
//
// # Accessibility is structural here
//
// ATAG has two halves and both apply. Part B — does the tool help you produce
// accessible content — is `internal/a11y`, wired into publish. Part A is this
// package: the editing interface must itself be usable by a disabled author,
// which is the half that gets skipped because the people who build CMS admin
// panels are rarely the people locked out of them.
//
// Concretely, and each of these is a thing that is normally wrong:
//
//   - Every control is a real button or link, so it is reachable and operable by
//     keyboard without a single line of script.
//   - Focus is always visible, at 3:1 contrast and a 2px perimeter (WCAG 2.2
//     2.4.13), and never hidden behind a sticky bar (2.4.11).
//   - No action requires dragging (2.5.7). Reordering is a number you type,
//     which is also faster.
//   - Targets are at least 24x24 CSS pixels (2.5.8).
//   - Authentication is pasting a token. No puzzle, no image recognition, no
//     transcription — those are cognitive function tests and 3.3.8 prohibits
//     them.
//   - Status messages announce themselves without stealing focus.
//   - Colour never carries meaning alone; every state has a word.
//
// # Preview
//
// A.3.7.1 wants a preview rendered by a real in-market user agent rather than an
// approximation. So preview serves the actual page to the actual browser instead
// of drawing a picture of it in a panel.
package admin

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/clientip"
	"github.com/quilzo/quilzo/internal/dpop"
	"github.com/quilzo/quilzo/internal/enrol"
	"github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/federate"
	"github.com/quilzo/quilzo/internal/fedramp"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/idempotency"
	"github.com/quilzo/quilzo/internal/lockout"
	"github.com/quilzo/quilzo/internal/oscal"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webfont"
	"html/template"
	"io"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"net/url"
	stdpath "path"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/api"
	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/authzen"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/collection"
	publishgate "github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/lookout"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/posture"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/research"
	"github.com/quilzo/quilzo/internal/sameorigin"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/tmpl"
	"github.com/quilzo/quilzo/internal/waiting"
)

//go:embed assets/*
var assets embed.FS

// Server holds everything a request needs.
type Server struct {
	// flashKey signs the messages this server puts in a redirect, so a link
	// from anywhere else cannot make a screen say something. See flash.go.
	flashKey []byte
	// The streams that keep open screens up to date (live.go).
	lookout lookout.Lookout
	liveMu  sync.Mutex
	liveN   int
	liveBy  map[string]int
	// The look one person's screen waits for, and when they looked at what
	// people sent (answers.go).
	looks lookRun
	satMu sync.Mutex
	sat   map[string]Sitting
	// What came by the forms, as it was last read (messages.go).
	messages messagesRead
	// trails is which templates draw their own breadcrumb (ownTrails).
	trails map[string]bool

	Store *store.Store
	// Policy and Tokens are what the server is given to begin with. What is
	// read since is in read: ask PolicyNow and TokensNow.
	Policy *auth.Policy
	Tokens *auth.TokenStore
	read   atomic.Pointer[access]
	// LoadAudit reads the audit log. Nil means the log page says it has no
	// access rather than showing an empty list, because an empty list and no
	// access look identical and mean opposite things.
	//
	// A function rather than a path: this process does not know where the log
	// lives, and after the writer was separated out it deliberately must not
	// open it for writing. Reading is all it is given.
	LoadAudit func() ([]audit.Event, error)
	// AuditIndex, where it is set, is the log the log page reads in place of
	// LoadAudit: read once and then only as it grows, with every byte read
	// before checked again on each view (audit.Index). Loading the whole log
	// on every view took seconds and hundreds of megabytes on a year of it.
	// A function, so the page follows the log if `auditlog dir` moves it.
	AuditIndex func() *audit.Index
	// SavedHeads are the heads saved beside the log. The page checks the
	// log against every one as well as along its chain, as `auditlog
	// verify` does: entries removed from the end of a log leave a shorter
	// chain that verifies, and the page said "Chain intact" with a saved
	// head covering entries the log no longer held. Every one, and not the
	// largest alone, since a head saved after a cut is taken from the log
	// as it was left (audit.AgainstHeads).
	SavedHeads func() ([]audit.Head, error)
	// ResolvePrincipal turns a pseudonym back into a name, for principals this
	// store knows. It cannot reverse the HMAC — it computes forward for each
	// known principal and matches — so somebody the policy has never heard of
	// stays opaque, which is the right outcome rather than a limitation.
	ResolvePrincipal func(pseudonym string) string
	// Resolver, where it is set, is ResolvePrincipal for one view: it reads
	// the key and the people this store knows once, and answers each
	// pseudonym from a table. Asked per pseudonym, resolving opened the log
	// each time, and visitors, who make a new pseudonym each, made a view of
	// the log as slow as they liked.
	Resolver func() func(pseudonym string) string
	// LogSeparated reports whether the writer runs as another account, so the
	// page can say what the record is worth rather than implying it.
	LogSeparated bool
	// LogHeads reports whether that writer also signs the log's heads,
	// with a key this account cannot read; keys is where it publishes the
	// public half for whoever checks one, and refused why it signs none,
	// when it is to and does not. Asked on each visit: a writer that
	// cannot use its key still writes the log, so a page that read this
	// once at start said the heads were signed by the writer while every
	// receipt failed, and never mentioned a writer started after it.
	LogHeads func() (byWriter bool, keys, refused string)

	// Settings gives the admin the store's configuration.
	Settings *Settings
	// Parameters is the organisation's policy (parameters.go).
	Parameters *Parameters
	// SecurityProfile is which features this installation runs, and the
	// signed manifest that records it (secprofile.go).
	SecurityProfile *SecurityProfile
	// PublicInstance is where the public instance is and what it is sent
	// (publicinstance.go).
	PublicInstance *PublicInstance
	// SwitchedOff reports whether a screen belongs to a feature the
	// security profile switches off, so the menu does not offer a door
	// that answers "switched off". Nil switches nothing off.
	SwitchedOff func(path string) bool
	// ComponentEvidence adds what this store holds as evidence to the OSCAL
	// component the Controls screen hands out: the signed feature manifest
	// on CM-7. Nil adds nothing.
	ComponentEvidence func(*oscal.ComponentDefinition)
	// Version is the build's version, for documents the admin exports.
	Version string
	// Told tells the webhooks what happened to the live site — published,
	// rolled-back, scheduled — after the fact; nil tells nobody. The same
	// events the command line sends, so a receiver does not depend on
	// which interface somebody used.
	Told func(event, commit string, pages []string)
	// Happened records something agents may start from (internal/event):
	// records in a collection changed by a person here. Nil records
	// nothing.
	Happened func(eventType, subject string)
	// DraftSSP drafts the system security plan at an impact level, from
	// the same code as quilzo compliance ssp.
	DraftSSP func(impact string) ([]byte, error)
	// KSI is Quilzo's evidence against FedRAMP 20x's Key Security
	// Indicators, as from quilzo compliance ksi.
	KSI func() (fedramp.Source, []fedramp.Result, error)
	// idle is when each browser session was last used (idle.go).
	idle idleClock
	// Types gives the admin the site's content types, so what an application
	// stores can be declared from the interface rather than only from a
	// terminal. Nil means the screen says so rather than showing none.
	// SiteName is what the public server calls this site, so anything rendered
	// here renders the same page readers get rather than one where the name is
	// blank. Empty behaves as it always did and matters only to a template that
	// prints it — which is exactly the template that failed the accessibility
	// gate when it wrapped the name in a link.
	SiteName string
	// Sources is what a template may see when this renders pages at a
	// commit: the preview, the browser's publish gate and the review. It is
	// the public site's context (public.(*Site).Sources), as `quilzo serve`
	// hands it over, so a preview shows the form and the icon a visitor
	// gets and the gate judges them. Nil draws through the public site's
	// builder all the same, from this server's own hooks: its name, menus,
	// listings and library.
	Sources func(commit string, pages map[string]any) render.Sources
	// Brand is what an operator may change about this interface's appearance:
	// its name, its accent and its mark. The zero value is Quilzo's own.
	Brand Brand
	Types *Types
	// Agents are the declared agent manifests: what a model in this store is
	// permitted to do. Nil means the screen says so rather than showing none,
	// because an empty list and no access look identical and mean opposite
	// things.
	Agents *Agents
	// AIEvidence is the evidence for AI: deployer duties, ISO/IEC 42001
	// and the AI bill of materials; nil shows none.
	AIEvidence *AIEvidence
	// Inbox is the conversations the site's assistants handed to a person.
	Inbox *Inbox
	// Members is the published site's accounts. See members.go.
	Members *MembersAdmin
	// Boards is what the site's members write. See boards.go.
	Boards *BoardsAdmin
	// MemberRecords is the records the site keeps for its members. See
	// memberrecords.go.
	MemberRecords *MemberRecordsAdmin
	// SCIM is provisioning from an identity provider. See scimadmin.go.
	SCIM *SCIMAdmin
	// AccessReview is the review of who has access, on Team. See
	// accessreview.go; nil leaves the section out.
	AccessReview *AccessReview
	// Signals is security events from the identity provider, which end the
	// sessions it vouched for. See signals.go.
	Signals *SignalsAdmin
	// SignInRisk judges each sign-in as it is made (see signins.go);
	// SignIns is where people signed in from. A session it holds back is
	// confirmed with a passkey or a fresh single sign-on, never a code sent
	// by email (SP 800-63B-4 3.1.3.1 forbids email for this).
	SignInRisk func(SignInFacts) SignInVerdict
	SignIns    *SignInHistory
	// Enrol holds the one-time links that add a person's passkey
	// (enrolment.go); EnrolBlocked says why links may not be used now,
	// such as a lockdown in force, or nothing.
	Enrol        *enrol.Store
	EnrolBlocked func(now time.Time) string
	// Lockout is smart lockout for the failures that belong to an account
	// (lockout.go).
	Lockout *lockout.Store
	// Dual is the privileged changes waiting for a second administrator
	// (dual.go).
	Dual *Dual
	// MFAFrom is when two factors became compulsory for every person here.
	// Zero, the default, is always: an installation is given a grace only
	// by setting it, and only before it, is one factor let through.
	MFAFrom time.Time
	// SessionPlace says where a request comes from, for binding sessions;
	// SessionMovedTo puts a session seen elsewhere to the rules; Reported
	// is a person saying a sign-in was not them; SignInSignal raises one
	// more signal about a person's sign-in, such as verification failing.
	SessionPlace   func(addr, agent string) SessionContext
	SessionMovedTo func(SessionMove) SignInVerdict
	Reported       func(principal, session string)
	SignInSignal   func(principal, kind, detail string)
	// Publishing is the deployment pipeline: environments, promotion and work
	// queued for later.
	Publishing *Publishing
	// Media is the asset store.
	Media *Media
	// Languages is the locale set and how much of the site each one has.
	Languages *Languages
	// Integrations is everything this store talks to: webhooks, log
	// forwarding, the identity provider and extensions.
	Integrations *Integrations
	// Assurance is the evidence: the code scanner, the generated policy, the
	// inventory, the store's own integrity, the vault and the anchors.
	Assurance *Assurance

	// Experiments are the site's A/B tests.
	Experiments *Experiments
	// Personalise is the site's personalisation rules.
	Personalise *Personalise

	// Analytics is the site's traffic, counted without a script or cookie.
	Analytics *Analytics

	// Deciders answer typed questions with a confidence gate.
	Deciders *Deciders

	// Scripts is the code the site's people wrote, and its approvals.
	Scripts *Scripts

	// Models is the model gateway: routes, budgets, today's spending.
	Models *Models
	// Connections are people's own accounts elsewhere, for agents acting
	// for them (connections.go). Nil shows the screen as unavailable.
	Connections *Connections
	// Shares are links to a draft page for somebody with no account
	// (shares.go). Nil offers no sharing.
	Shares *Shares
	// OutsideReview is the review links made with `quilzo review link`
	// and the notes and verdicts left through them, for the Review screen
	// (reviewlinks.go). Nil shows none.
	OutsideReview func() (OutsideReview, error)

	// Assistants are the site's chatbots: declared here, served by the
	// public site at /ask/NAME.
	Assistants *Assistants

	// Transfer moves whole sites in and out, and applies starters.
	Transfer *Transfer
	// Copy makes a copy of everything, to keep.
	Copy *Copy
	// Online puts this store on its owner's own account elsewhere.
	Online *Online
	// PagesOnline puts the finished pages of one person's own computer online,
	// and takes the screen of Online where it is there.
	PagesOnline *PagesOnline
	// AsItWas keeps one person's web app whole, to go back to (aswas.go).
	AsItWas *AsItWas
	// Answers is what people send to it once it is online.
	Answers *Answers
	// Desk makes this the admin of one person at their own computer: they
	// come in by a link the program hands their window, and are shown what
	// one person needs (desk.go, deskmenu.go). Nil in every other mode.
	Desk *Desk
	// Decentralised renders the published site so its IPFS identifier can be
	// computed here rather than taken from whoever stores it.
	Decentralised *Decentralised
	// Forms is what visitors sent, and the declarations that shaped it.
	Forms *Forms
	// Approvals is dual authorisation: how many people must agree before
	// anything is published, and who has.
	Approvals *Approvals
	// Waiting is everything waiting for a person that the session may
	// decide, as `quilzo approvals` lists it (internal/waiting): what
	// Approvals, Today and the assistant's waiting card show. Handed over
	// so the screens and the command line are one list and not two that
	// drifted, as they had. Nil builds the list by the same rules from
	// this server's own hooks.
	Waiting func(by Actor, now time.Time) ([]waiting.Item, error)
	// Look is where the store keeps what a topic is about (liveAbout), so
	// a screen about it is brought up to date while it is open (live.go).
	// Nil leaves screens as they were drawn.
	Look func(topic string) []lookout.Path
	// Features reach the feature packages (internal/feature).
	Features *FeatureHooks
	// Pay is payments for what the catalogue sells; nil leaves them off.
	Pay *PayHooks
	// Bookings reach who booked and how the site takes bookings. Nil
	// shows the screen saying so.
	Bookings *BookingHooks
	// Found reaches what the business says of itself and what stands between
	// the site and its customers. Nil, and the screen says so.
	Found *FoundHooks
	// Shop is what one person's web app sells from (deskgoods.go).
	Shop *ShopHooks
	// Mail is which server mail goes out by. Nil shows the screen saying so.
	Mail *MailHooks
	// Tell is who is told by mail that somebody booked, wrote or said how it
	// was. Nil shows no box for it.
	Tell *TellHooks
	// Letters are what customers are sent by themselves. Nil shows the
	// screen saying so.
	Letters *LetterHooks
	// Links are the owner's own short links, with their codes. Nil shows
	// the screen saying so.
	Links *LinkHooks
	// Next is this week's one suggestion. Nil shows none.
	Next *NextHooks
	// Reviews are what customers say, and the owner's answers. Nil shows
	// the screen saying so.
	Reviews *ReviewHooks
	// Newsletter reaches the mailing list and its issues. Nil shows the
	// screen saying so.
	Newsletter *NewsletterHooks
	// Push is notifications (app.push), on the Newsletter screen; nil
	// shows none (push.go).
	Push *PushHooks
	// Brief writes the few sentences at the top of Today (brief.go), and
	// briefs keeps each person's for the day.
	Brief  *Brief
	briefs *briefCache
	// Ask answers a question on Today with a view, and keeps the views
	// people pin (ask.go); asks holds each person's latest answer.
	Ask  *Ask
	asks *askCache
	// Federation admits the jobs other issuers vouch for at the token
	// exchange (tokenexchange.go); proofs and admitted remember the DPoP
	// proofs and identity tokens already used.
	Federation *Federation
	// ActorStanding is what an agent may do of its own, the highest role
	// and the one subtree it holds it on: the token exchange bounds what
	// an agent does for a person by it (auth.Delegate). Nil leaves only
	// the policy, checked at each request.
	ActorStanding auth.Standing
	// FeatureProgram checks and installs packages for a program's token,
	// such as a CI job's (featureapi.go).
	FeatureProgram *FeatureProgram
	// AuthZEN is the decision point gateways ask about AI systems that run
	// elsewhere (authzen.go); nil serves none.
	AuthZEN  *AuthZEN
	proofs   *dpop.Replays
	admitted *federate.Replays
	// AppRoles are the roles the installed features declare for the people
	// who work in them, which People and Provisioning can grant.
	AppRoles func() ([]auth.AppRole, error)
	// Listings are the declared queries a page can embed.
	Listings *Listings
	// Notes are the remarks people leave on a draft.
	Notes *Notes
	// Checked is the record of which pages somebody has confirmed are still
	// right, and when.
	Checked *Checked
	// Structure is classification and navigation: the vocabularies terms come
	// from, and the menus that point at pages.
	Structure *Structure
	// Assist proposes a site from a description. Nil means no model is
	// configured, which is a complete configuration and the screen says so.
	Assist *Assist
	// Skills is how the assistant goes about kinds of work. Nil keeps none.
	Skills *Skills
	// House is the rules of the site: what every agent here always or
	// never does (internal/house).
	House *house.Store
	// Profile holds what people say about themselves — a display name and a
	// way to reach them, and nothing else. Nil means the screen shows their
	// permissions and sessions and offers no details to edit.
	Profile *Profile
	// Records is the decoded-collection cache, shared across requests.
	//
	// Keyed by tree, so it can never be stale: a different content is a
	// different tree identifier. Nil is safe and means every query pays the
	// full scan, which is correct for a test and wrong for a server.
	Records *collection.Cache
	// Data gives the admin access to records. Nil means the screen says it has
	// no access rather than showing an empty list, because empty and absent
	// look identical and mean opposite things.
	Data *Data
	// Once keeps the name a new record's form is sent with, so a form sent
	// twice saves one record (internal/idempotency). Nil saves one for each
	// time it is sent.
	Once *idempotency.Store
	// API is the content API, served under /api/ so the playground can call
	// it same-origin. Nil means the routes 404, which is what a server built
	// without one should do.
	API http.Handler
	// ReloadTokens re-reads the credential store when it has changed on disk.
	// Nil means never, which is only right for a test.
	ReloadTokens func()
	// OnTokenUsed is told every token that authenticated at the admin's
	// screens, at /mcp and at the doors that share its check, so the host
	// can write down when it was last used: the store this server reads is
	// a copy refresh replaces, and the use noted in it was lost with it.
	// Nil tells nobody.
	OnTokenUsed func(tok auth.Token)
	// Throttle slows repeated authentication failures. Nil means no
	// throttling, which is only right in tests: the host wires one in from
	// configuration, and a nil check here rather than a panic means a caller
	// who forgets gets an unthrottled server rather than a crashed one — so
	// the CLI is where the wiring is asserted, by a test that walks it.
	Throttle *throttle.Limiter
	// OnAuthFailure is called when the alerting threshold is crossed, so the
	// host can write an audit record. The admin package does not open the
	// audit log itself: it does not know where it lives, and after the
	// separated-writer work it deliberately must not.
	OnAuthFailure func(source string, failures int)
	// Layouts is every template the site renders through, for the preview and
	// the accessibility check. Resolution is internal/render's, so the page
	// this shows and the page the gate judges are the page readers get.
	Layouts render.Layouts
	// DesignSet is how the design screen reads and writes the theme and the
	// layouts. Nil means the screen says so rather than half working.
	DesignSet *Design
	// SiteInstall is what a browser offers somebody installing the site,
	// as `quilzo site check` says it (public.Install), for the Design
	// screen. Nil leaves the section out.
	SiteInstall func() public.Install
	// SiteCSS is the site's own stylesheet, served at /site.css for the
	// preview alone.
	//
	// The preview renders the real page, and the real page links /site.css —
	// which the public server serves and this one did not, so every preview
	// since the feature shipped has been the right markup with none of the
	// design. That is precisely the "second renderer that can disagree" the
	// preview exists to avoid, arrived at from the other direction: not an
	// approximation of the page, but the page with its appearance missing.
	//
	// Empty means the preview is unstyled and says so, rather than 404ing a
	// stylesheet and leaving somebody to work out why.
	SiteCSS string
	// ArtColours is the palette the pictures that come with the program are
	// painted in, as the design is now.
	ArtColours func(mood string) art.Palette
	// live is the design as the host last read it, when it reads it again
	// while serving (SetDesign); nil until then, and Layouts and SiteCSS are
	// the design. See livedesign.go.
	live atomic.Pointer[liveDesign]
	tpl  *template.Template

	// Provenance is read and changed by the host, so the admin does not need
	// to know where the store keeps it. A change is made to the index as it
	// is stored then, under its lock: the command line and agents writing
	// pages record theirs at the same time, and an index loaded early and
	// saved whole lost theirs.
	LoadProvenance   func() (*provenance.Index, error)
	ChangeProvenance func(change func(*provenance.Index) error) error
	// Article50 is where each page of a commit stands under the EU AI Act's
	// Article 50(4), and whether compliance.ai_act has publishing refuse
	// the pages that do not pass. Wired by whatever can read the site's
	// layouts, which say whether a page shows its disclosure; nil leaves
	// the Provenance and Review screens without it. Publishing does not
	// ask this: the gate itself is one of ContentGates.
	Article50 func(commit string) (on bool, standings []provenance.Standing, err error)

	// CheckTypes validates a page set against the site's content types, and is
	// wired to the same schema.Store the CLI uses. Nil means no types are
	// configured, which is different from types that pass: a site with no types
	// is unconstrained, and saying so plainly is better than a silent success.
	CheckTypes func(map[string]any) []schema.Failure
	// CheckReferences reports reference fields naming a page that is not in
	// the set. Separate from CheckTypes because it is asked at a different
	// moment: CheckTypes runs on every save, and a draft that links to a page
	// nobody has written yet is ordinary work in progress. This runs only at
	// publish, which is when a reference stops being a note to yourself and
	// becomes a promise to a reader.
	//
	// Nil means the check does not run, which is the same shape as every other
	// optional field here and is what a build without types wants.
	CheckReferences func(map[string]any) []schema.Failure
	// TypeFor names the type a page must satisfy, so the editor can render the
	// declared fields rather than whatever keys the page happens to have.
	TypeFor func(page string) (schema.Type, bool)

	// Evals is agents' test sets and evaluations; see evals.go.
	Evals *Evals

	// SAML is single sign-on through SAML identity providers; nil when the
	// build was started without it. See samlauth.go.
	SAML      *SAMLAdmin
	samlState samlState

	// OIDC, when an identity provider is configured. Nil means the only way in
	// is a token, which is the default and is a complete configuration.
	OIDC *OIDC
	// SaveTokens persists a session minted after an OIDC sign-in, so it
	// survives a restart and so revoking it is possible from the CLI.
	SaveTokens func(*auth.TokenStore) error
	// Passkeys is the registered credential set, or nil on a deployment that
	// does not offer them. See passkeys.go for why this is the one screen in
	// the program that serves a script.
	Passkeys *Passkeys
	// UpdatePolicy applies an access change to the policy as it is stored
	// now, under its lock, and returns the policy as written. The change is
	// made to the stored copy rather than to the one this server read at the
	// start of the request, so a revocation made on the command line or by
	// provisioning in between is never written back over. Nil changes only
	// the copy in memory, which is what a test without a store wants.
	UpdatePolicy func(change func(*auth.Policy) error) (*auth.Policy, error)
	// Audit records an action. The admin does not open the audit log itself:
	// it does not know where the log lives, and since the writer was separated
	// out it must not.
	Audit func(action, resource string, detail map[string]string)
	// AuditRecord records a whole audit record, with its outcome and the
	// kind of actor as the writer gave them: the register and its
	// approvals write through it (approvalscreen.go), and AuditReady says
	// whether the log can take an entry before they write. Nil records
	// through Audit, and asks nothing first.
	AuditRecord func(audit.Record) error
	AuditReady  func() error
	// OnSignIn records a sign-in through the identity provider, and no
	// other: a passkey's is session.start. It was called for both, so the
	// log said the provider had vouched for somebody it never saw.
	OnSignIn func(principal, tokenID string)
	// OnBadToken is told every credential a request presented that did not
	// authenticate, and why: the shield checks it against its decoys and
	// counts a secret never issued here as a guess (internal/shield). Nil
	// tells nobody.
	OnBadToken func(r *http.Request, presented string, err error)
	// OnFailedSignIn is told of every passkey sign-in that proved nobody: a
	// credential the store does not know, or one whose signature or counter
	// does not verify, throttled or not. The shield counts it by where it
	// came from, as it counts a guessed token (internal/shield's
	// signin-failures): only tokens were told, so guessing at the passkey
	// ceremony was slowed by the throttle and stopped by nothing. A key
	// whose holder was not asked for a PIN is not told: it verified, and is
	// its holder. Nil tells nobody.
	OnFailedSignIn func(r *http.Request)
	// OnStrongSignIn is told of a sign-in by passkey or single sign-on that
	// nothing held back, so the shield never blocks its source from the
	// admin. Nil tells nobody.
	OnStrongSignIn func(r *http.Request, principal string)
	// Shield reports whether the shield has turned one of the admin's
	// features off: "uploads", "import", "feeds", "scim", "signals". Nil
	// means never.
	Shield func(target string) (until time.Time, on bool)
	// Frozen says why publishing is refused for now, if it is: the shield
	// froze it. Rolling back is never refused. Nil means never.
	Frozen func() error
	// ShieldAdmin is what the Shield screen needs. Nil shows it as not
	// available in this build.
	ShieldAdmin *ShieldAdmin
	// Interface is the agent interface at /mcp, with the OAuth server apps
	// connect through. Nil serves neither. See agentinterface.go.
	Interface *AgentInterface
	// Research is research projects. Nil says so on the screen. See
	// research.go.
	Research *Research
	// ModelDoor is the model gateway at /v1, for agents built anywhere.
	// See modeldoor.go.
	ModelDoor *ModelDoor
	// Memory is what agents remember, for the people it is about.
	Memory *MemoryAdmin
	// Reports receives the admin pages' policy violations, which browsers
	// post to public.ReportsPath; nil names no endpoint. On this origin a
	// violation is a script the admin does not run: an extension reading
	// it, or something injected.
	Reports http.Handler

	// ForVisitors is the version visitors get of a version of the draft, for
	// one person: without what is still to be written in (forvisitors.go).
	ForVisitors func(draft string) (string, error)

	// SiteAddress is where visitors find the site, "" when nobody has said.
	SiteAddress func() string

	// ContentGates is every check about the content being published, run
	// before the ones that can be waived.
	//
	// Imported under a name because this package already has a `gate` type,
	// for the screen that says up front what will refuse a publish. Two things
	// with one name and different jobs is how somebody reads the wrong one.
	//
	// Wired from cmd/quilzo rather than built here, because the checks need
	// the media library, the type registry, the claim rules and the menus, and
	// that package is the one that has them all. See internal/gate: this screen
	// ran four fewer gates than `quilzo publish` and published a draft the
	// command line refuses.
	//
	// Nil means unwired, which a build without them is. It is not a pass: the
	// handler says the checks could not run, for the same reason the command
	// line refuses when one errors.
	ContentGates func(ref string) (*publishgate.Report, []publishgate.Finding, error)

	// Locks are advisory claims on pages, so two people do not each spend an
	// afternoon on the same one. They never prevent a write — compare-and-swap
	// does that — and they expire on their own.
	Locks func() (*collab.Locks, error)
	// ChangeLocks makes a change to the claims as they are when it is made:
	// a claim taken while another was released is kept, where saving the
	// claims each had read lost one of them. A change returning
	// atomicfile.ErrUnchanged writes nothing.
	ChangeLocks func(change func(*collab.Locks) error) error

	// Posture runs the continuous misconfiguration scan. Nil means the host did
	// not wire it, and the dashboard says so rather than rendering an empty
	// page that reads as "nothing is wrong".
	Posture func() posture.Report

	// Reload re-reads credentials and access rules from disk.
	//
	// Without it the server answers from whatever it read at startup, and a
	// revoked token keeps working until somebody restarts the process. That is
	// the same failure as a session outliving its parent: revocation that does
	// not revoke, with a window measured in however long the server has been
	// up. A newly granted role is invisible for just as long, which is the same
	// bug in the direction people notice.
	Reload func() (*auth.Policy, *auth.TokenStore, error)
}

// refresh pulls current credentials and rules before a decision.
//
// Called on every request that authenticates or authorises. Re-reading two small
// JSON files per request is not the bottleneck in a CMS, and the alternative is
// a cache whose staleness is a security property.
func (s *Server) refresh() {
	if s.Reload == nil {
		return
	}
	if pol, toks, err := s.Reload(); err == nil {
		s.know(pol, toks)
	}
}

// access is who may do what, and who is signed in, as last read.
type access struct {
	policy *auth.Policy
	tokens *auth.TokenStore
}

// know keeps what was read, for every request; nil leaves what is known.
//
// Swapped in one step. Each request wrote it over the fields the others were
// reading, and on a computer that does not order one thread's writes for
// another a request could be decided by a policy half there.
func (s *Server) know(pol *auth.Policy, toks *auth.TokenStore) {
	if pol == nil {
		pol = s.PolicyNow()
	}
	if toks == nil {
		toks = s.TokensNow()
	}
	s.read.Store(&access{pol, toks})
}

// PolicyNow is who may do what, as last read: Policy until it is read again.
func (s *Server) PolicyNow() *auth.Policy {
	if a := s.read.Load(); a != nil {
		return a.policy
	}
	return s.Policy
}

// TokensNow is who is signed in, as last read: Tokens until it is read again.
func (s *Server) TokensNow() *auth.TokenStore {
	if a := s.read.Load(); a != nil {
		return a.tokens
	}
	return s.Tokens
}

// ended is why work begun in a session may not go on in it: its person
// signed out, or was signed out, since. "" when it may. Work that takes
// minutes goes on after the request that began it, and whoever had somebody
// else's session had it go on after the session was taken from them.
func (s *Server) ended(p principal) string {
	if p.TokenID == "" || s.TokensNow() == nil {
		return ""
	}
	s.refresh()
	for _, t := range s.TokensNow().Snapshot() {
		if t.ID == p.TokenID && t.Revoked {
			return "you were signed out before it was done"
		}
	}
	return ""
}

// New builds the server and parses the admin templates once.
//
// html/template rather than quilzo's own engine, and the distinction matters.
// quilzo's language is deliberately powerless because *users* write in it and
// user templates are an injection surface. These templates are ours, shipped in
// the binary, and never author-supplied — so the stdlib's contextual escaping is
// exactly right and there is no surface to remove.
func New(s *store.Store, p *auth.Policy, ts *auth.TokenStore, layouts render.Layouts) (*Server, error) {
	srv := &Server{}
	t, err := parseScreens(template.New("").Funcs(template.FuncMap{
		"icon": uiIcon, "screenicon": screenIcon,
		// Whether one person at their own computer is looking (desk.go), whom
		// a screen tells nothing of passkeys, colleagues or a command line.
		"alone":    func() bool { return srv.Desk != nil },
		"pageSaid": func(name string) string { return srv.called(name) },
		// The one button that has other people see it (pagesonline.go).
		"putword":  func() string { return srv.putWord() },
		"artSmall": art.Small,
		"kindSaid": kindSaid, "whyNot": whyNot,
		// A part of a page, drawn small; every shape is this program's own.
		"sketch": func(p section.Plain) template.HTML { return template.HTML(p.Drawn()) }, // #nosec G203 -- numbers and fixed names only
		"add":    func(a, b int) int { return a + b },
		// What a part of a page is called on every screen, never its kind.
		// A choice is kept as one word, and read as the words it is made of.
		"spaced":   func(s string) string { return strings.ReplaceAll(s, "_", " ") },
		"partname": func(kind string) string { return section.PlainOf(kind).Name },
		"swatch":   swatch,
		"markline": markLine,
		// Enough of a message to know it by, in a tab's name.
		"firstwords": func(v any) string { return plaintext.Clip(fmt.Sprint(v), 90, "…") },
		"count": func(n int) []int {
			out := make([]int, max(0, n))
			for i := range out {
				out[i] = i
			}
			return out
		},
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, errors.New("dict takes names and values")
			}
			out := map[string]any{}
			for i := 0; i < len(kv); i += 2 {
				k, ok := kv[i].(string)
				if !ok {
					return nil, errors.New("dict: a name is a string")
				}
				out[k] = kv[i+1]
			}
			return out, nil
		},
		"toneicon":  toneIcon,
		"iconNames": icons.Names,
		// signedOutIcon is the mark in the built-in colours, inline, for the
		// pages somebody sees before signing in: /icon.svg carries the
		// operator's colour and is served only to the signed in, so without
		// this the browser asks for /favicon.ico and is told 401.
		"signedOutIcon": func() template.URL {
			return template.URL("data:image/svg+xml," + url.PathEscape(MarkSVG("#0842a0")))
		},
		"pct": func(f float64) float64 { return f * 100 },
		// cite is a passage's number as an answer cites it: [1] is the
		// first. The console numbered its passages from 0, so every
		// citation pointed at the row below the one it meant.
		"cite": func(i int) int { return i + 1 },
		// measure is a research value as a report states it.
		"measure": research.Format,
		// sentence capitalises the first letter, for a word stored in
		// lower case and shown on its own: a severity, a state.
		"sentence": func(v any) string {
			s := fmt.Sprint(v)
			if s == "" {
				return s
			}
			r, n := utf8.DecodeRuneInString(s)
			return string(unicode.ToUpper(r)) + s[n:]
		},
		// initial is the letter a name begins with, for the mark beside a
		// service: its own logo is not ours to draw.
		"initial": func(s string) string {
			r, _ := utf8.DecodeRuneInString(strings.TrimSpace(s))
			return string(unicode.ToUpper(r))
		},
		// severities is the order severities are listed in: worst first,
		// whatever order a map would range them in.
		"severities": func() []string { return []string{"critical", "high", "medium", "low", "info"} },
		// editable is whether a picture of a kind can be cut and turned here.
		"editable": media.Editable,
		// plural is a count with its noun: "1 advisory", "8 advisories".
		"plural":   countOf,
		"mendAt":   mendAt,
		"paidFrom": public.PaidFrom,
		// fixparts splits a fix into the command to run and the words
		// after its shell comment, so the words are read as words.
		"fixparts": fixParts,
		// fixfor is a finding's fix with the holder of its token, shown
		// beside it, in place of HOLDER (posture.FixFor).
		"fixfor": posture.FixFor,
		// deref reads a yes or no a tool may not have given; the template
		// checks for nil before calling it.
		"deref": func(b *bool) bool { return b != nil && *b },
		"short": func(id string) string {
			if len(id) > 12 {
				return id[:12]
			}
			return id
		},
		// A moment, stated rather than described relative to now. "ago" is
		// right for history and wrong for a schedule: a publication set for
		// next Tuesday rendered through it reads "just now", because
		// time.Since of a future instant is negative and every branch below
		// assumes it is not.
		"when": func(unix int64) string {
			if unix == 0 {
				return "—"
			}
			return time.Unix(unix, 0).UTC().Format("15:04 on 2 Jan 2006") + " UTC"
		},
		// A credential id as a form value. base64url because that is what
		// WebAuthn uses everywhere else, and mixing encodings for one
		// identifier is how a lookup silently stops matching.
		"b64": func(b []byte) string {
			return base64.RawURLEncoding.EncodeToString(b)
		},
		"ago": func(unix int64) string { return agoAt(unix, time.Now()) },
		// bytes is a file size as a person reads it: "2.4 MB", not 2411954.
		"bytes": humanBytes,
		// shown is a value from the audit log with its control characters
		// made visible (logs.go).
		"shown": shown,
	}))
	if err != nil {
		return nil, fmt.Errorf("admin templates: %w", err)
	}
	srv.Store, srv.Policy, srv.Tokens, srv.Layouts = s, p, ts, layouts
	srv.briefs, srv.asks = &briefCache{}, &askCache{}
	srv.proofs, srv.admitted = &dpop.Replays{}, &federate.Replays{}
	srv.Records, srv.tpl, srv.flashKey, srv.trails = collection.NewCache(), t, newFlashKey(), ownTrails()
	return srv, nil
}

// ownTrails is which screens draw a breadcrumb trail of their own, longer
// than the one way up render adds (Agents › Runs), read from the templates
// once. Read rather than listed, so a screen that gains a trail loses the
// second one without anybody remembering.
func ownTrails() map[string]bool {
	out := map[string]bool{}
	files, err := fs.Glob(assets, "assets/*.html")
	if err != nil {
		return out
	}
	for _, f := range files {
		name := stdpath.Base(f)
		if name == "layout.html" {
			continue
		}
		if b, rerr := fs.ReadFile(assets, f); rerr == nil && bytes.Contains(b, []byte(`aria-label="Breadcrumb"`)) {
			out[name] = true
		}
	}
	return out
}

// fixPart is a run of a fix's note: words, or a command it names.
type fixPart struct {
	Text string
	Code bool
}

// fixWords is a fix as a command and the note that follows it.
type fixWords struct {
	Cmd  string
	Note []fixPart
}

// fixParts splits "quilzo auditlog head --save  # or `auditlog witness`"
// into the command and a note of words and commands, the backticks gone.
func fixParts(fix string) fixWords {
	cmd, note, ok := strings.Cut(fix, " # ")
	if !ok {
		if !strings.Contains(fix, "`") {
			return fixWords{Cmd: fix}
		}
		// Words that name a command: the words as words.
		cmd, note = "", fix
	}
	out := fixWords{Cmd: strings.TrimSpace(cmd)}
	for i, seg := range strings.Split(strings.TrimSpace(note), "`") {
		if seg != "" {
			out.Note = append(out.Note, fixPart{Text: seg, Code: i%2 == 1})
		}
	}
	return out
}

// countOf is a count with its noun, for a template whose count may be any
// integer type: "1 advisory", "8 advisories", "0 pages".
func countOf(n any, one, many string) string {
	v := reflect.ValueOf(n)
	var i int64
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i = v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		i = int64(v.Uint())
	default:
		return fmt.Sprint(n) + " " + many
	}
	if i == 1 {
		return "1 " + one
	}
	return strconv.FormatInt(i, 10) + " " + many
}

// errNoCredential means nothing was presented, as distinct from something
// being rejected.
//
// The two used to be one error, and the sign-in screen showed "no token" in a
// red alert box to everybody arriving for the first time — announcing a
// failure to somebody who had not yet done anything. An error message is for
// something that went wrong, and opening a page you are not signed in to is
// not that.
var errNoCredential = errors.New("no token")

// principal is who the current request is acting as.
type principal struct {
	Name string
	// StepUp is why this session must prove its person before anything
	// else; empty when it need not. Bound is where it was issued to. See
	// signins.go.
	StepUp, Bound string
	// Role is the role the *token* carries, which may be narrower than the one
	// the policy grants Name. It was captured here and then used only to print
	// "Signed in as … (role)" in the header — a decorative field that looked
	// like an enforced one.
	Role auth.Role
	// Scope is the subtree the token is confined to, from `token issue --on`.
	// It was not captured at all, so a token issued for /blog reached every
	// screen in the interface.
	Scope string
	// Limits is what the token itself narrows, over and above the role: it may
	// be read-only, or restricted to particular content types or locales.
	//
	// Dropped here for a long time. authenticate() kept the principal's name
	// and the token's role and discarded the rest, so `--read-only` was
	// enforced in internal/api — the one place that reads the token directly —
	// and nowhere else. A read-only token could save a page and publish it
	// through this interface, which is the interface most people use.
	Limits auth.Scope
	// TokenID and Session identify the credential itself, so signing out can
	// revoke the session it was issued for rather than only forgetting it.
	TokenID string
	Session bool
	// Level is the assurance level the request is made at (auth.Token.Level)
	// and Methods how its session was signed in to; Bearer says the
	// credential came in an Authorization header rather than the session
	// cookie a browser holds. Grace is set while one factor is still let
	// through, with the date two become compulsory.
	Level   int
	Methods []string
	Bearer  bool
	Grace   string
	// Active is when a person last used the session as the credential store
	// records it (auth.Token's Active), where the idle clock starts a
	// session this process has not seen (idle.go).
	Active int64
}

// firstFactorOnly is what a session signed in with a token alone is told:
// a token is one factor, and a person's every request carries two.
const firstFactorOnly = "You signed in with a token, which is one factor. Confirm it is you with your passkey, " +
	"or sign in again through single sign-on."

// ssoFirstFactorOnly is what a single sign-on is told when the identity
// provider did not say it used more than one factor.
const ssoFirstFactorOnly = "Your organisation's sign-in did not say it used a second factor, so it counts as one. " +
	"Confirm it is you with your passkey."

// mfaEnforced reports whether two factors are compulsory now: from
// MFAFrom, the end of the grace an installation was given when two
// factors became the rule.
func (s *Server) mfaEnforced(now time.Time) bool { return !now.Before(s.MFAFrom) }

// authenticate resolves a request to a principal.
//
// Bearer token only. There is no password form, which removes password storage,
// reset flows, and credential stuffing in one go — and pasting a token is not a
// cognitive function test, which is what WCAG 2.2 3.3.8 is about.
func (s *Server) authenticate(r *http.Request) (principal, error) {
	s.refresh()
	if s.Desk != nil {
		return s.Desk.principal(r)
	}
	header := r.Header.Get("Authorization")
	// A bearer token in any case of the scheme; anything else is presented
	// whole, and refused as before.
	raw := strings.TrimSpace(header)
	if t, scheme := auth.Presented(header); scheme == "Bearer" {
		raw = t
	}
	bearer := raw != ""
	if raw == "" {
		if c, err := r.Cookie("quilzo_token"); err == nil {
			raw = c.Value
		}
	}
	if raw == "" {
		return principal{}, errNoCredential
	}
	tok, err := s.TokensNow().Authenticate(raw, time.Now())
	// A session waiting to prove its person is let this far, carrying why,
	// and requireAuth sends it nowhere but "Confirm it's you".
	if err != nil && !(errors.Is(err, auth.ErrStepUp) && tok != nil) {
		if s.OnBadToken != nil {
			s.OnBadToken(r, raw, err)
		}
		return principal{}, err
	}
	// The screens are for people: an agent acting for one is served at
	// /mcp, /a2a and the content API, as itself and its person.
	if tok.Delegated() {
		return principal{}, auth.ErrDelegated
	}
	// Written down where `quilzo token list` reads it, as /mcp's use is.
	// The screens told nobody, so every session somebody signed in to with
	// a passkey or an identity provider was listed as used "never", the
	// one in use that minute among them.
	if s.OnTokenUsed != nil {
		s.OnTokenUsed(*tok)
	}
	p := principal{
		Name: tok.Principal, Role: tok.Role, Scope: tok.Resource,
		Limits: tok.Scope, TokenID: tok.ID, Session: tok.IsSession(), StepUp: tok.StepUp,
		Bound: tok.Bound, Level: tok.Level(), Methods: tok.Methods, Bearer: bearer,
		Active: tok.Active}
	// Two factors on every request a person makes (SP 800-63B-4 AAL2), not
	// only at the sign-in form: a token pasted into the form, or sent in a
	// header, is one, and the session it makes waits for a passkey as a
	// held session does. Before MFAFrom it is let through, and told when
	// that ends.
	if p.Level < 2 {
		if s.mfaEnforced(time.Now()) {
			if p.StepUp == "" {
				p.StepUp = firstFactorOnly
				if slices.Contains(p.Methods, auth.MethodSSOOneFactor) {
					p.StepUp = ssoFirstFactorOnly
				}
			}
		} else {
			p.Grace = s.MFAFrom.UTC().Format("2 January 2006")
		}
	}
	// Whoever may approve a decision, accept a risk, publish outside the
	// organisation or administer signs in with a method that cannot be
	// phished (approvalscreen.go). A single sign-on whose provider said
	// only that it used two factors is two factors, and a code typed from
	// a phone is typed as readily into a copy of this page: such a session
	// waits for the person's passkey as a held one does.
	if p.StepUp == "" && p.Session && p.Level >= 2 && !auth.PhishingResistant(p.Methods) && s.mustResistPhishing(p.Name) {
		p.StepUp = phishableSignIn
	}
	return p, nil
}

// linksTo is the references pointing at a page, in the current draft.
//
// Empty when there is no type store, which is honest: without one nothing
// knows which fields are references, so "nothing points here" would be a
// claim rather than an answer.
func (s *Server) linksTo(name string) []schema.Link {
	if s.Types == nil || s.Types.Load == nil {
		return nil
	}
	st, err := s.Types.Load()
	if err != nil || st == nil {
		return nil
	}
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		return nil
	}
	return st.LinksTo(pages, name)
}

// can checks a permission and writes the refusal itself if there is one.
//
// The refusal says which role was needed. "Forbidden" with no explanation makes
// someone guess or ask an admin for more than they need, which is how access
// creeps upward.
func (s *Server) can(w http.ResponseWriter, r *http.Request, p principal,
	act auth.Action, resource string) bool {

	// The token's own limits first, because they cap the session regardless of
	// what the principal may do in general. A publisher holding a read-only
	// token is, for this request, not a publisher — that is the entire reason
	// to issue one.
	//
	// All of them, through the shared check. This used to consult only
	// Limits — the read-only/type/locale dimensions — and ignore the two the
	// README advertises first: `--role reader` and `--on /path`. The token's
	// role was captured into the principal and used to render a label, which
	// is how it passed for enforcement. The consequence was not subtle: a
	// credential issued `--role reader` to an administrator was refused a
	// publish on the command line and could POST /people/grant here to make
	// anybody an admin, because Evaluate was asked about the person and never
	// about the credential.
	//
	// A permission granted on its own (auth's permission.go) is capped by the
	// credential's path and limits rather than its role, as on the command
	// line, so the decision is made first and then capped: a reader holding
	// approve on one agent uses it through their own session, and an
	// administrator's reader-capped credential still cannot, because their
	// approve comes from the role.
	d := s.PolicyNow().Evaluate(p.Name, act, resource)
	err := auth.CheckGranted(d, p.Role, p.Scope, p.Limits, act, resource)
	if why := s.contentLimit(p, act, resource); err == nil && why != "" {
		err = errors.New(why)
	}
	if err != nil {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusForbidden,
			"Title": "Not permitted", "Principal": p,
			"Heading": "This credential cannot do that",
			"Body":    err.Error(),
		})
		return false
	}
	if d.Allowed {
		return true
	}
	s.render(w, r, "message.html", map[string]any{"Status": http.StatusForbidden,
		"Title": "Not permitted", "Principal": p,
		"Heading": "You cannot do that here",
		"Body":    d.Reason,
	})
	return false
}

// allows is can without an answer written: whether a person, through this
// session, may act on a resource, for deciding what a screen shows.
func (s *Server) allows(p principal, act auth.Action, resource string) bool {
	if s.PolicyNow() == nil {
		return true
	}
	d := s.PolicyNow().Evaluate(p.Name, act, resource)
	return d.Allowed && auth.CheckGranted(d, p.Role, p.Scope, p.Limits, act, resource) == nil &&
		s.contentLimit(p, act, resource) == ""
}

// contentLimit is why a credential limited to some content types or
// languages may not act on a page, or "" when it may: by the type the page
// is bound to and the language its own fields give, in the draft or else on
// the live site, as the content API reads both.
//
// can and allows asked CheckCredential, which can answer for a collection
// and not for a page, whose type and language only the store holds. So an
// administrator's token issued `--types policy` saved the product pages
// here, and one issued `--locales fr` the English ones, while the content
// API refused the same token the same pages. The whole site and the areas
// are no one type or language, and are not asked.
func (s *Server) contentLimit(p principal, act auth.Action, resource string) string {
	if !p.Limits.LimitsContent() || auth.IsArea(resource) || strings.Trim(resource, "/") == "" {
		return ""
	}
	page := strings.Trim(resource, "/")
	fields, ok := s.pageFieldsAt(site.RefDraft, page)
	if !ok {
		fields, _ = s.pageFieldsAt(site.RefLive, page)
	}
	return s.fieldsLimit(p, act, page, fields)
}

// fieldsLimit is contentLimit for a page as given rather than as stored: by
// the type its name is bound to and the language these fields give. A save
// asks it of the page as the form leaves it, as the content API's PUT asks
// it of its body, because can asks about the page before the form is read:
// a token issued `--locales fr` saved the French page as English, and
// started English pages, here.
func (s *Server) fieldsLimit(p principal, act auth.Action, page string, fields any) string {
	if !p.Limits.LimitsContent() {
		return ""
	}
	typeName := ""
	if s.Types != nil && s.Types.Load != nil {
		if st, err := s.Types.Load(); err == nil && st != nil {
			typeName = st.Bound[page]
		}
	}
	return p.Limits.Why(act, typeName, auth.PageLocale(fields))
}

// pageFieldsAt is one page as a ref holds it, read by itself. Not through
// site.PagesAt, which answers a copy of every page: a screen asks allows of
// each row it lists, and for a limited credential that copied the whole
// draft once a row.
func (s *Server) pageFieldsAt(ref, page string) (any, bool) {
	cid := s.Store.GetRef(ref)
	if cid == "" {
		return nil, false
	}
	c, err := s.Store.GetCommit(cid)
	if err != nil {
		return nil, false
	}
	tree, err := s.Store.GetTree(c.Tree)
	if err != nil {
		return nil, false
	}
	oid, ok := tree[page]
	if !ok || s.Store.IsTree(oid) {
		return nil, false
	}
	var fields any
	if err := s.Store.GetBlob(oid, &fields); err != nil {
		return nil, false
	}
	return fields, true
}

// Asking the authorisation question about the page, and not about the site.
//
// # What was wrong
//
// The policy supports a binding scoped to part of the site — `--on /blog`,
// which the README describes as enforced, and `--deny` on a path, which the
// people screen renders as a rule. Eight handlers here read a page name out of
// the request and then asked whether the caller could act on "/".
//
// That is wrong in both directions at once, and only one of them is visible.
//
// covers("/blog", "/") is false, so an author granted author on /blog was
// refused everything: the pages list, their own page's notes, a review date on
// a page inside their scope. The editor rendered and every control in it
// answered 403. Somebody narrowed to part of the site could not use the
// browser at all.
//
// And a deny scoped to a path never matched, because the target was always
// "/". A principal holding admin on "/" and denied author on /about was
// refused by the command line and permitted here:
//
//	quilzo note add about "…"                  denied author on /about
//	POST /notes/add page=about text=…          200, and the note was written
//
// The browser is the surface where the deny is *displayed*, which makes this
// the worse half: somebody reads the policy on the people screen, sees the
// rule, and believes it.
//
// # The shape of the fix
//
// canPage for the handler that knows the name, canAnywhere for the screen that
// is about to list things and does not know a name yet. A test walks this
// package's source and fails when a handler reads a page name and authorises
// "/", because this is a convention and the convention is what did not hold.

// canPage is can() for a handler that knows which page it is about.
func (s *Server) canPage(w http.ResponseWriter, r *http.Request, p principal,
	act auth.Action, page string) bool {

	return s.can(w, r, p, act, pageResource(page))
}

// canAnywhere is the gate for a screen that lists things it has not named yet.
//
// It asks whether the caller may do this anywhere at all, and the screen then
// asks the per-page question for every row it is about to show. Weak on
// purpose: it decides whether the screen opens, not what is on it.
func (s *Server) canAnywhere(w http.ResponseWriter, r *http.Request,
	p principal, act auth.Action) bool {

	// The decision is allowsAnywhere's, so a screen that offers a link by
	// asking that and the handler the link opens by asking this cannot come
	// to different answers. Only the refusal is written here: when the answer
	// is no, can on "/" is no as well, and it says why.
	if s.PolicyNow() != nil && s.allowsAnywhere(p, act) {
		return true
	}
	return s.can(w, r, p, act, "/")
}

// allowsAnywhere is canAnywhere without an answer written: whether somebody
// may do this somewhere in the site's content, through this session, for
// deciding what a screen offers before it names a page, and whether a screen
// offers a way into one that canAnywhere gates.
//
// The content and not the areas, as auth.Policy.Anywhere reads it, so an
// analyst's grant on /@security does not open the Pages list. The credential's
// own limits still apply. Its role cap and its read-only and type dimensions
// are site-wide by nature — a read-only token is read-only everywhere — so
// they are asked here in full. Only its path dimension is asked about itself
// rather than about "/", because a token scoped to /blog failing to cover
// "/" is the same wrong question this function exists to stop asking.
//
// Each place is asked as can asks, the decision there capped by the
// credential (auth.CheckGranted), so a permission granted on its own is
// capped by the credential's path and limits rather than its role. Asked of
// the role, a reader granted use-models, signed in with a reader's session,
// was refused the question box the grant is for.
func (s *Server) allowsAnywhere(p principal, act auth.Action) bool {
	if s.PolicyNow() == nil {
		return s.allows(p, act, "/")
	}
	within := strings.TrimSpace(p.Scope)
	if within == "" {
		within = "/"
	}
	for _, b := range s.PolicyNow().Snapshot() {
		if b.Principal != p.Name || b.Deny || auth.IsArea(b.Resource) {
			continue
		}
		d := s.PolicyNow().Evaluate(p.Name, act, b.Resource)
		if d.Allowed && auth.CheckGranted(d, p.Role, p.Scope, p.Limits, act, within) == nil {
			return true
		}
	}
	return s.allows(p, act, "/")
}

// pageResource is the resource path for a page name.
//
// Refused rather than repaired, the same rule the command line's gate follows
// and for the same reason: a name that does not survive path.Clean is not a
// page this store holds, and cleaning it quietly would authorise one path and
// act on another. "/" is the strict answer, since only a binding on the whole
// site covers it.
func pageResource(page string) string {
	page = strings.TrimSpace(page)
	if page == "" || strings.HasPrefix(page, "-") {
		return "/"
	}
	res := "/" + strings.TrimPrefix(page, "/")
	if stdpath.Clean(res) != res {
		return "/"
	}
	return res
}

// renderTypeFailures explains a refused save.
//
// The status is 422 rather than 400: the request was well formed and the person
// is allowed to make it, but the content does not satisfy the shape the site
// declared. A 400 would suggest they had done something wrong mechanically, and
// they have not.
func (s *Server) renderTypeFailures(w http.ResponseWriter, r *http.Request,
	p principal, page string, failures []schema.Failure) {

	s.render(w, r, "message.html", map[string]any{"Status": http.StatusUnprocessableEntity,
		"Title": "Not saved", "Principal": p,
		"Heading":  "This does not match its content type",
		"Page":     page,
		"Failures": failures,
	})
}

// renderConflict explains a refused save.
//
// 409 rather than 500: nothing failed. Somebody else got there first, which is
// a normal outcome of two people working, and a 500 would send an operator
// looking at logs for a problem that is not there.
func (s *Server) renderConflict(w http.ResponseWriter, r *http.Request, p principal, page string,
	c *site.Conflict) {

	s.render(w, r, "conflict.html", map[string]any{"Status": http.StatusConflict,
		"Nav": "pages", "Title": "Not saved", "Principal": p,
		"Page": page, "Conflict": c,
	})
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string,
	data map[string]any) {

	// Everything the shell needs, resolved here rather than in each handler.
	//
	// Set in one place because a screen added later cannot forget it. The
	// earlier version required each handler to pass "Nav", and a handler that
	// did not made the template compare a nil against a string — which surfaces
	// as a half-rendered page rather than as a failure, so it is exactly the
	// kind of mistake that ships.
	if _, ok := data["Nav"]; !ok {
		data["Nav"] = ""
	}
	navKey, _ := data["Nav"].(string)
	if s.Desk != nil {
		s.deskWords(data)
	}
	if own := deskPages[name]; s.Desk != nil && own != "" {
		if name == "review.html" {
			data["Shown"], data["Site"], data["Online"] = s.Store.GetRef(site.RefDraft), s.siteAddress(), s.sentByItself()
			// The entry of the menu leads here, so a way back to it led here too.
			data["Crumb"] = nil
		}
		if name == "history.html" {
			data["Online"] = s.sentByItself()
		}
		name = own
	}

	theme := themeOf(r)
	next, nextLabel := nextTheme(theme)
	data["Theme"] = theme
	data["ThemeNow"] = themeLabel(theme)
	data["ThemeNext"] = next
	data["ThemeNextLabel"] = nextLabel

	// Whether the navigation is showing, and therefore what the control does.
	// Resolved here for the same reason the theme is: a screen added later
	// cannot forget it.
	data["SidebarHidden"] = sidebarHidden(r)

	// A store that has moved is a copy, whichever screen of it is open.
	if s.Online != nil && s.Online.Moved != nil {
		data["MovedTo"] = s.Online.Moved()
	}
	// And one whose day's allowance is running out says so while there is time
	// to do something about it.
	if s.Online != nil && s.Online.Used != nil {
		if m, err := s.Online.Used(r.Context()); err == nil && m.Near() {
			data["Allowance"] = m
		}
	}

	// Where the preference toggles come back to.
	//
	// Every response here sets Referrer-Policy: no-referrer, so the browser
	// tells the toggle nothing about where it was pressed. The screen has to
	// say so itself, and it says so from here for the same reason as the two
	// above: a screen added later cannot forget it.
	//
	// Passed through safeLocalPath on the way out as well as on the way back
	// in. It is this server's own URL and so it is already local, but a value
	// written into a form is a value somebody can read, edit and post — and
	// the check on return is the one that matters either way.
	data["Here"] = safeLocalPath(r.URL.Path, r.URL.RawQuery)

	// The interface's one script, allowed by a nonce that is this response's
	// alone. It adds what a browser cannot do on its own — the command
	// palette, keyboard shortcuts — and every screen still works without it.
	// A page that set its own policy (the passkey screens, which carry a
	// script of their own) keeps it, and its nonce covers this script too.
	h := w.Header()
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src") {
		if n, err := nonce(); err == nil {
			if _, set := data["Nonce"]; !set {
				data["Nonce"] = n
			}
			h.Set("Content-Security-Policy", csp+"; script-src 'nonce-"+n+"'")
		}
	}
	if p, ok := data["Principal"].(principal); ok {
		data["Initial"] = initialOf(p.Name)
		data["Holding"] = s.holding(p)
		// The page tells the server somebody is there, warns before the
		// end and offers to sign in again in place, only where the end
		// applies (idle.go).
		if p.Session && fromBrowser(r) {
			data["IdleSeconds"] = int(s.idleFor(p.Name).Seconds())
		}
		// A refusal is about nothing that changes.
		if _, refused := data["Status"].(int); !refused && name != "message.html" {
			data["LiveAt"] = s.liveAddress(r, p)
		}
	}

	// The documentation link for the screen being rendered, so the footer link
	// means "help with this" rather than "help".
	//
	// A whole URL rather than an anchor the template concatenates. The manual
	// is published separately now, and a template that builds
	// "/docs#{{.Doc}}" against an external site would have to know the host —
	// which is how a relative link to a page that no longer exists survives a
	// move and 404s quietly on every screen.
	data["Brand"] = s.Brand.Label()
	data["BrandMark"] = s.Brand.Initial()
	data["BrandStyle"] = s.Brand.Style()
	data["DocURL"] = DocURL(docFor(navKey))
	data["DocsBase"] = DocsBase
	if s.Desk != nil {
		data["DocURL"], data["DocsBase"] = deskHelp(navKey), deskHelp("")
	}
	// The mark, from the one place it is defined.
	data["MarkPath"] = MarkPath
	data["MarkLoop"], data["MarkTail"] = MarkLoop, MarkTail

	// Where the name in the bar goes: where signing in goes.
	data["Home"] = startPath(r)

	// The navigation itself, filtered to what this person may use and sorted
	// into the order they chose.
	if p, ok := data["Principal"].(principal); ok {
		data["Nav"] = navKey
		menu, path := s.navigation(r, p, navKey), r.URL.Path
		if name == "deskpublish.html" {
			path = "/online" // the two halves of one press are one screen to them
		}
		data["NavGroups"], data["Tabs"] = menu, tabsOf(menu, path)
		// The way up, from any screen below a destination; see layout.html.
		if _, set := data["Crumb"]; !set && !s.trails[name] {
			if c, found := s.crumbFor(r, p, navKey); found {
				data["Crumb"] = c
			}
		}
	}
	// The way out of a message, which every handler's refusal shares: back
	// to where the person was, never a fixed screen. See wayBack.
	if name == "message.html" {
		if _, set := data["Back"]; !set {
			data["Back"] = wayBack(r, data)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// A status other than 200 is passed in rather than written by the
	// handler first: once a status is written the headers are sent, and the
	// policy above, which lets this page's script run, would be lost.
	if st, ok := data["Status"].(int); ok && st != 0 {
		w.WriteHeader(st)
	}
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		// The status is already sent by now, so this can only be logged, not
		// turned into a clean error page.
		fmt.Fprintf(w, "\n<!-- render error: %v -->", err)
	}
}

// securityHeaders applies the same posture as the rest of the project.
//
// The CSP forbids inline script and every external origin. The admin needs no
// script at all, so this is not a restriction anyone has to work around — it is
// a statement that there is nothing to execute, enforced by the browser as well
// as by the architecture.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", adminPolicy("'none'"))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		// A window this origin opens, or that opens it, shares no handle
		// with the other: no window.opener to navigate, no process to share
		// with a page somebody else controls.
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// Nothing here is meant to be embedded by another site — not the
		// pages, and not the media, which is behind a sign-in anyway.
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		// Device capabilities this interface never uses, switched off so a
		// page it renders cannot ask for them either. Credentials are left
		// at the default, which is this origin: passkeys need it.
		h.Set("Permissions-Policy",
			"camera=(), microphone=(), geolocation=(), payment=(), usb=(), "+
				"serial=(), hid=()")
		// Not stored, by the browser or anything in between.
		//
		// Five handlers said so and the rest said nothing, so the pages
		// listing people, tokens, audit entries and security events were
		// cacheable — on a shared machine, the back button after signing out
		// showed them. A default here, rather than a line per handler: a
		// screen added later is covered without anybody remembering. The
		// few responses that should be cached — the stylesheet, media
		// addressed by its own hash — set their own value, which replaces
		// this one.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// adminPolicy is the interface's content security policy, with the one
// directive that differs between responses supplied.
//
// manifest-src is the one directive this needed to become installable. It
// permits a JSON file from this origin and nothing else — no script, no
// fetch, no capability the interface did not already have.
//
// frame-src 'self' is what lets the editor show the real page beside the
// form. The framed document is /preview/NAME, served by this same server
// under this same policy, so nothing inside it can execute either.
//
// frame-ancestors is 'none' everywhere except that document. It used to be
// 'none' there too, beside a comment saying this origin may frame itself —
// which 'none' forbids, so the editor's preview was a grey box in every
// browser that enforces the directive, which is all of them.
//
// media-src 'self' because a preview of a page with a film on it is a
// preview of that page.
//
// connect-src 'self' so the one script can send what a form would, without
// loading the page again: the menu control hides the sidebar at once. It
// reaches nothing a form could not, since form-action is 'self' already,
// and no other origin.
func adminPolicy(frameAncestors string) string {
	return "default-src 'none'; style-src 'self'; img-src 'self' data:; " +
		"font-src 'self'; connect-src 'self'; " +
		"media-src 'self'; manifest-src 'self'; frame-src 'self'; " +
		"form-action 'self'; frame-ancestors " + frameAncestors +
		"; base-uri 'none'"
}

// MaxRequestBody caps a POST. Without a limit a single request can make the
// process allocate until it dies, which needs no credential and no cleverness.
const MaxRequestBody = 2 << 20 // 2 MiB

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodPut {
			next.ServeHTTP(w, r)
			return
		}
		// A file upload is exempt here and limited by its own handler, which
		// applies MaxUpload. Wrapping it twice would leave the tighter limit
		// in place: MaxBytesReader wraps the body it is given, so the 2 MiB
		// intended for a form would still be the effective cap and every
		// photograph larger than a paragraph of text would be refused with an
		// error about the request body. The limit is not removed, it is moved
		// to the handler that knows what is being sent.
		if FileBody(r) > 0 {
			next.ServeHTTP(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBody)
		next.ServeHTTP(w, r)
	})
}

// FileBody is the most a request may send when its route is one that
// carries a file rather than a form, the limit its own handler applies, and
// zero for every other request.
//
// The one list of them, for limitBody, which leaves these to their handlers,
// and for the listener (internal/listen), which gives one of these bodies the
// time its size takes at the slowest rate worth serving, once its handler
// knows who is sending and calls listen.Receive, and any other body what the
// public site gives a request. The admin runs with no deadline on the whole
// request so that a recording can take as long as the link takes, and while
// that was so for every route, a POST to /signin that sent a byte every few
// seconds was held for as long as its sender liked.
func FileBody(r *http.Request) int64 {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		return 0
	}
	switch r.URL.Path {
	case uploadPath:
		return MaxUpload
	case exportUploadPath:
		return MaxExportUpload + 1<<20
	case recordUploadPath:
		return MaxRecordUpload + 1<<20
	case evidenceImportPath:
		return evidence.MaxFile + 1<<20
	case memberDecidePath:
		return memberDecideBody
	case memberBringPath:
		return memberBringBody
	case restorePath:
		return MaxCopy + 1<<20
	case importPath:
		return MaxImport
	}
	return 0
}

// uploadPath is the one route that carries a file rather than a form.
//
// Named here rather than written twice, so the exemption in limitBody and the
// registration in Handler cannot drift apart — a mismatch would silently
// restore the 2 MiB cap on uploads, which is exactly the bug this constant
// exists to prevent.
const uploadPath = "/media/upload"

// exportUploadPath is the other: the file a site's last home exported, to
// bring it here (make.go).
const exportUploadPath = "/make/import-file"

// importPath is where pages are brought in (transfer.go). It was not among
// these: a file of more than 2 MB was refused with the words that 64 is the
// most.
const importPath = "/transfer/import"

// recordUploadPath is the third: a spreadsheet or calendar brought into a
// collection.
const recordUploadPath = "/records/import"

// restorePath is where a copy to open again is sent (copy.go).
const restorePath = "/transfer/restore"

// LivePath is where an open screen hears that what it is about has changed
// (live.go).
const LivePath = "/live"

// connectionsPath is the screen.
const connectionsPath = "/connections"

// skillsPath is how the assistant goes about kinds of work.
const skillsPath = "/skills"

// rulePath is one rule of the site, to write or change.
const rulePath = "/skills/rule"

// connectionsDocuments is where each service's own copy of this
// installation's document is served.
const connectionsDocuments = "/connections/client/"

// connectionsAnswers is where each service sends a person back to.
const connectionsAnswers = "/connections/callback/"

// ConnectionsDocumentPath is where this installation's Client ID Metadata
// Document is served (connections.go), and so its client id at a server
// that takes those: another Quilzo's authorization server registers apps
// no other way. Exported because the connect command gives that address
// as the client id, and one spelling of it cannot drift from the route.
const ConnectionsDocumentPath = "/connections/client.json"

// SignalsPath is where the identity provider's transmitter pushes security
// events (signals.go). Exported because the command that connects a stream
// tells the transmitter this address, and one spelling of it cannot drift
// from the route it names.
const SignalsPath = "/sso/signals"

// sameSiteOnly refuses cross-origin state changes.
//
// The admin authenticates with a cookie, and a cookie is sent by the browser on
// any request to this origin — including a form on somebody else's page posting
// to /publish. That is CSRF, and it needs no vulnerability in this code beyond
// accepting the request.
//
// SameSite=Strict on the cookie is the primary defence and stops the browser
// sending it at all. This is the second line, because a defence that depends on
// one attribute being set correctly forever is one line too few: `Sec-Fetch-Site`
// is sent by current browsers and states the relationship directly, and `Origin`
// covers the rest. A request that says it came from elsewhere is refused for any
// method that changes something.
// reporting names where the browser reports what the policy refused.
func (s *Server) reporting(next http.Handler) http.Handler {
	if s.Reports == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if csp := h.Get("Content-Security-Policy"); csp != "" {
			h.Set("Content-Security-Policy", public.WithReporting(csp))
			h.Set("Reporting-Endpoints", `csp="`+public.ReportsPath+`"`)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sameSiteOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodPut &&
			r.Method != http.MethodDelete {
			next.ServeHTTP(w, r)
			return
		}
		// A browser's violation report changes nothing and is read without
		// a cookie; reports are often sent without Sec-Fetch-Site the way a
		// page's own requests are.
		if r.URL.Path == public.ReportsPath {
			next.ServeHTTP(w, r)
			return
		}
		// The one cross-site POST accepted: an identity provider's page
		// posting a SAML response. It changes nothing unless a signed
		// assertion answers a request this browser made; see samlauth.go.
		if isSAMLACS(r) {
			next.ServeHTTP(w, r)
			return
		}

		// Sec-Fetch-Site is authoritative when the browser sends it.
		//
		// It is set by the browser itself and a page cannot forge it, so
		// "same-origin" is a stronger statement than anything Origin can make
		// — and once it has been made, re-checking Origin can only produce
		// disagreements with a request that is already known to be fine.
		//
		// It did. Signing in from Brave failed with "this request came from
		// another origin" while the same POST from curl succeeded: the
		// browser said same-origin, and then sent an Origin the comparison
		// did not like — privacy-hardened browsers send `null` in situations
		// where a stricter one sends the real value. Both lines of defence
		// were present, and the second one refused what the first had just
		// approved.
		//
		// So Sec-Fetch-Site decides when it is there, and Origin is the
		// fallback for clients that do not send it. Belt and braces, with the
		// braces no longer able to drop the trousers.
		//
		// The one check every door shares (sameorigin.Check), with what this
		// one admits beyond its own pages said here: a request a person
		// started (none), and one that names neither header, which is not a
		// browser's. Origin is compared by scheme as well as host, and the
		// host in any case: compared by host alone, exactly, a page on
		// another scheme of this host was this admin's own, and this admin's
		// own host in capitals was refused.
		if sameorigin.Check(r, s.ownOrigin(r), sameorigin.Policy{None: true, Missing: true}) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "cross-site requests cannot change anything here",
				http.StatusForbidden)
			return
		}
		// Named, because "another origin" gives somebody staring at a blank
		// page nothing to act on. This is the message an operator behind a
		// proxy that rewrites Host, or ends TLS without
		// admin.behind_tls_proxy, will need.
		http.Error(w, fmt.Sprintf(
			"this request says it came from %q and this server is "+
				"%q. If something in front of this rewrites the Host "+
				"header, it needs to preserve it.",
			r.Header.Get("Origin"), r.Host), http.StatusForbidden)
	})
}

// Handler returns the router.
// readOnlyTokens refuses a state-changing request from a credential that says
// it makes none.
//
// In middleware rather than in each handler, and keyed on the method rather
// than the action, because the per-action check inside can() can be — and was —
// reached after a handler has already validated its input. /save answered 400
// "no page name" to a read-only token, which is a handler deciding the request
// is malformed before anything decided the caller may make it at all. Ordering
// like that is not wrong by much, and it is wrong in the direction where the
// next handler somebody writes gets it wrong too.
//
// GET and HEAD pass through; everything else with a read-only token is refused
// here, before a single field is read. can() still carries the finer checks —
// a token limited to some content types or locales needs to know which page is
// being touched, and only the handler knows that.
func (s *Server) readOnlyTokens(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		// The agent interface, the OAuth endpoints and the model door read
		// their own bearer tokens and refuse a read-only one's writes
		// themselves; reading through the interface is a POST, and refusing
		// every POST would refuse a read-only token's reads.
		switch r.URL.Path {
		case "/mcp", "/oauth/token", "/oauth/revoke", "/token/exchange", "/features/check", "/features/install",
			"/v1/chat/completions", "/v1/responses", "/v1/messages",
			// An evaluation is a question and changes nothing; a gateway's
			// read-only token asks it with POST, as the binding says.
			authzen.EvaluationPath, authzen.EvaluationsPath:
			next.ServeHTTP(w, r)
			return
		// A transmitter's push carries the stream's own bearer, which is no
		// credential of this store's. Looking it up as one would only report
		// every delivery to the shield as a token nobody issued.
		case SignalsPath:
			next.ServeHTTP(w, r)
			return
		}
		// An unauthenticated request is not this middleware's problem: the
		// handler will refuse it, and answering here would tell an anonymous
		// caller which routes exist.
		p, err := s.authenticate(r)
		if err != nil || !p.Limits.ReadOnly {
			next.ServeHTTP(w, r)
			return
		}
		// The content API's callers are programs that sent JSON and parse
		// JSON back, so its writes are refused in its own shape (api.Error).
		// They were refused with the page below, 45 KB of HTML, and a token
		// issued --api is read-only: the integration that flag is for met
		// this interface's markup on its first write.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(api.Error{
				Error: "not permitted",
				Detail: "this token was issued read-only (--read-only, or --api), " +
					"so it refuses every write whatever the role it carries",
				Fix: "write with a token issued without --read-only or --api",
			})
			return
		}
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusForbidden,
			"Title": "Not permitted", "Principal": p,
			"Heading": "This credential cannot change anything",
			"Body": "This token was issued read-only, so it refuses every " +
				"write whatever the role it carries. Use a token without " +
				"--read-only, or ask for one.",
		})
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handlePages)
	mux.HandleFunc("/page/", s.handlePage)
	mux.HandleFunc("/save", s.handleSave)
	mux.HandleFunc("/page/delete", s.handlePageDelete)
	mux.HandleFunc("/security", s.handleSecurity)
	mux.HandleFunc("/security/frameworks", s.handleFrameworks)
	mux.HandleFunc("/security/frameworks/", s.handleFramework)
	mux.HandleFunc("/security/rules", s.handleRules)
	mux.HandleFunc("/security/rule/", s.handleRule)
	mux.HandleFunc("/security/scan", s.handleScanScreen)
	mux.HandleFunc("/security/policy", s.handleCSPScreen)
	mux.HandleFunc("/security/inventory", s.handleComplianceScreen)
	mux.HandleFunc("/security/site", s.handleSiteReport)
	mux.HandleFunc("/session/alive", s.handleAlive)
	mux.HandleFunc(LivePath, s.handleLive)
	mux.HandleFunc("/security/parameters", s.handleParameters)
	mux.HandleFunc("/security/parameters/act", s.handleParametersAct)
	mux.HandleFunc("/security/parameters/export", s.handleParametersExport)
	mux.HandleFunc("/security/controls", s.handleControls)
	mux.HandleFunc("/security/controls/component", s.handleControlsComponent)
	mux.HandleFunc("/security/controls/ssp", s.handleControlsSSP)
	mux.HandleFunc("/security/controls/ksi", s.handleControlsKSI)
	mux.HandleFunc("/security/integrity", s.handleIntegrityScreen)
	mux.HandleFunc("/security/verify", s.handleVerify)
	mux.HandleFunc("/security/agents", s.handleAgentsScreen)
	mux.HandleFunc("/models", s.handleModels)
	mux.HandleFunc("/shares", s.handleShares)
	mux.HandleFunc(connectionsPath, s.handleConnections)
	mux.HandleFunc("/connections/service", s.handleConnection)
	mux.HandleFunc(connectionsAnswers, s.handleConnectionsCallback)
	mux.HandleFunc(connectionsDocuments, s.handleConnectionsDocument)
	mux.HandleFunc("/connections/change", s.handleConnectionsChange)
	mux.HandleFunc("/connections/callback", s.handleConnectionsCallback)
	mux.HandleFunc(ConnectionsDocumentPath, s.handleConnectionsDocument)
	mux.HandleFunc(skillsPath, s.handleSkills)
	mux.HandleFunc("/skills/one", s.handleSkill)
	mux.HandleFunc("/skills/change", s.handleSkillsChange)
	mux.HandleFunc(rulePath, s.handleHouseRule)
	mux.HandleFunc("/skills/rule/change", s.handleHouseRuleChange)
	mux.HandleFunc("/analytics", s.handleAnalytics)
	mux.HandleFunc("/analytics/redirect", s.handleAnalyticsRedirect)
	mux.HandleFunc("/experiments", s.handleExperiments)
	mux.HandleFunc("/scripts", s.handleScripts)
	mux.HandleFunc("/scripts/change", s.handleScriptChange)
	mux.HandleFunc("/personalise", s.handlePersonalise)
	mux.HandleFunc("/personalise/change", s.handlePersonaliseChange)
	mux.HandleFunc("/experiments/change", s.handleExperimentChange)
	mux.HandleFunc("/today", s.handleToday)
	mux.HandleFunc("/today/start", s.handleTodayStart)
	mux.HandleFunc("/today/ask", s.handleTodayAsk)
	mux.HandleFunc("/today/pin", s.handleTodayPin)
	mux.HandleFunc("/today/not", s.handleTodayNot)
	mux.HandleFunc("/approvals", s.handleApprovals)
	mux.HandleFunc("/research", s.handleResearch)
	mux.HandleFunc("/research/", s.handleResearch)
	mux.HandleFunc("/make", s.handleMake)
	mux.HandleFunc("/make/check", s.handleMakeCheck)
	mux.HandleFunc("/make/draft", s.handleMakeDraft)
	mux.HandleFunc("/make/site", s.handleMakeSite)
	mux.HandleFunc("/make/import", s.handleMakeImport)
	mux.HandleFunc(exportUploadPath, s.handleMakeImportFile)
	mux.HandleFunc("/make/proposal", s.handleMakeProposal)
	mux.HandleFunc("/bookings", s.handleBookings)
	mux.HandleFunc("/found", s.handleFound)
	mux.HandleFunc("/found/do", s.handleFoundDo)
	mux.HandleFunc("/bookings/act", s.handleBookingsAct)
	mux.HandleFunc("/bookings/calendar.ics", s.handleBookingsCalendar)
	mux.HandleFunc("/mail", s.handleMail)
	mux.HandleFunc("/mail/do", s.handleMailDo)
	mux.HandleFunc("/tell", s.handleTell)
	mux.HandleFunc("/reviews", s.handleReviews)
	mux.HandleFunc("/reviews/do", s.handleReviewsDo)
	mux.HandleFunc("/links", s.handleLinks)
	mux.HandleFunc("/links/do", s.handleLinksDo)
	mux.HandleFunc("/links/code", s.handleLinkCode)
	mux.HandleFunc("/letters", s.handleLetters)
	mux.HandleFunc("/letters/do", s.handleLettersDo)
	mux.HandleFunc("/letters/look", s.handleLettersLook)
	mux.HandleFunc("/newsletter", s.handleNewsletter)
	mux.HandleFunc("/newsletter/act", s.handleNewsletterAct)
	mux.HandleFunc("/newsletter/export.csv", s.handleNewsletterExport)
	mux.HandleFunc("/pay", s.handlePay)
	mux.HandleFunc("/pay/act", s.handlePayAct)
	mux.HandleFunc("/make/fill", s.handleMakeFill)
	mux.HandleFunc("/make/from", s.handleMakeFrom)
	mux.HandleFunc("/make/act", s.handleMakeAct)
	mux.HandleFunc("/make/pending/", s.handleInstallApproval)
	mux.HandleFunc("/decisions", s.handleDeciders)
	mux.HandleFunc("/decisions/", s.handleDecider)
	mux.HandleFunc("/decisions/save", s.handleDeciderSave)
	mux.HandleFunc("/decisions/remove", s.handleDeciderRemove)
	mux.HandleFunc("/models/change", s.handleModelsChange)
	mux.HandleFunc("/models/check", s.handleModelsCheck)
	mux.HandleFunc("/models/add", s.handleModelsAdd)
	mux.HandleFunc("/models/offers", s.handleModelsOffers)
	mux.HandleFunc("/models/connect", s.handleModelsConnect)
	mux.HandleFunc("/inbox", s.handleInbox)
	mux.HandleFunc("/members", s.handleMembers)
	mux.HandleFunc("/signin/verify", s.handleStepUp)
	mux.HandleFunc("/signin/verify/report", s.handleStepUpReport)
	mux.HandleFunc("/security/signins", s.handleSignIns)
	mux.HandleFunc("/security/signins/act", s.handleSignInsAct)
	mux.HandleFunc("/security/signins/unlock", s.handleSignInsUnlock)
	mux.HandleFunc("/security/shield", s.handleShield)
	mux.HandleFunc("/security/shield/act", s.handleShieldAct)
	mux.HandleFunc("/provisioning", s.handleProvisioning)
	mux.HandleFunc("/provisioning/act", s.handleProvisioningAct)
	mux.HandleFunc("/boards", s.handleBoards)
	mux.HandleFunc("/boards/act", s.handleBoardsAct)
	mux.HandleFunc("/members/act", s.handleMembersAct)
	mux.HandleFunc("/inbox/act", s.handleInboxAct)
	mux.HandleFunc("/inbox/enquiry", s.handleEnquiryAct)
	mux.HandleFunc("/inbox/", s.handleConversation)
	mux.HandleFunc("/assistants", s.handleAssistants)
	mux.HandleFunc("/assistants/", s.handleAssistant)
	mux.HandleFunc("/assistants/save", s.handleAssistantSave)
	mux.HandleFunc("/assistants/action", s.handleAssistantAction)
	mux.HandleFunc("/assistants/remove", s.handleAssistantRemove)
	mux.HandleFunc("/assistants/gaps", s.handleAssistantGaps)
	mux.HandleFunc("/languages", s.handleLanguages)
	mux.HandleFunc("/languages/add", s.handleLanguageAdd)
	mux.HandleFunc("/languages/translated", s.handleLanguageTranslated)
	mux.HandleFunc("/languages/translate", s.handleTranslate)
	mux.HandleFunc("/languages/review/", s.handleTranslationReview)
	mux.HandleFunc("/languages/reviewer", s.handleLanguageReviewer)
	mux.HandleFunc("/languages/glossary", s.handleGlossary)
	mux.HandleFunc("/integrations", s.handleIntegrations)
	mux.HandleFunc("/integrations/webhook", s.handleWebhookSave)
	mux.HandleFunc("/integrations/webhook/remove", s.handleWebhookRemove)
	mux.HandleFunc("/integrations/extension", s.handleExtensionSave)
	mux.HandleFunc("/integrations/extension/remove", s.handleExtensionRemove)
	mux.HandleFunc("/integrations/siem", s.handleSIEMExport)
	mux.HandleFunc("/integrations/held", s.handleGatewayHeld)
	mux.HandleFunc("/integrations/held/", s.handleGatewayHeldCeremony)
	mux.HandleFunc("/integrations/undelivered", s.handleUndeliveredDismiss)
	mux.HandleFunc("/integrations/undelivered/resend", s.handleUndeliveredResend)
	mux.HandleFunc("/forms", s.handleForms)
	mux.HandleFunc("/forms/save", s.handleFormSave)
	mux.HandleFunc("/forms/close", s.handleFormClose)
	mux.HandleFunc("/forms/export", s.handleFormExport)
	mux.HandleFunc("/forms/expire", s.handleFormExpire)
	mux.HandleFunc("/forms/purge", s.handleFormPurge)
	mux.HandleFunc("/forms/submission/delete", s.handleSubmissionDelete)
	mux.HandleFunc("/forms/file", s.handleFormFile)
	mux.HandleFunc("/listings", s.handleListings)
	mux.HandleFunc("/listings/save", s.handleListingSave)
	mux.HandleFunc("/listings/remove", s.handleListingRemove)
	mux.HandleFunc("/structure", s.handleStructure)
	mux.HandleFunc("/structure/vocabulary", s.handleVocabularySave)
	mux.HandleFunc("/structure/term/remove", s.handleTermRemove)
	mux.HandleFunc("/structure/menu", s.handleMenuSave)
	mux.HandleFunc("/structure/menu/item/remove", s.handleMenuItemRemove)
	mux.HandleFunc("/decentralised", s.handleDecentralised)
	mux.HandleFunc("/decentralised/bundle", s.handleBundleDownload)
	mux.HandleFunc("/decentralised/verify", s.handleVerifyCID)
	mux.HandleFunc("/design", s.handleDesign)
	mux.HandleFunc("/change", s.handleChange)
	mux.HandleFunc("/sections", s.handleSections)
	mux.HandleFunc("/sections/edit", s.handleSectionEdit)
	mux.HandleFunc("/sections/fields", s.handleSectionFields)
	mux.HandleFunc("/design/save", s.handleDesignSave)
	mux.HandleFunc("/design/generate", s.handleDesignGenerate)
	mux.HandleFunc("/design/undo", s.handleDesignUndo)
	mux.HandleFunc("/design/install", s.handleDesignInstall)
	mux.HandleFunc("/design/layer", s.handleDesignLayer)
	mux.HandleFunc("/design/font", s.handleDesignFont)
	mux.HandleFunc("/online", s.handleOnline)
	mux.HandleFunc("/online/do", s.handleOnlineDo)
	mux.HandleFunc("/answers/do", s.handleAnswersDo)
	mux.HandleFunc("/transfer", s.handleTransfer)
	mux.HandleFunc("/transfer/export", s.handleExport)
	mux.HandleFunc(restorePath, s.handleRestore)
	mux.HandleFunc("/transfer/copy", s.handleCopy)
	mux.HandleFunc(importPath, s.handleImport)
	mux.HandleFunc("/transfer/starter", s.handleStarter)
	mux.HandleFunc("/assist", s.handleAssist)
	mux.HandleFunc("/assist/", s.handleTalk)
	mux.HandleFunc("/review", s.handleReview)
	mux.HandleFunc("/publish", s.handlePublish)
	mux.HandleFunc("/review/propose", s.handlePropose)
	mux.HandleFunc("/review/approve", s.handleApprove)
	mux.HandleFunc("/review/approval/", s.handleReviewCeremony)
	mux.HandleFunc("/access", s.handleAccess)
	mux.HandleFunc("/theme", s.handleTheme)
	mux.HandleFunc("/find", s.handleFind)
	mux.HandleFunc("/checked/set", s.handleCheckedSet)
	mux.HandleFunc("/checked/own", s.handleCheckedOwn)
	mux.HandleFunc("/pages/bulk", s.handleBulk)
	mux.HandleFunc("/pages/new", s.handleNewPage)
	mux.HandleFunc("/notes", s.handleNotes)
	mux.HandleFunc("/notes/add", s.handleNoteAdd)
	mux.HandleFunc("/notes/resolve", s.handleNoteResolve)
	mux.HandleFunc("/preview.css", s.previewCSS)
	mux.HandleFunc("/sidebar", s.handleSidebar)
	mux.HandleFunc("/nav/order", s.handleNavOrder)
	mux.HandleFunc("/profile", s.handleProfile)
	mux.HandleFunc("/profile/session/end", s.handleSessionEnd)
	mux.HandleFunc("/settings", s.handleSettings)
	mux.HandleFunc("/settings/save", s.handleSettingSave)
	mux.HandleFunc("/media", s.handleMedia)
	mux.HandleFunc(uploadPath, s.handleMediaUpload)
	mux.HandleFunc("/media/delete", s.handleMediaDelete)
	mux.HandleFunc("/media/replace", s.handleMediaReplace)
	// What permits publishing a picture. See rights.go: the publish gate has
	// always refused an expired licence and this interface had no field to
	// record one in.
	mux.HandleFunc("/media/rights", s.handleMediaRights)
	mux.HandleFunc("/media/focus", s.handleMediaFocus)
	mux.HandleFunc("/media/captions", s.handleMediaCaptions)
	mux.HandleFunc("/media/pick", s.handleMediaPick)
	mux.HandleFunc("/media/edit", s.handleMediaEdit)
	mux.HandleFunc("/media/edit/preview", s.handleMediaEditPreview)
	mux.HandleFunc("/media/file/", s.handleMediaFile)
	mux.HandleFunc("/media/", s.handleMediaByHash)
	mux.HandleFunc("/publishing", s.handlePublishing)
	mux.HandleFunc("/publishing/promote", s.handlePromote)
	mux.HandleFunc("/publishing/environment", s.handleEnvSave)
	mux.HandleFunc("/publishing/environment/remove", s.handleEnvRemove)
	mux.HandleFunc("/publishing/schedule", s.handleScheduleAdd)
	mux.HandleFunc("/publishing/schedule/cancel", s.handleScheduleCancel)
	mux.HandleFunc("/publishing/lock/release", s.handleLockRelease)
	mux.HandleFunc("/types", s.handleTypes)
	mux.HandleFunc("/types/save", s.handleTypeSave)
	mux.HandleFunc("/types/field/remove", s.handleTypeFieldRemove)
	mux.HandleFunc("/types/delete", s.handleTypeDelete)
	mux.HandleFunc("/types/bind", s.handleTypeBind)
	mux.HandleFunc("/records", s.handleRecords)
	mux.HandleFunc("/records/save", s.handleRecordSave)
	mux.HandleFunc("/records/delete", s.handleRecordDelete)
	mux.HandleFunc(recordUploadPath, s.handleRecordImport)
	mux.HandleFunc("/records/export", s.handleRecordExport)
	mux.HandleFunc("/logs", s.handleLogs)
	mux.HandleFunc("/people", s.handlePeople)
	mux.HandleFunc("/people/grant", s.handlePeopleGrant)
	mux.HandleFunc("/people/revoke", s.handlePeopleRevoke)
	mux.HandleFunc("/people/enrol", s.handlePeopleEnrol)
	mux.HandleFunc("/people/enrol/revoke", s.handlePeopleEnrolRevoke)
	mux.HandleFunc("/people/pending", s.handlePeoplePending)
	mux.HandleFunc("/people/pending/", s.handlePeoplePendingCeremony)
	mux.HandleFunc("/people/review/start", s.handleReviewStart)
	mux.HandleFunc("/people/review/decide", s.handleReviewDecide)
	mux.HandleFunc("/people/review/close", s.handleReviewClose)
	mux.HandleFunc("/sessions/revoke", s.handleSessionRevoke)
	mux.HandleFunc("/provenance", s.handleProvenance)
	mux.HandleFunc("/provenance/set", s.handleProvenanceSet)
	mux.HandleFunc("/provenance/review/", s.handleProvenanceReview)
	mux.HandleFunc("/history", s.handleHistory)
	mux.HandleFunc("/rollback", s.handleRollback)
	mux.HandleFunc("/preview/", s.handlePreview)
	// The site's stylesheet, for the framed preview and nothing else. Not the
	// interface's own — that is /style.css, and the two must not be confused.
	mux.HandleFunc("/site.css", s.siteCSS)
	mux.HandleFunc(art.Prefix, s.artFile)
	mux.HandleFunc("/app.css", s.appCSS)
	mux.HandleFunc("/signin", s.handleSignIn)
	// Passkeys. The two GET routes here are the only pages in this program
	// whose policy permits a script, and they permit exactly one, by nonce.
	mux.HandleFunc("/passkeys", s.handlePasskeys)
	mux.HandleFunc("/passkeys/challenge", s.handlePasskeyChallenge)
	mux.HandleFunc("/passkeys/register", s.handlePasskeyRegister)
	mux.HandleFunc("/passkeys/remove", s.handlePasskeyRemove)
	mux.HandleFunc("/enrol/", s.handleEnrol)
	mux.HandleFunc("/signin/passkey", s.handlePasskeySignIn)
	mux.HandleFunc("/signin/passkey/challenge", s.handlePasskeySignInChallenge)
	mux.HandleFunc("/signin/passkey/verify", s.handlePasskeyVerify)
	mux.HandleFunc("/signin/oidc", s.handleOIDCStart)
	mux.HandleFunc("/signin/saml/", s.handleSAMLStart)
	mux.HandleFunc("/signin/sso", s.handleSSODiscover)
	mux.HandleFunc("/saml/", s.handleSAML)
	mux.HandleFunc("/sso", s.handleSSO)
	mux.HandleFunc("/sso/act", s.handleSSOAct)
	mux.HandleFunc("/auth/callback", s.handleOIDCCallback)
	mux.HandleFunc("/signout", s.handleSignOut)
	mux.HandleFunc("/agents", s.handleAgents)
	mux.HandleFunc("/agents/new", s.handleAgentEdit)
	mux.HandleFunc("/agents/edit/", s.handleAgentEdit)
	mux.HandleFunc("/agents/prove/", s.handleAgentProve)
	mux.HandleFunc("/agents/unused/", s.handleAgentUnused)
	mux.HandleFunc("/agents/act", s.handleAgentsAct)
	mux.HandleFunc("/agents/runs", s.handleAgentRuns)
	mux.HandleFunc("/agents/cost", s.handleAgentCost)
	mux.HandleFunc("/agents/learning", s.handleAgentLearning)
	mux.HandleFunc("/agents/learning/act", s.handleAgentLearningAct)
	mux.HandleFunc("/.well-known/agent-credentials.json", s.handleCredentialKeys)
	mux.HandleFunc("/agents/bundle/", s.handleAgentBundle)
	mux.HandleFunc("/agents/run/", s.handleAgentRun)
	mux.HandleFunc("/agents/steps/", s.handleStepApproval)
	mux.HandleFunc("/agents/frame/", s.handleAgentFrame)
	mux.HandleFunc("/agents/output/", s.handleAgentOutput)
	mux.HandleFunc("/agents/evals", s.handleEvals)
	mux.HandleFunc("/agents/evals/", s.handleEvals)
	mux.HandleFunc("/agents/evals/act", s.handleEvalsAct)
	// The agent interface, and how apps connect to it. See agentinterface.go.
	mux.HandleFunc("/mcp", s.handleMCP)
	mux.HandleFunc("/mcp/gateway/", s.handleGateway)
	mux.HandleFunc("/mcp/browser/", s.handleBrowserMCP)
	mux.HandleFunc("/a2a", s.handleA2A)
	// The model gateway, for agents built anywhere. See modeldoor.go.
	mux.HandleFunc("/v1/chat/completions", s.handleModelDoor)
	mux.HandleFunc("/v1/responses", s.handleModelDoor)
	mux.HandleFunc("/v1/messages", s.handleModelDoor)
	mux.HandleFunc("/v1/models", s.handleModelDoor)
	mux.HandleFunc("/.well-known/oauth-protected-resource", s.handleResourceMetadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", s.handleResourceMetadata)
	// A gateway's and a browser grant's, each at its own address.
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp/", s.handleResourceMetadata)
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.handleServerMetadata)
	mux.HandleFunc("/oauth/authorize", s.handleAuthorize)
	mux.HandleFunc("/oauth/token", s.handleOAuthToken)
	mux.HandleFunc("/token/exchange", s.handleTokenExchange)
	mux.HandleFunc("/features/check", s.handleFeatureProgram)
	mux.HandleFunc(authzen.EvaluationPath, s.handleAuthZEN)
	mux.HandleFunc(authzen.EvaluationsPath, s.handleAuthZEN)
	mux.HandleFunc(authzen.MetadataPath, s.handleAuthZENMetadata)
	mux.HandleFunc("/features/install", s.handleFeatureProgram)
	mux.HandleFunc("/oauth/revoke", s.handleOAuthRevoke)
	mux.HandleFunc("/apps", s.handleApps)
	mux.HandleFunc("/apps/act", s.handleAppsAct)
	mux.HandleFunc("/apps/receipt", s.handleAppsReceipt)
	mux.HandleFunc("/memory", s.handleMemory)
	mux.HandleFunc("/memory/act", s.handleMemoryAct)
	mux.HandleFunc("/memory/receipt", s.handleMemoryReceipt)
	mux.HandleFunc("/manifest.webmanifest", s.installManifest)
	mux.HandleFunc("/icon.svg", s.icon)
	mux.HandleFunc("/start", s.handleStart)
	mux.HandleFunc("/start/done", s.handleStartDone)
	mux.HandleFunc("/playground", s.playground)
	// The security modules' screens, each registered from its own file
	// (modules.go) rather than written into this list.
	s.mountModules(mux)
	// The content API, mounted here so the playground can reach it.
	//
	// Its relative URLs resolve against this origin, and there is deliberately
	// no CORS, so an API on another port is an API the console cannot call —
	// which is what it did before this. Read-only unless the operator asked
	// otherwise: the playground exists to show people the API, and showing
	// them is a read.
	if s.API != nil {
		mux.Handle("/api/", s.API)
	}
	// The identity provider's provisioning endpoint. It authenticates with
	// its own token, not a person's session; see internal/scim.
	if s.SCIM != nil && s.SCIM.Handler != nil {
		mux.Handle("/scim/v2/", s.shieldable("scim", s.SCIM.Handler))
	}
	// And its security events, which take access away on its word; the
	// transmitter authenticates with the bearer it was given when the
	// stream was connected. See signals.go and internal/ssf.
	if s.Signals != nil && s.Signals.Handler != nil {
		mux.Handle(SignalsPath, s.shieldable("signals", s.Signals.Handler))
	}
	// /docs and /docs/img/ used to be served from here. The manual is now
	// published at DocsBase and the footer links straight to it — deliberately
	// not redirected from this origin, because a redirect would keep the admin
	// answering for documentation it no longer has and make a dead external
	// site look like a broken admin.
	mux.HandleFunc("/build", s.handleBuild)
	mux.HandleFunc("/build/", s.handleBuild)
	mux.HandleFunc("/style.css", s.handleCSS)
	mux.HandleFunc("/brand.css", s.handleBrandCSS)
	mux.HandleFunc("/admin.js", s.handleJS)
	mux.HandleFunc("/change.js", s.handleJS)
	mux.HandleFunc("/card.js", s.handleJS)
	mux.HandleFunc("/fonts/quilzo-ui.woff2", s.handleFont)
	mux.HandleFunc("/fonts/", s.handleSiteFont)
	if s.Reports != nil {
		mux.Handle(public.ReportsPath, s.Reports)
	}
	if s.Desk != nil {
		return securityHeaders(s.reporting(s.signedFlash(s.sameSiteOnly(limitBody(s.liveNotes(s.asScreens(s.deskGate(mux))))))))
	}
	return securityHeaders(s.reporting(s.signedFlash(s.sameSiteOnly(limitBody(s.readOnlyTokens(s.liveNotes(mux)))))))
}

// handleSignIn exchanges a pasted token for a session cookie.
//
// A POST, because the previous version was a GET form: submitting put the token
// in the URL, and from there into browser history, the server's access log, and
// the Referer header of every outbound link. A credential in a URL is a
// credential in several places nobody thinks to clear.
//
// Every refusal is a redirect back to the form, never a page rendered in
// answer to the POST. The page answering a POST is the page a browser offers
// to resubmit: somebody who pasted the right token while throttled got the
// "too many attempts" page, pressed reload once the wait was over, and was
// signed in by a token they had not entered this time — the browser still
// held it. It also sits in session history for back and forward to replay.
// Post/Redirect/Get leaves nothing behind to send again.
func (s *Server) handleSignIn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.signInForm(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	// The same limiter every other credential check goes through.
	//
	// This form did not. requireAuth throttles a token presented as a cookie,
	// and the identical guess sent through the sign-in box was free: measured
	// against the running server, forty wrong tokens through here returned
	// forty 401s and never once a 429, while two through the cookie path were
	// enough to start refusing.
	//
	// Worse than the missing limit is the missing count. Failures here never
	// reached Throttle.Fail, so they did not contribute to the per-source
	// counter that protects every other surface, and they never crossed the
	// threshold that fires OnAuthFailure — so a sustained attempt against the
	// one door built for people raised no alert at all.
	//
	// Checked, and the token looked at all the same: the throttle refuses
	// failures, not the address (see requireAuth). Refusing here before
	// looking turned one person's mistakes into everybody's lockout behind a
	// shared address, which on the reference stack was every client.
	sub := throttle.Subject{Source: sourceOf(r)}
	throttled := false
	if s.Throttle != nil {
		throttled = !s.Throttle.Check(sub).Allowed
	}

	raw := strings.TrimSpace(r.FormValue("token"))
	tok, err := s.TokensNow().Authenticate(raw, time.Now())
	if err != nil {
		if s.OnBadToken != nil && raw != "" {
			s.OnBadToken(r, raw, err)
		}
		// A real credential refused because the admin is locked down is not
		// a failed guess, and counting it would throttle an office of people
		// holding tokens made the day before.
		if errors.Is(err, auth.ErrLockedDown) {
			signInAgain(w, r, "lockdown")
			return
		}
		// Refused for trying too often, and not counted again.
		if throttled {
			signInAgain(w, r, "throttled")
			return
		}
		if s.Throttle != nil {
			d, alert := s.Throttle.Fail(sub)
			if alert && s.OnAuthFailure != nil {
				s.OnAuthFailure(sub.Source, d.Failures)
			}
		}
		why := "refused"
		if !strings.HasPrefix(raw, auth.TokenPrefix) {
			why = "format"
		}
		signInAgain(w, r, why)
		return
	}

	// Somebody signed in, and the log says so.
	//
	// It did not. OnSignIn exists and is assigned only inside the OIDC block
	// in cmd/quilzo, so on the ordinary deployment — a token, or a passkey,
	// and no identity provider — the log held content changes with no record
	// of anybody ever signing in at all. AU-2 asks for the session, not only
	// for what was done inside it.
	//
	// The success, not every failure. A failure record is written by whoever
	// is failing, and an unauthenticated caller who can make the log grow is
	// a way to bury the entries that matter; the throttle's alert above is the
	// bounded version of the same signal.
	// The cookie holds a session, never the token that was pasted.
	//
	// It held the token itself, which is somebody's long-lived credential —
	// thirty days by default. A cookie is the credential most likely to be
	// copied (a proxy log, a shared machine, a browser profile synced
	// somewhere) and signing out could not help: revoking would destroy the
	// token the person signs in with. An eight-hour session exchanged from it
	// bounds the first and lets signing out revoke the second. A pasted
	// session is already short-lived and cannot be exchanged again, so it is
	// used as it is.
	// An organisation that requires single sign-on gets it: a pasted token
	// is the one way round the identity provider's MFA and offboarding.
	// The API still takes tokens; this is the browser's front door.
	if s.ssoRequired(tok.Principal) != "" {
		s.audit("session.refused", "/", map[string]string{"by": tok.Principal,
			"credential": tok.ID, "why": "single sign-on is required"})
		signInAgain(w, r, "sso")
		return
	}
	cookie, cookieTok := raw, *tok
	if !tok.IsSession() {
		var secret string
		var sess auth.Token
		xerr := s.ChangeTokens(func(ts *auth.TokenStore) (err error) {
			secret, sess, err = ts.Exchange(raw, auth.RoleNone, "", s.sessionMax(), time.Now())
			// A session for this door, which keeps its idle clock: a server
			// that keeps none refuses it (auth.Token's SignedIn).
			if err == nil && ts.MarkSignIn(sess.ID) == nil {
				sess.SignIn = true
			}
			return err
		})
		if xerr != nil {
			if errors.Is(xerr, auth.ErrLockedDown) {
				signInAgain(w, r, "lockdown")
				return
			}
			signInAgain(w, r, "refused")
			return
		}
		cookie, cookieTok = secret, sess
	} else if !tok.SignedIn() {
		// A session pasted here is signed in with as well, and marked as
		// the one exchanged above is. Used as it is and left unmarked, it
		// sat in the browser's cookie, was signed out here once nobody
		// used it, and went on being taken by a server that keeps no idle
		// clock. The mark is stored before anybody is signed in: unstored,
		// that server would not read it.
		if err := s.ChangeTokens(func(ts *auth.TokenStore) error { return ts.MarkSignIn(tok.ID) }); err != nil {
			http.Error(w, "the session could not be stored: "+err.Error(), http.StatusInternalServerError)
			return
		}
		cookieTok.SignIn = true
	}
	maxAge := int(time.Until(time.Unix(cookieTok.ExpiresAt, 0)).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}

	s.audit("session.start", "/", map[string]string{
		"by": tok.Principal, "credential": tok.ID, "session": cookieTok.ID,
		"how": "token",
	})
	stepUp, serr := s.signInCheck(r, tok.Principal, cookieTok.ID, "token", false)
	if serr != nil {
		signInAgain(w, r, "unchecked")
		return
	}
	// A pasted session that is already bound keeps its binding: it was
	// issued where it was bound, and this is the same session moved, which
	// the next request puts to the rules (sessionMoved). It was bound again
	// here, to wherever the form was used, so a passkey session copied off
	// one machine and pasted on another became the copier's, with the
	// passkey's two factors, and was never seen to have moved.
	//
	// Nor is pasting a session a use of it, for the idle clock: one
	// nobody had used for session.idle would be new again for whoever
	// pasted it. Only the session exchanged here is signed in to now.
	switch {
	case !tok.IsSession():
		s.signInDone(r, cookieTok.ID)
	case cookieTok.Bound == "":
		_ = s.ChangeTokens(func(ts *auth.TokenStore) error {
			s.bindSession(ts, r, cookieTok.ID)
			return nil
		})
	}

	// Secure over TLS, or where the deployment says something in front of it
	// is terminating TLS. Not unconditionally: a Secure cookie is refused on a
	// loopback deployment and nobody can sign in at all — which is how a
	// security attribute gets removed permanently by whoever is trying to get
	// their work done.
	//
	// This was `r.TLS != nil`, which answers the question for the deployment
	// that terminates TLS here and gets it wrong for the one that puts a proxy
	// in front — where the browser speaks HTTPS, this process sees plain HTTP,
	// and the cookie holding the API token went out without Secure. See
	// secureCookie, and admin.behind_tls_proxy, which is how a deployment says
	// which it is.
	http.SetCookie(w, &http.Cookie{
		Name: "quilzo_token", Value: cookie, Path: "/",
		HttpOnly: true,                    // unreadable by script; there is none, but the header outlives that
		SameSite: http.SameSiteStrictMode, // the primary CSRF defence
		Secure:   r.TLS != nil || s.behindTLSProxy(),
		MaxAge:   maxAge,
	})
	next := signInNext(r.FormValue("next"))
	if stepUp {
		to := "/signin/verify"
		if next != "" {
			to += "?next=" + url.QueryEscape(next)
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	// Back to what they asked for, ahead of the getting-started screen: a
	// link somebody followed is more particular than a first visit.
	if next != "" {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	// Somebody signing in for the first time lands on the getting started
	// screen instead of the page list.
	//
	// Here rather than on "/", which was the first attempt and was wrong: it
	// made the landing page answer differently depending on a cookie, so a
	// bookmark, a link somebody shared and every script that fetches the root
	// got a redirect instead of the thing they asked for. Signing in is the
	// moment this belongs to — it is the one request that is unambiguously a
	// person arriving.
	if !startDismissed(r) {
		http.Redirect(w, r, "/start", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, startPath(r), http.StatusSeeOther)
}

// signInReasons is every message the sign-in form will show from its address.
//
// A closed list, keyed by a short code. The code arrives in a query string
// anybody can write, so it selects a sentence rather than supplying one — a
// sign-in page that printed whatever the link said would be a phishing page
// with this site's name on it.
//
// "refused" covers a token that does not exist and one that expired or was
// revoked, deliberately: the API answers both the same way, because telling
// them apart is how an enumeration oracle gets built by accident.
var signInReasons = map[string]string{
	"format": "That is not a Quilzo token. They start with " +
		auth.TokenPrefix + " — check the whole of it was pasted.",
	"reported": "Thank you. That session is ended, and your security team " +
		"will look at it. If your token or passkey may have been taken, tell " +
		"them which.",
	"unchecked": "This sign-in has to be confirmed, and that could not be " +
		"recorded, so it was refused. Try again; if it keeps happening, an " +
		"administrator can look at the audit log for session.stepup-unrecorded.",
	"refused": "That token was not accepted. It may be mistyped, expired " +
		"or revoked; an administrator can issue a new one with quilzo " +
		"token issue.",
	"sso": "Your organisation requires signing in through its identity " +
		"provider, so a token or a passkey is not accepted here for your " +
		"account. Use your organisation's button above.",
	"nosso": "No organisation sign-in is set up for that address. Sign in " +
		"with a token or a passkey instead, or ask an administrator.",
	"idle": "You were signed out because nobody had used the admin for a " +
		"while, as your organisation requires. Sign in again to carry on.",
	"lockdown": "For a while the admin accepts only passkeys and your " +
		"organisation's sign-in, and tokens made before that are refused. " +
		"Sign in with a passkey or your organisation's button, or ask an " +
		"administrator.",
}

// signInAgain sends the browser back to the form with a reason code.
func signInAgain(w http.ResponseWriter, r *http.Request, why string) {
	to := "/signin?e=" + url.QueryEscape(why)
	// Where they were going survives a mistyped token.
	if next := signInNext(r.FormValue("next")); next != "" {
		to += "&next=" + url.QueryEscape(next)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// signInNext is where a sign-in returns somebody to: the screen they asked
// for when the sign-in form answered instead, or nothing.
//
// Signing in went to the start screen whatever had been asked for, so a
// session that ended mid-task, or a link from a colleague to one approval,
// arrived at Today or Pages and the person had to find their way back to
// what they had been doing. WCAG 2.2.5 asks that re-authenticating lets
// somebody carry on with what they were doing.
//
// Only a path on this server, in the same form every other way back here
// is (theme.go), and never a sign-in or sign-out address, which would
// loop, nor one of the few addresses that are written to rather than
// read: arriving somewhere is a GET.
//
// And never with a message in it. A screen shows ?m= and ?e= only when
// this server signed them (flash.go), and the redirect at the end of a
// sign-in is one this server writes, so a message carried in next would
// be signed on the way out: a link to the real sign-in page could put any
// sentence on the screen after it, and push the genuine "N failed sign-ins"
// notice out of the way. Found by an adversarial review of this feature.
func signInNext(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil {
		return ""
	}
	// An escaped ? or # in the path reads as part of a name and becomes a
	// query once the path is written back out.
	if strings.ContainsAny(u.Path, "?#") {
		return ""
	}
	q := u.Query()
	for _, p := range flashParams {
		q.Del(p)
	}
	q.Del(flashSig)
	to := safeLocalPath(u.Path, q.Encode())
	if !isLocalURL(to) {
		return ""
	}
	switch path, _, _ := strings.Cut(to, "?"); {
	case path == "/signin", strings.HasPrefix(path, "/signin/"),
		path == "/signout", strings.HasPrefix(path, "/enrol/"),
		path == "/theme", path == "/sidebar", path == "/favicon.ico":
		return ""
	}
	return to
}

// signInForm renders the form, saying why somebody is back at it.
//
// Whether they are throttled is read from the limiter rather than from the
// address: the code in the query string says what happened to the last
// attempt, and the limiter says what will happen to the next one. The second
// is the one worth a 429.
//
// Only after an attempt refused for it (e=throttled). The limiter refuses a
// wrong credential from a throttled address and lets a right one in, so
// answering everybody who opened the form from there "Too many attempts ...
// try again in" told the people behind a shared address to wait out a
// lockout that was somebody else's, which on the reference stack was
// everybody.
func (s *Server) signInForm(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{}
	if msg, ok := signInReasons[r.URL.Query().Get("e")]; ok {
		data["Error"] = msg
	}
	if next := signInNext(r.URL.Query().Get("next")); next != "" {
		data["Next"] = next
	}
	// Signed out of a session a provider vouched for (afterSignOut). The
	// code picks a sentence and the address is this server's own setting,
	// never anything from the query.
	switch via := r.URL.Query().Get("out"); via {
	case "oidc", "saml":
		data["SignedOut"] = s.idpName(via)
		if via == "oidc" {
			data["SignOutAt"] = s.OIDC.signOutURL()
		}
	}
	if s.Throttle != nil && r.URL.Query().Get("e") == "throttled" {
		sub := throttle.Subject{Source: sourceOf(r)}
		if d := s.Throttle.Check(sub); !d.Allowed {
			secs := int(math.Ceil(d.RetryAfter.Seconds()))
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			data["Title"] = "Too many attempts"
			data["Error"] = "Too many attempts from this address. " + d.Why
			data["Status"] = http.StatusTooManyRequests
		}
	}
	s.showSignIn(w, r, data)
}

// showSignIn draws the sign-in page: the organisation's own sign-in when
// there is one, a passkey, and a token. Every way to it comes through
// here, so a page asked for signed out, a refusal and /signin itself offer
// the same.
func (s *Server) showSignIn(w http.ResponseWriter, r *http.Request, data map[string]any) {
	if data["Title"] == nil {
		data["Title"] = "Sign in"
	}
	data["OIDC"], data["OIDCLabel"], data["SSO"] = s.OIDC != nil, s.oidcLabel(), s.ssoChoices()
	// A refused token leaves the token's form open, where it was typed.
	data["ShowToken"] = data["Error"] != nil
	// The passkey button, with the policy its script needs, where a browser
	// would let a passkey be used; the reason, where it would not.
	switch _, err := s.partyFor(r); {
	case data["Through"] == true:
		// Their organisation has them sign in through it and no other way.
	case s.Passkeys == nil:
		data["ShowToken"] = true
	case err != nil:
		data["NoPasskey"], data["ShowToken"] = asNotice(err.Error()), true
	default:
		if n, err := nonce(); err == nil {
			s.passkeyPolicy(w, n)
			data["Passkey"], data["Nonce"] = true, n
		}
	}
	s.render(w, r, "signin.html", data)
}

func (s *Server) handleSignOut(w http.ResponseWriter, r *http.Request) {
	// A session is revoked, not just forgotten.
	//
	// This cleared the cookie and left the credential alive. The OIDC and
	// passkey paths mint a server-side session token that lasts eight hours,
	// so somebody who signed in through an identity provider, pressed Sign
	// out, and walked away had a working credential for the rest of the
	// working day — in a proxy log, in a shared machine's memory, in whatever
	// copied the Authorization header. Signing out is the one moment a person
	// tells you they are finished with a credential, and it was the moment
	// this did the least.
	//
	// Only a session. A long-lived token presented as a cookie is somebody's
	// own credential, used deliberately, and revoking it because they closed
	// a tab would destroy the thing they signed in with.
	p, err := s.authenticate(r)
	// Where the session came from, read before it is revoked.
	via := ""
	if err == nil && p.Session {
		via = s.sessionVia(p.TokenID)
	}
	// Asked whether or not the request names a session. A link or a script
	// redirect on another site arrives without the cookie, which is
	// SameSite=Strict, and was let through to clearing it: the browser takes
	// a cookie cleared in answer to a navigation from anywhere, so any site
	// signed a person out with a link, without the question, and left the
	// session itself going, since nothing in the request named it to revoke.
	// The question's form posts from this origin, with the cookie.
	if !signOutAsked(r, p) {
		data := map[string]any{"Title": "Sign out", "Who": p.Name}
		if via != "" {
			data["IdP"] = s.idpName(via)
			data["IdPOut"] = via == "oidc" && s.OIDC.signOutURL() != ""
		}
		s.render(w, r, "signout.html", data)
		return
	}
	if err == nil && p.TokenID != "" && p.Session {
		if _, err := s.endToken(p.TokenID); err == nil {
			s.audit("session.end", "/", map[string]string{"by": p.Name})
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: "quilzo_token", Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || s.behindTLSProxy(),
	})
	http.Redirect(w, r, s.afterSignOut(r, via), http.StatusSeeOther)
}

// sessionVia is the identity provider a session was signed in through,
// "oidc" or "saml", or empty for any other.
func (s *Server) sessionVia(id string) string {
	for _, t := range s.TokensNow().Snapshot() {
		if t.ID != id {
			continue
		}
		if how, _, _ := strings.Cut(t.Name, ":"); how == "oidc" || how == "saml" {
			return how
		}
		return ""
	}
	return ""
}

// idpName is what the sign-out and sign-in pages call the provider.
func (s *Server) idpName(via string) string {
	if l := s.oidcLabel(); via == "oidc" && l != "" {
		return l
	}
	return "your organisation's identity provider"
}

// afterSignOut is where signing out goes.
//
// Signing out of a session an identity provider vouched for left the
// provider's own session going, so the next sign-in through it skipped the
// password, and nothing said so; with a provider that says a sign-in used
// two factors, nothing at all was asked. The sign-in page now says so, and
// offers the provider's end-session address where it has one; asked for
// from Sign out? (idp), it goes straight there. Either way the session here
// has already ended.
func (s *Server) afterSignOut(r *http.Request, via string) string {
	switch via {
	case "oidc":
		if out := s.OIDC.signOutURL(); out != "" && r.FormValue("idp") == "1" {
			return out
		}
		return "/signin?out=oidc"
	case "saml":
		return "/signin?out=saml"
	}
	return "/signin"
}

// signOutAsked reports whether a request to /signout is the person asking,
// so that it may end their session without asking them again.
//
// GET ended it whatever made the request, and sameSiteOnly screens only the
// methods that write. The cookie is SameSite=Strict, which a sibling host is
// not foreign to: an <img src> pointing at /signout in content on
// www.example.com, beside admin.example.com, or in a preview on this origin,
// ended the session of every administrator who looked at it, and with it
// whatever they were in the middle of.
//
// A POST has already been screened. A credential in the Authorization header
// is a program holding its own secret, which nothing on another page can
// attach. A GET is the person's when the browser says it is a page they
// opened, from this origin or from nowhere (the menu's link, a typed address,
// a bookmark); an image, a frame, another host's link, or a browser that
// sends no fetch metadata is shown the question instead, as a form that
// posts, which is one more press for the person and nothing for a page.
//
// Nor is a load the browser makes ahead of the person, which says so in a
// purpose header. A prefetch or a prerender is sent as a navigation to a
// document from this origin or from the address bar, so it passed as the
// menu's link: a browser preloading /signout from its history, or a prefetch
// hint in a page here, ended the session before anybody chose to.
func signOutAsked(r *http.Request, p principal) bool {
	if r.Method == http.MethodPost || p.Bearer {
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	for _, h := range []string{"Sec-Purpose", "Purpose", "X-Purpose"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
	default:
		return false
	}
	return r.Header.Get("Sec-Fetch-Mode") == "navigate" &&
		r.Header.Get("Sec-Fetch-Dest") == "document"
}

func (s *Server) handleCSS(w http.ResponseWriter, r *http.Request) {
	b, err := assets.ReadFile("assets/style.css")
	if err != nil {
		http.Error(w, "missing stylesheet", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}

// handleBrandCSS serves the operator's accent as a stylesheet.
//
// It used to travel in a style attribute on the root element, which the
// admin's own policy (style-src 'self', no 'unsafe-inline') refuses: the
// colour was validated, stored and never shown. A stylesheet from this
// origin is what the policy allows, and Style still re-checks the value.
func (s *Server) handleBrandCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if css := s.Brand.Style(); css != "" {
		_, _ = io.WriteString(w, ":root { "+string(css)+"; }\n")
	}
}

// handleFont serves the interface's typeface. See internal/webfont/shelf/README.md.
// Immutable: a new version of the font is a new file name.
func (s *Server) handleFont(w http.ResponseWriter, r *http.Request) {
	b, err := webfont.Shelf("quilzo-ui.woff2")
	if err != nil {
		http.Error(w, "missing font", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(b)
}

// handleJS serves the interface's one script. See assets/admin.js.
func (s *Server) handleJS(w http.ResponseWriter, r *http.Request) {
	b, err := assets.ReadFile("assets" + stdpath.Clean("/"+r.URL.Path))
	if err != nil {
		http.Error(w, "missing script", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}

func (s *Server) requireAuth(w http.ResponseWriter, r *http.Request) (principal, bool) {
	// Throttled before the credential is looked at, so that a refused attempt
	// costs nothing to check and, more importantly, so the time taken to
	// answer does not depend on whether the presented token exists.
	// The throttle blocks failures, not successes. See the note in the API
	// middleware: only the source is known before authentication, so refusing
	// on its history alone locks out everyone behind one address. A throttled
	// request is still authenticated and a valid credential is let through.
	// Re-read the credentials before deciding anything.
	//
	// The store is shared between processes — the admin, the public site and
	// the CLI all hold the same file — and each loaded it once at startup.
	// So a credential revoked through the admin kept working on the site
	// until that container restarted, which makes "revoked" a claim about a
	// file rather than a fact about a credential. Found by revoking a token
	// in one container and watching another keep accepting it.
	//
	// The hook stats the file and reloads only when it has changed, so this
	// is one stat per request rather than a parse.
	if s.ReloadTokens != nil {
		s.ReloadTokens()
	}
	if s.Desk != nil {
		return s.deskAuth(w, r)
	}

	sub := throttle.Subject{Source: sourceOf(r)}
	throttled := false
	var tdec throttle.Decision
	if s.Throttle != nil {
		if tdec = s.Throttle.Check(sub); !tdec.Allowed {
			throttled = true
		}
	}

	p, err := s.authenticate(r)
	if err != nil {
		// Only a credential that was presented and refused is answered 429.
		// Somebody arriving signed out presented nothing, and was told "too
		// many attempts" for guesses somebody else made from their address.
		if throttled && !errors.Is(err, errNoCredential) {
			s.tooManyAttempts(w, r, tdec)
			return principal{}, false
		}
		// Only a credential that was presented and refused is a failure.
		// A request with none guessed nothing — and every browser makes one
		// on the sign-in page, asking for /favicon.ico, which lands here.
		// Counted, five colleagues signing in behind one office address
		// were enough to throttle everybody there.
		if s.Throttle != nil && !errors.Is(err, errNoCredential) && !errors.Is(err, auth.ErrLockedDown) {
			d, alert := s.Throttle.Fail(sub)
			if alert && s.OnAuthFailure != nil {
				s.OnAuthFailure(sub.Source, d.Failures)
			}
			if !d.Allowed {
				s.tooManyAttempts(w, r, d)
				return principal{}, false
			}
		}
		data := map[string]any{"Status": http.StatusUnauthorized}
		if !errors.Is(err, errNoCredential) {
			data["Error"] = err.Error()
		}
		// The form answers at the address that was asked for, so signing
		// in can go back to it (signInNext). A read only: a form posted
		// after the session ended has nothing to come back to.
		if r.Method == http.MethodGet {
			if next := signInNext(r.URL.RequestURI()); next != "" {
				data["Next"] = next
			}
		}
		s.showSignIn(w, r, data)
		return principal{}, false
	}
	if s.Throttle != nil {
		// The principal, not the address: see the note in the API middleware.
		s.Throttle.Succeed(throttle.Subject{Principal: p.Name})
	}
	// A browser session nobody has used for session.idle ends here.
	if s.idleOver(w, r, p) {
		return principal{}, false
	}
	// A session used from somewhere other than where it was issued may be
	// a stolen one; the rules decide, and may step it up there and then.
	if p.Session && p.Bound != "" && p.StepUp == "" {
		if reason := s.sessionMoved(r, p); reason != "" {
			p.StepUp = reason
		}
	}
	// A credential sent in a header is a program's, and a program is not a
	// person who can confirm anything: refused here outright rather than
	// sent to a page it cannot use.
	if p.Bearer && p.Level < 2 && s.mfaEnforced(time.Now()) {
		http.Error(w, "the admin is for people signed in with two factors, and a token is one. "+
			"Programs use the command line on this machine, the API or the agent interface",
			http.StatusUnauthorized)
		return principal{}, false
	}
	// An organisation that requires single sign-on has it on every request,
	// not only at the sign-in form: a session that did not come through the
	// identity provider is refused, whichever way it was made.
	if why := s.ssoRequired(p.Name); why != "" && !slices.Contains(p.Methods, auth.MethodSSO) &&
		!slices.Contains(p.Methods, auth.MethodSSOOneFactor) {
		s.audit("session.refused", "/", map[string]string{"by": p.Name, "session": p.TokenID,
			"why": "single sign-on is required"})
		s.clearCookie(w, r, "quilzo_token")
		s.showSignIn(w, r, map[string]any{"Status": http.StatusUnauthorized, "Through": true,
			"Error": "Your organisation requires signing in through " + why + "."})
		return principal{}, false
	}
	// A session waiting to prove its person goes nowhere else first.
	if p.StepUp != "" && !stepUpOpen(r.URL.Path) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, "/signin/verify", http.StatusSeeOther)
		} else {
			http.Error(w, "confirm it is you first: /signin/verify", http.StatusForbidden)
		}
		return principal{}, false
	}
	// Signed in on the way to agreeing to an app: the first page they are
	// shown afterwards, whichever it is, sends them back to that request,
	// which asks them again. See agentinterface.go.
	if r.Method == http.MethodGet && r.URL.Path != "/oauth/authorize" {
		if next := s.takeNext(w, r); next != "" {
			http.Redirect(w, r, authorizeAgain(next), http.StatusSeeOther)
			return principal{}, false
		}
	}
	s.noteLive(r)
	return p, true
}

// tooManyAttempts answers a throttled request.
//
// 429 with Retry-After rather than a delay held open on the server. Sleeping
// here would let an attacker exhaust this process's own handlers by failing
// authentication in parallel, which turns the control into the outage.
func (s *Server) tooManyAttempts(w http.ResponseWriter, r *http.Request, d throttle.Decision) {
	secs := int(d.RetryAfter.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	s.showSignIn(w, r, map[string]any{"Status": http.StatusTooManyRequests,
		"Title": "Too many attempts", "Error": d.Why,
	})
}

// sourceOf is the address an attempt came from.
//
// RemoteAddr only. A forwarded header is set by whatever is in front, and a
// throttle keyed on a value the client controls is a throttle the client
// switches off by varying it. An operator running behind a proxy wants the
// proxy to do this — it is the thing that can see the real address.
func sourceOf(r *http.Request) string { return clientip.SourceFrom(r) }

func (s *Server) handlePages(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		s.followPreviewLink(w, r)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Somebody whose work is one area — an analyst, a support person — has
	// no pages to read, and the front door is their first screen, not a
	// refusal.
	if s.PolicyNow() != nil && !s.PolicyNow().Anywhere(p.Name, auth.ActView) {
		if to := landing(visibleTo(s, p)); to != "" {
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
	}
	// Whether they may read anything, not whether they may read everything.
	// This screen asked the second question, so an author granted author on
	// /blog was refused the front door of the interface.
	if !s.canAnywhere(w, r, p, auth.ActView) {
		return
	}

	draft := s.theirs(s.Store.GetRef(site.RefDraft))
	live := s.Store.GetRef(site.RefLive)
	pages, ok := s.readableDraft(w, r, p)
	if !ok {
		return
	}

	// And then the listing is what they may read, page by page. A list that
	// names pages somebody cannot open is a worse answer than a refusal: it
	// tells them the pages exist and what they are called, which is most of
	// what a scope was drawn to withhold.
	//
	// Through allows, so the credential's path withholds them too. The
	// policy alone answered for the person, and a whole-site administrator
	// signed in with a credential issued `--on /blog` was shown every name.
	names := make([]string, 0, len(pages))
	for n := range pages {
		if !s.allows(p, auth.ActView, pageResource(n)) {
			continue
		}
		names = append(names, n)
	}
	// In tree order, so a child follows its parent and a name that merely
	// looks like one does not land in the middle of the branch.
	//
	// A plain sort put blog-drafts between blog and blog/first, because "/" is
	// 0x2f and "-" is 0x2d — which reads as the list being wrong rather than
	// as the sort being naive, and that is worse, because somebody trusts it.
	// site.Tree compares segment by segment for the same reason auth.covers
	// does.
	depth := map[string]int{}
	{
		visible := make(map[string]any, len(names))
		for _, n := range names {
			visible[n] = pages[n]
		}
		names = names[:0]
		for _, node := range site.Tree(visible) {
			if !node.Exists {
				// A branch nobody wrote a page at. It belongs in a tree and
				// not in a list of pages to edit: there is nothing to open.
				continue
			}
			names = append(names, node.Name)
			depth[node.Name] = node.Depth
		}
	}

	changed := map[string]bool{}
	// One person is told which pages nobody has seen, before the first
	// publish too. A team reads that the draft is not what is live.
	fresh := map[string]bool{}
	if draft != "" && (live != "" || s.Desk != nil) && draft != live {
		if diffs, err := site.Diff(s.Store, live, draft); err == nil {
			for _, c := range diffs {
				if s.Desk != nil && c.Kind == "added" {
					fresh[c.Path] = true
					continue
				}
				changed[c.Path] = true
			}
		}
	}

	// When each page is public, so an embargo or an expiry is visible in the
	// listing rather than only on the page itself.
	windows := map[string]string{}
	for _, h := range site.Windows(pages, time.Now()) {
		windows[h.Page] = h.State
	}

	// When each page was last confirmed to be right. A column here rather
	// than a screen of its own: the question is asked while looking at the
	// list of pages.
	cells, due := s.checkedFor(names)

	// Bounded. Every page was built into one response, which is slow at a few
	// hundred and unusable at ten thousand — and the browser is not the place
	// to find that out. The checked column is computed over the whole list
	// first, because "how many need attention" is a fact about the site rather
	// than about this page of it.
	pg := paginate(r, len(names), PageSize)
	from, to := pg.slice(len(names))
	shown := names[from:to]
	// Each page by its title, with its name beneath: the list was the
	// names alone, which are how the store addresses a page and not how
	// anybody looking for "About Marginalia" thinks of it.
	titles := map[string]string{}
	for _, n := range shown {
		if body, ok := pages[n].(map[string]any); ok {
			if t, _ := body["title"].(string); strings.TrimSpace(t) != "" {
				titles[n] = strings.TrimSpace(t)
			}
		}
	}

	s.render(w, r, "pages.html", map[string]any{
		"Titles":    titles,
		"PutBack":   s.putBackOffers(p, r.URL.Query(), pages),
		"Paging":    pg,
		"PagePath":  "/",
		"Shown":     shown,
		"CheckedOn": s.Checked != nil && s.Checked.Store != nil,
		"Checked":   cells,
		"DueCount":  due,
		"Windows":   windows,
		"Nav":       "pages",
		"Message":   r.URL.Query().Get("m"),
		"Error":     r.URL.Query().Get("e"),
		"Title":     "Pages", "Principal": p, "Names": names,
		"Depth":   depth,
		"Changed": changed, "New": fresh, "Draft": draft, "Live": live,
		"Unpublished": draft != "" && draft != live,
		"CanEdit":     s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
		"CanPublish":  s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed,
		// Whether there is anywhere they may start a page, which the address
		// they give is then asked about (handleNewPage). Offered only to
		// whoever could edit "/", it was hidden from an author of /blog.
		"CanStart": s.allowsAnywhere(p, auth.ActEditDraft),
	})
}

// readableDraft is the draft's pages for a screen that lists or opens them:
// none when there is no draft yet, and a refusal, written to w, naming what
// cannot be read when there is one that cannot be.
//
// The Pages screen and the editor took an unreadable draft for no pages.
// One page object altered on disk stops the whole draft being read, and the
// Pages screen said "No pages yet" of a store of twelve, and each editor
// opened empty, as on a page nobody had written, inviting somebody to write
// it again. The save refused already (handleSave); these say why first.
func (s *Server) readableDraft(w http.ResponseWriter, r *http.Request, p principal) (map[string]any, bool) {
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err == nil {
		return pages, true
	}
	if s.Store.GetRef(site.RefDraft) == "" {
		return map[string]any{}, true
	}
	if said, known := troubleSaid(err.Error()); known && s.Desk != nil {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusInternalServerError, "Nav": "pages", "Title": "Not just now", "Principal": p,
			"Heading": "Your pages cannot be shown just now", "Body": said, "Back": crumb{Label: "Backup", Path: "/transfer"}})
		return nil, false
	}
	s.render(w, r, "message.html", map[string]any{"Status": http.StatusInternalServerError,
		"Nav": "pages", "Title": "The draft cannot be read", "Principal": p,
		"Heading": "The draft cannot be read",
		"Body": "Its pages are not shown, rather than shown as though there were none: " + err.Error() +
			". quilzo verify names each object that does not check, and a backup made before the " +
			"damage holds them. Nothing is saved over the draft until it can be read.",
		"Back": crumb{Label: "History", Path: "/history"},
	})
	return nil, false
}

// handleNewPage starts a page: its address, made into a page name, and the
// editor opened on it. Pages had no way to add one; the editor opened only
// for a name somebody already knew to type into the address bar.
func (s *Server) handleNewPage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Whether they may write anywhere, which is whether this has anything
	// to answer them; the address they give is asked about once it is a
	// name. This asked about "/", which an author granted /blog does not
	// hold, so they were refused 403 for a page under /blog that the editor
	// then let them write, and a deny on /legal was never asked at all.
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return
	}
	if s.Desk != nil {
		s.deskNewPage(w, r, p)
		return
	}
	raw := strings.Trim(strings.TrimSpace(r.URL.Query().Get("name")), "/")
	var parts []string
	for _, part := range strings.Split(raw, "/") {
		if slug := sheet.Slug(part); slug != "" {
			parts = append(parts, slug)
		}
	}
	name := strings.Join(parts, "/")
	// An address typed in a script with no spelling in Latin letters
	// (Arabic, Hebrew, Chinese) leaves no name, and is told that: it was
	// told to give an address, which it had.
	if name == "" && strings.Trim(raw, "/ ") != "" {
		http.Redirect(w, r, "/?e="+urlQueryEscape("A page address is written in Latin letters and "+
			"digits, and that one has none. Give the new page one, such as about-us; "+
			"its title can be in any language"), http.StatusSeeOther)
		return
	}
	if name == "" || len(parts) > 8 {
		http.Redirect(w, r, "/?e="+urlQueryEscape("Give the new page an address, such as about-us"), http.StatusSeeOther)
		return
	}
	// Asked by the store's own rule, so the editor is never opened on an
	// address it cannot save: 200 x's made a page name of 80, which the
	// store refuses, and the editor's Save ended on a bare 500.
	if store.CheckPath(name) != nil {
		http.Redirect(w, r, "/?e="+urlQueryEscape("That address is too long or has a part no page "+
			"name can hold. Give the new page a shorter one, such as about-us"), http.StatusSeeOther)
		return
	}
	// And by the page rule, which a usable address can still fail: under
	// data/ is where records are, and the Save would be refused there.
	if !store.ValidPageName(name) {
		http.Redirect(w, r, "/?e="+urlQueryEscape("Addresses under data/ are where the site's "+
			"records are kept, so no page can have one. Give the new page another, such as "+
			"about-data"), http.StatusSeeOther)
		return
	}
	if !s.canPage(w, r, p, auth.ActEditDraft, name) {
		return
	}
	http.Redirect(w, r, "/page/"+name, http.StatusSeeOther)
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/page/")
	if name == "" {
		http.NotFound(w, r)
		return
	}
	if !s.can(w, r, p, auth.ActView, "/"+name) {
		return
	}

	// The commit this form was rendered from. It travels back with the save so
	// a change made in another tab, by another person, in the meantime is
	// refused rather than silently overwritten.
	base := s.Store.GetRef(site.RefDraft)

	pages, ok := s.readableDraft(w, r, p)
	if !ok {
		return
	}
	body, exists := pages[name]

	// Somebody who may only read is shown the page, and an address with no
	// page is not one to show them: it rendered as an empty "Edit ghost",
	// for a page that is not there and that they could not have written.
	canEdit := s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/"+name).Allowed
	if !canEdit && !exists {
		http.NotFound(w, r)
		return
	}

	// Claim the page, advisorily. Somebody else holding it does not stop this
	// edit; it is shown so the two of them can talk before one loses work.
	//
	// Only by somebody who may edit it. Every GET claimed it, a reader's
	// too, so the next editor was told that a person who could not edit the
	// page "opened this page for editing recently", and an address that was
	// no page at all was claimed as one.
	//
	// And only when nobody else holds it. Opening the editor used to claim
	// the page whoever held it, so pat's claim and his note were replaced by
	// the claim of somebody who only looked: pat could no longer release it,
	// and the next person was warned about the wrong one. Somebody else's
	// claim is shown and left alone; taking it over is an act (`quilzo lock
	// PAGE`), not a visit.
	var heldBy *collab.Lock
	if canEdit && s.ChangeLocks != nil {
		_ = s.ChangeLocks(func(locks *collab.Locks) error {
			heldBy = nil
			now := time.Now()
			l, held := locks.Holder(name, now)
			switch {
			case held && l.Holder != p.Name:
				heldBy = &l
				return atomicfile.ErrUnchanged
			case held:
				// Their own claim, renewed with the note they gave it.
				locks.Claim(name, p.Name, l.Note, now)
			default:
				locks.Claim(name, p.Name, "", now)
			}
			return nil
		})
	}

	// A page with a type gets an editor built from the declaration: the right
	// control for each field, the author's own labels, and the fields that are
	// missing shown as empty rather than absent. Without one, fall back to
	// whatever keys the page happens to have — which is all the old editor
	// could ever do, and the reason it could not offer a date picker or say
	// what a field was for.
	var (
		fields   []field
		typeName string
	)
	if s.TypeFor != nil {
		if t, ok := s.TypeFor(name); ok {
			fields, typeName = s.withPictures(t, typedFields(t, body, s.pageNames())), t.Name
		}
	}
	if fields == nil {
		fields = flatten(body)
	}

	// The remarks about this page, beside the fields they are about. NotesOn
	// distinguishes "nobody has said anything" from "this build cannot tell
	// you", which look identical and mean opposite things.
	notes := s.noteRows(name, false)
	cells, _ := s.checkedFor([]string{name})

	// What points at this page, beside the thing somebody is about to change.
	//
	// The same walk that refuses a publish over a dangling reference, kept
	// rather than thrown away. Somebody rewriting a page had no way to find
	// out that two others name it until the publish said so, naming pages
	// they had changed for unrelated reasons.
	incoming := s.linksTo(name)

	// The page as its readers know it, for the heading; the name is shown
	// beside it.
	pageTitle := ""
	if m, ok := body.(map[string]any); ok {
		if t, ok := m["title"].(string); ok {
			pageTitle = strings.TrimSpace(t)
		}
	}

	// Which declared form the page carries, chosen from the forms there
	// are. A page could only be given one by writing its name into the
	// page's JSON, and Forms told people to paste HTML into a template.
	formChoices := s.formChoices(body)
	if formChoices != nil {
		kept := fields[:0:0]
		for _, f := range fields {
			if f.Key != "form" {
				kept = append(kept, f)
			}
		}
		fields = kept
	}

	// A page with nothing written in it yet is offered a title and a body to
	// write it with. The editor shows the fields a page already has, and a
	// page started from Pages has none, so New page opened on a form with no
	// box to type the page into: saving stored an empty page, and the editor
	// was as empty afterwards. A page built from sections is written on
	// Sections, and is not given fields it never had.
	bodyMap, _ := body.(map[string]any)
	_, sectioned := bodyMap[section.Field]
	if canEdit && typeName == "" && len(fields) == 0 && !sectioned {
		fields = []field{
			{Key: "title", Label: "Title", Input: "text"},
			{Key: "body", Label: "Body", Input: "text", Long: true},
		}
	}

	// Whether /preview/NAME has anything to show: the page, or a record at
	// a detail address. A page nobody has saved has neither, and framing
	// its preview framed a 404, which carries frame-ancestors 'none' like
	// every other answer: a blank pane and a framing error on the first
	// visit to every new page's editor.
	previewable := exists
	if !previewable {
		_, status, _ := s.previewRecord(pages, name)
		previewable = status == 0
	}

	// What the screen is to the person looking at it: a reader was shown
	// "Edit" over a page that said they could not edit it.
	verb := "Edit"
	if !canEdit {
		verb = "View"
	}

	s.render(w, r, "edit.html", map[string]any{
		"Verb":       verb,
		"PageTitle":  pageTitle,
		"Nav":        "pages",
		"CheckedOn":  s.Checked != nil && s.Checked.Store != nil,
		"CheckedNow": cells[name],
		"NotesOn":    s.Notes != nil && s.Notes.Store != nil,
		"Notes":      notes,
		"Title":      verb + " " + name, "Principal": p, "Name": name,
		"Fields": fields, "Exists": exists, "Type": typeName, "Previewable": previewable,
		"FormChoices": formChoices,
		"Incoming":    incoming,
		"Base":        base, "HeldBy": heldBy,
		"CanEdit":   canEdit,
		"NoIndex":   seo.NoIndex(body),
		"Canonical": canonicalRaw(body),
		"CanShare": exists && s.Shares != nil && s.Shares.Create != nil &&
			s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/"+name).Allowed,
		"ShareLinks": s.sharesFor(name),
		"Message":    r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
	})
}

// formChoice is one form a page may carry.
type formChoice struct {
	Name, Title string
	On          bool
}

// formChoices is the declared forms, the one a page carries marked, or nil
// when there are none to choose from.
func (s *Server) formChoices(body any) []formChoice {
	if s.Forms == nil || s.Forms.Load == nil {
		return nil
	}
	set, err := s.Forms.Load()
	if err != nil || set == nil || len(set.Forms) == 0 {
		return nil
	}
	current := ""
	if m, ok := body.(map[string]any); ok {
		current, _ = m["form"].(string)
	}
	out := make([]formChoice, 0, len(set.Forms))
	for _, f := range set.Forms {
		title := f.Label
		if title == "" {
			title = f.Name
		}
		out = append(out, formChoice{Name: f.Name, Title: title, On: f.Name == current})
	}
	return out
}

// field is one editable value.
type field struct {
	Key   string
	Value string
	Long  bool

	// The rest is filled in only when the page has a content type. A field
	// carrying its own label, help text and constraints is the difference
	// between an editor and a JSON form with nicer margins.
	Label    string
	Help     string
	Required bool
	Choices  []string
	Selected map[string]bool
	// Input is the HTML input type. It is chosen from the field kind rather
	// than guessed from the value, so an empty date field is still a date
	// picker and an empty number field still refuses letters.
	Input    string
	MaxLen   int
	Min      string
	Max      string
	Checkbox bool
	Checked  bool
	// AltFor names the field this one describes. Surfacing it in the editor is
	// ATAG 2.0 Part B: the tool helps the author produce accessible content
	// instead of checking afterwards whether they did.
	AltFor string
	// Suggest is the list a reference field offers, rendered as a <datalist>.
	//
	// Not a <select>, deliberately. A reference may name a page that does not
	// exist yet — the gate is where that is refused, not the editor — and a
	// select cannot express a value outside its options. A datalist is the
	// browser's own completion over a text input: it suggests without
	// constraining, and it needs no script, which is the only kind of widget
	// available here.
	Suggest []string
	// Pictures are what a picture field offers: the library's pictures,
	// each named by what it shows, so somebody types "rye" rather than the
	// hash of a file. A datalist for the same reason as Suggest.
	Pictures []pictureOption
	// SuggestID ties the input to its list. Per field, because two inputs
	// sharing one id is markup a browser resolves by picking the first.
	SuggestID string
	// Invalid marks the field a refusal is about, so a screen reader says
	// which box to fix rather than leaving the person to read the notice
	// and find it.
	Invalid bool
}

// pictureOption is one picture a field can name: its id, and what it shows.
type pictureOption struct{ ID, Alt string }

// withPictures offers the library's pictures to every field of a type that
// another field describes (alt_for): the fields that hold a picture.
func (s *Server) withPictures(t schema.Type, fields []field) []field {
	holds := map[string]bool{}
	for _, f := range t.Fields {
		if f.AltFor != "" {
			holds[f.AltFor] = true
		}
	}
	if len(holds) == 0 || s.Media == nil || s.Media.Library == nil {
		return fields
	}
	lib, err := s.Media.Library()
	if err != nil {
		return fields
	}
	files, err := lib.List()
	if err != nil {
		return fields
	}
	var pics []pictureOption
	for _, f := range files {
		if f.Kind == media.Image && f.RenditionOf == "" && strings.TrimSpace(f.Alt) != "" {
			pics = append(pics, pictureOption{ID: f.ID, Alt: f.Alt})
		}
	}
	if len(pics) == 0 {
		return fields
	}
	sort.Slice(pics, func(i, j int) bool { return pics[i].Alt < pics[j].Alt })
	for i := range fields {
		if holds[fields[i].Key] {
			fields[i].Pictures, fields[i].SuggestID = pics, "pictures-"+fields[i].Key
			fields[i].Help = strings.TrimSpace(fields[i].Help + " Type a word from what it shows to choose one.")
		}
	}
	return fields
}

// pageNames is the draft's pages, for a reference field to suggest.
//
// Sorted, because the order a map yields is random and a list that reorders
// between two visits to the same form looks like the store changed.
func (s *Server) pageNames() []string {
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(pages))
	for name := range pages {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// typedFields builds the editor from a content type.
//
// Fields appear in the order the type declares, not alphabetically and not in
// whatever order the JSON happened to be written. The declaration is the
// author's sequence of thought, and reordering it makes the form read as a list
// of unrelated boxes.
func typedFields(t schema.Type, body any, pages []string) []field {
	m, _ := body.(map[string]any)

	out := make([]field, 0, len(t.Fields)+4)
	declared := map[string]bool{}
	labels := map[string]string{}
	for _, f := range t.Fields {
		labels[f.Name] = f.Label
		if f.Label == "" {
			labels[f.Name] = f.Name
		}
	}
	for _, f := range t.Fields {
		declared[f.Name] = true

		e := field{
			Key: f.Name, Label: labels[f.Name], Help: f.Help, Required: f.Required,
			MaxLen: f.MaxLen, AltFor: f.AltFor, Input: "text",
		}
		// The field described, as the author knows it: by its label.
		if l, ok := labels[f.AltFor]; ok {
			e.AltFor = l
		}
		switch f.Kind {
		case schema.LongText:
			e.Long = true
		case schema.Number:
			e.Input = "number"
			if f.Min != nil {
				e.Min = fmt.Sprintf("%g", *f.Min)
			}
			if f.Max != nil {
				e.Max = fmt.Sprintf("%g", *f.Max)
			}
		case schema.Date:
			e.Input = "date"
		case schema.Time:
			e.Input = "time"
		case schema.URL:
			e.Input = "url"
		case schema.Email:
			e.Input = "email"
		case schema.Boolean:
			e.Checkbox = true
		case schema.Choice:
			e.Choices = f.Choices
		case schema.List:
			// Lists are edited as one value per line. A repeated-input widget
			// needs script to add and remove rows, and the admin has none: the
			// CSP forbids it and the absence is the security argument.
			//
			// Always a box of lines, and never a maxlength. Drawn from the
			// value, a list with no items yet was a one-line input, where
			// nothing typed became a second item; and a list's max_len,
			// copied to the box, was counted by the browser in characters
			// across every item, so a dish with five allergens could not be
			// saved once touched. What a list may hold is checked where the
			// CLI's, the API's and MCP's writes are.
			e.Long, e.MaxLen = true, 0
			e.Help = strings.TrimSpace(e.Help + " One per line.")
		case schema.Reference:
			e.Suggest = pages
			e.SuggestID = "pages-" + f.Name
			e.Help = strings.TrimSpace(e.Help +
				" The name of another page. Publishing refuses a name that " +
				"is not there.")
		}

		switch v := m[f.Name].(type) {
		case string:
			e.Value = v
			// Text of more than one line is drawn in a box that keeps its
			// lines: see multiLine.
			if f.Kind == schema.Text && multiLine(v) {
				e.Long = true
			}
		case float64:
			e.Value = fmt.Sprintf("%v", v)
		case bool:
			e.Checked = v
			e.Value = fmt.Sprintf("%v", v)
		case []any:
			// One item per line, as the list kind above is drawn. A value of
			// a list held by a field of another kind is shown the same way, so
			// the refusal its type gives on saving names something visible.
			parts := make([]string, 0, len(v))
			for _, item := range v {
				if str, ok := item.(string); ok {
					parts = append(parts, str)
				}
			}
			e.Value, e.Long = strings.Join(parts, "\n"), true
			if f.Kind != schema.List {
				e.Help = strings.TrimSpace(e.Help + " One per line.")
			}
		}
		if len(e.Choices) > 0 {
			e.Selected = map[string]bool{e.Value: true}
		}
		out = append(out, e)
	}

	// Anything the page carries that the type does not declare is shown last
	// and marked. Hiding it would let a value the type rejects sit in the page
	// invisibly, blocking every save with an error about a field the editor
	// never displayed.
	//
	// Shown holding what it holds. Only text was: a number, a boolean, a
	// list or an object was drawn as an empty box, and an empty box is how
	// a field is removed, so every save from the browser took them off the
	// page. Those are the fields every page may carry whatever its type
	// (schema.Reserved): a typed page lost its sections, its hero, its terms
	// and its members-only mark to an edit of its title, and a page for
	// members was public on the next publish.
	extra := make([]string, 0)
	for k := range m {
		if !declared[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		// Edited in the editor's own "Search engines" fieldset, as flatten
		// leaves it to.
		if k == seo.NoIndexField {
			continue
		}
		v, shown := undeclaredText(m[k], schema.Reserved(k))
		if !shown {
			continue
		}
		out = append(out, field{
			Key: k, Label: k, Value: v, Input: "text", Long: multiLine(v),
			Help: "Not declared by " + t.Name + ". Clear this field to remove it.",
		})
	}
	return out
}

// undeclaredText is what the editor's box holds for a value the page's type
// does not declare, and whether it is given a box at all.
//
// Text, a number and a boolean are shown as a page with no type shows them
// (flatten), and keepType reads them back as what they were. A list or an
// object has no box to be edited in, so it is shown as its JSON where the
// type refuses the field, for the refusal to name something visible and the
// box to be cleared; under a name every page may carry (reserved) it is not
// shown at all, because the type allows it, it is edited on its own screen,
// and a page with no type does not show it either.
func undeclaredText(v any, reserved bool) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case float64, bool:
		return fmt.Sprintf("%v", t), true
	}
	if reserved {
		return "", false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// multiLine reports whether text has a line break in it, and so has to be
// drawn in a multi-line box.
//
// A browser takes the line breaks out of what a one-line box holds before it
// submits it. Short text was drawn in one whatever it held, so an address or
// opening hours written on two lines by `quilzo add`, the API or an import
// was joined into one by the next save from the browser, though nobody had
// touched it.
func multiLine(text string) bool { return strings.ContainsAny(text, "\r\n") }

// canonicalRaw is what a page's canonical field says, usable or not, for
// the editor to show back.
func canonicalRaw(body any) string {
	m, _ := body.(map[string]any)
	s, _ := m[seo.CanonicalField].(string)
	return s
}

// flatten turns a page into a flat list of editable fields.
//
// Only the top level, and only scalars. A generic tree editor for arbitrary JSON
// is where CMS admin panels become unusable — and unusable-with-a-screen-reader
// long before that. Structured content is edited through the CLI or the API
// until there is a design worth defending.
func flatten(body any) []field {
	m, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// The fields a reader meets first come first; the rest stay in name order.
	lead := map[string]int{"title": 1, "heading": 2, "intro": 3, "summary": 4}
	rank := func(k string) int {
		if n, ok := lead[k]; ok {
			return n
		}
		return len(lead) + 1
	}
	sort.SliceStable(keys, func(i, j int) bool { return rank(keys[i]) < rank(keys[j]) })

	out := make([]field, 0, len(keys))
	for _, k := range keys {
		// Edited in the editor's own "Search engines" fieldset.
		if k == seo.NoIndexField || k == seo.CanonicalField {
			continue
		}
		switch v := m[k].(type) {
		case string:
			// A body is a box to write in however short it is so far: a new
			// page's editor offers it as one, and "Nine to five." saved into
			// it came back as a single line.
			// And text of more than one line, however short: see multiLine.
			out = append(out, field{Key: k, Label: keyLabel(k), Value: v,
				Long: len(v) > 80 || k == "body" || multiLine(v), Input: "text"})
		case float64:
			out = append(out, field{Key: k, Label: keyLabel(k), Value: fmt.Sprintf("%v", v),
				Input: "text"})
		case bool:
			out = append(out, field{Key: k, Label: keyLabel(k), Value: fmt.Sprintf("%v", v),
				Input: "text"})
		}
	}
	return out
}

// keyLabel is a field's key written as a label: "hero_alt" becomes
// "Hero alt". For a page with no type, which has no labels of its own.
func keyLabel(k string) string {
	s := strings.NewReplacer("_", " ", "-", " ").Replace(k)
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// coerceForm turns submitted strings into the shapes the type declares.
//
// An unparseable number is left as the string the person typed rather than
// silently dropped or zeroed. Validation then reports "must be a number", which
// is what happened, instead of the field quietly becoming 0 or vanishing — both
// of which lose work without saying so.
func coerceForm(t schema.Type, form url.Values, body map[string]any) {
	declared := map[string]bool{}

	for _, f := range t.Fields {
		declared[f.Name] = true
		values, present := form[f.Name]

		if f.Kind == schema.Boolean {
			// An unchecked box submits nothing at all, so absence is false
			// here — the one place where a missing key is a real value rather
			// than an omission.
			body[f.Name] = present && len(values) > 0 && values[0] == "true"
			continue
		}
		if !present || len(values) == 0 {
			continue
		}
		raw := formText(values[0])

		switch f.Kind {
		case schema.Number:
			if n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
				body[f.Name] = n
			} else if strings.TrimSpace(raw) == "" {
				delete(body, f.Name)
			} else {
				body[f.Name] = raw
			}
		case schema.List:
			items := []any{}
			for _, line := range strings.Split(raw, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					items = append(items, line)
				}
			}
			body[f.Name] = items
		default:
			// An optional field left blank is removed rather than stored as an
			// empty string. "" is a value, and a URL field holding it would be
			// a page with a link to nowhere.
			if raw == "" && !f.Required {
				delete(body, f.Name)
			} else {
				body[f.Name] = raw
			}
		}
	}

	// Undeclared keys the editor showed: an empty one is a deletion, which is
	// the only way to remove a field the type does not know about.
	for key, values := range form {
		if strings.HasPrefix(key, "__") || declared[key] {
			continue
		}
		if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
			delete(body, key)
			continue
		}
		// As what it was, when the box still says what it was drawn holding:
		// a number, a boolean, a list. See typedFields and keepType.
		body[key] = keepType(body[key], formText(values[0]))
	}
}

// handleSecurity is the posture dashboard.
//
// Server-rendered, with no script at all: the CSP on every admin response
// forbids it, and a security dashboard that needs a client-side framework to
// tell you a token is world-readable has the dependency the wrong way round.
func (s *Server) handleSecurity(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Reading the posture means reading the access policy, the token store and
	// the audit log: a list of exactly where the defences are thin is a
	// target list. It is a guarded area, so only an administrator over the
	// site, or somebody granted the area itself, reaches it.
	if !s.can(w, r, p, auth.ActView, auth.AreaCompliance) {
		return
	}
	if s.Posture == nil {
		// Nav even here. Somebody who clicked Security and landed on "not
		// wired up" is still on Security, and the footer's Help link is
		// derived from this key too — without it they get the introduction
		// instead of the section about the screen they are looking at.
		s.render(w, r, "message.html", map[string]any{
			"Nav":   "security",
			"Title": "Security", "Principal": p,
			"Heading": "The posture scanner is not wired up",
			"Body": "This build serves the admin without a posture scanner, so " +
				"nothing has been checked. An empty dashboard would read as a " +
				"clean one, which is why this says so instead.",
		})
		return
	}

	rep := s.Posture()
	var controls []string
	for c := range rep.Controls {
		controls = append(controls, c)
	}
	sort.Strings(controls)
	// Low and informational findings wait behind one line, so the serious
	// ones are what the screen opens on.
	low := 0
	for _, f := range rep.Findings {
		if sv := fmt.Sprint(f.Severity); sv == "low" || sv == "info" {
			low++
		}
	}

	// The headline is the tally, counts by severity and coverage, and the
	// score is not passed: see posture.Tally for why.
	counts := rep.Tally()
	var tally []tallyRow
	for _, c := range counts.Severities {
		tally = append(tally, tallyRow{Severity: string(c.Severity), Count: c.Count, Icon: severityIcon(c.Severity)})
	}

	s.render(w, r, "security.html", map[string]any{
		"Nav":   "security",
		"Title": "Security", "Principal": p, "Low": low,
		"Report": rep, "Controls": controls, "Tally": tally, "Counts": counts,
		"Throttled": s.throttled(), "Ran": ranAgo(rep.At),
		"Holders":     s.tokenHolders(rep.Findings),
		"OpensShield": s.opens(p, "shield"), "OpensSignins": s.opens(p, "signins"),
	})
}

// tokenHolders is whose token each finding about a token is about, by the
// token id that is the finding's resource.
//
// A finding names a token by its name and id and not its holder, because
// it goes into exports, OSCAL and the audit stream and the holder's name
// went with it in clear. The administrator reading this screen still has
// to know whom to ask before revoking it, and this screen may show them.
func (s *Server) tokenHolders(findings []posture.Finding) map[string]string {
	if s.TokensNow() == nil || len(findings) == 0 {
		return nil
	}
	about := map[string]bool{}
	for _, f := range findings {
		if f.Resource != "" {
			about[f.Resource] = true
		}
	}
	holders := map[string]string{}
	for _, t := range s.TokensNow().Snapshot() {
		if about[t.ID] {
			holders[t.ID] = t.Principal
		}
	}
	return holders
}

// throttled is who is currently being slowed down, or nothing.
//
// # Why this screen and not a command
//
// throttle.Snapshot and Limiter.State were written "for `quilzo auth
// throttled`", which does not exist — and could not, as written. The limiter's
// counters live in the memory of the process holding them, and the command
// line is a different process: a CLI subcommand would report an empty limiter
// it had just constructed, every time, and look like nothing was happening.
//
// This is the process that has one. So the state goes on the posture screen,
// which is where somebody asking "is something happening" already looks.
//
// Without it, the throttle's consequences were unobservable on every surface:
// no way to see that an address had reached the ceiling, or that the alert
// threshold had been crossed, short of reading the audit log for
// auth.failures and counting.
//
// The subjects are opaque by construction — the limiter holds HMACs — so this
// reports counts and timings and cannot say who. That is the package's own
// decision and the right one: the list of principals currently being attacked
// is itself worth protecting, and the audit log has the pseudonymised
// identifiers for the case where somebody does need them.
func (s *Server) throttled() []throttle.Snapshot {
	if s.Throttle == nil {
		return nil
	}
	return s.Throttle.State()
}

// tallyRow is one severity in the Security screen's headline: its word,
// how many findings the scan reported at it, and the symbol drawn beside
// the word, so the colour is never all that says how bad it is.
type tallyRow struct {
	Severity string
	Count    int
	Icon     string
}

// severityIcon is the symbol for a severity: the same symbols the screens'
// bands use for the same steps, from most serious to least.
func severityIcon(s posture.Severity) string {
	switch s {
	case posture.Critical:
		return "dangerous"
	case posture.High:
		return "warning"
	case posture.Medium:
		return "error"
	default:
		return "info"
	}
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, auth.AreaCompliance) {
		return
	}
	s.render(w, r, "rules.html", map[string]any{
		"Nav":   "security",
		"Title": "What is checked", "Principal": p, "Rules": posture.Rules(),
	})
}

// handleRule answers "why does this matter" for one rule.
//
// The reasoning is a first-class page rather than a tooltip because a finding
// somebody does not understand is a finding they argue with, and the argument
// costs more than the fix.
func (s *Server) handleRule(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, auth.AreaCompliance) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/security/rule/")
	rule, found := posture.Explain(id)
	if !found {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{
		"Nav":   "security",
		"Title": rule.Title, "Principal": p, "Rules": []posture.Rule{rule},
		"One": true,
	}
	// Where it stands now: a rule's page says whether it is failing here,
	// and what to run, before why it matters.
	if s.Posture != nil {
		rep := s.Posture()
		var now []posture.Finding
		for _, f := range rep.Findings {
			if f.Rule == rule.ID {
				now = append(now, f)
			}
		}
		data["Checked"], data["Failing"] = true, now
		// Whose token, as the Security screen says it: the fix here says
		// --principal HOLDER, and this is where its link leads.
		data["Holders"] = s.tokenHolders(now)
	}
	s.render(w, r, "rules.html", data)
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		// What was refused is shown at this address, and opened again.
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := r.FormValue("__name")
	if name == "" {
		http.Error(w, "no page name", http.StatusBadRequest)
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/"+name) {
		return
	}
	// A name the store cannot hold is the person's to change, and is said
	// so here, on a page of this screen, before anything is read or written.
	// It was met only at the commit, and the save of an editor opened on such
	// an address ended on a plain-text 500 with no way back.
	if err := store.CheckPageName(name); err != nil {
		// What to do next depends on which rule it failed: a shorter
		// address helps a long one, and not one under data/.
		next := "Start the page again from Pages with a shorter address, such as about-us."
		if store.ValidPath(name) {
			next = "Start the page again from Pages with an address outside data/, " +
				"such as about-data."
		}
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusBadRequest,
			"Nav": "pages", "Title": "Not saved", "Principal": p,
			"Heading": "This address cannot be a page",
			"Body":    "Nothing was saved. " + err.Error() + ". " + next,
			"Back":    crumb{Label: "Pages", Path: "/"},
		})
		return
	}

	// Two different situations arrive here as the same error, and only one of
	// them may be turned into an empty page set.
	//
	// A store where nobody has saved anything has no draft ref, and that is
	// exactly the state the first save runs in — the page being written is the
	// first page. Starting from empty is correct.
	//
	// A store whose draft ref is set and whose objects will not load is corrupt,
	// and starting from empty there would commit a one-page draft over the top
	// of whatever could not be read. That is the failure worth being careful
	// about: it turns a recoverable read error into silent data loss.
	//
	// The ref itself is what separates them, so it is what gets asked.
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil {
		if s.Store.GetRef(site.RefDraft) != "" {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		pages = map[string]any{}
	}
	body := s.pageFromForm(pages, name, r.Form)
	pages[name] = body
	// The page as this save leaves it, whose language the form may change
	// (fieldsLimit), as well as the page as it was (can).
	if why := cmp.Or(s.fieldsLimit(p, auth.ActEditDraft, name, body), s.hiddenReuse(p, name, body)); why != "" {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusForbidden,
			"Title": "Not permitted", "Principal": p,
			"Heading": "This credential cannot do that",
			"Body":    why,
		})
		return
	}

	msg := r.FormValue("__message")
	if strings.TrimSpace(msg) == "" {
		msg = "edit " + name
	}
	// A person's change cannot say a machine wrote it, as on the command
	// line (collab.PersonsMessage): the approval gate reads who wrote a
	// change from its message.
	if err := collab.PersonsMessage(msg); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	// Content types are enforced here as well as in the CLI. This project has
	// twice shipped a rule the terminal honoured and the browser did not, and
	// the browser is where most editing happens.
	//
	// The page being written, and not the whole draft. Checking everything on
	// every save sounds stricter and is worse in the one way that matters: any
	// page can be made invalid without being written to — give an existing page
	// a type it does not satisfy — and from that moment nobody can save
	// anything. The error names a page the author was not touching and may not
	// have permission to fix, so an author scoped to their own posts is simply
	// stuck until somebody else notices.
	//
	// Nothing is lost by narrowing it, because the whole-draft check now runs
	// at publish, which is where it belongs and where it was missing: types
	// were checked on every save and not at all on the way out, so binding a
	// type after saving was enough to put content on the live site that
	// violated its own type.
	if s.CheckTypes != nil {
		if failures := s.CheckTypes(map[string]any{name: body}); len(failures) > 0 {
			s.renderTypeFailures(w, r, p, name, failures)
			return
		}
	}

	was := s.Store.GetRef(site.RefDraft)
	commit, err := s.saveBeside(pages, msg, p.Name, r.FormValue("__base"), name)
	if err != nil {
		var c *site.Conflict
		if errors.As(err, &c) {
			s.renderConflict(w, r, p, name, c)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// AU-3, and it was missing from the most common write in the product.
	//
	// Every other surface records a page write: `quilzo add` does, the agent
	// interface does, and the content API does through OnWrite. This interface recorded deleting a page, editing its sections and
	// removing a selection of them — and not the ordinary save. So somebody
	// editing the text of a live legal page left an entry saying it was
	// published and nothing saying who changed what, while the same edit from
	// a script was recorded in full.
	s.byHand(p, was, commit)
	s.audit("content.save", pageResource(name), map[string]string{
		"by": p.Name, "commit": shortHash(commit), "message": msg,
	})

	// The claim is released on save. Holding it after the work is done is how
	// a lock outlives its purpose.
	if s.ChangeLocks != nil {
		_ = s.ChangeLocks(func(locks *collab.Locks) error { return released(locks.Release(name, p.Name, time.Now())) })
	}
	// Redirect after post so a refresh does not re-submit, and so the browser's
	// back button behaves the way the person expects.
	//
	// On to Sections when the editor's "Save, then add sections" was pressed:
	// Sections builds a page that is there, and a page started from Pages is
	// not there until this save, so a link to it from the new page's editor
	// would have led to a 404.
	if r.FormValue("__then") == "sections" {
		http.Redirect(w, r, "/sections?page="+url.QueryEscape(name), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/review?saved="+name, http.StatusSeeOther)
}

// reviewChange is a row of Review's changes: the page, and the fields that
// changed in it when the reader may see them.
type reviewChange struct {
	site.Change
	Fields []site.FieldChange
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.canAnywhere(w, r, p, auth.ActView) {
		return
	}

	if s.goesOn(w, r, p) {
		return
	}
	s.showReview(w, r, p, 0, r.URL.Query().Get("e"))
}

// showReview draws Review, with what stopped a publish when something did.
func (s *Server) showReview(w http.ResponseWriter, r *http.Request, p principal, status int, problem string) {
	shown := s.Store.GetRef(site.RefDraft)
	live := s.Store.GetRef(site.RefLive)
	mine, _ := s.accountFor(p, shown)
	isMine := func(page string) bool { return mine[page] != "" }
	draft := s.theirs(shown)
	changes, hidden := s.changesTo(p, draft)

	reports, a11yErr := s.checkAll(draft)
	staged, promote := s.stagedFirst(draft)
	a11yUnavailable := ""
	if a11yErr != nil {
		// Said on the screen rather than left as an empty list, which is what
		// "no blocking failures" would have been reporting.
		a11yUnavailable = a11yErr.Error()
	}
	// The provenance gate, asked here as Publish will ask it. Review showed
	// accessibility and not this, so an editor learnt of the Article 50 gate
	// only from the refusal after pressing Publish, and was given the reason
	// box there and not here.
	unmarked, provErr := s.unmarkedPages(draft)
	provUnavailable := ""
	if provErr != nil {
		// Said, as the accessibility error is: no list here would read as
		// every page carrying its mark.
		provUnavailable = provErr.Error()
	}
	unmarkedShown, unmarkedHidden := s.readablePages(p, slices.DeleteFunc(unmarked, isMine))
	// Pages already past their date and menu entries pointing at nothing,
	// asked here as Publish will ask them: the reason box clears them as
	// it clears the two above, and an editor met them only by being
	// refused. Unreadable is no pages, as at publish; the accessibility
	// check above says when the draft cannot be read. Menus that cannot be
	// read are said, as Publish refuses them, rather than left for the
	// refusal after Publish is pressed. No draft is nothing to check.
	var stale map[string]string
	var broken []string
	navUnavailable := ""
	if draft != "" {
		stale, _ = site.ExpiredOnPublishByPage(s.Store, draft, time.Now())
		var navErr error
		if broken, navErr = s.brokenLinks(site.PagesOf(s.Store, draft)); navErr != nil {
			navUnavailable = navErr.Error()
		}
	}
	expiredShown, expiredHidden := s.readableFindings(p, stale)
	// The EU AI Act gate, asked here as Publish will ask it (it is one of
	// ContentGates), so an editor meets a model's page that needs its
	// disclosure or a person's review before pressing Publish rather than
	// after. Unreadable shows nothing here; Publish refuses on it.
	var aiActRefused []string
	if s.Article50 != nil && draft != "" {
		if on, standings, aerr := s.Article50(draft); aerr == nil && on {
			for _, st := range provenance.Refused(standings) {
				aiActRefused = append(aiActRefused, st.Page)
			}
		}
	}
	aiActShown, aiActHidden := s.readablePages(p, slices.DeleteFunc(aiActRefused, isMine))
	st := s.approvalFor(p, draft)
	var ceremony map[string]any
	n := ""
	if st.CanApprove && st.Ceremony {
		n, _ = nonce()
		ceremony = map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}
		s.passkeyPolicy(w, n)
	}
	outside, outsideHidden, outsideErr := s.outsideReviewFor(p)
	// What the draft leaves for a person to write in, asked for here. Not of
	// a release on its way through staging, whose pages are not the draft's.
	var blanks []fillBlank
	if promote == nil {
		var err error
		if blanks, err = s.blanksFor(p); err != nil && problem == "" {
			problem = err.Error()
		}
		if s.Desk != nil && r.Method == http.MethodPost {
			// What they wrote beside the button is still theirs when it is
			// not published: the boxes came back empty.
			for i, given := 0, deskFills(r); i < len(blanks); i++ {
				blanks[i].Value = given[blanks[i].What]
			}
		}
	}
	data := map[string]any{
		"Outside":                  outside,
		"OutsideHidden":            outsideHidden,
		"OutsideUnavailable":       outsideErr,
		"AccessibilityUnavailable": a11yUnavailable,
		"ProvenanceUnavailable":    provUnavailable,
		"NavigationUnavailable":    navUnavailable,
		"Approval":                 st,
		"Ceremony":                 ceremony,
		"Nonce":                    n,
		"Message":                  r.URL.Query().Get("m"),
		"Nav":                      "review",
		"Title":                    "Review", "Principal": p, "Changes": changes,
		"HiddenChanges": hidden,
		"Reports":       reports, "Blocking": a11y.BlockingCount(reports),
		"Unmarked": unmarkedShown, "UnmarkedHidden": unmarkedHidden,
		"Expired": expiredShown, "ExpiredHidden": expiredHidden,
		"AIActRefused": aiActShown, "AIActHidden": aiActHidden,
		"BrokenLinks": broken, "NoService": s.withoutService(p, draft),
		"Saved":      r.URL.Query().Get("saved"),
		"CanPublish": s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed,
		"Nothing":    draft == "" || draft == live,
		"Unmade":     draft == "" && live == "",
		"LookWaits":  s.lookWaits(),
		"Staged":     staged,
		"Promote":    promote,
		"Blanks":     blanks,
	}
	if s.Desk != nil && draft != "" {
		s.deskReview(r, shown, draft, blanks, data)
		pages := site.PagesOf(s.Store, draft)
		data["Nowhere"], data["Samples"], data["Stop"] = leadNowhere(pages), samplesOn(pages), s.stopsFor(draft, stale, broken)
	}
	if problem != "" {
		data["Error"] = problem
	}
	if status != 0 {
		data["Status"] = status
	}
	s.render(w, r, "review.html", data)
}

// readablePages is pages as Review may tell p of them: the ones p may
// read, named, and how many more there are. The pages with no provenance
// are the whole draft and not only what changed, so the list named pages
// a session confined away from them may not read, as the list of changes
// once did.
func (s *Server) readablePages(p principal, pages []string) ([]string, int) {
	var shown []string
	hidden := 0
	for _, page := range pages {
		if !s.allows(p, auth.ActView, pageResource(page)) {
			hidden++
			continue
		}
		shown = append(shown, page)
	}
	return shown, hidden
}

// readableFindings is findings keyed by the page each is about, as Review
// may tell p of them: those about pages p may read, in page order, and how
// many more there are. A finding names its page, so one about a page p
// may not read is counted and not shown.
func (s *Server) readableFindings(p principal, byPage map[string]string) ([]string, int) {
	pages := make([]string, 0, len(byPage))
	for page := range byPage {
		pages = append(pages, page)
	}
	sort.Strings(pages)
	shown, hidden := s.readablePages(p, pages)
	out := make([]string, 0, len(shown))
	for _, page := range shown {
		out = append(out, byPage[page])
	}
	return out, hidden
}

// stagedFirst is how Review sends the draft on once an environment comes
// before production (site.Unstaged): why it is not published from here,
// and the promotion into that environment, which Publishing takes on to
// production. Empty when the draft may be published as it is; a reason
// and no promotion when the environments could not be read, which refuses
// rather than skipping a check that did not run.
func (s *Server) stagedFirst(draft string) (string, map[string]any) {
	if s.Publishing == nil || s.Publishing.Envs == nil {
		return "", nil
	}
	e, err := s.Publishing.Envs()
	if err != nil {
		return "The environments could not be read, so publishing would skip a check that did not run: " + err.Error(), nil
	}
	if site.Unstaged(s.Store, e, draft) == nil {
		return "", nil
	}
	before, _ := e.BeforeProduction()
	return fmt.Sprintf("%s comes before %s, so the draft goes to %s first, and on to %s from Publishing once it has been looked at there.",
			before.Name, e.Production().Name, before.Name, e.Production().Name),
		map[string]any{"From": "draft", "To": before.Name}
}

// changesTo is what publishing commit would change on the live site, as
// Review lists it to p: the changes to pages p may read, and how many more
// there are.
//
// One function for Review and for every refusal drawn on the same screen.
// The refusals were rendered without it, so the one asking for a reason to
// publish pages with no provenance said "No content differences" at the
// moment the person was asked to write that reason against them. A page p
// may not read is counted and not named, as deniedChanges counts it: the
// list named it, and told a session confined away from a page what the
// page was called.
func (s *Server) changesTo(p principal, commit string) ([]reviewChange, int) {
	if commit == "" {
		return nil, 0
	}
	changes, _ := site.Diff(s.Store, s.Store.GetRef(site.RefLive), s.theirs(commit))
	shown := make([]reviewChange, 0, len(changes))
	hidden := 0
	for _, c := range changes {
		id := c.After
		if id == "" {
			id = c.Before
		}
		if s.PolicyNow() != nil && !s.Store.IsTree(id) && !s.allows(p, auth.ActView, pageResource(c.Path)) {
			hidden++
			continue
		}
		// What changed inside each page, for the pages this person may
		// read. The screen tells whoever approves a change to read it
		// first, and it showed the page's name and "modified": nothing it
		// said.
		rc := reviewChange{Change: c}
		if c.Kind == "modified" && s.allows(p, auth.ActView, pageResource(c.Path)) {
			rc.Fields, _ = site.FieldChanges(s.Store, c)
		}
		shown = append(shown, rc)
	}
	return shown, hidden
}

// checkAll renders every page and runs the accessibility checks.
//
// The error is the difference between "nothing is wrong" and "nothing was
// looked at", and this used to return only the first. Every failure on the way
// to a rendered page — the draft unreadable, a page that would not assemble, a
// template that would not render — came back as an empty slice, which reads to
// every caller as a clean check, and the publish handler then reported zero
// blocking failures over pages it had never rendered.
//
// The command line has refused on a gate error for as long as somebody has
// been looking, and says why at length: a gate that cannot run must not exit
// like a gate that passed.
func (s *Server) checkAll(commitID string) ([]*a11y.Report, error) {
	if commitID == "" {
		return nil, nil // no draft is nothing to check, not a failure
	}
	// The design read once, for every question this asks of it. The host
	// hands over a new one whenever templates/ changes (SetDesign), and a
	// check that read it again for each question could be told a page's
	// layout was there and then, rendering it, that it was not: the page
	// was then neither reported nor checked, and passed.
	layouts := s.layouts()
	if layouts.Len() == 0 {
		// Not a failure. A server started without a template directory is a
		// store that renders somewhere else, which the command line treats as
		// the one legitimate reason to turn this gate off — it has
		// --no-a11y-check for exactly this and nothing here would have an
		// escape hatch. The review screen already says "no template
		// configured, so nothing was rendered to check", which is the honest
		// version of the same answer.
		//
		// The silent skips this function used to make were a different thing:
		// those were layouts that exist, pages that should have rendered, and
		// errors on the way.
		return nil, nil
	}
	pages, err := site.PagesAt(s.Store, commitID)
	if err != nil {
		return nil, err
	}
	// Rendered the way the public server renders them, which is not what this
	// did before: it passed the page and nothing else, so every check ran
	// against a document with no navigation and no listings in it.
	//
	// That is wrong in both directions and both directions happened. A site
	// whose header wrapped its name in a link failed thirteen times over,
	// because in this version of the page the link had nothing inside it — and
	// the only way past was the override, which is meant for judgement calls
	// and not for the gate being wrong. The quieter direction is worse: a real
	// failure inside a menu or a listing is invisible to a check that renders
	// neither.
	src := s.sources(commitID, pages)
	rendered := map[string]string{}

	// A page asking for a layout this site does not have is a blocking failure
	// of its own, named before anything is published. The comment here used to
	// say it was "reported as its own blocking finding below rather than
	// skipped" and the code skipped it, with nothing below — so a page with a
	// typo in its layout name rendered to nothing for readers, contributed
	// zero to the blocking count, and published cleanly from the browser while
	// the command line refused it.
	var extra []*a11y.Report
	for page, layout := range layouts.Missing(pages) {
		extra = append(extra, a11y.Blocker(page, "layout-not-found", "",
			fmt.Sprintf("this page asks for the %q layout, which this site "+
				"does not have. It would not render for a reader at all. "+
				"Layouts available: %s", layout,
				strings.Join(layouts.Names(), ", "))))
	}
	// The theme's contrast, as `quilzo publish` checks it. This path did
	// not: a palette saved below 4.5:1 with `quilzo theme set --force`,
	// which says the publish gate will refuse it, went live from the
	// browser.
	extra = append(extra, s.themeBlockers()...)
	backdrop := s.backdropFindings()

	for name, body := range pages {
		ctx, cerr := src.For(name, body, nil)
		if cerr != nil {
			return nil, fmt.Errorf("assembling %s: %w", name, cerr)
		}
		_, layout, lerr := layouts.For(body)
		if lerr != nil {
			// Already reported above. Rendering it through something else to
			// have something to check would be checking a document nobody is
			// served.
			continue
		}
		out, err := tmpl.Render(layout, ctx)
		if err != nil {
			return nil, fmt.Errorf("rendering %s: %w", name, err)
		}
		rendered[name] = out
		// The words over a backdrop, as `quilzo publish` judges them: for a
		// page that has one, against the worst picture its veil could cover.
		if render.HasBackdrop(ctx["page"]) {
			for _, f := range backdrop {
				if f.Blocking {
					extra = append(extra, a11y.Blocker(name, "backdrop-contrast", f.Criterion, f.Detail))
				}
			}
		}
	}
	return append(a11y.CheckAllWith(rendered, a11y.Options{Sound: s.mediaSound()}), extra...), nil
}

// deniedChanges are the pages a publish of draft would change that this
// session may not publish, at most a few of them, named, and those it may
// not read counted: the page list leaves those out, so a refusal naming
// one told the reader what a deny was there to keep from them.
func (s *Server) deniedChanges(p principal, draft string) []string {
	if s.PolicyNow() == nil || draft == "" {
		return nil
	}
	changes, err := site.Diff(s.Store, s.Store.GetRef(site.RefLive), draft)
	if err != nil {
		return []string{"(the changes could not be read: " + err.Error() + ")"}
	}
	var out []string
	hidden := 0
	for _, c := range changes {
		id := c.After
		if id == "" {
			id = c.Before
		}
		if s.Store.IsTree(id) || s.allows(p, auth.ActPublish, pageResource(c.Path)) {
			continue
		}
		if !s.allows(p, auth.ActView, pageResource(c.Path)) {
			hidden++
			continue
		}
		if len(out) < 5 {
			out = append(out, c.Path)
		}
	}
	if hidden > 0 {
		out = append(out, plural2(hidden, "one page", fmt.Sprintf("%d pages", hidden))+" you may not read")
	}
	return out
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		// What was refused is shown at this address, and opened again.
		http.Redirect(w, r, "/review", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	if s.Frozen != nil {
		if ferr := s.Frozen(); ferr != nil {
			frozenChanges, frozenHidden := s.changesTo(p, s.Store.GetRef(site.RefDraft))
			s.audit("publish", "/", map[string]string{"outcome": "refused", "by": p.Name, "reason": ferr.Error()})
			s.render(w, r, "review.html", map[string]any{"Status": http.StatusConflict,
				"Nav": "review", "Title": "Review", "Principal": p,
				"Changes": frozenChanges, "HiddenChanges": frozenHidden,
				"CanPublish": false, "Error": ferr.Error()})
			return
		}
	}

	// What only they know, written in beside the button, goes in first and
	// is checked and published with the rest.
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if s.Desk != nil {
		// One press after another, and with a new web app and going back.
		s.Desk.making.Lock()
		defer s.Desk.making.Unlock()
	}
	// The draft as it is now goes live, and one person's screen says which it
	// showed them: their press is a yes to that one.
	if at := s.Store.GetRef(site.RefDraft); s.Desk != nil && r.PostForm.Get("shown") != at {
		if at == "" {
			http.Redirect(w, r, "/review", http.StatusSeeOther)
			return
		}
		if s.nothingNew() && !s.lookWaits() {
			// They pressed twice, or went back and pressed once more, and it
			// is there.
			s.saidPublished(w, r, p, true)
			return
		}
		s.showReview(w, r, p, http.StatusConflict, errOtherSince.Error())
		return
	}
	values := writtenIn(r)
	if s.Desk != nil {
		// What they left empty stays a question on their pages, and visitors
		// get the page without it.
		values = deskFills(r)
		maps.DeleteFunc(values, func(_, v string) bool { return v == "" })
		if err := s.cardFromReview(p, values); err != nil {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, sentenceCase(err.Error())+".")
			return
		}
	}
	if len(values) > 0 {
		if s.Features == nil || s.Features.Fill == nil || !s.can(w, r, p, auth.ActEditDraft, "/") {
			return
		}
		if _, _, err := s.Features.Fill(values, p.actor()); err != nil {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, err.Error())
			return
		}
	}

	draft := s.Store.GetRef(site.RefDraft)
	if staged, promote := s.stagedFirst(draft); staged != "" {
		s.audit("publish", "/", map[string]string{"outcome": "refused", "by": p.Name, "reason": "unstaged"})
		changes, hidden := s.changesTo(p, draft)
		s.render(w, r, "review.html", map[string]any{"Status": http.StatusConflict,
			"Nav": "review", "Title": "Review", "Principal": p,
			"Changes": changes, "HiddenChanges": hidden,
			"Blocking": 0, "CanPublish": promote != nil, "Promote": promote, "Error": staged})
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	if s.Desk != nil {
		if _, err := s.accountFor(p, draft); err != nil {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, plainOr(err, "That you wrote these pages could not be written down, so nothing went online. Do it once more."))
			return
		}
		if err := s.deskApproves(p, draft); err != nil {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, err.Error())
			return
		}
		made, err := s.forVisitors(draft)
		if err != nil {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, plainOr(err, "Your pages could not be made ready for visitors, so nothing went out. What you made is still here."))
			return
		}
		draft = made
	}
	// The design as the checks find it, so the publish records that one.
	checked := s.designDigest()
	waived, refusal := s.publishChecks(p, draft, reason)
	if refusal != nil {
		if left, err := s.blanksFor(p); refusal.gate == publishgate.Blanks && err == nil && len(left) > 0 {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, stillBlank(len(left)))
			return
		}
		if s.Desk != nil && refusal.page == "review.html" {
			refusal.data["Error"] = sayReadFirst
		}
		if s.Desk != nil && refusal.page != "review.html" {
			s.showReview(w, r, p, http.StatusUnprocessableEntity, sayMendFirst)
			return
		}
		s.showRefusal(w, r, refusal, nil)
		return
	}

	// The commit that was checked, and not whatever the draft is by now: a
	// save landing between the checks and this would go live unchecked.
	designChanged, undoDesign, derr := s.publishDesign(checked)
	if derr != nil {
		s.audit("publish", "/", map[string]string{
			"by": p.Name, "outcome": "failed", "detail": derr.Error()})
		http.Error(w, derr.Error(), http.StatusInternalServerError)
		return
	}
	pub, err := site.Publish(s.Store, draft)
	if err != nil {
		undoDesign()
		s.audit("publish", "/", map[string]string{
			"by": p.Name, "outcome": "failed", "detail": err.Error()})
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.recordPublishedDesign(p, pub, waived, reason, designChanged)
	if s.Desk != nil {
		_ = s.keepWas(p)
		s.saidPublished(w, r, p, len(pub.Changes) == 0 && !designChanged)
		return
	}
	verb := "are"
	if len(pub.Changes) == 1 {
		verb = "is"
	}
	body := fmt.Sprintf("%d change%s %s now live. The version before is "+
		"kept, so you can go back to it on History.",
		len(pub.Changes), plural(len(pub.Changes)), verb)
	switch {
	case !designChanged && len(pub.Changes) == 0 && pub.Previous == pub.Published:
		body = "Everything was live already, so nothing has changed."
	case designChanged && len(pub.Changes) == 0 && pub.Previous == pub.Published:
		body = "The design is live now. The pages were live already, so nothing a " +
			"rollback goes back to has moved."
	case designChanged:
		body += " The design changed since the last publish, and the site takes it with them."
	}
	s.render(w, r, "message.html", map[string]any{
		"Title": "Published", "Principal": p,
		"Heading": "Published",
		"Body":    body,
		// What was waived, and not the word "accessibility" whatever it was.
		// The template said "Published with an accessibility override" for
		// every one of the four gates this box clears, so somebody who typed a
		// reason for an unmarked page was told they had overridden an
		// accessibility failure — which is the wrong record of the wrong
		// decision, on the screen where the decision is confirmed.
		"Override": reason,
		"Waived":   waived,
		"Site":     s.siteAddress(),
		"NobodyIn": s.nobodyIn(p),
	})
}

// publishRefusal is why a commit does not go live, as the screen shows it:
// a page and what it shows, or a plain error.
type publishRefusal struct {
	// gate is the content check that refused, when one did.
	gate   string
	status int
	page   string
	data   map[string]any
	text   string
}

// showRefusal writes a refusal. A promotion's carries what was being
// promoted, so the reason box on it promotes that rather than publishing
// the draft.
func (s *Server) showRefusal(w http.ResponseWriter, r *http.Request, ref *publishRefusal, promote map[string]any) {
	if ref.page == "" {
		http.Error(w, ref.text, ref.status)
		return
	}
	if promote != nil {
		ref.data["Promote"] = promote
	}
	s.render(w, r, ref.page, ref.data)
}

// publishChecks runs every check publishing makes on draft, the commit
// that would go live, for p, with reason waiving what a reason waives. It
// says what was waived, or why the commit may not go live.
//
// Review → Publish asks it about the draft, and a promotion into
// production about the commit it would move. The Publishing screen moved
// the live ref with none of these, so a draft Publish refused went live
// from there, straight from the draft or by way of staging.
func (s *Server) publishChecks(p principal, draft, reason string) (waived []string, refusal *publishRefusal) {
	// Every refusal drawn on Review shows what would go live, as Review did
	// before the button was pressed: here once rather than at each of the
	// refusals below, which had all left it out.
	//
	// And the pages with no provenance, with the reason box they need, once
	// the gate has found them. A refusal past that gate — an approval
	// missing, a broken link — was drawn without them, so its Publish
	// button, pressed again, was refused for the provenance nobody had been
	// shown. A promotion into production is refused on this screen too.
	//
	// The same for pages already past their date and menu entries pointing
	// at nothing, which the same box clears.
	var unmarked, broken []string
	var stale map[string]string
	defer func() {
		if refusal == nil || refusal.page != "review.html" {
			return
		}
		if refusal.data["Changes"] == nil {
			refusal.data["Changes"], refusal.data["HiddenChanges"] = s.changesTo(p, draft)
		}
		if len(unmarked) > 0 {
			refusal.data["Unmarked"], refusal.data["UnmarkedHidden"] = s.readablePages(p, unmarked)
		}
		if len(stale) > 0 {
			refusal.data["Expired"], refusal.data["ExpiredHidden"] = s.readableFindings(p, stale)
		}
		if len(broken) > 0 {
			refusal.data["BrokenLinks"] = broken
		}
	}()
	// Each page the publish would change, asked about its own path: a deny
	// of publishing on /legal is not seen by the caller's check on "/".
	if denied := s.deniedChanges(p, draft); len(denied) > 0 {
		msg := fmt.Sprintf("Publishing the draft would change %s, which you may not publish.",
			strings.Join(denied, ", "))
		s.audit("publish", "/", map[string]string{"outcome": "refused", "by": p.Name, "reason": "authorisation"})
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusForbidden,
			"Nav": "review", "Title": "Review", "Principal": p,
			"CanPublish": false, "Error": msg}}
	}

	// Every check about the content, first and unwaivable.
	//
	// This screen used to run four fewer gates than `quilzo publish` —
	// classification, image rights, arrangement and claims — and published a
	// draft the command line refuses, with an unsubstantiated claim on it.
	// internal/gate has the table and the demonstration.
	//
	// Before the reason box, and not clearable by it. The waiver on this
	// screen is one text field that already clears more gates than the person
	// typing in it is thinking about; adding four more to it would be worse
	// than leaving them out.
	if s.ContentGates == nil {
		return waived, &publishRefusal{status: http.StatusServiceUnavailable,
			text: "the content checks are not wired up in this build, so " +
				"publishing would claim checks that did not happen"}
	}
	refused, advisory, gerr := s.ContentGates(draft)
	if gerr != nil {
		return waived, &publishRefusal{page: "message.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Not published", "Principal": p,
			"Heading": "A check could not run", "Body": gerr.Error(),
		}}
	}
	if refused != nil {
		details := make([]string, 0, len(refused.Findings))
		for _, f := range refused.Findings {
			details = append(details, f.String())
		}
		s.audit("publish.refused", "/", map[string]string{
			"by": p.Name, "gate": refused.Check.Name,
			"how": strconv.Itoa(len(refused.Findings)),
		})
		return waived, &publishRefusal{gate: refused.Check.Name, page: "message.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Not published", "Principal": p,
			"Heading": refused.Check.Refusal(len(refused.Findings)),
			"Details": details,
		}}
	}

	reports, a11yErr := s.checkAll(draft)
	if a11yErr != nil {
		// Refused, not waived. An override is for a judgement call about a
		// finding somebody has read; there is no finding here, because the
		// check did not run.
		return waived, &publishRefusal{page: "message.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Not published", "Principal": p,
			"Heading": "The accessibility check could not run",
			"Body": "Publishing would claim a check that did not happen: " +
				a11yErr.Error(),
		}}
	}
	blocking := a11y.BlockingCount(reports)
	_ = advisory

	// Provenance is gated here for the same reason accessibility is: a control
	// present on the command line and absent from the interface is a control
	// with a hole in whichever one people actually use — and the interface is
	// the one an editor uses, which is exactly the person likely to be
	// publishing what an assistant wrote.
	var provErr error
	unmarked, provErr = s.unmarkedPages(draft)
	if provErr != nil {
		// Refused, not waived, and for the same reason the accessibility error
		// above is: the reason box is for a judgement call about something
		// somebody has read, and there is nothing here to read.
		return waived, &publishRefusal{page: "message.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Not published", "Principal": p,
			"Heading": "The provenance check could not run",
			"Body": "Publishing would claim a check that did not happen: " +
				provErr.Error(),
		}}
	}
	// The menus, read here with the other two checks that can fail to run,
	// and before anything a reason clears: a reason typed for an unmarked page
	// was otherwise asked for and then refused over menus nobody could read.
	// Unreadable menus were no broken links, so a publish went ahead with
	// every menu entry unchecked.
	//
	// `quilzo serve` reaches this less often than a test does: its content
	// gates above carry the command line's navigation check, which reads the
	// same file and refuses first. This is the refusal for a server whose
	// content gates leave the menus out, and the one Review agrees with.
	broken, linksErr := s.brokenLinks(site.PagesOf(s.Store, draft))
	if linksErr != nil {
		// Refused, not waived, as the two above are.
		return waived, &publishRefusal{page: "message.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Not published", "Principal": p,
			"Heading": "The navigation check could not run",
			"Body": "Publishing would claim a check that did not happen: " +
				linksErr.Error(),
		}}
	}
	// What the one reason field waives, collected as each gate is reached.
	//
	// review.html shows a single free-text box, and typing anything in it
	// clears four independent gates at once: unmarked AI content, blocking
	// accessibility failures, pages that expired before publication, and menu
	// links that resolve to nothing. Somebody overriding a broken link also
	// waives the Article 50 marking gate, in the same click, without being
	// told. Splitting them is a change to the screen; recording which ones
	// were actually in force is not, and it is the part an auditor needs.
	if len(unmarked) > 0 {
		waived = append(waived, "unmarked-ai")
	}
	if len(unmarked) > 0 && reason == "" {
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Nav":   "review",
			"Title": "Review", "Principal": p, "Reports": reports,
			"Blocking": blocking, "CanPublish": true,
			"Error": fmt.Sprintf(
				"%d page%s without provenance. EU AI Act Article 50 requires "+
					"AI-generated content to carry a machine-readable mark, and "+
					"unrecorded is not the same as human-written.",
				len(unmarked), plural(len(unmarked))),
		}}
	}

	// The rest of what the reason box clears, found before any refusal
	// below so that each one drawn on Review shows it with the box (the
	// defer above). Each is still refused in its own place.
	//
	// Only a page this publish puts up or changes counts as expired: a live
	// page that reached its date as scheduled asked for a reason on every
	// publish after it. Unreadable is no pages, as PagesOf answers, for the
	// content gates above have already refused a draft they cannot read. The
	// broken menu links were found above, with the menus' own refusal.
	stale, _ = site.ExpiredOnPublishByPage(s.Store, draft, time.Now())

	// Dual authorisation, and this one has no override.
	//
	// The other gates accept a written reason because an accessibility failure
	// somebody takes responsibility for is a judgement call. "Publish without
	// the approvals the policy requires" is the thing the policy exists to
	// prevent, so accepting a reason here would be offering a button that
	// switches the control off.
	if blocked := s.blockedByApproval(p, draft); blocked != "" {
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Nav": "review", "Title": "Review", "Principal": p,
			"Reports": reports, "Blocking": blocking, "CanPublish": true,
			"Approval": s.approvalFor(p, draft),
			"Error":    blocked,
		}}
	}

	// A page that expired before it was published.
	//
	// Almost always a date typed with the wrong year, or a draft that sat for
	// a month. Publishing it writes content that is invisible from the instant
	// it goes live, which looks exactly like a broken publish and is very hard
	// to diagnose from outside.
	if len(stale) > 0 {
		waived = append(waived, "expired-pages")
	}
	if len(stale) > 0 && reason == "" {
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Nav": "review", "Title": "Review", "Principal": p,
			"Reports": reports, "Blocking": blocking, "CanPublish": true,
			"Error": fmt.Sprintf(
				"%d page%s already past the date it stops being public. "+
					"Publishing would put up content nobody can see.",
				len(stale), plural(len(stale))),
		}}
	}

	// Every page satisfies its type, checked over the whole draft.
	//
	// This is the check that used to run on every save and never here, which is
	// exactly backwards. Saving is per-page because a page can be made invalid
	// without being written to, and one such page blocking every author is a
	// worse failure than the one being prevented. Publishing is the whole set,
	// because that is the moment the site becomes something readers see, and
	// "only the pages you touched" is the exception somebody routes around by
	// touching something else.
	//
	// No override. The other gates here take a written reason because an
	// accessibility finding can be a judgement call; content that violates the
	// shape it was declared to have is not a judgement call, and the type is
	// the thing whoever set it up asked to be true.
	// References, with the type gate and for the same reason: publishing is the
	// whole set, and whether a reference resolves is a question only the whole
	// set can answer. The same rule the CLI applies, so the two interfaces
	// cannot disagree about what publishes.
	if s.CheckReferences != nil {
		if failures := s.CheckReferences(site.PagesOf(s.Store, draft)); len(failures) > 0 {
			return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
				"Nav": "review", "Title": "Review", "Principal": p,
				"Reports": reports, "Blocking": blocking, "CanPublish": true,
				"TypeFailures": failures,
				"Error": fmt.Sprintf(
					"%d page%s in this draft reference a page that is not being "+
						"published. Publish the page it names, or change the "+
						"reference — a link pointing at nothing is a broken link "+
						"every reader finds before anybody here does.",
					len(failures), plural(len(failures))),
			}}
		}
	}

	if s.CheckTypes != nil {
		if failures := s.CheckTypes(site.PagesOf(s.Store, draft)); len(failures) > 0 {
			names := make([]string, 0, len(failures))
			for _, f := range failures {
				names = append(names, f.Page)
			}
			return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
				"Nav": "review", "Title": "Review", "Principal": p,
				"Reports": reports, "Blocking": blocking, "CanPublish": true,
				"TypeFailures": failures,
				"Error": fmt.Sprintf(
					"%d page%s in this draft do not satisfy the type they were "+
						"given: %s. A page can end up here without being edited — "+
						"giving an existing page a type it does not match is "+
						"enough — so this is checked on the way out.",
					len(failures), plural(len(failures)), strings.Join(names, ", ")),
			}}
		}
	}

	// Navigation integrity, gated rather than warned about.
	//
	// A menu entry pointing at a page that is not going live works for the
	// person who wrote it and 404s for every reader — which is the version of
	// the dangling-link bug that actually ships. Drupal has an open issue and
	// five contributed modules for this; here it is the same kind of refusal
	// as an inaccessible page, with the same override. The entries were read
	// above, where menus that could not be read were refused.
	if len(broken) > 0 {
		waived = append(waived, "broken-links")
	}
	if len(broken) > 0 && reason == "" {
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Nav": "review", "Title": "Review", "Principal": p,
			"Reports": reports, "Blocking": blocking, "CanPublish": true,
			"Error": countOf(len(broken), "navigation entry points", "navigation entries point") +
				" at pages that are not being published. They work for you and 404 for every reader.",
		}}
	}

	// The same gate as the CLI, for the same reason. An override that is
	// available in the interface but not on the command line, or the reverse, is
	// a control with a hole in whichever one people actually use.
	if blocking > 0 {
		waived = append(waived, "accessibility")
	}
	if blocking > 0 && reason == "" {
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Nav":   "review",
			"Title": "Review", "Principal": p, "Reports": reports,
			"Blocking":   blocking,
			"CanPublish": true,
			"Error": fmt.Sprintf(
				"Not published. %s: mend what is listed under Accessibility, or "+
					"say why it goes live anyway, which is recorded.",
				countOf(blocking, "thing on the pages shuts somebody out", "things on the pages shut somebody out")),
		}}
	}

	// Publishing with nothing to publish is a thing somebody did, not a thing
	// that went wrong, so it is answered on the screen they pressed the button
	// on rather than as a server error. Every other refusal in this handler
	// already does that; this one was reaching the store first and reporting
	// whatever came back.
	if draft == "" {
		return waived, &publishRefusal{page: "review.html", data: map[string]any{"Status": http.StatusUnprocessableEntity,
			"Nav":   "review",
			"Title": "Review", "Principal": p, "Reports": reports,
			"Blocking": blocking, "CanPublish": true,
			"Error": "There is no draft to publish. Save a page first, and it " +
				"becomes the draft that publishing makes live.",
		}}
	}

	return waived, nil
}

// designDigest is the design as it stands, taken before a publish's checks
// run so that what the publish records is what they judged.
func (s *Server) designDigest() string {
	if s.DesignSet == nil || s.DesignSet.Digest == nil {
		return ""
	}
	return s.DesignSet.Digest()
}

// publishDesign records the design the checks rendered through as the one a
// publish passed, a change to it alone included, as the command line does,
// just before the pages move: the public site takes the two together.
// checked is designDigest from before the checks, and a design that has
// moved since is refused.
func (s *Server) publishDesign(checked string) (bool, func(), error) {
	if s.DesignSet == nil || s.DesignSet.Published == nil {
		return false, func() {}, nil
	}
	return s.DesignSet.Published(checked)
}

// recordPublishedDesign is recordPublished for a publish that may have
// changed the design, which the record says.
func (s *Server) recordPublishedDesign(p principal, pub site.Publication, waived []string, reason string, design bool) {
	detail := map[string]string{
		"by":      p.Name,
		"commit":  shortHash(pub.Published),
		"changes": fmt.Sprintf("%d", len(pub.Changes)),
		"waived":  strings.Join(waived, ","),
		"reason":  reason,
	}
	if design {
		detail["design"] = "changed"
	}
	s.audit("publish", "/", detail)
	s.tell("published", pub)
}

func (s *Server) handleAccess(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}

	type row struct {
		Principal string
		Actions   []struct {
			Name, Label string
			Allowed     bool
			Reason      string
		}
	}
	var rows []row
	for _, who := range s.PolicyNow().Principals() {
		rr := row{Principal: who}
		for _, a := range auth.Actions() {
			d := s.PolicyNow().Evaluate(who, a, "/")
			rr.Actions = append(rr.Actions, struct {
				Name, Label string
				Allowed     bool
				Reason      string
			}{string(a), actionLabel(a), d.Allowed, d.Reason})
		}
		rows = append(rows, rr)
	}

	s.render(w, r, "access.html", map[string]any{
		"Nav":   "access",
		"Title": "Access", "Principal": p,
		"Rows": rows, "Bindings": s.PolicyNow().Bindings,
	})
}

// actionLabel is a permission as people say it: the matrix's headings
// were the names the policy file uses, edit-draft and use-models.
func actionLabel(a auth.Action) string {
	words := map[auth.Action]string{
		auth.ActView: "View", auth.ActEditDraft: "Edit drafts", auth.ActPublish: "Publish",
		auth.ActRollback: "Roll back", auth.ActGrant: "Grant access", auth.ActToken: "Manage tokens",
		auth.ActRunAgents: "Run agents", auth.ActApprove: "Approve", auth.ActManageAgents: "Manage agents",
		auth.ActUseModels: "Use models", auth.ActInstall: "Install features",
	}
	if w, ok := words[a]; ok {
		return w
	}
	return string(a)
}

// unmarkedPages lists pages with no usable provenance at a commit.
// unmarkedPages is the pages in a commit that declare no provenance.
//
// The error matters as much as the list. Every failure here — an unreadable
// provenance index, a draft that will not read — came back as an empty slice,
// which reads as "nothing is unmarked", and the publish handler then reported
// a clean provenance check, recorded an affirmative audit entry, and put the
// content up. Corrupting the index was the way to publish unmarked AI content
// through the browser. The command line and the agent interface both refuse on
// a gate error and both say why.
func (s *Server) unmarkedPages(commitID string) ([]string, error) {
	if commitID == "" {
		return nil, nil
	}
	if s.LoadProvenance == nil {
		// Unwired, which is a build without provenance rather than a store
		// with none. Reported so the caller can say which.
		return nil, errNoProvenance
	}
	idx, err := s.LoadProvenance()
	if err != nil {
		return nil, err
	}
	// site.PageIDsAt and not the raw tree.
	//
	// The tree holds more than pages. A store with records in it carries a
	// "data" entry, and walking the tree treated that entry as a page called
	// "data" — so this screen told an editor "1 page(s) have no usable
	// provenance: data", named something they cannot open, cannot mark, and
	// did not write. The only way past it was to type a reason into the
	// override box, which then recorded a waiver for a page that does not
	// exist.
	//
	// The agent interface had the same bug and was fixed the same way.
	// site.PageIDsAt is the single answer to "what did this page say", and
	// asking it is what keeps three screens from each having their own idea of
	// what a page is.
	tree, err := site.PageIDsAt(s.Store, commitID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, st := range provenance.Unmarked(provenance.Check(idx, tree)) {
		out = append(out, st.Page)
	}
	sort.Strings(out)
	return out, nil
}

// errNoProvenance is a build with nowhere to read provenance from.
var errNoProvenance = errors.New(
	"this build has no provenance index, so whether the content carries a " +
		"machine-readable mark is unknown rather than satisfied")

func (s *Server) handleProvenance(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.LoadProvenance == nil {
		http.Error(w, "provenance is not configured", http.StatusServiceUnavailable)
		return
	}

	idx, err := s.LoadProvenance()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// An empty store has no draft ref, and asking the store for commit "" gets
	// back "not an object id", which is a true statement about the lookup and
	// tells somebody who has just run init that their new installation is
	// broken. Nothing to describe is not a failure; it renders as no rows.
	//
	// Pages only, through site.PageIDsAt, for the reason the publish gate
	// above gives: the raw tree carries a "data" entry once a record is
	// written, and this screen listed it as an unrecorded page nobody wrote,
	// one more than the Pages screen counts.
	var tree map[string]string
	if draft := s.Store.GetRef(site.RefDraft); draft != "" {
		t, err := site.PageIDsAt(s.Store, draft)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tree = t
	}

	// Where each page stands under the EU AI Act's Article 50(4): shows its
	// disclosure, reviewed by a person, or neither, as the gate publishing
	// runs would find it. Nothing when this build cannot read the layouts.
	article50 := map[string]provenance.Standing{}
	aiAct, aiActUnread := false, ""
	if s.Article50 != nil && tree != nil {
		on, standings, aerr := s.Article50(s.Store.GetRef(site.RefDraft))
		if aerr != nil {
			aiActUnread = aerr.Error()
		}
		aiAct = on
		for _, st := range standings {
			article50[st.Page] = st
		}
	}
	type row struct {
		Page, State, SourceType, Model, Disclosure string
		NeedsMark                                  bool
		// The Article 50(4) half: whether the page shows readers its
		// disclosure, who reviewed it and when, and why the gate would
		// refuse it if it would.
		Article50              bool
		Disclosed, Reviewed    bool
		ReviewedBy, ReviewedOn string
		Refused                string
	}
	type reviewable struct {
		N                                     int
		Page, Hash, Short, Challenge, Approve string
	}
	var rows []row
	var canReview []reviewable
	for _, st := range provenance.Check(idx, tree) {
		rr := row{Page: st.Page, Disclosure: st.Disclosure, NeedsMark: st.NeedsMark}
		switch {
		case !st.Have:
			rr.State = "unrecorded"
		case st.Stale:
			rr.State = "stale"
		default:
			rr.State = "recorded"
			rr.SourceType = string(st.Record.SourceType)
			rr.Model = st.Record.Model
		}
		if a, ok := article50[st.Page]; ok && a.Generated {
			rr.Article50, rr.Disclosed, rr.Reviewed = true, a.Disclosed, a.Reviewed
			if a.Record.ReviewedBy != "" {
				rr.ReviewedBy = a.Record.ReviewedBy
				if a.Record.ReviewedAt != 0 {
					rr.ReviewedOn = time.Unix(a.Record.ReviewedAt, 0).UTC().Format("2 January 2006")
				}
			}
			if !a.Publishes {
				rr.Refused = a.Why
			}
			// The button, for a page whose record is bound to the draft,
			// that nobody has reviewed as it is, and somebody who may
			// publish it, with a passkey to say so. Reviewing it again is
			// the console's: quilzo provenance review.
			if !a.Stale && !a.Reviewed && s.Passkeys != nil && !p.Limits.ReadOnly && s.mayUse(p, auth.ActPublish, pageResource(st.Page)) {
				ch, ap := reviewURLs(st.Page)
				canReview = append(canReview, reviewable{N: len(canReview), Page: st.Page, Hash: a.Hash,
					Short: shortHash(a.Hash), Challenge: ch, Approve: ap})
			}
		}
		rows = append(rows, rr)
	}
	var ceremony map[string]any
	n := ""
	if len(canReview) > 0 {
		n, _ = nonce()
		ceremony = map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}
		s.passkeyPolicy(w, n)
	}

	s.render(w, r, "provenance.html", map[string]any{
		"Nav":   "provenance",
		"Title": "Provenance", "Principal": p, "Rows": rows,
		"AIAct": aiAct, "AIActUnread": aiActUnread, "Article50": s.Article50 != nil,
		"Reviewable": canReview, "Ceremony": ceremony, "Nonce": n,
		"Message": r.URL.Query().Get("m"),
		// The IPTC source types in the words the form offers them in. The
		// code itself is kept in a tooltip, for whoever checks the mark.
		"SourceWords": map[string]string{
			"humanEdits":                           "A person wrote it",
			"trainedAlgorithmicMedia":              "Generated by a model",
			"compositeWithTrainedAlgorithmicMedia": "Part model, part person",
			"algorithmicMedia":                     "Written by software",
		},
		"Saved":   r.URL.Query().Get("saved"),
		"CanEdit": s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
	})
}

func (s *Server) handleProvenanceSet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	page := r.FormValue("page")
	if !s.can(w, r, p, auth.ActEditDraft, "/"+page) {
		return
	}

	// No draft means no page to mark, which is the same answer as a page that
	// is not in the draft: not found. Reaching the store for commit "" would
	// answer it with a 500 instead.
	draft := s.Store.GetRef(site.RefDraft)
	if draft == "" {
		http.NotFound(w, r)
		return
	}
	// A page, not whatever else the tree holds: "data" is records, and a
	// record of who wrote it would be a record about no page.
	tree, err := site.PageIDsAt(s.Store, draft)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hash, exists := tree[page]
	if !exists {
		http.NotFound(w, r)
		return
	}
	// The mark goes with the words. Where these are the words visitors read
	// now, their page says it at once, so it takes the right to publish.
	if live, err := site.PageIDsAt(s.Store, s.Store.GetRef(site.RefLive)); err == nil && live[page] == hash &&
		!s.can(w, r, p, auth.ActPublish, "/"+page) {
		return
	}

	rec := provenance.Record{
		ContentHash: hash,
		SourceType:  provenance.SourceType(r.FormValue("source")),
		Model:       strings.TrimSpace(r.FormValue("model")),
		// The person signed in is accountable. Article 50 binds a provider or
		// deployer, and a form field inviting someone to type a different name
		// would be an invitation to write down the wrong one.
		Author:     p.Name,
		ReviewedBy: strings.TrimSpace(r.FormValue("reviewed_by")),
	}
	if s.ChangeProvenance == nil {
		http.Error(w, "this build cannot record provenance", http.StatusServiceUnavailable)
		return
	}
	if err := rec.Check(); err != nil {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Not recorded", "Principal": p,
			"Heading": "That provenance could not be recorded", "Body": err.Error(),
		})
		return
	}
	if err := s.ChangeProvenance(func(idx *provenance.Index) error { return idx.Set(page, rec) }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// `quilzo provenance set` records this and the interface did not, which is
	// the wrong way round: this is the record that later satisfies the Article
	// 50 gate, so it is the one whose authorship somebody asking questions
	// most needs. Marking a page humanEdits to clear a publish gate left
	// nothing saying who asserted it.
	s.audit("provenance.set", pageResource(page), map[string]string{
		"by": p.Name, "source": string(rec.SourceType), "model": rec.Model,
	})
	http.Redirect(w, r, "/provenance?saved="+page, http.StatusSeeOther)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	live := s.Store.GetRef(site.RefLive)
	head := s.Store.GetRef(site.RefDraft)
	if head == "" {
		head = live
	}

	if s.Desk != nil {
		s.deskHistory(w, r, p, live)
		return
	}

	type entry struct {
		ID, Short, Message, Author string
		Live, WasLive              bool
	}
	var entries []entry
	hist, err := s.Store.History(head, 30)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	pubs, _ := site.Publications(s.Store)
	was := map[string]bool{}
	for _, c := range pubs {
		was[c] = true
	}
	for _, h := range hist {
		// What was changed is said in the page's own words to whoever may read
		// every page it was to.
		says := h.Commit.Message
		if called, on := site.Did(h.Commit); called != "" && !slices.ContainsFunc(on, func(page string) bool { return !s.allows(p, auth.ActView, pageResource(page)) }) {
			says = strings.Replace(says, plainMessage(says), called+" on "+strings.Join(on, ", "), 1)
		}
		entries = append(entries, entry{
			ID: h.ID, Short: h.ID[:12], Message: says,
			Author: h.Commit.Author, Live: h.ID == live, WasLive: was[h.ID],
		})
	}
	s.render(w, r, "history.html", map[string]any{
		"Nav":   "history",
		"Title": "History", "Principal": p, "Entries": entries,
		"CanRollback": s.PolicyNow().Evaluate(p.Name, auth.ActRollback, "/").Allowed,
	})
}

// tell sends a change to the live site to the webhooks, with the pages it
// touched. Never blocking and never failing the request: a receiver being
// down is not a reason the site cannot change.
func (s *Server) tell(event string, pub site.Publication) {
	if s.Told == nil {
		return
	}
	pages := make([]string, 0, len(pub.Changes))
	for _, c := range pub.Changes {
		pages = append(pages, c.Path)
	}
	go s.Told(event, pub.Published, pages)
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActRollback, "/") {
		return
	}
	if id := s.wholeAsked(r); id != "" {
		s.goBackWhole(w, r, p, id)
		return
	}
	target := r.FormValue("commit")
	if s.Desk != nil {
		s.goBackPages(w, r, p, target)
		return
	}
	if target == "" {
		http.Error(w, "no commit given", http.StatusBadRequest)
		return
	}
	// Only back to a version that was live. Any other commit is a draft
	// nobody published, and putting it live from here would skip every check
	// and approval publishing makes.
	if !site.WasLive(s.Store, target) {
		s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target),
			"outcome": "denied", "reason": "never live"})
		w.WriteHeader(http.StatusConflict)
		s.render(w, r, "message.html", map[string]any{
			"Title": "Not rolled back", "Principal": p, "Heading": "That version was never live",
			"Body": "Going back only returns to a version the public has already seen. " +
				"This one was saved and never published, so it goes through Review, where it is checked.",
		})
		return
	}
	pub, err := site.Publish(s.Store, target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// `quilzo rollback` records this. Moving what the public sees, from the
	// interface most people use, recorded nothing at all.
	s.audit("rollback", "/", map[string]string{
		"by": p.Name, "commit": shortHash(target),
		"changes": strconv.Itoa(len(pub.Changes)),
	})
	s.tell("rolled-back", pub)
	s.thenOnline(p)
	s.render(w, r, "message.html", map[string]any{
		"Title": "Rolled back", "Principal": p, "Heading": "Rolled back",
		"Body": fmt.Sprintf("live is now %s. %d page%s changed. The version you "+
			"moved away from is still stored, so this is reversible too.",
			target[:12], len(pub.Changes), plural(len(pub.Changes))),
	})
}

// handlePreview serves the real page to the real browser.
//
// ATAG A.3.7.1 asks that a preview either render in an in-market user agent or
// meet UAAG Level A itself. Serving the actual HTML satisfies the first and is
// also simply more honest: a preview panel that approximates the page is a
// second renderer that can disagree with the one readers get.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/preview/")
	if !s.can(w, r, p, auth.ActView, "/"+name) {
		return
	}
	// Read by its commit, so what is drawn and what is said to be drawn are
	// one version though somebody saves in between.
	base := s.Store.GetRef(site.RefDraft)
	pages := map[string]any{}
	if base != "" {
		var err error
		if pages, err = site.PagesAt(s.Store, base); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	// The editor's unsaved form, posted into the preview beside it: the
	// page as saving it would write it, rendered as a reader would get it,
	// and nothing saved. Whoever may edit the page may see it so.
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if !s.can(w, r, p, auth.ActEditDraft, "/"+name) {
			return
		}
		pages[name] = s.pageFromForm(pages, name, r.PostForm)
	}
	body, exists := pages[name]
	var record map[string]any
	if !exists {
		// A detail address, /product/copper-pen, which is what a page's own
		// links point at. Looked up through the listing the page declares,
		// by the same code the public site uses, so the preview shows a
		// record exactly when a reader would see it and with exactly the
		// fields a reader would get.
		row, status, derr := s.previewRecord(pages, name)
		if status != 0 {
			if status == http.StatusNotFound {
				http.NotFound(w, r)
				return
			}
			http.Error(w, derr.Error(), status)
			return
		}
		name, _, _ = strings.Cut(name, "/")
		body, record = pages[name], row
	}
	// Resolved against the draft, because this is a preview: showing published
	// data on a preview of an unpublished page would be a preview of something
	// that does not exist. Menu targets are checked against the draft too, so
	// an entry pointing at a page that is written and not yet published shows
	// here and not to readers — which is what a preview is for.
	asked := r.URL.Query()
	from := s.sources(s.Store.GetRef(site.RefDraft), pages)
	// Whoever makes the page sees where the card's facts come, before they
	// stand on it.
	from.BusinessWaits = s.Desk != nil && (asked.Get("touch") == "1" || asked.Get("waits") == "1")
	if from.BusinessWaits {
		from.Examples = s.goodsExamples()
	}
	ctx, cerr := from.For(name, body, firstOf(asked))
	if cerr != nil {
		http.Error(w, cerr.Error(), http.StatusUnprocessableEntity)
		return
	}
	touch := r.URL.Query().Get("touch") == "1" && r.Method == http.MethodGet && record == nil
	if touch && s.Desk != nil {
		record = s.firstOfEach(name, body)
	}
	if record != nil {
		s.sources(s.Store.GetRef(site.RefDraft), pages).WithRecord(ctx, record)
	}
	_, layout, lerr := s.layouts().For(body)
	if lerr != nil {
		http.Error(w, lerr.Error(), http.StatusUnprocessableEntity)
		return
	}
	// ?points=1 is the assistant's preview, which has to know the section
	// that drew what somebody points at.
	// ?touch=1 is the page to be changed by touching it, which has to know
	// where every word on it came from as well (change.go).
	var mark tmpl.Marker
	if touch || r.URL.Query().Get("points") == "1" {
		mark = markSections
	}
	var (
		out string
		err error
	)
	if touch {
		out, err = tmpl.RenderTraced(layout, ctx, mark)
	} else {
		out, err = tmpl.RenderMarked(layout, ctx, mark)
	}
	if err != nil {
		http.Error(w, "template: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// In the page's own language and direction, as the site serves it. The
	// site sets them on the page it has rendered, whatever the layout says,
	// and the preview did not: the Arabic page was previewed as English,
	// left to right, which is not the page a reader gets.
	if s.Languages != nil && s.Languages.Load != nil {
		if locales, lerr := s.Languages.Load(); lerr == nil {
			out = public.InLanguage(out, locales, name)
		}
	}
	// Not where the words are changed by touching them: what is touched is
	// what is stored.
	if !touch {
		out = public.InItsWords(out)
	}
	out = public.WithApp(out, body)

	// The ways back into what you are looking at. See previewbar.go: the page
	// itself is untouched and the panel is injected after rendering, so this
	// cannot change what the renderer produced — a preview that differed from
	// the page because of the preview's own furniture would be the second
	// renderer this screen exists to avoid.
	//
	// ?plain=1 turns it off, for looking at the page exactly as a reader gets
	// it. A toolbar with no way to take it off is a toolbar in every
	// screenshot.
	if q := r.URL.Query(); q.Get("plain") == "1" || q.Get("picture") == "1" {
		// As a reader gets it.
	} else if s.Desk != nil {
		out = injectBar(out, deskBar(name))
	} else {
		var t schema.Type
		typed := false
		if s.TypeFor != nil {
			t, typed = s.TypeFor(name)
		}
		// The panel links the sections screens, and opening a preview asks
		// only to view the page. So it is told whether those links would
		// open, asked the two questions both of those handlers ask: may
		// this person edit anywhere, and may they edit this page. A reader
		// was linked to two screens that answered 403.
		mayEdit := s.allowsAnywhere(p, auth.ActEditDraft) &&
			s.allows(p, auth.ActEditDraft, "/"+name)
		out = injectBar(out, previewBar(name, body, t, typed, mayEdit))
	}
	if touch {
		st := s.changeStateOf(p, name, base, pages)
		s.sinceDrawn(&st, r.URL.Query().Get("then"), pages, r.URL.Query()["at"])
		out = insertAfterTag(out, "<head", changeMeta(st))
	}

	if s.Desk != nil && r.URL.Query().Get("picture") == "1" {
		out = asPicture(out, r)
	}

	// The one document this origin may frame, and only this origin: the
	// editor shows it beside the form. Everything else stays unframeable.
	framed(w)
	_, _ = w.Write([]byte(out))
}

// pageFromForm is a page as the editor's form says it: the draft's page,
// with what the form changes. The save and the live preview build it the
// same way, so the preview shows what saving would write.
func (s *Server) pageFromForm(pages map[string]any, name string, form url.Values) map[string]any {
	body := map[string]any{}
	if existing, ok := pages[name].(map[string]any); ok {
		for k, v := range existing {
			body[k] = v
		}
	}
	// A form submits strings and nothing else. A number field arrives as "4"
	// and a checkbox arrives as "true" or not at all, so the type is what says
	// which of those is a number, a boolean or a list. Without this step every
	// typed page would fail its own validation on the first save from the
	// browser, and the fix people would reach for is turning validation off.
	var typ schema.Type
	typed := false
	if s.TypeFor != nil {
		typ, typed = s.TypeFor(name)
	}
	if typed {
		coerceForm(typ, form, body)
	} else {
		for key, values := range form {
			if strings.HasPrefix(key, "__") || len(values) == 0 {
				continue
			}
			body[key] = keepType(body[key], formText(values[0]))
		}
	}
	// What it tells search engines, from the editor's own fieldset: an
	// unticked box and an empty address take them off.
	if _, asked := form["__seo"]; asked {
		if form.Get("__noindex") != "" {
			body[seo.NoIndexField] = true
		} else {
			delete(body, seo.NoIndexField)
		}
		// Offered on a page with no type only: a typed page says it, if at
		// all, through a field its type declares.
		if _, offered := form["__canonical"]; offered {
			if c := strings.TrimSpace(form.Get("__canonical")); c != "" {
				body[seo.CanonicalField] = c
			} else {
				delete(body, seo.CanonicalField)
			}
		}
	}
	// The page's form, from the editor's list: none takes it off.
	if _, asked := form["__form"]; asked {
		if f := strings.TrimSpace(form.Get("__form")); f == "" {
			delete(body, "form")
		} else {
			body["form"] = f
		}
	}
	return body
}

// formText is a submitted value with the line endings a page stores.
//
// A browser submits a textarea with CRLF line endings, as the HTML spec says
// it must. Stored as sent, every multi-line field of a page saved from the
// editor changed bytes though nobody had touched it: a title-only edit
// counted as a body change, history and approvals recorded one, and a
// colleague's --merge of a real body edit was refused as "you both changed
// this field". The CLI, the API and MCP all store \n, so the browser does too.
//
// A word processor ends its lines with marks of its own, and leaves others that
// nobody sees and that no feed and no file for another program can hold. And
// words that are only such marks are none: a page whose title was one space had
// a line in every list with nothing to press.
func formText(s string) string {
	s = lineEnds.Replace(s)
	said := false
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		said = said || !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r)
		return r
	}, s)
	if !said {
		return ""
	}
	return s
}

// lineEnds are the ways a line ends, as a page has it.
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// keepType is a value submitted for a field no type describes, in the type
// the value it replaces had: every field of a page with no type, and the
// fields of a typed page that its type does not declare.
//
// Such a page may carry numbers and booleans, written by `quilzo add`, the
// content API or an import, and the editor offers them as text boxes. Saving
// stored the strings the boxes submitted, so an edit of the title turned
// featured false into "false", which a layout reads as true: a page
// explicitly not featured was shown as featured. A value that still reads as
// what it was is stored as that; anything else is stored as typed, because
// somebody who wrote words over a number meant the words.
//
// A list or an object is shown as its JSON (undeclaredText), and is what it
// was while its box still says so.
func keepType(old any, raw string) any {
	switch old.(type) {
	case string:
	case float64:
		n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		// NaN and the infinities parse but have no JSON form, and a page
		// holding one could not be saved at all.
		if err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n
		}
	case bool:
		switch strings.TrimSpace(raw) {
		case "true":
			return true
		case "false":
			return false
		}
	default:
		if b, err := json.Marshal(old); err == nil && strings.TrimSpace(raw) == string(b) {
			return old
		}
	}
	return raw
}

// previewRecord resolves a detail address in the draft.
//
// A zero status means found. 404 covers both "no such record" and "a record
// the listing excludes", as it does on the public site, and a detail route
// that cannot work is a 422 that says why.
func (s *Server) previewRecord(pages map[string]any, path string) (
	map[string]any, int, error) {

	base, key, ok := strings.Cut(path, "/")
	if !ok || base == "" || key == "" || strings.Contains(key, "/") {
		return nil, http.StatusNotFound, nil
	}
	d, declared := render.DetailOf(pages[base])
	if !declared {
		return nil, http.StatusNotFound, nil
	}
	if !d.Declared() {
		return nil, http.StatusUnprocessableEntity, fmt.Errorf(
			"%s declares a detail route without both a listing and a key "+
				"field, so it cannot answer for any record", base)
	}
	row, err := s.resolverAt(s.Store.GetRef(site.RefDraft)).
		Record(d.Listing, d.Key, key, nil)
	switch {
	case errors.Is(err, listing.ErrNoRecord):
		return nil, http.StatusNotFound, nil
	case err != nil:
		return nil, http.StatusUnprocessableEntity, err
	}
	return map[string]any(row), 0, nil
}

// firstOfEach is the first thing of the list a page stands for, which one
// person is shown the page with: without one it is a page with nothing on it.
func (s *Server) firstOfEach(name string, body any) map[string]any {
	d, each := render.DetailOf(body)
	if !each || !d.Declared() {
		return nil
	}
	_, rows, err := render.RecordRows(s.resolverAt(s.Store.GetRef(site.RefDraft)), name, d)
	if err != nil || len(rows) == 0 {
		return nil
	}
	return rows[0]
}

// followPreviewLink sends a link clicked inside a preview to the preview of
// where it points.
//
// A previewed page links /about and /product/copper-pen, because that is what
// its readers follow. Inside the admin those addresses answered 404, so every
// link in every preview was a dead end — the preview showed a site nobody
// could move around. An address whose first segment names a page in the
// draft goes to that page's preview, with its query string; anything else is
// still a 404.
//
// Signed in first, and only for pages this person may read through this
// session, so the redirect cannot be used to learn which page names exist. It
// asked the policy alone, so a credential issued `--on /blog` was redirected
// for about and refused for a name that is not there, which is the answer the
// 404 was for.
func (s *Server) followPreviewLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	base, _, _ := strings.Cut(path, "/")
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil || base == "" {
		http.NotFound(w, r)
		return
	}
	if _, exists := pages[base]; !exists || !s.allows(p, auth.ActView, pageResource(base)) {
		http.NotFound(w, r)
		return
	}
	to := "/preview/" + (&url.URL{Path: path}).EscapedPath()
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.Query().Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// previewCSS serves the editing panel's stylesheet.
//
// A route rather than an inline <style> because this response's policy is
// `style-src 'self'`, which refuses an inline one silently — see previewbar.go.
// Authenticated like every other thing here, for the reason siteCSS gives.
func (s *Server) previewCSS(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	// Immutable for the process: it is a constant in the binary, so a build
	// changes it and nothing else does.
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write([]byte(PreviewBarCSS))
}

// siteCSS serves the site's stylesheet so a preview looks like the page.
//
// Authenticated like everything else here. A stylesheet is not secret, but it
// is the operator's design and this origin is the administration interface;
// there is no reason for it to answer anonymously when the public server
// already serves the same bytes to readers.
func (s *Server) siteCSS(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	css, err := s.stylesheetFor(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if css == "" {
		// 404 rather than empty, because an empty stylesheet is indisting-
		// uishable from one that loaded and had no rules — and somebody
		// debugging an unstyled preview would then be looking at the wrong
		// thing.
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, css)
	if s.Desk != nil && r.URL.Query().Get("little") == "1" {
		_, _ = io.WriteString(w, littleCSS)
	}
}

// artFile is one of the pictures that come with the program, in the draft's
// colours, for a preview of a page that shows one.
func (s *Server) artFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	art.Serve(w, r, s.ArtColours, "private, no-cache")
}

// appCSS is the stylesheet a page with an app's data links, for its preview.
func (s *Server) appCSS(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, public.AppStylesheet())
}

// firstOf flattens a query string to one value per name.
//
// A repeated parameter is somebody probing, or a link built wrong. Taking the
// first is what every framework does; the point of doing it explicitly is that
// a listing parameter then has exactly one value and cannot be given two that
// disagree.
func firstOf(v url.Values) map[string]string {
	out := make(map[string]string, len(v))
	for k, vals := range v {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out
}

// agoAt is a moment as how long before now, in agoText's words: "just
// now", "1 minute ago", "3 days ago"; zero is never.
func agoAt(unix int64, now time.Time) string {
	if unix == 0 {
		return "never"
	}
	return agoText(now.Sub(time.Unix(unix, 0)))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// initialOf is what the account button shows: the first letter of a name,
// in capitals.
func initialOf(name string) string {
	for _, r := range name {
		return strings.ToUpper(string(r))
	}
	return "?"
}

// ranAgo is when a scan ran, as a person says it: "just now", "5 minutes ago".
// The report keeps the exact time; the screen does not need it.
func ranAgo(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return agoText(time.Since(t))
}

// landing is where somebody with no pages to read starts: their first
// screen, passing over the audit log and the security report, which are
// evidence to consult rather than where a day's work begins.
func landing(ds []destination) string {
	for _, d := range ds {
		if d.Key != "logs" && d.Key != "security" && d.Key != "today" && d.Path != "/" {
			return d.Path
		}
	}
	for _, d := range ds {
		if d.Path != "/" {
			return d.Path
		}
	}
	return ""
}

// shieldedOff refuses a request for a feature the shield has turned off,
// with when to try again; true means a response has been written.
func (s *Server) shieldedOff(w http.ResponseWriter, target string) bool {
	if s.Shield == nil {
		return false
	}
	until, on := s.Shield(target)
	if !on {
		return false
	}
	if secs := int(time.Until(until).Seconds()) + 1; secs > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "this is turned off for a while by the shield; an administrator can lift it on the Shield screen",
		http.StatusServiceUnavailable)
	return true
}

// shieldable is a handler that answers 503, with when to try again, while
// the shield has its feature off: a sender that retries (an identity
// provider, a webhook) delivers later instead of being lost.
func (s *Server) shieldable(target string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.shieldedOff(w, target) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// backdropFindings is what would be unreadable over a backdrop with this
// site's veil, or nothing when the theme is not in effect. A theme that cannot
// be read is refused by themeBlockers, so nothing here passes in its place.
func (s *Server) backdropFindings() []theme.Finding {
	if s.DesignSet == nil || s.DesignSet.Tokens == nil {
		return nil
	}
	if s.DesignSet.OwnStylesheet != nil && s.DesignSet.OwnStylesheet() {
		return nil
	}
	overrides, err := s.DesignSet.Tokens()
	if err != nil {
		return nil
	}
	th, _ := theme.New(overrides, s.siteFamilies())
	return th.CheckBackdrop()
}

// themeBlockers are the theme's blocking contrast failures, as reports: the
// same arithmetic the command line's publish gate runs, skipped only for a
// hand-written stylesheet this program cannot read.
func (s *Server) themeBlockers() []*a11y.Report {
	if s.DesignSet == nil || s.DesignSet.Tokens == nil {
		return nil
	}
	if s.DesignSet.OwnStylesheet != nil && s.DesignSet.OwnStylesheet() {
		return nil
	}
	overrides, err := s.DesignSet.Tokens()
	if err != nil {
		return []*a11y.Report{a11y.Blocker("theme", "theme-unreadable", "", "the theme could not be read, so its contrast could not be checked: "+err.Error())}
	}
	th, _ := theme.New(overrides, s.siteFamilies())
	var out []*a11y.Report
	for _, f := range th.Check() {
		if f.Blocking {
			out = append(out, a11y.Blocker("theme", "theme-contrast", f.Criterion, f.Detail))
		}
	}
	return out
}
