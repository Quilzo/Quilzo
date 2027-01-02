// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/api"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/controls"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/fedramp"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/logd"
	"github.com/quilzo/quilzo/internal/odp"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/travel"
	"github.com/quilzo/quilzo/internal/webauthn"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/agentwatch"
	"github.com/quilzo/quilzo/internal/aievidence"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/compliance"
	"github.com/quilzo/quilzo/internal/csp"
	"github.com/quilzo/quilzo/internal/ext"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/lessons"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/oidc"
	"github.com/quilzo/quilzo/internal/posture"
	"github.com/quilzo/quilzo/internal/profile"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/saml"
	"github.com/quilzo/quilzo/internal/schedule"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/shield"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/sitereport"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/taxonomy"
	"github.com/quilzo/quilzo/internal/upkeep"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
	"github.com/quilzo/quilzo/internal/webhook"
)

func cmdServe(root string, args []string) error {
	// A public instance is served by its own server, which has no admin;
	// and the admin is not served on a public instance's root
	// (outpostcmd.go).
	if servesPublic(args) {
		return servePublic(root, args)
	}
	if isPublicInstance(root) {
		return errPublicInstance(root, "has no admin")
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	openBrowser := fs.Bool("open", false,
		"open the interface in a browser once the server is listening")
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	tplDir := fs.String("templates", "templates", "where page.html lives")
	// Declared so the posture scan can tell interception from exposure. An
	// operator who terminates TLS at a proxy should not be told they serve
	// cleartext — a rule a correct deployment cannot satisfy is a rule people
	// learn to ignore.
	behindProxy := fs.Bool("behind-proxy", false,
		"a reverse proxy terminates TLS in front of this")
	publicAddr := fs.String("public-addr", "",
		"where the public site is served, for the posture scan")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	return serveAdmin(root, adminRun{addr: *addr, templates: *tplDir, publicAddr: *publicAddr,
		behindProxy: *behindProxy, open: *openBrowser})
}

// adminRun is how the admin is served.
type adminRun struct {
	addr, templates string
	// publicAddr is where the public site is, and behindProxy that a proxy
	// ends TLS in front, both for the posture scan.
	publicAddr  string
	behindProxy bool
	// open opens the admin in a browser once it listens.
	open bool
	// said, when it is set, says where the admin is in place of the lines
	// `quilzo serve` says, and answers the address to open (startcmd.go).
	said func(browse string) string
	// desk, when it is set, makes this the admin of one person at their own
	// computer: no sign-in, their screens, and none of the work a server on
	// the internet does by the clock (onedesk.go).
	desk *deskRun
}

// serveAdmin serves the admin until it is told to stop.
func serveAdmin(root string, run adminRun) error {
	// Idle grant browsers close on a clock, not on traffic; the runs a
	// restarted process left saying running are ended for what they are.
	sweepCtx, sweepCancel := context.WithCancel(context.Background())
	defer sweepCancel()
	go GrantSweeper(sweepCtx, root)
	// The internal instance never faces the internet: said at start when it
	// listens where the internet could reach it (outpostcmd.go).
	if line := publicBindWarning(run.addr); line != "" {
		fmt.Fprintf(os.Stderr, "  %s%s%s\n", noteYellow, line, noteReset)
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	toks, err := loadTokens(root)
	if err != nil {
		return err
	}
	// The shield, for this process: the guard every request passes, the
	// engine every signal is told to, and the lockdown on every token store
	// this server loads (internal/shield).
	sh := newShieldHost(root)
	sh.where = shield.Admin
	sh.gate(toks)

	// The whole design, loaded the way the public server loads it. A preview
	// built from a different loader is a preview of a different site, which is
	// the failure internal/render exists to prevent.
	// A site package installed from the admin writes its look and layouts
	// where this server and the site read them.
	featureDesignDir = run.templates
	design, derr := loadDesign(run.templates)
	if derr != nil {
		design = &Design{}
		fmt.Fprintf(os.Stderr, "  %s%s; preview and the accessibility check "+
			"are unavailable%s\n", noteDim, derr, noteReset)
	}
	for _, note := range design.Notes {
		fmt.Fprintf(os.Stderr, "  %s%s%s\n", noteDim, note, noteReset)
	}

	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	for _, why := range cfg.Dropped() {
		fmt.Fprintf(os.Stderr, "  %sconfiguration: %s%s\n", noteDim, why, noteReset)
	}
	srv, err := admin.New(s, pol, toks, design.Layouts)
	if err != nil {
		return err
	}
	// The site's stylesheet, so the framed preview is the page rather than the
	// page's markup. Read from the same directory as the template and, like
	// it, absent rather than fatal — a headless store that renders elsewhere
	// has neither, and refusing to serve the admin over a missing stylesheet
	// would be a poor trade.
	srv.SiteCSS = design.Stylesheet
	// Persistence and auditing for the changes the admin can now make.
	// Without these an access change lives until the process restarts, and the
	// administrator has already been told it worked.
	srv.UpdatePolicy = func(change func(*auth.Policy) error) (*auth.Policy, error) {
		return updatePolicy(root, change)
	}
	// Passkeys, kept beside the tokens they mint a session as. Loaded here
	// rather than lazily so that a store which cannot be read is a startup
	// failure rather than a sign-in that silently offers nobody a key.
	pk := &admin.Passkeys{}
	if err := loadJSON(passkeysPath(root), pk); err != nil {
		return err
	}
	pk.Save = func(p *admin.Passkeys) error {
		return saveJSON(passkeysPath(root), p)
	}
	// Which authenticators may enrol. Empty constrains nothing, which is the
	// default and what most deployments want.
	if cfg, cerr := loadConfig(root); cerr == nil {
		pk.Enrol.RequireIdentified = cfg.Bool("passkey.require_hardware")
		for _, raw := range splitList(cfg.Raw("passkey.authenticators")) {
			id, perr := webauthn.ParseAAGUID(raw)
			if perr != nil {
				return fmt.Errorf("passkey.authenticators: %w", perr)
			}
			pk.Enrol.Allowed = append(pk.Enrol.Allowed, id)
		}
	}
	srv.Passkeys = pk

	srv.SaveTokens = func(t *auth.TokenStore) error {
		return saveTokens(root, t)
	}
	srv.Audit = func(action, resource string, detail map[string]string) {
		record(root, adminRecord(action, resource, detail))
	}
	srv.AuditRecord = func(rec audit.Record) error { return recordE(root, rec) }
	srv.AuditReady = func() error { return auditReady(root) }

	srv.Settings = &admin.Settings{
		Load: func() (*config.Config, error) { return loadConfig(root) },
		Save: func(c *config.Config) error {
			// A changed setting that names something this store lacks is
			// refused here as on the command line (checkSetting).
			if prev, err := loadConfig(root); err == nil && prev.Raw("agent.reviewer") != c.Raw("agent.reviewer") {
				if err := checkSetting(root, "agent.reviewer", c.Raw("agent.reviewer")); err != nil {
					return err
				}
			}
			return saveConfig(root, c)
		},
	}
	// Content types, re-read per call for the same reason CheckTypes is: a type
	// added from the CLI while this is running must take effect immediately.
	// The agent declarations, read-only. This process owns the file; the admin
	// shows what is in it and does not write manifests, because declaring one
	// is an administrative act better done where a diff is in front of you.
	signedIn := sessionCaller
	srv.Inbox = inboxHooks(root, signedIn)
	srv.Members = membersHooks(root)
	srv.Boards = boardsHooks(root)
	srv.MemberRecords = memberRecordsHooks(root)
	srv.SCIM = scimHooks(root)
	srv.AccessReview = accessReviewHooks(root)
	srv.Signals = signalsHooks(root)
	// What a group's mapping now grants nothing for is taken back as the
	// admin starts, rather than whenever the identity provider next sends a
	// change about the people in it: a group mapped to auditor before such
	// a mapping had to carry the day it ends left them holding auditor with
	// no end (scim.Handler.SyncRefused).
	if run.desk != nil {
		srv.Desk, srv.SCIM, srv.Signals = run.desk.Desk, nil, nil
		writable(run.templates)
	} else if err := scimHandler(root).SyncRefused(time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "  %sprovisioning: %v%s\n", noteYellow, err, noteReset)
	}
	srv.Memory = memoryAdmin(root)
	srv.Features = featureHooks(root, signedIn)
	srv.Pay = payHooks(root, signedIn)
	srv.Scripts = scriptsHooks(root, signedIn)
	srv.Bookings = bookingHooks(root, signedIn)
	srv.Found = foundHooks(root, signedIn)
	srv.Shop = shopHooks(root, signedIn)
	srv.Letters = lettersHooks(root, signedIn)
	srv.Links = linksHooks(root, signedIn)
	srv.Next = nextHooks(root, signedIn)
	srv.Reviews = reviewsHooks(root, signedIn)
	srv.Mail = mailHooks(root, signedIn)
	srv.Tell = tellHooks(root, signedIn)
	srv.Newsletter = newsletterHooks(root, signedIn)
	srv.Push = pushHooks(root, signedIn)
	// What waits for a person, as `quilzo approvals` lists it for the
	// session: Approvals, Today and the assistant's waiting card read this
	// list rather than building one of their own, which drifted from it.
	srv.Waiting = waitingHook(root, s)
	srv.Look = looks(root)
	srv.FeatureProgram = featureProgram(root)
	srv.AppRoles = func() ([]auth.AppRole, error) { return appRoles(root) }
	// Sign-ins are judged as they are made, and the sign-in policy acts on
	// them (signinpolicy.go).
	srv.SignInRisk = signInRisk(root)
	// Two factors on every request a person makes, from the date this
	// installation was given (see mfa.go).
	srv.MFAFrom = mfaFrom(root, time.Now())
	// The one-time links that give people their passkeys (enrolcmd.go).
	srv.Enrol, srv.EnrolBlocked = enrolStore(root), enrolBlocked(root)
	// Smart lockout for the failures that belong to an account, kept in the
	// store so every process and every restart counts the same failures.
	srv.Lockout = lockoutStore(root)
	srv.Dual = dualHooks(root)
	srv.SessionPlace, srv.SessionMovedTo, srv.Reported, srv.SignInSignal = sessionHooks(root)
	srv.SignIns = &admin.SignInHistory{
		Recent: (&travel.Store{Dir: signinsPath(root)}).Since,
		Geo: func() string {
			_, desc, err := cachedGeo(root)
			if err != nil {
				return err.Error()
			}
			return desc
		},
	}
	srv.Agents = &admin.Agents{
		Identities: func() (map[string]agent.Identity, error) {
			set, err := loadAgents(root)
			if err != nil {
				return nil, err
			}
			return set.Identities, nil
		},
		SponsorActive: func(sponsor string) bool { return canSponsor(root, sponsor) },
		Load: func() (map[string]agent.Manifest, error) {
			set, err := loadAgents(root)
			if err != nil {
				return nil, err
			}
			return set.Agents, nil
		},
		Known: func() []string {
			var out []string
			for c := range knownCapabilities(root) {
				out = append(out, c)
			}
			sort.Strings(out)
			return out
		},
		Triggered: func(name string) map[string]admin.TriggerStatus {
			set, err := loadAgents(root)
			if err != nil {
				return nil
			}
			out := map[string]admin.TriggerStatus{}
			for _, v := range triggerViews(root, name, set.Agents[name], time.Now()) {
				out[v.Trigger.Key()] = admin.TriggerStatus{Today: v.Today, Last: v.Last, Next: v.Next,
					Waiting: v.Waiting, Missed: v.Missed}
			}
			return out
		},
		Save: func(m agent.Manifest, isNew bool, by admin.Actor) error {
			// An amendment through the screen is the person's own hands:
			// the widening is gated at the CLI and recorded here.
			return declareAgent(root, m, isNew, true, signedIn(by))
		},
		Remove: func(name string, by admin.Actor) error {
			return withdrawAgent(root, name, signedIn(by))
		},
		Run: func(name, goal string, model bool, by admin.Actor) (string, error) {
			return runAgentOnce(root, name, goal, model, signedIn(by))
		},
		Draft: func(description string, by admin.Actor) (admin.AgentDraft, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := draftAgent(ctx, root, description, "", signedIn(by))
			if err != nil {
				return admin.AgentDraft{}, err
			}
			d := admin.AgentDraft{Manifest: out.Manifest, Notes: out.Notes, Invalid: out.Invalid}
			// What bounds a run bounds every capability alike: said once.
			for i, g := range out.Grants {
				if i == 0 {
					for _, b := range g.Bounded {
						d.Bounded = append(d.Bounded, b.By+": "+b.Why)
					}
				}
				d.Would = append(d.Would, admin.AgentWould{What: g.What, Could: g.Could, Why: g.Why, Then: g.Then})
			}
			return d, nil
		},
		Currency: func() string { return gatewayCurrency(root) },
		Runs: func(name string) ([]agent.Record, error) {
			return listAgentRuns(root, name, 0)
		},
		RunGet: func(id string) (agent.Record, error) {
			return loadAgentRun(root, id)
		},
		Frames: func(id string) ([]admin.RunFrame, bool) {
			kept, _ := loadRunFrames(root, id)
			out := make([]admin.RunFrame, 0, len(kept))
			for _, f := range kept {
				out = append(out, admin.RunFrame{N: f.N, Op: f.Op, When: f.When, Asking: f.Asking})
			}
			path, _ := liveFrame(root, id)
			return out, path != ""
		},
		Frame: func(id string, n int) ([]byte, error) {
			return runFramePicture(root, id, n)
		},
		Stop: func(id string, by admin.Actor) error {
			return stopRun(root, id, signedIn(by), time.Now())
		},
		Errand: func(id string, n int, name string, by admin.Actor) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
			defer cancel()
			run, _, err := handCommitment(ctx, root, id, n, name, signedIn(by))
			return run, err
		},
		Person: func(id string, in admin.PersonInput, by string) error {
			rec, err := loadAgentRun(root, id)
			if err != nil {
				return err
			}
			now := time.Now().UTC()
			return appendPersonNote(root, rec, personNote{
				PersonInput: browser.PersonInput{Click: in.Click, Type: in.Type, Key: in.Key},
				By:          by, At: now}, now)
		},
		Outputs: func(id string) []admin.RunOutput {
			kept, _ := loadRunOutputs(root, id)
			out := make([]admin.RunOutput, 0, len(kept))
			for _, o := range kept {
				if o.File != "" {
					out = append(out, admin.RunOutput{N: o.N, When: o.When, Total: o.Total})
				}
			}
			return out
		},
		Output: func(id string, n int) ([]byte, error) {
			return runOutputText(root, id, n)
		},
		Earned: func(name string) (admin.EarnedView, error) {
			set, err := loadAgents(root)
			if err != nil {
				return admin.EarnedView{}, err
			}
			t, err := loadTrack(root, name)
			if err != nil {
				return admin.EarnedView{}, err
			}
			ok, why := evalsStillEarn(root, name, time.Now().UTC())
			v := admin.EarnedView{After: set.Agents[name].EarnAfter, Counts: ok, WhyNot: why}
			for _, r := range t.Classes {
				v.Classes = append(v.Classes, *r)
			}
			sort.Slice(v.Classes, func(i, j int) bool { return v.Classes[i].Class < v.Classes[j].Class })
			return v, nil
		},
		Unearn: func(name string, by admin.Actor) error {
			unearnHook(root, name, signedIn(by))("reset by a person")
			return nil
		},
		Rules: rulesHook(root),
		Unused: func(name string, days int, keep, lower []string) (agent.Narrower, error) {
			return narrowed(root, name, days, keep, func(rule string) bool { return slices.Contains(lower, rule) }, time.Now())
		},
		Class: runReadClass,
		Held: func(declared map[string]agent.Manifest) (map[string]agent.Manifest, error) {
			return asHeld(root, declared)
		},
		Release: func(run string, step int, why string, by admin.Actor) error {
			rec, err := loadAgentRun(root, run)
			if err != nil {
				return err
			}
			_, err = releaseCount(root, rec.Agent, run, step, why, signedIn(by))
			return err
		},
		Lessons: func(name string) ([]lessons.Lesson, error) { return loadLessons(root, name) },
		AdoptLesson: func(name, id string, taintedOK bool, by admin.Actor) error {
			_, err := adoptLesson(root, name, id, taintedOK, signedIn(by))
			return err
		},
		RetireLesson: func(name, id, why string, by admin.Actor) error {
			return retireLesson(root, name, id, why, signedIn(by))
		},
		Bundle: func(id string) ([]byte, error) {
			return bundleHTML(root, id, time.Now().UTC())
		},
		MayApprove: func(rec agent.Record, by admin.Actor) bool {
			return mayApprove(root, signedIn(by), rec) == nil
		},
		Answer: func(id string, step int, approve bool, answers map[string]string, by admin.Actor) error {
			ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
			defer cancel()
			_, err := continueAgentRun(ctx, root, id,
				&agent.Verdict{N: step, Approve: approve, Answers: answers}, signedIn(by))
			return err
		},
		Approve: func(steps []admin.RunStep, person approval.Person, proof approval.Proof, by admin.Actor) (int, error) {
			return approveAndGoOn(root, steps, person, proof, signedIn(by))
		},
		Resume: func(id string, by admin.Actor) error {
			return continueAgentRunLive(root, id, signedIn(by))
		},
		Replay: func(id string, step int, by admin.Actor) (string, error) {
			return replayAgentRunLive(root, id, step, signedIn(by))
		},
	}

	srv.Types = &admin.Types{
		Load:  func() (*schema.Store, error) { return schema.Load(root) },
		Save:  func(st *schema.Store) error { return st.Save() },
		Pages: func() (map[string]any, error) { return draftPages(root) },
	}
	// A new record's form sent twice saves one record.
	srv.Once = keysAt(root)
	srv.Data = &admin.Data{
		Tree:   draftTree,
		Commit: commitTreeNoLock,
		Bring: func(coll, filename string, body []byte, o admin.BringOptions, by admin.Actor) (*admin.BringResult, error) {
			// Bounded for a browser waiting on the answer; the command
			// line waits longer.
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			b, err := bringFile(ctx, root, coll, filepath.Base(filename), body, bringOptions{key: o.Key,
				dates: o.Dates, skipBad: o.SkipBad, dryRun: o.DryRun, pictures: o.Pictures}, signedIn(by))
			return broughtForAdmin(b), err
		},
		Sheet: func(coll string, by admin.Actor) ([]byte, int, error) {
			return sheetOf(root, coll, "csv", true)
		},
	}
	// Everything below is the same wiring pattern: the admin package holds no
	// knowledge of where this store keeps its files, so the host hands it
	// functions. Each one may be left nil, and each screen says "this build has
	// no access to X" rather than rendering an empty list — because empty and
	// absent look identical on a page and mean opposite things.
	srv.Publishing = &admin.Publishing{
		Envs:           func() (*site.Envs, error) { return loadEnvs(root) },
		SaveEnvs:       func(e *site.Envs) error { return saveEnvs(root, e) },
		Schedule:       func() (*schedule.Schedule, error) { return loadSchedule(root) },
		UpdateSchedule: func(fn func(*schedule.Schedule) error) error { return updateSchedule(root, fn) },
		InServer:       func() bool { return mustConfig(root).Bool("schedule.in_server") },
	}
	srv.Media = &admin.Media{
		Library: func() (*medialib.Library, error) { return openMedia(root) },
		Options: func() media.Options { return mediaOptionsAt(root) },
		InUse:   func(id string) (bool, error) { return mediaInUse(root, id) },
	}
	srv.Languages = &admin.Languages{
		Load: func() (*i18n.Config, error) { return loadLocales(root) },
		Save: func(c *i18n.Config) error { return saveLocales(root, c) },
		Hashes: func() (map[string]string, error) {
			ref := site.RefDraft
			if s.GetRef(ref) == "" {
				ref = site.RefLive
			}
			return translatable(s, ref)
		},
	}
	languagesHooks(root, s, srv.Languages)
	wireAuthZEN(root, srv)
	srv.AIEvidence = &admin.AIEvidence{
		Inputs: func(days int) (aievidence.Inputs, error) {
			return aiEvidenceInputs(root, days, time.Now())
		},
		Systems: func() ([]admin.AISystemRow, error) { return aiSystemRows(root, time.Now()) },
		System: func(name string) (register.AISystem, error) {
			_, sys, err := systemElsewhere(root, name, "quilzo agent prove")
			return sys, err
		},
		RulesOf: func(sys register.AISystem) ([]callrule.Rule, []string, error) {
			reg, err := openRegister(root)
			if err != nil {
				return nil, nil, err
			}
			rules, err := systemRules(reg, sys)
			return rules, atomsOf(sys.Reach, atomTool), err
		},
		Enforced: func() bool { return mustConfig(root).Bool("agents.go_live") },
	}
	srv.Integrations = &admin.Integrations{
		Held: func() ([]waitlist.Held, error) { return heldWaitingAll(root, time.Now()) },
		Approve: func(id string, person approval.Person, proof approval.Proof, by admin.Actor) error {
			_, err := gatewayApprove(root, id, signedIn(by), person, proof, time.Now())
			return err
		},
		Decline:     func(id string, by admin.Actor) error { return gatewayDecline(root, id, signedIn(by), time.Now()) },
		Undelivered: func() ([]agentexec.Undelivered, error) { return loadUndelivered(root) },
		Resend: func(key string, checked bool, by admin.Actor) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			return resendUndelivered(ctx, root, key, signedIn(by), checked)
		},
		Dismiss: func(n int, by string) error {
			count, err := dismissUndelivered(root, n)
			if err != nil {
				return err
			}
			record(root, audit.Record{Action: "integration.undelivered.dismissed", Resource: "/integrations",
				Outcome: audit.Success, Principal: by, Kind: audit.KindHuman, Verified: true,
				Detail: map[string]string{"count": strconv.Itoa(count)}})
			return nil
		},
		Declared: func() (agent.Integrations, error) {
			set, err := loadIntegrations(root)
			if err != nil {
				return agent.Integrations{}, err
			}
			return *set, nil
		},
		Webhooks: func() ([]webhook.Endpoint, []webhook.Delivery, error) {
			f, err := loadHooks(root)
			if err != nil {
				return nil, nil, err
			}
			return f.Endpoints, f.Deliveries, nil
		},
		UpdateWebhooks: func(change func([]webhook.Endpoint) ([]webhook.Endpoint, error)) error {
			return updateHooks(root, func(f *hookFile) error {
				eps, err := change(f.Endpoints)
				if err != nil {
					return err
				}
				f.Endpoints = eps
				return nil
			})
		},
		Extensions: func() ([]ext.Manifest, error) {
			f, err := loadExts(root)
			if err != nil {
				return nil, err
			}
			return f.Extensions, nil
		},
		SaveExtensions: func(m []ext.Manifest) error {
			return saveExts(root, &extFile{Extensions: m})
		},
		Pin:    ext.Pin,
		Events: func() ([]audit.Event, error) { return auditEntries(root) },
		Provider: func() (string, string, string, string, bool, bool) {
			c, err := loadOIDC(root)
			if err != nil || c == nil {
				return "", "", "", "", false, false
			}
			return c.Issuer, c.ClientID, c.RedirectURI, c.Claim,
				c.RequireVerifiedEmail, true
		},
	}
	srv.Assistants = assistantsCapability(root)
	srv.Models = gatewayCapability(root, run.addr)
	srv.Connections = connectionsCapability(root)
	srv.Shares = sharesCapability(root)
	// The review links and what outside reviewers left on them, on the
	// Review screen (reviewlinkcmd.go).
	srv.OutsideReview = outsideReviewHook(root)
	// A link made before the store kept digests holds its secret in the
	// file until something rewrites it; the admin does as it starts.
	if err := migrateShares(root); err != nil {
		fmt.Fprintf(os.Stderr, "  %sshare links: %v%s\n", noteYellow, err, noteReset)
	}
	srv.Research = researchScreens(root)
	srv.Deciders = decidersCapability(root)
	srv.Analytics = analyticsCapability(root)
	srv.Experiments = experimentsCapability(root)
	srv.Personalise = personaliseCapability(root)
	srv.Assurance = &admin.Assurance{
		Scan: func() (int, []codescan.Finding, error) {
			inputs, err := collectInputs(root, run.templates, site.RefDraft)
			if err != nil {
				return 0, nil, err
			}
			return len(inputs), codescan.Scan(inputs), nil
		},
		CSP: func() (string, string, csp.Sources, int, error) {
			c, err := loadConfig(root)
			if err != nil {
				return "", "", csp.Sources{}, 0, err
			}
			commit := s.GetRef(site.RefLive)
			if commit == "" {
				return "", "", csp.Sources{}, 0, fmt.Errorf(
					"nothing is published, so there is no content to derive a " +
						"policy from. One generated from an empty site would " +
						"permit nothing, which is correct and useless")
			}
			pages, err := site.PagesAt(s, commit)
			if err != nil {
				return "", "", csp.Sources{}, 0, err
			}
			pol := buildCSP(c, pages)
			name, _ := pol.Header()
			return name, pol.Build(), pol.Sources, len(pages), nil
		},
		SBOM: func() (*compliance.SBOM, error) { return compliance.Generate(time.Now()) },
		Self: func() (admin.SelfCheck, error) {
			rep, err := loadSelfReport(root)
			if err != nil {
				return admin.SelfCheck{}, err
			}
			return admin.SelfCheck{Report: rep.Report, Binary: rep.Binary, Snapshot: rep.Snapshot, Unread: rep.Unread,
				Stale: time.Since(rep.Database) > 30*24*time.Hour}, nil
		},
		Verify: func() (int, error) { return s.Verify() },
		Vault: func() (bool, string, []string) {
			kr, err := loadKeyring(root)
			if err != nil || kr == nil {
				return false, "", nil
			}
			return true, kr.Active, kr.IDs()
		},
		Agents: func() ([]agentwatch.Report, error) {
			events, err := auditEntries(root)
			if err != nil {
				return nil, err
			}
			return agentwatch.Look(events, time.Now()), nil
		},
		Evidence: func() ([]admin.Evidence, error) { return evidenceRows(root) },
		Site:     func() (sitereport.Report, error) { return buildSiteReport(root, run.templates, time.Now()) },
	}
	upkeepCtx, stopUpkeep := context.WithCancel(context.Background())
	defer stopUpkeep()
	if run.desk != nil {
		go deskWork(upkeepCtx, root, run.templates)
	} else {
		serverWork(upkeepCtx, root, run)
	}

	// Dual authorisation. The same files and the same engine the command line
	// uses — a second implementation of an approval rule would be a second
	// answer to "may this be published".
	if fs, ferr := openSubmissions(root); ferr == nil {
		srv.Forms = &admin.Forms{
			Load:  func() (*form.Set, error) { return loadForms(root) },
			Save:  func(set *form.Set) error { return saveForms(root, set) },
			Store: fs,
		}
	}
	// The remarks people leave on a draft. Opened here rather than per request
	// because it is a directory, and a build that cannot open it should say so
	// once at startup rather than on whichever screen happens to ask first.
	if ns, nerr := openNotes(root); nerr == nil {
		srv.Notes = &admin.Notes{Store: ns}
	}
	// When each page was last confirmed to be right. Every is read per call
	// so changing content.review.every takes effect without a restart, the
	// same as every other setting the interface reads.
	if cs, cerr := openChecked(root); cerr == nil {
		srv.Checked = &admin.Checked{
			Store: cs,
			Every: func() time.Duration { return reviewEvery(root) },
		}
	}
	srv.Approvals = approvalsHooks(root, s)
	srv.Listings = &admin.Listings{
		Load: func() (*listing.Set, error) { return loadListings(root) },
		Save: func(set *listing.Set) error { return saveListings(root, set) },
	}
	srv.Structure = &admin.Structure{
		Vocabularies: func() (*taxonomy.Set, error) { return loadVocabularies(root) },
		SaveVocabularies: func(set *taxonomy.Set) error {
			return saveVocabularies(root, set)
		},
		Menus: func() (*menu.Set, error) { return loadMenus(root) },
		SaveMenus: func(set *menu.Set) error {
			return saveMenus(root, set)
		},
	}
	// The design screen. The browser could apply a starter's content and not its
	// markup, which meant somebody who never opened a terminal got the fields of
	// a design they were not being served.
	//
	// Each answer is from the design as it is now: it is read again when
	// templates/ or templates/fonts/ changes and on SIGHUP (designreload.go),
	// so a face added from this screen, or by hand, is on it at once.
	dw := newDesignWatch(run.templates, design, func(d *Design) { srv.SetDesign(d.Layouts, d.Stylesheet) })
	srv.ArtColours = func(mood string) art.Palette { return art.For(dw.Current().Theme, mood) }
	srv.DesignSet = adminDesignHooks(run.templates, dw)
	srv.SiteInstall = siteInstall(root, dw.Current)
	designPublishHooks(root, run.templates, srv.DesignSet)
	srv.Decentralised = decentralisedFor(root, run.templates, s, dw.Current)
	srv.Transfer = transferHooks(root, s, cfg, signedIn)
	srv.Copy = copyHooks(root, run.templates)
	if run.desk != nil {
		// Remarks to each other, whose job a page is, and links for
		// reviewers are between people. There is one.
		srv.Notes, srv.Checked = nil, nil
		srv.Copy = deskCopyHooks(root, srv.Copy, run.desk.again)
	}
	srv.Online = onlineHooks(root, run.templates)
	if run.desk != nil {
		if srv.PagesOnline, srv.Answers, err = pagesHooks(upkeepCtx, root, run.templates, run.desk); err != nil {
			return err
		}
		srv.AsItWas = asItWasHooks(root, run.templates, s)
		srv.DesignSet.Steps = func() (steps []admin.LookStep, err error) { return steps, loadJSON(looksPath(root), &steps) }
		srv.DesignSet.SaveSteps = func(steps []admin.LookStep) error { return saveJSON(looksPath(root), steps) }
	}
	srv.Assist, srv.Skills, srv.House = assistHooks(root, s, run.templates), skillHooks(root), houseStore(root)
	if run.desk != nil {
		aboutPagesAlone(srv.Assist)
	}
	// What people say about themselves. A display name and a way to reach
	// them, and deliberately nothing else — every field here is data this
	// system did not need before and now holds about a person.
	srv.Profile = &admin.Profile{
		Load: func() (map[string]admin.PersonDetails, error) { return loadProfiles(root) },
		Change: func(name string, change func(*admin.PersonDetails)) error {
			return changeDetails(root, name, change)
		},
	}
	// The interface's own branding. Validated again here rather than trusted
	// from configuration: config validation refuses a bad value at the moment
	// it is set, and this refuses one that reached the file another way.
	brand := admin.Brand{
		Name:   cfg.Raw("admin.brand.name"),
		Colour: cfg.Raw("admin.brand.colour"),
		Mark:   cfg.Raw("admin.brand.mark"),
	}
	if err := brand.Validate(); err != nil {
		return fmt.Errorf("the configured branding is not usable: %w", err)
	}
	srv.Brand = brand

	srv.ReloadTokens = tokenReloader(root, toks)
	// When a token was last used at /mcp, and below at /api/v1: neither
	// door saves the store, so `token list` said "never" of tokens used
	// there every day (useRecorder).
	srv.OnTokenUsed = useRecorder(root)
	// The agent interface at /mcp, and the OAuth server apps connect
	// through. Off until mcp.remote is set. See agentinterface.go.
	if run.desk == nil {
		wireInterface(root, s, srv, sh, run.templates)
	}
	srv.OnBadToken = sh.badToken
	srv.OnFailedSignIn = sh.failedSignIn
	srv.OnStrongSignIn = sh.vouch
	srv.Shield = sh.off
	srv.Frozen = sh.frozen
	srv.Reports = public.ReportsHandler(sh.violation)
	srv.Version = version
	srv.Happened = func(eventType, subject string) {
		emitEvent(root, event.Event{Type: event.Type(eventType), Subject: subject},
			&Caller{Kind: audit.KindHuman})
	}
	srv.Told = func(event, commit string, pages []string) {
		fireWebhooks(root, event, commit, pages)
		if event == "published" || event == "rolled-back" {
			_, _, _ = syncPay(root, resolveCaller(root, ""))
		}
	}
	srv.KSI = func() (fedramp.Source, []fedramp.Result, error) {
		return fedramp.Assess(failingByControl(root, run.templates))
	}
	srv.DraftSSP = func(impact string) ([]byte, error) {
		id, err := systemID(root)
		if err != nil {
			return nil, err
		}
		pol, err := odp.Load(paramsPath(root))
		if err != nil {
			return nil, err
		}
		cfg, err := loadConfig(root)
		if err != nil {
			return nil, err
		}
		plan, err := controls.SystemSecurityPlan(controls.SSPInput{Impact: impact, SystemID: id,
			SystemName: siteName(root), Organisation: organisationOf(root), Version: version, At: time.Now(),
			Params: odp.SetParameters(pol, cfg), Failing: failingByControl(root, run.templates)})
		if err != nil {
			return nil, err
		}
		return json.MarshalIndent(plan, "", "  ")
	}
	// Which features run, on the What runs here screen (profilecmd.go).
	wireProfile(srv, root, signedIn)
	srv.Parameters = &admin.Parameters{Path: paramsPath(root), Organisation: organisationOf(root),
		OnlyAdmin: func(name string) bool { return onlyAdministrator(root, name) }}
	srv.ShieldAdmin = &admin.ShieldAdmin{Root: root,
		OnlyAdmin:   func(name string) bool { return onlyAdministrator(root, name) },
		History:     func(days int) ([]shield.Signal, error) { return history(root, days, time.Now()) },
		Changed:     sh.guard.Refresh,
		CanLockdown: func() bool { return canSignInStrongly(root) },
		TellHold:    func(held bool, by, why string) { tellOfHold(root, held, by, why) },
		TellTrust:   func(added bool, network, by string) { tellOfTrust(root, added, network, by) }}

	// The audit log, read-only. This process cannot write it where the writer
	// has been separated out, so there is no edit path to withhold.
	logPageHooks(srv, root, pol, toks)
	srv.LogSeparated = func() bool {
		ok, _ := logd.CheckOwnership(auditPath(root), os.Geteuid())
		return ok
	}()
	logHeadsHook(srv, root)
	srv.Throttle = throttle.New(throttlePolicy(cfg))

	// The content API, same-origin with the playground. Read-only here: this
	// is the console, and a console that can rewrite production by accident
	// is a different product. `quilzo site --api --api-writable
	// --confine=false` is where writes are turned on deliberately.
	apiSrv := &api.Server{
		Store: s, Policy: pol, Tokens: toks,
		// A POST sent with an Idempotency-Key is done once for it.
		Once: keysAt(root),
		// The admin's own limiter and token reloader, not a second set and
		// not nothing.
		//
		// It was nothing. Every throttle call in internal/api is guarded by
		// `if s.Throttle != nil`, so under `quilzo serve` the bearer endpoint
		// had no failed-authentication limit at all — tokens could be spent
		// against it at line rate, uncounted, undelayed, and with no alert,
		// while the same guesses against the admin's own screens were refused
		// after five. `quilzo site` wired all three; this one wired none, and
		// the two are the same API.
		//
		// The *same* limiter rather than another one, because a failure is a
		// failure: an attacker who finds one door throttled should not get a
		// fresh allowance by knocking on the other.
		//
		// ReloadTokens for the same reason it is set on the admin above. With
		// it nil, a token revoked in another process kept authenticating here
		// until an admin request happened to reload the store.
		Throttle:     srv.Throttle,
		ReloadTokens: srv.ReloadTokens,
		// And the access rules, for the same reason. With only the tokens
		// reloaded, a grant made while the admin ran was refused here while
		// its screens and /mcp allowed it, and a revoked grant kept working
		// here until a restart.
		ReloadPolicy: policyReloader(root, pol),
		OnBadToken:   sh.badToken,
		// When each token was last used, which nothing here wrote down.
		OnTokenUsed: srv.OnTokenUsed,
		Shield:      func() (time.Time, bool) { return sh.off("api") },
		// A sign-in session used only here is idle as it is at the
		// admin's screens, on the admin's clock (admin.Server.IdleEnded).
		Idle: srv.IdleEnded,
		// The same cache the admin uses. One process, one decoded copy of a
		// collection — two would be the same memory spent twice and two
		// chances for one of them to be built wrong.
		Index:       srv.Records,
		SessionAuth: true,
		// The admin's origin, scheme and all (admin.behind_tls_proxy), so
		// the two agree which pages the session cookie may come from.
		Origin: srv.OwnOrigin,
		Limits: api.Limits{
			PerMinute: cfg.Int("api.rate.per_minute"),
			Burst:     cfg.Int("api.rate.burst"),
		},
		// The two limits the settings table offered and nothing read. See
		// internal/api/limits.go.
		MaxPage: cfg.Int("api.page.max"),
		MaxBody: cfg.Int("api.body.max_bytes"),
		Types:   func() (*schema.Store, error) { return schema.Load(root) },
		AISystems: func() (map[string]any, error) {
			views, err := aiSystems(root)
			if err != nil {
				return nil, err
			}
			return aiListing(root, views), nil
		},
		// Every write recorded, which it was not.
		//
		// api.Server documents OnWrite as existing "so the audit trail does
		// not have a hole shaped like the API", and it was set on exactly one
		// of the two servers that has one. This server leaves Writable false
		// deliberately — no page writes — but Records.Writable is true, so
		// POST, PUT and DELETE on /api/v1/records/… succeeded here and wrote
		// nothing to the audit log. The same call under `quilzo site --api`
		// was recorded as api.write.
		//
		// internal/admin/auditcover_test.go asserts "the content API writes
		// through OnWrite", which was true of the contract and false of this
		// wiring: that test drives the admin's HTML handlers and never this
		// server.
		OnWrite: func(principal, page, commit string) {
			record(root, audit.Record{
				Action: "api.write", Resource: "/" + page,
				Outcome: audit.Success, Principal: principal,
				Kind: audit.KindService, Verified: true,
				Detail: map[string]string{
					"commit": commit, "surface": "admin-api",
				},
			})
		},
		// A record deleted here is recorded as a deletion. It went through
		// OnWrite, and the log said api.write for the record, with no
		// commit, exactly as it said for the write that made it.
		OnDelete: func(principal, rec, commit string) {
			record(root, audit.Record{
				Action: "api.delete", Resource: "/" + rec,
				Outcome: audit.Success, Principal: principal,
				Kind: audit.KindService, Verified: true,
				Detail: map[string]string{
					"commit": commit, "surface": "admin-api",
				},
			})
		},
		Records: &api.Records{
			// Writable from the admin, because the admin is where somebody
			// edits things and a console that can only read is a console
			// people stop opening.
			Writable: true,
			Tree:     draftTree,
			Commit:   commitTreeNoLock,
		},
	}
	// And the API reports its failures the same way, rather than reaching the
	// threshold in silence. Set after Handler() is built because the handler
	// closes over the server value, not over this field.
	apiSrv.OnAuthFailure = func(source string, failures int) {
		record(root, audit.Record{
			Action: "auth.failures", Resource: "/api",
			Outcome: audit.Denied, Principal: source, Kind: audit.KindUnknown,
			Detail: map[string]string{
				"failures": fmt.Sprintf("%d", failures),
				"surface":  "api",
			},
		})
	}
	// With what this installation runs and what its public instance is
	// sent, which this program answers (apisecurity.go).
	srv.API = hostRoutes(root, apiSrv).Handler()
	srv.OnAuthFailure = func(source string, failures int) {
		// ASVS 5.0 asks for a reaction above five failures an hour. An audit
		// record is the reaction: a SIEM rule can match it, and this program
		// does not send email.
		record(root, audit.Record{
			Action: "auth.failures", Resource: "/admin",
			// Unknown, not service: nobody proved who they were.
			Outcome: audit.Denied, Principal: source,
			Kind: audit.KindUnknown,
			Detail: map[string]string{
				"failures": fmt.Sprintf("%d", failures),
				"surface":  "admin",
			},
		})
	}
	// The admin does not need to know where provenance lives, so the host
	// supplies the two functions and keeps the file layout in one place.
	// The same name the site serves under, so the preview and the publish gate
	// render the page readers get rather than one with a blank site name.
	srv.SiteName = siteName(root)
	// And the context the site draws a page in (renderContext), so the
	// preview shows the form and the icon a visitor gets and the browser's
	// gate judges them, as `quilzo render` and `quilzo publish` do.
	srv.Sources = renderContext(root, s)
	srv.LoadProvenance = func() (*provenance.Index, error) { return loadProvenance(root) }
	srv.ChangeProvenance = func(change func(*provenance.Index) error) error { return changeProvenance(root, change) }
	srv.Article50 = func(commit string) (bool, []provenance.Standing, error) {
		on, err := aiActOn(root)
		if err != nil {
			return false, nil, err
		}
		standings, err := article50At(root, s, commit, run.templates)
		return on, standings, err
	}
	// Types are re-read per request rather than captured once. A type added
	// from the CLI while the server is running must take effect immediately,
	// for the same reason revoked tokens do: a control that needs a restart is
	// a control that is off for as long as nobody restarts.
	srv.CheckTypes = func(pages map[string]any) []schema.Failure {
		st, err := schema.Load(root)
		if err != nil {
			// Fail closed. An unreadable types file is not the same as a site
			// with no types, and treating it as one would make corrupting the
			// file a way to switch validation off.
			return []schema.Failure{{Page: "(all)", Type: "?", Problems: []schema.Problem{
				{Field: "types.json", Reason: "cannot be read: " + err.Error()}}}}
		}
		return st.Gate(pages)
	}
	// The publish-time half. Wired separately from CheckTypes so it runs at
	// publish and not on every save — see the comment on the field.
	srv.CheckReferences = func(pages map[string]any) []schema.Failure {
		st, err := schema.Load(root)
		if err != nil {
			return []schema.Failure{{Page: "(all)", Type: "?", Problems: []schema.Problem{
				{Field: "types.json", Reason: "cannot be read: " + err.Error()}}}}
		}
		return st.Unresolved(pages)
	}
	srv.TypeFor = func(page string) (schema.Type, bool) {
		st, err := schema.Load(root)
		if err != nil {
			return schema.Type{}, false
		}
		name, bound := st.Bound[page]
		if !bound {
			return schema.Type{}, false
		}
		return st.Registry.Get(name)
	}
	// The scan runs per request rather than on a timer here, because the
	// dashboard is the thing being looked at: a cached posture is a posture
	// from before whatever the person just changed.
	srv.Posture = func() posture.Report {
		state := Observe(root, run.templates, posture.ServerFacts{
			AdminAddr: run.addr, PublicAddr: run.publicAddr, BehindProxy: run.behindProxy,
		})
		sup, _ := loadSuppressions(root)
		return posture.Scan(state, sup)
	}
	// Locks live on disk so two server processes, or a server and the CLI, see
	// the same claims. Re-read per request rather than held in memory for the
	// same reason tokens are: a claim made in another process has to be visible
	// in this one or the courtesy is only a courtesy to whoever restarted last.
	// An identity provider, if one is configured. Discovery happens at startup
	// rather than on the first sign-in, so a misconfiguration is a failure to
	// start rather than a person who cannot log in and no information about why.
	if cfg, cerr := loadOIDC(root); cerr == nil && cfg != nil && run.desk == nil {
		secret := os.Getenv(oidcSecretEnv)
		if secret == "" {
			return fmt.Errorf(
				"%s is configured as the identity provider but %s is not set.\n"+
					"  Refusing to start rather than offering a sign-in button "+
					"that cannot work", cfg.Issuer, oidcSecretEnv)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		sso, serr := ssoClient(root)
		if serr != nil {
			cancel()
			return serr
		}
		provider, derr := oidc.Discover(ctx, cfg.Issuer, sso)
		cancel()
		if derr != nil {
			return ssoReachHint(fmt.Errorf("cannot reach the identity provider: %w", derr))
		}
		if err := provider.Warm(context.Background()); err != nil {
			return ssoReachHint(fmt.Errorf("cannot read the provider's signing keys: %w", err))
		}
		srv.OIDC = &admin.OIDC{
			Provider: provider, ClientID: cfg.ClientID, Secret: secret,
			RedirectURI: cfg.RedirectURI, Claim: cfg.Claim,
			RequireVerifiedEmail: cfg.RequireVerifiedEmail,
			Label:                cfg.providerLabel(), Tenant: cfg.Tenant,
			Domains: cfg.Domains, MFAACR: cfg.MFAACR, PhishingACR: cfg.PhishingACR,
		}
		if cfg.Provider == "google" {
			srv.OIDC.HostedDomains = cfg.Domains
		}
		srv.SaveTokens = func(ts *auth.TokenStore) error {
			return saveTokens(root, ts)
		}
		srv.OnSignIn = func(principal, tokenID string) {
			record(root, audit.Record{
				Action: "signin.oidc", Resource: "/", Outcome: audit.Success,
				// Verified, and this is the one place that word is fully
				// earned: the provider proved the identity cryptographically
				// rather than it being taken from an environment variable.
				Principal: principal, Kind: audit.KindHuman, Verified: true,
				Detail: map[string]string{
					"issuer": cfg.Issuer, "session": tokenID,
				},
			})
		}
		fmt.Fprintf(os.Stderr, "  %ssign-in via %s%s\n", noteDim, cfg.Issuer, noteReset)
	}

	// Evaluations. An evaluation can take minutes with a model choosing, so
	// the screen starts one and it runs on here; the running marker is what
	// the screen and the command line both read.
	srv.Evals = &admin.Evals{
		Cases: func(name string) ([]evals.Case, error) { return loadEvalCases(root, name) },
		Add: func(name string, c evals.Case, by admin.Actor) (evals.Case, error) {
			c.By = by.Name
			c, err := addEvalCase(root, name, c)
			if err == nil {
				record(root, signedIn(by).auditRecord("agent.case-added", "/agents/"+name, audit.Success,
					map[string]string{"agent": name, "case": c.ID, "from": c.From}))
			}
			return c, err
		},
		Remove: func(name, id string, by admin.Actor) error {
			if err := removeEvalCase(root, name, id); err != nil {
				return err
			}
			record(root, signedIn(by).auditRecord("agent.case-removed", "/agents/"+name, audit.Success,
				map[string]string{"agent": name, "case": id}))
			return nil
		},
		Start: func(name string, k int, model bool, by admin.Actor) error {
			if _, running := evalRunning(root, name); running {
				return fmt.Errorf("%s is being evaluated already", name)
			}
			if err := casesToRun(root, name); err != nil {
				return err
			}
			go func() {
				if _, err := runEvaluation(root, name, k, model, signedIn(by)); err != nil {
					fmt.Fprintf(os.Stderr, "  evaluation of %s: %v\n", name, err)
				}
			}()
			// Until the marker is written, a reload would say nothing runs.
			for i := 0; i < 20; i++ {
				if _, running := evalRunning(root, name); running {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			return nil
		},
		Running: func(name string) (time.Time, bool) { return evalRunning(root, name) },
		Reports: func(name string, limit int) ([]evals.Report, error) { return evalReports(root, name, limit) },
		Due:     func(name string) string { return evalDue(root, name, time.Now().UTC()) },
		Seed: func(name string, by admin.Actor) (int, int, error) {
			added, already, err := seedEvalCases(root, name, signedIn(by))
			return len(added), already, err
		},
		Import: func(name string, set []byte, by admin.Actor) (int, int, error) {
			added, already, err := importEvalCases(root, name, set, signedIn(by))
			return len(added), already, err
		},
	}

	// SAML identity providers, read fresh on every use so one added from the
	// command line applies at once. Changes from the screen are recorded
	// here, under the person who made them.
	srv.SAML = &admin.SAMLAdmin{
		Providers: func() ([]saml.Config, error) { return loadSAML(root) },
		Fetch:     func(addr string) ([]byte, error) { return samlFetch(root, addr) },
		Save: func(c saml.Config) error {
			if err := saveSAML(root, c); err != nil {
				return err
			}
			record(root, audit.Record{Action: "saml.add", Resource: "/", Outcome: audit.Success,
				Principal: c.AddedBy, Kind: audit.KindHuman, Verified: true,
				Detail: map[string]string{"provider": c.Name, "entity": c.EntityID,
					"certs": fmt.Sprint(len(c.Certs)), "domains": strings.Join(c.Domains, ","),
					"required": fmt.Sprint(c.Required)}})
			return nil
		},
		Remove: func(name, by string) error {
			if err := removeSAML(root, name); err != nil {
				return err
			}
			record(root, audit.Record{Action: "saml.remove", Resource: "/", Outcome: audit.Success,
				Principal: by, Kind: audit.KindHuman, Verified: true,
				Detail: map[string]string{"provider": name}})
			return nil
		},
	}
	if srv.SaveTokens == nil {
		srv.SaveTokens = func(ts *auth.TokenStore) error { return saveTokens(root, ts) }
	}

	// The same content gates `quilzo publish` runs, built here because this is
	// the package that can reach the media library, the type registry, the
	// claim rules and the menus. See internal/gate for what the browser used
	// to publish that the command line refuses.
	srv.SiteAddress = func() string {
		c, err := loadConfig(root)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(c.Raw("site.base_url"))
	}
	srv.ForVisitors = func(draft string) (string, error) { return visitorsOf(root, s, draft) }
	srv.ContentGates = func(ref string) (*gate.Report, []gate.Finding, error) {
		return contentGates(root, s, ref, run.templates).Run()
	}

	srv.Locks = func() (*collab.Locks, error) { return loadLocks(root) }
	srv.ChangeLocks = func(change func(*collab.Locks) error) error { return changeLocks(root, change) }

	srv.Reload = func() (*auth.Policy, *auth.TokenStore, error) {
		pol, err := loadPolicy(root)
		if err != nil {
			return nil, nil, err
		}
		toks, err := loadTokens(root)
		if err != nil {
			return nil, nil, err
		}
		return pol, sh.gate(toks), nil
	}

	// Loopback by default. An editing interface that binds every interface the
	// moment someone runs it is how a development server ends up on the
	// internet, and the fix has to be a decision rather than a default.
	//
	// Who each request came from is decided once, here, for everything
	// behind: limits, placing a sign-in, the audit log (internal/clientip).
	//
	// Then the shield's guard, before anything else sees the request: a
	// blocked source is refused at the door.
	//
	// Inside the guard, the design is looked at before each request, so the
	// preview and the Design screen are of the design on disk (designWatch).
	//
	// And the security profile's gate, in front of the router: a screen of
	// a feature it switches off answers that it is off (profilecmd.go).
	httpSrv := &http.Server{Addr: run.addr,
		Handler: edge(root, "admin.trusted_proxy", sh.guard.Wrap(shield.Admin,
			dw.Wrap(profileGate(root, profile.AdminSurface, srv.Handler()))))}
	if run.desk != nil {
		// Only this computer reaches it (admin.Desk.Guard), and the shield
		// blocks nobody there.
		httpSrv.Handler = run.desk.Guard(edge(root, "admin.trusted_proxy",
			dw.Wrap(profileGate(root, profile.AdminSurface, srv.Handler()))))
	}
	hupCtx, stopHup := context.WithCancel(context.Background())
	defer stopHup()
	onHangup(hupCtx, "admin", dw.Reload)

	// A passkey belongs to a name, and a browser refuses an address as one,
	// so the loopback default is opened as localhost (adminAddress).
	//
	// Where admin.base_url says the admin is, it is opened there, as the
	// links that add a passkey are (enrolURL). The compose stack's admin
	// listens on 0.0.0.0:8080 inside its container and is reached through
	// its proxy at its admin.base_url, https://localhost:8443, and once an
	// admin on every interface was opened by name its log said to open
	// http://localhost:8080, which nothing publishes.
	if run.desk != nil {
		// It has read them all by now.
		go keepGoodAnd(root, false)
		return serveDesk(run.desk, httpSrv, srv)
	}
	browse, renamed := adminAddress(run.addr)
	base := strings.TrimSuffix(cfg.Raw("admin.base_url"), "/")
	if base != "" {
		browse, renamed = base, false
	}
	if run.said != nil {
		browse = run.said(browse)
	} else {
		sayServing(root, run.addr, browse, base != "", renamed)
	}
	if run.open {
		// After the address is printed and before the listener blocks. A
		// browser that arrives a moment early retries; one that never opens
		// costs nothing, because the address is on the line above.
		//
		// Not an error if it fails. Refusing to serve because a desktop could
		// not be found would break exactly the deployments that matter most —
		// a container, a machine over SSH, CI — none of which has one.
		if !admin.Open(browse) {
			fmt.Printf("  %snothing here knows how to open a browser; the "+
				"address is above%s\n", dim, reset)
		}
	}
	// Uploads, because this is the interface a file arrives through: a
	// recording added from the media screen is a request that takes as long
	// as the connection takes, and a deadline on it would refuse the
	// operation on exactly the slow link that needs longest. Only the routes
	// that take a file are given that: every other body, a sign-in's among
	// them, has what one has on the public site.
	//
	// A proxy in front, and this machine, are many visitors on one address,
	// so the share of connections one source may hold is not theirs.
	lim := listen.Uploads()
	lim.Files = admin.FileBody
	lim.Shared = sharedPeers(root, "admin.trusted_proxy")
	return lim.Serve(httpSrv)
}

// serverWork is what a server does by the clock while it runs: what is due to
// go goes, what is due to be published is, and agents start on what happens
// on the site. One person's own computer does deskWork instead.
func serverWork(upkeepCtx context.Context, root string, run adminRun) {
	// Retention. A form declares how long its submissions are kept and, until
	// this, nothing removed them: the ceiling was a sentence in a policy and
	// not a thing the program did. See internal/upkeep for why this sweeps
	// here. Scheduled publishing runs in this server too, on its own timer
	// below (runScheduler), because it fires to the second and this loop
	// wakes every quarter of an hour.
	//
	// The posture, rescanned on the same schedule, so a check that starts
	// failing is on the record (and with the security contact) rather than
	// waiting for somebody to open the Security screen.
	jobs := upkeepJobs(root, run.templates, postureJob(root, run.templates, posture.ServerFacts{AdminAddr: run.addr,
		PublicAddr: run.publicAddr, BehindProxy: run.behindProxy}))
	// The audit log out to a SIEM as it is written, on its own quicker
	// timer; how it is going is kept where status and posture read it, and
	// a failure is not written to the log it is failing to send.
	go upkeep.Run(upkeepCtx, StreamEvery, func(upkeep.Job, int, error) {}, streamJob(root))
	// A deposit somebody is paying shows within minutes of it, so it has a
	// quicker timer too. With none waited for it reads the calendar and asks
	// nobody anything.
	go upkeep.Run(upkeepCtx, DepositsEvery, func(_ upkeep.Job, _ int, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "  %sdeposits: %v%s\n", noteDim, err, noteReset)
		}
	}, depositsJob(root))
	go upkeep.Run(upkeepCtx, upkeep.Every, func(j upkeep.Job, n int, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "  %s%s: %v%s\n", noteDim, j.Name, err, noteReset)
			return
		}
		switch j.Name {
		case "retention":
			fmt.Printf("  %sretention: removed %s past the period their form "+
				"declares%s\n", dim, count(n, "submission"), reset)
		}
	}, jobs...)

	// Scheduled publishing, at its time, unless this deployment publishes
	// from a timer of its own. See runScheduler for why it is here and whose
	// authority each publish goes out on.
	go runScheduler(upkeepCtx, root, scheduler{
		templates: run.templates,
		on:        func() bool { return mustConfig(root).Bool("schedule.in_server") && !movedAway(root) },
		report: func(f firing, err error) {
			if err != nil {
				fmt.Fprintf(os.Stderr, "  %sscheduled publishing: %v%s\n", noteDim, err, noteReset)
				return
			}
			sayFiring(f)
		},
	})

	// Chatbots' agent actions (chatact.go): what visitors confirmed they
	// want a chatbot's agent to do, run on its sponsor's authority.
	go runChatActions(upkeepCtx, root, func(line string) { fmt.Printf("  %s%s%s\n", dim, line, reset) })

	// Agents started by what happens on the site and by their schedules
	// (agenttriggers.go): each on its sponsor's authority, checked when it
	// starts.
	go runTriggers(upkeepCtx, root, dispatcher{
		// And whoever booked or cancelled written to (letterscmd.go).
		booked:  lettersSoon(upkeepCtx, root, func(err error) { fmt.Fprintf(os.Stderr, "  %s%v%s\n", noteDim, err, noteReset) }),
		on:      func() bool { return mustConfig(root).Bool("agents.triggers") && !movedAway(root) },
		runner:  func() *Caller { return resolveCaller(root, flagToken) },
		workers: mustConfig(root).Int("agents.trigger_runs"),
		report: func(line string) {
			fmt.Printf("  %sagents: %s%s\n", dim, line, reset)
		},
		// And staff told what visitors are waiting on (staffnotice.go).
		noticeTypes: func() map[event.Type]bool { return noticeTypes(root) },
		notify: func(events []event.Event, held int) {
			if err := sendStaffNotice(root, events, held); err != nil {
				sayNoticeError(err)
			}
		},
		// And chatbots asked again what they could not answer, now the
		// page that answers it may be live (gapscmd.go).
		published: func(ctx context.Context) {
			// Embedded first, so the questions asked again below are
			// asked of chatbots that find passages by meaning too.
			if said := embedAfterPublish(ctx, root); said != "" {
				fmt.Printf("  %schatbots: %s%s\n", dim, said, reset)
			}
			if said := checkAllGaps(ctx, root); said != "" {
				fmt.Printf("  %schatbots: %s%s\n", dim, said, reset)
			}
			// And search engines told what changed (indexnow.go).
			if said := indexNowAfterPublish(ctx, root); said != "" {
				fmt.Printf("  %ssearch engines: %s%s\n", dim, said, reset)
			}
		},
	})
}

// sayServing says where `quilzo serve` listens and where to open it.
func sayServing(root, addr, browse string, said, renamed bool) {
	fmt.Printf("admin on http://%s\n", addr)
	if line := assumedProxy(root, "admin.trusted_proxy"); line != "" {
		fmt.Printf("  %s%s%s\n", dim, line, reset)
	}
	if said {
		fmt.Printf("  %sopen it as %s, its admin.base_url%s\n", dim, browse, reset)
	}
	if renamed {
		fmt.Printf("  %sopen it as %s: passkeys need a name, not an address%s\n", dim, browse, reset)
	}
	// People sign in with a passkey, two factors at once; somebody without
	// one is given a link that adds it. A token alone is one factor and
	// reaches only "Confirm it's you" (see mfa.go).
	fmt.Printf("  %ssign in with a passkey; somebody without one gets a link that adds it:%s\n", dim, reset)
	fmt.Printf("  %s    quilzo auth enrol NAME   (on a new store, quilzo init --admin NAME)%s\n", dim, reset)
}

// adminAddress is the address to open the admin at when it listens on addr,
// and whether that is not addr itself.
//
// A passkey belongs to a name, and a browser refuses an address as one: at
// http://127.0.0.1:8080 the admin answers every passkey ceremony with
// "passkeys need a domain name", and people sign in to it with a passkey.
// `serve --open` opened http://127.0.0.1:8080 all the same, on the line
// after the one that said to open it as localhost, and the README's
// Quickstart ended there. The same holds for ::1, and for an admin on every
// interface, seen from this machine, where the browser --open starts is.
//
// Only the addresses localhost is, though, and not every loopback address:
// a browser takes localhost to be 127.0.0.1 or ::1, so an admin on
// 127.0.0.2 opened as localhost was opened where nothing listens. That one
// is opened at its address, which answers, and refuses only the passkey.
func adminAddress(addr string) (string, bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr, false
	}
	ip := net.ParseIP(host)
	if host == "" || (ip != nil && (ip.IsUnspecified() || ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))) {
		return "http://localhost:" + port, true
	}
	return "http://" + addr, false
}

// sessionCaller is a person signed in to the admin, verified, with the
// limits of the credential their session was made from. They cap what the
// session may do on the command line's side exactly as they do there, so a
// read-only or reader-capped session decides nothing its credential could
// not, whatever its holder could do with another.
func sessionCaller(by admin.Actor) *Caller {
	return &Caller{Name: by.Name, Kind: audit.KindHuman, Verified: true,
		Role: by.Role, Scope: by.Scope, Limits: by.Limits}
}

// logPageHooks gives the admin's log page the log, to read, and the means to
// name the people in it that this store knows.
func logPageHooks(srv *admin.Server, root string, pol *auth.Policy, toks *auth.TokenStore) {
	srv.LoadAudit = func() ([]audit.Event, error) {
		return audit.Read(auditPath(root))
	}
	// The heads saved beside the log, which the page checks it against as
	// well as along its chain (admin.Server.SavedHeads).
	srv.SavedHeads = func() ([]audit.Head, error) { return savedHeads(root) }
	// Read through an index, so a view reads what was appended since the
	// last one rather than the whole log (audit.Index). One for each place
	// the log has been, because `auditlog dir` can move it while this runs.
	var indexes sync.Map
	srv.AuditIndex = func() *audit.Index {
		path := auditPath(root)
		if x, ok := indexes.Load(path); ok {
			return x.(*audit.Index)
		}
		x, _ := indexes.LoadOrStore(path, audit.NewIndex(path))
		return x.(*audit.Index)
	}
	// Forward matching only. The HMAC cannot be reversed; this computes the
	// pseudonym for each principal the store knows and compares, so somebody
	// the policy has never heard of stays opaque — which is itself worth
	// seeing on the page.
	//
	// One table for a view. Resolving opened the log for every pseudonym it
	// was asked about, reading the key, the host name and the end of the
	// file, and created the key where there was none; a view of a log that
	// visitors had written to asked about thousands of pseudonyms and took
	// seconds. The key is read once a view, each known person's handle is
	// computed once, and each pseudonym is then a lookup.
	srv.Resolver = func() func(string) string {
		names := knownHandles(root, pol, toks)
		return func(pseudonym string) string { return names[pseudonym] }
	}
	srv.ResolvePrincipal = func(pseudonym string) string { return srv.Resolver()(pseudonym) }
}

// knownHandles maps the handle each person this store knows has in its log
// to their name. Reading the key is all it does to the log; a log with no key
// yet has no handles to match.
func knownHandles(root string, pol *auth.Policy, toks *auth.TokenStore) map[string]string {
	key, err := atomicfile.Read(auditKeyPath(root))
	if err != nil {
		return nil
	}
	handle := func(id string) string { return audit.Pseudonym(key, id) }
	if len(key) == 0 {
		// A log kept without a key names people as they are (audit.New).
		handle = func(id string) string { return id }
	}
	names := map[string]string{}
	for _, t := range toks.Snapshot() {
		if t.Principal != "" {
			names[handle(t.Principal)] = t.Principal
		}
	}
	for _, name := range pol.Principals() {
		if name != "" {
			names[handle(name)] = name
		}
	}
	return names
}

// logHeadsHook tells the audit log screen who signs the log's heads, and
// where the keys that check them are.
//
// Asked on each visit, as `logd status` asks: whether the separation is in
// force, whether the writer signs with its key, and where the log is all
// change while the server runs. The writer under the reference compose can
// start after this process does, and a writer that cannot use its key goes
// on writing the log, so a page that read them once at start said the
// writer signed while every receipt failed, or said nothing of a writer
// that did sign.
func logHeadsHook(srv *admin.Server, root string) {
	srv.LogHeads = func() (bool, string, string) {
		byWriter, refused := headsSignedBy(root)
		return byWriter, headKeysPath(root), refused
	}
}

// waitingHook is the command line's list of what waits, for the admin's
// session, read from the store the server holds rather than one opened
// again for every page (reviewWaiting says why).
func waitingHook(root string, s *store.Store) func(admin.Actor, time.Time) ([]waitingItem, error) {
	return func(by admin.Actor, now time.Time) ([]waitingItem, error) {
		return waitingIn(root, s, sessionCaller(by), now)
	}
}

// upkeepJobs is everything the server does on its timer, around the
// posture scan it is given; tplDir is where the site's layouts are, for
// the jobs that render it.
func upkeepJobs(root, tplDir string, posture upkeep.Job) []upkeep.Job {
	jobs := []upkeep.Job{posture}
	if job, ok := retentionJob(root); ok {
		jobs = append(jobs, job)
	}
	// This binary against the Go vulnerability database, hourly, told to
	// the shield; and whether the binary is still itself.
	jobs = append(jobs, selfJob(root))
	// And an agent or app that keeps trying what it was refused.
	jobs = append(jobs, agentwatchJob(root))
	// And a backup a day, when backup.dir is set.
	jobs = append(jobs, backupJob(root, tplDir))
	// And the identity provider's security event stream asked, once a
	// day, to prove it still reaches here.
	jobs = append(jobs, signalsJob(root))
	// And the control tests a person approved, each when it is due.
	jobs = append(jobs, controlTestsJob(root))
	// And what agents remember, past its time.
	jobs = append(jobs, memoryJob(root))
	// And members' sessions and invitations, past theirs.
	jobs = append(jobs, membersJob(root))
	// And what the rules on agents' calls counted, past every window.
	jobs = append(jobs, callCountsJob(root))
	// Accounts people connected, renewed before they lapse unused.
	jobs = append(jobs, connectionsJob(root))
	// And the log's head offered to its witnesses, when it has any.
	jobs = append(jobs, witnessJob(root))
	// And each vendor's script the site keeps a copy of, against the
	// vendor's, once a day, while the site's scripts are on.
	jobs = append(jobs, vendorScriptsJob(root))
	// And each page with Buy buttons, fetched from the public address as a
	// visitor's browser gets it, against the page the site renders, once a
	// day, while the site takes payments.
	jobs = append(jobs, pageWatchJob(root, tplDir))
	// And deposits on bookings, before the letters that wait for them.
	jobs = append(jobs, depositsJob(root))
	// And the box for a voucher code, taken off the checkouts when the last
	// code there is to type in it has ended.
	jobs = append(jobs, vouchersJob(root))
	// And letters to customers, those that fall due by the clock.
	jobs = append(jobs, lettersJob(root))
	// And what the security modules registered, each from its own file
	// (cliModule.jobs).
	return append(jobs, moduleJobs(root)...)
}

// retentionJob sweeps submissions past the retention their form declares.
//
// Wired into both long-running servers. Either one alone is enough — Expire is
// idempotent and tolerates a submission another sweep has already taken — and
// running it in both is what makes the ceiling hold for an install that runs
// only the public site, or only the admin, which are both ordinary
// arrangements.
//
// It returns nothing to do rather than an error when this store has no forms,
// so a site without any is not a site printing a warning every quarter hour.
func retentionJob(root string) (upkeep.Job, bool) {
	st, err := openSubmissions(root)
	if err != nil {
		return upkeep.Job{}, false
	}
	var swept time.Time
	return upkeep.Job{
		Name: "retention",
		Do: func(now time.Time) (int, error) {
			// Once a day, what writes that were stopped left behind.
			if d := now.Sub(swept); d >= 24*time.Hour || d < 0 {
				atomicfile.Sweep(root, now)
				swept = now
			}
			// Conversations handed to a person, which carry their own
			// period from the assistant they came through.
			gone, herr := handoffStore(root).Expire(handoffKeep(root), now)
			if herr != nil {
				return gone, herr
			}
			// Who booked, a while after the appointment: the site's own
			// period, or the default when it no longer takes bookings.
			if book, berr := openBookings(root); berr == nil {
				keep := (&booking.Setup{}).Keep()
				if setup, _ := loadBookingSetup(root); setup != nil {
					keep = setup.Keep()
				}
				n, err := book.Expire(keep, now)
				gone += n
				if err != nil {
					return gone, err
				}
			}
			// Addresses that never said yes, a week after their last link.
			if list, nerr := openNewsletter(root); nerr == nil {
				n, err := list.Expire(now)
				gone += n
				if err != nil {
					return gone, err
				}
			}
			// Links that ask how it was, whether or not letters still go.
			links, rerr := saidStore(root).Expire(now)
			gone += links
			if rerr != nil {
				return gone, rerr
			}
			set, lerr := loadForms(root)
			if lerr != nil {
				return gone, nil
			}
			if set == nil {
				set = &form.Set{}
			}
			// What was sent to a form that is gone goes when that form said.
			others, err := st.ExpireOthers(set, func(ver string) *form.Form { return formSent(root, ver) }, now)
			gone += others + sweepUnreadable(root, now)
			if err != nil || len(set.Forms)+others == 0 {
				return gone, err
			}
			n, err := st.Expire(set, now)
			// What the public site's own sweep took, it may not say to the
			// runs that waited about it: that is the admin's to write.
			letGoOfAnswers(root, now)
			return n + gone, err
		},
	}, true
}

// dualHooks gives the admin the requests that wait for a second
// administrator, and the way to make one it has no part in.
//
// A function of its own, as approvalsHooks is, so a test can approve on
// People through the wiring the server really uses.
func dualHooks(root string) *admin.Dual {
	return &admin.Dual{Store: dualStore(root),
		Apply: func(r dual.Request, by string) (string, error) {
			// Where the head keys were, for a move of the audit log: whoever
			// approves it on Team is told which keys check what was signed
			// before it, as `quilzo pending approve` says (keysLeftBehind).
			// The screen said only that it was approved.
			oldKeys := headKeysPath(root)
			if err := applyDual(root, r, by); err != nil {
				return "", err
			}
			if r.Kind == dual.AuditLog {
				return keysLeftBehind(oldKeys, auditDir(root)), nil
			}
			return "", nil
		},
		// Recorded as every approval is, by the command line's approvals,
		// and checked by them before a credential approved on Team is
		// given there.
		Decide: func(d approval.Decision, person approval.Person, proof approval.Proof, by admin.Actor) (*approval.Decided, error) {
			m, err := approvalsAt(root, sessionCaller(by))
			if err != nil {
				return nil, err
			}
			return m.Decide(person, d, proof)
		},
		Holds: func(r dual.Request) error { return dualHolds(root, r) },
		// Raised access approved on Team is told as it is at the console.
		Raised: func(b auth.Binding, r dual.Request) { tellOfRaise(root, b, r) },
	}
}

// approvalsHooks gives the admin the approval policy and the proposals the
// command line and the machine interface read, from the same files.
//
// A function of its own, rather than built inline in cmdServe, so a test
// can put the browser's publish in front of the policy loader the server
// really uses: the browser published a model's draft that the other two
// surfaces refused, and only a test against this wiring would have said so.
func approvalsHooks(root string, s *store.Store) *admin.Approvals {
	return &admin.Approvals{
		Policy: func() (collab.Policy, error) { return loadApprovalPolicy(root) },
		Current: func() (*collab.Proposal, error) {
			prop, _, err := currentProposal(root, s)
			return prop, err
		},
		For: func(commit string) (*collab.Proposal, error) {
			prop, _, err := proposalFor(root, s, commit)
			return prop, err
		},
		Save: func(prop *collab.Proposal) error {
			return saveProposal(root, s, prop)
		},
		KindOf: func(principal string) string {
			return principalKind(root, principal)
		},
		Notify: func(prop *collab.Proposal) {
			notifyProposed(root, prop)
		},
		SecondPerson: func(prop collab.Proposal, by string) (bool, error) {
			// A person signed in to the admin, as sessionCaller makes one.
			return secondPersonForDraft(root, s, prop, &Caller{Name: by, Kind: audit.KindHuman, Verified: true})
		},
		// Recorded as every approval is, by the command line's approvals.
		Decide: func(d approval.Decision, person approval.Person, proof approval.Proof, by admin.Actor) (*approval.Decided, error) {
			m, err := approvalsAt(root, sessionCaller(by))
			if err != nil {
				return nil, err
			}
			return m.Decide(person, d, proof)
		},
	}
}
