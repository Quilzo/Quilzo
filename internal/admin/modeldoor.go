// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/modelapi"
)

// The model door: the model gateway, served to agents built anywhere.
//
// An agent made with any framework talks to its model in one of three
// shapes: OpenAI's chat completions or responses, or Anthropic's messages.
// At /v1 the admin answers all three through the model gateway, so the provider's key
// stays here, and every call is charged to the person whose Quilzo token
// it carries, against their budget, through the privacy guard, on the
// ledger and in the audit log. An agent is pointed here by changing its
// base address and its key, and nothing else.
//
// Naming one of this store's agents as the model, agent/NAME, brings what
// that agent remembers about the person into the conversation and lets
// the model remember more, under the agent's declaration.
//
// Off until an administrator turns it on (models.remote). The admin's own
// session never works here: only a token presented with the request.

// ModelDoor is what the admin needs to serve it.
type ModelDoor struct {
	// Enabled says whether the door answers at all.
	Enabled func() bool
	// Models are the names a caller may give as the model.
	Models func(c *mcp.Caller) []string
	// Chat answers a conversation for a caller. shape is "openai",
	// "responses" or "anthropic", for the record; model is the name the
	// caller gave.
	Chat func(r *http.Request, c *mcp.Caller, shape, model string, req assist.ChatRequest) (assist.ChatReply, error)
	// Connect connects an agent built elsewhere, as `quilzo agent connect`
	// does: declared from kind when it is not declared yet, its principal
	// given the role the door takes, and a key that reaches the door and
	// nothing else. origin is where its SDK reaches this server.
	Connect func(name, kind, origin string, by Actor) (AgentConnection, error)
}

// AgentConnection is an agent connected: the settings its SDK reads, the
// key among them, shown this once; and what was done to connect it.
type AgentConnection struct {
	Settings string
	Done     []string
}

// ModelRefusal is a call the door refuses, with the status it is answered
// with.
type ModelRefusal struct {
	Code int
	Why  string
}

func (e *ModelRefusal) Error() string { return e.Why }

// doorStatus is the status an error is answered with.
func doorStatus(err error) int {
	var refused *ModelRefusal
	switch {
	case errors.As(err, &refused):
		return refused.Code
	case errors.Is(err, gateway.ErrBudget):
		return http.StatusTooManyRequests
	case errors.Is(err, gateway.ErrNoRoute):
		return http.StatusServiceUnavailable
	case errors.Is(err, gateway.ErrPictureNotAllowed):
		return http.StatusBadRequest
	}
	// A request the model's safeguards declined: understood, and not to be
	// sent again as it is, which a 5xx would invite.
	var declined *assist.Declined
	if errors.As(err, &declined) {
		return http.StatusUnprocessableEntity
	}
	// A request the provider refused as malformed comes back unwrapped
	// (see gateway's refused), and is the caller's to fix.
	var se *assist.StatusError
	if errors.As(err, &se) && se.Code >= 400 && se.Code < 500 {
		return se.Code
	}
	return http.StatusBadGateway
}

// doorToken is the token a request carries: as OpenAI's clients send a
// key, or as Anthropic's do.
func doorToken(r *http.Request) string {
	if t, _ := authzToken(r); t != "" {
		return t
	}
	return strings.TrimSpace(r.Header.Get("X-Api-Key"))
}

func (s *Server) handleModelDoor(w http.ResponseWriter, r *http.Request) {
	d := s.ModelDoor
	if d == nil || d.Enabled == nil || !d.Enabled() {
		http.NotFound(w, r)
		return
	}
	anthropic := r.URL.Path == "/v1/messages" || (r.URL.Path == "/v1/models" && r.Header.Get("Anthropic-Version") != "")
	fail := modelapi.OpenAIError
	if anthropic {
		fail = modelapi.AnthropicError
	}
	if s.shieldedOff(w, "models") {
		return
	}
	token := doorToken(r)
	if token == "" {
		tokenChallenge(w, "", nil)
		fail(w, http.StatusUnauthorized, "a Quilzo token is needed, as the API key: Authorization: Bearer, or x-api-key")
		return
	}
	c, err := s.interfaceCaller(r, token, "")
	if err != nil {
		tokenChallenge(w, "", err)
		fail(w, http.StatusUnauthorized, err.Error())
		return
	}
	// What an agent spends on models is its own, on its own key: a person's
	// consent to it acting for them is not their model budget.
	if tok, ok := c.Data.(auth.Token); ok && tok.Delegated() {
		fail(w, http.StatusForbidden, auth.ErrDelegated.Error())
		return
	}
	switch {
	case r.URL.Path == "/v1/models" && r.Method == http.MethodGet:
		var names []string
		if d.Models != nil {
			names = d.Models(c)
		}
		if anthropic {
			modelapi.WriteAnthropicModels(w, names)
		} else {
			modelapi.WriteModels(w, names)
		}
		return
	case r.URL.Path == "/v1/models", r.Method != http.MethodPost:
		w.Header().Set("Allow", http.MethodPost)
		fail(w, http.StatusMethodNotAllowed, "a conversation is sent with POST")
		return
	}
	shape, _ := modelapi.ShapeAt(r.URL.Path)
	req, err := shape.Read(r.Body)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if d.Chat == nil {
		fail(w, http.StatusServiceUnavailable, "this build was started without the model gateway")
		return
	}
	name := req.Model
	if name == "" {
		name = "quilzo"
	}
	modelapi.Answer(w, r, shape, name, req.Stream, func() (assist.ChatReply, error) {
		return d.Chat(r, c, shape.Name, req.Model, req.Chat)
	}, doorStatus)
}

// handleModelsConnect connects an agent built elsewhere from the Models
// screen, and shows its settings, key and all, once: the page is not kept
// by the browser, and nothing here can show the key again.
func (s *Server) handleModelsConnect(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if p.Limits.ReadOnly {
		http.Error(w, "this session was issued read-only, and connecting an agent issues a key", http.StatusForbidden)
		return
	}
	d := s.ModelDoor
	if d == nil || d.Connect == nil {
		http.Error(w, "this server was started without the model gateway", http.StatusServiceUnavailable)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	c, err := d.Connect(name, strings.TrimSpace(r.FormValue("kind")), s.ownOrigin(r), p.actor())
	if err != nil {
		http.Redirect(w, r, "/models?e="+url.QueryEscape(name+" was not connected: "+err.Error()), http.StatusSeeOther)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, "message.html", map[string]any{"Title": "Agent connected", "Principal": p, "Nav": "models",
		"Heading": name + " is connected",
		"Body": "Give the program these settings the way you would give a key: they are shown once. " +
			"OpenAI's and Anthropic's SDKs, and Claude Code, read them by themselves, from the " +
			"environment or a .env file.",
		"Settings": c.Settings, "Notes": c.Done, "Back": crumb{Label: "Models", Path: "/models"}})
}
