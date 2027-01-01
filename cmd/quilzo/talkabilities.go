// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"github.com/quilzo/quilzo/internal/agentmodel"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/collection"
	decidepkg "github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/experiment"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/websearch"
)

// talkAbility is one operation a conversation may ask for.
//
// Not a second list of what Quilzo can do: each is an operation the agent
// interface has, with its own checks. This says which are worth telling a
// model about in a conversation, in the few words it is told every turn,
// and when there is something here for them: a site with no forms is not
// offered what people sent through one. Reading and changing pages is not
// here, since that is what the conversation itself is for.
type talkAbility struct {
	op   string
	role auth.Role
	// what is what it does. Its input is said by the operation, or by takes
	// for the few that are not the interface's.
	what, takes string
	// writes says it changes something, and asks that the person is asked
	// first: what is a proposal or a note for people waits for one already.
	writes, asks bool
	// here reports whether there is something here for it; nil is always.
	here func(root string) bool
	// doing and done are its verb, on what it is about, with % the value of
	// its argument arg, or none when it was given none.
	doing, done, on, arg, none string
}

var talkAbilities = []talkAbility{
	{op: "list_collections", role: auth.RoleReader, what: "list the collections of records here and how many each holds", here: hasRecords,
		doing: "Looking up", done: "Looked up", on: "what records there are"},
	{op: "list_records", role: auth.RoleReader, what: "read the site's records, filtered", here: hasRecords,
		doing: "Reading", done: "Read", on: "the records in %", arg: "collection", none: "the site"},
	{op: "write_record", role: auth.RoleAuthor, what: "add or change one record", writes: true, asks: true, here: hasRecords,
		doing: "Saving", done: "Saved", on: "a record in %", arg: "collection", none: "the site"},
	{op: "member_records", role: auth.RoleAuthor, what: "read what the people who use an app keep in it", here: hasAppData,
		doing: "Reading", done: "Read", on: "what people keep in %", arg: "collection", none: "the app"},
	{op: "member_record_set", role: auth.RoleAuthor, what: "fill in fields of one of those", writes: true, asks: true, here: hasAppData,
		doing: "Changing", done: "Changed", on: "a record in %", arg: "collection", none: "the app"},
	{op: opFormAnswers, role: auth.RoleAuthor, what: "read what people sent through a form", here: hasForms,
		doing: "Reading", done: "Read", on: "what people sent through %", arg: "form", none: "a form"},
	{op: opFormNote, role: auth.RoleAuthor, what: "put a note or a drafted reply beside something a person sent, for people to see with it", writes: true, here: hasForms,
		doing: "Writing", done: "Wrote", on: "a note beside what somebody sent through %", arg: "form", none: "a form"},
	{op: "site_analytics", role: auth.RoleReader, what: "read page views, visitors, where they came from and conversions, by day",
		doing: "Reading", done: "Read", on: "the site's figures"},
	{op: "found_check", role: auth.RoleReader, what: "see what stands between the site and its customers, and what the business says of itself: address, hours, telephone",
		doing: "Checking", done: "Checked", on: "how the site is found"},
	{op: "business_set", role: auth.RolePublisher, what: "change what the business says of itself, on every page at once", writes: true, asks: true,
		doing: "Changing", done: "Changed", on: "the business's details"},
	{op: "letters_read", role: auth.RoleAuthor, what: "read the letters customers get by themselves after they book or buy, whether they go, and how many went",
		doing: "Reading", done: "Read", on: "the letters customers get"},
	{op: "reviews_read", role: auth.RoleReader, what: "read what customers said about what they booked or bought, the average, and what was answered",
		doing: "Reading", done: "Read", on: "the reviews"},
	{op: "review_answer", role: auth.RolePublisher, what: "answer one, on the site under it, in the business's name", writes: true, asks: true,
		doing: "Answering", done: "Answered", on: "a review"},
	{op: "what_next", role: auth.RoleAuthor, what: "say the one thing most worth doing this week for the business, with its reason in the site's own figures",
		doing: "Looking for", done: "Found", on: "what is most worth doing"},
	{op: "buyers_read", role: auth.RoleReader, what: "read where visitors and buyers came from, and what came of each link and poster",
		doing: "Reading", done: "Read", on: "where buyers came from"},
	{op: "link_add", role: auth.RolePublisher, what: "make a short link with a code to print, for a poster, a card or a listing", writes: true, asks: true,
		doing: "Making", done: "Made", on: "a link"},
	{op: "letters_set", role: auth.RolePublisher, what: "turn those letters on or off, or change what one says", writes: true, asks: true,
		doing: "Changing", done: "Changed", on: "the letters customers get"},
	{op: "experiment_report", role: auth.RoleReader, what: "read how the A/B tests are going", here: hasExperiments,
		doing: "Reading", done: "Read", on: "the A/B tests"},
	{op: "booking_times", role: auth.RoleReader, what: "read the bookable services and their free times", here: hasBookings,
		doing: "Reading", done: "Read", on: "the free times"},
	{op: "upcoming_events", role: auth.RoleReader, what: "read the events still to come", here: hasEvents,
		doing: "Reading", done: "Read", on: "the events to come"},
	{op: "newsletter_status", role: auth.RoleReader, what: "read how many subscribe to the newsletter and which issues went out", here: hasNewsletter,
		doing: "Reading", done: "Read", on: "how the newsletter is doing"},
	{op: "propose_issue", role: auth.RoleAuthor, what: "propose a published page as the next newsletter, for a person to send", writes: true, here: hasNewsletter,
		doing: "Proposing", done: "Proposed", on: "a newsletter"},
	{op: "list_chatbot_gaps", role: auth.RoleAuthor, what: "read what visitors asked a chatbot that it could not answer", here: hasChatbots,
		doing: "Reading", done: "Read", on: "what % could not answer", arg: "name", none: "the chatbot"},
	{op: "check_accessibility", role: auth.RoleReader, what: "check the draft for anything that keeps people from using it",
		doing: "Checking", done: "Checked", on: "that everybody can use the site"},
	{op: "check_translations", role: auth.RoleReader, what: "find pages with no translation or an old one", here: hasLanguages,
		doing: "Checking", done: "Checked", on: "the translations"},
	{op: "list_notes", role: auth.RoleReader, what: "read the remarks people left on the pages",
		doing: "Reading", done: "Read", on: "the remarks on the pages"},
	{op: "list_deciders", role: auth.RoleReader, what: "list the questions this site has answered the same way each time, with a confidence", here: hasDeciders,
		doing: "Looking up", done: "Looked up", on: "what can be decided"},
	{op: "decide", role: auth.RoleReader, what: "answer one of those questions. Where it says a person decides, do not act on its answer", here: hasDeciders,
		takes: "name (the question's), state (what it is about, as JSON)",
		doing: "Deciding", done: "Decided", on: "%", arg: "name", none: "a question"},
	{op: "research_projects", role: auth.RoleReader, what: "list the research projects here", here: hasResearch,
		doing: "Looking up", done: "Looked up", on: "the research projects"},
	{op: "research_project", role: auth.RoleReader, what: "read one: its plan, computed numbers, sources, report and what its check found", here: hasResearch,
		doing: "Reading", done: "Read", on: "the research on %", arg: "name", none: "a project"},
	{op: "research_search", role: auth.RoleReader, what: "find scholarly works by words",
		doing: "Searching", done: "Searched", on: "published research for %", arg: "query", none: "a subject"},
	{op: "research_cite", role: auth.RoleAuthor, what: "add a work to a project's sources", writes: true, here: hasResearch,
		doing: "Adding", done: "Added", on: "a source to %", arg: "name", none: "a project"},
	{op: "web_search", role: auth.RoleReader, what: "search the web", takes: "query", here: hasWebSearch,
		doing: "Searching", done: "Searched", on: "the web for %", arg: "query", none: "it"},
	{op: "web_fetch", role: auth.RoleReader, what: "read a page on the web: an address the person gave, or one a search found", takes: "url (https)",
		doing: "Opening", done: "Opened", on: "%", arg: "url", none: "an address"},
	{op: "recall", role: auth.RoleReader, what: "recall what the person asked you to remember", takes: "query",
		doing: "Remembering", done: "Remembered", on: "what you told it"},
	{op: "remember", role: auth.RoleReader, what: "remember something the person asks you to, for later conversations", takes: `text, kind ("semantic"), key (what it is about, so a newer one replaces it)`,
		doing: "Keeping", done: "Kept", on: "that in mind"},
}

// takesWhat is an ability's input, as the operation says it.
func (a talkAbility) takesWhat(root string) string {
	if a.takes != "" {
		return a.takes
	}
	return operationNotes(root)[a.op].Takes
}

var (
	operationsOnce sync.Once
	operationsAre  map[string]agentmodel.Operation
)

// operationNotes is what each operation of the agent interface does and
// takes, in its own words. They are part of this program, so they are read
// once.
func operationNotes(root string) map[string]agentmodel.Operation {
	operationsOnce.Do(func() {
		operationsAre = map[string]agentmodel.Operation{}
		s, err := open(root)
		if err != nil {
			s = (*store.Store)(nil)
		}
		for _, o := range buildMCP(root, s, &Caller{}, "templates").Operations() {
			var takes []string
			for _, name := range slices.Sorted(maps.Keys(o.Args)) {
				takes = append(takes, name+" ("+o.Args[name]+")")
			}
			operationsAre[o.Name] = agentmodel.Operation{Does: o.Summary, Takes: strings.Join(takes, ", "), Types: o.Types}
		}
	})
	return operationsAre
}

func hasRecords(root string) bool {
	if st, err := schema.Load(root); err == nil && st != nil && len(st.Collections) > 0 {
		return true
	}
	// And those nobody declared a type for, made by writing the first.
	s, err := open(root)
	if err != nil {
		return false
	}
	tree, err := draftTree(s)
	if err != nil {
		return false
	}
	names, err := collection.Names(s, tree)
	return err == nil && len(names) > 0
}

func hasForms(root string) bool {
	set, err := loadForms(root)
	return err == nil && set != nil && len(set.Forms) > 0
}

func hasAppData(root string) bool {
	set, err := memberdata.Load(root)
	return err == nil && len(set.Collections) > 0
}

func hasExperiments(root string) bool {
	set, err := experiment.Load(experimentsPath(root))
	return err == nil && set != nil && len(set.Experiments) > 0
}

func hasBookings(root string) bool {
	set, err := loadBookingSetup(root)
	return err == nil && set != nil
}

func hasEvents(root string) bool {
	_, name, err := upcomingEvents(root)
	return err == nil && name != ""
}

func hasNewsletter(root string) bool {
	_, err := os.Stat(newsletterDir(root))
	return err == nil
}

func hasChatbots(root string) bool {
	set, err := assistant.Load(assistantsPath(root))
	return err == nil && set != nil && len(set.Assistants) > 0
}

func hasLanguages(root string) bool {
	c, err := loadLocales(root)
	return err == nil && c != nil
}

func hasDeciders(root string) bool {
	set, err := decidepkg.Load(decidersPath(root))
	return err == nil && set != nil && len(set.Deciders) > 0
}

func hasResearch(root string) bool {
	all, err := researchStore(root).List()
	return err == nil && len(all) > 0
}

func hasWebSearch(root string) bool {
	_, ok := websearch.Get(strings.TrimSpace(mustConfig(root).Raw("agents.search")))
	return ok
}

// talkTool is a connected service's tool, as a conversation may use it.
type talkTool struct {
	name, host, takes string
	// from is the connection's name here, which its tools' names begin
	// with, and service what a person knows it as.
	from, service string
	writes        bool
}

// talkToolsFor is how long what a service says its tools take is kept, and
// talkToolsWait how long a turn waits to be told. A service that does not
// answer in time is offered by its tools' names, and asked again next turn.
const (
	talkToolsFor  = 10 * time.Minute
	talkToolsWait = 3 * time.Second
)

type toolsSaid struct {
	takes map[string]string
	until time.Time
}

var (
	toolsMu   sync.Mutex
	toolsHeld = map[string]toolsSaid{}
)

// talkTools are the tools somebody agreed to of the services connected
// here. What each takes is built from its definition, and only while that
// is the one that was agreed to.
func talkTools(root string, c *Caller) []talkTool {
	set, err := loadIntegrations(root)
	if err != nil || set == nil {
		return nil
	}
	person := actingFor(c)
	var services []agent.Integration
	for _, in := range set.Enabled() {
		if slices.ContainsFunc(in.Uses, func(t string) bool { return usableByJob(in, t) }) {
			services = append(services, in)
		}
	}
	said := make([]map[string]string, len(services))
	var wg sync.WaitGroup
	for i, in := range services {
		wg.Go(func() { said[i] = toolsTake(root, person, in) })
	}
	wg.Wait()
	var out []talkTool
	for i, in := range services {
		host := strings.ToLower(hostOf(in.URL()))
		title := serviceTitle(in.URL(), "")
		for _, t := range in.Uses {
			if usableByJob(in, t) {
				out = append(out, talkTool{name: t, host: host, from: in.Name, service: title, takes: said[i][t], writes: in.Changes(t)})
			}
		}
	}
	return out
}

// toolsTake is what a service's tools take, asked of it at most every
// talkToolsFor.
func toolsTake(root, person string, in agent.Integration) map[string]string {
	key := strings.Join([]string{root, person, in.Name, in.URL()}, "\x00")
	toolsMu.Lock()
	had, ok := toolsHeld[key]
	toolsMu.Unlock()
	if ok && time.Now().Before(had.until) {
		return had.takes
	}
	ctx, cancel := context.WithTimeout(context.Background(), talkToolsWait)
	defer cancel()
	defs, err := newMCPClientFor(root, person).Definitions(ctx, in)
	if err != nil {
		return had.takes
	}
	takes := map[string]string{}
	for _, d := range defs {
		if d.Allowed && d.Matches() {
			takes[d.Name] = d.Takes()
		}
	}
	toolsMu.Lock()
	toolsHeld[key] = toolsSaid{takes: takes, until: time.Now().Add(talkToolsFor)}
	toolsMu.Unlock()
	return takes
}

// aboutVisitors are the abilities that read or answer what visitors do. One
// person's pages are put online finished, and nothing there takes any of it
// (finishedsite.go).
var aboutVisitors = []string{"member_records", "member_record_set", opFormAnswers, opFormNote, "site_analytics", "letters_read", "letters_set",
	"reviews_read", "review_answer", "what_next", "buyers_read", "link_add", "experiment_report", "booking_times",
	"newsletter_status", "propose_issue", "list_chatbot_gaps", "list_notes"}

// aboutPagesAlone keeps a conversation to what works where the pages go.
func aboutPagesAlone(a *admin.Assist) {
	facts, abilities := a.Facts, a.Abilities
	a.Facts = func() buildchat.Facts {
		f := facts()
		works, not := public.SaysOnline()
		f.Online = &buildchat.Online{Works: works, Not: not}
		return f
	}
	a.Abilities = func(by admin.Actor, reads bool) []buildchat.Ability {
		return slices.DeleteFunc(abilities(by, reads), func(x buildchat.Ability) bool { return slices.Contains(aboutVisitors, x.Do) })
	}
}
