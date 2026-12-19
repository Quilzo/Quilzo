// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"path/filepath"

	"github.com/quilzo/quilzo/internal/idempotency"
	"github.com/quilzo/quilzo/internal/vault"
)

// A write sent with an idempotency key, at the agent interface, the content
// API or a form that makes something new, is answered as the first time
// when it is sent again (internal/idempotency): one side effect for one
// intent, for the callers outside a run as a run's own steps have it
// (internal/agent/once.go).

// idempotencyDir is where the store keeps the keys writes were sent with.
func idempotencyDir(root string) string { return filepath.Join(root, "idempotency") }

// keysAt is the store's idempotency keys, their answers sealed with its
// keyring when it has one.
func keysAt(root string) *idempotency.Store {
	return &idempotency.Store{Dir: idempotencyDir(root),
		Keyring: func() (*vault.Keyring, error) { return loadKeyring(root) }}
}

// mcpScope is whose keys a call at the agent interface sends: the agent's,
// for a run's own call, whose keys name its run and step, and otherwise
// the caller's.
func (c *Caller) mcpScope() string {
	if c.run != nil {
		return "agent:" + c.run.Manifest().Name
	}
	return "mcp:" + c.Name
}
