// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// What an app's own people keep in it, as part of a package.
//
// A package declares a collection kept for members (internal/memberdata)
// whole, or adds fields and rules to one the site already has: an app is
// changed a little at a time, and "give the tasks a priority" is not a
// reason to write them all again. An addition belongs to the package that
// made it and goes with it; what people wrote in it does not go with it.
//
// A model writes neither. It says who sees one and who may change what, in
// a few words (AppDraft), and the rules are written from that here, so the
// one mistake it can make is one its reader sees on the card.

// AppPart adds to a collection of app data the site already has.
type AppPart struct {
	Of     string            `json:"of"`
	Fields []form.Field      `json:"fields,omitempty"`
	Rules  []memberdata.Rule `json:"rules,omitempty"`
	// History has it keep, from now on, what each record said before.
	History bool `json:"history,omitempty"`
	// Offline lets one be added without a connection, from now on.
	Offline bool `json:"offline,omitempty"`
	// Remind has people reminded of a day in what is theirs, from now on, in
	// place of any other day they were reminded of.
	Remind *memberdata.Remind `json:"remind,omitempty"`
	// Changes are fields it has already, asked differently from now on.
	Changes []FieldChange `json:"changes,omitempty"`
	// Places is how many there is room for from now on, in place of any
	// other number, which was PlacesWas.
	Places    *memberdata.Places `json:"places,omitempty"`
	PlacesWas *memberdata.Places `json:"places_was,omitempty"`
}

// empty reports whether it adds and changes nothing.
func (a AppPart) empty() bool {
	return len(a.Fields) == 0 && len(a.Rules) == 0 && len(a.Changes) == 0 && !a.History && !a.Offline && a.Remind == nil && a.Places == nil
}

// The accounts an app needs: whoever likes makes one, or those invited.
const (
	AccountsOpen   = "open"
	AccountsInvite = "invite"
)

// partRef names a package's addition to a collection: one for each.
func (p *Package) partRef(of string) Ref { return Ref{Kind: "app-part", Name: p.Name + "/" + of} }

// validateAppData holds a package's app data to what it is held to when a
// person declares it, and its agents' rules to agents that come with it.
func validateAppData(p *Package, bad func(string, ...any), unique func(kind, name string)) {
	agents := map[string]bool{}
	for _, m := range p.Agents {
		agents[m.Name] = true
	}
	named := func(what string, rules []memberdata.Rule) {
		for _, r := range rules {
			if kind, name, ok := strings.Cut(r.Who, ":"); ok && kind != memberdata.Role && (kind != memberdata.Agent || !agents[name]) {
				bad("%s: a rule names %s, and a package gives its data to no agent but its own", what, r.Who)
			}
		}
	}
	for i := range p.AppData {
		c := &p.AppData[i]
		unique("app data", c.Name)
		if err := c.Validate(); err != nil {
			bad("app data %q: %v", c.Name, err)
		}
		if slices.ContainsFunc(p.Collections, func(x Collection) bool { return x.Name == c.Name }) {
			bad("%q is declared both as records and as app data; one name is one or the other", c.Name)
		}
		named(fmt.Sprintf("app data %q", c.Name), c.Rules)
	}
	for _, a := range p.AppParts {
		unique("addition to app data", a.Of)
		if slices.ContainsFunc(p.AppData, func(c memberdata.Collection) bool { return c.Name == a.Of }) {
			bad("app data %q is declared here, so what is added to it is written there", a.Of)
		}
		if a.empty() {
			bad("the addition to app data %q adds nothing", a.Of)
		}
		named(fmt.Sprintf("the addition to app data %q", a.Of), a.Rules)
	}
	switch p.Accounts {
	case "", AccountsOpen, AccountsInvite:
	default:
		bad("accounts is %q or %q", AccountsOpen, AccountsInvite)
	}
}

// With is a collection with a package's addition to it, and why it cannot
// have it.
func (a AppPart) With(c memberdata.Collection) (memberdata.Collection, error) {
	c.Fields, c.Rules = slices.Clone(c.Fields), slices.Clone(c.Rules)
	for _, f := range a.Fields {
		if _, there := c.Field(f.Name); there {
			return c, fmt.Errorf("%s already has %s", c.Name, f.Name)
		}
		if f.Required {
			return c, fmt.Errorf("%s holds records without %s already, so it cannot be required of them", c.Name, f.Name)
		}
		c.Fields = append(c.Fields, f)
	}
	if err := ask(&c, a.Changes); err != nil {
		return c, err
	}
	for _, r := range a.Rules {
		if !hasRule(c.Rules, r) {
			c.Rules = append(c.Rules, r)
		}
	}
	c.History = c.History || a.History
	c.Offline = c.Offline || a.Offline
	if a.Remind != nil {
		c.Remind = a.Remind
	}
	if a.Places != nil {
		c.Places = a.Places
	}
	return c, c.Validate()
}

// Without takes an addition out of a collection again. A field somebody
// wrote something in (kept) stays, and who reads it stays with it: what a
// person put there is still theirs, and theirs to see.
func (a AppPart) Without(c memberdata.Collection, kept func(field string) bool) memberdata.Collection {
	gone := map[string]bool{}
	for _, f := range a.Fields {
		gone[f.Name] = kept == nil || !kept(f.Name)
	}
	var fields []form.Field
	for _, f := range c.Fields {
		if !gone[f.Name] {
			fields = append(fields, f)
		}
	}
	c.Fields = fields
	unask(&c, a.Changes)
	if a.Places != nil && reflect.DeepEqual(c.Places, a.Places) {
		c.Places = a.PlacesWas
	}
	c.Places = placesWithout(c.Places, gone)
	var rules []memberdata.Rule
	for _, r := range c.Rules {
		added := hasRule(a.Rules, r)
		if added && (strings.HasPrefix(r.Who, memberdata.Agent+":") || strings.HasPrefix(r.Who, memberdata.Role+":") || r.May == memberdata.Total) {
			continue
		}
		if added || len(r.Fields) > 0 {
			var left []string
			for _, f := range r.Fields {
				if drop, ours := gone[f]; !ours || !drop {
					left = append(left, f)
				}
			}
			if r.Fields = left; len(left) == 0 {
				continue
			}
		}
		rules = append(rules, r)
	}
	c.Rules = rules
	if r := c.Remind; r != nil && (a.Remind != nil && reflect.DeepEqual(r, a.Remind) || gone[r.On]) {
		c.Remind = nil
	} else if r != nil {
		still := *r
		still.Unless = maps.Clone(r.Unless)
		maps.DeleteFunc(still.Unless, func(f string, _ []string) bool { return gone[f] })
		c.Remind = &still
	}
	return c
}

// placesWithout is how many there is room for once some fields are gone: by
// a day that is no longer kept, there is nothing to count.
func placesWithout(p *memberdata.Places, gone map[string]bool) *memberdata.Places {
	if p == nil {
		return nil
	}
	if gone[p.Of] || slices.ContainsFunc(p.Per, func(f string) bool { return gone[f] }) {
		return nil
	}
	still := *p
	still.Unless = maps.Clone(p.Unless)
	maps.DeleteFunc(still.Unless, func(f string, _ []string) bool { return gone[f] })
	return &still
}

func hasRule(rules []memberdata.Rule, r memberdata.Rule) bool {
	return slices.ContainsFunc(rules, func(x memberdata.Rule) bool { return reflect.DeepEqual(x, r) })
}

// -- on the card ----------------------------------------------------------------

// labelled is some of a collection's fields by what people see them called.
func labelled(c *memberdata.Collection, names []string) string {
	var fields []form.Field
	for _, f := range c.Fields {
		if slices.Contains(names, f.Name) {
			fields = append(fields, f)
		}
	}
	return quoted(fields)
}

func quoted(fields []form.Field) string {
	out := plain(fields)
	for i := range out {
		out[i] = "“" + out[i] + "”"
	}
	return joinAnd(out)
}

// appLines are what people keep in the app, for its card, and why somebody
// has to look twice.
func (p *Package) appLines() (lines []Line, because []string) {
	who := func(kind string) memberdata.Who { return memberdata.Who{Kind: kind} }
	for i := range p.AppData {
		c := &p.AppData[i]
		text := fmt.Sprintf("%s (%s): people with an account keep %s", c.Title, c.Name,
			labelled(c, c.Creatable()))
		if roles := c.RolesThat(memberdata.Create); len(roles) > 0 && !c.Allows(who(memberdata.Owner), memberdata.Create) {
			text = strings.Replace(text, "people with an account keep", "people with the role "+joinAnd(roles)+" keep", 1)
		}
		if c.UntilErased {
			text += ", until they delete it"
		} else {
			text += fmt.Sprintf(", for %d days after the last change", int(c.Retention().Hours()/24))
		}
		text += ", for: " + c.Purpose + "."
		flag := "personal"
		because = append(because, "people keep their own data in it")
		if seen := c.ShownTo(); seen != "" {
			text += " " + seen
		} else {
			text += " Nobody sees it but the one who wrote it and your staff."
		}
		for _, f := range c.Fields {
			if f.Kind == form.Formula {
				text += fmt.Sprintf(" %s is worked out, as %s.", quoted([]form.Field{f}), f.Formula)
			}
		}
		for _, f := range c.Fields {
			if f.By == memberdata.ByPlace {
				text += " " + quoted([]form.Field{f}) + " is where somebody is, when they press for it."
			}
		}
		if c.Offline {
			text += " One can be added without a connection: " + waitsOnADevice + "."
		}
		if c.Remind != nil {
			text += " " + remindsOf(c, c.Remind) + "."
		}
		if c.Places != nil {
			text += " T" + placesOf(c, c.Places)[1:] + "."
		}
		if may := c.FieldsFor(who(memberdata.Member), memberdata.Change); len(may) > 0 {
			text += " Other people with an account can change " + labelled(c, may) + "."
		}
		for _, role := range c.RolesThat(memberdata.Change) {
			text += fmt.Sprintf(" People with the role %s can change %s.", memberdata.RoleSays(role),
				labelled(c, c.FieldsFor(memberdata.Who{Kind: memberdata.Role, Name: role}, memberdata.Change)))
		}
		for _, f := range c.Links() {
			text += fmt.Sprintf(" %s says which of %s it belongs to.", quoted([]form.Field{f}), f.In)
		}
		if may := c.FieldsFor(who(memberdata.Staff), memberdata.Change); len(may) > 0 {
			text += " Your staff set " + labelled(c, may) + "."
		}
		text += p.jobsAt(c.Rules)
		if len(c.Shared(false)) > 0 {
			flag = "public"
			because = append(because, "anybody who visits can read what people put in it")
		} else if len(c.Totalled(false)) > 0 {
			because = append(because, totalsAgain)
		}
		for _, f := range c.Fields {
			for _, w := range words(f.Name + " " + f.Label) {
				if specialWords[w] {
					flag = "special"
					because = append(because, "it stores what looks like special-category personal data")
				}
			}
		}
		lines = append(lines, Line{Text: text, Flag: flag})
	}
	for _, a := range p.AppParts {
		var says []string
		if len(a.Fields) > 0 {
			says = append(says, "adds "+quoted(a.Fields)+" to it")
			because = append(because, "people keep their own data in it")
		}
		for _, ch := range a.Changes {
			says = append(says, ch.says())
		}
		for _, r := range a.Rules {
			whom, does := "", map[string]string{memberdata.Read: "read", memberdata.Change: "change", memberdata.Create: "add", memberdata.Approve: "decide"}[r.May]
			switch r.Who {
			case memberdata.Owner:
				whom = "whoever wrote one"
			case memberdata.Member:
				whom = "anybody with an account"
			case memberdata.Anyone:
				whom = "anybody who visits"
				again := "anybody who visits can read what people put in it"
				if r.May == memberdata.Total {
					again = totalsAgain
				}
				because = append(because, again)
			case memberdata.Staff:
				whom = "your staff"
			default:
				if role, ok := strings.CutPrefix(r.Who, memberdata.Role+":"); ok {
					whom = "people with the role " + memberdata.RoleSays(role)
					break
				}
				whom = "the job " + strings.TrimPrefix(r.Who, memberdata.Agent+":")
			}
			if r.May == memberdata.Total {
				does = "see totals of"
			}
			says = append(says, fmt.Sprintf("%s may %s %s", whom, does, strings.Join(r.Fields, ", ")))
		}
		if a.History {
			says = append(says, "it keeps what each said before, shown to whoever may read it")
		}
		if a.Offline {
			says = append(says, waitsOnADevice)
		}
		if a.Remind != nil {
			says = append(says, remindsOf(&memberdata.Collection{Fields: a.Fields}, a.Remind))
		}
		if a.Places != nil {
			says = append(says, placesOf(&memberdata.Collection{Fields: a.Fields}, a.Places))
		}
		lines = append(lines, Line{Text: fmt.Sprintf("What people keep in %s: %s", a.Of, strings.Join(says, "; ")), Flag: "personal"})
	}
	if p.Accounts != "" {
		how := "anybody may make one"
		if p.Accounts == AccountsInvite {
			how = "for people you invite"
		}
		lines = append(lines, Line{Text: "It needs accounts, which people sign in to with a passkey. A site with none gets them, " +
			how + "; a site that has them keeps them as they are", Flag: "personal"})
	}
	return lines, because
}

// remindsOf is who is reminded of what, and what it takes.
func remindsOf(c *memberdata.Collection, r *memberdata.Remind) string {
	day := r.On
	if f, ok := c.Field(r.On); ok {
		day = strings.TrimSpace(f.Label)
	}
	when := "on the day"
	if r.Before == 1 {
		when = "the day before"
	} else if r.Before > 1 {
		when = fmt.Sprintf("%d days before", r.Before)
	}
	whom := "Whoever wrote one"
	for _, role := range r.Roles {
		whom += ", and people with the role " + memberdata.RoleSays(role) + ","
	}
	return fmt.Sprintf("%s may have their device remind them of “%s” in the morning, %s, for as long as they are signed in there. "+
		"It is sent through the notification service of their browser, encrypted, and turns the site's notifications on (app.push)", strings.TrimSuffix(whom, ","), day, when)
}

const totalsAgain = "anybody who visits can see totals of what people put in it"

// jobsAt says what rules let the package's jobs do, one sentence each.
func (p *Package) jobsAt(rules []memberdata.Rule) string {
	out := ""
	for _, m := range p.Agents {
		var reads, sets []string
		for _, r := range rules {
			if r.Who == memberdata.Agent+":"+m.Name {
				if r.May == memberdata.Change {
					sets = append(sets, r.Fields...)
				} else {
					reads = append(reads, r.Fields...)
				}
			}
		}
		if len(reads) > 0 {
			out += fmt.Sprintf(" The job %s reads %s", m.Name, strings.Join(reads, ", "))
			if len(sets) > 0 {
				out += " and fills in " + strings.Join(sets, ", ")
			}
			out += "."
		}
	}
	return out
}

// -- as a model writes it -------------------------------------------------------

// AppDraft is app data as a model says it.
type AppDraft struct {
	Name    string       `json:"name"`
	Title   string       `json:"title"`
	Intro   string       `json:"intro"`
	Fields  []form.Field `json:"fields"`
	Notice  string       `json:"notice"`
	Purpose string       `json:"purpose"`
	Basis   string       `json:"basis"`
	// SeenBy is who sees one beside its writer and the staff: nobody,
	// members or everybody. Private are the fields they do not see.
	SeenBy  string   `json:"seen_by"`
	Private []string `json:"private"`
	// MembersChange are the fields anybody with an account may change, and
	// StaffChange those only the staff do.
	MembersChange []string `json:"members_change"`
	StaffChange   []string `json:"staff_change"`
	// KeepDays is how long one is kept after it last changed; zero is until
	// its writer deletes it.
	KeepDays int  `json:"keep_days"`
	Named    bool `json:"named"`
	Review   bool `json:"review"`
	// Totals lets people who may not read them see what some fields come to
	// for everybody together.
	Totals *TotalsDraft `json:"totals,omitempty"`
	// Roles are what people with a role see and do beside everybody else,
	// and AddedBy is who adds one: "anyone" with an account, or "roles",
	// only those whose role says add.
	Roles   []RoleDraft `json:"roles,omitempty"`
	AddedBy string      `json:"added_by,omitempty"`
	// History keeps what each said before.
	History bool `json:"history,omitempty"`
	// Offline lets one be added without a connection.
	Offline bool `json:"offline,omitempty"`
	// Remind has people reminded of a day in what is theirs.
	Remind *memberdata.Remind `json:"remind,omitempty"`
	// Places is how many there is room for.
	Places *memberdata.Places `json:"places,omitempty"`
	// Optional are fields app data has already that no longer have to be
	// answered.
	Optional []string `json:"optional,omitempty"`
}

// waitsOnADevice is what adding without a connection comes to, for whoever
// decides on it.
const waitsOnADevice = "what somebody adds without a connection waits on their own device until there is one, with the names it may belong to"

// RoleDraft is what people with a role, such as manager, may do with one:
// which fields they read (all of them when it names none) and change, which
// they decide, and whether they add one.
type RoleDraft struct {
	Role   string   `json:"role"`
	Read   []string `json:"read,omitempty"`
	Change []string `json:"change,omitempty"`
	Decide []string `json:"decide,omitempty"`
	Add    bool     `json:"add,omitempty"`
}

// decided are the fields a role decides, which nobody writes when they ask.
func (d AppDraft) decided() []string {
	var out []string
	for _, r := range d.Roles {
		out = append(out, r.Decide...)
	}
	return out
}

// roleRules are the rules for the draft's roles, over the fields there are:
// those that are new, where fresh is not nil, for a role that reads one
// already.
func (d AppDraft) roleRules(fields []form.Field, writes []string, reads func(role string) []string) ([]memberdata.Rule, error) {
	var out []memberdata.Rule
	for _, r := range d.Roles {
		role := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(r.Role), " ", "-"))
		if memberdata.ValidRole(role) != nil {
			return nil, fmt.Errorf("roles: %q is not a usable role; a role is one or two plain words, such as manager", clip(r.Role, 40))
		}
		what := "the role " + role
		if err := errors.Join(namesOf(what, r.Read, fields), namesOf(what, r.Change, fields), namesOf(what, r.Decide, fields)); err != nil {
			return nil, err
		}
		read := r.Read
		if len(read) == 0 {
			for _, f := range fields {
				if !f.Sensitive {
					read = append(read, f.Name)
				}
			}
		}
		// Nobody changes or decides what they are not shown, so saying one
		// says the other.
		read = slices.Concat(read, r.Change, r.Decide)
		in := func(names []string, not []string) (some []string) {
			for _, f := range fields {
				if slices.Contains(names, f.Name) && !slices.Contains(not, f.Name) {
					some = append(some, f.Name)
				}
			}
			return some
		}
		add := func(may string, some []string) {
			if len(some) > 0 {
				out = append(out, memberdata.Rule{Who: memberdata.Role + ":" + role, May: may, Fields: some})
			}
		}
		add(memberdata.Read, in(read, reads(role)))
		if r.Add {
			add(memberdata.Create, writes)
		}
		add(memberdata.Change, in(r.Change, d.decided()))
		add(memberdata.Approve, in(r.Decide, nil))
	}
	return out, nil
}

func (d AppDraft) byRoles() (bool, error) {
	switch strings.ToLower(strings.TrimSpace(d.AddedBy)) {
	case "", "anyone", "members", "everybody":
		return false, nil
	case "roles":
		if !slices.ContainsFunc(d.Roles, func(r RoleDraft) bool { return r.Add }) {
			return false, errors.New(`added_by is "roles", and no role says add`)
		}
		return true, nil
	}
	return false, fmt.Errorf(`added_by is "anyone" or "roles", and not %q`, clip(d.AddedBy, 40))
}

// TotalsDraft is who sees totals, "members" or "everybody", of which fields,
// and of how many people at least.
type TotalsDraft struct {
	SeenBy string   `json:"seen_by"`
	Fields []string `json:"fields"`
	Least  int      `json:"smallest_group,omitempty"`
}

func (d AppDraft) totals(fields []form.Field) ([]memberdata.Rule, error) {
	if d.Totals == nil {
		return nil, nil
	}
	who := map[string]string{"": memberdata.Member, "members": memberdata.Member, "everybody": memberdata.Anyone}[strings.ToLower(strings.TrimSpace(d.Totals.SeenBy))]
	if who == "" {
		return nil, fmt.Errorf(`totals: seen_by is "members" or "everybody", and not %q`, clip(d.Totals.SeenBy, 40))
	}
	if err := namesOf("totals", d.Totals.Fields, append(slices.Clone(fields), form.Field{Name: memberdata.Added})); err != nil {
		return nil, err
	}
	return []memberdata.Rule{{Who: who, May: memberdata.Total, Fields: d.Totals.Fields, Least: d.Totals.Least}}, nil
}

// AppDataPrompt is how a model is told to write app data.
const AppDataPrompt = `- app_data: what the people who use the app keep in it, signed in to an account: their tasks, orders, requests, listings, bookmarks, answers. [{name, title, fields: [{name, label, kind, required, choices, accept}], seen_by, private: [FIELD], members_change: [FIELD], staff_change: [FIELD], keep_days, named, review, notice, purpose, basis}].
  kind is line, para, email, number, date, choice (with choices), agree, file or record. A file field keeps a photograph or a document with the record, such as a picture of the damage or a signed certificate, and accept says which: ["image"], ["document"] (a PDF) or both, and "text", "audio" or "video" for those. It is shown to whoever sees the field, a picture as one, and on a phone it offers the camera. A job cannot write one. The writer sees, changes and deletes their own. seen_by is who else sees one: "nobody" (only them and the staff), "members" (anybody with an account) or "everybody" (anybody who visits); private are the fields those others do not see. members_change are fields anybody with an account may change on anybody's, such as a task's status. staff_change are fields only the staff set, such as a decision. named shows the writer's name to the others. review makes one wait for a person before others see it: say true when seen_by is "everybody". keep_days is left out to keep one until its writer deletes it.
  A field of the kind record says which record of another app data this one belongs to: {name: "project", label: "Project", kind: "record", in: "projects"}, for the tasks of a project, the hours on a job or the notes of a client. People choose it by its name, and its page lists what belongs to it, with a button to add one. Declare both; each needs a page that shows it.
  roles: [{role, read: [FIELD], change: [FIELD], decide: [FIELD], add}] is for a team where some see or do more: a manager who sees everybody's hours and approves them, a dispatcher who gives out jobs. Everybody without a role still has only what seen_by says, so say "nobody" and a role that reads when only some may see them. read is left out for every field. decide is a field that only somebody with the role sets, on what others asked for and never on their own: a choice such as Approved or Declined, with nobody writing it when they ask; the app shows them what waits, and a decision falls when what was decided on is changed. add with added_by: "roles" is for what only some may start, such as projects. The owner gives people their roles on the Members screen or with the invitation. history: true keeps what each said before and who changed it: say it for hours, money, stock and anything decided.
  Three kinds are for a phone in the hand: scan (a barcode or QR code read by the camera, and typed where it cannot be; one can then be found by scanning it), place (where somebody is, when they press for it) and sign (a signature drawn with a finger). offline: true lets people add one without a connection: it waits on their phone and is sent when there is one. Say it for work done away from a desk: on a site, on the road, in a store room, in a field. It cannot be said where a field is sensitive. remind: {on: a date field, before: days, roles: [ROLE], unless: {CHOICE FIELD: [CHOICES that mean it is done with]}} has the writer's own device remind them in the morning of a day that comes, such as a visit, a deadline or a certificate that runs out; roles are reminded as well. Say it when missing the day costs somebody something. The app has a button to print one, or all of them, or save them as PDF: build none.
  notice tells the writer what happens to it, purpose is what it is for, basis is contract, legitimate-interests or consent (which needs a required agree field).
  Use app_data for what the app's users write, and collections for what the staff write. A page shows it, and lets people add to it and change it, with a section {"app_data": {"name": NAME, "title": "...", "view": "list", "cards", "table" or "board", "group": the choice field a board's columns are, "whose": "everybody" or "mine"}}. That section has the form, the search and the buttons: write no form for it.
  A field may also be worked out from the others of the same record, and is asked of nobody: {name, label, kind: "formula", formula, unit, decimals}. A formula has numbers, "words", the names of fields declared above it (number, date, choice, agree), + - * / ( ), = != < <= > >=, and, or, not, if(condition, value, otherwise), sum, average, min, max, round(x, 2), abs, days(from, to) and today(): price * quantity, or if(score >= 15, "High", "Low"). unit, such as £, kg or hours, and decimals are for a number and for a formula that comes to one.
  Figures and charts of it are the same section with another view: "figures" with figures: [{label, show, of, where, last_days}]; "bars" with group a choice field, or a record field for one bar each, such as hours by project; "columns" or "line" with group a date field, or "added" for the day each was added, and every: "day", "week" or "month". show is count, sum, average, lowest or highest, of is the number or formula it is of, split is a second choice drawn in colours, where is {FIELD: VALUE or [VALUES]}, last_days counts back from today by date, a date field, or by the day each was added.
  They are worked out from what whoever looks may read, so somebody who sees only their own sees their own figures. Only when the person asks that people see figures of records they may not read, say totals: {seen_by: "members" or "everybody", fields: [every FIELD those figures use, and "added"], smallest_group: 5} with the app data, and whose: "totals" in the section. No total is shown of fewer people than smallest_group.
  places: {most: 20, per: [FIELD], of: a number field, unless: {CHOICE FIELD: [CHOICES that free the place again]}} is how many there is room for: no more than most among those with the same answer in every field of per. Twenty climbers in one session is most: 20, per: ["day", "time"], of: "climbers"; one booking of a court at an hour is most: 1, per: ["court", "day", "time"]; forty at an event is most: 40. The program holds everybody to it, also two who send at the same moment, and tells them when it is full. Say it for whatever can fill up or be taken twice, make those fields required, and never promise a limit without it.
  To add to app data the site already has, name it and give only what is new: new fields, places, who may change them. A field it has already is named again only to change its label, its choices (all of them) or that it is required; its kind stays, and what people wrote stays.
- accounts: who may make an account when the app needs them: "open" (anybody) or "invite" (those the owner invites). Say "invite" for a team, a class or a club.
`

// aroundAppData finds app data of the site by name.
func (a Around) appData(name string) *memberdata.Collection {
	for i := range a.AppData {
		if a.AppData[i].Name == name {
			return &a.AppData[i]
		}
	}
	return nil
}

// compileAppData turns what a model said of the app's data into
// declarations, or additions to what the site has.
func compileAppData(p *Package, drafts []AppDraft, accounts string, around Around) []error {
	defer func() { p.Accounts = p.accountsFor(accounts) }()
	var problems []error
	for _, d := range drafts {
		d.Name = strings.TrimSpace(d.Name)
		if have := around.appData(d.Name); have != nil {
			part, err := d.addition(have)
			if err == nil {
				_, err = part.With(*have)
			}
			if err != nil {
				problems = append(problems, fmt.Errorf("the app data %q, which the site has: %w", clip(d.Name, 48), err))
				continue
			}
			p.AppParts = append(p.AppParts, part)
			continue
		}
		c, err := d.collection()
		if err == nil {
			err = c.Validate()
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("the app data %q: %w", clip(d.Name, 48), err))
			continue
		}
		p.AppData = append(p.AppData, c)
	}
	return append(problems, p.checkLinks(around)...)
}

// checkLinks holds each field that says which record of another app data one
// belongs to, to app data there is: the package's own, or the site's. One
// that names none is left to its own check.
func (p *Package) checkLinks(around Around) (problems []error) {
	check := func(of string, fields []form.Field) {
		for _, f := range fields {
			if f.Kind != form.Record || f.In == "" {
				continue
			}
			if _, there := p.appFields(f.In, around); !there {
				problems = append(problems, fmt.Errorf("the app data %q: %s says which of %q it belongs to, and there is no app data called that; "+
					"declare it too", of, f.Name, clip(f.In, 48)))
			}
		}
	}
	for _, c := range p.AppData {
		check(c.Name, c.Fields)
	}
	for _, a := range p.AppParts {
		check(a.Of, a.Fields)
	}
	return problems
}

// checkAppPages holds every page's app_data sections to app data there is.
func (p *Package) checkAppPages(around Around) []error {
	var problems []error
	for _, pg := range p.Pages {
		for _, s := range sectionsOf(pg.Body, "app_data") {
			if err := p.checkAppSection(s, around); err != nil {
				problems = append(problems, fmt.Errorf("page %s: %w", pg.Name, err))
			}
		}
	}
	return problems
}

// dropAppSections takes the app_data sections that cannot work off a built
// site's pages, and says so.
func (p *Package) dropAppSections(around Around) (notes []string) {
	for _, pg := range p.Pages {
		secs, _ := pg.Body["sections"].([]any)
		var kept []any
		for _, s := range secs {
			m, _ := s.(map[string]any)
			if f, ok := m["app_data"].(map[string]any); ok {
				if err := p.checkAppSection(f, around); err != nil {
					notes = append(notes, fmt.Sprintf("page %s: left out a part of it, because %v", pg.Name, err))
					continue
				}
			}
			kept = append(kept, s)
		}
		if len(kept) < len(secs) {
			pg.Body["sections"] = kept
		}
	}
	return notes
}

// accountsFor is the accounts a package's app data needs: what was said,
// and otherwise the safe one. People who see each other's work are a
// group somebody is let in to; people who see only their own are not.
func (p *Package) accountsFor(said string) string {
	if len(p.AppData) == 0 {
		return ""
	}
	switch said = strings.ToLower(strings.TrimSpace(said)); said {
	case AccountsOpen, AccountsInvite:
		return said
	}
	for i := range p.AppData {
		c := &p.AppData[i]
		if len(c.Others()) > len(c.Shared(false)) || c.Allows(memberdata.Who{Kind: memberdata.Member}, memberdata.Change) {
			return AccountsInvite
		}
	}
	return AccountsOpen
}

// namesOf holds the names in a list to the fields there are.
func namesOf(what string, names []string, fields []form.Field) error {
	for _, n := range names {
		if !slices.ContainsFunc(fields, func(f form.Field) bool { return f.Name == n }) {
			return fmt.Errorf("%s names %q, which is not one of its fields", what, clip(n, 48))
		}
	}
	return nil
}

// rules are what the draft's words come to, for some of its fields.
// have is the collection they are added to, if there is one.
func (d AppDraft) rules(fields []form.Field, have *memberdata.Collection, member, anyone bool) ([]memberdata.Rule, error) {
	if err := errors.Join(namesOf("private", d.Private, fields), namesOf("members_change", d.MembersChange, fields),
		namesOf("staff_change", d.StaffChange, fields)); err != nil {
		return nil, err
	}
	only, err := d.byRoles()
	if err != nil {
		return nil, err
	}
	decided := d.decided()
	var all, writes, open []string
	for _, f := range fields {
		all = append(all, f.Name)
		if !slices.Contains(d.StaffChange, f.Name) && !slices.Contains(decided, f.Name) && f.Kind != form.Formula {
			writes = append(writes, f.Name)
		}
		if !slices.Contains(d.Private, f.Name) && !f.Sensitive {
			open = append(open, f.Name)
		}
	}
	// What is worked out from something others do not see would tell it.
	whole := memberdata.Collection{Fields: fields}
	var shown []string
	if have != nil {
		whole.Fields, shown = append(slices.Clone(have.Fields), fields...), have.Shared(!anyone)
	}
	open = slices.DeleteFunc(open, func(f string) bool {
		return slices.ContainsFunc(whole.From(f), func(x string) bool { return !slices.Contains(open, x) && !slices.Contains(shown, x) })
	})
	for _, f := range d.MembersChange {
		if !slices.Contains(open, f) {
			return nil, fmt.Errorf("members_change names %q, which other people do not see", f)
		}
	}
	var out []memberdata.Rule
	add := func(who, may string, fields []string) {
		if len(fields) > 0 {
			out = append(out, memberdata.Rule{Who: who, May: may, Fields: fields})
		}
	}
	add(memberdata.Owner, memberdata.Read, all)
	if !only {
		add(memberdata.Owner, memberdata.Create, writes)
	}
	add(memberdata.Owner, memberdata.Change, writes)
	if member {
		add(memberdata.Member, memberdata.Read, open)
		add(memberdata.Member, memberdata.Change, d.MembersChange)
	}
	if anyone {
		add(memberdata.Anyone, memberdata.Read, open)
	}
	add(memberdata.Staff, memberdata.Read, all)
	add(memberdata.Staff, memberdata.Change, d.StaffChange)
	if have == nil {
		more, err := d.roleRules(fields, writes, func(string) []string { return nil })
		return append(out, more...), err
	}
	// Roles that read it read what is new, as anybody it is shown to does.
	for _, role := range have.RolesThat(memberdata.Read) {
		if !slices.ContainsFunc(d.Roles, func(r RoleDraft) bool { return r.Role == role }) {
			add(memberdata.Role+":"+role, memberdata.Read, open)
		}
	}
	more, err := d.roleRules(whole.Fields, writes, func(role string) []string {
		return have.FieldsFor(memberdata.Who{Kind: memberdata.Role, Name: role}, memberdata.Read)
	})
	return append(out, more...), err
}

func (d AppDraft) seenBy() (member, anyone bool, err error) {
	switch strings.ToLower(strings.TrimSpace(d.SeenBy)) {
	case "", "nobody":
		return false, false, nil
	case "members":
		return true, false, nil
	case "everybody":
		return true, true, nil
	}
	return false, false, fmt.Errorf(`seen_by is "nobody", "members" or "everybody", and not %q`, clip(d.SeenBy, 40))
}

// asDrafted is a collection as a model would have written it, for one to be
// shown what it is given to change.
func asDrafted(c *memberdata.Collection) AppDraft {
	d := AppDraft{Name: c.Name, Title: c.Title, Intro: c.Intro, Fields: c.Fields, Notice: c.Notice, Purpose: c.Purpose, Basis: c.Basis,
		SeenBy: "nobody", KeepDays: c.RetentionDays, Named: c.Signed, Review: c.Review,
		MembersChange: c.FieldsFor(memberdata.Who{Kind: memberdata.Member}, memberdata.Change),
		StaffChange:   c.FieldsFor(memberdata.Who{Kind: memberdata.Staff}, memberdata.Change)}
	d.History, d.Offline, d.Remind, d.Places = c.History, c.Offline, c.Remind, c.Places
	for _, role := range c.Roles() {
		may := func(what string) []string {
			return c.FieldsFor(memberdata.Who{Kind: memberdata.Role, Name: role}, what)
		}
		d.Roles = append(d.Roles, RoleDraft{Role: role, Read: may(memberdata.Read), Change: may(memberdata.Change),
			Decide: may(memberdata.Approve), Add: len(may(memberdata.Create)) > 0})
	}
	if len(d.Roles) > 0 && !c.Allows(memberdata.Who{Kind: memberdata.Owner}, memberdata.Create) {
		d.AddedBy = "roles"
	}
	for _, r := range c.Rules {
		if r.May == memberdata.Total {
			d.Totals = &TotalsDraft{SeenBy: map[string]string{memberdata.Member: "members", memberdata.Anyone: "everybody"}[r.Who], Fields: r.Fields, Least: r.Least}
		}
	}
	open := c.Shared(true)
	switch {
	case len(c.Shared(false)) > 0:
		d.SeenBy = "everybody"
	case len(open) > 0:
		d.SeenBy = "members"
	default:
		return d
	}
	for _, f := range c.Fields {
		if !slices.Contains(open, f.Name) && !f.Sensitive {
			d.Private = append(d.Private, f.Name)
		}
	}
	return d
}

func (d AppDraft) collection() (memberdata.Collection, error) {
	member, anyone, err := d.seenBy()
	if err != nil {
		return memberdata.Collection{}, err
	}
	if !member && len(d.MembersChange) > 0 {
		return memberdata.Collection{}, errors.New(`members_change needs seen_by "members" or "everybody": nobody changes what they do not see`)
	}
	totals, err := d.totals(d.Fields)
	if err != nil {
		return memberdata.Collection{}, err
	}
	c := memberdata.Collection{Name: d.Name, Title: strings.TrimSpace(plaintext.Clean(d.Title)), Intro: d.Intro,
		Notice: strings.TrimSpace(d.Notice), Purpose: strings.TrimSpace(d.Purpose), Basis: d.Basis,
		RetentionDays: d.KeepDays, UntilErased: d.KeepDays == 0, Signed: d.Named && (member || len(d.Roles) > 0), Review: d.Review && member, History: d.History,
		Offline: d.Offline, Remind: d.Remind, Places: d.Places}
	for _, f := range d.Fields {
		c.Fields = append(c.Fields, drafted(f))
	}
	if c.Title == "" {
		c.Title = strings.ReplaceAll(strings.ToUpper(c.Name[:min(1, len(c.Name))])+c.Name[min(1, len(c.Name)):], "-", " ")
	}
	if c.Notice == "" {
		c.Notice = "What you add here is kept in your account."
	}
	if c.Purpose == "" {
		c.Purpose = "to run the app you signed up for"
	}
	if c.Basis == "" {
		c.Basis = "contract"
	}
	c.Rules, err = d.rules(c.Fields, nil, member, anyone)
	c.Rules = append(append(c.Rules, totals...), memberdata.Rule{Who: memberdata.Owner, May: memberdata.Delete})
	return c, err
}

// drafted is a field as a model wrote it, put right where what it meant is
// plain.
func drafted(f form.Field) form.Field {
	f.When = nil
	// A model says the kind it means; it is an ordinary one, filled in so.
	switch by := string(f.Kind); by {
	case memberdata.ByScan, memberdata.ByPlace:
		f.Kind, f.By = form.Line, by
	case memberdata.BySign, "signature":
		f.Kind, f.By = form.File, memberdata.BySign
	}
	if f.By == memberdata.BySign {
		f.Accept = []string{"image"}
	}
	if f.Formula != "" && f.Kind == "" {
		f.Kind = form.Formula
	}
	if f.Kind == form.Formula {
		f.Required, f.Choices = false, nil
	}
	return f
}

// addition is what a draft adds to a collection there is: its new fields,
// shown to whoever the collection is shown to unless it says otherwise.
func (d AppDraft) addition(have *memberdata.Collection) (AppPart, error) {
	part := AppPart{Of: have.Name}
	for _, f := range d.Fields {
		f = drafted(f)
		if old, there := have.Field(f.Name); there {
			if old.Kind != f.Kind {
				return part, fmt.Errorf("%s is %s there, and what people wrote in it is not made %s", f.Name, old.Kind, f.Kind)
			}
			if ch, differs := d.changed(old, f); differs {
				part.Changes = append(part.Changes, ch)
			}
			continue
		}
		f.Required = false
		part.Fields = append(part.Fields, f)
	}
	fresh := func(names []string) []string {
		var out []string
		for _, n := range names {
			if _, there := have.Field(n); !there {
				out = append(out, n)
			}
		}
		return out
	}
	for _, name := range d.Optional {
		old, there := have.Field(name)
		if !there {
			return part, fmt.Errorf("optional names %q, which is not one of its fields", clip(name, 48))
		}
		if ch, differs := d.changed(old, form.Field{Name: name}); differs &&
			!slices.ContainsFunc(part.Changes, func(c FieldChange) bool { return c.Name == name }) {
			part.Changes = append(part.Changes, ch)
		}
	}
	d.Private, d.MembersChange, d.StaffChange = fresh(d.Private), fresh(d.MembersChange), fresh(d.StaffChange)
	member, anyone := len(have.Shared(true)) > 0, len(have.Shared(false)) > 0
	rules, err := d.rules(part.Fields, have, member, anyone)
	totals, wrong := d.totals(append(slices.Clone(have.Fields), part.Fields...))
	for _, r := range totals {
		if !hasRule(have.Rules, r) {
			rules = append(rules, r)
		}
	}
	part.Rules, err = rules, errors.Join(err, wrong)
	part.Rules = slices.DeleteFunc(part.Rules, func(r memberdata.Rule) bool { return hasRule(have.Rules, r) })
	part.History, part.Offline = d.History && !have.Keeps(), d.Offline && !have.Offline
	if d.Remind != nil && !reflect.DeepEqual(d.Remind, have.Remind) {
		part.Remind = d.Remind
	}
	if d.Places != nil && !reflect.DeepEqual(d.Places, have.Places) {
		part.Places, part.PlacesWas = d.Places, have.Places
	}
	if err == nil && part.empty() {
		err = errors.New("it says nothing the site does not have already. What can change is: more fields; the label, the choices and " +
			"required of a field there is (optional: [FIELD] for one that need not be answered any more); places; remind; history; offline; totals; and roles")
	}
	return part, err
}

// checkAppSection holds one app_data section to app data there is.
func (p *Package) checkAppSection(s map[string]any, around Around) error {
	name, _ := s["name"].(string)
	have, ok := p.appFields(name, around)
	if !ok {
		return fmt.Errorf("it shows the app data %q, and there is none", clip(name, 48))
	}
	if view, _ := s["view"].(string); view == "board" {
		group, _ := s["group"].(string)
		if f, ok := have.Field(group); !ok || f.Kind != form.Choice {
			return fmt.Errorf("a board of %s needs group, one of its fields of the kind choice", name)
		}
	}
	if err := have.CheckAsks(s); err != nil {
		return fmt.Errorf("a part that shows %s: %w", name, err)
	}
	return nil
}

// sectionsOf is a page's sections of one kind.
func sectionsOf(body map[string]any, kind string) []map[string]any {
	secs, _ := body["sections"].([]any)
	var out []map[string]any
	for _, s := range secs {
		if m, ok := s.(map[string]any); ok {
			if f, ok := m[kind].(map[string]any); ok {
				out = append(out, f)
			}
		}
	}
	return out
}

// jobRules lets a job at app data: the rules it needs, in the package's own
// declaration or as an addition to the site's. Nothing changes when they
// cannot be had.
func (p *Package) jobRules(job, of string, read, change []string, around Around) error {
	who := memberdata.Agent + ":" + job
	rules := []memberdata.Rule{{Who: who, May: memberdata.Read, Fields: read}}
	if len(change) > 0 {
		rules = append(rules, memberdata.Rule{Who: who, May: memberdata.Change, Fields: change})
	}
	for i := range p.AppData {
		if c := p.AppData[i]; c.Name == of {
			c.Rules = append(slices.Clone(c.Rules), rules...)
			leaveToJob(&c, change)
			if err := c.Validate(); err != nil {
				return err
			}
			p.AppData[i] = c
			return nil
		}
	}
	have := around.appData(of)
	if have == nil {
		return fmt.Errorf("there is no app data called %q", clip(of, 48))
	}
	part, i := AppPart{Of: of}, slices.IndexFunc(p.AppParts, func(a AppPart) bool { return a.Of == of })
	if i >= 0 {
		part = p.AppParts[i]
	}
	part.Rules = append(slices.Clone(part.Rules), rules...)
	if _, err := part.With(*have); err != nil {
		return err
	}
	if i < 0 {
		p.AppParts = append(p.AppParts, part)
	} else {
		p.AppParts[i] = part
	}
	return nil
}

// leaveToJob stops asking whoever adds a record for the fields a job fills
// in: a form that wants a summary, and a job that writes one, leave somebody
// wondering which it is. They may put it right afterwards, where the rules
// let them.
func leaveToJob(c *memberdata.Collection, fills []string) {
	for i, r := range c.Rules {
		if r.Who != memberdata.Owner || r.May != memberdata.Create {
			continue
		}
		var asked []string
		for _, f := range r.Fields {
			if fl, _ := c.Field(f); fl.Required || !slices.Contains(fills, f) {
				asked = append(asked, f)
			}
		}
		if len(asked) > 0 {
			c.Rules[i].Fields = asked
		}
	}
}

// appFields is app data a job may name, with what this package adds to it.
func (p *Package) appFields(of string, around Around) (*memberdata.Collection, bool) {
	for i := range p.AppData {
		if p.AppData[i].Name == of {
			return &p.AppData[i], true
		}
	}
	have := around.appData(of)
	if have == nil {
		return nil, false
	}
	for _, a := range p.AppParts {
		if a.Of == of {
			if c, err := a.With(*have); err == nil {
				return &c, true
			}
		}
	}
	return have, true
}
