// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package authzen

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The specification's own example request (Access Evaluation API Request).
const specExample = `{
  "subject": {"type": "user", "id": "alice@example.com"},
  "resource": {"type": "account", "id": "123"},
  "action": {"name": "can_read", "properties": {"method": "GET"}},
  "context": {"time": "1985-10-26T01:22-07:00"}
}`

func TestTheSpecificationsExampleIsOneEvaluation(t *testing.T) {
	b, err := Parse([]byte(specExample), false)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Single || len(b.Evaluations) != 1 {
		t.Fatalf("%+v", b)
	}
	r := b.Evaluations[0]
	if r.Subject.ID != "alice@example.com" || r.Resource.Type != "account" || r.Action.Name != "can_read" ||
		r.Action.Properties["method"] != "GET" || r.Context["time"] != "1985-10-26T01:22-07:00" {
		t.Errorf("%+v", r)
	}
	got, _ := json.Marshal(Run(b, func(Request) Decision { return Decision{Decision: true} }))
	if string(got) != `{"decision":true}` {
		t.Errorf("answered %s; a single evaluation is answered with one Decision", got)
	}
}

// A batch's top-level members are defaults; a member an evaluation carries
// replaces its default whole.
func TestABatchTakesItsDefaultsAndOverridesThem(t *testing.T) {
	body := `{
	  "subject": {"type": "user", "id": "alice@example.com"},
	  "context": {"time": "2024-05-31T15:22-07:00"},
	  "action": {"name": "can_read"},
	  "evaluations": [
	    {"resource": {"type": "document", "id": "boxcarring.md"}},
	    {"resource": {"type": "document", "id": "subject-search.md"}, "context": {"other": 1}},
	    {"resource": {"type": "document", "id": "x"}, "subject": {"type": "user", "id": "bob@example.com"}, "action": {"name": "can_write"}}
	  ]}`
	b, err := Parse([]byte(body), true)
	if err != nil {
		t.Fatal(err)
	}
	if b.Single || len(b.Evaluations) != 3 || b.Semantic != ExecuteAll {
		t.Fatalf("%+v", b)
	}
	e := b.Evaluations
	if e[0].Subject.ID != "alice@example.com" || e[0].Action.Name != "can_read" || e[0].Context["time"] == nil {
		t.Errorf("defaults not applied: %+v", e[0])
	}
	if e[1].Context["time"] != nil || e[1].Context["other"] == nil {
		t.Errorf("an evaluation's context replaces the default, it does not merge: %+v", e[1].Context)
	}
	if e[2].Subject.ID != "bob@example.com" || e[2].Action.Name != "can_write" {
		t.Errorf("an evaluation's own members win: %+v", e[2])
	}
}

// The three semantics, as the specification's examples answer them.
func TestEachSemanticStopsWhereTheSpecificationSays(t *testing.T) {
	batch := func(semantic string) Batch {
		body := `{"subject":{"type":"user","id":"alice@example.com"},"action":{"name":"read"},
		  "options":{"evaluations_semantic":"` + semantic + `"},
		  "evaluations":[{"resource":{"type":"document","id":"1"}},{"resource":{"type":"document","id":"2"}},{"resource":{"type":"document","id":"3"}}]}`
		b, err := Parse([]byte(body), true)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// Document 1 is permitted, 2 denied, 3 permitted.
	decide := func(r Request) Decision { return Decision{Decision: r.Resource.ID != "2"} }
	count := func(v any) []Decision { return v.(map[string]any)["evaluations"].([]Decision) }
	if got := count(Run(batch(ExecuteAll), decide)); len(got) != 3 || !got[0].Decision || got[1].Decision || !got[2].Decision {
		t.Errorf("execute_all: %+v", got)
	}
	if got := count(Run(batch(DenyOnFirstDeny), decide)); len(got) != 2 || got[1].Decision {
		t.Errorf("deny_on_first_deny ends with the denial: %+v", got)
	}
	if got := count(Run(batch(PermitOnFirstPermit), decide)); len(got) != 1 || !got[0].Decision {
		t.Errorf("permit_on_first_permit ends with the permit: %+v", got)
	}
}

// What the specification says is a Bad Request is refused, and says what is
// wrong; nothing malformed reaches the decision.
func TestAMalformedRequestIsRefusedAndSaysWhy(t *testing.T) {
	for _, c := range []struct {
		body  string
		batch bool
		says  string
	}{
		{`{"action":{"name":"a"},"resource":{"type":"t","id":"1"}}`, false, "subject is required"},
		{`{"subject":{"type":"u","id":"1"},"resource":{"type":"t","id":"1"}}`, false, "action is required"},
		{`{"subject":{"type":"u","id":"1"},"action":{"name":"a"}}`, false, "resource is required"},
		{`{"subject":{"type":"u"},"action":{"name":"a"},"resource":{"type":"t","id":"1"}}`, false, "subject needs a type and an id"},
		{`{"subject":{"type":"u","id":1},"action":{"name":"a"},"resource":{"type":"t","id":"1"}}`, false, "subject.id is a string, not a number"},
		{`{"subject":{"type":"u","id":"1"},"action":{"name":""},"resource":{"type":"t","id":"1"}}`, false, "action needs a name"},
		{`{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"},"context":[1]}`, false, "context is an object"},
		{`[1]`, false, "JSON object"},
		{`null`, false, "JSON object"},
		{`{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"}} {}`, false, "nothing after it"},
		{`{"evaluations":[{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"}}]}`, false, "are sent to /access/v1/evaluations"},
		{`{"evaluations":[{"action":{"name":"a"},"resource":{"type":"t","id":"1"}}]}`, true, "evaluations[0].subject is required"},
		{`{"options":{"evaluations_semantic":"first"},"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"}}`, true, "evaluations_semantic"},
		{`{"evaluations":[{"evaluations":[],"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"}}]}`, true, "only the request itself"},
	} {
		_, err := Parse([]byte(c.body), c.batch)
		var bad BadRequest
		if !errors.As(err, &bad) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: got %v, want a BadRequest saying %q", c.body, err, c.says)
		}
	}
	// Unknown members are ignored, as the specification requires.
	if _, err := Parse([]byte(`{"subject":{"type":"u","id":"1","x":2},"action":{"name":"a"},"resource":{"type":"t","id":"1"},"future":true}`), false); err != nil {
		t.Errorf("an unknown member was refused: %v", err)
	}
	many := `{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"evaluations":[` +
		strings.TrimSuffix(strings.Repeat(`{"resource":{"type":"t","id":"1"}},`, MaxEvaluations+1), ",") + `]}`
	if _, err := Parse([]byte(many), true); err == nil {
		t.Error("a batch past MaxEvaluations was taken")
	}
}

// An evaluations request with no array, or an empty one, is a single
// evaluation and is answered like one.
func TestAnEmptyBatchIsASingleEvaluation(t *testing.T) {
	for _, body := range []string{
		`{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"}}`,
		`{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"t","id":"1"},"evaluations":[]}`,
	} {
		b, err := Parse([]byte(body), true)
		if err != nil || !b.Single {
			t.Errorf("%s: %+v %v", body, b, err)
		}
	}
}

// The HTTPS binding: POST, application/json, X-Request-ID echoed, errors as
// a status and a message, and a denial is 200.
func TestTheBindingIsKept(t *testing.T) {
	deny := func(Request) Decision { return Decision{Decision: false, Context: map[string]any{"reason": "no"}} }
	do := func(method, ctype, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, EvaluationPath, strings.NewReader(body))
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		r.Header.Set("X-Request-ID", "bfe9eb29-ab87-4ca3-be83-a1d5d8305716")
		w := httptest.NewRecorder()
		Serve(w, r, false, deny)
		return w
	}
	w := do(http.MethodPost, "application/json; charset=utf-8", specExample)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" ||
		w.Header().Get("X-Request-ID") != "bfe9eb29-ab87-4ca3-be83-a1d5d8305716" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	var d Decision
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Decision || d.Context["reason"] != "no" {
		t.Errorf("a denial is 200 with decision false: %s", w.Body)
	}
	if w := do(http.MethodGet, "", ""); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET: %d", w.Code)
	}
	if w := do(http.MethodPost, "text/plain", specExample); w.Code != http.StatusBadRequest {
		t.Errorf("a body that is not declared JSON: %d", w.Code)
	}
	if w := do(http.MethodPost, "application/json", `{}`); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "subject is required") || w.Header().Get("X-Request-ID") == "" {
		t.Errorf("a malformed request: %d %q", w.Code, w.Body)
	}
	if w := do(http.MethodPost, "application/json", `{"x":"`+strings.Repeat("a", MaxBody)+`"}`); w.Code != http.StatusBadRequest {
		t.Errorf("a body past MaxBody: %d", w.Code)
	}
}

func TestTheMetadataNamesTheEndpointsUnderTheIdentifier(t *testing.T) {
	m := Metadata("https://pdp.example.com/")
	if m["policy_decision_point"] != "https://pdp.example.com" ||
		m["access_evaluation_endpoint"] != "https://pdp.example.com/access/v1/evaluation" ||
		m["access_evaluations_endpoint"] != "https://pdp.example.com/access/v1/evaluations" {
		t.Errorf("%v", m)
	}
	for _, k := range []string{"search_subject_endpoint", "search_resource_endpoint", "search_action_endpoint", "signed_metadata"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s is advertised and not served", k)
		}
	}
}

// A number in the context is the one that was sent: a rule on a call
// compares it, and two order numbers of eighteen digits are one as a
// float64.
func TestTheContextsNumbersAreAsSent(t *testing.T) {
	b, err := Parse([]byte(`{"subject":{"type":"u","id":"1"},"action":{"name":"a"},"resource":{"type":"tool","id":"refund"},
	  "context":{"arguments":{"order":123456789012345679,"amount":12.50}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	args, _ := b.Evaluations[0].Context["arguments"].(map[string]any)
	if fmt.Sprint(args["order"], " ", args["amount"]) != "123456789012345679 12.50" {
		t.Errorf("%v", args)
	}
}
