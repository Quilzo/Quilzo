// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/schema"
)

// The permission card: what a package can do, worked out from the package
// itself and never from what its author says about it, in the words a
// person approving it reads.
//
// The card also decides how many people must approve. One is enough for a
// feature that stores and shows ordinary content. Two are needed when it
// holds personal data, collects anything from the public, sends anything
// outside, or adds an agent that acts on its own: the same rule the
// installation already keeps for actions on other tools.

// Line is one statement on the card. Flag marks why it matters: "personal",
// "special" (GDPR Article 9 data), "public", "sends" or "acts".
type Line struct {
	Text string `json:"text"`
	Flag string `json:"flag,omitempty"`
}

// Card is the permission card.
type Card struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Title   string `json:"title"`
	Purpose string `json:"purpose"`
	MadeBy  string `json:"made_by,omitempty"`

	Stores   []Line `json:"stores,omitempty"`
	Collects []Line `json:"collects,omitempty"`
	Shows    []Line `json:"shows,omitempty"`
	Sends    []Line `json:"sends,omitempty"`
	Agents   []Line `json:"agents,omitempty"`
	Chatbots []Line `json:"chatbots,omitempty"`
	// Roles are the roles people can be given in it. None is held by anybody
	// until somebody who may grant access assigns it.
	Roles []Line `json:"roles,omitempty"`

	// Risk is low, medium or high.
	Risk string `json:"risk"`
	// Approvers is how many different people must approve the install.
	Approvers int `json:"approvers"`
	// Because is why it needs two, one reason per line.
	Because []string `json:"because,omitempty"`
}

// Words in a field's name that mark it as about a person. Matched as whole
// words of the name, split on underscores and hyphens.
var personalWords = map[string]bool{
	"name": true, "firstname": true, "lastname": true, "surname": true, "fullname": true,
	"phone": true, "mobile": true, "tel": true, "email": true, "address": true, "street": true,
	"postcode": true, "zip": true, "birth": true, "birthday": true, "dob": true, "age": true,
	"gender": true, "passport": true, "ssn": true, "national": true, "ip": true,
	"salary": true, "iban": true, "account": true, "person": true, "member": true,
	"customer": true, "employee": true, "student": true, "contact": true,
}

// Words that mark a special category under GDPR Article 9, or data most
// regimes treat as sensitive.
var specialWords = map[string]bool{
	"health": true, "medical": true, "diagnosis": true, "patient": true, "condition": true,
	"medication": true, "allergy": true, "disability": true, "religion": true, "faith": true,
	"ethnicity": true, "race": true, "biometric": true, "genetic": true, "sexual": true,
	"orientation": true, "union": true, "criminal": true, "conviction": true, "political": true,
}

func words(name string) []string {
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '_' || r == '-' || r == ' ' || r == '.'
	})
}

// fieldClass says whether a type's field holds personal or special data.
func fieldClass(f schema.Field) string { return classOf(f, words(f.Name+" "+f.Label)) }

// fieldClassIn is fieldClass in a type. Of something with a price, a name is
// what it is called, and its condition or an age range is not a person's: a
// list of shampoos was said to hold personal data.
func fieldClassIn(t schema.Type, f schema.Field) string {
	ws := words(f.Name + " " + f.Label)
	if t.Priced() {
		named := !slices.ContainsFunc(ws, func(w string) bool { return !thingWords[w] && w != "brand" && w != "of" && w != "the" })
		ages := slices.Contains(ws, "range") || slices.Contains(ws, "group")
		ws = slices.DeleteFunc(ws, func(w string) bool { return w == "name" && named || w == "condition" || w == "age" && ages })
	}
	return classOf(f, ws)
}

func classOf(f schema.Field, ws []string) string {
	class := ""
	if f.Kind == schema.Email {
		class = "personal"
	}
	for _, w := range ws {
		if specialWords[w] {
			return "special"
		}
		if personalWords[w] {
			class = "personal"
		}
	}
	return class
}

// MakeCard works out the card.
func (p *Package) MakeCard() Card {
	c := Card{Name: p.Name, Version: p.Version, Title: p.Title, Purpose: p.Purpose}
	if p.Made != nil {
		c.MadeBy = p.Made.By
		if p.Made.Model != "" {
			c.MadeBy += " with " + p.Made.Model
		}
	}
	because := map[string]bool{}
	need := func(why string) { because[why] = true }

	typeClass := map[string]string{}
	typeFields := map[string][]string{}
	for _, t := range p.Types {
		var personal, special []string
		for _, f := range t.Fields {
			switch fieldClassIn(t, f) {
			case "special":
				special = append(special, f.Name)
			case "personal":
				personal = append(personal, f.Name)
			}
			typeFields[t.Name] = append(typeFields[t.Name], f.Name)
		}
		switch {
		case len(special) > 0:
			typeClass[t.Name] = "special"
		case len(personal) > 0:
			typeClass[t.Name] = "personal"
		}
	}
	for _, col := range p.Collections {
		t := col.Type
		line := Line{Text: fmt.Sprintf("Records in %q, each a %q with %d fields (%s)",
			col.Name, t, len(typeFields[t]), strings.Join(typeFields[t], ", "))}
		switch typeClass[t] {
		case "special":
			line.Flag = "special"
			line.Text += "; some fields look like health, belief or other special-category data"
			need("it stores what looks like special-category personal data")
		case "personal":
			line.Flag = "personal"
			line.Text += "; some fields are about people"
			need("it stores personal data")
		}
		c.Stores = append(c.Stores, line)
	}
	for _, t := range p.Types {
		bound := false
		for _, col := range p.Collections {
			bound = bound || col.Type == t.Name
		}
		if !bound {
			c.Stores = append(c.Stores, Line{Text: fmt.Sprintf("A content type %q with %d fields, for pages", t.Name, len(t.Fields))})
		}
	}

	for _, f := range p.Forms {
		var fields []string
		for _, fl := range f.Fields {
			fields = append(fields, fl.Name)
		}
		keep := f.Retention()
		text := fmt.Sprintf("A form %q asks visitors for %s, kept %d days", f.Name, strings.Join(fields, ", "), int(keep.Hours()/24))
		if f.Purpose != "" {
			text += ", for: " + f.Purpose
		}
		c.Collects = append(c.Collects, Line{Text: text, Flag: "personal"})
		need("it collects what visitors type into a form")
	}
	app, why := p.appLines()
	c.Collects = append(c.Collects, app...)
	for _, w := range why {
		need(w)
	}
	if p.Bookings != nil {
		c.Collects = append(c.Collects, bookingsLine(p.Bookings))
		need("it takes bookings, keeping who booked")
	}
	for _, pg := range p.Pages {
		if signsUp(pg.Body) {
			c.Collects = append(c.Collects, Line{Text: fmt.Sprintf("Page %q signs visitors up for the newsletter: "+
				"an email address, mailed a link to confirm before anything is sent", pg.Name), Flag: "personal"})
			need("it keeps a mailing list")
		}
	}

	listings := map[string]listing.Listing{}
	for _, l := range p.Listings {
		listings[l.Name] = l
	}
	for _, pg := range p.Pages {
		where := "on the public site, once published"
		flag := "public"
		if mo, _ := pg.Body["members_only"].(bool); mo {
			where = "to signed-in members, once published"
			flag = ""
		}
		text := fmt.Sprintf("Page %q, added to the draft, shown %s", pg.Name, where)
		for _, ln := range listing.On(pg.Body) {
			l, ok := listings[ln]
			if !ok {
				text += fmt.Sprintf("; it shows listing %q, which this package does not declare", ln)
				continue
			}
			shown := strings.Join(l.Fields, ", ")
			if l.Exposes() {
				shown = "every field"
			}
			text += fmt.Sprintf("; it lists %q records showing %s", l.Collection, shown)
			for _, col := range p.Collections {
				if col.Name == l.Collection && typeClass[col.Type] != "" && flag == "public" {
					flag = "personal"
					need("a public page lists records about people")
				}
			}
		}
		c.Shows = append(c.Shows, Line{Text: text, Flag: flag})
	}
	for _, m := range p.Menus {
		entries := "entries"
		if len(m.Items) == 1 {
			entries = "entry"
		}
		if len(m.Items) == 0 {
			continue // an app of one page: nothing to tell
		}
		c.Shows = append(c.Shows, Line{Text: fmt.Sprintf("%d %s in the menu %q: %s", len(m.Items), entries, m.Name, menuLabels(m))})
	}
	if p.Events != "" {
		c.Shows = append(c.Shows, eventsLine(p))
	}
	if p.Blog != "" {
		c.Shows = append(c.Shows, blogLine(p))
	}
	if p.Shop != "" {
		c.Shows = append(c.Shows, shopLine(p))
		if len(p.Things) > 0 {
			c.Shows = append(c.Shows, sellsPlain(p)[1])
		}
	}
	for _, r := range p.Records {
		c.Shows = append(c.Shows, recordsLine(r))
	}
	if p.Site != nil {
		// First, because a package that is a whole site is read as one.
		c.Shows = append([]Line{p.Site.siteLine()}, c.Shows...)
	}

	for _, h := range p.Webhooks {
		what := "every event"
		if len(h.Types) > 0 {
			what = strings.Join(h.Types, ", ")
		}
		c.Sends = append(c.Sends, Line{Text: fmt.Sprintf("Tells %s about %s, signed", h.URL, what), Flag: "sends"})
		need("it sends events to another server")
	}

	for _, m := range p.Agents {
		line, sends, acts := agentLine(m)
		c.Agents = append(c.Agents, line)
		for _, s := range sends {
			c.Sends = append(c.Sends, Line{Text: s, Flag: "sends"})
		}
		if len(sends) > 0 {
			need("an agent it adds reaches other servers")
		}
		if slices.Contains(m.Capabilities, "form_answers") {
			need("an agent it adds reads what people send through forms")
		}
		if slices.Contains(m.Capabilities, "member_records") {
			need("an agent it adds reads what people keep in the app")
		}
		if acts {
			need("an agent it adds acts without asking first")
		}
	}

	for _, a := range p.Chatbots {
		text := fmt.Sprintf("A chatbot %q answering visitors from published pages", a.Name)
		if a.Launcher != nil {
			text += ", offered on every page"
		}
		c.Chatbots = append(c.Chatbots, Line{Text: text, Flag: "public"})
	}

	for _, r := range p.Roles {
		ar := p.AppRole(r)
		text := fmt.Sprintf("Role %q, %s: %s", ar.Name, r.Title, strings.Join(ar.Grants, "; "))
		c.Roles = append(c.Roles, Line{Text: text})
	}

	for why := range because {
		c.Because = append(c.Because, why)
	}
	sort.Strings(c.Because)
	switch {
	case len(c.Because) == 0:
		c.Risk, c.Approvers = "low", 1
	case len(c.Because) >= 3 || because["it stores what looks like special-category personal data"] ||
		because["an agent it adds acts without asking first"]:
		c.Risk, c.Approvers = "high", 2
	default:
		c.Risk, c.Approvers = "medium", 2
	}
	return c
}

// agentLine describes an agent: what it may do, where it reaches, and
// whether it acts without asking.
func agentLine(m agent.Manifest) (Line, []string, bool) {
	if text, ok := jobWords(m); ok {
		var sends []string
		line := Line{Text: text}
		// Once it holds what several people sent, whatever would carry that
		// out waits for a person (the breaker), a look-up included.
		until := ""
		if slices.ContainsFunc(agent.TheirWords, m.ReadsMany) {
			until = " until it has read what people sent; after that a person is asked each time"
		}
		ahead := m.GoesAhead()
		for _, t := range m.Tools {
			switch {
			case !t.Writes:
				s := fmt.Sprintf("%s looks things up at %s with %s", m.Name, t.Host, t.Name)
				if until != "" {
					s += "," + until
				}
				sends = append(sends, s)
			case !slices.Contains(ahead, t):
				sends = append(sends, fmt.Sprintf("%s changes things at %s with %s, and asks a person each time", m.Name, t.Host, t.Name))
			default:
				sends = append(sends, fmt.Sprintf("%s changes things at %s with %s, without asking%s", m.Name, t.Host, t.Name, until))
				line.Flag = "acts"
			}
		}
		return line, sends, line.Flag == "acts"
	}
	text := fmt.Sprintf("Agent %q (%s): %s. Autonomy %s", m.Name, m.Kind, m.Purpose, m.Autonomy)
	if len(m.Capabilities) > 0 {
		text += "; may " + strings.Join(m.Capabilities, ", ")
	}
	if len(m.AskFirst) > 0 {
		text += "; asks a person before " + strings.Join(m.AskFirst, ", ")
	}
	if len(m.Rules) > 0 {
		var rules []string
		for _, r := range m.Rules {
			rules = append(rules, r.Words())
		}
		text += "; its calls are held to " + strings.Join(rules, "; and ")
	}
	if m.Budget.Money != "" {
		text += "; spends at most " + m.Budget.Money + " a run"
	}
	var sends []string
	for _, t := range m.Tools {
		s := fmt.Sprintf("Agent %q calls tool %q at %s", m.Name, t.Name, t.Host)
		if t.Writes {
			s += ", which changes things there"
		}
		sends = append(sends, s)
	}
	if m.Browser != nil {
		if len(m.Browser.Read) > 0 {
			sends = append(sends, fmt.Sprintf("Agent %q reads web pages on %s", m.Name, strings.Join(m.Browser.Read, ", ")))
		}
		if len(m.Browser.Write) > 0 {
			sends = append(sends, fmt.Sprintf("Agent %q fills in and presses things on %s", m.Name, strings.Join(m.Browser.Write, ", ")))
		}
	}
	if m.Shell != nil && len(m.Shell.Hosts) > 0 {
		sends = append(sends, fmt.Sprintf("Agent %q runs commands that reach %s", m.Name, strings.Join(m.Shell.Hosts, ", ")))
	}
	// What starts it, and what it runs, are the two facts a person
	// approving it most needs, and the card said neither: a daily schedule
	// and a trigger on every form sent were left out, and the program was
	// "its own program, confined" with no name.
	if len(m.Triggers) > 0 {
		var when []string
		for _, tr := range m.Triggers {
			when = append(when, tr.Describe())
		}
		text += "; starts on its own " + strings.Join(when, ", and ") + ", with no person asking"
	}
	if p := m.Program; p != nil {
		text += "; runs its own program " + clipCommand(p.Command)
		switch {
		case !p.Pinnable() && p.Image != "":
			text += " in an OpenShell sandbox made from " + p.Image
		case !p.Pinnable():
			text += " in an OpenShell sandbox"
		case p.Digest != "":
			text += ", pinned to the file " + p.Digest
		default:
			text += ", pinned to the file at that path when it is installed, and refused once that file changes"
		}
		text += ", confined"
	}
	acts := m.Autonomy == agent.AutonomyPublish ||
		(m.Autonomy == agent.AutonomyDraft && len(m.AskFirst) == 0 && !m.HumanApproval && len(sends) > 0)
	line := Line{Text: text}
	if acts {
		line.Flag = "acts"
	}
	return line, sends, acts
}

// clipCommand is a program's command line as the card shows it: whole,
// unless it is long enough to bury the rest of the card.
func clipCommand(command []string) string {
	line := strings.Join(command, " ")
	if r := []rune(line); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return line
}

// signsUp says whether a page has a newsletter section.
func signsUp(body map[string]any) bool {
	sections, _ := body["sections"].([]any)
	for _, s := range sections {
		if sec, _ := s.(map[string]any); sec["newsletter"] != nil {
			return true
		}
	}
	return false
}

// menuLabels is what a menu's entries say, the first few by name.
func menuLabels(m menu.Menu) string {
	const most = 6
	var out []string
	for _, it := range m.Items {
		if len(out) == most {
			out = append(out, fmt.Sprintf("and %d more", len(m.Items)-most))
			break
		}
		out = append(out, it.Label)
	}
	return strings.Join(out, ", ")
}
