// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package modelapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
)

// Shape is one of the shapes a model is spoken to in: how a request in it
// is read, and how its answer and a refusal are written.
type Shape struct {
	// Name is "openai", "responses" or "anthropic", for the record.
	Name  string
	Read  func(io.Reader) (Request, error)
	Write func(w http.ResponseWriter, model string, reply assist.ChatReply, stream bool)
	Fail  func(w http.ResponseWriter, code int, msg string)
	// ping is what keeps a stream alive in this shape, and late is a
	// refusal written into a stream already begun.
	ping string
	late func(code int, msg string) string
}

// The shapes, each at the path its clients post to.
var (
	OpenAI = Shape{Name: "openai", Read: ReadOpenAI, Write: WriteOpenAI, Fail: OpenAIError,
		// A comment, which every reader of server-sent events skips.
		ping: ": waiting for the model\n\n",
		late: func(code int, msg string) string {
			return "data: " + jsonText(map[string]any{"error": map[string]any{"message": msg, "type": "quilzo",
				"code": code}}) + "\n\n"
		}}
	Responses = Shape{Name: "responses", Read: ReadResponses, Write: WriteResponses, Fail: OpenAIError,
		ping: ": waiting for the model\n\n",
		late: func(code int, msg string) string {
			return "event: error\ndata: " + jsonText(map[string]any{"type": "error", "code": fmt.Sprint(code),
				"message": msg, "param": nil, "sequence_number": 0,
				"error": map[string]any{"message": msg, "type": "quilzo", "code": code}}) + "\n\n"
		}}
	Anthropic = Shape{Name: "anthropic", Read: ReadAnthropic, Write: WriteAnthropic, Fail: AnthropicError,
		// Anthropic's own: a client that times a stream out when it falls
		// quiet counts these as the stream being alive, as the API's are.
		ping: "event: ping\ndata: {\"type\": \"ping\"}\n\n",
		late: func(code int, msg string) string {
			return "event: error\ndata: " + jsonText(map[string]any{"type": "error",
				"error": map[string]any{"type": anthropicKind(code), "message": msg}}) + "\n\n"
		}}
)

// ShapeAt is the shape a conversation posted to path is in.
func ShapeAt(path string) (Shape, bool) {
	switch path {
	case "/v1/chat/completions":
		return OpenAI, true
	case "/v1/responses":
		return Responses, true
	case "/v1/messages":
		return Anthropic, true
	}
	return Shape{}, false
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// How long a stream waits for its answer before it begins, and how often
// it says it is still waiting once it has.
//
// An answer is not streamed as the model writes it: the gateway answers a
// conversation whole, which is what lets it count, cap and record it
// before any of it is passed on. So a stream that waited in silence for a
// long answer looked like a connection that had died, and a client that
// times out a quiet stream gave up on it: a coding agent asking a local
// model to read a large file did so before the first word came back.
//
// A call that is refused is refused in its first moments (who is calling,
// what they may spend, whether a model is there), so a stream does not
// begin until StreamGrace has passed; a refusal still comes back with its
// status, which a client acts on, rather than inside a stream.
var (
	StreamGrace = 2 * time.Second
	StreamPing  = 10 * time.Second
)

// Answer answers a conversation in shape s: call is what answers it, and
// status the status a refusal is answered with.
//
// A request that did not ask for a stream, or whose answer comes within
// StreamGrace, is answered as Write and Fail answer it. Otherwise the
// stream begins, says every StreamPing that the model is still working,
// and carries the answer when it comes, or the refusal as the shape writes
// one inside a stream.
func Answer(w http.ResponseWriter, r *http.Request, s Shape, model string, stream bool,
	call func() (assist.ChatReply, error), status func(error) int) {

	type result struct {
		reply assist.ChatReply
		err   error
	}
	done := make(chan result, 1)
	go func() {
		reply, err := call()
		done <- result{reply, err}
	}()
	finish := func(res result, begun bool) {
		switch {
		case res.err == nil:
			s.Write(w, model, res.reply, stream)
		case begun:
			fmt.Fprint(w, s.late(status(res.err), res.err.Error()))
		default:
			s.Fail(w, status(res.err), res.err.Error())
		}
	}
	if !stream {
		finish(<-done, false)
		return
	}
	grace := time.NewTimer(StreamGrace)
	defer grace.Stop()
	select {
	case res := <-done:
		finish(res, false)
		return
	case <-grace.C:
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	// A proxy in front that holds a response until it is whole would hold
	// the pings too; this asks it not to.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush := http.NewResponseController(w)
	// Said at once as well: a client counts a stream alive by what is in
	// it, and the headers alone are not.
	fmt.Fprint(w, s.ping)
	_ = flush.Flush()
	tick := time.NewTicker(StreamPing)
	defer tick.Stop()
	for {
		select {
		case res := <-done:
			finish(res, true)
			_ = flush.Flush()
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, s.ping); err != nil {
				// The client has gone; the call ends with its request.
				<-done
				return
			}
			_ = flush.Flush()
		case <-r.Context().Done():
			<-done
			return
		}
	}
}
