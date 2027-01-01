// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/pii"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A whole conversation through the gateway: the same budgets, routes,
// fallbacks, ledger and privacy guard as Complete, for a conversation that
// carries pictures and offers tools (see internal/assist/chat.go).
//
// Text is masked as it is for Complete: what may not leave for a route is
// replaced before the conversation does, and put back in what the model
// says, tool calls' arguments included. A picture cannot be checked for
// what it shows, so it goes only to a route allowed personal data. A
// screenshot of a customer's record is exactly what masking exists for,
// and sending it unread to a route that may not see such things would be
// the guard waving it through.

// imageChars is what one picture counts for against a budget of characters:
// about what a screen costs in tokens, at four characters a token.
const imageChars = 6000

// ErrPictureNotAllowed is a conversation with pictures for a route that may
// not receive personal data.
var ErrPictureNotAllowed = errors.New("a picture cannot be checked for personal data, " +
	"so it goes only to a route allowed personal data")

// ChatCosted is Chat with what the call cost, in millionths of the
// configuration's currency.
func (b *bound) ChatCosted(ctx context.Context, req assist.ChatRequest) (assist.ChatReply, int64, error) {
	r, cost, err := b.g.chat(ctx, b.consumers, b.pick, req)
	return r, int64(cost), err
}

// TakesPictures reports whether a picture could go anywhere from here:
// some route is marked personal, the only kind a picture is sent to.
func (b *bound) TakesPictures() bool {
	for _, r := range b.g.cfg.Routes {
		if r.Personal && !r.Draws && !r.Embeds && !r.Transcribes && !r.Speaks && !r.Films {
			return true
		}
	}
	return false
}

// Chat sends a conversation through the gateway.
func (b *bound) Chat(ctx context.Context, req assist.ChatRequest) (assist.ChatReply, error) {
	r, _, err := b.g.chat(ctx, b.consumers, b.pick, req)
	return r, err
}

func (g *Gateway) chat(ctx context.Context, consumers []string, p pick, req assist.ChatRequest) (reply assist.ChatReply, cost Money, err error) {
	err = assist.Again(ctx, func() error {
		var err error
		reply, cost, err = g.chatOnce(ctx, consumers, p, req)
		return err
	})
	return reply, cost, err
}

func (g *Gateway) chatOnce(ctx context.Context, consumers []string, p pick, req assist.ChatRequest) (assist.ChatReply, Money, error) {
	if err := req.Check(); err != nil {
		return assist.ChatReply{}, 0, err
	}
	consumer, also := consumers[0], consumers[1:]
	in := req.TextLen() + req.Images()*imageChars
	done, err := g.admit(consumers, in)
	if err != nil {
		g.note(Usage{At: g.now(), Consumer: consumer, Also: also, In: in, Outcome: "over-budget"})
		if g.OnTrouble != nil && !errors.Is(err, ErrUnwritable) {
			g.OnTrouble("spent", consumer)
		}
		return assist.ChatReply{}, 0, err
	}
	defer done()
	if len(g.cfg.Routes) == 0 {
		return assist.ChatReply{}, 0, ErrNoRoute
	}
	var errs []string
	// last is the newest failure as it was, so that whoever asked can tell
	// a busy server from a model that takes no tools.
	var last error
	for _, r := range g.routesFor(p) {
		// A route that draws pictures, or makes embeddings, is not asked
		// for a conversation.
		if !r.speaksWords() {
			continue
		}
		if why := refusesClass(ctx, r); why != "" {
			errs = append(errs, r.Name+": "+why)
			continue
		}
		g.mu.Lock()
		down := g.now().Before(g.downTil[r.Name])
		g.mu.Unlock()
		switch {
		case down:
			// Its rest ends, so whoever waits a little may ask again.
			errs, last = append(errs, r.Name+": resting after repeated failures"), errResting
			continue
		case g.cutOff(r.Name) != "":
			errs, last = append(errs, r.Name+": "+g.cutOff(r.Name)), errCut
			continue
		case req.Images() > 0 && !r.Personal:
			errs, last = append(errs, r.Name+": "+ErrPictureNotAllowed.Error()), ErrPictureNotAllowed
			continue
		}
		m, err := g.model(r)
		if err != nil {
			errs = append(errs, r.Name+": "+err.Error())
			continue
		}
		cm, ok := m.(assist.Chatter)
		if !ok {
			errs, last = append(errs, r.Name+": its model takes a prompt, not a conversation"), assist.ErrPromptOnly
			continue
		}
		start := g.now()
		mask := &pii.Masker{Allowed: g.OwnDomains, Secrets: codescan.SecretSpans}
		sent, hidden := maskChat(req, mask, r.Personal)
		reply, err := cm.Chat(ctx, sent)
		reply = restoreChat(reply, mask)
		masked := mask.Masked()
		if hidden > 0 {
			masked["invisible"] = hidden
		}
		if len(masked) > 0 && g.OnMasked != nil {
			g.OnMasked(consumer, r.Name, masked)
		}
		took := g.now().Sub(start)
		if err != nil {
			kind := g.failure(ctx, r.Name, err)
			g.note(Usage{At: start, Consumer: consumer, Also: also, Route: r.Name,
				Model: r.Model, In: in, Millis: took.Milliseconds(), Outcome: kind.outcome(),
				TokensIn: reply.Usage.In, TokensOut: reply.Usage.Out, Estimated: !reply.Usage.Reported, Cost: r.costs(reply.Usage)})
			if kind != unavailable {
				return assist.ChatReply{Usage: reply.Usage}, r.costs(reply.Usage), err
			}
			errs, last = append(errs, r.Name+": "+err.Error()), err
			continue
		}
		g.mu.Lock()
		g.fails[r.Name] = 0
		g.mu.Unlock()
		cost := r.costs(reply.Usage)
		g.note(Usage{At: start, Consumer: consumer, Also: also, Route: r.Name,
			Model: r.Model, In: in, Out: reply.Message.TextLen(), Millis: took.Milliseconds(),
			TokensIn: reply.Usage.In, TokensOut: reply.Usage.Out, Estimated: !reply.Usage.Reported,
			Cost: cost, Masked: masked, Outcome: "ok"})
		if reply.Model == "" {
			reply.Model = r.Model
		}
		return reply, cost, nil
	}
	if p.only != "" && len(errs) == 0 {
		return assist.ChatReply{}, 0, fmt.Errorf("%w: the route %s is not declared", ErrNoRoute, p.only)
	}
	return assist.ChatReply{}, 0, &unanswered{said: fmt.Sprintf("%v: %s", ErrNoRoute, strings.Join(errs, "; ")), last: last}
}

// errResting is a route that is not asked for now.
var errResting = &assist.StatusError{Code: http.StatusServiceUnavailable, Body: "resting"}

// Resting is whether err is that nobody was asked, because whoever would be
// failed several times just before.
func Resting(err error) bool { return errors.Is(err, errResting) }

// errCut is a route the shield holds back.
var errCut = errors.New("held back")

// HeldBack is whether err is that nobody was asked, because whoever would be
// refused the key or the account some time before.
func HeldBack(err error) bool { return errors.Is(err, errCut) }

// unanswered is a call no route answered: ErrNoRoute, saying what
// each said, with the newest failure inside it.
type unanswered struct {
	said string
	last error
}

func (e *unanswered) Error() string { return e.said }

func (e *unanswered) Unwrap() []error {
	if e.last == nil {
		return []error{ErrNoRoute}
	}
	return []error{ErrNoRoute, e.last}
}

// maskChat is the conversation as it may leave for a route: invisible
// characters out of every text, and what may not leave replaced, in the
// messages' text and in the arguments of tool calls already made.
func maskChat(req assist.ChatRequest, mask *pii.Masker, personal bool) (assist.ChatRequest, int) {
	hidden := 0
	clean := func(s string) string {
		v, n := plaintext.Visible(s)
		hidden += n
		return mask.Mask(v, personal)
	}
	out := req
	out.Messages = make([]assist.ChatMessage, len(req.Messages))
	for i, m := range req.Messages {
		c := m
		c.Content = make([]assist.Part, len(m.Content))
		for j, p := range m.Content {
			if p.Type == "text" {
				p.Text = clean(p.Text)
			}
			c.Content[j] = p
		}
		c.ToolCalls = make([]assist.ToolCall, len(m.ToolCalls))
		for j, tc := range m.ToolCalls {
			tc.Function.Arguments = inArguments(tc.Function.Arguments, clean)
			c.ToolCalls[j] = tc
		}
		if len(m.ToolCalls) == 0 {
			c.ToolCalls = nil
		}
		out.Messages[i] = c
	}
	return out, hidden
}

// restoreChat puts back what was masked, in what the model said and in the
// arguments of the tools it chose.
func restoreChat(r assist.ChatReply, mask *pii.Masker) assist.ChatReply {
	parts := make([]assist.Part, len(r.Message.Content))
	for i, p := range r.Message.Content {
		if p.Type == "text" {
			p.Text = mask.Restore(p.Text)
		}
		parts[i] = p
	}
	r.Message.Content = parts
	if len(r.Message.ToolCalls) > 0 {
		calls := make([]assist.ToolCall, len(r.Message.ToolCalls))
		for i, tc := range r.Message.ToolCalls {
			tc.Function.Arguments = inArguments(tc.Function.Arguments, mask.Restore)
			calls[i] = tc
		}
		r.Message.ToolCalls = calls
	}
	return r
}

// inArguments does change to the words in a tool's arguments, which are
// JSON: to each string and number and not to the text of the whole, or a
// value of several lines, or one in the place of a number, would leave them
// not JSON. Arguments that are not JSON are changed as text.
func inArguments(args string, change func(string) string) string {
	d := json.NewDecoder(strings.NewReader(args))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil || d.More() {
		return change(args)
	}
	changed := false
	words := func(s string) string {
		out := change(s)
		changed = changed || out != s
		return out
	}
	var walk func(any) any
	walk = func(v any) any {
		switch t := v.(type) {
		case string:
			return words(t)
		case json.Number:
			if out := words(t.String()); out != t.String() {
				return out
			}
		case []any:
			for i := range t {
				t[i] = walk(t[i])
			}
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, val := range t {
				out[words(k)] = walk(val)
			}
			return out
		}
		return v
	}
	v = walk(v)
	if !changed {
		return args
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return change(args)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// TakesPictures reports whether a picture could go to it.
func (g Guarded) TakesPictures() bool { return g.Personal }

// Chat is a conversation through the guard, for the single model an install
// configures without the gateway's routes.
func (g Guarded) Chat(ctx context.Context, req assist.ChatRequest) (assist.ChatReply, error) {
	if err := req.Check(); err != nil {
		return assist.ChatReply{}, err
	}
	if err := g.mayTake(ctx); err != nil {
		return assist.ChatReply{}, err
	}
	if req.Images() > 0 && !g.Personal {
		return assist.ChatReply{}, ErrPictureNotAllowed
	}
	cm, ok := g.Model.(assist.Chatter)
	if !ok {
		return assist.ChatReply{}, fmt.Errorf("%s: %w", g.Model.Name(), assist.ErrPromptOnly)
	}
	mask := &pii.Masker{Allowed: g.OwnDomains, Secrets: codescan.SecretSpans}
	sent, hidden := maskChat(req, mask, g.Personal)
	var reply assist.ChatReply
	err := assist.Again(ctx, func() (err error) { reply, err = cm.Chat(ctx, sent); return err })
	counts := mask.Masked()
	if hidden > 0 {
		counts["invisible"] = hidden
	}
	if len(counts) > 0 && g.OnMasked != nil {
		g.OnMasked(counts)
	}
	return restoreChat(reply, mask), err
}
