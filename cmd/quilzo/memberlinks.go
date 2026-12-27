// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// memberLinks names the records that others belong to, to a member of staff
// or an agent: only those of a collection whoever asks may read, under the
// same permission and the same rules as reading them there.
type memberLinks struct {
	root        string
	by          *Caller
	atInterface bool
	seen        map[string]*linkedIn
}

type linkedIn struct {
	title string
	names map[string]string // by a record's id
	order []string          // newest first
}

// linksOffered is the most records a list to choose from has.
const linksOffered = 400

func (l *memberLinks) open(in string) *linkedIn {
	if x, ok := l.seen[in]; ok {
		return x
	}
	if l.seen == nil {
		l.seen = map[string]*linkedIn{}
	}
	x := &linkedIn{title: in, names: map[string]string{}}
	l.seen[in] = x
	_, c, err := memberCollection(l.root, in)
	if err != nil {
		return x
	}
	x.title = c.Title
	_, reads, err := memberDataMay(l.root, l.by, c, memberdata.Read, l.atInterface)
	if err != nil {
		return x
	}
	st, err := heldMemberData(l.root)
	if st == nil || err != nil {
		return x
	}
	recs, _, _, err := st.Look(in)
	if err != nil {
		return x
	}
	for _, r := range recs {
		x.names[r.ID] = c.Called(r, reads, "en")
		x.order = append(x.order, r.ID)
	}
	return x
}

// says is a record as another names it.
func (l *memberLinks) says(in, id string) string {
	if name, ok := l.open(in).names[id]; ok {
		return name
	}
	return "Not there, or not yours to read"
}

// has is whether there is such a record, to somebody who may read it.
func (l *memberLinks) has(in, id string) bool { _, ok := l.open(in).names[id]; return ok }

// offered is the records to choose from, the one named now among them.
func (l *memberLinks) offered(in, now string) []admin.MemberChoice {
	x := l.open(in)
	ids := x.order[:min(len(x.order), linksOffered)]
	var out []admin.MemberChoice
	for _, id := range ids {
		out = append(out, admin.MemberChoice{Value: id, Label: x.names[id]})
	}
	slices.SortStableFunc(out, func(a, b admin.MemberChoice) int {
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})
	if now != "" && !slices.Contains(ids, now) {
		out = append([]admin.MemberChoice{{Value: now, Label: l.says(in, now)}}, out...)
	}
	return out
}

// find is the record somebody means by what a spreadsheet says: its id, or
// the name it goes by when only one does.
func (l *memberLinks) find(in, said string) (id, why string) {
	said = strings.TrimSpace(said)
	x := l.open(in)
	if said == "" || l.has(in, said) {
		return said, ""
	}
	n := 0
	for _, r := range x.order {
		if strings.EqualFold(strings.Join(strings.Fields(x.names[r]), " "), strings.Join(strings.Fields(said), " ")) {
			id, n = r, n+1
		}
	}
	switch n {
	case 0:
		return "", fmt.Sprintf("nothing in %s is called %q", x.title, clip(said, 60))
	case 1:
		return id, ""
	}
	return "", fmt.Sprintf("%d in %s are called %q, so give the id of the one that is meant", n, x.title, clip(said, 60))
}

// finds puts the id of the record meant in each field that names one.
func (l *memberLinks) finds(c *memberdata.Collection, values map[string]string) (bad []string) {
	for _, fl := range c.Links() {
		if said := values[fl.Name]; said != "" {
			id, why := l.find(fl.In, said)
			if why != "" {
				bad = append(bad, why)
				continue
			}
			values[fl.Name] = id
		}
	}
	return bad
}

// word is a field as it is read: a record by its name, and the rest as they
// are written.
func (l *memberLinks) word(fl form.Field, value string) string {
	if fl.Kind == form.Record && value != "" {
		return l.says(fl.In, value)
	}
	return memberdata.Written(fl, value, "en")
}

// past is what a record said before, of the fields somebody reads.
func (l *memberLinks) past(c *memberdata.Collection, r memberdata.Record, reads []string, called func(id string) string) []admin.MemberStep {
	var out []admin.MemberStep
	for _, s := range c.PastFor(r, reads) {
		kind, name := s.Who()
		x := admin.MemberStep{When: s.At, By: name}
		switch kind {
		case memberdata.Member:
			if x.By = called(name); x.By == "" {
				x.By = "an account that is gone"
			}
		case memberdata.Agent:
			x.By = "the job " + name
		}
		for _, said := range s.Said {
			if fl, ok := c.Field(said.Field); ok {
				x.Said = append(x.Said, admin.MemberSaid{Label: fl.Label, Was: l.word(fl, said.Was), Now: l.word(fl, said.Now)})
			}
		}
		if len(x.Said) > 0 {
			out = append(out, x)
		}
	}
	return out
}
