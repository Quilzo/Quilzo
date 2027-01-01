// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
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
	// Beside is the key of the screen this one is a tab of. The menu has one
	// entry for a subject; its other screens are tabs across the top, at the
	// addresses they always had. Empty for a subject's own first screen.
	Beside string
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

// groups are the five places, in order.
//
// There were six sections and some fifty-five entries, which is a list to
// read, not a menu. Five names answer the question somebody arrives with:
// make something, look at what it keeps, see who may use it, see what
// happened, change how it works.
var groups = []string{
	"Build",    // the app: what it says, looks like and does by itself
	"Data",     // what it keeps, and what people sent it
	"People",   // who runs it, who uses it, who wrote to it
	"Activity", // what waits, what happened, and whether it is right
	"Settings", // how it works, what it talks to, and you
}

// destinations is every screen, in the default order.
//
// A label is the screen's name, the one its heading and its tab carry too.
// Chatbots opened a tab called Assistants, Connections a screen called
// Connected accounts and Log one called Audit log, so somebody following
// the menu, or a voice reading a screen's name, found a different one.
//
// A place opens on its first screen, so the order here is what comes first.
var destinations = []destination{
	{"assist", "Assistant", "/assist", "Build", "", "assistant", auth.ActUseModels},
	{"skills", "Skills and rules", "/skills", "Build", "assist", "assistant", auth.ActView},
	{"research", "Research", "/research", "Build", "assist", "research", auth.ActView},
	{"decisions", "Decisions", "/decisions", "Build", "assist", "assistant", auth.ActEditDraft},
	{"make", "Make", "/make", "Build", "assist", "make", auth.ActInstall},

	{"change", "Change a page", "/change", "Build", "", "pages", auth.ActEditDraft},
	{"pages", "Pages", "/", "Build", "", "pages", auth.ActView},
	{"sections", "Sections", "/sections", "Build", "pages", "pages", auth.ActEditDraft},
	{"structure", "Structure", "/structure", "Build", "pages", "structure", auth.ActView},
	{"listings", "Listings", "/listings", "Build", "pages", "structure", auth.ActView},
	{"languages", "Languages", "/languages", "Build", "pages", "languages", auth.ActView},

	{"design", "Design", "/design", "Build", "", "design", auth.ActEditDraft},
	{"scripts", "Scripts", "/scripts", "Build", "design", "design", auth.ActEditDraft},

	{"media", "Media", "/media", "Build", "", "media", auth.ActView},

	// What the app does by itself: work it is given, and what answers its
	// visitors from what is published.
	{"agents", "Jobs", "/agents", "Build", "", "agents", auth.ActManageAgents},
	{"assistants", "Chatbots", "/assistants", "Build", "agents", "chatbots", auth.ActView},

	{"publishing", "Publishing", "/publishing", "Build", "", "publishing", auth.ActView},
	{"online", "Put it online", "/online", "Build", "publishing", "publishing", auth.ActGrant},
	{"review", "Review", "/review", "Build", "publishing", "publishing", auth.ActView},
	{"notes", "Notes", "/notes", "Build", "publishing", "publishing", auth.ActView},
	{"history", "History", "/history", "Build", "publishing", "publishing", auth.ActView},
	{"transfer", "Transfer", "/transfer", "Build", "publishing", "transfer", auth.ActView},
	{"decentralised", "Permanent web", "/decentralised", "Build", "publishing", "transfer", auth.ActView},

	{"records", "Records", "/records", "Data", "", "types", auth.ActView},
	{"types", "Types", "/types", "Data", "records", "types", auth.ActView},
	{"forms", "Forms", "/forms", "Data", "", "forms", auth.ActEditDraft},
	{"bookings", "Bookings", "/bookings", "Data", "forms", "bookings", auth.ActEditDraft},
	{"letters", "Letters", "/letters", "Data", "forms", "customers", auth.ActEditDraft},
	{"reviews", "Reviews", "/reviews", "Data", "forms", "customers", auth.ActView},
	{"newsletter", "Newsletter", "/newsletter", "Data", "forms", "newsletter", auth.ActEditDraft},
	{"pay", "Payments", "/pay", "Data", "", "selling", auth.ActGrant},

	{"people", "Team", "/people", "People", "", "people", auth.ActGrant},
	{"access", "Access", "/access", "People", "people", "people", auth.ActGrant},
	{"sso", "Single sign-on", "/sso", "People", "people", "sso", auth.ActGrant},
	{"provisioning", "Provisioning", "/provisioning", "People", "people", "provisioning", auth.ActGrant},
	{"inbox", "Inbox", "/inbox", "People", "", "customers", auth.ActEditDraft},
	{"members", "Members", "/members", "People", "", "members", auth.ActGrant},
	{"boards", "Boards", "/boards", "People", "members", "members", auth.ActEditDraft},

	// What is waiting and what is happening, for everybody who signs in;
	// where a sign-in lands unless somebody chose Pages.
	{"today", "Today", "/today", "Activity", "", "today", auth.ActView},
	// Everything waiting for a person, from every part of the program, so
	// nothing waits unseen because it waited somewhere nobody opened.
	{"approvals", "Approvals", "/approvals", "Activity", "today", "agents", auth.ActView},
	{"analytics", "Analytics", "/analytics", "Activity", "", "growth", auth.ActEditDraft},
	{"found", "Get found", "/found", "Activity", "analytics", "found", auth.ActView},
	{"links", "Links", "/links", "Activity", "analytics", "found", auth.ActEditDraft},
	{"experiments", "Experiments", "/experiments", "Activity", "analytics", "growth", auth.ActEditDraft},
	{"personalise", "Personalisation", "/personalise", "Activity", "analytics", "growth", auth.ActEditDraft},
	{"logs", "Audit log", "/logs", "Activity", "", "logging", auth.ActView},
	{"provenance", "Provenance", "/provenance", "Activity", "logs", "provenance", auth.ActView},
	// Reading, on guarded areas: see auth's guardedAreas. The queue a
	// security team works from is in the SIEM that reads this program's
	// audit log as it is written.
	{"security", "Security", "/security", "Activity", "", "security", auth.ActView},
	{"shield", "Shield", "/security/shield", "Activity", "security", "shield", auth.ActGrant},
	{"signins", "Sign-ins", "/security/signins", "Activity", "security", "signins", auth.ActGrant},

	{"settings", "All settings", "/settings", "Settings", "", "settings", auth.ActEditDraft},
	{"mail", "Mail", "/mail", "Settings", "settings", "customers", auth.ActGrant},
	// Edit, because an author's agents are what act with what they
	// connect: their own accounts elsewhere, for agents acting for them.
	{"accounts", "Connections", "/connections", "Settings", "", "integrations", auth.ActEditDraft},
	{"integrations", "Integrations", "/integrations", "Settings", "accounts", "integrations", auth.ActGrant},
	{"models", "Models", "/models", "Settings", "", "models", auth.ActGrant},
	// View, not grant: everybody manages their own passkeys, sees and
	// disconnects the apps they connected, and sees and removes what agents
	// remember about them.
	{"profile", "You", "/profile", "Settings", "", "start", auth.ActView},
	{"passkeys", "Passkeys", "/passkeys", "Settings", "profile", "passkeys", auth.ActView},
	{"apps", "Connected apps", "/apps", "Settings", "profile", "agent-interface", auth.ActView},
	{"memory", "Memory", "/memory", "Settings", "profile", "memory", auth.ActView},
	{"start", "Get started", "/start", "Settings", "", "start", auth.ActView},
	{"playground", "API playground", "/playground", "Settings", "start", "api", auth.ActView},
	{"find", "Find", "/find", "Settings", "start", "start", auth.ActView},
}

// builtIn is how many of them are the program's own; the rest are what its
// modules brought (modules.go).
var builtIn = len(destinations)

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
	"chatbots": true, "customers": true, "design": true, "forms": true, "found": true,
	"growth": true, "integrations": true, "languages": true, "logging": true, "make": true, "media": true, "members": true,
	"memory": true, "models": true, "pages": true, "passkeys": true, "people": true, "provenance": true,
	"provisioning": true, "publishing": true, "research": true, "security": true, "settings": true, "shield": true, "signins": true, "sso": true,
	"selling": true, "bookings": true, "newsletter": true, "start": true, "structure": true, "today": true, "transfer": true, "types": true,

	// Guides no screen owns, because they explain a concept or a surface
	// rather than a destination. Named individually so that one quietly
	// disappearing from the site is a change somebody made on purpose.
	"install": true, "concepts": true, "agent-limits": true, "agent-identity": true, "evals": true, "programs": true,
	"chatbot-safety": true, "a2a": true, "ai-evidence": true, "compliance": true, "isolated": true, "privacy": true,
	"licence": true,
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

// navGroup is a rendered place.
type navGroup struct {
	Name string
	// Path is where the place opens: the first of its screens this person
	// may use, so choosing a place is one press and not two.
	Path  string
	Items []navItem
	// HasCurrent is true when this place holds the screen being rendered, so
	// the template can open it and leave the rest closed.
	//
	// Server-side rather than a CSS trick or a stored preference. The place
	// you want open is the one you are in, and that is known here — which
	// means it is right on the first paint, with no flash and nothing to
	// remember.
	HasCurrent bool
	// Slug names the place's flyout on the rail; Icon is how the menu and
	// the rail draw it. See icons.go.
	Slug, Icon, IconFilled string
}

// navItem is a rendered entry: a subject in the menu, or one of its tabs.
type navItem struct {
	destination
	// Current is this very screen; Within is another tab of this entry.
	Current, Within bool
	// Icon is the path of the screen's Material Symbol, and IconFilled the
	// same symbol filled, drawn for the current screen. See icons.go.
	Icon, IconFilled string
	// Tabs is the subject's screens, itself first, when there are several.
	Tabs []navItem
}

// Others is the tabs an entry does not name, for the script that goes to
// any screen by its name: it offers what the menu holds and no more.
func (n navItem) Others() string {
	out := [][2]string{}
	for i, t := range n.Tabs {
		if i > 0 {
			out = append(out, [2]string{t.Label, t.Path})
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// subject is one entry of the menu and the screens beside it.
type subject struct {
	// Key is the subject's own, whichever of its screens somebody may open,
	// so an arrangement survives a grant that adds or takes away its first.
	Key     string
	Screens []destination
}

// subjectsOf gathers screens under their subjects, in the order each first
// appears, with the screen a subject is named after first.
func subjectsOf(in []destination) []subject {
	var out []subject
	at := map[string]int{}
	for _, d := range in {
		key := d.Beside
		if key == "" {
			key = d.Key
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, subject{Key: key})
		}
		if d.Key == key {
			out[i].Screens = slices.Insert(out[i].Screens, 0, d)
			continue
		}
		out[i].Screens = append(out[i].Screens, d)
	}
	return out
}

// navigation builds the menu for one request.
//
// Three things decide it: what this person may do, the order they have chosen,
// and which screen they are on. All three are per-request, and none of them is
// cached — the alternative is a cache whose staleness is a permission.
func (s *Server) navigation(r *http.Request, p principal, current string) []navGroup {
	by := map[string]*navGroup{}
	for _, sub := range applyOrder(subjectsOf(visibleTo(s, p)), storedOrder(r)) {
		first := sub.Screens[0]
		g := by[first.Group]
		if g == nil {
			g = &navGroup{Name: first.Group, Path: first.Path, Slug: sectionSlug(first.Group),
				Icon: sectionPath[first.Group], IconFilled: sectionFilled[first.Group]}
			if s.Desk != nil {
				g.Icon, g.IconFilled = iconFor(deskIcons[first.Group]), filledFor(deskIcons[first.Group])
			}
			by[first.Group] = g
		}
		item := navItem{destination: first, Current: first.Key == current,
			Icon: iconFor(first.Key), IconFilled: filledFor(first.Key)}
		if icon := deskIcons[first.Key]; s.Desk != nil && icon != "" {
			item.Icon, item.IconFilled = iconFor(icon), filledFor(icon)
		}
		if len(sub.Screens) > 1 {
			for _, d := range sub.Screens {
				here := d.Key == current
				item.Within = item.Within || here && !item.Current
				item.Tabs = append(item.Tabs, navItem{destination: d, Current: here})
			}
		}
		g.HasCurrent = g.HasCurrent || item.Current || item.Within
		g.Items = append(g.Items, item)
	}
	places := groups
	if s.Desk != nil {
		places = deskPlaces
	}
	out := make([]navGroup, 0, len(places))
	for _, name := range places {
		if g := by[name]; g != nil {
			out = append(out, *g)
		}
	}
	return out
}

// tabsOf is the entry the screen at path is a tab of, or nil: a screen below
// one has the way up instead, and one alone in its subject needs neither.
func tabsOf(menu []navGroup, path string) *navItem {
	for _, g := range menu {
		for i, it := range g.Items {
			for _, t := range it.Tabs {
				if t.Current && t.Path == path {
					return &g.Items[i]
				}
			}
		}
	}
	return nil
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

// applyOrder sorts the menu's entries by a stored arrangement.
//
// Anything the arrangement does not mention keeps its position relative to the
// others and goes last within its place. That is what makes a saved order
// survive a new screen being added: the arrangement is a preference about the
// screens somebody knew about, and a screen they have never seen should appear
// rather than be silently hidden by an old cookie.
func applyOrder(in []subject, order []string) []subject {
	if len(order) == 0 {
		return in
	}
	at := make(map[string]int, len(order))
	for i, key := range order {
		at[key] = i
	}
	sort.SliceStable(in, func(i, j int) bool {
		pi, oki := at[in[i].Key]
		pj, okj := at[in[j].Key]
		if oki && okj {
			return pi < pj
		}
		return oki && !okj // both unknown: keep the table's order
	})
	return in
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
	current := applyOrder(subjectsOf(visibleTo(s, p)), storedOrder(r))
	keys := make([]string, 0, len(current))
	for _, sub := range current {
		keys = append(keys, sub.Key)
	}

	switch {
	case r.FormValue("reset") != "":
		s.clearCookie(w, r, NavOrderCookie)
		http.Redirect(w, r, "/profile#arrangement", http.StatusSeeOther)
		return
	case r.FormValue("key") != "":
		keys = move(keys, r.FormValue("key"), r.FormValue("direction"))
	}
	// Back to the entry that moved, with its place open.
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

// move shifts one key one place, within its own group: the five places are
// the structure, and the order within them is a preference.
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
	table := destinations
	if s.Desk != nil {
		table = deskDestinations()
	}
	empty := s.Desk != nil && s.nothingMade()
	out := make([]destination, 0, len(table))
	for _, d := range table {
		// Before there is a web app, what is done with one leads to nothing.
		if empty && !deskBefore[d.Key] {
			continue
		}
		if d.Key != "today" && s.PolicyNow() != nil && !s.PolicyNow().Evaluate(p.Name, d.Needs, d.resource()).Allowed &&
			!(underAnywhere[d.Key] && s.PolicyNow().AnywhereUnder(p.Name, d.Needs, d.resource())) &&
			!(d.Key == "approvals" && approver(s.PolicyNow(), p.Name)) {
			continue
		}
		if d.Key == "online" && s.Online == nil && s.PagesOnline == nil {
			continue
		}
		// Where it is online already there is nothing to put there.
		if d.Key == "online" && s.Online != nil && s.Online.Used != nil {
			d.Label = "Online"
		}
		// A list is begun by asking for it, so without one and without an
		// assistant to ask, this led to nothing.
		if s.Desk != nil && d.Key == "records" && !s.hasLists() && !s.hasModel(p) {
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
	if s.Desk != nil {
		return slices.ContainsFunc(deskDestinations(), func(d destination) bool { return d.Key == key })
	}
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
		"change": {"edit", "undo", "heading", "words", "picture", "photo", "move", "button", "add a part", "text",
			"phone number", "opening hours", "touch", "drag"},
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
		"pay":           {"shop", "sell", "checkout", "stripe", "payment", "order", "buy", "price", "deposit", "vouchers", "discounts", "gift vouchers", "products"},
		"make":          {"products", "shop", "spreadsheets", "excel", "website", "build", "feature", "app"},
		"bookings":      {"appointments", "deposits", "calendar", "reserve", "services", "diary", "times"},
		"found":         {"opening hours", "holidays", "closed", "address", "phone number", "google", "map", "business"},
		"links":         {"posters", "qr codes", "codes", "flyers", "print"},
		"decentralised": {"ipfs", "permanent", "cid"},
		"provenance":    {"ai", "source", "attribution", "c2pa", "credential"},
		"security":      {"scan", "posture", "vulnerability", "hardening"},
		"logs":          {"audit", "log", "event", "trail"},
		"agents":        {"agent", "mcp", "tool", "automation"},
		"people":        {"people", "user", "account", "member", "staff", "invite"},
		"access": {"permission", "role", "grant", "token", "authorisation",
			"authorization"},
		"passkeys":     {"passkey", "webauthn", "2fa", "security key", "login"},
		"apps":         {"oauth", "mcp", "connected", "assistant", "claude", "chatgpt", "copilot", "agent interface"},
		"accounts":     {"google", "microsoft", "github", "calendar", "gmail", "oauth", "connect", "account"},
		"memory":       {"remember", "forget", "personal data", "privacy", "erase", "recall"},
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
