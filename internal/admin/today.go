// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/shield"
	"github.com/quilzo/quilzo/internal/site"
)

// Today: the first screen after signing in.
//
// What somebody needs first is what is waiting for them, and then what
// happened in the parts of the store they work in. So the screen is a fixed
// frame in that order, the same every day, and nothing on it is generated:
// a page a model lays out at sign-in is slow, different each time, hard to
// read with a screen reader, and a place for what the model read to speak.
// Chat as the first screen was tried at scale and people asked for their
// tools back; people find their way faster in a screen they can learn than
// in one that rearranges itself, and that they arrange themselves when they
// want to.
//
// Each part is shown by the same grant check as the menu, so nobody sees a
// count for a screen they cannot open, and every figure is a link to the
// records it counts. Somebody who would rather start where they always did
// chooses Pages, and Today stays in the menu.

// StartCookie holds where somebody starts after signing in. Absent means
// Today.
const StartCookie = "quilzo_start"

// startPath is where a sign-in lands.
func startPath(r *http.Request) string {
	if atDesk(r) {
		return deskBuild.Path
	}
	if c, err := r.Cookie(StartCookie); err == nil && c.Value == "pages" {
		return "/"
	}
	return "/today"
}

// todayWaitingShown is how many waiting items Today lists before pointing
// at Approvals for the rest.
const todayWaitingShown = 7

// todayLine is one figure and where its records are.
type todayLine struct {
	N          int
	Text, Href string
	// Warn marks a figure that is about something going wrong.
	Warn bool
}

func (s *Server) handleToday(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	now := time.Now().UTC()

	waiting := s.waitingItems(p, now)
	slices.SortStableFunc(waiting, func(a, b approvalItem) int {
		if a.Expired != b.Expired {
			// One asked too long ago to agree to is cleared first, so it
			// stops holding its run.
			if a.Expired {
				return -1
			}
			return 1
		}
		if d := slices.Index(commitsOrder, a.Commits) - slices.Index(commitsOrder, b.Commits); d != 0 {
			return d
		}
		return a.Since.Compare(b.Since)
	})
	all, total := waiting, len(waiting)
	if len(waiting) > todayWaitingShown {
		waiting = waiting[:todayWaitingShown]
	}

	visible := map[string]bool{}
	for _, d := range visibleTo(s, p) {
		visible[d.Key] = true
	}
	var lines []todayLine
	add := func(n int, one, many, href string, warn bool) {
		if n == 0 {
			return
		}
		text := many
		if n == 1 {
			text = one
		}
		lines = append(lines, todayLine{N: n, Text: text, Href: href, Warn: warn})
	}
	if visible["bookings"] {
		today, tomorrow := s.bookedSoon(now)
		add(today, "Booking still to come today", "Bookings still to come today", "/bookings", false)
		add(tomorrow, "Booking tomorrow", "Bookings tomorrow", "/bookings", false)
	}
	if visible["review"] {
		add(s.unpublishedFor(p), "Page changed in the draft and not published", "Pages changed in the draft and not published", "/review", false)
	}
	if visible["agents"] && s.Agents != nil && s.Agents.Runs != nil {
		if runs, err := s.Agents.Runs(""); err == nil {
			done, wrong, going, doubt := 0, 0, 0, 0
			for _, rec := range runs {
				if rec.Eval != "" || now.Sub(rec.Started) > 24*time.Hour {
					continue
				}
				switch rec.OutcomeAt(now) {
				case "complete":
					done++
				case "failed", "refused", "interrupted", "stopped":
					wrong++
				case "in doubt":
					doubt++
				case agent.Running:
					going++
				}
			}
			add(going, "Agent run going now", "Agent runs going now", "/agents", false)
			add(done, "Agent run finished in the last day", "Agent runs finished in the last day", "/agents", false)
			add(wrong, "Agent run failed, was refused or stopped in the last day", "Agent runs failed, were refused or stopped in the last day", "/agents", true)
			add(doubt, "Agent run in the last day sent something that got no answer, so it may have been done",
				"Agent runs in the last day sent something that got no answer, so it may have been done", "/agents", true)
		}
	}
	// How the controls of the security programme stand, where it has any;
	// what somebody has to decide about it is in the list above.
	if visible["programme-posture"] && s.Store != nil {
		if ix, err := register.Open(s.Store).Index(); err == nil {
			c := register.CoverageOf(ix.Stands())
			add(c.Failing, "Control failing", "Controls failing", "/programme/posture", true)
			add(c.NoEvidence, "Control with no evidence", "Controls with no evidence", "/programme/posture", false)
		}
	}
	// What an evaluation earned holds only on the model it measured, and
	// nothing measures an agent again by itself, since that spends on the
	// model: an agent left unmeasured after its model changed acts at
	// propose with nobody told why it started asking.
	if visible["agents"] && s.Evals != nil && s.Evals.Due != nil && s.Agents != nil && s.Agents.Load != nil {
		if set, err := s.Agents.Load(); err == nil {
			n := 0
			for name := range set {
				if s.Evals.Due(name) != "" {
					n++
				}
			}
			add(n, "Agent to measure again: another model drives it now",
				"Agents to measure again: other models drive them now", "/agents/evals", true)
		}
	}
	// What a decider decided alone and was drawn for a person to look at
	// again: a re-check left waiting is dropped after a while, and with it
	// the one check of what it decides that does not choose its cases.
	if visible["decisions"] && s.mayUse(p, auth.ActPublish, "/") && s.Deciders != nil &&
		s.Deciders.Load != nil && s.Deciders.Rechecks != nil {
		if set, err := s.Deciders.Load(); err == nil {
			n := 0
			for _, d := range set.Deciders {
				rs, _ := s.Deciders.Rechecks(d.Name)
				for _, r := range rs {
					if !r.Done() {
						n++
					}
				}
			}
			add(n, "Decider answer to re-check", "Decider answers to re-check", "/decisions", false)
		}
	}
	// Money somebody is owed.
	if visible["bookings"] && s.Bookings != nil && s.Bookings.Unsettled != nil {
		if list, err := s.Bookings.Unsettled(); err == nil {
			n := 0
			for _, b := range list {
				n += b.When.ToGiveBack()
			}
			add(n, "Deposit to give back", "Deposits to give back", "/bookings", true)
		}
	}
	// The person's own connected accounts that stop working within the
	// week, or have: said here, before a post an agent makes with one
	// fails, rather than after.
	if visible["accounts"] && s.Connections != nil && s.Connections.Mine != nil {
		if mine, err := s.Connections.Mine(p.Name); err == nil {
			n := 0
			for _, a := range mine {
				if a.Lapsing(now) {
					n++
				}
			}
			add(n, "Connected account to connect again within a week", "Connected accounts to connect again within a week",
				"/connections", true)
		}
	}
	// Raised access in force (quilzo auth elevate): to whoever administers
	// people, every one; to the person raised, their own, and that a
	// session begun before it was approved does not carry it.
	if s.PolicyNow() != nil {
		raised := s.PolicyNow().RaisedNow(now)
		if visible["people"] {
			// People, not grants: somebody raised on two paths is one.
			who := map[string]bool{}
			for _, b := range raised {
				who[auth.PersonKey(b.Principal)] = true
			}
			add(len(who), "Person with access raised for a time, in force now",
				"People with access raised for a time, in force now", "/people", true)
		} else {
			mine := 0
			for _, b := range raised {
				if auth.SamePerson(b.Principal, p.Name) {
					mine++
				}
			}
			add(mine, "Raised access of yours in force; it ends by itself, and a session begun before it does not carry it: sign in again to use it",
				"Raised access of yours in force; each ends by itself, and a session begun before them does not carry them: sign in again to use them",
				"/signin?next=/today", false)
		}
	}
	// What Quilzo is doing to protect itself, and who has to prove it is
	// them before they can do anything.
	if visible["shield"] && s.ShieldAdmin != nil && s.ShieldAdmin.Root != "" {
		if st, err := shield.Load(s.ShieldAdmin.Root); err == nil {
			add(len(st.Active(now)), "Protection in force, put on by the shield or a person",
				"Protections in force, put on by the shield or people", "/security/shield", true)
		}
	}
	if visible["signins"] && s.TokensNow() != nil {
		n := 0
		for _, t := range s.TokensNow().Snapshot() {
			if t.StepUp != "" && !t.Revoked && (t.ExpiresAt == 0 || now.Unix() < t.ExpiresAt) {
				n++
			}
		}
		add(n, "Sign-in waiting to confirm it is its person", "Sign-ins waiting to confirm they are their person", "/security/signins", true)
	}

	var answer *shownView
	if a := s.lastAsked(p); a != nil {
		v := s.drawView(p, "", a.Title, a.Question, a.Cards, now)
		v.Notes, v.Problem = a.Notes, a.Problem
		answer = &v
	}
	var views []shownView
	canKeep := s.Ask != nil && s.Ask.Load != nil && s.Ask.Save != nil
	if canKeep {
		kept, _ := s.Ask.Load(p.Name)
		for _, v := range kept {
			views = append(views, s.drawView(p, v.ID, v.Title, v.Question, v.Cards, now))
		}
	}

	// People who wait for an answer stand with what waits for a decision. They
	// were a figure further down, counted without those who wrote through a
	// form, under a heading that said nothing was waiting.
	people, facts := 0, lines
	if visible["inbox"] {
		if people = s.peopleWaiting(p, now); people > 0 {
			facts = append([]todayLine{{N: people, Text: plural2(people, "Person waiting for a reply", "People waiting for a reply"), Href: "/inbox"}}, lines...)
		}
	}

	s.render(w, r, "today.html", map[string]any{
		"Glance":  s.glance(p, visible, now),
		"Next":    s.nextFor(p),
		"Message": r.URL.Query().Get("m"),
		"CanAsk":  s.askAllowed(p), "Answer": answer, "Views": views, "CanKeep": canKeep,
		"Title": "Today", "Nav": "today", "Principal": p,
		"Waiting": waiting, "WaitingTotal": total + people, "People": people, "MoreWaiting": total - len(waiting),
		"Brief": s.briefFor(p, briefFacts(all, facts, now), now, r.Header.Get(liveHeader) == ""),
		"Lines": lines, "StartsHere": startPath(r) == "/today",
		// Starting on Pages is offered only to somebody who may open it. It
		// was offered to everybody, so an approver could choose to start on
		// a screen that refuses them, and every screen's way up became a
		// link called Pages that sent them back to Approvals.
		"OpensPages": visible["pages"],
		"Date":       now.Format("Monday 2 January"),
	})
}

// peopleWaiting is how many wait for a reply in the Inbox: those who wrote
// through a form, and visitors who asked a chatbot for a person.
func (s *Server) peopleWaiting(p principal, now time.Time) int {
	if s.Inbox == nil {
		return 0
	}
	wrote, _, _ := s.enquiryRows(p, now)
	n := len(wrote)
	if s.Inbox.List != nil {
		all, _ := s.Inbox.List()
		for _, c := range all {
			if c.Waiting() {
				n++
			}
		}
	}
	return n
}

// bookedSoon is how many bookings are still to come today, and how many
// tomorrow, by the clock the bookings are on.
func (s *Server) bookedSoon(now time.Time) (today, tomorrow int) {
	if s.Bookings == nil || s.Bookings.List == nil || s.Bookings.Setup == nil {
		return 0, 0
	}
	loc := time.UTC
	if setup, err := s.Bookings.Setup(); err == nil && setup != nil {
		if l, err := setup.Location(); err == nil {
			loc = l
		}
	} else if s.Bookings.Clock != nil {
		loc = s.Bookings.Clock()
	}
	list, err := s.Bookings.List(0, 2)
	if err != nil {
		return 0, 0
	}
	day := now.In(loc)
	next := time.Date(day.Year(), day.Month(), day.Day()+1, 12, 0, 0, 0, loc)
	for _, b := range list {
		// Nor one that waits for its deposit: it may never be a booking.
		if !b.When.Live() || b.When.Blocked || b.When.Held() || !b.When.End().After(now) {
			continue
		}
		switch b.When.Start.In(loc).Format(time.DateOnly) {
		case next.Format(time.DateOnly):
			tomorrow++
		case day.Format(time.DateOnly):
			today++
		}
	}
	return today, tomorrow
}

// unpublishedFor counts the pages changed in the draft and not yet live
// that a person may read through this session. Through allows, as the pages
// list asks, so the figure on Today and the rows on the pages screen agree.
func (s *Server) unpublishedFor(p principal) int {
	if s.Store == nil {
		return 0
	}
	draft, live := s.Store.GetRef(site.RefDraft), s.Store.GetRef(site.RefLive)
	if draft == "" || draft == live {
		return 0
	}
	changes, err := site.Diff(s.Store, live, draft)
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range changes {
		if s.allows(p, auth.ActView, pageResource(c.Path)) {
			n++
		}
	}
	return n
}

// handleTodayStart records where somebody starts after signing in.
func (s *Server) handleTodayStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	switch to := r.FormValue("to"); to {
	case "pages":
		http.SetCookie(w, &http.Cookie{
			Name: StartCookie, Value: "pages", Path: "/",
			MaxAge: 365 * 24 * 3600, HttpOnly: true,
			SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || s.behindTLSProxy(),
		})
	case "today":
		s.clearCookie(w, r, StartCookie)
	default:
		http.Error(w, fmt.Sprintf("%q is not a place to start", to), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/today", http.StatusSeeOther)
}

// glanceItem is one figure in the site at a glance.
type glanceItem struct {
	N          int
	Text, Href string
}

// todayGlance is the site at a glance: when it was last published and by
// whom, how much there is, and where to start. Today showed only what was
// unusual, so on a quiet day a store with fifteen pages and twenty records
// said "Nothing to report", which reads as an empty store.
type todayGlance struct {
	Published, PublishedBy string
	NeverPublished         bool
	Items                  []glanceItem
	Starts                 []glanceItem
}

func (s *Server) glance(p principal, visible map[string]bool, now time.Time) todayGlance {
	var g todayGlance
	if s.Store == nil {
		return g
	}
	if live := s.Store.GetRef(site.RefLive); live == "" {
		g.NeverPublished = true
	} else if c, err := s.Store.GetCommit(live); err == nil {
		g.Published = agoAt(c.At, now)
		g.PublishedBy = c.Author
	}
	if visible["pages"] {
		if pages, err := site.PagesAt(s.Store, site.RefDraft); err == nil {
			n := 0
			for name := range pages {
				// The count the pages screen lists, asked the same way.
				if s.allows(p, auth.ActView, pageResource(name)) {
					n++
				}
			}
			g.Items = append(g.Items, glanceItem{N: n, Text: plural2(n, "page", "pages"), Href: "/"})
		}
	}
	if visible["records"] && s.Data != nil && s.Data.Tree != nil {
		if tree, err := s.Data.Tree(s.Store); err == nil {
			names, _ := collection.Names(s.Store, tree)
			total, colls := 0, 0
			for _, n := range names {
				if !s.allows(p, auth.ActView, auth.DataResource(n)) {
					continue
				}
				c, _ := collection.Count(s.Store, tree, n)
				total += c
				colls++
			}
			if colls > 0 {
				g.Items = append(g.Items, glanceItem{N: total, Text: plural2(total, "record", "records") + " in " +
					countOf(colls, "collection", "collections"), Href: "/records"})
			}
		}
	}
	if visible["media"] && s.Media != nil {
		if lib, err := s.Media.Library(); err == nil {
			if files, err := lib.List(); err == nil {
				g.Items = append(g.Items, glanceItem{N: len(files), Text: plural2(len(files), "file", "files") +
					" in the library", Href: "/media"})
			}
		}
	}
	start := func(key string, can bool, text, href string) {
		if visible[key] && can {
			g.Starts = append(g.Starts, glanceItem{Text: text, Href: href})
		}
	}
	// Each lands on the part of its screen that does what it says. They
	// opened the top of Media, Make and Chatbots, screens with other names,
	// and on Make the form for a feature was five sections down.
	//
	// And each is offered only to somebody that screen shows the form to,
	// asked as the screen asks it. They were offered to whoever could open
	// the screen, so a reader was given Write a page, which landed on Pages
	// with no New page box, Upload a picture, on Media with nothing to
	// choose, and Review and publish, on a screen that said they could
	// review but not publish; an author was given Review and publish, and
	// Add a chatbot, on a screen with no form for one.
	edit := s.mayUse(p, auth.ActEditDraft, "/")
	publish := s.mayUse(p, auth.ActPublish, "/")
	// Pages shows its New page box to whoever may write somewhere in the
	// content through this session (allowsAnywhere). Asked of the person
	// instead, an administrator signed in with a reader's session was
	// offered this and sent to a Pages with no box.
	start("pages", s.allowsAnywhere(p, auth.ActEditDraft), "Write a page", "/#newpage-name")
	start("media", edit, "Upload a picture", "/media#m-file")
	start("make", s.Features != nil, "Add a feature", "/make#make-add")
	start("assistants", publish && !p.Limits.ReadOnly, "Add a chatbot", "/assistants#new-chatbot")
	start("review", publish, "Review and publish", "/review")
	// Somebody who writes and does not publish, in a store that asks for
	// approval, starts their part of it instead: offering the draft for
	// review, which Review shows them the form for while nothing, or other
	// content, is offered.
	if !publish && edit && visible["review"] {
		if a := s.approvalFor(p, s.Store.GetRef(site.RefDraft)); a.Configured && (!a.Proposed || !a.Matches) {
			start("review", true, "Offer for review", "/review#ap-msg")
		}
	}
	return g
}

// startLabel names startPath's screen, for a link that goes there.
func startLabel(r *http.Request) string {
	if atDesk(r) {
		return deskBuild.Label
	}
	if startPath(r) == "/" {
		return "Pages"
	}
	return "Today"
}
