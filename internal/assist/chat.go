// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A whole conversation, as OpenAI's chat completions take one.
//
// Complete takes a system prompt and a user message and returns text, which
// is all a model writing a page needs. An agent that looks at a screen and
// chooses a tool needs more: pictures in, tools offered, and the tool the
// model chose back. Chat carries that, in the shape nearly every model
// server speaks, so one client still covers hosted and local models.
//
// Pictures arrive only inside the request, as data: URLs. An image given as
// a web address is fetched by the provider, from wherever the address says,
// which is a way for whatever wrote the request to send anything anywhere
// and have a model provider deliver it; so it is refused.

// Part is one piece of a message's content: text, or a picture.
type Part struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
	// Cache, set, marks the end of a stretch of the conversation the
	// provider may keep: see Cache.
	Cache Cache `json:"-"`
}

// Cache asks the provider to keep the conversation up to and including
// what carries it, so that the next request starting the same way is read
// from the provider's cache instead of paid for again in full. An agent
// sends the whole of its conversation every turn; uncached, it pays for
// all of it every turn.
//
// CacheShort keeps it five minutes from the last request that read it,
// CacheLong an hour, at a higher price to write. Only a route speaking
// Anthropic's Messages API is sent it (anthropicCache); other providers
// keep what they read by themselves, or keep nothing.
type Cache string

const (
	CacheShort Cache = "5m"
	CacheLong  Cache = "1h"
)

// ImageURL is a picture, as a data: URL.
type ImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

// ToolCall is a tool the model chose, with its arguments as JSON text.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
	Cache    Cache        `json:"-"`
}

// FunctionCall is the named function and its arguments.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ChatTool is a tool offered to the model.
type ChatTool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
	Cache    Cache        `json:"-"`
}

// ToolFunction describes a tool: its name, what it is for, and its
// parameters as a JSON schema.
type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ChatMessage is one turn of a conversation.
type ChatMessage struct {
	Role       string     `json:"role"`
	Content    []Part     `json:"-"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// Text is the message's text parts, joined.
func (m ChatMessage) Text() string {
	var b strings.Builder
	for _, p := range m.Content {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// Images counts the pictures in the message.
func (m ChatMessage) Images() int {
	n := 0
	for _, p := range m.Content {
		if p.Type == "image_url" {
			n++
		}
	}
	return n
}

// MarshalJSON writes content as a string when it is all text, which every
// server reads, and as parts only when there is a picture.
func (m ChatMessage) MarshalJSON() ([]byte, error) {
	type plain ChatMessage
	out := struct {
		plain
		Content any `json:"content"`
	}{plain: plain(m)}
	switch {
	case m.Images() > 0:
		out.Content = m.Content
	case len(m.Content) == 0 && len(m.ToolCalls) > 0:
		out.Content = nil
	default:
		out.Content = m.Text()
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads content given as a string, as parts, or as null.
func (m *ChatMessage) UnmarshalJSON(b []byte) error {
	type plain ChatMessage
	var in struct {
		plain
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	*m = ChatMessage(in.plain)
	m.Content = nil
	raw := bytes.TrimSpace(in.Content)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		m.Content = []Part{{Type: "text", Text: s}}
		return nil
	}
	var parts []Part
	if err := json.Unmarshal(raw, &parts); err != nil {
		return fmt.Errorf("a message's content is text or a list of parts: %w", err)
	}
	m.Content = parts
	return nil
}

// ChatRequest is a conversation and the tools offered in it.
type ChatRequest struct {
	Messages []ChatMessage
	Tools    []ChatTool
	// ToolChoice is "auto", "none" or "required"; empty leaves it to the
	// server. ToolChoiceName, with "required", is the one tool the model
	// must call, passed on as the named choice it is rather than widened
	// to any tool.
	ToolChoice     string
	ToolChoiceName string
	MaxTokens      int
}

// Cached reports whether whoever sent the conversation marked anywhere in
// it for the provider to keep (Cache).
func (r ChatRequest) Cached() bool {
	for _, t := range r.Tools {
		if t.Cache != "" {
			return true
		}
	}
	for _, m := range r.Messages {
		for _, p := range m.Content {
			if p.Cache != "" {
				return true
			}
		}
		for _, c := range m.ToolCalls {
			if c.Cache != "" {
				return true
			}
		}
	}
	return false
}

// ChatReply is the model's turn.
type ChatReply struct {
	Message ChatMessage
	// Finish is why it stopped: "stop", "tool_calls", "length".
	Finish string
	Usage  Usage
	// Model is the model that answered, when whoever sent it on chose one.
	Model string
}

// What a model asked for one answer sent instead of one. Neither is an
// answer: half a letter reads like a whole one to whoever gets it, and
// nothing at all like the model having nothing to say.
var (
	ErrCut    = errors.New("the model's answer was cut off before its end, because it was as long as this model writes at once. Ask for less at a time")
	ErrSilent = errors.New("the model sent back nothing")
)

// Halted reports whether err is an answer that came and cannot be used as
// it is, which asking for less, or asking once more, may put right.
func Halted(err error) bool { return errors.Is(err, ErrCut) || errors.Is(err, ErrSilent) }

// Whole is the reply's words where they are the whole of what was asked for,
// for whoever asked for an answer and not for a turn of a conversation.
func (r ChatReply) Whole() (string, error) {
	switch text := r.Message.Text(); {
	case r.Finish == "length":
		return "", ErrCut
	case strings.TrimSpace(text) == "":
		return "", ErrSilent
	default:
		return text, nil
	}
}

// Chatter is a model that takes a whole conversation.
type Chatter interface {
	Chat(ctx context.Context, req ChatRequest) (ChatReply, error)
}

// ErrPromptOnly is a conversation for a model that takes a prompt.
var ErrPromptOnly = errors.New("this model takes a prompt, not a conversation with pictures or tools")

// Converses reports whether m takes a whole conversation at all. Whether
// the model behind it calls tools is known when it is asked (Unfit).
func Converses(m Model) bool {
	_, ok := m.(Chatter)
	return ok
}

// Conversed sends a conversation to m, and says what it cost, in millionths
// of the gateway's currency, where a gateway priced it.
func Conversed(ctx context.Context, m Model, req ChatRequest) (reply ChatReply, cost int64, err error) {
	switch v := m.(type) {
	case interface {
		ChatCosted(ctx context.Context, req ChatRequest) (ChatReply, int64, error)
	}:
		reply, cost, err = v.ChatCosted(ctx, req)
	case Chatter:
		reply, err = v.Chat(ctx, req)
	default:
		return ChatReply{}, 0, fmt.Errorf("%s: %w", m.Name(), ErrPromptOnly)
	}
	if reply.Model == "" {
		reply.Model = ServedBy(m)
	}
	return reply, cost, err
}

// Unfit reports whether err is a server saying that it cannot take what it
// was sent: tools, a picture or this much of it, at a model that has none
// of the first two or no room for the third.
func Unfit(err error) bool {
	if errors.Is(err, ErrPromptOnly) {
		return true
	}
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity, http.StatusNotImplemented:
		return true
	}
	return false
}

// Passing reports whether err is one that asking again shortly may well not
// meet: a server that is busy, or a connection that broke.
func Passing(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == http.StatusRequestTimeout || se.Code == http.StatusTooManyRequests || se.Code >= 500 && se.Code != http.StatusNotImplemented
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Waits is how long to wait before asking a busy model again: past the
// minute a gateway rests a route that failed (gateway.Cooldown), so that an
// outage as long as that is waited out and not reported.
var Waits = []time.Duration{2 * time.Second, 8 * time.Second, 20 * time.Second, 45 * time.Second}

type patience struct{}

// Patient marks work nobody sits waiting for: a job that runs by itself, a
// site being translated. A busy model is asked again for it (Again), where
// a visitor is better served by an answer without one.
//
// An outage is waited out once for one piece of work, however many questions
// it has: each of an evaluation's waited over a minute for a model that had
// been down since the first. An answer from one begins it again.
func Patient(ctx context.Context) context.Context {
	if ctx.Value(patience{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, patience{}, new(atomic.Bool))
}

type atLength struct{}

// AtLength marks work whose answers are long, such as writing a website. At
// the pace many models write, two minutes end in the middle of one, and it
// was never finished however often it was asked for. Patient work is at length too.
func AtLength(ctx context.Context) context.Context {
	return context.WithValue(ctx, atLength{}, true)
}

// client is what a request is sent with: one that waits longer for work at
// length, but where the route says itself how long a call may take.
func (h *HTTPModel) client(ctx context.Context) *http.Client {
	if h.Timed || h.Client.Timeout == 0 || h.Client.Timeout >= LengthTimeout || ctx.Value(atLength{}) == nil && ctx.Value(patience{}) == nil {
		return h.Client
	}
	c := *h.Client
	c.Timeout = LengthTimeout
	return &c
}

// Again does ask, and for patient work does it again while the model is
// busy. A job had read a form and looked up a record, met one "too many
// requests", and was over, with nothing to show for either.
func Again(ctx context.Context, ask func() error) (err error) {
	err = ask()
	spent, _ := ctx.Value(patience{}).(*atomic.Bool)
	if spent == nil {
		return err
	}
	defer func() { spent.Store(Passing(err)) }()
	if spent.Load() {
		return err
	}
	for _, wait := range Waits {
		if !Passing(err) {
			break
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return err
		}
		err = ask()
	}
	return err
}

// Limits on what one conversation may carry. A picture is at most a few
// megabytes once encoded, and a screen is about one; twenty is more than a
// computer-using agent keeps (the vendors advise the last three).
//
// A coding agent's session is the longest conversation: each of its turns
// is a call and a result, several calls a turn, for hundreds of turns
// before it summarises; what bounds the size of one is the request's
// bytes, and this only the count.
const (
	MaxChatImages     = 20
	MaxChatImageBytes = 8 << 20
	MaxChatMessages   = 4000
	MaxChatTools      = 128
)

var reImageData = lazyre.New(`^data:image/(png|jpeg|webp|gif);base64,[A-Za-z0-9+/=]+$`)

// Check refuses a conversation this program will not send anywhere.
func (r ChatRequest) Check() error {
	if len(r.Messages) == 0 {
		return errors.New("a conversation needs at least one message")
	}
	if len(r.Messages) > MaxChatMessages {
		return fmt.Errorf("a conversation is at most %d messages", MaxChatMessages)
	}
	if len(r.Tools) > MaxChatTools {
		return fmt.Errorf("at most %d tools are offered at once", MaxChatTools)
	}
	switch r.ToolChoice {
	case "", "auto", "none", "required":
	default:
		return fmt.Errorf("tool_choice is auto, none or required, not %q", r.ToolChoice)
	}
	if r.ToolChoiceName != "" {
		named := false
		for _, t := range r.Tools {
			named = named || t.Function.Name == r.ToolChoiceName
		}
		if r.ToolChoice != "required" || !named {
			return fmt.Errorf("the tool a request names as its choice, %q, is one of the tools it offers", r.ToolChoiceName)
		}
	}
	images := 0
	for _, m := range r.Messages {
		switch m.Role {
		case "system", "developer", "user", "assistant", "tool":
		default:
			return fmt.Errorf("%q is not a role in a conversation", m.Role)
		}
		for _, p := range m.Content {
			switch p.Type {
			case "text":
			case "image_url":
				images++
				if p.ImageURL == nil {
					return errors.New("a picture part carries no picture")
				}
				if len(p.ImageURL.URL) > MaxChatImageBytes {
					return fmt.Errorf("a picture is at most %d bytes encoded", MaxChatImageBytes)
				}
				if !reImageData.MatchString(p.ImageURL.URL) {
					return errors.New("a picture is sent as a data: URL (PNG, JPEG, WebP or GIF), " +
						"never as a web address: the provider would fetch it from wherever it points")
				}
			default:
				return fmt.Errorf("%q is not a part this sends; text and image_url are", p.Type)
			}
		}
	}
	if images > MaxChatImages {
		return fmt.Errorf("a conversation carries at most %d pictures; keep the last few", MaxChatImages)
	}
	for _, t := range r.Tools {
		if t.Type != "function" || t.Function.Name == "" {
			return errors.New("a tool is a function with a name")
		}
	}
	return nil
}

// Images counts the pictures in a conversation.
func (r ChatRequest) Images() int {
	n := 0
	for _, m := range r.Messages {
		n += m.Images()
	}
	return n
}

// TextLen is the length of everything in the conversation that is text,
// for budgets that count characters.
func (r ChatRequest) TextLen() int {
	n := 0
	for _, m := range r.Messages {
		n += m.TextLen()
	}
	return n
}

// TextLen is the length of everything a message says, the arguments of the
// tools it calls included: a page written in a call is written.
func (m ChatMessage) TextLen() int {
	n := len(m.Text())
	for _, c := range m.ToolCalls {
		n += len(c.Function.Arguments)
	}
	return n
}

// Chat sends a conversation to the endpoint and reads the model's turn.
func (h *HTTPModel) Chat(ctx context.Context, req ChatRequest) (ChatReply, error) {
	if err := req.Check(); err != nil {
		return ChatReply{}, err
	}
	if r, ok, err := h.chatVia(ctx, req); ok {
		return r, err
	}
	payload := map[string]any{
		"model":    h.Model,
		"messages": req.Messages,
		"stream":   false,
	}
	if len(req.Tools) > 0 {
		payload["tools"] = req.Tools
		switch {
		case req.ToolChoice == "required" && h.Params.AutoToolChoice:
			payload["tool_choice"] = "auto"
		case req.ToolChoiceName != "":
			payload["tool_choice"] = map[string]any{"type": "function",
				"function": map[string]string{"name": req.ToolChoiceName}}
		case req.ToolChoice != "":
			payload["tool_choice"] = req.ToolChoice
		}
	}
	h.Params.apply(payload, req.MaxTokens)
	body, err := json.Marshal(payload)
	if err != nil {
		return ChatReply{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return ChatReply{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if err := h.prepare(hreq); err != nil {
		return ChatReply{}, err
	}
	resp, err := h.client(ctx).Do(hreq)
	if err != nil {
		return ChatReply{}, fmt.Errorf("model request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(http.MaxBytesReader(nil, resp.Body, 4<<10))
		snippet := strings.TrimSpace(buf.String())
		snippet = plaintext.Clip(snippet, 300, "")
		return ChatReply{}, &StatusError{Code: resp.StatusCode, Body: snippet}
	}
	var out struct {
		Choices []struct {
			Message      json.RawMessage `json:"message"`
			FinishReason string          `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 16<<20)).Decode(&out); err != nil {
		return ChatReply{}, fmt.Errorf("cannot read the model's reply: %w", err)
	}
	if len(out.Choices) == 0 {
		return ChatReply{}, errors.New("the model returned no choices")
	}
	c := out.Choices[0]
	reply := ChatReply{Finish: c.FinishReason}
	var no struct {
		Refusal string `json:"refusal"`
	}
	if err := errors.Join(json.Unmarshal(c.Message, &reply.Message), json.Unmarshal(c.Message, &no)); err != nil {
		return ChatReply{}, fmt.Errorf("cannot read the model's reply: %w", err)
	}
	reply.Message.Role = "assistant"
	reply.Usage = Usage{In: (req.TextLen() + 3) / 4, Out: (reply.Message.TextLen() + 3) / 4}
	if out.Usage != nil && (out.Usage.Prompt > 0 || out.Usage.Completion > 0) {
		reply.Usage = Usage{In: out.Usage.Prompt, Out: out.Usage.Completion, Reported: true}
	}
	// A provider's filter that stopped the answer, or a model that sent its
	// refusal beside it, declined, whichever way it is said.
	if c.FinishReason == "content_filter" || no.Refusal != "" && reply.Message.TextLen() == 0 {
		return ChatReply{Usage: reply.Usage}, &Declined{Model: h.Model}
	}
	return reply, nil
}
