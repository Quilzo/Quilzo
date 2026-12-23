// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package authzen is the policy decision point side of the OpenID AuthZEN
// Authorization API 1.0: the Access Evaluation and Access Evaluations
// endpoints over the HTTPS JSON binding, and the decision point's metadata.
//
// A gateway in front of an agent's traffic (an MCP gateway such as
// agentgateway, an API gateway, a proxy) is the enforcement point: before it
// forwards a call it asks a decision point whether this subject may take
// this action on this resource, and forwards the call only on
// {"decision": true}. This package is the protocol, with nothing of what
// Quilzo decides in it: the request is parsed and checked as the
// specification requires, the defaults a batch carries are applied, its
// evaluation semantics are kept, and the answer is written in the
// specification's shape. What the answer is comes from a function the
// caller passes.
//
// Not here: the search APIs (subject, resource and action search), which
// are optional and which a decision point that holds per-system decisions
// rather than a policy language has no honest answer to; and signed
// metadata. Neither is advertised in the metadata, which is how the
// specification says a decision point declines them.
//
// Standard library only.
package authzen

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// Entity is a subject or a resource: what it is (Type) and which one (ID),
// with whatever else the enforcement point knows about it.
type Entity struct {
	Type       string         `json:"type"`
	ID         string         `json:"id"`
	Properties map[string]any `json:"properties,omitempty"`
}

// Action is what the subject is trying to do.
type Action struct {
	Name       string         `json:"name"`
	Properties map[string]any `json:"properties,omitempty"`
}

// Request is one access evaluation.
type Request struct {
	Subject  Entity         `json:"subject"`
	Action   Action         `json:"action"`
	Resource Entity         `json:"resource"`
	Context  map[string]any `json:"context,omitempty"`
}

// Decision is the answer to one evaluation. False is a denial; Context says
// why, and is what an enforcement point shows or logs.
type Decision struct {
	Decision bool           `json:"decision"`
	Context  map[string]any `json:"context,omitempty"`
}

// Semantics of a batch, as options.evaluations_semantic names them.
const (
	ExecuteAll          = "execute_all"
	DenyOnFirstDeny     = "deny_on_first_deny"
	PermitOnFirstPermit = "permit_on_first_permit"
)

// Paths are the binding's default paths, which the metadata also names.
const (
	EvaluationPath  = "/access/v1/evaluation"
	EvaluationsPath = "/access/v1/evaluations"
	MetadataPath    = "/.well-known/authzen-configuration"
)

// MaxBody bounds a request body, and MaxEvaluations a batch. An
// enforcement point asks about the call in front of it, or a page of
// them; a body larger than this is not that.
const (
	MaxBody        = 1 << 20
	MaxEvaluations = 256
)

// Batch is a parsed request to either endpoint: the evaluations to make, in
// order, and how to stop.
type Batch struct {
	Evaluations []Request
	Semantic    string
	// Single is a request with no evaluations array, answered with one
	// Decision rather than an array of them.
	Single bool
}

// BadRequest is a request the specification says is answered 400: a
// required member missing, a member of the wrong type, a semantic nobody
// defined.
type BadRequest struct{ Reason string }

func (e BadRequest) Error() string { return e.Reason }

// wire is a request as sent: every member optional, so that what is absent
// can be told from what is empty, and the defaults can be applied.
type wire struct {
	Subject     *Entity         `json:"subject"`
	Action      *Action         `json:"action"`
	Resource    *Entity         `json:"resource"`
	Context     json.RawMessage `json:"context"`
	Evaluations []wire          `json:"evaluations"`
	Options     *struct {
		Semantic *string `json:"evaluations_semantic"`
	} `json:"options"`
}

// Parse reads a request body. batch is true for the Access Evaluations
// endpoint, whose body may carry an evaluations array; the Access
// Evaluation endpoint's may not, and one sent there is refused rather than
// half answered.
func Parse(body []byte, batch bool) (Batch, error) {
	var top wire
	if err := strictObject(body, &top); err != nil {
		return Batch{}, err
	}
	if !batch && top.Evaluations != nil {
		return Batch{}, BadRequest{"evaluations are sent to " + EvaluationsPath + ", not " + EvaluationPath}
	}
	semantic := ExecuteAll
	if top.Options != nil && top.Options.Semantic != nil {
		semantic = *top.Options.Semantic
		switch semantic {
		case ExecuteAll, DenyOnFirstDeny, PermitOnFirstPermit:
		default:
			return Batch{}, BadRequest{fmt.Sprintf("options.evaluations_semantic is %q; it is %s, %s or %s",
				semantic, ExecuteAll, DenyOnFirstDeny, PermitOnFirstPermit)}
		}
	}
	if len(top.Evaluations) == 0 {
		// No array, or an empty one: the request is a single evaluation,
		// answered as the Access Evaluation endpoint answers.
		r, err := complete(top, wire{}, "")
		if err != nil {
			return Batch{}, err
		}
		return Batch{Evaluations: []Request{r}, Semantic: semantic, Single: true}, nil
	}
	if len(top.Evaluations) > MaxEvaluations {
		return Batch{}, BadRequest{fmt.Sprintf("%d evaluations in one request; at most %d", len(top.Evaluations), MaxEvaluations)}
	}
	out := Batch{Semantic: semantic, Evaluations: make([]Request, len(top.Evaluations))}
	for i, e := range top.Evaluations {
		if e.Evaluations != nil || e.Options != nil {
			return Batch{}, BadRequest{fmt.Sprintf("evaluations[%d] carries evaluations or options, which only the request itself does", i)}
		}
		r, err := complete(e, top, fmt.Sprintf("evaluations[%d].", i))
		if err != nil {
			return Batch{}, err
		}
		out.Evaluations[i] = r
	}
	return out, nil
}

// complete is one evaluation with the request's top-level members as its
// defaults. A member the evaluation carries replaces the default whole: the
// specification overrides, it does not merge.
func complete(e, def wire, at string) (Request, error) {
	pick := func(a, b *Entity) *Entity {
		if a != nil {
			return a
		}
		return b
	}
	s, res := pick(e.Subject, def.Subject), pick(e.Resource, def.Resource)
	act := e.Action
	if act == nil {
		act = def.Action
	}
	switch {
	case s == nil:
		return Request{}, BadRequest{at + "subject is required"}
	case act == nil:
		return Request{}, BadRequest{at + "action is required"}
	case res == nil:
		return Request{}, BadRequest{at + "resource is required"}
	case s.Type == "" || s.ID == "":
		return Request{}, BadRequest{at + "subject needs a type and an id"}
	case act.Name == "":
		return Request{}, BadRequest{at + "action needs a name"}
	case res.Type == "" || res.ID == "":
		return Request{}, BadRequest{at + "resource needs a type and an id"}
	}
	ctx := e.Context
	if len(ctx) == 0 {
		ctx = def.Context
	}
	r := Request{Subject: *s, Action: *act, Resource: *res}
	if len(ctx) > 0 && string(ctx) != "null" {
		// Numbers as they were sent: two order numbers of eighteen digits
		// are one as a float64, and a rule compares them.
		dec := json.NewDecoder(bytes.NewReader(ctx))
		dec.UseNumber()
		if err := dec.Decode(&r.Context); err != nil || r.Context == nil {
			return Request{}, BadRequest{at + "context is an object"}
		}
	}
	return r, nil
}

// strictObject decodes a JSON object, refusing anything else and anything
// after it. Members it does not know are ignored, as the specification
// requires of a receiver.
func strictObject(body []byte, into any) error {
	dec := json.NewDecoder(strings.NewReader(string(body)))
	if err := dec.Decode(into); err != nil {
		var typ *json.UnmarshalTypeError
		if errors.As(err, &typ) {
			field := typ.Field
			if field == "" {
				return BadRequest{"the request is a JSON object"}
			}
			return BadRequest{fmt.Sprintf("%s is a %s, not a %s", field, kindOf(typ.Type.Kind().String()), typ.Value)}
		}
		return BadRequest{"the request is not JSON: " + err.Error()}
	}
	if dec.More() {
		return BadRequest{"the request is one JSON object, with nothing after it"}
	}
	if t := strings.TrimSpace(string(body)); !strings.HasPrefix(t, "{") {
		return BadRequest{"the request is a JSON object"}
	}
	return nil
}

func kindOf(k string) string {
	switch k {
	case "ptr", "struct", "map":
		return "object"
	case "slice":
		return "array"
	}
	return k
}

// Run makes a batch's evaluations in order with decide, keeping its
// semantic: execute_all makes every one; deny_on_first_deny stops after the
// first denial and permit_on_first_permit after the first permit, and the
// answer ends with the decision that stopped it, as the specification's
// examples show. The answer is a Decision for a single request and
// {"evaluations": [...]} for a batch.
func Run(b Batch, decide func(Request) Decision) any {
	if b.Single {
		return decide(b.Evaluations[0])
	}
	out := make([]Decision, 0, len(b.Evaluations))
	for _, r := range b.Evaluations {
		d := decide(r)
		out = append(out, d)
		if (b.Semantic == DenyOnFirstDeny && !d.Decision) || (b.Semantic == PermitOnFirstPermit && d.Decision) {
			break
		}
	}
	return map[string]any{"evaluations": out}
}

// Metadata is the decision point's metadata document for the identifier
// pdp, an https URL with no query or fragment that the document is served
// under (MetadataPath).
func Metadata(pdp string) map[string]any {
	pdp = strings.TrimRight(pdp, "/")
	return map[string]any{
		"policy_decision_point":       pdp,
		"access_evaluation_endpoint":  pdp + EvaluationPath,
		"access_evaluations_endpoint": pdp + EvaluationsPath,
	}
}

// Serve answers one request to the evaluation endpoint (batch false) or the
// evaluations endpoint (batch true) once the caller has authenticated the
// enforcement point: it checks the method and the content type, reads and
// parses the body, runs the evaluations and writes the answer, echoing the
// request's X-Request-ID as the specification requires. Errors are the
// binding's: a status and a message string.
func Serve(w http.ResponseWriter, r *http.Request, batch bool, decide func(Request) Decision) {
	if id := r.Header.Get("X-Request-ID"); id != "" {
		w.Header().Set("X-Request-ID", id)
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		Fail(w, http.StatusMethodNotAllowed, "an evaluation is asked for with POST")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		Fail(w, http.StatusBadRequest, "the request's Content-Type is application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		Fail(w, http.StatusBadRequest, fmt.Sprintf("the request is at most %d bytes", MaxBody))
		return
	}
	b, err := Parse(body, batch)
	if err != nil {
		Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(Run(b, decide))
}

// Fail writes an error as the binding does: the status, and the message as
// the body.
func Fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n")
}
