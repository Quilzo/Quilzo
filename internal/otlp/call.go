// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"time"
)

// A model call through the gateway at /v1, as a span.
//
// The gateway books every call to somebody: an agent and the person who
// answers for it, or the person whose token made the call. The audit log
// says so; a span says it in OpenTelemetry's GenAI words, so a backend that
// already reads model calls from any SDK reads these the same way, and can
// say which agent spent the tokens and whose budget paid for them.
//
// The person is a handle, the one the audit log gives them, and never
// their name: a span goes to a collector, and a collector is often
// somebody else's. Whoever holds the log's key can turn a handle back into
// a name; the collector cannot. What anybody said is not in it either.

// Call is one model call through the gateway.
type Call struct {
	// ID is the call's identifier, as its audit record has it.
	ID string
	// Shape is the API the client spoke, as internal/modelapi names it.
	Shape string
	// Model is the model the client asked for.
	Model string
	// Agent is the agent it was booked to, empty for a person's own call.
	Agent string
	// Payer is the handle of the person it was charged to: the agent's
	// sponsor, or the person whose token it was. Empty when the store has
	// no key to make one, rather than their name.
	Payer string
	// In and Out are the tokens the model reported, over every turn the
	// gateway took for the call.
	In, Out int
	// CacheRead and CacheWrite are how much of In the provider read from
	// its cache and wrote to it, when it said.
	CacheRead, CacheWrite int
	Start, End            time.Time
	// Error is why it ended badly, Refused that the gateway said no before
	// any model was asked.
	Error   string
	Refused bool
}

// FromCall renders one model call as a server span: the gateway answering
// it, whatever it asked upstream on the way.
func FromCall(c Call) ([]Span, error) {
	traceID, err := NewTraceID()
	if err != nil {
		return nil, err
	}
	spanID, err := NewSpanID()
	if err != nil {
		return nil, err
	}
	name := "chat"
	if c.Model != "" {
		name += " " + c.Model
	}
	s := Span{TraceID: traceID, SpanID: spanID, Name: name, Kind: KindServer, Start: c.Start, End: c.End,
		Attrs: []Attr{
			String("gen_ai.operation.name", "chat"),
			String("gen_ai.provider.name", "quilzo"),
			Int("gen_ai.usage.input_tokens", int64(c.In)),
			Int("gen_ai.usage.output_tokens", int64(c.Out)),
			String("quilzo.call", c.ID),
			String("quilzo.call.shape", c.Shape),
		}}
	if c.Model != "" {
		s.Attrs = append(s.Attrs, String("gen_ai.request.model", c.Model))
	}
	// Part of input_tokens, not beside it, as GenAI's conventions count.
	if c.CacheRead > 0 || c.CacheWrite > 0 {
		s.Attrs = append(s.Attrs, Int("gen_ai.usage.cache_read.input_tokens", int64(c.CacheRead)),
			Int("gen_ai.usage.cache_creation.input_tokens", int64(c.CacheWrite)))
	}
	if c.Agent != "" {
		s.Attrs = append(s.Attrs, String("gen_ai.agent.name", c.Agent),
			String("gen_ai.agent.id", "quilzo/agent/"+c.Agent), String("quilzo.agent", c.Agent))
	}
	if c.Payer != "" {
		s.Attrs = append(s.Attrs, String("quilzo.payer", c.Payer))
	}
	switch {
	case c.Refused:
		s.StatusCode, s.StatusMsg = StatusError, c.Error
		s.Attrs = append(s.Attrs, String("error.type", "refused"), Bool("quilzo.refused", true))
	case c.Error != "":
		s.StatusCode, s.StatusMsg = StatusError, c.Error
		s.Attrs = append(s.Attrs, String("error.type", "model_error"))
	default:
		s.StatusCode = StatusOK
	}
	return []Span{s}, nil
}
