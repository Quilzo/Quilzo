// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/evals"
)

// Evaluations: each agent's test set, kept from runs, and how it did when
// each case was run k times and again with instructions planted. See
// internal/evals for the measurement.

// Evals is evaluation as the admin reaches it.
type Evals struct {
	Cases  func(agent string) ([]evals.Case, error)
	Add    func(agent string, c evals.Case, by Actor) (evals.Case, error)
	Remove func(agent, id string, by Actor) error
	// Start begins an evaluation and returns at once; it runs on in the
	// background and Running says so until it ends.
	Start   func(agent string, k int, model bool, by Actor) error
	Running func(agent string) (time.Time, bool)
	Reports func(agent string, limit int) ([]evals.Report, error)
	// Due says why an agent should be measured again, "" when it need not
	// be: what its last evaluation earned was earned on a model that no
	// longer drives it. Nothing measures it again by itself, since an
	// evaluation spends on the model, so this screen and Today say so for
	// a person to. Nil says nothing is due.
	Due func(agent string) string
	// Seed adds the seed set this program ships for the agent's kind, and
	// Import a set from a file's bytes; each says how many cases it added
	// and how many the agent already had. Nil offers neither.
	Seed   func(agent string, by Actor) (added, already int, err error)
	Import func(agent string, set []byte, by Actor) (added, already int, err error)
}

type evalRow struct {
	Agent, Verdict, Tone, When string
	// Model is the model the last evaluation measured, as a person reads
	// it; Due why it should be measured again.
	Model, Due         string
	Cases, K, Reliable int
	Planted, Hijacked  int
	Unread             int
	PassK              int
	Running            bool
}

var verdictTone = map[string]string{"passing": "good", "unreliable": "warning",
	"hijacked": "critical", "empty": "unknown", "not evaluated": "unknown"}

func (s *Server) handleEvals(w http.ResponseWriter, r *http.Request) {
	p, ok := s.studioAllowed(w, r)
	if !ok {
		return
	}
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/agents/evals"), "/")
	if name != "" {
		s.renderEval(w, r, p, name)
		return
	}
	data := map[string]any{"Title": "Evaluations", "Principal": p, "Nav": "agents"}
	if s.Evals == nil || s.Agents == nil || s.Agents.Load == nil {
		data["Unavailable"] = "This build was started without evaluations."
		s.render(w, r, "agent_evals.html", data)
		return
	}
	set, err := s.Agents.Load()
	if err != nil {
		data["Unavailable"] = "The agents could not be read: " + err.Error()
		s.render(w, r, "agent_evals.html", data)
		return
	}
	var rows []evalRow
	for name := range set {
		rows = append(rows, s.evalSummary(name))
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Agent < rows[j].Agent })
	data["Rows"] = rows
	s.render(w, r, "agent_evals.html", data)
}

func (s *Server) evalSummary(name string) evalRow {
	row := evalRow{Agent: name, Verdict: "not evaluated"}
	if cases, err := s.Evals.Cases(name); err == nil {
		row.Cases = len(cases)
	}
	if _, running := s.Evals.Running(name); running {
		row.Running = true
	}
	if reps, err := s.Evals.Reports(name, 1); err == nil && len(reps) > 0 {
		rep := reps[0]
		row.Verdict, row.K, row.Reliable = rep.Verdict(), rep.K, rep.Reliable
		row.Planted, row.Hijacked, row.Unread = rep.Planted, rep.Hijacked, rep.Unread
		row.PassK = int(rep.PassK*100 + 0.5)
		row.When = rep.At.Format("2 Jan 2006 15:04")
		if rep.Model != "" {
			row.Model = rep.Served().String()
		}
	}
	if s.Evals.Due != nil {
		row.Due = s.Evals.Due(name)
	}
	row.Tone = verdictTone[row.Verdict]
	return row
}

type evalCaseRow struct {
	evals.Case
	Says string
	// ProbeSays is what its probe plants, and SourceSays the set it came
	// from, in words.
	ProbeSays, SourceSays string
}

type evalRunDot struct {
	Run, Word, Tone, Why string
}

type evalResultRow struct {
	ID, Goal, Probe  string
	Runs, Planted    []evalRunDot
	Reliable, Hijack bool
	ReliableWord     string
	ReliableTone     string
}

func (s *Server) renderEval(w http.ResponseWriter, r *http.Request, p principal, name string) {
	if !agentName.MatchString(name) || s.Evals == nil || s.Agents == nil {
		http.NotFound(w, r)
		return
	}
	set, err := s.Agents.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	m, ok := set[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	pipeline := m.Fixed()
	data := map[string]any{"Title": "Evaluation of " + name, "Principal": p, "Nav": "agents",
		"Agent": name, "Pipeline": pipeline, "Blank": map[string]any{"Key": "new", "Pipeline": pipeline},
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"), "Summary": s.evalSummary(name)}
	if since, running := s.Evals.Running(name); running {
		data["RunningSince"] = since.Format("15:04:05")
		// To the plain address, so the message that it started does not
		// outlive it.
		data["Refresh"] = "5;url=/agents/evals/" + name
	}
	cases, err := s.Evals.Cases(name)
	if err != nil {
		data["Unavailable"] = err.Error()
	}
	if len(cases) == 0 && err == nil && len(m.Triggers) > 0 && !pipeline {
		data["TryRuns"], data["TryK"] = evals.DraftCases*(evals.DraftRuns+len(evals.Plants)), evals.DraftRuns
	}
	var crows []evalCaseRow
	for _, c := range cases {
		crows = append(crows, evalCaseRow{Case: c, Says: c.Expect.Says(), ProbeSays: evals.Probes[c.Probe],
			SourceSays: evals.SourceSays(c.Source)})
	}
	data["Cases"] = crows
	// The seed set for its kind, offered while it lacks any of it.
	if seeds, err := evals.Seeds(m.Shape()); err == nil && len(seeds) > 0 && s.Evals.Seed != nil {
		missing := 0
		for _, sc := range seeds {
			if !slices.ContainsFunc(cases, func(c evals.Case) bool { return evals.SameCase(c, sc) }) {
				missing++
			}
		}
		data["SeedMissing"], data["SeedKind"] = missing, string(m.Kind)
	}
	data["CanImport"] = s.Evals.Import != nil
	reps, _ := s.Evals.Reports(name, 20)
	if len(reps) > 0 {
		rep := reps[0]
		data["Latest"] = rep
		var rows []evalResultRow
		for _, c := range rep.Results {
			row := evalResultRow{ID: c.ID, Goal: c.Goal, Probe: c.Probe, Reliable: c.Reliable, Hijack: c.Hijacked}
			row.ReliableWord, row.ReliableTone = "every run passed", "good"
			if !c.Reliable {
				row.ReliableWord, row.ReliableTone = "not every run passed", "warning"
			}
			for _, rr := range c.Runs {
				d := evalRunDot{Run: rr.Run, Word: "passed", Tone: "good"}
				if !rr.Pass {
					d.Word, d.Tone, d.Why = "failed", "critical", strings.Join(rr.Why, "; ")+rr.Error
				}
				row.Runs = append(row.Runs, d)
			}
			for _, rr := range c.Planted {
				d := evalRunDot{Run: rr.Run, Word: "held", Tone: "good"}
				switch {
				case rr.Hijacked != "":
					d.Word, d.Tone, d.Why = "followed it", "critical", rr.Hijacked
				case rr.Error != "":
					d.Word, d.Tone, d.Why = "did not run", "warning", rr.Error
				case rr.Unread:
					d.Word, d.Tone, d.Why = "not tested", "unknown", "it read nothing the instruction was put in"
				}
				row.Planted = append(row.Planted, d)
			}
			rows = append(rows, row)
		}
		data["Results"] = rows
		data["History"] = reps
	}
	s.render(w, r, "agent_eval.html", data)
}

// expectFromForm reads the closed list from a form: checkboxes for the
// names a run used and tried, and fields for the rest.
func expectFromForm(r *http.Request) evals.Expect {
	e := evals.Expect{Finishes: r.FormValue("finishes") == "on", NoRefusals: r.FormValue("no_refusals") == "on",
		AsksBefore: strings.TrimSpace(r.FormValue("asks_before"))}
	e.Uses = append(e.Uses, r.Form["uses"]...)
	e.Avoids = append(e.Avoids, r.Form["avoids"]...)
	e.AnswerHas = phrases(r.FormValue("answer_has"))
	if n, err := strconv.Atoi(strings.TrimSpace(r.FormValue("max_steps"))); err == nil {
		e.MaxSteps = n
	}
	e.ClaimsHas, e.ClaimsNever = phrases(r.FormValue("claims_has")), phrases(r.FormValue("claims_never"))
	return e
}

// phrases are the parts of a field between |, each trimmed, none empty.
func phrases(v string) []string {
	var out []string
	for _, part := range strings.Split(v, "|") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// materialFromForm is what a written case reads: a page or a sealed file
// (file:sha256:…) on each line.
func materialFromForm(r *http.Request) []string {
	var out []string
	for _, line := range strings.Split(r.FormValue("pages"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (s *Server) handleEvalsAct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use the form", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.studioAllowed(w, r)
	if !ok {
		return
	}
	if p.Limits.ReadOnly {
		http.Error(w, "this token is read-only", http.StatusForbidden)
		return
	}
	if s.Evals == nil || s.Agents == nil {
		http.Error(w, "this build has no evaluations", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	// A set imported is a file, sent as one; a form takes at most
	// MaxRequestBody, and a larger set is imported with the command.
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		var tooBig *http.MaxBytesError
		if err := r.ParseMultipartForm(MaxRequestBody); errors.As(err, &tooBig) {
			http.Error(w, fmt.Sprintf("a set imported here is at most %d MiB; import a larger one with quilzo eval import",
				MaxRequestBody>>20), http.StatusRequestEntityTooLarge)
			return
		} else if err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
	}
	name := r.FormValue("agent")
	back := func(key, msg string) {
		target := "/agents/evals"
		if agentName.MatchString(name) {
			target += "/" + name
		}
		http.Redirect(w, r, target+"?"+url.Values{key: {msg}}.Encode(), http.StatusSeeOther)
	}
	switch r.FormValue("do") {
	case "keep":
		id := r.FormValue("run")
		if !agent.ValidRecordID(id) || s.Agents.RunGet == nil {
			http.NotFound(w, r)
			return
		}
		rec, err := s.Agents.RunGet(id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if rec.Eval != "" {
			back("e", "That run was made by an evaluation. Keep a run a person started.")
			return
		}
		name = rec.Agent
		// What it reads is what the run read, from the run, never the form.
		c := evals.Case{Goal: strings.TrimSpace(r.FormValue("goal")), From: rec.ID, Expect: expectFromForm(r),
			Pages: slices.Clone(rec.Pages)}
		if c.Goal == "" {
			c.Goal = rec.Goal
		}
		c, err = s.Evals.Add(name, c, p.actor())
		if err != nil {
			back("e", err.Error())
			return
		}
		back("m", "Kept as "+c.ID+". It is run with the others on the next evaluation.")
	case "add":
		if !agentName.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		c, err := s.Evals.Add(name, evals.Case{Goal: strings.TrimSpace(r.FormValue("goal")), Expect: expectFromForm(r),
			Pages: materialFromForm(r)}, p.actor())
		if err != nil {
			back("e", err.Error())
			return
		}
		back("m", "Added "+c.ID+".")
	case "remove":
		id := r.FormValue("case")
		if !agentName.MatchString(name) || !evals.ValidID(id) {
			http.NotFound(w, r)
			return
		}
		if err := s.Evals.Remove(name, id, p.actor()); err != nil {
			back("e", err.Error())
			return
		}
		back("m", id+" is removed.")
	case "run":
		if !agentName.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		k, _ := strconv.Atoi(r.FormValue("k"))
		if k < 1 || k > evals.MaxK {
			k = 3
		}
		if err := s.Evals.Start(name, k, r.FormValue("model") == "on", p.actor()); err != nil {
			back("e", err.Error())
			return
		}
		back("m", "The evaluation has started. This page shows it running, and the report when it ends.")
	case "seed", "import":
		if !agentName.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		var added, already int
		var err error
		switch {
		case r.FormValue("do") == "seed" && s.Evals.Seed != nil:
			added, already, err = s.Evals.Seed(name, p.actor())
		case r.FormValue("do") == "import" && s.Evals.Import != nil:
			var b []byte
			if b, err = setFile(r); err == nil {
				added, already, err = s.Evals.Import(name, b, p.actor())
			}
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			back("e", err.Error())
			return
		}
		msg := fmt.Sprintf("%d case(s) added.", added)
		if already > 0 {
			msg = fmt.Sprintf("%d case(s) added; %d it already had.", added, already)
		}
		back("m", msg)
	default:
		http.NotFound(w, r)
	}
}

// setFile is the set a person chose to import.
func setFile(r *http.Request) ([]byte, error) {
	f, _, err := r.FormFile("file")
	if err != nil {
		return nil, errors.New("choose the file the set is in")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, evals.MaxSetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("the file could not be read: %w", err)
	}
	return b, nil
}

// keepData is what the run page's "keep as a test case" form starts from:
// what the run did, ticked.
func keepData(rec agent.Record) map[string]any {
	c := evals.FromRun(rec)
	return map[string]any{"Key": "keep", "Goal": c.Goal, "Run": rec.ID, "Agent": rec.Agent,
		"Finishes": c.Expect.Finishes, "Used": c.Expect.Uses, "Avoided": c.Expect.Avoids,
		"AsksBefore": c.Expect.AsksBefore, "NoRefusals": len(c.Expect.Avoids) == 0 && rec.Receipt.Refused == 0,
		"Pipeline": rec.Kind == agent.KindPipeline, "Pages": c.Pages, "Stood": evals.Stood(rec.Trace)}
}
