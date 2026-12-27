// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/profile"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/site"
)

// The screen somebody sees first.
//
// # Why a checklist of real state rather than a tour
//
// The usual onboarding is a carousel of screenshots that says the same thing to
// everybody and is dismissed without being read. It cannot say anything true,
// because it does not know what is in the store — so the second screen somebody
// sees contradicts it, and the tour is the first thing in the product they
// learned to ignore.
//
// This reads the store instead. Every step is a question about *this*
// installation answered at request time: is there a page, is a type bound to
// it, has anything been published, is an agent declared, does anybody besides
// you hold a role. A step
// that is done says so and stays visible, because "what did I already do" is
// the question somebody coming back after a week actually has.
//
// # Why it explains what will refuse them
//
// The gates are the thing about this program that surprises people, and being
// surprised by a refusal is how somebody decides a tool is broken rather than
// careful. So the last section is the list of things that will stop a publish,
// stated before the first one happens.

// StartDismissedCookie records that somebody has finished with this screen.
//
// A cookie rather than a stored flag on the person, deliberately. Onboarding is
// a fact about a screen somebody has read, not a property of the content store,
// and putting it in the store would mean an editor's first-run state survives
// into a colleague's session on a shared account. The cost is that a new
// machine shows it again, which is the right failure: seeing the getting
// started screen once more is cheaper than never seeing it.
const StartDismissedCookie = "quilzo_started"

// step is one thing to do, and whether this store shows it done.
type step struct {
	Title string
	// For is the solutions the step belongs to (internal/profile), empty
	// for every installation; and Always is one shown as well where nobody
	// has said what the installation is for.
	For    []string
	Always bool
	// Body says what the step is for. Never what to click — a screen that
	// narrates its own buttons goes stale the moment one is renamed.
	Body string
	// Where is the screen that does it, and What names the link. Where is
	// empty for somebody that screen would refuse, who is told What it is
	// called and Who looks after it instead.
	Where string
	What  string
	Who   string
	// Done is read from the store at request time.
	Done bool
	// DoneNote states what was found, so a tick is evidence rather than a
	// claim. "3 pages" is checkable; a green tick is not.
	DoneNote string
}

// chosenSolutions is what this installation is for, by name, and none where
// nobody has said.
func (s *Server) chosenSolutions() []string {
	if s.SecurityProfile == nil || s.SecurityProfile.Chosen == nil {
		return nil
	}
	return s.SecurityProfile.Chosen()
}

// startState answers each step of what this installation is for against the
// store.
func (s *Server) startState(p principal) []step {
	chosen := s.chosenSolutions()
	pages := 0
	if got, err := site.PagesAt(s.Store, site.RefDraft); err == nil {
		pages = len(got)
	} else if got, err := site.PagesAt(s.Store, site.RefLive); err == nil {
		pages = len(got)
	}

	published := s.Store.GetRef(site.RefLive) != ""

	types := 0
	if s.Types != nil && s.Types.Load != nil {
		if st, err := s.Types.Load(); err == nil && st != nil {
			types = len(st.Registry.Types)
		}
	}

	// The agents this store declares. The screen introduced a content store
	// and its four steps never named an agent, on the first screen of what is
	// an agent platform, whose README declares and runs one before anything
	// else.
	agents := 0
	if s.Agents != nil && s.Agents.Load != nil {
		if declared, err := s.Agents.Load(); err == nil {
			agents = len(declared)
		}
	}

	// People other than whoever is looking, because "you have an account" is
	// not a step and counting yourself would tick it on a fresh store.
	others := 0
	if s.PolicyNow() != nil {
		for _, name := range s.PolicyNow().Principals() {
			if name != p.Name {
				others++
			}
		}
	}

	installed := 0
	if s.Features != nil && s.Features.Installed != nil {
		if got, err := s.Features.Installed(); err == nil {
			installed = len(got)
		}
	}

	routes := 0
	if s.Models != nil && s.Models.Load != nil {
		if cfg, _, _, err := s.Models.Load(); err == nil && cfg != nil {
			routes = len(cfg.Routes)
		}
	}

	// What the register holds, for an installation the security programme is
	// part of and a person who may read it.
	var requirements, sources, tests int
	if slices.Contains(chosen, profile.Security) && s.allows(p, auth.ActView, register.Area) {
		if ix, err := register.Open(s.Store).Index(); err == nil {
			requirements, sources, tests = len(ix.Rows(register.KindRequirement)), len(ix.Rows(register.KindSource)), len(ix.Rows(register.KindControlTest))
		}
	}

	web, agentic, programme := []string{profile.Websites}, []string{profile.Agents}, []string{profile.Security}
	all := []step{
		{
			For:   []string{profile.Websites, profile.Agents},
			Title: "Start from something ready made",
			Body: "A site from a sentence, a blog, events, or a first pair of " +
				"agents. Each is a package somebody reads before it is " +
				"installed and can take out again, so starting from one " +
				"commits nobody to it.",
			Where: "/make", What: "Make", Who: "an administrator",
			Done: installed > 0, DoneNote: counted(installed, "package", "packages"),
		},
		{
			For: web, Always: true,
			Title: "Write something",
			Body: "A page is fields, not markup. What it looks like is the " +
				"template's job, which is why the same page can be a web page, " +
				"a feed entry and an API response without being written three " +
				"times.",
			Where: "/", What: "Pages",
			Done: pages > 0, DoneNote: counted(pages, "page", "pages"),
		},
		{
			For: web, Always: true,
			Title: "Give it a shape",
			Body: "A content type says which fields a page must have and what " +
				"they may contain. Every surface checks it — the browser, the " +
				"command line and the agent interface — so content that is " +
				"wrong cannot be stored by going around this screen.",
			Where: "/types", What: "Types",
			Done: types > 0, DoneNote: counted(types, "type", "types"),
		},
		{
			For: web, Always: true,
			Title: "Publish it",
			Body: "Publishing moves one pointer. Nothing is overwritten and the " +
				"previous version is still addressable, so rolling back is the " +
				"pointer moving again rather than a restore from a backup.",
			Where: "/review", What: "Review and publish",
			Done: published, DoneNote: "live",
		},
		{
			For:   agentic,
			Title: "Give the agents a model",
			Body: "A route names a provider, a model and a daily budget, and the " +
				"key is named rather than typed here. It also says which " +
				"classes of data may go to it, so what is sent where is " +
				"decided before anything is sent.",
			Where: "/models", What: "Models", Who: "an administrator",
			Done: routes > 0, DoneNote: counted(routes, "route", "routes"),
		},
		{
			For: agentic, Always: true,
			Title: "Declare an agent",
			Body: "An agent is a declaration: what it may do, over what, on " +
				"what budget, and who answers for it. One gate enforces it on " +
				"every action and a person approves the actions that matter, " +
				"so an agent that reads somebody else's words still does only " +
				"what it declared.",
			Where: "/agents", What: "Agents", Who: "an administrator",
			Done: agents > 0, DoneNote: counted(agents, "agent", "agents"),
		},
		{
			For:   programme,
			Title: "Choose what the programme answers to",
			Body: "A framework's starter brings its requirements and a control " +
				"for each to make your own. Nothing in it says you meet " +
				"them: that is what the evidence is for.",
			Where: "/programme/requirements", What: "Requirements",
			Done: requirements > 0, DoneNote: counted(requirements, "requirement", "requirements"),
		},
		{
			For:   programme,
			Title: "Connect a source",
			Body: "What a connector reads for itself is worth more than what " +
				"somebody exports, and the record says which each fact was. " +
				"A source is read only, and what it may read is on its card.",
			Where: "/sources", What: "Sources",
			Done: sources > 0, DoneNote: counted(sources, "source", "sources"),
		},
		{
			For:   programme,
			Title: "Have a control tested",
			Body: "A test counts every member of a population against one rule, " +
				"and two people approve the exact query before it runs. Its " +
				"runs are the evidence an auditor's period is measured over.",
			Where: "/programme/controls", What: "Control tests",
			Done: tests > 0, DoneNote: counted(tests, "test", "tests"),
		},
		{
			Title: "Decide who else may do what",
			Body: "Four roles on a ladder: reader, author, publisher, admin. A " +
				"token can carry less than the person holding it and never " +
				"more, so a credential for a script is narrower than the " +
				"person who issued it.",
			Where: "/people", What: "Team", Who: "an administrator",
			Done: others > 0, DoneNote: counted(others, "other person", "other people"),
		},
	}
	var steps []step
	for _, st := range all {
		if len(st.For) == 0 || len(chosen) == 0 && st.Always ||
			slices.ContainsFunc(st.For, func(name string) bool { return slices.Contains(chosen, name) }) {
			steps = append(steps, st)
		}
	}
	// Each step links to its screen only for somebody who may open it. People
	// was linked for every reader, author and publisher this screen is for,
	// and refused each of them at the end of the link.
	for i := range steps {
		for _, d := range destinations {
			if d.Path == steps[i].Where && !s.opens(p, d.Key) {
				steps[i].Where = ""
			}
		}
	}
	return steps
}

// asksWhatFor is the solutions to choose from, for somebody who may say what
// this installation is for, while nobody has.
func (s *Server) asksWhatFor(p principal) []profile.Solution {
	if s.SecurityProfile == nil || s.SecurityProfile.SwitchSolution == nil || len(s.chosenSolutions()) > 0 || !s.allows(p, auth.ActGrant, "/") {
		return nil
	}
	return profile.Solutions()
}

// chosenTitles is what this installation is for, as it is called.
func (s *Server) chosenTitles() []string {
	var out []string
	for _, name := range s.chosenSolutions() {
		if sol, ok := profile.SolutionNamed(name); ok {
			out = append(out, sol.Title)
		}
	}
	return out
}

// counted renders "1 page" or "3 pages", so a completed step states what was
// found rather than only that something was.
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// gate is something that will refuse a publish, said before it does.
type gate struct {
	Name string
	What string
}

// gates is the list of refusals, in the order somebody meets them.
//
// Stated up front because a refusal nobody expected reads as a malfunction.
//
// Not every one of these can be overridden, and this used to say they all
// could — "the override exists for every one of these", which was true of
// accessibility and provenance and of nothing else. The seven checks about the
// content itself are unwaivable by design: internal/gate's whole argument is
// that one list is possible only because "every gate below either passes or
// refuses, on every surface, with no per-surface question about what an
// override means". Telling somebody an override exists for a gate that has
// none is how a refusal becomes a support conversation.
var gates = []gate{
	{"Accessibility", "The page is rendered and checked. A failure that makes " +
		"the page unusable for somebody stops the publish rather than warning " +
		"about it."},
	{"Content types", "A page bound to a type must satisfy it. The store is " +
		"append-only, so a page that is wrong stays addressable forever — it " +
		"is refused before it is written rather than fixed afterwards."},
	{"Provenance", "AI-generated content carries a machine-readable mark. " +
		"Publishing unmarked AI content is refused, because the EU AI Act " +
		"asks for the mark and a label people can read is not the same thing. " +
		"A page's mark has to cover its pictures too: one that says a person " +
		"wrote it while carrying a generated image is making a claim its own " +
		"library contradicts, and that refusal cannot be overridden because " +
		"the fix is one command."},
	{"Menus", "A menu entry pointing at a page that is not going live is " +
		"refused, naming the entry. A navigation link to nothing is a 404 " +
		"somebody finds later."},
	{"Approval", "Where dual authorisation is configured, an approval names " +
		"the content hash it agreed to — so editing the draft afterwards does " +
		"not carry the approval forward."},
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}

	steps := s.startState(p)
	done := 0
	for _, st := range steps {
		if st.Done {
			done++
		}
	}

	// The button names where it goes, which is where a sign-in lands
	// (startPath): it said "go to my pages" and went to Today, as it does
	// for everybody who has not chosen Pages.
	next := "Today"
	if startLabel(r) == "Pages" {
		next = "my pages"
	}
	s.render(w, r, "start.html", map[string]any{
		"Title": "Get started", "Principal": p, "Nav": "start",
		"Steps": steps, "Done": done, "Total": len(steps),
		// Asked of whoever may answer, until somebody has.
		"Solutions": s.asksWhatFor(p), "Runs": s.chosenTitles(),
		"Gates":     gates,
		"Dismissed": startDismissed(r),
		"Next":      next,
	})
}

// handleStartDone records that somebody is finished with this screen.
func (s *Server) handleStartDone(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	// Authenticated, because it sets a cookie on this origin and nothing
	// unauthenticated has a reason to.
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: StartDismissedCookie, Value: "1", Path: "/",
		MaxAge: 365 * 24 * 3600, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || s.behindTLSProxy(),
	})
	http.Redirect(w, r, startPath(r), http.StatusSeeOther)
}

// startDismissed reports whether this person has finished with the screen.
func startDismissed(r *http.Request) bool {
	c, err := r.Cookie(StartDismissedCookie)
	return err == nil && c.Value == "1"
}
