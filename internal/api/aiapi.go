// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
)

// The AI systems route: each AI system the register holds and each agent
// declared here that nobody has decided on, with its category, its duties
// and whether the go-live gate would stop it. The same read as `quilzo ai
// list`, MCP's ai_systems and the AI evidence screen, asked about the
// register's area, and registered from this file, as a module's routes are
// (modules.go).
//
// A system is proposed, suspended and retired on the command line; a
// person decides on its going live as on any proposal, in Approvals.

func declareAiapi() {
	registerRoutes(apiModule{
		module: "ai",
		routes: []apiRoute{
			{path: "/api/v1/ai/systems", handle: (*Server).aiSystemList,
				describe: map[string]map[string]any{"/api/v1/ai/systems": {"get": op(
					"The AI systems and the go-live gate", "aiSystems", nil, nil,
					map[string]any{"200": answer("Each AI system: its record, its category and duties under "+
						"the EU AI Act worked out from its answers, and for an agent run here, what would "+
						"stop it going live; with whether the gate refuses runs.",
						map[string]any{"type": "object"})})}}},
		},
	})
}

func (s *Server) aiSystemList(w http.ResponseWriter, r *http.Request) {
	if err := s.may(r, auth.ActView, register.Area); err != nil {
		writeError(w, http.StatusForbidden, Error{Error: "not permitted", Detail: err.Error(),
			Fix: "AI systems are the register's, in the compliance area: ask for a role there"})
		return
	}
	if s.AISystems == nil {
		writeError(w, http.StatusNotFound, Error{Error: "not served here",
			Detail: "this server was started without the AI systems",
			Fix:    "quilzo serve serves them; `quilzo ai list` reads them"})
		return
	}
	v, err := s.AISystems()
	if err != nil {
		writeError(w, http.StatusInternalServerError, Error{Error: "the AI systems could not be read", Detail: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, v)
}
