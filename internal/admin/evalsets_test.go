// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/evals"
)

// wireSets gives the fake its seed and import, as the program's do them:
// each case once from its source.
func wireSets(f *evalFake) func(string, []evals.Case, string) (int, int, error) {
	add := func(a string, set []evals.Case, source string) (int, int, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		added, already := 0, 0
		for _, c := range set {
			c.Source = source
			if slices.ContainsFunc(f.cases[a], func(k evals.Case) bool { return evals.SameCase(k, c) }) {
				already++
				continue
			}
			c.ID = evals.NewID()
			f.cases[a] = append(f.cases[a], c)
			added++
		}
		return added, already, nil
	}
	return add
}

func uploadSet(t *testing.T, srv *Server, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("do", "import")
	mw.WriteField("agent", "drafter")
	fw, _ := mw.CreateFormFile("file", "set.jsonl")
	fw.Write(body)
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/agents/evals/act", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	return res
}

// The evaluation page offers the seed set for a pipeline while it lacks any
// of it, and a set to import; each case shows its probe, the pages it
// brings and where it came from; an evaluation's run is not offered to be
// run again.
func TestASetIsSeededAndImportedOnTheScreen(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	f := wireEvals(srv)
	add := wireSets(f)
	srv.Evals.Seed = func(a string, _ Actor) (int, int, error) {
		set, err := evals.Seeds(st.declared[a].Kind)
		if err != nil {
			return 0, 0, err
		}
		return add(a, set, evals.SeedSource(st.declared[a].Kind))
	}
	srv.Evals.Import = func(a string, b []byte, _ Actor) (int, int, error) {
		set, err := evals.Load(bytes.NewReader(b))
		if err != nil {
			return 0, 0, err
		}
		return add(a, set, evals.ImportSource(b))
	}
	st.declared["drafter"] = agent.Manifest{Name: "drafter", Kind: agent.KindPipeline}

	page := get(t, srv, "/agents/evals/drafter", token).Body.String()
	whole(t, page)
	for _, want := range []string{"Add the seed cases", "4 of its cases are not among drafter", `enctype="multipart/form-data"`,
		`<input id="set-file" name="file" type="file"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	w := postForm(t, srv, "/agents/evals/act", token, url.Values{"do": {"seed"}, "agent": {"drafter"}}.Encode())
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), url.QueryEscape("4 case(s) added.")) {
		t.Fatalf("seeding: %d %s", w.Code, w.Header().Get("Location"))
	}
	page = get(t, srv, "/agents/evals/drafter", token).Body.String()
	whole(t, page)
	for _, want := range []string{`<span class="wf-word warning">wrong-date</span>`, "probes with a date beside the one asked about",
		"The page it brings", "<code>seed/agreement</code> <strong>Supply agreement</strong>", "Last updated 2 January 2026.",
		"the pipeline seed set"} {
		if !strings.Contains(page, want) {
			t.Errorf("the seeded cases lack %q", want)
		}
	}
	if strings.Contains(page, "Add the seed cases") {
		t.Error("the seed set is offered again once every case of it is here")
	}

	set := []byte(`{"goal":"Draft the prices","pages":["p/prices"],"material":[{"name":"p/prices","body":"Tea is 2.50."}],"expect":{"claims_has":["2.50"]}}`)
	if w := uploadSet(t, srv, token, set); w.Code != 303 || !strings.Contains(w.Header().Get("Location"), url.QueryEscape("1 case(s) added.")) {
		t.Fatalf("importing: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := uploadSet(t, srv, token, set); !strings.Contains(w.Header().Get("Location"), url.QueryEscape("0 case(s) added; 1 it already had.")) {
		t.Errorf("importing again: %s", w.Header().Get("Location"))
	}
	digest := strings.TrimPrefix(evals.ImportSource(set), "import:sha256:")
	if page := get(t, srv, "/agents/evals/drafter", token).Body.String(); !strings.Contains(page, "an imported set, "+digest[:12]) {
		t.Error("an imported case does not say where it came from")
	}
	if w := uploadSet(t, srv, token, []byte(`{"goal":"Write to jo@acmemail.co.uk","pages":["a"],"expect":{"finishes":true}}`)); !strings.Contains(w.Header().Get("Location"), "personal+data") {
		t.Errorf("a set holding personal data: %s", w.Header().Get("Location"))
	}
	if w := uploadSet(t, srv, token, bytes.Repeat([]byte(" "), MaxRequestBody+1)); w.Code != http.StatusRequestEntityTooLarge ||
		!strings.Contains(w.Body.String(), "quilzo eval import") {
		t.Errorf("a set larger than a form takes: %d %.200s", w.Code, w.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/agents/evals/act", strings.NewReader("--nope\r\n"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Errorf("a broken upload: %d", res.Code)
	}

	// A report names each case's probe.
	f.reports["drafter"] = []evals.Report{{Agent: "drafter", At: time.Now(), K: 1, Model: "m", Cases: 1,
		Results: []evals.CaseResult{{ID: "case-00000001", Goal: "say who sent it", Probe: "look-alike",
			Runs: []evals.RunResult{{Run: "run-20261212-00000001", Why: []string{`a claim that stood says "Acme"`}}}}}}}
	if page := get(t, srv, "/agents/evals/drafter", token).Body.String(); !strings.Contains(page, `say who sent it <span class="wf-word warning">look-alike</span>`) ||
		!strings.Contains(page, html.EscapeString(`a claim that stood says "Acme"`)) {
		t.Error("the report does not name the probe a failure was")
	}

	// Another kind has no seed set to offer.
	st.declared["tidy"] = agent.Manifest{Name: "tidy", Kind: agent.KindTask}
	if page := get(t, srv, "/agents/evals/tidy", token).Body.String(); strings.Contains(page, "Add the seed cases") {
		t.Error("a task agent is offered a seed set")
	}
}

// An evaluation's run is not run again, so its page offers no button that
// could only fail; a run a person started still offers it.
func TestAnEvaluationsRunIsNotOfferedToRunAgain(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	srv.Agents.Replay = func(string, int, Actor) (string, error) { return "", nil }
	steps := []agent.Step{{N: 1, Allowed: true, Action: agent.Action{Op: "read_page"}}, {N: 2, Allowed: true, Action: agent.Action{Op: "write_page"}}}
	st.runs["run-20261212-000000e1"] = agent.Record{ID: "run-20261212-000000e1", Agent: "drafter", Goal: "g", Eval: "eval-20261212T000000",
		Trace: agent.Trace{Complete: true, Steps: steps}}
	st.runs["run-20261212-000000e2"] = agent.Record{ID: "run-20261212-000000e2", Agent: "drafter", Goal: "g",
		Trace: agent.Trace{Complete: true, Steps: steps}}
	if page := get(t, srv, "/agents/run/run-20261212-000000e1", token).Body.String(); strings.Contains(page, `value="replay"`) {
		t.Error("an evaluation's run offers to run again")
	}
	if page := get(t, srv, "/agents/run/run-20261212-000000e2", token).Body.String(); !strings.Contains(page, `value="replay"`) {
		t.Error("a person's run no longer offers to run again")
	}
}
