// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/find"
)

// The navigation, as data.
//
// It was markup — nineteen list items written out twice, once per orientation
// — and markup cannot answer the three questions now being asked of it: what
// order does this person want their tabs in, which of them may this person
// actually use, and where in the documentation is the page they are looking
// at explained.
//
// So it is a table. The table is the single place a destination exists: adding
// a screen means adding a row, and the row carries its group, the permission
// it needs, and its documentation anchor. Three tests read it — one checks
// every path is served, one checks every anchor exists in the documentation,
// and one checks nothing is in the mux that is not either here or written
// down as deliberately absent.

// destination is one place a person can go.
type destination struct {
	// Key identifies it in a stored order. Stable across renames of the label,
	// because a person's saved arrangement should survive us rewording a tab.
	Key   string
	Label string
	Path  string
	Group string
	// Doc is the documentation section that explains this screen. The footer
	// link on every page points at it, so "Help" means help with what you are
	// looking at rather than help in general.
	Doc string
	// Needs is the least permission that makes this screen useful. Somebody
	// without it does not see the entry.
	//
	// Hidden rather than shown-and-refused. A menu full of doors that answer
	// "you cannot do that here" teaches people to ignore the menu, and it also
	// tells a reader exactly which administrative screens exist to go asking
	// for. The refusal still happens at the handler — this is presentation,
	// never the control.
	Needs auth.Action
}

// groups are the sections, in their default order.
//
// Named for what somebody is doing rather than for how the code is arranged.
// The earlier attempt used Build / Publish / Trust / Administer, and "Trust"
// was the one nobody could place: it held provenance, the log and the security
// dashboard, which are three answers to "can I show somebody this is right" —
// so Assurance, which is the word the people who ask for it use.
var groups = []string{
	"Content",        // what you make
	"Release",        // how it goes out
	"Assurance",      // evidence that it is right
	"Protection",     // what Quilzo is doing to defend itself
	"Administration", // who may do what, and what this talks to
	"Reference",      // how any of it works
}

// destinations is every screen, in the default order.
//
// A label is the screen's name, the one its heading and its tab carry too.
// Chatbots opened a tab called Assistants, Connections a screen called
// Connected accounts and Log one called Audit log, so somebody following
// the menu, or a voice reading a screen's name, found a different one.
var destinations = []destination{
	// What is waiting and what is happening, for everybody who signs in;
	// where a sign-in lands unless somebody chose Pages.
	{"today", "Today", "/today", "Content", "today", auth.ActView},
	{"pages", "Pages", "/", "Content", "pages", auth.ActView},
	// Everything waiting for a person, from every part of the program, so
	// nothing waits unseen because it waited somewhere nobody opened.
	{"approvals", "Approvals", "/approvals", "Content", "agents", auth.ActView},
	{"make", "Make", "/make", "Content", "make", auth.ActInstall},
	// Beside the data it analyses: projects whose every number is linked
	// to the code that produced it.
	{"research", "Research", "/research", "Content", "research", auth.ActView},
	{"records", "Data", "/records", "Content", "types", auth.ActView},
	{"types", "Types", "/types", "Content", "types", auth.ActView},
	{"structure", "Structure", "/structure", "Content", "structure", auth.ActView},
	{"listings", "Listings", "/listings", "Content", "structure", auth.ActView},
	{"forms", "Forms", "/forms", "Content", "forms", auth.ActEditDraft},
	// Beside Forms, which also holds what visitors sent: who booked what,
	// and how the site takes bookings.
	{"bookings", "Bookings", "/bookings", "Content", "bookings", auth.ActEditDraft},
	// And who asked for the newsletter, with the issues sent to them.
	{"newsletter", "Newsletter", "/newsletter", "Content", "newsletter", auth.ActEditDraft},
	{"media", "Media", "/media", "Content", "media", auth.ActView},
	// Its own section rather than #templates. The template language and the
	// theme are different things, and the screen an operator opens to change
	// a colour was sending Help to the page explaining why there is no eval.
	{"design", "Design", "/design", "Content", "design", auth.ActEditDraft},
	{"sections", "Sections", "/sections", "Content", "pages", auth.ActEditDraft},
	// Beside the look and the sections: the code a template cannot be.
	{"scripts", "Scripts", "/scripts", "Content", "design", auth.ActEditDraft},
	{"languages", "Languages", "/languages", "Content", "languages", auth.ActView},
	{"assist", "Assistant", "/assist", "Content", "assistant", auth.ActUseModels},
	// How it goes about its work, beside it.
	{"skills", "Skills and rules", "/skills", "Content", "assistant", auth.ActView},
	// Beside Assistant, which drafts pages for the people editing them. This
	// is the other side: chatbots the site offers its visitors, answering
	// from what is published.
	{"assistants", "Chatbots", "/assistants", "Content", "chatbots", auth.ActView},
	// Next to the chatbots it is fed by: what a visitor asked a person.
	{"inbox", "Inbox", "/inbox", "Content", "chatbots", auth.ActEditDraft},
	// What members wrote, beside what visitors asked a person.
	{"boards", "Boards", "/boards", "Content", "members", auth.ActEditDraft},
	{"decisions", "Decisions", "/decisions", "Content", "assistant", auth.ActEditDraft},

	// With Review rather than with Content: a note is part of agreeing that
	// something is ready, which is what this group is about.
	{"notes", "Notes", "/notes", "Release", "publishing", auth.ActView},
	{"review", "Review", "/review", "Release", "publishing", auth.ActView},
	{"publishing", "Publishing", "/publishing", "Release", "publishing", auth.ActView},
	{"history", "History", "/history", "Release", "publishing", auth.ActView},
	// With Release: what happened to what went out.
	{"analytics", "Analytics", "/analytics", "Release", "growth", auth.ActEditDraft},
	{"experiments", "Experiments", "/experiments", "Release", "growth", auth.ActEditDraft},
	{"personalise", "Personalisation", "/personalise", "Release", "growth", auth.ActEditDraft},
	// Selling what the catalogue lists: turning it on, the links, and who
	// bought what, read from the provider.
	{"pay", "Payments", "/pay", "Release", "selling", auth.ActGrant},
	{"transfer", "Transfer", "/transfer", "Release", "transfer", auth.ActView},
	{"decentralised", "Permanent web", "/decentralised", "Release", "transfer", auth.ActView},

	{"provenance", "Provenance", "/provenance", "Assurance", "provenance", auth.ActView},
	// Reading, on guarded areas: see auth's guardedAreas.
	{"security", "Security", "/security", "Assurance", "security", auth.ActView},
	{"logs", "Audit log", "/logs", "Assurance", "logging", auth.ActView},

	// What Quilzo is doing to protect itself, the playbooks deciding it,
	// and who signed in from where. The queue a security team works from —
	// findings, cases, vulnerabilities, the estate — is in the SIEM that
	// reads this program's audit log as it is written.
	{"shield", "Shield", "/security/shield", "Protection", "shield", auth.ActGrant},
	{"signins", "Sign-ins", "/security/signins", "Protection", "signins", auth.ActGrant},

	{"agents", "Agents", "/agents", "Administration", "agents", auth.ActManageAgents},
	// Beside Agents: every agent, Quilzo's and other vendors', the apps and
	// tool servers and model routes, and who called what.
	{"fleet", "Fleet", "/fleet", "Administration", "fleet", auth.ActGrant},
	{"people", "People", "/people", "Administration", "people", auth.ActGrant},
	// The site's own accounts, beside the people who run it.
	{"members", "Members", "/members", "Administration", "members", auth.ActGrant},
	// Beside People: the same people, kept in step by the identity provider.
	{"provisioning", "Provisioning", "/provisioning", "Administration", "provisioning", auth.ActGrant},
	// Beside Provisioning: the identity provider that keeps people in step
	// is usually the one they sign in through.
	{"sso", "Single sign-on", "/sso", "Administration", "sso", auth.ActGrant},
	{"access", "Access", "/access", "Administration", "people", auth.ActGrant},
	// View, not grant: everybody manages their own passkeys, and a screen that
	// only administrators could open would be a second factor only
	// administrators could have.
	{"passkeys", "Passkeys", "/passkeys", "Administration", "passkeys", auth.ActView},
	// View, for the same reason: everybody sees and disconnects the apps
	// they connected to the agent interface.
	{"apps", "Connected apps", "/apps", "Administration", "agent-interface", auth.ActView},
	// Edit, because an author's agents are what act with what they
	// connect: their own accounts elsewhere, for agents acting for them.
	{"accounts", "Connections", "/connections", "Administration", "integrations", auth.ActEditDraft},
	// View, as with apps: everybody sees, and removes, what agents remember
	// about them.
	{"memory", "Memory", "/memory", "Administration", "memory", auth.ActView},
	{"integrations", "Integrations", "/integrations", "Administration", "integrations", auth.ActGrant},
	// Beside Integrations: both decide what this program talks to, and a
	// model route decides who receives what visitors typed.
	{"models", "Models", "/models", "Administration", "models", auth.ActGrant},
	{"settings", "Settings", "/settings", "Administration", "settings", auth.ActEditDraft},

	// Find is in Reference and not in Content, because it is about this
	// interface rather than about what is in it — and because the box in the
	// bar is how anybody will actually reach it. The row exists so the screen
	// is reachable on a narrow window, where the bar has no room for the box.
	{"find", "Find", "/find", "Reference", "start", auth.ActView},
	{"start", "Get started", "/start", "Reference", "start", auth.ActView},
	{"playground", "API playground", "/playground", "Reference", "api", auth.ActView},
	{"profile", "You", "/profile", "Reference", "start", auth.ActView},
}

// DocsBase is where the manual lives.
//
// It used to be compiled in: about 1,800 lines of Go describing every screen,
// served at /docs, with eight screenshots embedded in the binary. That made
// the documentation a release artefact — a wording fix waited for a build, and
// a screenshot went stale the moment a screen changed.
//
// It is now a site of its own, so it can be corrected the day somebody notices
// rather than the next time somebody ships. The cost is that the link target
// is no longer verifiable by compiling this program, which is what docSections
// below exists to hold on to.
const DocsBase = "https://quilzo.github.io/"

// docSections is every anchor the published manual carries.
//
// The contract with the site, written down on this side of it. When the manual
// was in this repository a test could read it and prove that the Help link on
// every screen landed on a section that existed; the manual is now in another
// repository and that proof is not available at compile time.
//
// So the list is declared, a test checks every screen against it, and the site
// checks its own pages against the same list in its CI. Neither half proves the
// other, but each one fails loudly on its own side, and the failure a reader
// actually suffers — Help landing on nothing — needs both halves to be wrong.
//
// A link that lands on a heading somebody renamed is worse than no link: the
// person following it concludes the feature was removed, which is the belief
// the documentation exists to correct.
var docSections = map[string]bool{
	// One page per screen, named by the destination table above.
	"agent-interface": true, "agents": true, "api": true, "assistant": true,
	"chatbots": true, "design": true, "fleet": true, "forms": true,
	"growth": true, "integrations": true, "languages": true, "logging": true, "make": true, "media": true, "members": true,
	"memory": true, "models": true, "pages": true, "passkeys": true, "people": true, "provenance": true,
	"provisioning": true, "publishing": true, "research": true, "security": true, "settings": true, "shield": true, "signins": true, "sso": true,
	"selling": true, "bookings": true, "newsletter": true, "start": true, "structure": true, "today": true, "transfer": true, "types": true,

	// Guides no screen owns, because they explain a concept or a surface
	// rather than a destination. Named individually so that one quietly
	// disappearing from the site is a change somebody made on purpose.
	"install": true, "concepts": true, "agent-limits": true, "agent-identity": true, "evals": true, "programs": true,
	"chatbot-safety": true, "a2a": true, "ai-evidence": true, "compliance": true, "isolated": true, "privacy": true,
	"collaboration": true, "licence": true,
}

// DocURL is the address of one guide in the manual. Each guide is a page
// of its own, at /SLUG/; the manual's home page sends a Help link from an
// older build, which used /#anchor, to the page that replaced the anchor.
func DocURL(page string) string {
	if page == "" {
		return DocsBase
	}
	return DocsBase + page + "/"
}

// docFor returns the documentation anchor for a screen key.
//
// Used by the footer on every page, so "Help" lands on the section about the
// thing in front of you. A key with no row returns the introduction, which is
// the right answer for a page that is not a navigation destination — the
// sign-in screen, a message, a conflict.
func docFor(navKey string) string {
	for _, d := range destinations {
		if d.Key == navKey {
			return d.Doc
		}
	}
	return "start"
}

// navGroup is a rendered section.
type navGroup struct {
	Name  string
	Items []navItem
	// HasCurrent is true when this group holds the screen being rendered, so
	// the template can open it and leave the rest closed.
	//
	// Server-side rather than a CSS trick or a stored preference. The group
	// you want open is the one you are in, and that is known here — which
	// means it is right on the first paint, with no flash and nothing to
	// remember. A stored open/closed state would be a preference that goes
	// stale the moment you navigate somewhere else.
	HasCurrent bool
	// Slug names the section's flyout on the rail; Icon and Short are how
	// the rail draws it. See icons.go.
	Slug, Icon, IconFilled, Short string
}

// navItem is a rendered entry.
type navItem struct {
	destination
	Current bool
	// Icon is the path of the screen's Material Symbol, and IconFilled the
	// same symbol filled, drawn for the current screen. See icons.go.
	Icon, IconFilled string
}

// navFor builds the navigation for one request.
//
// Three things decide it: what this person may do, the order they have chosen,
// and which screen they are on. All three are per-request, and none of them is
// cached — the alternative is a cache whose staleness is a permission.
func (s *Server) navigation(r *http.Request, p principal, current string) []navGroup {
	ordered := applyOrder(visibleTo(s, p), storedOrder(r))

	byGroup := map[string][]navItem{}
	hasCurrent := map[string]bool{}
	for _, d := range ordered {
		here := d.Key == current
		if here {
			hasCurrent[d.Group] = true
		}
		byGroup[d.Group] = append(byGroup[d.Group], navItem{
			destination: d, Current: here,
			Icon: iconFor(d.Key), IconFilled: filledFor(d.Key),
		})
	}
	out := make([]navGroup, 0, len(groups))
	for _, name := range groups {
		if items := byGroup[name]; len(items) > 0 {
			short := sectionShort[name]
			if short == "" {
				short = name
			}
			out = append(out, navGroup{
				Name: name, Items: items, HasCurrent: hasCurrent[name],
				Slug: sectionSlug(name), Icon: sectionPath[name], IconFilled: sectionFilled[name], Short: short,
			})
		}
	}
	return out
}

// NavOrderCookie holds a person's chosen arrangement.
const NavOrderCookie = "quilzo_nav_order"

// storedOrder reads the arrangement from the request.
//
// A cookie rather than a stored preference on the server, for the same reason
// the nav position is: this is a fact about a screen somebody is looking at,
// not a fact about the store. Two people sharing an account should not fight
// over it, and it must not survive into somebody else's session.
func storedOrder(r *http.Request) []string {
	c, err := r.Cookie(NavOrderCookie)
	if err != nil {
		return nil
	}
	raw, err := url.QueryUnescape(c.Value)
	if err != nil {
		return nil
	}
	var out []string
	for _, key := range strings.Split(raw, ",") {
		if key = strings.TrimSpace(key); key != "" {
			out = append(out, key)
		}
	}
	return out
}

// applyOrder sorts destinations by a stored arrangement.
//
// Anything the arrangement does not mention keeps its position relative to the
// others and goes last within its group. That is what makes a saved order
// survive a new screen being added: the arrangement is a preference about the
// screens somebody knew about, and a screen they have never seen should appear
// rather than be silently hidden by an old cookie.
func applyOrder(in []destination, order []string) []destination {
	if len(order) == 0 {
		return in
	}
	at := make(map[string]int, len(order))
	for i, key := range order {
		at[key] = i
	}
	out := append([]destination(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, oki := at[out[i].Key]
		pj, okj := at[out[j].Key]
		switch {
		case oki && okj:
			return pi < pj
		case oki:
			return true
		case okj:
			return false
		}
		return false // both unknown: keep the table's order
	})
	return out
}

// handleNavOrder moves one destination up or down.
//
// Buttons rather than dragging. WCAG 2.2 2.5.7 says no function may require a
// drag gesture, and this project's answer has always been that reordering is
// something you press or type — which is also faster, works on a phone, and
// works for somebody using only a keyboard.
func (s *Server) handleNavOrder(w http.ResponseWriter, r *http.Request) {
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

	// Start from what this person can see, in their current arrangement, so a
	// move is relative to what is in front of them rather than to a table they
	// have never seen.
	current := applyOrder(visibleTo(s, p), storedOrder(r))
	keys := make([]string, 0, len(current))
	for _, d := range current {
		keys = append(keys, d.Key)
	}

	switch {
	case r.FormValue("reset") != "":
		s.clearCookie(w, r, NavOrderCookie)
		http.Redirect(w, r, "/profile#arrangement", http.StatusSeeOther)
		return
	case r.FormValue("key") != "":
		keys = move(keys, r.FormValue("key"), r.FormValue("direction"))
	}
	// Back to the tab that moved, with its group open.
	back := "/profile#arrangement"
	if k := r.FormValue("key"); groupOf(k) != "" {
		back = "/profile?moved=" + url.QueryEscape(k) + "#tab-" + url.PathEscape(k)
	}

	http.SetCookie(w, &http.Cookie{
		Name: NavOrderCookie, Value: url.QueryEscape(strings.Join(keys, ",")),
		Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || s.behindTLSProxy(), MaxAge: 365 * 24 * 3600,
	})
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// move shifts one key one place, within its own group.
//
// Within the group, because the groups are the structure and a tab that could
// wander out of its section would leave somebody with Media under
// Administration wondering what they had done. Somebody who wants a different
// structure wants a different product, and this is a preference rather than a
// redesign.
func move(keys []string, key, direction string) []string {
	group := groupOf(key)
	if group == "" {
		return keys
	}
	// Positions of this group's members, in the current arrangement.
	var idx []int
	for i, k := range keys {
		if groupOf(k) == group {
			idx = append(idx, i)
		}
	}
	for n, i := range idx {
		if keys[i] != key {
			continue
		}
		var swap int
		switch direction {
		case "up":
			if n == 0 {
				return keys
			}
			swap = idx[n-1]
		case "down":
			if n == len(idx)-1 {
				return keys
			}
			swap = idx[n+1]
		default:
			return keys
		}
		keys[i], keys[swap] = keys[swap], keys[i]
		return keys
	}
	return keys
}

func groupOf(key string) string {
	for _, d := range destinations {
		if d.Key == key {
			return d.Group
		}
	}
	return ""
}

// screenAreas are the screens that belong to an area of the admin rather
// than to the site's content, and are shown to whoever holds that area. See
// auth.AreaSecurity: a whole-site role covers them all, so nothing changes
// for anybody granted on "/".
var screenAreas = map[string]string{
	"signins": auth.AreaSecurity, "shield": auth.AreaSecurity,
	"agents":   auth.AreaAgents,
	"records":  auth.AreaData,
	"security": auth.AreaCompliance, "logs": auth.AreaLog,
	"inbox": auth.AreaInbox, "boards": auth.AreaBoards,
}

// resource is what a screen's entry is checked against.
func (d destination) resource() string {
	if a, ok := screenAreas[d.Key]; ok {
		return a
	}
	return "/"
}

// underAnywhere are the screens that show part of their area to somebody
// granted that part: Data, to somebody who may read one collection, and
// Member records, to somebody who works on one.
var underAnywhere = map[string]bool{"records": true, "memberrecords": true}

// approver reports whether somebody may approve something that waits: on
// content, which is the site and what an agent's step would change, or on
// the agents or one of them. Approvals is their work screen, and it is in
// their menu and where their front door goes as well as in a reader's.
//
// Approvals asked only for reading the site, so somebody granted approve
// and nothing else signed in to a menu holding Today alone, and the front
// door sent them there too, while the screen they decide things on answered
// them at an address nothing in front of them led to. Not on another area:
// an administrator of the security area holds approve there, where nothing
// waits for it.
func approver(pol *auth.Policy, name string) bool {
	return pol.Anywhere(name, auth.ActApprove) || pol.AnywhereUnder(name, auth.ActApprove, auth.AreaAgents)
}

// visibleTo is the destinations a principal may use.
func visibleTo(s *Server, p principal) []destination {
	out := make([]destination, 0, len(destinations))
	for _, d := range destinations {
		if d.Key != "today" && s.Policy != nil && !s.Policy.Evaluate(p.Name, d.Needs, d.resource()).Allowed &&
			!(underAnywhere[d.Key] && s.Policy.AnywhereUnder(p.Name, d.Needs, d.resource())) &&
			!(d.Key == "approvals" && approver(s.Policy, p.Name)) {
			continue
		}
		// A screen of a feature the security profile switches off is
		// not offered: its address answers that it is off, and a menu of
		// such doors teaches people to ignore the menu.
		if s.SwitchedOff != nil && s.SwitchedOff(d.Path) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// opens is whether somebody may open the screen the menu calls key, asked as
// that screen asks it: the permission its entry needs, on the area it belongs
// to, and capped by the credential in hand. It is for a link in a screen's
// text, which goes only where the person reading it may go, and names the
// screen for everybody else.
//
// Agent activity linked an auditor to Agents, Security linked them to Shield
// and Sign-ins, and Get started linked every reader, author and publisher to
// People, and each refused them at the end of the link.
func (s *Server) opens(p principal, key string) bool {
	for _, d := range destinations {
		if d.Key == key {
			return s.allows(p, d.Needs, d.resource())
		}
	}
	return false
}

// clearCookie expires one of the preference cookies.
//
// A method rather than a free function only so it can ask the server whether
// Secure applies. A deletion is matched by name, path and domain rather than
// by attributes, so this is about the set of attributes staying identical
// across the two places a cookie is written and unwritten, not about the
// deletion itself needing protecting.
func (s *Server) clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || s.behindTLSProxy(),
	})
}

// Screens is the navigation, in the shape the finder takes.
//
// # Why the synonyms live here
//
// A destination's Label is what it is called; Also is what somebody looking
// for it would type. The two are different often enough to matter: nobody
// hunting for the translation screen searches "languages" first, and nobody
// looking for permissions searches "access".
//
// They sit beside the table rather than in the finder because they are a
// property of the screen. A finder holding its own list of other words for
// each screen is a second table that drifts from this one the first time
// something is renamed — and the symptom is a screen that stops being findable
// under the word everybody uses for it.
func Screens() []find.Destination {
	also := map[string][]string{
		"pages":         {"content", "article", "post", "page"},
		"records":       {"data", "row", "collection", "record"},
		"types":         {"schema", "field", "validation", "type"},
		"structure":     {"taxonomy", "term", "vocabulary", "menu", "navigation"},
		"listings":      {"query", "view", "filter", "list"},
		"forms":         {"submission", "contact", "enquiry", "retention"},
		"media":         {"image", "picture", "photo", "file", "upload", "video"},
		"design":        {"theme", "template", "layout", "colour", "color", "font", "css", "style", "dark mode", "light mode", "neon", "glow", "corner"},
		"sections":      {"block", "component", "section", "backdrop", "background", "background video", "hero"},
		"scripts":       {"script", "javascript", "js", "code", "widget", "tag", "embed", "calculator", "consent", "cookie"},
		"languages":     {"translation", "locale", "i18n", "language"},
		"assist":        {"ai", "assistant", "model", "llm", "chat", "conversation", "build", "undo", "point at it"},
		"notes":         {"note", "comment", "remark", "feedback", "review"},
		"review":        {"approval", "approve", "sign off"},
		"publishing":    {"environment", "staging", "promote", "schedule", "deploy"},
		"history":       {"commit", "log", "rollback", "revert", "version"},
		"transfer":      {"export", "import", "backup", "migrate"},
		"pay":           {"shop", "sell", "checkout", "stripe", "payment", "order", "buy", "price"},
		"decentralised": {"ipfs", "permanent", "cid"},
		"provenance":    {"ai", "source", "attribution", "c2pa", "credential"},
		"security":      {"scan", "posture", "vulnerability", "hardening"},
		"logs":          {"audit", "log", "event", "trail"},
		"agents":        {"agent", "mcp", "tool", "automation"},
		"people":        {"user", "account", "member", "staff", "invite"},
		"access": {"permission", "role", "grant", "token", "authorisation",
			"authorization"},
		"passkeys":     {"passkey", "webauthn", "2fa", "security key", "login"},
		"apps":         {"oauth", "mcp", "connected", "assistant", "claude", "chatgpt", "copilot", "agent interface"},
		"accounts":     {"google", "microsoft", "github", "calendar", "gmail", "oauth", "connect", "account"},
		"memory":       {"remember", "forget", "personal data", "privacy", "erase", "recall"},
		"fleet":        {"agent map", "shadow ai", "a2a", "registry", "inventory", "who called what"},
		"integrations": {"webhook", "siem", "extension"},
		"settings":     {"configuration", "config", "option", "preference"},
		"start":        {"help", "documentation", "docs", "guide", "getting started"},
		"playground":   {"api", "rest", "endpoint", "json"},
		"profile":      {"me", "my account", "sign out", "session"},
	}
	// A module's screens bring their other names with them (modules.go).
	for key, words := range moduleAlso {
		also[key] = words
	}
	out := make([]find.Destination, 0, len(destinations))
	for _, d := range destinations {
		out = append(out, find.Destination{
			Title: d.Label, Path: d.Path, Group: d.Group, Also: also[d.Key],
		})
	}
	return out
}

// crumb is the way up from a screen: the destination it is below.
type crumb struct {
	Label, Path string
}

// crumbFor is the destination the request is below, when it is below one:
// the one the screen names as its section, or else the one whose address
// the request's begins with. Nothing on a destination itself, which is
// already where the way up would go, and nothing that this person's menu
// does not show them -- a way up to a refusal is not a way up.
func (s *Server) crumbFor(r *http.Request, p principal, navKey string) (crumb, bool) {
	path := r.URL.Path
	var best destination
	for _, d := range visibleTo(s, p) {
		if navKey != "" {
			if d.Key == navKey {
				best = d
				break
			}
			continue
		}
		if d.Path != "/" && strings.HasPrefix(path, d.Path+"/") && len(d.Path) > len(best.Path) {
			best = d
		}
	}
	if best.Path == "" || best.Path == path {
		return crumb{}, false
	}
	return crumb{Label: best.Label, Path: best.Path}, true
}

// wayBack is the link at the foot of a message: what the handler named,
// or the form the message answers came from, or the section the screen is
// in, or the person's start.
//
// It was "Back to pages" whatever the message was about, so a refusal on
// Agents, a failed note on a record or an error in Settings each sent
// somebody to the page list: the second place the owner found this
// interface taking them to Pages from somewhere else.
func wayBack(r *http.Request, data map[string]any) crumb {
	// The form's own record of where it was, which every form posting
	// somewhere other than its own screen carries (theme.go). Read only if
	// the handler already parsed the body: reading it here would consume a
	// body some handler streams.
	if r.Method == http.MethodPost && r.PostForm != nil {
		if back := r.PostForm.Get("back"); back != "" {
			if u, err := url.Parse(back); err == nil && u.Scheme == "" && u.Host == "" && u.Opaque == "" {
				if to := safeLocalPath(u.Path, u.RawQuery); isLocalURL(to) {
					return crumb{Label: "where you were", Path: to}
				}
			}
		}
	}
	if c, ok := data["Crumb"].(crumb); ok {
		return c
	}
	return crumb{Label: startLabel(r), Path: startPath(r)}
}
