// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// frame is one frame of AWS's event-stream framing, with a header that is
// not a string among them, as AWS sends.
func frame(headers map[string]string, payload []byte) []byte {
	var h bytes.Buffer
	for k, v := range headers {
		h.WriteByte(byte(len(k)))
		h.WriteString(k)
		h.WriteByte(7)
		binary.Write(&h, binary.BigEndian, uint16(len(v)))
		h.WriteString(v)
	}
	h.WriteByte(byte(len(":flag")))
	h.WriteString(":flag")
	h.WriteByte(4) // a four-byte number
	binary.Write(&h, binary.BigEndian, uint32(7))
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(12+h.Len()+len(payload)+4))
	binary.Write(&b, binary.BigEndian, uint32(h.Len()))
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	b.Write(h.Bytes())
	b.Write(payload)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

func event(kind string, payload string) []byte {
	return frame(map[string]string{":message-type": "event", ":event-type": kind, ":content-type": "application/json"},
		[]byte(payload))
}

// cloudSaw is what a fake cloud was sent.
type cloudSaw struct {
	path, accept, auth, version string
	body                        map[string]any
	raw                         []byte
}

func cloud(t *testing.T, answer func(w http.ResponseWriter, s cloudSaw)) (*httptest.Server, chan cloudSaw) {
	t.Helper()
	got := make(chan cloudSaw, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s := cloudSaw{path: r.URL.EscapedPath(), accept: r.Header.Get("Accept"), auth: r.Header.Get("Authorization"),
			version: r.Header.Get("anthropic-version"), raw: b}
		json.Unmarshal(b, &s.body)
		got <- s
		answer(w, s)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// signer stands in for a cloud's identity: it sees the body it signs,
// which must be the body sent.
func signer(signed *[]byte) func(*http.Request, []byte) error {
	return func(req *http.Request, body []byte) error {
		*signed = append([]byte(nil), body...)
		req.Header.Set("Authorization", "Bearer from-the-identity")
		return nil
	}
}

func ask(text string) ChatRequest {
	return ChatRequest{Messages: []ChatMessage{{Role: "user", Content: []Part{{Type: "text", Text: text}}}}}
}

// Vertex AI names the model in the address, takes the version in the
// body, and is signed for by the machine's identity, with no key.
func TestVertexIsSentTheMessagesAPIItsWay(t *testing.T) {
	srv, got := cloud(t, func(w http.ResponseWriter, s cloudSaw) {
		if strings.HasSuffix(s.path, ":streamRawPredict") {
			io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"m\",\"usage\":{\"input_tokens\":9}}}\n\n"+
				"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Long.\"}}\n\n"+
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"+
				"data: {\"type\":\"message_stop\"}\n\n")
			return
		}
		io.WriteString(w, `{"content":[{"type":"text","text":"Hi."}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`)
	})
	var signed []byte
	h := &HTTPModel{BaseURL: srv.URL + "/v1/projects/ink-press/locations/global/publishers/anthropic/models",
		Model: "claude-haiku-4-5@20251001", Client: srv.Client(), Wire: WireAnthropicVertex, Authorize: signer(&signed)}
	r, err := h.Chat(context.Background(), ask("hello"))
	if err != nil || r.Message.Text() != "Hi." {
		t.Fatalf("%+v %v", r, err)
	}
	s := <-got
	if s.path != "/v1/projects/ink-press/locations/global/publishers/anthropic/models/claude-haiku-4-5@20251001:rawPredict" {
		t.Errorf("%s", s.path)
	}
	if _, ok := s.body["model"]; ok || s.body["anthropic_version"] != AnthropicVersion || s.version != "" {
		t.Errorf("the model or the version went where Vertex does not take it: %v %q", s.body, s.version)
	}
	if s.auth != "Bearer from-the-identity" || !bytes.Equal(signed, s.raw) {
		t.Errorf("the identity did not sign what was sent: %q", s.auth)
	}

	req := ask("write at length")
	req.MaxTokens = 32000
	if r, err = h.Chat(context.Background(), req); err != nil || r.Message.Text() != "Long." || r.Usage.Out != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if s = <-got; !strings.HasSuffix(s.path, ":streamRawPredict") || s.body["stream"] != true {
		t.Errorf("a long answer was not streamed: %s %v", s.path, s.body["stream"])
	}
}

// Bedrock's InvokeModel names the model, escaped, in the address, takes
// the version the route was given in the body, and streams in AWS's own
// framing.
func TestBedrockInvokeModelIsSpokenAndStreamed(t *testing.T) {
	chunk := func(ev string) []byte {
		return event("chunk", `{"bytes":"`+base64.StdEncoding.EncodeToString([]byte(ev))+`","p":"abcd"}`)
	}
	srv, got := cloud(t, func(w http.ResponseWriter, s cloudSaw) {
		if strings.HasSuffix(s.path, "/invoke-with-response-stream") {
			w.Header().Set("Content-Type", eventStreamType)
			w.Write(chunk(`{"type":"message_start","message":{"model":"m","usage":{"input_tokens":20}}}`))
			w.Write(chunk("{\n  \"type\": \"content_block_start\", \"index\": 0, \"content_block\": {\"type\":\"text\",\"text\":\"\"}\n}"))
			w.Write(chunk(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Streamed."}}`))
			w.Write(chunk(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`))
			w.Write(chunk(`{"type":"message_stop","amazon-bedrock-invocationMetrics":{"inputTokenCount":20}}`))
			return
		}
		io.WriteString(w, `{"content":[{"type":"text","text":"Hi."}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`)
	})
	var signed []byte
	model := "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/a1b2"
	h := &HTTPModel{BaseURL: srv.URL, Model: model, Client: srv.Client(), Wire: WireAnthropicBedrock,
		Version: "bedrock-2023-05-31", Authorize: signer(&signed)}
	if r, err := h.Chat(context.Background(), ask("hello")); err != nil || r.Message.Text() != "Hi." {
		t.Fatalf("%+v %v", r, err)
	}
	s := <-got
	if s.path != "/model/arn%3Aaws%3Abedrock%3Aus-east-1%3A123456789012%3Aapplication-inference-profile%2Fa1b2/invoke" {
		t.Errorf("%s", s.path)
	}
	if _, ok := s.body["model"]; ok || s.body["anthropic_version"] != "bedrock-2023-05-31" || s.body["stream"] != nil {
		t.Errorf("%v", s.body)
	}
	req := ask("write at length")
	req.MaxTokens = 32000
	r, err := h.Chat(context.Background(), req)
	if err != nil || r.Message.Text() != "Streamed." || r.Usage.In != 20 || r.Usage.Out != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	if s = <-got; !strings.HasSuffix(s.path, "/invoke-with-response-stream") || s.accept != eventStreamType ||
		s.body["stream"] != nil || !bytes.Equal(signed, s.raw) {
		t.Errorf("%s %s %v", s.path, s.accept, s.body["stream"])
	}
}

// Converse takes any model Bedrock serves: the conversation's turns, its
// pictures, its tools and the calls to them translated to its own form,
// and the answer read back, a guardrail's stop as a refusal.
func TestConverseReachesAnyBedrockModel(t *testing.T) {
	reply := `{"output":{"message":{"role":"assistant","content":[{"reasoningContent":{"reasoningText":{"text":"hmm"}}},
		{"text":"Looking it up."},{"toolUse":{"toolUseId":"t2","name":"weather","input":{"city":"Oslo"}}}]}},
		"stopReason":"tool_use","usage":{"inputTokens":40,"outputTokens":12,"cacheReadInputTokens":8}}`
	srv, got := cloud(t, func(w http.ResponseWriter, s cloudSaw) {
		if strings.Contains(string(s.raw), "blocked") {
			io.WriteString(w, `{"output":{"message":{"content":[{"text":"Sorry."}]}},"stopReason":"guardrail_intervened"}`)
			return
		}
		io.WriteString(w, reply)
	})
	var signed []byte
	temp := 0.4
	h := &HTTPModel{BaseURL: srv.URL, Model: "us.meta.llama4-maverick-17b-instruct-v1:0", Client: srv.Client(),
		Wire: WireBedrockConverse, Params: Params{Temperature: &temp}, Authorize: signer(&signed)}
	req := ChatRequest{MaxTokens: 800, ToolChoice: "required", Messages: []ChatMessage{
		{Role: "system", Content: []Part{{Type: "text", Text: "Be brief.", Cache: CacheShort}}},
		{Role: "user", Content: []Part{{Type: "text", Text: "Weather in Oslo, and this?"},
			{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,iVBORw0KGgo="}}}},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "t1", Type: "function",
			Function: FunctionCall{Name: "weather", Arguments: `{"city":"Bergen"}`}}}},
		{Role: "tool", ToolCallID: "t1", Content: []Part{{Type: "text", Text: "rain"}}},
		{Role: "user", Content: []Part{{Type: "text", Text: "And Oslo?"}}},
	}, Tools: []ChatTool{{Type: "function", Function: ToolFunction{Name: "weather", Description: "the weather",
		Parameters: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`)}}}}
	r, err := h.Chat(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if r.Message.Text() != "Looking it up." || len(r.Message.ToolCalls) != 1 || r.Finish != "tool_calls" ||
		r.Message.ToolCalls[0].Function.Arguments != `{"city":"Oslo"}` || r.Usage.In != 48 || r.Usage.CacheRead != 8 {
		t.Fatalf("%+v", r)
	}
	s := <-got
	if s.path != "/model/us.meta.llama4-maverick-17b-instruct-v1%3A0/converse" || !bytes.Equal(signed, s.raw) {
		t.Errorf("%s", s.path)
	}
	want := `{"inferenceConfig":{"maxTokens":800,"temperature":0.4},"messages":[` +
		`{"content":[{"text":"Weather in Oslo, and this?"},{"image":{"format":"png","source":{"bytes":"iVBORw0KGgo="}}}],"role":"user"},` +
		`{"content":[{"toolUse":{"input":{"city":"Bergen"},"name":"weather","toolUseId":"t1"}}],"role":"assistant"},` +
		`{"content":[{"toolResult":{"content":[{"text":"rain"}],"toolUseId":"t1"}},{"text":"And Oslo?"}],"role":"user"}],` +
		`"system":[{"text":"Be brief."}],"toolConfig":{"toolChoice":{"any":{}},"tools":[{"toolSpec":{"description":"the weather",` +
		`"inputSchema":{"json":{"type":"object","properties":{"city":{"type":"string"}}}},"name":"weather"}}]}}`
	if string(s.raw) != want {
		t.Errorf("Converse was sent\n%s\nnot\n%s", s.raw, want)
	}

	if _, err := h.Chat(context.Background(), ask("blocked")); !errors.As(err, new(*Declined)) {
		t.Errorf("a guardrail's stop was not a refusal: %v", err)
	}
	if _, _, err := h.Embed(context.Background(), []string{"x"}); err == nil {
		t.Error("Converse was asked for embeddings")
	}
}

// ConverseStream's events are read whole, a tool call's input from its
// pieces; an exception in the stream is the status Bedrock would have
// answered with, so the gateway judges it the same.
func TestConverseStreamsAndSaysWhyItStopped(t *testing.T) {
	busy := false
	srv, got := cloud(t, func(w http.ResponseWriter, s cloudSaw) {
		w.Header().Set("Content-Type", eventStreamType)
		if busy {
			w.Write(event("messageStart", `{"role":"assistant"}`))
			w.Write(frame(map[string]string{":message-type": "exception", ":exception-type": "throttlingException"},
				[]byte(`{"message":"Too many requests, please wait before trying again."}`)))
			return
		}
		for _, f := range [][2]string{
			{"messageStart", `{"role":"assistant"}`},
			{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"It is "}}`},
			{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"sunny."}}`},
			{"contentBlockStop", `{"contentBlockIndex":0}`},
			{"contentBlockStart", `{"contentBlockIndex":1,"start":{"toolUse":{"toolUseId":"t9","name":"log"}}}`},
			{"contentBlockDelta", `{"contentBlockIndex":1,"delta":{"toolUse":{"input":"{\"msg\":"}}}`},
			{"contentBlockDelta", `{"contentBlockIndex":1,"delta":{"toolUse":{"input":"\"done\"}"}}}`},
			{"contentBlockStop", `{"contentBlockIndex":1}`},
			{"messageStop", `{"stopReason":"tool_use"}`},
			{"metadata", `{"usage":{"inputTokens":30,"outputTokens":9},"metrics":{"latencyMs":400}}`},
		} {
			w.Write(event(f[0], f[1]))
		}
	})
	h := &HTTPModel{BaseURL: srv.URL, Model: "amazon.nova-pro-v1:0", Client: srv.Client(), Wire: WireBedrockConverse,
		Authorize: func(*http.Request, []byte) error { return nil }}
	req := ask("weather")
	req.MaxTokens = 20000
	r, err := h.Chat(context.Background(), req)
	if err != nil || r.Message.Text() != "It is sunny." || len(r.Message.ToolCalls) != 1 ||
		r.Message.ToolCalls[0].Function.Arguments != `{"msg":"done"}` || r.Usage.In != 30 || r.Usage.Out != 9 {
		t.Fatalf("%+v %v", r, err)
	}
	if s := <-got; !strings.HasSuffix(s.path, "/converse-stream") || s.accept != eventStreamType {
		t.Errorf("%s %s", s.path, s.accept)
	}
	busy = true
	_, err = h.Chat(context.Background(), req)
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 429 || !strings.Contains(se.Body, "Too many requests") {
		t.Fatalf("%v", err)
	}
}

// A call cut off because the answer reached its limit is given as far as it
// got, so that whoever asked can say so. Half a call for any other reason is
// an error.
func TestAConverseCallThatWasCutOffIsGiven(t *testing.T) {
	for reason, given := range map[string]bool{"max_tokens": true, "tool_use": false} {
		var stream bytes.Buffer
		for _, f := range [][2]string{
			{"messageStart", `{"role":"assistant"}`},
			{"contentBlockStart", `{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"t9","name":"log"}}}`},
			{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{\"msg\":\"do"}}}`},
			{"contentBlockStop", `{"contentBlockIndex":0}`},
			{"messageStop", `{"stopReason":"` + reason + `"}`},
		} {
			stream.Write(event(f[0], f[1]))
		}
		r, err := readConverseStream(&stream)
		if !given {
			if err == nil {
				t.Errorf("%s: half a call was taken", reason)
			}
			continue
		}
		reply, cerr := r.chatReply(ask("log it"), "m")
		if err != nil || cerr != nil || reply.Finish != "length" || len(reply.Message.ToolCalls) != 1 || reply.Message.ToolCalls[0].Function.Arguments != `{"msg":"do` {
			t.Errorf("%s: %+v %v %v", reason, reply, err, cerr)
		}
	}
}

// A frame whose checksum does not match is not read: a stream cut or
// altered on the way is an error, not a short answer.
func TestAnAlteredFrameIsRefused(t *testing.T) {
	f := event("chunk", `{"bytes":"e30="}`)
	f[len(f)-6] ^= 1
	if err := readEventStream(bytes.NewReader(f), func(string, []byte) error { return nil }); err == nil {
		t.Fatal("an altered frame was read")
	}
	if err := readEventStream(bytes.NewReader(f[:20]), func(string, []byte) error { return nil }); err == nil {
		t.Fatal("a cut frame was read")
	}
}

// A stream that ends before the reply says why it stopped is not a reply:
// a tool call whose arguments had not come was a call with none.
func TestAConverseStreamCutShortIsNotAReply(t *testing.T) {
	cut := bytes.Join([][]byte{
		event("messageStart", `{"role":"assistant"}`),
		event("contentBlockStart", `{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"t1","name":"delete_record"}}}`),
	}, nil)
	if r, err := readConverseStream(bytes.NewReader(cut)); err == nil {
		t.Errorf("read as %+v", r.Output.Message.Content)
	}
	whole := append(cut, event("messageStop", `{"stopReason":"tool_use"}`)...)
	if r, err := readConverseStream(bytes.NewReader(whole)); err != nil || len(r.Output.Message.Content) != 1 {
		t.Errorf("%+v %v", r, err)
	}
}
