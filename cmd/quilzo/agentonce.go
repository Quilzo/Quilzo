// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
)

// One side effect for one intent, as a run here is told it
// (internal/agent/once.go): what changes something beyond what the agent
// package can see for itself, and which far sides answer a write sent
// again with its key as the first time.

// changesAt reports whether an action of m's changes something the agent
// package cannot see for itself: one of the agent interface's writes
// (agentexec.Bridged), a record, a proposal, a build; or a tool that
// writes by either declaration, the manifest's or the integration's
// (agent.Integrations.ToolWrites), since the manifest's flag is off unless
// somebody set it and a REST operation says by its method. A tool whose
// integrations cannot be read is taken to change something.
func changesAt(root string, m agent.Manifest) func(agent.Action) bool {
	return func(a agent.Action) bool {
		tool := strings.TrimSpace(a.Tool)
		switch {
		case a.Delegate != "":
			return false
		case tool == "":
			return agentexec.Bridged[a.Op]
		}
		set, err := loadIntegrations(root)
		if err != nil || set == nil {
			return true
		}
		return set.ToolWrites(m, tool)
	}
}

// keepsKeysAt reports whether an action goes where a write sent again with
// its key is answered as the first time: one of the agent interface's
// writes, whose key the store keeps (internal/idempotency, platformCall),
// or a tool of an integration declared as keeping idempotency keys, as the
// install declares it now. One whose integrations cannot be read keeps
// none, so a repeat waits for a person.
func keepsKeysAt(root string) func(agent.Action) bool {
	return func(a agent.Action) bool {
		name := strings.TrimSpace(a.Tool)
		switch {
		case a.Delegate != "":
			return false
		case name == "":
			return agentexec.Bridged[a.Op]
		}
		set, err := loadIntegrations(root)
		if err != nil || set == nil {
			return false
		}
		in, err := set.Resolve(name)
		return err == nil && in.KeepsKeys
	}
}
