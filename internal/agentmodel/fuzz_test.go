// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentmodel

import (
	"errors"
	"testing"

	"github.com/quilzo/quilzo/internal/agent"
)

// Whatever a model answers, it does something this agent holds, or nothing.
func FuzzParse(f *testing.F) {
	f.Add(`{"op":"read_page","input":{"page":"index"},"say":"to see it"}`)
	f.Add("```json\n{\"op\":\"done\",\"say\":\"All of it.\"}\n```")
	f.Add(`{"op":"publish","op":"read_page","input":{"page":["a",{"b":1e999}]}}`)
	f.Add(`{"op":"tool:crm","input":{"id":1,"more":null}}`)
	f.Add(`{"op":"delegate:other","say":"it","input":{"pages":["a"]}}`)
	v := vocab{ops: map[string]bool{"read_page": true, "write_page": true}}
	f.Fuzz(func(t *testing.T, raw string) {
		a, err := v.parse(raw)
		var not *agent.NotHeld
		if err != nil {
			if errors.As(err, &not) && not.Why == "" {
				t.Fatal("refused, and does not say why")
			}
			return
		}
		if a.Tool != "" || a.Delegate != "" || a.Op != "" && !v.ops[a.Op] {
			t.Fatalf("%q does what it was never offered: %+v", raw, a)
		}
		if len(a.Input) > MaxFields+MaxInputs {
			t.Fatalf("%d inputs", len(a.Input))
		}
	})
}
