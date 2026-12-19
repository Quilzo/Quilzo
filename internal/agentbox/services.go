// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentbox

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/modelapi"
)

// The services handed into a box, on this side of it.

// RunServer is the agent interface for one run: each call one step of
// the run through the bridge, which holds only the manifest's capabilities
// and tools. catalog is the store's operations, as its own interface
// describes them.
func RunServer(b *Bridge, m agent.Manifest, catalog []mcp.Operation, version string) *mcp.Server {
	s := mcp.NewServer("quilzo-run", version)
	// The run is the authority: every call is one of its steps, and the
	// session refuses what the manifest does not hold.
	s.Authorise = func(mcp.Operation) error { return nil }
	// And the run reads each call's arguments, by the executor's rules: a
	// page from "page" or "name", a search from "query", "q" or "text".
	// The store's operations are listed here with the arguments the store's
	// own handlers take, and held to those a program's call was refused
	// before it was a step, so the manifest, the budget and the record,
	// which are all about steps, never saw it.
	s.ArgumentsAsGiven = true
	byName := map[string]mcp.Operation{}
	for _, op := range catalog {
		byName[op.Name] = op
	}
	step := func(a agent.Action) mcp.Handler {
		return func(ctx context.Context, args map[string]any) (any, error) {
			a.Input = args
			r, err := b.Call(ctx, a)
			switch {
			case err != nil:
				return nil, &mcp.Refusal{Reason: err.Error()}
			case r.Refused:
				return nil, &mcp.Refusal{Reason: strings.TrimPrefix(r.Body, "refused: ")}
			case r.Failed:
				return nil, errors.New(strings.TrimPrefix(r.Body, "failed: "))
			}
			return r.Body, nil
		}
	}
	// Every operation the store offers, not only the ones the manifest
	// holds: asking for one it does not hold is then a step the run
	// refuses and records, as it is for a model, and the watch that counts
	// an agent reaching for what it was never given sees a program do it.
	held := map[string]bool{}
	for _, c := range m.Capabilities {
		held[c] = true
		if _, ok := byName[c]; !ok {
			byName[c] = mcp.Operation{Name: c, Summary: c}
		}
	}
	for name, op := range byName {
		if !held[name] {
			op.Summary += " (this agent does not hold it; asking is refused and recorded)"
		}
		// Remembering changes what later runs recall: a write, through
		// quilzo_write, though it changes no content.
		op.Writes, op.NeedsRole = agent.IsWrite(name) || name == "remember", ""
		s.Register(op, step(agent.Action{Op: name}))
	}
	for _, t := range m.Tools {
		s.Register(mcp.Operation{Name: "tool:" + t.Name, Summary: t.Purpose, Writes: true,
			Keywords: []string{"tool", t.Name}}, step(agent.Action{Tool: t.Name}))
	}
	return s
}

// Bearer checks the run's credential on a request to a service in the box.
func Bearer(r *http.Request, secret string) bool {
	got, scheme := auth.Presented(r.Header.Get("Authorization"))
	return scheme == "Bearer" && secret != "" && subtle.ConstantTimeCompare([]byte(got), []byte(secret)) == 1
}

// Models is the model endpoint in a box: the shapes of OpenAI's chat
// completions and responses and Anthropic's messages, answered by the
// model gateway, so a program built for any provider works (Claude Code,
// Codex, an agent SDK) and no provider's key is ever inside. What it
// spends is charged to the run.
type Models struct {
	Secret string
	// Complete answers a conversation flattened to a system prompt and the
	// rest, with the tokens the provider reported.
	Complete func(ctx context.Context, system, user string) (text string, in, out int, err error)
	// Chat answers a whole conversation: pictures, the tools offered and the
	// tool the model chose. A program that looks at a screen, or an agent
	// framework that calls tools, needs it; a conversation that is only text
	// still goes through Complete. Nil refuses pictures and tools, saying
	// so, rather than dropping them and answering something else.
	Chat func(ctx context.Context, req assist.ChatRequest) (assist.ChatReply, error)
	// Name is the model the box is told it is talking to.
	Name string
}

// whole reports whether a conversation needs to go as it is: it carries a
// picture, offers a tool, or continues one.
func whole(r assist.ChatRequest) bool {
	if len(r.Tools) > 0 {
		return true
	}
	for _, m := range r.Messages {
		if m.Images() > 0 || len(m.ToolCalls) > 0 || m.Role == "tool" {
			return true
		}
	}
	return false
}

// credential is the run's credential as a request carries it: as OpenAI's
// clients and Anthropic's ANTHROPIC_AUTH_TOKEN send a key (Authorization:
// Bearer), or as Anthropic's ANTHROPIC_API_KEY does (x-api-key).
func credential(r *http.Request, secret string) bool {
	if Bearer(r, secret) {
		return true
	}
	got := strings.TrimSpace(r.Header.Get("X-Api-Key"))
	return secret != "" && got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(secret)) == 1
}

// status is the status a call that failed is answered with. The model's
// own refusals keep theirs: a request its safeguards declined is not to
// be sent again as it is, and one it found malformed is the program's to
// fix. Anything else is the run out of something (its budget, its model),
// which a client reads from 429 as a reason to stop or wait, not to fix
// its request.
func status(err error) int {
	var declined *assist.Declined
	if errors.As(err, &declined) {
		return http.StatusUnprocessableEntity
	}
	var se *assist.StatusError
	if errors.As(err, &se) && se.Code >= 400 && se.Code < 500 {
		return se.Code
	}
	return http.StatusTooManyRequests
}

func (h *Models) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	shape, conversation := modelapi.ShapeAt(r.URL.Path)
	anthropic := shape.Name == "anthropic" || r.Header.Get("Anthropic-Version") != ""
	fail := modelapi.OpenAIError
	if anthropic {
		fail = modelapi.AnthropicError
	}
	if !credential(r, h.Secret) {
		fail(w, http.StatusUnauthorized, "the run's credential is needed (Authorization: Bearer, or x-api-key)")
		return
	}
	name := h.Name
	if name == "" {
		name = "quilzo"
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
		if anthropic {
			modelapi.WriteAnthropicModels(w, []string{name})
		} else {
			modelapi.WriteModels(w, []string{name})
		}
		return
	case r.Method == http.MethodPost && conversation:
	default:
		fail(w, http.StatusNotFound, "this endpoint answers POST /v1/chat/completions, /v1/responses and "+
			"/v1/messages, and GET /v1/models")
		return
	}
	req, err := shape.Read(r.Body)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if whole(req.Chat) && h.Chat == nil {
		fail(w, http.StatusBadRequest, "this run's model takes text only: pictures and tools are not passed on")
		return
	}
	var system, rest strings.Builder
	if !whole(req.Chat) {
		for _, m := range req.Chat.Messages {
			t := m.Text()
			if m.Role == "system" || m.Role == "developer" {
				system.WriteString(t + "\n")
				continue
			}
			fmt.Fprintf(&rest, "%s: %s\n", m.Role, t)
		}
		if rest.Len() == 0 {
			fail(w, http.StatusBadRequest, "a conversation needs at least one message that is not a system prompt")
			return
		}
	}
	modelapi.Answer(w, r, shape, name, req.Stream, func() (assist.ChatReply, error) {
		if whole(req.Chat) {
			return h.Chat(r.Context(), req.Chat)
		}
		text, in, out, err := h.Complete(r.Context(), system.String(), rest.String())
		if err != nil {
			return assist.ChatReply{}, err
		}
		return assist.ChatReply{Message: assist.ChatMessage{Role: "assistant",
			Content: []assist.Part{{Type: "text", Text: text}}}, Usage: assist.Usage{In: in, Out: out}}, nil
	}, status)
}
