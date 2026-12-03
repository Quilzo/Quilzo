// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"

	"github.com/quilzo/quilzo/internal/authzen"
	"github.com/quilzo/quilzo/internal/mcp"
)

// The AuthZEN decision point (internal/authzen): a gateway in front of an AI
// system that runs elsewhere asks here, before each call it forwards,
// whether the system may make it, and Quilzo answers from the system's
// go-live decision in the register. The gateway authenticates with a Quilzo
// token; what the token's holder may ask is decided by AuthZEN.Decider.
//
// Off until ai.authzen is on, like every interface reached from outside.

// AuthZEN is what the admin needs to serve the decision point.
type AuthZEN struct {
	// Enabled says whether the decision point answers at all.
	Enabled func() bool
	// PDP is the decision point's identifier, an https URL (admin.base_url),
	// and false when there is none to publish metadata under.
	PDP func() (string, bool)
	// Decider is the decision function for one request from the caller,
	// or an error wrapping ErrForbidden when the caller may not ask.
	Decider func(r *http.Request, c *mcp.Caller) (func(authzen.Request) authzen.Decision, error)
}

func (s *Server) handleAuthZEN(w http.ResponseWriter, r *http.Request) {
	if s.AuthZEN == nil || s.AuthZEN.Enabled == nil || !s.AuthZEN.Enabled() {
		authzen.Fail(w, http.StatusNotFound, "no decision point is served here: ai.authzen is off")
		return
	}
	if r.Method == http.MethodPost {
		token, _ := authzToken(r)
		if token == "" {
			tokenChallenge(w, "", nil)
			authzen.Fail(w, http.StatusUnauthorized, "a Quilzo token in the Authorization header")
			return
		}
		c, err := s.interfaceCaller(r, token, "")
		if err != nil {
			tokenChallenge(w, "", err)
			authzen.Fail(w, http.StatusUnauthorized, err.Error())
			return
		}
		decide, err := s.AuthZEN.Decider(r, c)
		if errors.Is(err, ErrForbidden) {
			authzen.Fail(w, http.StatusForbidden, err.Error())
			return
		}
		if err != nil {
			authzen.Fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		authzen.Serve(w, r, r.URL.Path == authzen.EvaluationsPath, decide)
		return
	}
	// Anything else is refused the binding's way, method first, before
	// anybody is asked who they are.
	authzen.Serve(w, r, false, nil)
}

// handleAuthZENMetadata is the decision point's metadata, which an
// enforcement point reads to find the endpoints. It is published only
// under an https identifier: the specification's identifier is one, and it
// is what an enforcement point checks the document against.
func (s *Server) handleAuthZENMetadata(w http.ResponseWriter, r *http.Request) {
	if s.AuthZEN == nil || s.AuthZEN.Enabled == nil || !s.AuthZEN.Enabled() {
		authzen.Fail(w, http.StatusNotFound, "no decision point is served here: ai.authzen is off")
		return
	}
	pdp, ok := s.AuthZEN.PDP()
	if !ok {
		authzen.Fail(w, http.StatusNotFound, "the decision point publishes its metadata under its https address, "+
			"and admin.base_url names none; the endpoints are "+authzen.EvaluationPath+" and "+authzen.EvaluationsPath)
		return
	}
	writeMetadata(w, r, authzen.Metadata(pdp))
}
