// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// What the attestation page says is a person's to state: an agent or a
// service with an administrator's role may not draft or publish it.
func TestOnlyAPersonStatesTheAttestations(t *testing.T) {
	for _, k := range []audit.Kind{audit.KindAI, audit.KindService} {
		c := &Caller{Name: "clerk", Kind: k, Role: auth.RoleAdmin, Verified: true}
		if err := personSpeaks(c); err == nil {
			t.Errorf("a caller of kind %s may state the attestations", k)
		}
	}
	if err := personSpeaks(&Caller{Name: "dana", Kind: audit.KindHuman, Role: auth.RoleAdmin}); err != nil {
		t.Errorf("a person was refused: %v", err)
	}
}
