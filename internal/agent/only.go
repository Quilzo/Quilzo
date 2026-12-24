// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"slices"

	"github.com/quilzo/quilzo/internal/callrule"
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

// MayCall reports whether it holds a call and may make it with this value.
func (m Manifest) MayCall(call, field, value string) bool {
	if !slices.Contains(m.Capabilities, call) {
		return false
	}
	values, limited := m.Only(call, field)
	return !limited || slices.Contains(values, value)
}
