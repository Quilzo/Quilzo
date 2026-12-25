// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentwatch"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/claim"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/skill"
	"github.com/quilzo/quilzo/internal/waiting"
)

// studio is the agents screen wired to a stand-in that keeps declarations
// and runs in memory, validating as the real one does.
type studio struct {
	declared map[string]agent.Manifest
	runs     map[string]agent.Record
	asked    []string
}

func wireStudio(srv *Server) *studio {
	st := &studio{declared: map[string]agent.Manifest{},
		runs: map[string]agent.Record{}}
	known := []string{"write_page", "search", "read_page"}
	srv.Agents = &Agents{
		Load:  func() (map[string]agent.Manifest, error) { return st.declared, nil },
		Known: func() []string { return known },
		Save: func(m agent.Manifest, isNew bool, _ Actor) error {
			set := map[string]bool{}
			for _, k := range known {
				set[k] = true
			}
			if err := m.Validate(set); err != nil {
				return err
			}
			st.declared[m.Name] = m
			return nil
		},
		Remove: func(name string, _ Actor) error {
			delete(st.declared, name)
			return nil
		},
		Run: func(name, goal string, model bool, act Actor) (string, error) {
			by := act.Name
			st.asked = append(st.asked, fmt.Sprintf("%s|%s|%v|%s", name, goal, model, by))
			id := fmt.Sprintf("run-20260930-%08x", len(st.runs)+1)
			tr := agent.Trace{Agent: name, Goal: goal, Complete: true, Class: dataclass.Confidential,
				Steps: []agent.Step{
					{N: 1, Action: agent.Action{Op: "search",
						Input: map[string]any{"q": "refunds"}}, Allowed: true,
						Result: `<script>alert(1)</script> three pages`},
					{N: 2, Action: agent.Action{Op: "write_page"},
						Why: "write_page is not in this agent's declaration"},
				}}
			st.runs[id] = agent.Keep(id, by, "", time.Now(), tr,
				agent.Receipt{Agent: name, Kind: agent.KindRetrieval, Did: 1, Refused: 1})
			return id, nil
		},
		Runs: func(name string) ([]agent.Record, error) {
			var out []agent.Record
			for _, r := range st.runs {
				if name == "" || r.Agent == name {
					out = append(out, r)
				}
			}
			return out, nil
		},
		RunGet: func(id string) (agent.Record, error) {
			r, ok := st.runs[id]
			if !ok {
				return r, fmt.Errorf("no such run")
			}
			return r, nil
		},
	}
	return st
}

func studioAct(t *testing.T, srv *Server, token string, v url.Values) (int, string) {
	t.Helper()
	w := postForm(t, srv, "/agents/act", token, v.Encode())
	return w.Code, w.Header().Get("Location")
}

func declareForm(name string) url.Values {
	return url.Values{"do": {"save"}, "new": {"1"}, "kind": {"retrieval"},
		"name": {name}, "purpose": {"Answer questions from the published docs"},
		"autonomy": {"propose"}, "cap": {"search", "read_page"},
		"steps": {"8"}, "tool_calls": {"4"}, "duration": {"2m"}}
}

func TestAnAgentIsDeclaredOnTheScreenAndTheMapIsDrawnFromIt(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)

	body := get(t, srv, "/agents/new?kind=retrieval", token).Body.String()
	whole(t, body)
	for _, want := range []string{"A new job", `name="cap" value="search"`,
		`name="cap" value="write_page"`, "writes", `class="agmap"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the new-agent page is missing %q", want)
		}
	}

	code, loc := studioAct(t, srv, token, declareForm("answers"))
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/agents/edit/answers?") ||
		!strings.Contains(loc, "m=Saved") {
		t.Fatalf("declaring answered %d to %s", code, loc)
	}
	m, ok := st.declared["answers"]
	if !ok {
		t.Fatal("nothing was declared")
	}
	if m.Kind != agent.KindRetrieval || m.Budget.Steps != 8 ||
		strings.Join(m.Capabilities, " ") != "read_page search" {
		t.Errorf("what was declared is not what the form said: %+v", m)
	}

	body = get(t, srv, "/agents/edit/answers", token).Body.String()
	whole(t, body)
	svg := body[strings.Index(body, "<svg class=\"agmap\""):]
	svg = svg[:strings.Index(svg, "</svg>")]
	for _, want := range []string{">search<", ">read_page<", ">answers<"} {
		if !strings.Contains(svg, want) {
			t.Errorf("the map does not show %q", want)
		}
	}
	// A capability it does not hold is on the form to tick and not on the
	// map: the map is what the declaration says, nothing more.
	if strings.Contains(svg, "write_page") {
		t.Error("the map shows a capability the agent does not hold")
	}

	// Granting a write changes the map, and marks it.
	f := declareForm("answers")
	f.Del("new")
	f.Set("autonomy", "draft")
	f["cap"] = []string{"search", "write_page"}
	if code, loc = studioAct(t, srv, token, f); code != http.StatusSeeOther ||
		!strings.Contains(loc, "m=") {
		t.Fatalf("saving answered %d to %s", code, loc)
	}
	body = get(t, srv, "/agents/edit/answers", token).Body.String()
	svg = body[strings.Index(body, "<svg class=\"agmap\""):]
	svg = svg[:strings.Index(svg, "</svg>")]
	if !strings.Contains(svg, "write_page") || !strings.Contains(svg, "write") ||
		strings.Contains(svg, ">read_page<") {
		t.Errorf("the map did not follow the declaration:\n%s", svg)
	}
}

// A job is written with no kind to choose, works by the skills ticked, and
// is shown by what it may do. One that names a skill no longer in use says
// so and keeps naming it, and a skill says which jobs stop without it.
func TestAJobIsWrittenWithNoKindAndWorksBySkills(t *testing.T) {
	srv, toks := admins(t, "dana")
	st := wireStudio(srv)
	sk := withSkills(t, srv)
	h := theSkill(t, sk, weekly, skill.Asked)
	page := func(at string) string { return get(t, srv, at, toks["dana"]).Body.String() }

	body := page("/agents/new")
	whole(t, body)
	if !strings.Contains(body, `name="skill" value="weekly"`) || strings.Contains(body, `name="kind"`) || strings.Contains(body, "supervisor") {
		t.Errorf("the form for a new job:\n%s", body)
	}
	f := declareForm("letters")
	f.Del("kind")
	f.Set("skills", "1")
	f["skill"], f["cap"], f["autonomy"] = []string{"weekly"}, []string{"read_page", "write_page"}, []string{"draft"}
	if code, loc := studioAct(t, srv, toks["dana"], f); code != http.StatusSeeOther || !strings.Contains(loc, "m=Saved") {
		t.Fatalf("%d %s", code, loc)
	}
	if m := st.declared["letters"]; m.Kind != "" || !slices.Equal(m.Skills, []string{"weekly"}) {
		t.Fatalf("%+v", m)
	}
	body = page("/agents")
	whole(t, body)
	for _, want := range []string{"When somebody starts it.", "Reads pages. Changes pages. Publishes nothing.", `<a href="/skills/one?name=weekly">weekly</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the list does not say %q", want)
		}
	}
	const stops = "<strong>letters</strong> works by it, and does not run while it is off."
	if !strings.Contains(page("/skills/one?name=weekly"), stops) {
		t.Error("the skill does not say which job works by it")
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	reader, _, err := srv.Tokens.IssueSession("passkey:rae", "rae", auth.RoleReader, "/", time.Hour, auth.RoleReader, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/skills/one?name=weekly", reader); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "letters") {
		t.Errorf("a reader is told of the jobs there are: %d", w.Code)
	}

	if err := sk.Set("weekly", skill.Off, h.Digest, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}
	if body = page("/agents/edit/letters"); !strings.Contains(body, `value="weekly" checked`) || !strings.Contains(body, "not in use here, so the job does not run") {
		t.Error("a skill that is off is not shown as what stops it")
	}
	// One started from an archetype hands work on when it is told to whom.
	g := declareForm("lead")
	g["delegate"] = []string{"letters"}
	if code, loc := studioAct(t, srv, toks["dana"], g); code != http.StatusSeeOther || !strings.Contains(loc, "m=Saved") || !st.declared["lead"].HandsOn() {
		t.Errorf("%d %s", code, loc)
	}
	f.Del("new")
	f.Del("skill")
	if code, loc := studioAct(t, srv, toks["dana"], f); code != http.StatusSeeOther || !strings.Contains(loc, "m=Saved") || len(st.declared["letters"].Skills) != 0 {
		t.Errorf("%d %s %v", code, loc, st.declared["letters"].Skills)
	}
}

func TestADeclarationThatWouldBeRefusedIsNotStored(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)

	// Propose-only, holding a write: the manifest's own rule refuses it.
	f := declareForm("answers")
	f["cap"] = []string{"search", "write_page"}
	code, loc := studioAct(t, srv, token, f)
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/agents/new?e=") ||
		!strings.Contains(loc, "kind=retrieval") {
		t.Fatalf("an unenforceable declaration answered %d to %s", code, loc)
	}
	if len(st.declared) != 0 {
		t.Fatal("it was stored anyway")
	}
	for _, bad := range []string{"Bad Name", "../etc", "", "a/b"} {
		f := declareForm(bad)
		studioAct(t, srv, token, f)
		if len(st.declared) != 0 {
			t.Fatalf("an agent called %q was declared", bad)
		}
	}
	// A budget that is not a number is said so, not stored as zero.
	f = declareForm("answers")
	f.Set("steps", "many")
	if _, loc = studioAct(t, srv, token, f); !strings.Contains(loc, "e=") ||
		len(st.declared) != 0 {
		t.Errorf("a budget of 'many' steps went to %s", loc)
	}
	// Declaring over an existing name is refused rather than replacing it.
	studioAct(t, srv, token, declareForm("answers"))
	f = declareForm("answers")
	f.Set("purpose", "Something else entirely")
	if _, loc = studioAct(t, srv, token, f); !strings.Contains(loc, "e=") ||
		st.declared["answers"].Purpose == "Something else entirely" {
		t.Errorf("a second declaration replaced the first (%s)", loc)
	}
}

func TestTheDeclarationAsTextIsTheSameDocument(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	studioAct(t, srv, token, declareForm("answers"))

	text := func(def string) string {
		_, loc := studioAct(t, srv, token, url.Values{"do": {"define"},
			"name": {"answers"}, "definition": {def}})
		return loc
	}
	good := `{"name":"answers","kind":"retrieval","purpose":"Answer from the docs, briefly",
	 "autonomy":"propose","capabilities":["search"],
	 "budget":{"steps":3,"tool_calls":2,"duration":"1m"}}`
	if loc := text(good); !strings.Contains(loc, "m=") {
		t.Fatalf("a valid declaration as text went to %s", loc)
	}
	if st.declared["answers"].Budget.Steps != 3 {
		t.Error("the text was not what got stored")
	}
	for name, def := range map[string]string{
		"another name":     strings.Replace(good, `"answers"`, `"other"`, 1),
		"an unknown field": strings.Replace(good, `"kind"`, `"root":true,"kind"`, 1),
		"not a document":   "rm -rf /",
		"a capability nothing offers": strings.Replace(good, `["search"]`,
			`["search","shell.exec"]`, 1),
	} {
		if loc := text(def); !strings.Contains(loc, "e=") {
			t.Errorf("%s was accepted (%s)", name, loc)
		}
		if st.declared["answers"].Budget.Steps != 3 ||
			len(st.declared["answers"].Capabilities) != 1 || len(st.declared) != 1 {
			t.Fatalf("%s changed what is declared", name)
		}
	}
}

func TestARunFromTheScreenIsKeptAndReadStepByStep(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	studioAct(t, srv, token, declareForm("answers"))

	code, loc := studioAct(t, srv, token, url.Values{"do": {"run"},
		"name": {"answers"}, "goal": {"find <b>refunds</b>"}})
	if code != http.StatusSeeOther || loc != "/agents/run/run-20260930-00000001" {
		t.Fatalf("running answered %d to %s", code, loc)
	}
	// Who is signed in is who ran it; the form cannot say otherwise.
	if len(st.asked) != 1 || st.asked[0] != "answers|find <b>refunds</b>|false|editor" {
		t.Fatalf("the run was asked for as %v", st.asked)
	}
	body := get(t, srv, loc, token).Body.String()
	whole(t, body)
	for _, want := range []string{"search", "refused",
		"write_page is not in this agent", "three pages", "editor",
		"<dt>Data it read</dt><dd>confidential</dd>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the run page is missing %q", want)
		}
	}
	// What a step returned came from content, and is shown as text.
	for _, bad := range []string{"<script>alert(1)", "<b>refunds</b>"} {
		if strings.Contains(body, bad) {
			t.Errorf("the run page carries %q unescaped", bad)
		}
	}
	list := get(t, srv, "/agents/runs?agent=answers", token).Body.String()
	whole(t, list)
	if !strings.Contains(list, "/agents/run/run-20260930-00000001") {
		t.Error("the run is not in the list")
	}
	if other := get(t, srv, "/agents/runs?agent=nobody", token).Body.String(); strings.Contains(other, "/agents/run/run-") {
		t.Error("another agent's list shows this run")
	}

	// A run id is a file name on the other side of the hook.
	for _, bad := range []string{"..%2f..%2fagents.json", "run-20260930-0000000g",
		"run-20260930-00000001x", "run-20260930-99999999"} {
		if w := get(t, srv, "/agents/run/"+bad, token); w.Code != http.StatusNotFound {
			t.Errorf("/agents/run/%s answered %d", bad, w.Code)
		}
	}
	// An agent that is not declared cannot be run by naming it.
	if code, _ = studioAct(t, srv, token, url.Values{"do": {"run"},
		"name": {"ghost"}}); code != http.StatusNotFound || len(st.asked) != 1 {
		t.Errorf("running an undeclared agent answered %d", code)
	}
}

func TestWithdrawingAnAgentKeepsItsRuns(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	studioAct(t, srv, token, declareForm("answers"))
	_, run := studioAct(t, srv, token, url.Values{"do": {"run"}, "name": {"answers"}})

	code, loc := studioAct(t, srv, token, url.Values{"do": {"remove"}, "name": {"answers"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/agents?") ||
		!strings.Contains(loc, "m=answers") {
		t.Fatalf("withdrawing answered %d to %s", code, loc)
	}
	if _, still := st.declared["answers"]; still {
		t.Fatal("it is still declared")
	}
	if w := get(t, srv, "/agents/edit/answers", token); w.Code != http.StatusNotFound {
		t.Errorf("the withdrawn agent's page answered %d", w.Code)
	}
	if w := get(t, srv, run, token); w.Code != http.StatusOK {
		t.Errorf("its run answered %d after it was withdrawn", w.Code)
	}
}

// Declaring an agent is writing a permission. Only whoever may grant one
// does it, reads the runs, or starts one.
func TestTheStudioIsForWhoeverMayGrant(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	studioAct(t, srv, token, declareForm("answers"))
	_, run := studioAct(t, srv, token, url.Values{"do": {"run"}, "name": {"answers"}})

	if err := srv.Policy.Grant(auth.Binding{Principal: "writer",
		Role: auth.RolePublisher, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	lesser, _, err := srv.Tokens.IssueSession("w", "writer", auth.RolePublisher, "/",
		time.Hour, auth.RolePublisher, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/agents/new?kind=retrieval",
		"/agents/edit/answers", "/agents/runs", run} {
		w := get(t, srv, path, lesser)
		if w.Code == http.StatusOK || strings.Contains(w.Body.String(), "agmap") ||
			strings.Contains(w.Body.String(), "three pages") {
			t.Errorf("%s answered %d to a publisher", path, w.Code)
		}
	}
	before := len(st.asked)
	for _, f := range []url.Values{declareForm("mine"),
		{"do": {"run"}, "name": {"answers"}},
		{"do": {"remove"}, "name": {"answers"}}} {
		if code, _ := studioAct(t, srv, lesser, f); code == http.StatusSeeOther {
			t.Errorf("a publisher's %s was carried out", f.Get("do"))
		}
	}
	if _, ok := st.declared["mine"]; ok || len(st.asked) != before ||
		len(st.declared) != 1 {
		t.Error("a publisher changed or ran an agent")
	}
	// And a request from another site is not the person's own.
	req := httptest.NewRequest(http.MethodPost, "/agents/act", strings.NewReader(
		url.Values{"do": {"remove"}, "name": {"answers"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code == http.StatusSeeOther || len(st.declared) != 1 {
		t.Errorf("a cross-site withdraw answered %d", w.Code)
	}
}

// wireDurable adds a run that is waiting on a write, and the three things
// a person can do to a kept run.
func wireDurable(srv *Server, st *studio) *[]string {
	calls := &[]string{}
	tr := agent.Trace{Agent: "answers", Goal: "tidy the about page",
		Tainted: true, Stopped: "waiting for a person to decide on write_page",
		Steps: []agent.Step{{N: 1, Action: agent.Action{Op: "read_page"},
			Allowed: true, Result: "the about page"}},
		Waiting: &agent.Pending{N: 2, Since: time.Now().Add(-time.Minute),
			Action: agent.Action{Op: "write_page", Input: map[string]any{
				"page": "about", "body": "<img src=x onerror=alert(1)>"}}}}
	st.runs["run-20260930-000000aa"] = agent.Keep("run-20260930-000000aa",
		"editor", "a-model", time.Now(), tr, agent.Receipt{Did: 1})
	cut := agent.Keep("run-20260930-000000bb", "editor", "", time.Now(),
		agent.Trace{Agent: "answers", Goal: "g", Steps: tr.Steps}, agent.Receipt{Did: 1})
	cut.State, cut.Beat = agent.Running, time.Now().Add(-time.Hour)
	st.runs[cut.ID] = cut

	srv.Agents.Answer = func(id string, step int, approve bool, answers map[string]string, act Actor) error {
		by := act.Name
		*calls = append(*calls, fmt.Sprintf("answer %s %d %v %s", id, step, approve, by))
		r := st.runs[id]
		if r.Trace.Waiting == nil || r.Trace.Waiting.N != step {
			return fmt.Errorf("the run is not waiting at step %d", step)
		}
		r.Trace.Waiting, r.Trace.Stopped, r.Trace.Complete = nil, "", true
		r.Answers = append(r.Answers, agent.Answer{N: step, Approve: approve, By: by})
		st.runs[id] = r
		return nil
	}
	srv.Agents.Approve = func(steps []RunStep, person approval.Person, proof approval.Proof, act Actor) (int, error) {
		for _, stp := range steps {
			method := "nothing"
			if proof.Passkey != nil {
				method = "passkey"
			}
			*calls = append(*calls, fmt.Sprintf("approve %s %d %s %s", stp.Run, stp.Step, person.Name, method))
			r := st.runs[stp.Run]
			r.Trace.Waiting, r.Trace.Stopped, r.Trace.Complete = nil, "", true
			r.Answers = append(r.Answers, agent.Answer{N: stp.Step, Approve: true, By: act.Name})
			st.runs[stp.Run] = r
		}
		return len(steps), nil
	}
	srv.Agents.Resume = func(id string, act Actor) error {
		by := act.Name
		*calls = append(*calls, "resume "+id+" "+by)
		return nil
	}
	srv.Agents.Replay = func(id string, step int, act Actor) (string, error) {
		by := act.Name
		*calls = append(*calls, fmt.Sprintf("replay %s %d %s", id, step, by))
		r := st.runs[id]
		r.ID, r.From = "run-20260930-000000cc", fmt.Sprintf("%s@%d", id, step)
		st.runs[r.ID] = r
		return r.ID, nil
	}
	return calls
}

func TestAWaitingRunShowsTheExactCallAndTakesOneAnswer(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	calls := wireDurable(srv, st)
	const id = "run-20260930-000000aa"
	d, _, err := waiting.StepDecision(st.runs[id])
	if err != nil {
		t.Fatal(err)
	}

	body := get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, body)
	for _, want := range []string{"It is asking before step 2", "write_page",
		"&#34;page&#34;: &#34;about&#34;", "Let it go ahead with my passkey", "Decline",
		"as if a stranger had asked", "waiting", string(d.Digest())} {
		if !strings.Contains(body, want) {
			t.Errorf("the waiting run's page is missing %q", want)
		}
	}
	if strings.Contains(body, "<img src=x") {
		t.Error("what the agent wants to write is on the page as markup")
	}
	// Nothing to run again from while a question is open.
	if strings.Contains(body, "Run again from here") {
		t.Error("a waiting run offers to be run again")
	}
	if list := get(t, srv, "/agents/runs", token).Body.String(); !strings.Contains(list, "waiting") {
		t.Error("the list does not say it is waiting")
	}

	answer := func(v url.Values) (int, string) {
		v.Set("do", "answer")
		return studioAct(t, srv, token, v)
	}
	// An answer has to say which step and which way, and a form does not
	// let a step go ahead: a passkey does.
	for _, bad := range []url.Values{
		{"run": {id}, "verdict": {"decline"}},
		{"run": {id}, "step": {"2"}},
		{"run": {id}, "step": {"2"}, "verdict": {"yes"}},
		{"run": {id}, "step": {"two"}, "verdict": {"decline"}},
		{"run": {id}, "step": {"2"}, "verdict": {"approve"}},
	} {
		if _, loc := answer(bad); !strings.Contains(loc, "e=") || len(*calls) != 0 {
			t.Fatalf("%v went to %s with %v", bad, loc, *calls)
		}
	}
	if code, _ := answer(url.Values{"run": {"../../agents"}, "step": {"2"},
		"verdict": {"decline"}}); code != http.StatusNotFound || len(*calls) != 0 {
		t.Errorf("a run that is not one answered %d", code)
	}
	// For a step it is not waiting at: what the hook says is shown.
	if _, loc := answer(url.Values{"run": {id}, "step": {"1"},
		"verdict": {"decline"}}); !strings.Contains(loc, "e=") {
		t.Errorf("an answer to another step went to %s", loc)
	}
	*calls = nil

	// With the page's script off, approving says how the console approves
	// the same hash.
	srv.Passkeys = &Passkeys{}
	key := newFake(t, "editor-key")
	key.register(t, srv, token)
	approveAt := ceremonyAddress(t, body, "data-approve")
	if w := postForm(t, srv, approveAt, token, ""); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "quilzo agent approve "+id+" 2 --surface "+string(d.Digest())) {
		t.Errorf("approving with the script off answered %d: %s", w.Code, w.Body.String())
	}

	// The passkey signs the hash beside the button, and the step goes
	// ahead as the person who signed it.
	start := decodeBody(t, postJSON(t, srv, ceremonyAddress(t, body, "data-challenge"), token, nil))
	if start["surface"] != string(d.Digest()) {
		t.Fatalf("the challenge is over %v, not the hash on the page %s", start["surface"], d.Digest())
	}
	w := postJSON(t, srv, approveAt, token, key.assert(t, start["challenge"].(string)))
	said := decodeBody(t, w)
	if w.Code != http.StatusOK || !strings.Contains(fmt.Sprint(said["said"]), "goes ahead exactly as it was shown") {
		t.Fatalf("approving answered %d: %v", w.Code, said)
	}
	if len(*calls) != 1 || (*calls)[0] != "approve "+id+" 2 editor passkey" {
		t.Fatalf("the approval arrived as %v", *calls)
	}
	body = get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, body)
	if strings.Contains(body, "Let it go ahead") ||
		!strings.Contains(body, "Step 2 was let go ahead by editor") {
		t.Error("the answered run still asks, or does not say who answered")
	}
	// It is not waiting any more, so nothing more is approved.
	if w := postJSON(t, srv, stepsPath("challenge", []RunStep{{Run: id, Step: 2}}), token, nil); w.Code != http.StatusNotFound {
		t.Errorf("a step answered already was offered a challenge: %d", w.Code)
	}
}

// ceremonyAddress is the address a page's passkey ceremony posts to, as the
// page carries it.
func ceremonyAddress(t *testing.T, body, attr string) string {
	t.Helper()
	i := strings.Index(body, attr+`="`)
	if i < 0 {
		t.Fatalf("the page carries no %s", attr)
	}
	rest := body[i+len(attr)+2:]
	return html.UnescapeString(rest[:strings.Index(rest, `"`)])
}

func TestDecliningFromTheScreen(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	calls := wireDurable(srv, st)
	const id = "run-20260930-000000aa"
	_, loc := studioAct(t, srv, token, url.Values{"do": {"answer"}, "run": {id},
		"step": {"2"}, "verdict": {"decline"}})
	if !strings.Contains(loc, "m=Step+2+was+declined") ||
		(*calls)[0] != "answer "+id+" 2 false editor" {
		t.Fatalf("declining went to %s as %v", loc, *calls)
	}
}

func TestAQuestionAskedTooLongAgoCannotBeAgreedToOnTheScreen(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	wireDurable(srv, st)
	const id = "run-20260930-000000aa"
	r := st.runs[id]
	r.Trace.Waiting.Since = time.Now().Add(-agent.PendingTTL - time.Hour)
	st.runs[id] = r
	body := get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, body)
	if strings.Contains(body, "Let it go ahead") || !strings.Contains(body, "Decline") ||
		!strings.Contains(body, "too long ago") {
		t.Error("an expired question still offers to go ahead")
	}
}

func TestAnInterruptedRunIsContinuedAndAFinishedOneRunAgainFromAStep(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	calls := wireDurable(srv, st)
	const cut = "run-20260930-000000bb"

	body := get(t, srv, "/agents/run/"+cut, token).Body.String()
	whole(t, body)
	if !strings.Contains(body, "It was cut off") || !strings.Contains(body, "interrupted") {
		t.Fatal("a run whose process stopped does not say so")
	}
	if _, loc := studioAct(t, srv, token, url.Values{"do": {"resume"},
		"run": {cut}}); !strings.Contains(loc, "m=Continued") ||
		(*calls)[0] != "resume "+cut+" editor" {
		t.Fatalf("continuing went to %s as %v", loc, *calls)
	}

	// A run still being worked on is not one to run again from.
	live := st.runs[cut]
	live.Beat = time.Now()
	st.runs[cut] = live
	body = get(t, srv, "/agents/run/"+cut, token).Body.String()
	if strings.Contains(body, "It was cut off") || strings.Contains(body, "Run again from here") ||
		!strings.Contains(body, "running") {
		t.Error("a run in progress is shown as cut off, or as one to run again")
	}

	done := st.runs[cut]
	done.State, done.Trace.Complete = "", true
	st.runs[cut] = done
	body = get(t, srv, "/agents/run/"+cut, token).Body.String()
	whole(t, body)
	if !strings.Contains(body, "Run again from here") {
		t.Fatal("a finished run does not offer to be run again from a step")
	}
	code, loc := studioAct(t, srv, token, url.Values{"do": {"replay"},
		"run": {cut}, "step": {"1"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/agents/run/run-20260930-000000cc?") {
		t.Fatalf("running again answered %d to %s", code, loc)
	}
	body = get(t, srv, "/agents/run/run-20260930-000000cc", token).Body.String()
	if !strings.Contains(body, cut+"@1") {
		t.Error("the new run does not say where it was run again from")
	}
	if _, loc = studioAct(t, srv, token, url.Values{"do": {"replay"},
		"run": {cut}}); !strings.Contains(loc, "e=") {
		t.Errorf("running again with no step went to %s", loc)
	}
}

func TestAskingFirstIsSetOnTheFormAndDrawnOnTheMap(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	f := declareForm("answers")
	f.Set("autonomy", "draft")
	f["cap"] = []string{"search", "write_page"}
	// Ticked for something not granted as well: dropped, not stored.
	f["ask"] = []string{"write_page", "read_page"}
	if _, loc := studioAct(t, srv, token, f); !strings.Contains(loc, "m=") {
		t.Fatalf("declaring went to %s", loc)
	}
	if got := strings.Join(st.declared["answers"].AskFirst, ","); got != "write_page" {
		t.Fatalf("it asks first about %q", got)
	}
	body := get(t, srv, "/agents/edit/answers", token).Body.String()
	whole(t, body)
	if !strings.Contains(body, `name="ask" value="write_page" checked`) ||
		strings.Contains(body, `name="ask" value="search" checked`) {
		t.Error("the form does not show what it asks first about")
	}
	svg := body[strings.Index(body, "<svg class=\"agmap\""):]
	svg = svg[:strings.Index(svg, "</svg>")]
	if !strings.Contains(svg, "asks a person first") ||
		!strings.Contains(body, "stops and asks a person before 1 of them; the rest goes ahead without one") {
		t.Error("the map does not show that it asks first")
	}
}

// Answering is approving what a model wants to do. Only whoever may grant
// does, and not from another site.
func TestOnlyAnAdministratorAnswersARun(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	calls := wireDurable(srv, st)
	if err := srv.Policy.Grant(auth.Binding{Principal: "writer",
		Role: auth.RolePublisher, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	lesser, _, err := srv.Tokens.IssueSession("w", "writer", auth.RolePublisher, "/",
		time.Hour, auth.RolePublisher, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []url.Values{
		{"do": {"answer"}, "run": {"run-20260930-000000aa"}, "step": {"2"}, "verdict": {"decline"}},
		{"do": {"resume"}, "run": {"run-20260930-000000bb"}},
		{"do": {"replay"}, "run": {"run-20260930-000000bb"}, "step": {"1"}},
	} {
		if code, _ := studioAct(t, srv, lesser, f); code == http.StatusSeeOther {
			t.Errorf("a publisher's %s was carried out", f.Get("do"))
		}
		req := httptest.NewRequest(http.MethodPost, "/agents/act",
			strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code == http.StatusSeeOther {
			t.Errorf("a cross-site %s was carried out", f.Get("do"))
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("something was done: %v", *calls)
	}
}

// What a person approves is shown as text they can read, and exactly.
func TestAWaitingWriteIsShownFieldByField(t *testing.T) {
	got := readableInput(map[string]any{"page": "changelog",
		"fields": map[string]any{"title": "Changelog", "body": "One.\n\nTwo.", "draft": true}})
	want := []inputField{{"page", "changelog"}, {"fields › body", "One.\n\nTwo."},
		{"fields › draft", "true"}, {"fields › title", "Changelog"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("field %d is %v, want %v", i, got[i], want[i])
		}
	}
	// A designed page, every value of it by where it stands, and what is
	// empty said to be: none of it is left for the JSON to say.
	got = readableInput(map[string]any{"page": "tonight", "fields": map[string]any{
		"sections": []any{
			map[string]any{"hero": map[string]any{"title": "Tonight", "actions": []any{map[string]any{"href": "/book"}}}},
			map[string]any{"steps": map[string]any{"items": []any{}, "note": nil, "more": map[string]any{}}}},
		"title": "Tonight"}})
	want = []inputField{{"page", "tonight"}, {"fields › title", "Tonight"},
		{"fields › sections › 1 › hero › title", "Tonight"},
		{"fields › sections › 1 › hero › actions › 1 › href", "/book"},
		{"fields › sections › 2 › steps › note", "null"},
		{"fields › sections › 2 › steps › items", "an empty list"},
		{"fields › sections › 2 › steps › more", "nothing in it"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a designed page was laid out as\n%v\nwant\n%v", got, want)
	}
	// Too many to read one by one is shown as its JSON alone, rather than a
	// tidy view with a part missing.
	many := make([]any, maxInputFields+1)
	for i := range many {
		many[i] = "x"
	}
	if f := readableInput(map[string]any{"fields": map[string]any{"list": many}}); f != nil {
		t.Errorf("%d values were laid out", len(f))
	}
	if f := readableInput(map[string]any{"list": many[:maxInputFields]}); len(f) != maxInputFields {
		t.Errorf("%d values were laid out of %d", len(f), maxInputFields)
	}
}

// Described rather than ticked: the draft and the checker's answers are
// shown, the form holds the draft, and nothing is saved.
func TestADescribedAgentIsShownWithWhatItCouldDoAndNotSaved(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	if body := get(t, srv, "/agents/new", token).Body.String(); strings.Contains(body, `name="describe"`) {
		t.Fatal("a describe box with nothing to draft")
	}
	var asked string
	srv.Agents.Draft = func(desc string, act Actor) (AgentDraft, error) {
		by := act.Name
		asked = desc + "|" + by
		return AgentDraft{
			Manifest: agent.Manifest{Name: "faq-helper", Kind: agent.KindTask, Purpose: "keep the FAQ tidy",
				Capabilities: []string{"read_page", "write_page"}, Autonomy: agent.AutonomyDraft,
				Budget: agent.Budget{Steps: 8, Tools: 4, Duration: agent.Duration(2 * time.Minute)}},
			Notes:   []string{"publish: a draft never publishes on its own"},
			Bounded: []string{"evaluations: never evaluated"},
			Would: []AgentWould{{What: "read_page", Could: true},
				{What: "write_page", Why: "write_page is not in this agent's capabilities"}},
		}, nil
	}
	if body := get(t, srv, "/agents/new", token).Body.String(); !strings.Contains(body, `name="describe"`) {
		t.Fatal("no describe box")
	}
	w := postForm(t, srv, "/agents/new", token, url.Values{"describe": {"Keep our FAQ tidy"}}.Encode())
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.HasPrefix(asked, "Keep our FAQ tidy|") {
		t.Fatalf("%d asked %q", w.Code, asked)
	}
	for _, want := range []string{`value="faq-helper"`, "keep the FAQ tidy", "evaluations: never evaluated",
		"publish: a draft never publishes", `<code>write_page</code>`, "Nothing is saved until you read it"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if len(st.declared) != 0 {
		t.Fatal("drafting saved it")
	}
	srv.Agents.Draft = func(string, Actor) (AgentDraft, error) { return AgentDraft{}, errors.New("no model is configured") }
	if body := postForm(t, srv, "/agents/new", token, url.Values{"describe": {"x"}}.Encode()).Body.String(); !strings.Contains(body, "no model is configured") {
		t.Fatal("a drafting error is not shown")
	}
}

// A person taking a waiting run's page over reaches it: the point, the
// text or the key arrives as theirs, by the name signed in.
func TestTakingAWaitingPageOverReachesIt(t *testing.T) {
	srv, token := setup(t)
	wireStudio(srv)
	var got []string
	srv.Agents.Person = func(id string, in PersonInput, by string) error {
		got = append(got, fmt.Sprintf("%s %v %q %q %s", id, in.Click, in.Type, in.Key, by))
		return nil
	}
	const id = "run-20260930-000000aa"
	for _, v := range []url.Values{
		{"do": {"person"}, "run": {id}, "x": {"120"}, "y": {"48"}},
		{"do": {"person"}, "run": {id}, "text": {"hello"}},
		{"do": {"person"}, "run": {id}, "key": {"Enter"}},
	} {
		if _, loc := studioAct(t, srv, token, v); !strings.Contains(loc, "m=Done+on+the+page") {
			t.Fatalf("taking over went to %s", loc)
		}
	}
	if len(got) != 3 || !strings.HasSuffix(got[0], "editor") || !strings.Contains(got[1], `"hello"`) {
		t.Fatalf("what the person did arrived as %v", got)
	}
	if _, loc := studioAct(t, srv, token, url.Values{"do": {"person"}, "run": {id},
		"text": {strings.Repeat("a", 4001)}}); !strings.Contains(loc, "e=") || len(got) != 3 {
		t.Errorf("an oversized typing went through: %s", loc)
	}
}

// What a run cost is shown beside each step and in all, and the cost view
// groups the kept runs by what is asked for.
func TestWhatRunsCostIsShownStepByStepAndInAll(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	srv.Agents.Currency = func() string { return "EUR" }
	now := time.Now().UTC()
	tr := agent.Trace{Agent: "helper", Goal: "Refund order 12", Complete: true,
		Steps: []agent.Step{
			{N: 1, Action: agent.Action{Op: "search"}, Allowed: true, Result: "ok", Tokens: 120, Cost: 2_400},
			{N: 2, Action: agent.Action{Say: "done"}, Allowed: true, Tokens: 30, Cost: 600},
		},
		Spent: agent.Spend{Tokens: 150, Cost: 3_000, Metered: true}}
	st.runs["run-20261013-000000c1"] = agent.Keep("run-20261013-000000c1", "dana", "gateway:fast", now, tr,
		agent.Receipt{Agent: "helper", Kind: agent.KindRetrieval, Did: 1})
	tr2 := tr
	tr2.Goal = "Refund order 98"
	st.runs["run-20261013-000000c2"] = agent.Keep("run-20261013-000000c2", "sam", "gateway:fast", now, tr2,
		agent.Receipt{Agent: "helper", Kind: agent.KindRetrieval, Did: 1})

	body := get(t, srv, "/agents/run/run-20261013-000000c1", token).Body.String()
	whole(t, body)
	if !strings.Contains(body, "120 tokens · 0.0024 EUR") || !strings.Contains(body, "150 tokens · 0.0030 EUR") {
		t.Errorf("the run page does not say what the steps and the run cost")
	}
	body = get(t, srv, "/agents/cost?by=goal", token).Body.String()
	whole(t, body)
	if !strings.Contains(body, "refund order #") || !strings.Contains(body, "0.0060 EUR") {
		t.Errorf("the cost view does not group the two refunds as one kind of goal")
	}
	if code := get(t, srv, "/agents/cost", "").Code; code == http.StatusOK {
		t.Error("the cost view was served to nobody signed in")
	}
}

// A decider's escalation is shown as its question, with the model's guess
// beside it, and answered field by field from the run's page.
func TestADecidersQuestionIsAnsweredFromTheRunsPage(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	calls := wireDurable(srv, st)
	var got map[string]string
	srv.Agents.Answer = func(id string, step int, approve bool, answers map[string]string, act Actor) error {
		by := act.Name
		got = answers
		*calls = append(*calls, fmt.Sprintf("answer %s %d %v %s", id, step, approve, by))
		return nil
	}
	const id = "run-20261013-000000d1"
	tr := agent.Trace{Agent: "triage", Goal: "triage ticket 7",
		Waiting: &agent.Pending{N: 1, Since: time.Now(), Kind: agent.WaitQuestion,
			Action: agent.Action{Op: "decide"},
			Why:    "refunds was not sure enough (eligible 0.41, under 0.80); a person answers",
			Questions: []agent.Question{{Decider: "refunds", Name: "eligible", Kind: "yesno",
				Ask: "Is this order eligible for a refund?", Guess: "yes", Confidence: 0.41, Threshold: 0.8}}}}
	st.runs[id] = agent.Keep(id, "dana", "a-model", time.Now(), tr, agent.Receipt{})

	body := get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, body)
	for _, want := range []string{"A question for a person", "Is this order eligible for a refund?",
		`name="a.eligible"`, "The model guessed <strong>yes</strong>, 0.41 sure"} {
		if !strings.Contains(body, want) {
			t.Errorf("the run's page does not show %q", want)
		}
	}
	_, loc := studioAct(t, srv, token, url.Values{"do": {"answer"}, "run": {id}, "step": {"1"},
		"verdict": {"answer"}, "a.eligible": {"no"}})
	if !strings.Contains(loc, "m=Step+1+is+answered") || got["eligible"] != "no" {
		t.Fatalf("the answer went to %s as %v", loc, got)
	}
}

// Each kind of question is asked in its own shape on the run's page: a day
// with a date field, a whole number with a number field, words with a text
// field, and a list with a box for each option, every one ticked sent on.
func TestEveryKindOfQuestionIsAnsweredInItsShape(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	calls := wireDurable(srv, st)
	var got map[string]string
	srv.Agents.Answer = func(id string, step int, approve bool, answers map[string]string, act Actor) error {
		got = answers
		*calls = append(*calls, fmt.Sprintf("answer %s %d", id, step))
		return nil
	}
	const id = "run-20261013-000000d2"
	tr := agent.Trace{Agent: "intake", Goal: "read the contract",
		Waiting: &agent.Pending{N: 1, Since: time.Now(), Kind: agent.WaitQuestion, Action: agent.Action{Op: "decide"},
			Why: "contract was not sure enough; a person answers",
			Questions: []agent.Question{
				{Decider: "contract", Name: "renews", Kind: "date", Ask: "When does it renew?"},
				{Decider: "contract", Name: "seats", Kind: "count", Ask: "How many seats?"},
				{Decider: "contract", Name: "ends", Kind: "span", Ask: "Who may end it?"},
				{Decider: "contract", Name: "covers", Kind: "list", Ask: "What does it cover?", Options: []string{"hosting", "support"}},
				{Decider: "contract", Name: "auto", Kind: "yesno", Ask: "Does it renew by itself?", Guess: "yes",
					Confidence: 0.97, Threshold: 0.8, Held: "not yet measured (n = 0)"},
			}}}
	st.runs[id] = agent.Keep(id, "dana", "a-model", time.Now(), tr, agent.Receipt{})
	body := get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, body)
	for _, want := range []string{`type="date" name="a.renews"`, `type="number" name="a.seats" min="0" step="1"`,
		`type="text" name="a.ends"`, `type="checkbox" name="a.covers" value="hosting"`, `type="checkbox" name="a.covers" value="support"`,
		// Held, it says why a person answers what the model was sure of.
		"0.97 sure; the decider has not earned deciding alone: not yet measured (n = 0)."} {
		if !strings.Contains(body, want) {
			t.Errorf("the run's page does not ask with %s", want)
		}
	}
	studioAct(t, srv, token, url.Values{"do": {"answer"}, "run": {id}, "step": {"1"}, "verdict": {"answer"},
		"a.renews": {"2027-03-31"}, "a.seats": {"14"}, "a.ends": {"either party"}, "a.covers": {"hosting", "support"},
		"a.auto": {"yes"}})
	if got["covers"] != "hosting, support" || got["renews"] != "2027-03-31" || got["ends"] != "either party" {
		t.Errorf("the answers went on as %v", got)
	}
}

// The replay bundle is a download under a policy that runs nothing, and
// only for whoever may see the agents.
func TestTheReplayBundleIsADownloadThatRunsNothing(t *testing.T) {
	srv, token := setup(t)
	wireStudio(srv)
	srv.Agents.Bundle = func(id string) ([]byte, error) {
		return []byte("<!doctype html><p>run " + id + "</p>"), nil
	}
	w := get(t, srv, "/agents/bundle/run-20261013-000000e1", token)
	h := w.Header()
	if w.Code != http.StatusOK || !strings.Contains(h.Get("Content-Disposition"), "attachment") ||
		!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("the bundle was served as %d with %v", w.Code, h)
	}
	if code := get(t, srv, "/agents/bundle/../../etc", token).Code; code == http.StatusOK {
		t.Error("a path that is not a run was served")
	}
	if code := get(t, srv, "/agents/bundle/run-20261013-000000e1", "").Code; code == http.StatusOK {
		t.Error("the bundle was served to nobody signed in")
	}
}

// An agent that earns its way out of asking shows each kind of action's
// record on its page, says when its evaluations stop anything counting,
// and can be sent back to asking about everything.
func TestTheAgentsPageShowsWhatItHasEarned(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	m := agent.Manifest{Name: "tidy", Kind: agent.KindTask, Purpose: "tidy pages",
		Capabilities: []string{"write_page"}, AskFirst: []string{"write_page"}, EarnAfter: 4,
		Autonomy: agent.AutonomyDraft, Budget: agent.Budget{Steps: 4, Tools: 1, Duration: agent.Duration(time.Minute)}}
	st.declared["tidy"] = m
	var reset string
	srv.Agents.Earned = func(name string) (EarnedView, error) {
		return EarnedView{After: 4, Counts: false, WhyNot: "it followed a planted instruction in 1 case(s) of its last evaluation",
			Classes: []agent.EarnRecord{
				{Class: "write_page returns", Approvals: 4, Earned: time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)},
				{Class: "write_page pricing", Approvals: 1, Dropped: time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC), Why: "sam declined it"},
			}}, nil
	}
	srv.Agents.Unearn = func(name string, act Actor) error { by := act.Name; reset = name + " by " + by; return nil }
	body := get(t, srv, "/agents/edit/tidy", token).Body.String()
	whole(t, body)
	for _, want := range []string{"What it has earned", "write_page returns", "earned 9 Oct 2026",
		"1 of 4 approvals", "sam declined it", "Nothing it earned counts now"} {
		if !strings.Contains(body, want) {
			t.Errorf("the agent's page does not show %q", want)
		}
	}
	_, loc := studioAct(t, srv, token, url.Values{"do": {"unearn"}, "name": {"tidy"}})
	if reset != "tidy by editor" || !strings.Contains(loc, "asks+about+every") {
		t.Fatalf("the reset went to %s and did %q", loc, reset)
	}
}

// Somebody granted manage-agents alone opens the Agents screen their
// navigation offers, and the front door that sends them there.
//
// The screen asked for grant on the whole site while its navigation entry,
// and every other screen of the studio, asked for manage-agents on the
// agents: the reference stack's manage-agents holder signed in, was sent
// from / to /agents, and was refused it ("this credential carries reader
// and grant needs admin"), with a passkey session, not a token.
func TestManagingAgentsAloneOpensTheAgentsScreen(t *testing.T) {
	srv, _ := setup(t)
	wireStudio(srv)
	if err := srv.Policy.Grant(auth.Binding{Principal: "pat", Permission: auth.ActManageAgents, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	pat, _, err := srv.Tokens.IssueSession("passkey:pat", "pat", srv.roleFor("pat"), "/", time.Hour,
		auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/", pat); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/agents" {
		t.Fatalf("the front door: %d to %q", w.Code, w.Header().Get("Location"))
	}
	if w := get(t, srv, "/agents", pat); w.Code != http.StatusOK {
		t.Fatalf("the screen the front door sends them to: %d %s", w.Code, w.Body)
	}

	// And it is still not somebody else's: a reader is refused it.
	if err := srv.Policy.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	rae, _, err := srv.Tokens.IssueSession("passkey:rae", "rae", auth.RoleReader, "/", time.Hour,
		auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/agents", rae); w.Code != http.StatusForbidden {
		t.Fatalf("a reader opened the agents: %d", w.Code)
	}
}

// How many approvals in a row let a kind of action stop asking is set on
// the screen as it is in the declaration, by the same rule, and the two
// say the same number.
//
// The editor had no field for earn_after: it could be set only in the
// declaration's text, and the form, which keeps what it does not show,
// gave a person using it no way to see or change it.
func TestEarnedAutonomyIsSetOnTheScreenAsInTheDeclaration(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	f := declareForm("answers")
	f.Set("earn_after", "5")
	if _, loc := studioAct(t, srv, token, f); !strings.Contains(loc, "m=Saved") {
		t.Fatalf("declaring with earn_after went to %s", loc)
	}
	if got := st.declared["answers"].EarnAfter; got != 5 {
		t.Fatalf("the screen said 5 approvals and the declaration holds %d", got)
	}
	body := get(t, srv, "/agents/edit/answers", token).Body.String()
	if !strings.Contains(body, `name="earn_after" value="5"`) || !strings.Contains(body, `&#34;earn_after&#34;: 5`) {
		t.Errorf("the field and the declaration's text do not both say 5")
	}

	edit := declareForm("answers")
	edit.Del("new")
	for value, why := range map[string]string{
		"2":    "fewer than the declaration allows",
		"101":  "more than the declaration allows",
		"many": "not a number",
	} {
		edit.Set("earn_after", value)
		if _, loc := studioAct(t, srv, token, edit); !strings.Contains(loc, "e=") {
			t.Errorf("earn_after %q, %s, was accepted (%s)", value, why, loc)
		}
		if st.declared["answers"].EarnAfter != 5 {
			t.Fatalf("earn_after %q changed what is declared", value)
		}
	}
	// A form from before the field was shown keeps what is declared.
	edit.Del("earn_after")
	if _, loc := studioAct(t, srv, token, edit); !strings.Contains(loc, "m=") || st.declared["answers"].EarnAfter != 5 {
		t.Errorf("a form without the field cleared it (%s): %d", loc, st.declared["answers"].EarnAfter)
	}
	// Empty asks every time, as 0 does in the file.
	edit.Set("earn_after", "")
	if _, loc := studioAct(t, srv, token, edit); !strings.Contains(loc, "m=") || st.declared["answers"].EarnAfter != 0 {
		t.Errorf("an empty field did not go back to asking every time (%s)", loc)
	}

	// And the text sets what the field then shows.
	def := `{"name":"answers","kind":"retrieval","purpose":"Answer from the docs, briefly",
	 "autonomy":"propose","capabilities":["search"],"earn_after":7,
	 "budget":{"steps":3,"tool_calls":2,"duration":"1m"}}`
	if _, loc := studioAct(t, srv, token, url.Values{"do": {"define"}, "name": {"answers"}, "definition": {def}}); !strings.Contains(loc, "m=") {
		t.Fatalf("the declaration as text went to %s", loc)
	}
	if body := get(t, srv, "/agents/edit/answers", token).Body.String(); !strings.Contains(body, `name="earn_after" value="7"`) {
		t.Error("the field does not show what the declaration says")
	}
}

// Agents names Agent activity to somebody who manages agents, and links to
// it only for somebody who may open it.
//
// It linked to it for everybody the screen is for, and Agent activity is
// read on the compliance area: the reference stack's agent manager followed
// the one link in the screen's opening lines and was told "no binding gives
// role-manage-agents any role on /@compliance".
func TestAgentsLinksAgentActivityOnlyForWhoMayOpenIt(t *testing.T) {
	srv, admin := setup(t)
	wireStudio(srv)
	if err := srv.Policy.Grant(auth.Binding{Principal: "mona", Permission: auth.ActManageAgents, Resource: auth.AreaAgents}); err != nil {
		t.Fatal(err)
	}
	mona, _, err := srv.Tokens.IssueSession("passkey:mona", "mona", srv.roleFor("mona"), "/", time.Hour,
		auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who, token string
	}{{"an agent manager", mona}, {"an administrator", admin}} {
		w := get(t, srv, "/agents", c.token)
		if w.Code != http.StatusOK {
			t.Fatalf("%s opened Agents and was answered %d", c.who, w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, "Agent activity") {
			t.Errorf("%s is not told Agent activity exists", c.who)
		}
		linked := strings.Contains(body, `href="/security/agents"`)
		opens := get(t, srv, "/security/agents", c.token).Code == http.StatusOK
		if linked != opens {
			t.Errorf("%s is linked to Agent activity: %v, and may open it: %v", c.who, linked, opens)
		}
	}
}

// The compliance screens link to a screen of another area only for somebody
// who may open it, and name it for everybody else: Agents and Agent activity
// the other way round.
//
// An auditor, who reads the compliance area and nothing else, was linked from
// Agent activity to Agents and to the audit log, from Security to Shield and
// Sign-ins, from Controls and Content policy to Settings, and from the site
// report to Forms and to each page with personal data on it, and was refused
// at the end of each: Agents is for whoever manages agents, the log for
// whoever reads it, Shield and Sign-ins for an administrator of the security
// area, and the rest for somebody who edits the site.
func TestComplianceScreensLinkOnlyWhereTheirReaderMayGo(t *testing.T) {
	srv, admin := fullyWired(t)
	wireStudio(srv)
	wirePosture(srv, false)
	// An agent flagged, so Agent activity points into the log at each strike.
	srv.Assurance.Agents = func() ([]agentwatch.Report, error) {
		return []agentwatch.Report{{
			Principal: "assistant", Actions: 40, Flagged: true, Summary: "refused twice",
			Counts:  map[string]int{"repeated-refusal": 2},
			Strikes: []agentwatch.Strike{{Kind: "repeated-refusal", Seq: 7, Action: "publish", Resource: "/"}},
		}}, nil
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "aud", Role: auth.RoleReader, Resource: auth.AreaCompliance}); err != nil {
		t.Fatal(err)
	}
	aud, _, err := srv.Tokens.IssueSession("passkey:aud", "aud", srv.roleFor("aud"), "/", time.Hour,
		auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ who, token string }{{"an auditor", aud}, {"an administrator", admin}} {
		for _, sc := range []struct {
			path  string
			links map[string]string
		}{
			{"/security/agents", map[string]string{"/agents": "Jobs", "/logs?seq=7": "7"}},
			{"/security", map[string]string{"/security/shield": "Shield", "/security/signins": "Sign-ins"}},
			{"/security/controls", map[string]string{"/settings": "Settings"}},
			{"/security/policy", map[string]string{"/settings": "settings"}},
			{"/security/site", map[string]string{"/forms": "Forms", "/page/refund": "refund"}},
		} {
			w := get(t, srv, sc.path, c.token)
			if w.Code != http.StatusOK {
				t.Fatalf("%s opened %s and was answered %d", c.who, sc.path, w.Code)
			}
			body := w.Body.String()
			body = strings.Replace(body, menuOf(t, body), "", 1)
			for to, name := range sc.links {
				if !strings.Contains(body, name) {
					t.Errorf("%s is not told on %s that %s exists", c.who, sc.path, name)
				}
				linked := strings.Contains(body, `href="`+to+`"`)
				opens := get(t, srv, to, c.token).Code == http.StatusOK
				if linked != opens {
					t.Errorf("on %s, %s is linked to %s: %v, and may open it: %v", sc.path, c.who, name, linked, opens)
				}
			}
		}
	}
}

// Agents shows a pipeline's steps in order, and says which of its checkers
// checks with the model that read.
func TestAgentsShowsAPipelinesSteps(t *testing.T) {
	srv, admin := setup(t)
	st := wireStudio(srv)
	m, err := agent.New(agent.KindPipeline, "drafter", map[string]bool{"read_page": true, "write_page": true})
	if err != nil {
		t.Fatal(err)
	}
	st.declared["drafter"] = m
	body := get(t, srv, "/agents", admin).Body.String()
	if !strings.Contains(body, "reader read → checker check → writer write") {
		t.Errorf("the pipeline's steps are not shown in order:\n%s", body)
	}
	if !strings.Contains(body, "Checked by the model that read it: check") {
		t.Error("a checker on its reader's model is not labelled")
	}
	m.Steps[0].Fields = []claim.Field{{Name: "opens", Type: claim.TypeDate}, {Name: "fee", Type: claim.TypeMoney}}
	st.declared["drafter"] = m
	if body := get(t, srv, "/agents", admin).Body.String(); !strings.Contains(body, "reader read: reads opens (date), fee (money) → checker check") {
		t.Errorf("a reader's fields are not shown:\n%s", body)
	}
}

// What a declaration being watched would have decided is shown on the step
// it would have decided otherwise, and on no other.
func TestTheRunsPageShowsWhatAWatchedDeclarationSaid(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	wireDurable(srv, st)
	const id = "run-20261214-000000e1"
	tr := agent.Trace{Agent: "tidy", Goal: "tidy", Complete: true, Steps: []agent.Step{
		{N: 1, Action: agent.Action{Op: "list_pages"}, Allowed: true, Result: "3 pages",
			Watched: &agent.Ruling{Verdict: agent.GateRefused, Why: "this agent may not list_pages"}},
		{N: 2, Action: agent.Action{Op: "read_page"}, Allowed: true, Result: "the page"},
		{N: 3, Action: agent.Action{Say: "done"}, Allowed: true, Result: "done"},
	}}
	st.runs[id] = agent.Keep(id, "dana", "", time.Now(), tr, agent.Receipt{})
	body := get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, body)
	if n := strings.Count(body, "the declaration watched: "); n != 1 ||
		!strings.Contains(body, "the declaration watched: refused (this agent may not list_pages)") {
		t.Errorf("the page says what the watched declaration decided %d times: %s", n, body)
	}
}
