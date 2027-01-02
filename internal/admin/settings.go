// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/ical"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/site"
)

// Configuration in the admin.
//
// Twenty-five settings that decide how every other control behaves, and until
// now the only way to see or change one was a terminal. An operator evaluating
// this could not tell what it was configured to do.
//
// The screen has to carry the thing that makes the configuration model work,
// or it becomes a plain form and the model is lost: a setting weaker than its
// default is allowed, needs a reason, and is reported until it is put back.
// That is the whole design — nothing is forbidden and nothing is quiet — and a
// form that either refused the change or accepted it silently would be
// implementing a different product.

// Settings is what the host supplies so the admin can read and write the
// configuration without knowing where it is stored.
type Settings struct {
	Load func() (*config.Config, error)
	Save func(*config.Config) error
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Reading these needs the permission to write, not merely to read.
	//
	// The reason to show them at all is that somebody whose write was refused
	// has to be able to find out which limit refused it. That argument covers
	// an author and stops there: a reader never writes, so there is no
	// refusal to explain to them, and the list does say which security
	// controls this deployment has relaxed — which is a small target list for
	// the lowest-privileged account in the building.
	//
	// Changing one still needs more than this; the save handler is gated
	// separately and a weakening also needs a recorded reason.
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Settings == nil || s.Settings.Load == nil {
		s.render(w, r, "settings.html", map[string]any{
			"Title": "All settings", "Principal": p, "Nav": "settings",
			"Unavailable": "this server was started without the configuration",
		})
		return
	}
	cfg, err := s.Settings.Load()
	if err != nil {
		s.render(w, r, "settings.html", map[string]any{
			"Title": "All settings", "Principal": p, "Nav": "settings",
			"Unavailable": err.Error(),
		})
		return
	}

	// Grouped and counted, so each group can be a disclosure that says what
	// is inside it before you open it.
	//
	// Nineteen groups, eighty-nine editable rows, every one expanded, and
	// each row its own form with its own button. Nobody reads eighty-nine
	// rows. The two counts are what makes closing them safe: a summary saying
	// "12 settings, 2 changed" tells you whether to look, and a group holding
	// something weaker than its default opens itself rather than waiting to
	// be found.
	type group struct {
		Name        string
		Label       string
		Items       []config.Effective
		Changed     int
		HasWeaker   bool
		Interesting bool
	}
	var groups []group
	byName := map[string]int{}
	for _, e := range cfg.Effectives() {
		g, _, _ := strings.Cut(e.Setting.Key, ".")
		i, seen := byName[g]
		if !seen {
			groups = append(groups, group{Name: g, Label: settingGroupLabel(g)})
			i = len(groups) - 1
			byName[g] = i
		}
		groups[i].Items = append(groups[i].Items, e)
		if e.Overriden {
			groups[i].Changed++
		}
		if e.Weaker {
			groups[i].HasWeaker = true
		}
	}
	msg, problem := r.URL.Query().Get("m"), r.URL.Query().Get("e")
	for i := range groups {
		// Open when something in here is weaker than its default, or when the
		// message that brought you back names a key in this group — landing
		// on a confirmation whose subject is inside a closed section is worse
		// than no confirmation, and on a refusal worse still.
		named := false
		for _, e := range groups[i].Items {
			if said := msg + "\n" + problem; strings.Contains(said, e.Setting.Key) {
				named = true
				break
			}
		}
		groups[i].Interesting = groups[i].HasWeaker || named
	}

	// The count of approvals that applies, beside a setting that says less
	// (dual.AppliesAbove): the larger of the setting and approval.json
	// applies, and the screen said two while five applied.
	var applies map[string]string
	if s.Approvals != nil && s.Approvals.Policy != nil {
		if pol, err := s.Approvals.Policy(); err == nil {
			applies = dual.AppliesAbove(cfg, pol.Required, pol.RequiredHumans)
		}
	}

	var card *answersCard
	if s.Desk != nil {
		c := s.answersFor(p, "settings", freshNow{none: true})
		card = &c
	}
	s.render(w, r, "settings.html", map[string]any{
		"Title": "All settings", "Principal": p, "Nav": "settings", "ReadsAssurance": s.readsAssurance(p),
		"Groups": groups, "Weakened": cfg.Weakened(), "Applies": applies,
		"Message":  msg,
		"Error":    problem,
		"CanWrite": s.PolicyNow().Evaluate(p.Name, auth.ActGrant, "/").Allowed,
		"Days":     int(config.MaxAcceptance.Hours() / 24),
		// What the configured accent does, beside it: whether it is the
		// links' and buttons' colour, in which scheme, and why not.
		"BrandAccent": Brand{Colour: cfg.Raw("admin.brand.colour")}.AccentNote(),
		"Few":         deskFew(cfg.Raw),
		// What one person decides about what people send (answers.go).
		"Card": card, "To": "settings", "Reach": s.reached(), "CanLet": s.Answers != nil && s.Answers.Let != nil,
	})
}

func (s *Server) handleSettingSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Settings == nil {
		http.Error(w, "no configuration", http.StatusNotFound)
		return
	}
	key := strings.TrimSpace(r.FormValue("key"))
	value := strings.TrimSpace(r.FormValue("value"))
	reason := strings.TrimSpace(r.FormValue("reason"))
	if s.Desk != nil && !slices.ContainsFunc(deskSettings, func(d deskSetting) bool { return d.Key == key }) {
		s.settingsProblem(w, r, "That is not one of the settings here.")
		return
	}

	if s.Desk != nil {
		// On one line, as a page prints it. With no name at all every page
		// was headed "quilzo site", and the screen said that it was saved.
		value = strings.Join(strings.Fields(plaintext.Clean(value)), " ")
		if key == "site.name" && (value == "" || len([]rune(value)) > feature.MaxSiteName) {
			s.settingsProblem(w, r, fmt.Sprintf("Your web app needs a name, of at most %d letters. People see it at the top of every page.", feature.MaxSiteName))
			return
		}
	}

	if s.Desk != nil && key == "site.timezone" {
		// A city as people write it. They were told to choose from a list,
		// and there was none.
		if value = ical.ClockOf(value); value == "" {
			s.settingsProblem(w, r, "No clock is called that. Write a large city near you, such as Kathmandu or London, or choose one from the list.")
			return
		}
	}

	cfg, err := s.Settings.Load()
	if err != nil {
		s.settingsProblem(w, r, err.Error())
		return
	}
	before := cfg.Raw(key)
	if was, sent := r.Form["was"]; s.Desk != nil && sent && before != was[0] && before != value {
		// Two windows are open, and this one still had the old words.
		s.settingsProblem(w, r, fmt.Sprintf("This was changed in another window in the meantime, to “%s”. What you wrote here is not saved: “%s”. If you want yours, write it once more and press Save.", before, value))
		return
	}
	// Weaker than the default, or fewer approvers than now, waits for a
	// second administrator; going back to the default can be the second.
	if st, ok := config.Lookup(key); ok {
		value = st.Canonical(value)
	}
	next := value
	if r.FormValue("reset") == "1" {
		if st, ok := config.Lookup(key); ok {
			next = st.Default
		}
	}
	second, why := dual.SettingNeedsSecond(cfg, key, next)

	if r.FormValue("reset") == "1" {
		if err := cfg.Unset(key); err != nil {
			s.settingsProblem(w, r, err.Error())
			return
		}
	} else if err := cfg.Set(key, value, reason, p.Name); err != nil {
		// The acceptance path is surfaced rather than flattened into "invalid".
		// A refusal that does not say a reason would make this work is a
		// refusal somebody reads as "you cannot", which is not what it means.
		var below *config.ErrBelowPolicy
		if errors.As(err, &below) {
			if below.Floor.Broken != "" {
				s.settingsProblem(w, r, key+" is held by the organisation's policy, which cannot be read, so it is not changed until the policy is repaired")
				return
			}
			s.settingsProblem(w, r, key+" = "+value+" is below the organisation's policy: "+below.Floor.Param+
				" is "+below.Floor.Declared+". It may be stricter, never weaker; changing the policy is on the Organisation policy screen and takes two administrators")
			return
		}
		var need *config.ErrNeedsAcceptance
		if asAcceptance(err, &need) {
			s.settingsProblem(w, r, need.Why+
				" — supply a reason to make this change")
			return
		}
		if s.Desk != nil {
			s.settingsProblem(w, r, strings.TrimPrefix(err.Error(), key+": "))
			return
		}
		s.settingsProblem(w, r, err.Error())
		return
	}
	if second {
		apply, msg, err := s.proposeSecond(p, dual.Setting, fmt.Sprintf("set %s to %s: %s", key, next, why),
			dual.SettingChange{Key: key, Value: next, Reason: reason}, reason)
		if err != nil {
			s.settingsProblem(w, r, err.Error())
			return
		}
		if !apply {
			s.settingsBack(w, r, msg+" Requests are on the Team screen.")
			return
		}
	}
	if err := s.Settings.Save(cfg); err != nil {
		s.settingsProblem(w, r, err.Error())
		return
	}
	detail := map[string]string{
		"setting": key, "from": before, "to": cfg.Raw(key), "by": p.Name,
	}
	if reason != "" {
		detail["accepted_risk"] = reason
	}
	s.audit("config.set", "/", detail)
	// As the table under it says it, not as the file holds it.
	saved := "Saved."
	if s.Desk != nil && key == "site.name" {
		saved += s.stillCalled(before, cfg.Raw(key))
	}
	if s.Desk != nil && s.pagesNow().Site != "" {
		// No publishing comes of it, and only publishing sends by itself.
		saved += " People online see it once you send the changes, under Put it online."
	}
	s.settingsBack(w, r, s.says(key+" is now "+cfg.Shown(key), saved))
}

// stillCalled says on which pages the name from before stands written. It is
// in their words, which are the person's own and may mean it, so they are not
// changed for them: but a web app that was renamed still said the old name in
// large letters on its first page, and nobody told its owner.
func (s *Server) stillCalled(before, now string) string {
	if before == "" || strings.Contains(strings.ToLower(now), strings.ToLower(before)) {
		return ""
	}
	pages, err := pagesAtOrNone(s, cmp.Or(s.Store.GetRef(site.RefDraft), s.Store.GetRef(site.RefLive)))
	if err != nil {
		return ""
	}
	var on []string
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		if saysName(pages[name], before) {
			on = append(on, "“"+s.called(name)+"”")
		}
	}
	switch {
	case len(on) == 0:
		return ""
	case len(on) > 4:
		on = append(on[:3], fmt.Sprintf("%d more", len(on)-3))
	}
	return fmt.Sprintf(" The name from before, “%s”, still stands in the words of %s. Change it there under Change it by hand.", before, listed(on))
}

// saysName is whether a name stands in the words of a page, by itself and not
// as a piece of a longer word. Not every language has a space after a name:
// Nepali writes "in Momo Ghar" as one word with it.
func saysName(v any, name string) bool {
	switch v := v.(type) {
	case string:
		for rest := v; ; {
			i := strings.Index(rest, name)
			if i < 0 {
				return false
			}
			before, _ := utf8.DecodeLastRuneInString(rest[:i])
			after, _ := utf8.DecodeRuneInString(rest[i+len(name):])
			if !spaced(before) && !spaced(after) {
				return true
			}
			rest = rest[i+len(name):]
		}
	case []any:
		return slices.ContainsFunc(v, func(e any) bool { return saysName(e, name) })
	case map[string]any:
		for _, e := range v {
			if saysName(e, name) {
				return true
			}
		}
	}
	return false
}

// spaced is a letter of a language that puts a space between its words.
func spaced(r rune) bool { return unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic) }

func (s *Server) settingsBack(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/settings?m="+urlQueryEscape(msg), http.StatusSeeOther)
}

// settingsProblem goes back to Settings with a refusal, said as one rather
// than in the notice a change that was made is said in.
func (s *Server) settingsProblem(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/settings?e="+urlQueryEscape(msg), http.StatusSeeOther)
}

func asAcceptance(err error, target **config.ErrNeedsAcceptance) bool {
	e, ok := err.(*config.ErrNeedsAcceptance)
	if ok {
		*target = e
	}
	return ok
}

// secureCookie reports whether a cookie this response sets may be marked
// Secure.
//
// It was `r.TLS != nil` at every one of the eight places this program sets a
// cookie. That is correct when this process terminates TLS itself, and false
// in the deployment almost everybody actually has: a reverse proxy speaking
// HTTPS to the browser and plain HTTP to this. The session cookie carries the
// API token, so without Secure a browser will send a working credential over
// a plain-HTTP request to the same host — one mixed-content link, or one
// downgraded request, and it is in clear.
//
// Read from configuration rather than from a header. The header that would
// answer this is X-Forwarded-Proto and anybody can write it; internal/httpsig
// already refuses to trust it and says why. Trusting it here to decide whether
// a credential may travel in clear would be the same mistake with a worse
// consequence, so the deployment states once what it is.
//
// Off by default, because the admin is on loopback by default and a Secure
// cookie over plain HTTP is dropped by the browser — which would stop sign-in
// working rather than make anything safer.
func (s *Server) secureCookie(r *http.Request) bool {
	return r.TLS != nil || s.behindTLSProxy()
}

// behindTLSProxy reports whether the deployment says TLS is terminated in
// front of this process.
//
// Split from secureCookie so the `r.TLS != nil` half stays written out at each
// cookie rather than disappearing into a call.
//
// That is for a reader, and it is also for CodeQL. Replacing
// `Secure: r.TLS != nil` with `Secure: s.secureCookie(r)` raised nine new
// go/cookie-secure-not-set alerts, because the analysis can follow the
// comparison and cannot follow a method. The code was more correct and looked
// less correct, and nine medium alerts nobody can act on is how a security
// report stops being read. Keeping the comparison at the call site and the
// configuration behind a method costs one line each and leaves both readers
// able to check it.
//
// And with no `return false` in it. The query reports a cookie when a false
// written in the source can reach Secure, and the two early returns this had
// for "no settings" did, through the || at every call site — so all thirteen
// cookies were reported anyway, as setting Secure to false outright. The
// answer is the same either way: no configuration, or one that cannot be
// read, is not a deployment that said it is behind TLS.
func (s *Server) behindTLSProxy() bool {
	var cfg *config.Config
	if s.Settings != nil && s.Settings.Load != nil {
		if c, err := s.Settings.Load(); err == nil {
			cfg = c
		}
	}
	return cfg != nil && cfg.Bool("admin.behind_tls_proxy")
}

// sessionMax is how long a sign-in to the admin lasts (session.max), and
// DefaultSessionTTL when the server was started without the configuration.
func (s *Server) sessionMax() time.Duration {
	if s.Settings != nil && s.Settings.Load != nil {
		if cfg, err := s.Settings.Load(); err == nil && cfg != nil {
			if d := cfg.Dur("session.max"); d > 0 {
				return d
			}
		}
	}
	return DefaultSessionTTL
}

// DefaultIdle is session.idle's default, for a server with no settings.
const DefaultIdle = time.Hour

// sessionIdle is how long the admin may go unused before a session ends
// (session.idle).
func (s *Server) sessionIdle() time.Duration {
	if s.Settings != nil && s.Settings.Load != nil {
		if cfg, err := s.Settings.Load(); err == nil && cfg != nil {
			if d := cfg.Dur("session.idle"); d > 0 {
				return d
			}
		}
	}
	return DefaultIdle
}

// idleFor is how long name may leave the admin unused: session.idle, and
// no more than auth.PrivilegedIdle for anybody who can grant access
// anywhere.
func (s *Server) idleFor(name string) time.Duration { return s.idleUnder(s.PolicyNow(), name) }

// idleUnder is idleFor under the access rules pol, for a door that reads
// the rules as they are stored rather than the copy a screen's refresh
// keeps in s.Policy (IdleEnded).
func (s *Server) idleUnder(pol *auth.Policy, name string) time.Duration {
	idle := s.sessionIdle()
	if idle > auth.PrivilegedIdle && pol != nil {
		if need, _ := auth.Needs(auth.ActGrant); pol.Highest(name).AtLeast(need) {
			return auth.PrivilegedIdle
		}
	}
	return idle
}

// settingGroupLabel names a settings group in words.
//
// The groups are the first segment of each key, so the headings on this screen
// were `auth`, `token`, `api`, `publish`, `review`, `site`, `admin`, `marking`,
// `approval`, `passkey`, `network`, `security`, `licence`, `fediverse`,
// `crawl`, `share`, `telemetry`, `media`, `ext` — nineteen identifiers, three
// of which (auth, passkey, security) a person cannot pre-sort mentally without
// opening all three.
//
// A key is still shown on every row, so nothing is hidden by naming the
// section after what it is for. An unknown group falls back to its own key
// rather than to a guess, which is the honest answer for a group added later.
func settingGroupLabel(key string) string {
	switch key {
	case "access":
		return "Reviewing access"
	case "backup":
		return "Backups"
	case "auth":
		return "Signing in"
	case "agent":
		return "Agents and their models"
	case "models":
		return "Models for agents built elsewhere"
	case "deciders":
		return "Deciders deciding alone"
	case "meeting":
		return "Meetings and their minutes"
	case "today":
		return "The first screen after signing in"
	case "cell":
		return "Desktop cells"
	case "passkey":
		return "Passkeys"
	case "signin":
		return "Risky sign-ins"
	case "siem":
		return "The audit log, streamed to a SIEM"
	case "token":
		return "API tokens"
	case "api":
		return "Content API"
	case "publish":
		return "Publishing"
	case "compliance":
		return "What the law asks of publishing"
	case "schedule":
		return "Scheduled publishing"
	case "notify":
		return "Telling staff what visitors are waiting on"
	case "review":
		return "Review and approval"
	case "approval":
		return "Approval policy"
	case "site":
		return "The published site"
	case "app":
		return "The installed app"
	case "admin":
		return "This interface"
	case "marking":
		return "Classification marking"
	case "network":
		return "Outbound network"
	case "security":
		return "Security posture"
	case "licence":
		return "Content licensing"
	case "fediverse":
		return "Federation"
	case "crawl":
		return "Crawlers and AI"
	case "ucp":
		return "Shopping agents"
	case "share":
		return "Share target"
	case "media":
		return "Media"
	case "ext":
		return "Extensions"
	case "content":
		return "Content"
	case "session":
		return "Admin sessions"
	case "sso":
		return "Single sign-on"
	case "chatbot":
		return "Chatbots"
	case "agents":
		return "Agents"
	case "ai":
		return "AI systems that run elsewhere"
	case "model":
		return "The model in use"
	case "browser":
		return "Agents' browser"
	case "a2a":
		return "Other vendors' agents (A2A)"
	case "mcp":
		return "Agent interface (MCP)"
	case "guardrail":
		return "Guardrails"
	}
	return key
}
