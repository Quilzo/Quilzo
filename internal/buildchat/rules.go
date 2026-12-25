// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"strings"

	"github.com/quilzo/quilzo/internal/house"
)

// A rule said in a conversation (internal/house): "never touch the prices
// page". The model writes it down with what could hold it, and the person is
// shown both and keeps it. A model's word makes no rule and takes none away.

// KeptRule is a rule written in a conversation, for a person to keep.
type KeptRule struct {
	house.Rule
	// Done says it was kept.
	Done bool `json:"done,omitempty"`
}

// readRule reads a rule as a model writes one.
func readRule(b json.RawMessage) (*KeptRule, error) {
	var in struct {
		Words string       `json:"words"`
		Never []string     `json:"never"`
		Ask   []string     `json:"ask"`
		Leave []string     `json:"leave"`
		Say   []string     `json:"say"`
		Most  []house.Most `json:"most"`
	}
	if err := strict(b, &in); err != nil {
		return nil, err
	}
	k := &KeptRule{Rule: house.Rule{Words: in.Words, Never: in.Never, Ask: in.Ask, Leave: in.Leave, Say: in.Say}}
	for _, m := range in.Most {
		c, err := m.Rule()
		if err != nil {
			return nil, err
		}
		k.Calls = append(k.Calls, c)
	}
	return k, k.Check()
}

// ruleRule is what a model is told about writing one down.
func ruleRule() string {
	var kinds []string
	for _, k := range house.Kinds {
		kinds = append(kinds, k.Key+" ("+strings.ToLower(k.Name[:1])+k.Name[1:]+")")
	}
	return `- rule: {"words", "never", "ask", "leave", "say", "most"}, only when the person says what must always or never happen from now on, whoever asks: "never touch the prices page", "ask me before anything goes to a customer". words is the rule in one short sentence, as they said it. The rest is what this program holds everybody to, and each is left out unless it is what they said. never is work no agent does and ask is work a person agrees to each time, both from: ` +
		strings.Join(kinds, ", ") + `, or the name of one connected tool. leave is pages no agent changes, by name, or "legal*" for all that start so. say is words that are never published. most is [{"on": TOOL, "times": 5, "every": "day"}]. When none of these holds what they said, send words alone, and say it is something you are told and not something that is enforced. The person reads it and keeps it. How a kind of work is done is a skill and not a rule.
`
}
