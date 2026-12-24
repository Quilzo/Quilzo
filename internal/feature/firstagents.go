// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"slices"

	"github.com/quilzo/quilzo/internal/agent"
)

// FirstAgentsPackage is the ready-made pair of agents an installation for
// agents starts with: the two shapes with the least that can go wrong, one
// that only answers and one that drafts what a person publishes.
//
// They are the archetypes as they come (agent.Catalogue), so what they may
// do is written once, and each is a declaration to read and narrow rather
// than a product.
func FirstAgentsPackage() *Package {
	from := func(k agent.Kind, name string) agent.Manifest {
		t, _ := agent.For(k)
		m := t.Manifest
		m.Name = name
		m.Capabilities, m.Steps = slices.Clone(m.Capabilities), slices.Clone(m.Steps)
		return m
	}
	return &Package{Format: Format, Name: "first-agents", Version: "1.0", Title: "First agents",
		Purpose: "Two agents to start from. One answers questions from what is published and can change nothing. " +
			"The other reads the pages it is given, checks each claim against the words it quotes, and drafts a " +
			"page from what stands, which a person publishes.",
		Agents: []agent.Manifest{from(agent.KindRetrieval, "site-answers"), from(agent.KindPipeline, "checked-drafts")},
	}
}
