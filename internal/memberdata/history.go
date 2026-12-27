// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// What a record said before, kept in the record: who changed it, when, and
// each field before and after. It goes when the record does, to the owner's
// export with it, and to no other place.
//
// Somebody is shown of it what they may read of the record now. What was
// written before a record was opened to more people is not shown to them:
// whoever wrote it was told that they would not see it.

const (
	// MaxSteps is the most changes kept with a record; the oldest go.
	MaxSteps = 100
	// maxStep is how much of a long answer a step keeps.
	maxStep = 500
)

// Step is one change of a record.
type Step struct {
	At time.Time `json:"at"`
	// By is who: "member:ID", "staff:NAME" or "agent:NAME".
	By   string `json:"by"`
	Said []Said `json:"said"`
	// Closed is a step from before more people were let see the record.
	Closed bool `json:"closed,omitempty"`
}

// Said is one field, before and after.
type Said struct {
	Field string `json:"field"`
	Was   string `json:"was,omitempty"`
	Now   string `json:"now,omitempty"`
}

// ByMember is a member as a step names them.
func ByMember(id string) string { return Member + ":" + id }

// Keeps says whether what a record said before is kept: where the collection
// says so, and wherever somebody decides on one, which is nothing without who
// did, and when.
func (c *Collection) Keeps() bool { return c.History || len(c.Decided()) > 0 }

// differs is the fields that say another thing now than before.
func (c *Collection) differs(before, after Record) []Said {
	var out []Said
	for _, fl := range c.Fields {
		if fl.Kind == form.Formula {
			continue
		}
		s := Said{Field: fl.Name, Was: before.Values[fl.Name], Now: after.Values[fl.Name]}
		a, _ := before.FileIn(fl.Name)
		b, _ := after.FileIn(fl.Name)
		if s.Was != s.Now || a.SHA256 != b.SHA256 {
			s.Was, s.Now = plaintext.Clip(s.Was, maxStep, "…"), plaintext.Clip(s.Now, maxStep, "…")
			out = append(out, s)
		}
	}
	return out
}

// settle is what follows from a change by somebody: a decision about what the
// record said before goes, unless it is taken in the same change, and the
// change is written down.
func (c *Collection) settle(before Record, r *Record, asked []string, by string, now time.Time) {
	said := c.differs(before, *r)
	if len(said) == 0 {
		return
	}
	weighed := c.weighed()
	if slices.ContainsFunc(said, func(s Said) bool { return slices.Contains(weighed, s.Field) }) {
		for _, f := range c.Decided() {
			if !slices.Contains(asked, f) {
				delete(r.Values, f)
			}
		}
		said = c.differs(before, *r)
	}
	if !c.Keeps() {
		return
	}
	r.Log = append(slices.Clone(r.Log), Step{At: now, By: by, Said: said})
	if n := len(r.Log); n > MaxSteps {
		r.Log = r.Log[n-MaxSteps:]
	}
}

// closeLog marks what was written before more people were let see a record.
func (r *Record) closeLog(before map[string][]string) {
	wider := false
	for who, fields := range r.Open {
		if who != Total && slices.ContainsFunc(fields, func(f string) bool { return !slices.Contains(before[who], f) }) {
			wider = true
		}
	}
	if !wider || len(r.Log) == 0 {
		return
	}
	r.Log = slices.Clone(r.Log)
	for i := range r.Log {
		r.Log[i].Closed = true
	}
}

// Past is the changes of a record a reader is shown, newest first.
func (c *Collection) Past(r Record, who Reader) []Step {
	return past(r, c.Reads(r, who), who.ID != "" && r.Owner == who.ID)
}

// PastFor is the same for staff and for the owner's own copy, who read these
// fields.
func (c *Collection) PastFor(r Record, reads []string) []Step { return past(r, reads, true) }

func past(r Record, reads []string, all bool) []Step {
	var out []Step
	for _, s := range slices.Backward(r.Log) {
		if s.Closed && !all {
			continue
		}
		s.Said = slices.DeleteFunc(slices.Clone(s.Said), func(x Said) bool { return !slices.Contains(reads, x.Field) })
		if len(s.Said) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// Who is the kind and the name or id of whoever made a step.
func (s Step) Who() (kind, name string) {
	kind, name, _ = strings.Cut(s.By, ":")
	return kind, name
}
