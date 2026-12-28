// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"cmp"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// What a team sees beside the records themselves: what each belongs to and
// what belongs to it, what it said before, and which wait for a decision.
//
// All of it is asked as whoever looks. A task's project is named to somebody
// who may read the project, and is a project they are not shown to anybody
// else, on the task and in the list to choose from alike.

// readerOf is a signed-in member as the rules know them; nobody has no id.
func readerOf(m member.Member) memberdata.Reader {
	return memberdata.Reader{ID: m.ID, Roles: m.Roles}
}

const (
	appLinkField = string(form.Record)
	// appChoose is the most records a list to choose from has, and appUpto
	// how many of what belongs to a record its page shows.
	appChoose = 400
	appUpto   = 25
)

// appOf is a record the list is narrowed to, and how its address says so.
type appOf struct{ Label, Says, Param, Value string }

// appStep is one change of a record, as it is read.
type appStep struct {
	When, Stamp, By string
	Said            []appSaid
}

type appSaid struct{ Label, Was, Now string }

// appUnder is the records of one collection that belong to a record.
type appUnder struct {
	Title, Button, Add, All string
	Rows                    []appItem
	Total                   int
}

// linker finds other records for somebody, once for each page drawn.
type linker struct {
	st     *Site
	who    memberdata.Reader
	sample bool

	set  *memberdata.Set
	seen map[string]*linked
	at   map[string]string
}

type linked struct {
	c    *memberdata.Collection
	recs []memberdata.Record // those shown to them, newest first
	by   map[string]int
}

func (st *Site) linking(m member.Member) *linker { return &linker{st: st, who: readerOf(m)} }

// shown is the records of a collection that whoever looks is shown.
func (l *linker) shown(coll string) *linked {
	if x, ok := l.seen[coll]; ok {
		return x
	}
	if l.seen == nil {
		l.seen = map[string]*linked{}
	}
	x := &linked{by: map[string]int{}}
	l.seen[coll] = x
	if l.sample || l.st == nil || !l.st.memberDataOn() {
		return x
	}
	if x.c, _ = l.st.ownedCollection(coll); x.c == nil {
		return x
	}
	recs, _, _, err := l.st.MemberData.Store.Look(coll)
	if err != nil {
		return x
	}
	for _, r := range x.c.WorkedAll(recs, l.st.formsNow()) {
		if len(x.c.Reads(r, l.who)) > 0 {
			x.by[r.ID] = len(x.recs)
			x.recs = append(x.recs, r)
		}
	}
	return x
}

func (l *linker) title(x *linked, r memberdata.Record) string {
	return x.c.Called(r, x.c.Reads(r, l.who), l.st.siteLang())
}

// says is a record as another names it, and where it is shown.
func (l *linker) says(coll, id string) (text, href string) {
	if l.sample {
		return "Example " + id, ""
	}
	x := l.shown(coll)
	i, ok := x.by[id]
	if !ok {
		// Whether it went or was never theirs to see is not said.
		return "Not shown to you", ""
	}
	if at := l.page(coll); at != "" {
		href = at + "=" + id + "#app-" + at[strings.Index(at, "?")+1:]
	}
	return l.title(x, x.recs[i]), href
}

// word is what a field says, for somebody searching.
func (l *linker) word(c *memberdata.Collection, field, value string) string {
	if fl, _ := c.Field(field); fl.Kind == form.Record && value != "" {
		s, _ := l.says(fl.In, value)
		return s
	}
	return value
}

// page is a page's address up to a record's id, of a page that shows a
// collection's records to whoever looks: "/tasks?tasks".
func (l *linker) page(coll string) string {
	if at, ok := l.at[coll]; ok {
		return at
	}
	if l.at == nil {
		l.at = map[string]string{}
	}
	found := ""
	look := func(name string, body any) {
		x := l.shown(coll)
		for i, d := range appSections(body) {
			if x.c == nil || textOf(d, "name") != coll {
				continue
			}
			if look := lookOf(x.c, d, i+1); len(look.asks.Figures) == 0 && !look.mine {
				if at := PagePath(name) + "?" + look.key; found == "" || at < found {
					found = at
				}
			}
		}
	}
	if pages, _, err := l.st.pages(); err == nil {
		for name, body := range pages {
			look(name, body)
		}
	}
	if found == "" && l.who.ID != "" {
		if pages, err := l.st.membersOnlyPages(); err == nil {
			for name, body := range pages {
				look(name, body)
			}
		}
	}
	l.at[coll] = found
	return found
}

// choices gives each field that names a record the records to choose from,
// the one it names among them.
func (l *linker) choices(c *memberdata.Collection, fields []appField) []appField {
	for i := range fields {
		if fl, _ := c.Field(fields[i].Name); fl.Kind == form.Record {
			fields[i].Options, fields[i].More = l.options(fl.In, fields[i].Value)
		}
	}
	return fields
}

// owned is choices for a member's own pages.
func (l *linker) owned(c *memberdata.Collection, fields []ownedField) []ownedField {
	for i := range fields {
		if fl, _ := c.Field(fields[i].Name); fl.Kind == form.Record {
			fields[i].Options, _ = l.options(fl.In, fields[i].Value)
		}
	}
	return fields
}

func (l *linker) options(coll, now string) (out []appOption, more bool) {
	x := l.shown(coll)
	recs := x.recs
	if more = len(recs) > appChoose; more {
		recs = recs[:appChoose]
	}
	has := false
	for _, r := range recs {
		out = append(out, appOption{Value: r.ID, Label: l.title(x, r), On: r.ID == now})
		has = has || r.ID == now
	}
	slices.SortStableFunc(out, func(a, b appOption) int {
		return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})
	if now != "" && !has {
		says, _ := l.says(coll, now)
		out = append([]appOption{{Value: now, Label: says, On: true}}, out...)
	}
	return out, more
}

// fit refuses a record that whoever writes is not shown, in the words for one
// that is not there.
func (l *linker) fit(c *memberdata.Collection, taken memberdata.Taken, had *memberdata.Record) error {
	return c.Linked(taken, had, func(coll, id string) bool { _, ok := l.shown(coll).by[id]; return ok })
}

// addedTo is what a new record belongs to when somebody came to add one from
// the page of another.
func addedTo(c *memberdata.Collection, key string, args map[string]string) map[string]string {
	out := map[string]string{}
	for _, fl := range c.Links() {
		if id := args[key+"-in-"+fl.Name]; id != "" {
			out[fl.Name] = id
		}
	}
	return out
}

// under is what belongs to a record, of each collection that has a page.
func (l *linker) under(c *memberdata.Collection, r memberdata.Record) []appUnder {
	set, err := l.st.MemberData.Set()
	if err != nil {
		return nil
	}
	var out []appUnder
	for i := range set.Collections {
		child := &set.Collections[i]
		for _, fl := range child.Links() {
			if fl.In != c.Name {
				continue
			}
			at := l.page(child.Name)
			x := l.shown(child.Name)
			if at == "" || x.c == nil {
				continue
			}
			key := at[strings.Index(at, "?")+1:]
			end := "#app-" + key
			here := at[:strings.Index(at, "?")+1]
			u := appUnder{Title: child.Title}
			for _, k := range x.recs {
				reads := x.c.Reads(k, l.who)
				if k.Values[fl.Name] != r.ID || !slices.Contains(reads, fl.Name) {
					continue
				}
				if u.Total++; u.Total > appUpto {
					continue
				}
				it := appItem{ID: k.ID, Title: l.title(x, k), Href: at + "=" + k.ID + end, When: k.Created.Format("2 January 2006")}
				for _, f := range appFields(x.c, reads, k.Values) {
					// What it is at is worth a glance here: its choices and days.
					if f.Value != "" && len(it.Fields) < 3 && (f.Kind == string(form.Choice) || f.Kind == string(form.Date)) {
						it.Fields = append(it.Fields, f)
					}
				}
				u.Rows = append(u.Rows, it)
			}
			if u.Total > len(u.Rows) {
				u.All = here + key + "-is-" + fl.Name + "=" + r.ID + end
			}
			if slices.Contains(x.c.Creates(l.who), fl.Name) {
				u.Button, u.Add = "Add to it", here+key+"-in-"+fl.Name+"="+r.ID+end
			}
			if u.Total > 0 || u.Add != "" {
				out = append(out, u)
			}
		}
	}
	return out
}

// pastOf is what a record said before, as whoever looks may read it.
func (st *Site) pastOf(c *memberdata.Collection, r memberdata.Record, m member.Member, links *linker) []appStep {
	var out []appStep
	for _, s := range c.Past(r, readerOf(m)) {
		x := appStep{When: s.At.Format("2 January 2006, 15:04"), Stamp: s.At.Format("2006-01-02T15:04:05Z07:00"), By: st.whoDid(s, m)}
		for _, said := range s.Said {
			fl, ok := c.Field(said.Field)
			if !ok {
				continue
			}
			read := func(v string) string {
				if fl.Kind == form.Record {
					return links.word(c, fl.Name, v)
				}
				return appField{Kind: string(fl.Kind), Value: v, Says: memberdata.Written(fl, v, st.siteLang())}.Past()
			}
			x.Said = append(x.Said, appSaid{Label: labelOf(fl), Was: read(said.Was), Now: read(said.Now)})
		}
		if len(x.Said) > 0 {
			out = append(out, x)
		}
	}
	return out
}

// Past is Shown for something that may not have been given.
func (f appField) Past() string {
	if f.Value == "" && f.Kind != string(form.Agree) {
		return ""
	}
	return f.Shown()
}

// whoDid is whoever made a change, by the name on their account: those shown
// a record's history are shown who made it, and its owner was told so.
func (st *Site) whoDid(s memberdata.Step, m member.Member) string {
	kind, name := s.Who()
	switch kind {
	case memberdata.Member:
		if name == m.ID {
			return "You"
		}
		if who, err := st.Members.Store.Get(name); err == nil {
			return who.Name
		}
		return "Somebody who has left"
	case memberdata.Agent:
		return "The app"
	}
	return "The site's staff"
}

func labelOf(fl form.Field) string { return cmp.Or(fl.Label, fl.Name) }
