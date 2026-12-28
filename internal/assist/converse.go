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
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// Amazon Bedrock's Converse API: one form for every text model Bedrock
// serves on its runtime, whoever made it (Amazon's Nova, Meta's Llama,
// Mistral, DeepSeek, Qwen, Cohere, AI21, OpenAI's open-weight models,
// Claude and the rest), so a route reaches any of them by naming its id.
//
// # What is sent
//
// The conversation as the Messages API is sent it (anthropicMessages),
// whose turns Converse takes nearly as they are: the system prompt as its
// system blocks, text, pictures as bytes, a tool call as toolUse and its
// result as toolResult in the user's turn, two turns by the same speaker
// made one. Tools with their input schemas, and the choice of one. The
// output limit, and a temperature or top_p only where a route sets one.
//
// Marks for the provider to keep a conversation (Cache) are not sent:
// most of the models this reaches refuse them. A route to Claude on
// Bedrock that wants them names Bedrock's Messages API instead.
//
// # What is read
//
// Text and tool calls. A model's reasoning is its working, not its
// answer, and is not passed on. A stop for a guardrail or a content
// filter is Declined: the request's trouble, not the route's.

// converseStreamAbove is the most a request asks for without a stream, as
// for the Messages API (AnthropicStreamAbove).
const converseStreamAbove = AnthropicStreamAbove

// converseBody is a conversation as Converse takes it.
func converseBody(req ChatRequest, p Params) (map[string]any, error) {
	system, turns, err := anthropicMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if len(system) > 0 {
		var blocks []map[string]any
		for _, b := range system {
			blocks = append(blocks, map[string]any{"text": b["text"]})
		}
		body["system"] = blocks
	}
	msgs := make([]map[string]any, 0, len(turns))
	for _, t := range turns {
		blocks, err := converseBlocks(t["content"].([]map[string]any))
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, map[string]any{"role": t["role"], "content": blocks})
	}
	body["messages"] = msgs
	inference := map[string]any{}
	if req.MaxTokens > 0 {
		inference["maxTokens"] = req.MaxTokens
	}
	if p.Temperature != nil {
		inference["temperature"] = *p.Temperature
	}
	if p.TopP != nil {
		inference["topP"] = *p.TopP
	}
	if len(inference) > 0 {
		body["inferenceConfig"] = inference
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := json.RawMessage(bytes.TrimSpace(t.Function.Parameters))
			if len(schema) == 0 || bytes.Equal(schema, []byte("null")) {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			spec := map[string]any{"name": t.Function.Name, "inputSchema": map[string]any{"json": schema}}
			if t.Function.Description != "" {
				spec["description"] = t.Function.Description
			}
			tools = append(tools, map[string]any{"toolSpec": spec})
		}
		config := map[string]any{"tools": tools}
		// Converse has no "none": the tools stay, since a conversation
		// that has called one is refused without them, and the model
		// chooses.
		switch {
		case req.ToolChoice == "required" && p.AutoToolChoice:
			config["toolChoice"] = map[string]any{"auto": map[string]any{}}
		case req.ToolChoiceName != "":
			config["toolChoice"] = map[string]any{"tool": map[string]string{"name": req.ToolChoiceName}}
		case req.ToolChoice == "required":
			config["toolChoice"] = map[string]any{"any": map[string]any{}}
		case req.ToolChoice == "auto":
			config["toolChoice"] = map[string]any{"auto": map[string]any{}}
		}
		body["toolConfig"] = config
	}
	return body, nil
}

// converseBlocks are a turn's Messages API blocks as Converse's.
func converseBlocks(in []map[string]any) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(in))
	for _, b := range in {
		switch b["type"] {
		case "text":
			out = append(out, map[string]any{"text": b["text"]})
		case "image":
			src, _ := b["source"].(map[string]string)
			format := strings.TrimPrefix(src["media_type"], "image/")
			if format == "jpg" {
				format = "jpeg"
			}
			out = append(out, map[string]any{"image": map[string]any{"format": format,
				"source": map[string]any{"bytes": src["data"]}}})
		case "tool_use":
			out = append(out, map[string]any{"toolUse": map[string]any{"toolUseId": b["id"],
				"name": b["name"], "input": b["input"]}})
		case "tool_result":
			var content []map[string]any
			switch c := b["content"].(type) {
			case string:
				content = []map[string]any{{"text": c}}
			case []map[string]any:
				var err error
				if content, err = converseBlocks(c); err != nil {
					return nil, err
				}
			}
			if len(content) == 0 {
				// Converse refuses a result with nothing in it.
				content = []map[string]any{{"text": "(no output)"}}
			}
			out = append(out, map[string]any{"toolResult": map[string]any{"toolUseId": b["tool_use_id"],
				"content": content}})
		default:
			return nil, fmt.Errorf("a %v block is not one Converse takes", b["type"])
		}
	}
	return out, nil
}

// converseBlock is a block of the model's turn.
type converseBlock struct {
	Text    *string `json:"text"`
	ToolUse *struct {
		ToolUseID string          `json:"toolUseId"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
	} `json:"toolUse"`
}

// converseUsage is what a call used. Tokens read from or written to the
// provider's cache are input too.
type converseUsage struct {
	Input      int `json:"inputTokens"`
	Output     int `json:"outputTokens"`
	CacheRead  int `json:"cacheReadInputTokens"`
	CacheWrite int `json:"cacheWriteInputTokens"`
}

// converseReply is the model's turn as Converse writes it.
type converseReply struct {
	Output struct {
		Message struct {
			Content []converseBlock `json:"content"`
		} `json:"message"`
	} `json:"output"`
	StopReason string        `json:"stopReason"`
	Usage      converseUsage `json:"usage"`
}

// chatReply is the reply as a ChatReply, or a Declined.
func (r converseReply) chatReply(req ChatRequest, model string) (ChatReply, error) {
	in := r.Usage.Input + r.Usage.CacheRead + r.Usage.CacheWrite
	usage := Usage{In: in, Out: r.Usage.Output, CacheRead: r.Usage.CacheRead, CacheWrite: r.Usage.CacheWrite,
		Reported: in > 0 || r.Usage.Output > 0}
	switch r.StopReason {
	case "guardrail_intervened":
		return ChatReply{Usage: usage}, &Declined{Model: model, Category: "a guardrail"}
	case "content_filtered":
		return ChatReply{Usage: usage}, &Declined{Model: model, Category: "the provider's content filter"}
	}
	msg := ChatMessage{Role: "assistant"}
	var text strings.Builder
	for _, b := range r.Output.Message.Content {
		switch {
		case b.Text != nil:
			text.WriteString(*b.Text)
		case b.ToolUse != nil:
			args := bytes.TrimSpace(b.ToolUse.Input)
			if len(args) == 0 || bytes.Equal(args, []byte("null")) {
				args = []byte("{}")
			}
			msg.ToolCalls = append(msg.ToolCalls, ToolCall{ID: b.ToolUse.ToolUseID, Type: "function",
				Function: FunctionCall{Name: b.ToolUse.Name, Arguments: string(args)}})
		}
	}
	if text.Len() > 0 {
		msg.Content = []Part{{Type: "text", Text: text.String()}}
	}
	finish := "stop"
	switch {
	case r.StopReason == "tool_use":
		finish = "tool_calls"
	case cutOff(r.StopReason):
		finish = "length"
	}
	if !usage.Reported {
		usage = Usage{In: (req.TextLen() + 3) / 4, Out: (msg.TextLen() + 3) / 4}
	}
	return ChatReply{Message: msg, Finish: finish, Usage: usage}, nil
}

// converseChat sends a conversation to Converse.
func (h *HTTPModel) converseChat(ctx context.Context, req ChatRequest) (ChatReply, error) {
	body, err := converseBody(req, h.Params)
	if err != nil {
		return ChatReply{}, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return ChatReply{}, err
	}
	stream := req.MaxTokens > converseStreamAbove
	verb := "/converse"
	if stream {
		verb = "/converse-stream"
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.BaseURL+"/model/"+awsPathEscape(h.Model)+verb,
		bytes.NewReader(b))
	if err != nil {
		return ChatReply{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if err := h.prepare(hreq); err != nil {
		return ChatReply{}, err
	}
	if stream {
		hreq.Header.Set("Accept", eventStreamType)
	}
	resp, err := h.client(ctx).Do(hreq)
	if err != nil {
		return ChatReply{}, fmt.Errorf("model request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(io.LimitReader(resp.Body, 4<<10))
		return ChatReply{}, &StatusError{Code: resp.StatusCode, Body: plaintext.Clip(strings.TrimSpace(buf.String()), 300, "")}
	}
	var r converseReply
	if stream {
		r, err = readConverseStream(io.LimitReader(resp.Body, anthropicMaxReply))
	} else {
		err = json.NewDecoder(io.LimitReader(resp.Body, anthropicMaxReply)).Decode(&r)
	}
	if err != nil {
		var se *StatusError
		if errors.As(err, &se) {
			return ChatReply{}, err
		}
		return ChatReply{}, fmt.Errorf("cannot read the model's reply: %w", err)
	}
	return r.chatReply(req, h.Model)
}

// readConverseStream reads ConverseStream's events whole: contentBlockStart
// (a tool call's id and name), contentBlockDelta (text, or a piece of a
// tool call's input), messageStop (why it stopped) and metadata (what it
// used), with messageStart and contentBlockStop between them.
func readConverseStream(r io.Reader) (converseReply, error) {
	type building struct {
		text          strings.Builder
		input         strings.Builder
		id, name      string
		isTool, isTxt bool
	}
	var out converseReply
	var blocks []*building
	block := func(i int) (*building, error) {
		if i < 0 || i >= anthropicMaxBlocks {
			return nil, fmt.Errorf("a block numbered %d", i)
		}
		for len(blocks) <= i {
			blocks = append(blocks, &building{})
		}
		return blocks[i], nil
	}
	err := readEventStream(r, func(event string, payload []byte) error {
		var ev struct {
			Index *int `json:"contentBlockIndex"`
			Start *struct {
				ToolUse *struct {
					ToolUseID string `json:"toolUseId"`
					Name      string `json:"name"`
				} `json:"toolUse"`
			} `json:"start"`
			Delta *struct {
				Text    *string `json:"text"`
				ToolUse *struct {
					Input string `json:"input"`
				} `json:"toolUse"`
			} `json:"delta"`
			StopReason string         `json:"stopReason"`
			Usage      *converseUsage `json:"usage"`
		}
		if err := json.Unmarshal(payload, &ev); err != nil {
			return fmt.Errorf("an event is not JSON: %w", err)
		}
		switch event {
		case "contentBlockStart", "contentBlockDelta":
			if ev.Index == nil {
				return fmt.Errorf("a %s names no block", event)
			}
			b, err := block(*ev.Index)
			if err != nil {
				return err
			}
			if ev.Start != nil && ev.Start.ToolUse != nil {
				b.isTool, b.id, b.name = true, ev.Start.ToolUse.ToolUseID, ev.Start.ToolUse.Name
			}
			if ev.Delta != nil {
				switch {
				case ev.Delta.Text != nil:
					b.isTxt = true
					b.text.WriteString(*ev.Delta.Text)
				case ev.Delta.ToolUse != nil:
					b.input.WriteString(ev.Delta.ToolUse.Input)
				}
			}
		case "messageStop":
			out.StopReason = ev.StopReason
		case "metadata":
			if ev.Usage != nil {
				out.Usage = *ev.Usage
			}
		}
		return nil
	})
	if err != nil {
		return converseReply{}, err
	}
	if out.StopReason == "" {
		return converseReply{}, errors.New("the stream ended before the reply did")
	}
	for _, b := range blocks {
		switch {
		case b.isTool:
			input := strings.TrimSpace(b.input.String())
			if input == "" {
				input = "{}"
			}
			if !json.Valid([]byte(input)) && !cutOff(out.StopReason) {
				return converseReply{}, fmt.Errorf("the input of the call to %s is not JSON", b.name)
			}
			blk := converseBlock{}
			blk.ToolUse = &struct {
				ToolUseID string          `json:"toolUseId"`
				Name      string          `json:"name"`
				Input     json.RawMessage `json:"input"`
			}{b.id, b.name, json.RawMessage(input)}
			out.Output.Message.Content = append(out.Output.Message.Content, blk)
		case b.isTxt:
			t := b.text.String()
			out.Output.Message.Content = append(out.Output.Message.Content, converseBlock{Text: &t})
		}
	}
	return out, nil
}
