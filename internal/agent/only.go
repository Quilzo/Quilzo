// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"slices"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/event"
)

// Only is what a declaration holds one argument of a call to, whatever is
// asked: the forms whose answers it may read, the records it may write.
// limited is false when no rule says, and then it is any of them.
//
// Read from the rules (internal/callrule) and not from a list of its own,
// so what a reviewer is shown, what the run is held to and what a visitor
// is told about who reads their answers are one thing.
func (m Manifest) Only(call, field string) (values []string, limited bool) {
	for _, r := range m.Rules {
		if r.On != call || r.Limit == nil || r.Limit.Field != field || len(r.Limit.In) == 0 || r.Else != callrule.Refuse {
			continue
		}
		var in []string
		for _, v := range r.Limit.In {
			if s, ok := v.(string); ok {
				in = append(in, s)
			}
		}
		if !limited {
			values, limited = in, true
			continue
		}
		values = slices.DeleteFunc(values, func(v string) bool { return !slices.Contains(in, v) })
	}
	return values, limited
}

// OnlyOf is a rule that holds one argument of a call to some values.
func OnlyOf(name, call, field string, values []string) callrule.Rule {
	in := make([]any, len(values))
	for i, v := range values {
		in[i] = v
	}
	return callrule.Rule{Name: name, On: call, Else: callrule.Refuse, Limit: &callrule.Limit{Field: field, In: in}}
}

// TheirWords are the reads of what people wrote to the site or keep in an
// app of it: what they sent through a form, and members' records.
var TheirWords = []string{"form_answers", "member_records"}

// AboutOne is the read of TheirWords whose one answer a trigger's runs are
// about: the message whose sending starts it, or the record somebody added
// or changed. Empty for one that is about nothing one person wrote.
func (t Trigger) AboutOne() string {
	switch event.Type(t.On) {
	case event.FormSubmitted:
		return "form_answers"
	case event.MemberRecordAdded, event.MemberRecordChanged:
		return "member_records"
	}
	return ""
}

// ReadsOne reports whether it holds a read of TheirWords and starts by
// itself for one answer of it.
func (m Manifest) ReadsOne(op string) bool {
	return slices.Contains(m.Capabilities, op) &&
		slices.ContainsFunc(m.Triggers, func(t Trigger) bool { return t.AboutOne() == op })
}

// ReadsMany reports whether a run of it may read what several people wrote
// by op: it holds op, and something other than one person writing starts it.
func (m Manifest) ReadsMany(op string) bool {
	return slices.Contains(m.Capabilities, op) && (len(m.Triggers) == 0 ||
		slices.ContainsFunc(m.Triggers, func(t Trigger) bool { return t.AboutOne() == "" }))
}

// GoesAhead are the tools it changes something elsewhere with and asks
// nobody first, as its declaration has it.
func (m Manifest) GoesAhead() []Tool {
	var out []Tool
	for _, t := range m.Tools {
		if t.Writes && !m.HumanApproval && !slices.Contains(m.AskFirst, t.Name) {
			out = append(out, t)
		}
	}
	return out
}

// MayCall reports whether it holds a call and may make it with this value.
func (m Manifest) MayCall(call, field, value string) bool {
	if !slices.Contains(m.Capabilities, call) {
		return false
	}
	values, limited := m.Only(call, field)
	return !limited || slices.Contains(values, value)
}
