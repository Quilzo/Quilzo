// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/decide/decidetest"
)

type decidesReturns struct{}

func (decidesReturns) Name() string { return "t" }
func (decidesReturns) Complete(_ context.Context, _, user string) (string, error) {
	return decidetest.Marked(user, `{"answers": {"queue": {"value": "returns", "confidence": 0.95}, "angry": {"value": "yes", "confidence": 0.4}}}`), nil
}

func decidersRig() (*Deciders, *decide.Set) {
	set := &decide.Set{}
	return &Deciders{
		Load: func() (*decide.Set, error) {
			cp := *set
			cp.Deciders = append([]decide.Decider(nil), set.Deciders...)
			return &cp, nil
		},
		Save: func(s *decide.Set, _, _, _ string) error { *set = *s; return nil },
		Ask: func(ctx context.Context, d decide.Decider, state any) (decide.Result, error) {
			return decide.Decide(ctx, d, decidesReturns{}, state)
		},
	}, set
}

func TestADeciderIsDeclaredAndTriedOnTheScreen(t *testing.T) {
	srv, token := setup(t)
	d, set := decidersRig()
	srv.Deciders = d
	decl := `{"name": "ticket", "title": "Ticket triage", "questions": [
	  {"name": "queue", "ask": "Which team?", "kind": "choice", "options": ["billing", "returns"]},
	  {"name": "angry", "ask": "Angry?", "kind": "yesno"}]}`
	w := decideForm(t, srv, "/decisions/save", token, url.Values{"declaration": {decl}})
	if w.Code != http.StatusSeeOther || len(set.Deciders) != 1 {
		t.Fatalf("%d %+v", w.Code, set)
	}
	body := decideForm(t, srv, "/decisions/ticket", token,
		url.Values{"state": {`{"body": "<script>x</script> refund"}`}}).Body.String()
	for _, want := range []string{"returns", "decided", "a person decides", "under the 0.80 threshold"} {
		if !strings.Contains(body, want) {
			t.Errorf("the console does not show %q", want)
		}
	}
	if strings.Contains(body, "<script>x</script>") {
		t.Fatal("the state reached the page unescaped")
	}
	// Nonsense is refused with the reason.
	w = decideForm(t, srv, "/decisions/save", token, url.Values{"declaration": {`{"name": "x"}`}})
	if !strings.Contains(w.Header().Get("Location"), "e=") {
		t.Fatal("an invalid decider was not refused")
	}
}

func TestOnlyAPublisherDeclaresADecider(t *testing.T) {
	d, set := decidersRig()
	author, token := asRole(t, auth.RoleAuthor)
	author.Deciders = d
	decideForm(t, author, "/decisions/save", token, url.Values{"declaration": {
		`{"name": "t", "title": "T", "questions": [{"name": "q", "ask": "?", "kind": "yesno"}]}`}})
	if len(set.Deciders) != 0 {
		t.Fatal("an author declared a decider")
	}
}

// Trying a decider on the screen is asking it, and what it answered is
// handed on to be recorded, with who asked: an answer given on the
// Decisions screen left no trace of what was decided or by whom.
func TestADecisionTriedOnTheScreenIsHandedOnToBeRecorded(t *testing.T) {
	srv, token := setup(t)
	d, _ := decidersRig()
	type ask struct {
		by    string
		res   decide.Result
		state any
	}
	var asked []ask
	d.Asked = func(by string, _ decide.Decider, res decide.Result, state any) {
		asked = append(asked, ask{by, res, state})
	}
	srv.Deciders = d
	decl := `{"name": "ticket", "title": "Ticket triage", "questions": [
	  {"name": "queue", "ask": "Which team?", "kind": "choice", "options": ["billing", "returns"]}]}`
	if w := decideForm(t, srv, "/decisions/save", token, url.Values{"declaration": {decl}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	decideForm(t, srv, "/decisions/ticket", token, url.Values{"state": {`{"body": "refund"}`}})
	if len(asked) != 1 || asked[0].by == "" || asked[0].res.Decider != "ticket" {
		t.Fatalf("handed on %+v", asked)
	}
	if a, _ := asked[0].res.Get("queue"); a.Value != "returns" {
		t.Errorf("the answer handed on is %+v", asked[0].res)
	}
	if m, _ := asked[0].state.(map[string]any); m["body"] != "refund" {
		t.Errorf("the state handed on is %v", asked[0].state)
	}
	// A state that is not JSON is not asked about, and nothing is handed on.
	decideForm(t, srv, "/decisions/ticket", token, url.Values{"state": {`not json`}})
	if len(asked) != 1 {
		t.Errorf("%d asks handed on", len(asked))
	}
}

// The Decisions screen says what a confidence is, as decide.Decide reports
// it.
//
// Its lead said "Confidence is not the model's word for it", while the
// package reports the lower of the model's stated confidence and how far
// the asks agreed. A model that says 0.4 and never changes its answer is
// shown a confidence of 0.40 beside an agreement of 1.00, and a person who
// had read that sentence would take the 0.40 for asks that disagreed. The
// MCP decide tool said the same and was corrected; this is the screen.
func TestTheDecisionsScreenSaysWhatConfidenceIs(t *testing.T) {
	srv, token := setup(t)
	d, _ := decidersRig()
	srv.Deciders = d
	decl := `{"name": "ticket", "title": "Ticket triage", "questions": [
	  {"name": "angry", "ask": "Angry?", "kind": "yesno"}]}`
	if w := decideForm(t, srv, "/decisions/save", token, url.Values{"declaration": {decl}}); w.Code != http.StatusSeeOther {
		t.Fatalf("declaring: %d", w.Code)
	}
	// decidesReturns says "yes" at 0.4, every time it is asked.
	tried := decideForm(t, srv, "/decisions/ticket", token, url.Values{"state": {`{"body": "refund"}`}}).Body.String()
	row := regexp.MustCompile(`(?s)<code>angry</code>.*?</tr>`).FindString(tried)
	if !strings.Contains(row, "0.40") || !strings.Contains(row, "<td>1.00</td>") {
		t.Fatalf("a steady model stating 0.4 is not shown a confidence of 0.40 and an agreement of 1.00: %s", row)
	}
	// Asked once, it has no agreement, and the screen says so rather than
	// printing where the missing figure would be kept.
	once := `{"name": "once", "title": "Asked once", "samples": 1, "questions": [
	  {"name": "angry", "ask": "Angry?", "kind": "yesno"}]}`
	if w := decideForm(t, srv, "/decisions/save", token, url.Values{"declaration": {once}}); w.Code != http.StatusSeeOther {
		t.Fatalf("declaring: %d", w.Code)
	}
	tried = decideForm(t, srv, "/decisions/once", token, url.Values{"state": {`{"body": "refund"}`}}).Body.String()
	row = regexp.MustCompile(`(?s)<code>angry</code>.*?</tr>`).FindString(tried)
	if !strings.Contains(row, "unknown: asked once") || strings.Contains(row, "%!") {
		t.Fatalf("a question asked once is not shown an unknown agreement: %s", row)
	}

	lead := regexp.MustCompile(`(?s)<p class="lead">(.*?)</p>`).FindStringSubmatch(get(t, srv, "/decisions", token).Body.String())
	if lead == nil {
		t.Fatal("the Decisions screen has no lead")
	}
	for _, want := range []string{"lower", "stated", "agree"} {
		if !strings.Contains(lead[1], want) {
			t.Errorf("the lead does not say %q, so it misdescribes that 0.40: %q", want, lead[1])
		}
	}
	if strings.Contains(lead[1], "not the model's word for it") {
		t.Errorf("the lead says the model's word plays no part, and it does: %q", lead[1])
	}
}

// The Decisions and Chatbots screens say when each was last evaluated and
// on which model, since what an evaluation found holds only for the model
// it measured. Neither said anything of either, and a decider's
// evaluation was not kept at all.
func TestTheDecisionsAndChatbotsScreensSayWhatWasMeasured(t *testing.T) {
	srv, token := setup(t)
	d, set := decidersRig()
	set.Deciders = []decide.Decider{{Name: "ticket", Title: "Ticket triage"}, {Name: "spam", Title: "Spam"}}
	d.Standing = func(dc decide.Decider) decide.Standing {
		if dc.Name == "ticket" {
			return decide.Standing{Answering: "model-a (route main)", Alone: true, Held: true,
				Measured: &decide.MeasuredView{At: time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC), On: "model-a (route main)",
					Answers: 320, Alone: 300, RightAlone: 300, AtLeast: 0.9874}}
		}
		return decide.Standing{Answering: "model-a (route main)", Held: true, Why: "not yet measured (n = 0)",
			Rechecks: decide.RecheckView{Waiting: 2}}
	}
	srv.Deciders = d
	body := get(t, srv, "/decisions", token).Body.String()
	for _, want := range []string{`<span class="tag tag-ok">yes</span><div class="hint">on model-a (route main)</div>`,
		`<span class="tag tag-warn">no</span><div class="hint">not yet measured (n = 0)</div>`, "2 re-check(s) waiting"} {
		if !strings.Contains(body, want) {
			t.Errorf("the Decisions screen does not say %q:\n%s", want, firstLines(body[strings.Index(body, "<table"):], 14))
		}
	}
	page := get(t, srv, "/decisions/ticket", token).Body.String()
	for _, want := range []string{"decides alone", "Last measured 6 Oct 2026 on model-a (route main): 320 labelled answer(s), 300 decided alone, 300 of those right",
		"at least 98.7% of the time"} {
		if !strings.Contains(page, want) {
			t.Errorf("a decider's page does not say %q", want)
		}
	}
	if page := get(t, srv, "/decisions/spam", token).Body.String(); !strings.Contains(page, "It has not earned deciding alone: not yet measured (n = 0).") ||
		!strings.Contains(page, "Never evaluated.") {
		t.Errorf("a decider never measured does not say so on its page")
	}
	f := &fakeAssistants{set: &assistant.Set{Assistants: []assistant.Assistant{{Name: "help", Title: "Help"}}}}
	srv.Assistants = f.wire()
	srv.Assistants.Measured = func(string) string { return "measured on model-b, 7 Oct 2026" }
	if body := get(t, srv, "/assistants", token).Body.String(); !strings.Contains(body, "<td>measured on model-b, 7 Oct 2026</td>") {
		t.Errorf("the Chatbots screen does not say what was measured:\n%s", firstLines(body[strings.Index(body, "<table"):], 12))
	}
}
