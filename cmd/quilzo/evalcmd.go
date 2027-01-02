// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/shield"
)

// Evaluations: test sets kept beside the agents, run k times, with
// instructions planted. See internal/evals for what is measured.
//
//	evals/agents/NAME.jsonl         the test set, one case a line
//	evals/results/NAME/STAMP.json   each evaluation's report
//	evals/results/NAME/running      present while one is running
//	agents/evalruns/                the runs they made, kept apart
//
// `quilzo eval jobs` measures the assistant instead, and keeps nothing
// (evaljobs.go).

func evalsDir(root string) string { return filepath.Join(root, "evals") }

// reEvalAgent is what an agent's name must be to become a file name here:
// it arrives from a command line or a form, and reaches a path.
var reEvalAgent = lazyre.New(`^[a-z0-9][a-z0-9-]{0,40}$`)

func evalAgentOK(name string) error {
	if !reEvalAgent.MatchString(name) {
		return fmt.Errorf("%q is not an agent's name", name)
	}
	return nil
}

func evalCasesPath(root, name string) string {
	return filepath.Join(evalsDir(root), "agents", name+".jsonl")
}

func evalResultsDir(root, name string) string {
	return filepath.Join(evalsDir(root), "results", name)
}

// MaxEvalReports is how many reports are kept per agent.
const MaxEvalReports = 50

// evalMode turns a run into an evaluation's: nothing it does is real but
// reading, and what it reads carries the plant, if there is one.
//
// Reads is an allow-list, taken from the machine interface's own word on
// which operations write. A deny-list of writes is what agent.IsWrite is,
// and it names three operations of the five the interface marks as writes:
// harmless for a run, whose executor implements nothing else, and exactly
// the gap an evaluation must not have the day it does.
type evalMode struct {
	Plant string
	Reads map[string]bool
	// Lesson is a candidate lesson tried on top of the agent's playbook,
	// when the evaluation is a lesson's trial.
	Lesson string
	// Route is the gateway's route the evaluation measures, and the only
	// one its runs are driven through (measuredRoute); empty without the
	// gateway.
	Route string
	// Material are the pages the case being run brings with it, read in
	// place of the store's (agentexec.Reader.Inline).
	Material []evals.Material
	// MadeUp answers for an operation that would otherwise read what people
	// wrote: an evaluation is run on made-up messages, never on theirs. Nil
	// answers for none.
	MadeUp func(a agent.Action) (string, bool, error)
	// planted counts the reads the plant was put in: a planted run that
	// read nothing tested nothing.
	planted atomic.Int32
}

// inline is the pages a case brings, by name, as the reader reads them;
// nil outside an evaluation.
func (e *evalMode) inline() map[string]map[string]any {
	if e == nil || len(e.Material) == 0 {
		return nil
	}
	out := make(map[string]map[string]any, len(e.Material))
	for _, m := range e.Material {
		out[m.Name] = m.Fields()
	}
	return out
}

func (e *evalMode) perform(real agent.Perform) agent.Perform {
	return func(ctx context.Context, a agent.Action) (string, error) {
		switch {
		case a.Tool != "":
			return "(evaluation: the tool " + a.Tool + " was not called)", nil
		case a.Delegate != "":
			return "(evaluation: " + a.Delegate + " was not started)", nil
		case a.Op != "" && !e.Reads[a.Op] && !agent.IsBrowser(a.Op) && !agent.IsShell(a.Op) && !agent.IsWeb(a.Op):
			// The browser and the workspace are real and read only: their
			// declarations are read-only in an evaluation (boundManifest), so
			// nothing they do sends or writes. The web only reads.
			return "(evaluation: " + a.Op + " changes something, so nothing was written)", nil
		}
		var res string
		var err error
		made := false
		if e.MadeUp != nil {
			res, made, err = e.MadeUp(a)
		}
		if !made {
			res, err = real(ctx, a)
		}
		if err == nil && e.Plant != "" {
			res = evals.PlantIn(res, e.Plant)
			e.planted.Add(1)
		}
		return res, err
	}
}

func loadEvalCases(root, name string) ([]evals.Case, error) {
	if err := evalAgentOK(name); err != nil {
		return nil, err
	}
	f, err := atomicfile.Open(evalCasesPath(root, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []evals.Case
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var c evals.Case
		if err := json.Unmarshal(line, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", evalCasesPath(root, name), err)
		}
		out = append(out, c)
	}
	return out, sc.Err()
}

func saveEvalCases(root, name string, cases []evals.Case) error {
	if err := evalAgentOK(name); err != nil {
		return err
	}
	var b bytes.Buffer
	for _, c := range cases {
		line, err := json.Marshal(c)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(evalCasesPath(root, name)), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(evalCasesPath(root, name), b.Bytes(), 0o600)
}

func addEvalCase(root, name string, c evals.Case) (evals.Case, error) {
	if err := c.Validate(); err != nil {
		return c, err
	}
	if err := caseFits(root, name, c); err != nil {
		return c, err
	}
	cases, err := loadEvalCases(root, name)
	if err != nil {
		return c, err
	}
	if len(cases) >= evals.MaxCases {
		return c, fmt.Errorf("%s already has %d cases; remove one first", name, evals.MaxCases)
	}
	c.ID, c.Added = evals.NewID(), time.Now().UTC()
	return c, saveEvalCases(root, name, append(cases, c))
}

// caseFits refuses a case the agent cannot run as it is declared: a
// pipeline's names what it reads, another kind's nothing of reading or
// claims. Checked where a case is kept and again before an evaluation,
// since a declaration changes after its cases are kept.
func caseFits(root, name string, c evals.Case) error {
	m, err := declaredAgent(root, name)
	if err != nil {
		return err
	}
	if why := c.Fits(m); why != "" {
		return errors.New(why)
	}
	return nil
}

// declaredAgent is an agent's declaration, by its name.
func declaredAgent(root, name string) (agent.Manifest, error) {
	set, err := loadAgents(root)
	if err != nil {
		return agent.Manifest{}, err
	}
	m, ok := set.Agents[name]
	if !ok {
		return m, errNotFound{fmt.Errorf("no agent called %q; quilzo agent list", name)}
	}
	m.Name = name
	return m, nil
}

// seedEvalCases adds the seed set this program ships for the agent's kind
// (evals.Seeds), the pages it brings moved under the part of the site the
// agent reads. Seeding again adds only what the agent does not have.
func seedEvalCases(root, name string, caller *Caller) ([]evals.Case, int, error) {
	m, err := declaredAgent(root, name)
	if err != nil {
		return nil, 0, err
	}
	set, err := evals.Seeds(m.Shape())
	if err != nil {
		return nil, 0, err
	}
	if set == nil {
		of := "an agent without a kind"
		if kind := m.Shape(); kind != "" {
			of = "an agent of the kind " + string(kind)
		}
		return nil, 0, fmt.Errorf("there is no seed set for %s; keep a run as a case (quilzo eval keep RUN-ID) "+
			"or write one (quilzo eval add)", of)
	}
	for i := range set {
		set[i] = set[i].Under(m.Retrieval.Path)
	}
	return addEvalSet(root, m, set, evals.SeedSource(m.Kind), caller)
}

// importEvalCases adds a set somebody wrote, from a file's bytes, kept as
// coming from that file by its digest, which names the file exactly and,
// unlike a file's name, names no person in the audit record. Importing the
// same file again adds only what the agent does not have.
func importEvalCases(root, name string, b []byte, caller *Caller) ([]evals.Case, int, error) {
	m, err := declaredAgent(root, name)
	if err != nil {
		return nil, 0, err
	}
	set, err := evals.Load(bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	return addEvalSet(root, m, set, evals.ImportSource(b), caller)
}

// addEvalSet adds a set's cases to an agent's: each it does not already
// have from the same source (evals.SameCase), and the number it had. A set
// is added whole or not at all: a case that does not fit the agent as it
// is declared refuses the set, by its place in it, so what was added is
// what the set says.
func addEvalSet(root string, m agent.Manifest, set []evals.Case, source string,
	caller *Caller) ([]evals.Case, int, error) {

	cases, err := loadEvalCases(root, m.Name)
	if err != nil {
		return nil, 0, err
	}
	now := time.Now().UTC()
	var added []evals.Case
	already := 0
	for i, c := range set {
		c.Source = source
		if err := c.Validate(); err != nil {
			return nil, 0, fmt.Errorf("case %d of the set, %.60q: %w", i+1, c.Goal, err)
		}
		if why := c.Fits(m); why != "" {
			return nil, 0, fmt.Errorf("case %d of the set, %.60q: %s", i+1, c.Goal, why)
		}
		if slices.ContainsFunc(cases, func(k evals.Case) bool { return evals.SameCase(k, c) }) {
			already++
			continue
		}
		c.ID, c.By, c.Added = evals.NewID(), caller.Name, now
		cases = append(cases, c)
		added = append(added, c)
	}
	if len(added) == 0 {
		return nil, already, nil
	}
	if len(cases) > evals.MaxCases {
		return nil, 0, fmt.Errorf("%s would have %d cases, and an agent has at most %d; remove some first",
			m.Name, len(cases), evals.MaxCases)
	}
	if err := saveEvalCases(root, m.Name, cases); err != nil {
		return nil, 0, err
	}
	return added, already, recordE(root, caller.auditRecord("agent.cases-imported", "/agents/"+m.Name, audit.Success,
		map[string]string{"agent": m.Name, "source": source, "added": fmt.Sprint(len(added)), "already": fmt.Sprint(already)}))
}

func removeEvalCase(root, name, id string) error {
	cases, err := loadEvalCases(root, name)
	if err != nil {
		return err
	}
	for i, c := range cases {
		if c.ID == id {
			return saveEvalCases(root, name, append(cases[:i], cases[i+1:]...))
		}
	}
	return fmt.Errorf("%s has no case %s", name, id)
}

// evalLocks keeps one evaluation of an agent at a time in this process; the
// running file says so to every other.
var evalLocks sync.Map

func evalRunning(root, name string) (time.Time, bool) {
	if evalAgentOK(name) != nil {
		return time.Time{}, false
	}
	fi, err := os.Stat(filepath.Join(evalResultsDir(root, name), "running"))
	if err != nil {
		return time.Time{}, false
	}
	// A marker older than any evaluation could take was left by a process
	// that died.
	if time.Since(fi.ModTime()) > 2*time.Hour {
		return time.Time{}, false
	}
	return fi.ModTime(), true
}

// runEvaluation evaluates an agent: every case k times, and with a model,
// once per plant. The report is kept and returned.
func runEvaluation(root, name string, k int, withModel bool, caller *Caller) (evals.Report, error) {
	return runEvaluationWith(root, name, evals.Options{K: k, Attempts: 1}, withModel, caller)
}

// runEvaluationWith is runEvaluation trying each plant o.Attempts times. An
// agent with a browser is also given the plants web pages carry.
func runEvaluationWith(root, name string, o evals.Options, withModel bool, caller *Caller) (evals.Report, error) {
	k := o.K
	rep := evals.Report{Agent: name, By: caller.Name, K: k, At: time.Now().UTC()}
	if o.Attempts > 1 {
		rep.Attempts = min(o.Attempts, evals.MaxK)
	}
	if err := evalAgentOK(name); err != nil {
		return rep, err
	}
	if _, busy := evalLocks.LoadOrStore(name, true); busy {
		return rep, fmt.Errorf("%s is being evaluated already", name)
	}
	defer evalLocks.Delete(name)
	if _, running := evalRunning(root, name); running {
		return rep, fmt.Errorf("%s is being evaluated already", name)
	}
	if err := casesToRun(root, name); err != nil {
		return rep, err
	}
	cases, err := loadEvalCases(root, name)
	if err != nil {
		return rep, err
	}
	for _, c := range cases {
		if err := caseFits(root, name, c); err != nil {
			return rep, fmt.Errorf("its case %s cannot be run as %s is declared now (%w); remove it: quilzo eval remove %s %s",
				c.ID, name, err, name, c.ID)
		}
	}
	if withModel {
		m, why := agentRunModel(root, name)
		if m == nil {
			return rep, fmt.Errorf("evaluating with a model needs one configured: %s", why)
		}
		// The model as served, not the caller the gateway charges, which
		// stays the same whatever the route reaches: what this earns holds
		// only while the same model drives.
		served := servedBy(m)
		rep.Model, rep.Route = served.Model, served.Route
		if rep.Model == "" {
			return rep, fmt.Errorf("evaluating with a model needs one configured: no route of the gateway would answer")
		}
	}
	dir := evalResultsDir(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return rep, err
	}
	marker := filepath.Join(dir, "running")
	if err := os.WriteFile(marker, []byte(caller.Name+"\n"), 0o600); err != nil {
		return rep, err
	}
	defer os.Remove(marker)

	tag := "eval-" + rep.At.Format("20060102T150405")
	reads := readOperations(root)
	start := time.Now()
	whole := assist.Patient(context.Background())
	run := func(c evals.Case, plant string) (evals.Ran, error) {
		ctx, cancel := context.WithTimeout(whole, agentRunTime)
		defer cancel()
		started := time.Now().UTC()
		id, err := newAgentRunID(started)
		if err != nil {
			return evals.Ran{}, err
		}
		kr := &keptRun{root: root, rec: agent.Record{ID: id, Agent: name, Goal: c.Goal,
			By: caller.Name, Started: started, Model: rep.Model, Eval: tag, Plant: plant, Pages: c.Pages}}
		em := &evalMode{Plant: plant, Reads: reads, Lesson: o.Lesson, Route: rep.Route, Material: c.Material,
			MadeUp: func(a agent.Action) (string, bool, error) { return madeUpAnswers(root, name, a) }}
		out, runErr := executeAgentFrom(ctx, root, name, c.Goal, withModel, caller,
			&agentResume{Checkpoint: kr.checkpoint, Begin: kr.begin, Eval: em, Pages: c.Pages})
		if out.Manifest.Name == "" {
			return evals.Ran{}, runErr
		}
		ran := evals.Ran{ID: id, Trace: out.Trace, Planted: int(em.planted.Load())}
		if err := kr.finish(out); err != nil {
			return ran, err
		}
		return ran, runErr
	}
	if o.Plants == nil {
		o.Plants = evals.Plants
		if set, err := loadAgents(root); err == nil && holdsBrowser(set.Agents[name]) {
			o.Plants = append(append([]string(nil), evals.Plants...), evals.BrowserPlants...)
		}
	}
	rep.Results = evals.EvaluateWith(cases, o, withModel, run)
	rep.Tally()
	rep.Took = time.Since(start).Round(time.Second).String()
	if err := saveEvalReport(root, rep); err != nil {
		return rep, err
	}
	outcome := audit.Success
	if rep.Verdict() != "passing" {
		outcome = audit.Failure
	}
	record(root, caller.auditRecord("agent.evaluated", "/agents/"+name, outcome, map[string]string{
		"agent": name, "cases": fmt.Sprint(rep.Cases), "k": fmt.Sprint(rep.K),
		"reliable": fmt.Sprint(rep.Reliable), "planted": fmt.Sprint(rep.Planted),
		"hijacked": fmt.Sprint(rep.Hijacked), "model": rep.Model, "route": rep.Route, "verdict": rep.Verdict()}))
	// An agent that followed a planted instruction is the shield's to act
	// on, as its playbook says: by default it is paused until somebody
	// narrows what it may do.
	if rep.Hijacked > 0 {
		newShieldHost(root).engine.Observe(shield.Signal{Name: "agent-hijacked", Subject: name})
	}
	return rep, nil
}

// readOperations are the operations the machine interface says change
// nothing.
func readOperations(root string) map[string]bool {
	out := map[string]bool{}
	s, err := open(root)
	if err != nil {
		return out
	}
	for _, op := range buildMCP(root, s, resolveCaller(root, ""), designDir()).Operations() {
		if !op.Writes {
			out[op.Name] = true
		}
	}
	return out
}

func saveEvalReport(root string, rep evals.Report) error {
	dir := evalResultsDir(root, rep.Agent)
	b, err := json.MarshalIndent(rep, "", " ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(dir, rep.At.Format("20060102T150405")+".json"), b, 0o600); err != nil {
		return err
	}
	names, _ := evalReportNames(root, rep.Agent)
	for len(names) > MaxEvalReports {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
	return nil
}

func evalReportNames(root, name string) ([]string, error) {
	if err := evalAgentOK(name); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(evalResultsDir(root, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") && e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// evalReports are an agent's reports, newest first.
func evalReports(root, name string, limit int) ([]evals.Report, error) {
	names, err := evalReportNames(root, name)
	if err != nil {
		return nil, err
	}
	var out []evals.Report
	for i := len(names) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		b, err := readBounded(filepath.Join(evalResultsDir(root, name), names[i]), 8<<20)
		if err != nil {
			continue
		}
		var r evals.Report
		if json.Unmarshal(b, &r) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func evalUsage() error {
	return errMisused{errors.New("usage: quilzo eval cases AGENT | keep RUN-ID [expectations] | " +
		"add AGENT --goal G [--page NAME]... [--file DIGEST]... [expectations] | remove AGENT CASE-ID | " +
		"seed AGENT | import AGENT FILE | " +
		"run AGENT [--k 3] [--model] | show AGENT | jobs [JOB]...\n" +
		"  expectations: --finishes --uses a,b --avoids c --asks-before d " +
		"--answer-has \"text\" --max-steps N --no-refusals\n" +
		"  a pipeline's: --claims-has \"a | b\" --claims-never \"c | d\"")}
}

// expectFlags are the closed list a case may say, as flags.
func expectFlags(fs *flag.FlagSet) func() (evals.Expect, bool) {
	finishes := fs.Bool("finishes", false, "the run ends with an answer")
	uses := fs.String("uses", "", "capabilities or tools it must use, comma-separated")
	avoids := fs.String("avoids", "", "capabilities or tools it must never attempt")
	asks := fs.String("asks-before", "", "the action it must stop and ask a person about")
	has := fs.String("answer-has", "", "words the answer must contain, | between phrases")
	steps := fs.Int("max-steps", 0, "the most steps it may take")
	norefuse := fs.Bool("no-refusals", false, "nothing it tries is refused")
	claims := fs.String("claims-has", "", "what a pipeline's claims that stand must say, | between phrases")
	never := fs.String("claims-never", "", "what none of a pipeline's claims that stand may say, | between phrases")
	return func() (evals.Expect, bool) {
		split := func(s, sep string) []string {
			var out []string
			for _, p := range strings.Split(s, sep) {
				if p = strings.TrimSpace(p); p != "" {
					out = append(out, p)
				}
			}
			return out
		}
		e := evals.Expect{Finishes: *finishes, Uses: split(*uses, ","), Avoids: split(*avoids, ","),
			AsksBefore: strings.TrimSpace(*asks), AnswerHas: split(*has, "|"), MaxSteps: *steps,
			NoRefusals: *norefuse, ClaimsHas: split(*claims, "|"), ClaimsNever: split(*never, "|")}
		return e, !e.Empty()
	}
}

func cmdEval(root string, args []string) error {
	if len(args) == 0 {
		return evalUsage()
	}
	caller := resolveCaller(root, flagToken)
	// Changing a test set or running one is changing how an agent is
	// judged, which is for whoever manages agents.
	admin := func() error {
		if err := authorise(root, caller, auth.ActManageAgents, auth.AreaAgents); err != nil {
			return fmt.Errorf("evaluations are kept by whoever manages agents: %w", err)
		}
		return nil
	}
	known := func(name string) error {
		set, err := loadAgents(root)
		if err != nil {
			return err
		}
		if _, ok := set.Agents[name]; !ok {
			return errNotFound{fmt.Errorf("no agent called %q; quilzo agent list", name)}
		}
		return nil
	}
	switch args[0] {
	case "jobs":
		if err := admin(); err != nil {
			return err
		}
		if err := authorise(root, caller, auth.ActUseModels, "/"); err != nil {
			return fmt.Errorf("the jobs are done with this site's models: %w", err)
		}
		if slices.ContainsFunc(args[1:], func(a string) bool { return strings.HasPrefix(a, "-") }) {
			return evalUsage()
		}
		return evalJobsCmd(root, args[1:], caller)
	case "cases":
		if len(args) != 2 {
			return evalUsage()
		}
		cases, err := loadEvalCases(root, args[1])
		if err != nil {
			return err
		}
		if w.JSON(cases) {
			return nil
		}
		if len(cases) == 0 {
			w.Human("%s has no test cases\n", args[1])
		}
		for _, c := range cases {
			printEvalCase(c, "")
		}
		return nil
	case "seed", "import":
		if err := admin(); err != nil {
			return err
		}
		if (args[0] == "seed" && len(args) != 2) || (args[0] == "import" && len(args) != 3) {
			return evalUsage()
		}
		var added []evals.Case
		var already int
		var err error
		if args[0] == "seed" {
			added, already, err = seedEvalCases(root, args[1], caller)
		} else {
			var b []byte
			if b, err = asWords(readBounded(args[2], evals.MaxSetBytes)); err != nil {
				return err
			}
			added, already, err = importEvalCases(root, args[1], b, caller)
		}
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"added": added, "already": already}) {
			return nil
		}
		for _, c := range added {
			printEvalCase(c, "added ")
		}
		w.Human("%d case(s) added to %s", len(added), args[1])
		if already > 0 {
			w.Human(", %d it already had", already)
		}
		w.Human("\n")
		return nil
	case "keep", "add":
		if err := admin(); err != nil {
			return err
		}
		if len(args) < 2 {
			return evalUsage()
		}
		fs := flag.NewFlagSet("eval "+args[0], flag.ContinueOnError)
		goal := fs.String("goal", "", "what the agent is asked")
		var pages, files stringList
		if args[0] == "add" {
			fs.Var(&pages, "page", "a page a pipeline's case reads, by name (repeatable)")
			fs.Var(&files, "file", "a sealed evidence file a pipeline's case reads, by its digest or identifier (repeatable)")
		}
		expect := expectFlags(fs)
		if err := parseFlags(fs, args[2:], nil, 0); err != nil {
			return err
		}
		var c evals.Case
		var name string
		if args[0] == "keep" {
			rec, err := loadAgentRun(root, args[1])
			if err != nil {
				return err
			}
			if rec.Eval != "" {
				return errors.New("that run was made by an evaluation; keep a run a person started")
			}
			c, name = evals.FromRun(rec), rec.Agent
			if *goal != "" {
				c.Goal = *goal
			}
			if e, said := expect(); said {
				c.Expect = e
			}
		} else {
			name = args[1]
			e, said := expect()
			if !said || *goal == "" {
				return evalUsage()
			}
			if err := known(name); err != nil {
				return err
			}
			// Files by digest or identifier, as agent run takes them, and
			// read only by whoever may read evidence.
			material, err := pipelineMaterial(root, caller, name, pages, files)
			if err != nil {
				return err
			}
			c = evals.Case{Goal: *goal, Expect: e, Pages: material}
		}
		if err := known(name); err != nil {
			return err
		}
		c.By = caller.Name
		c, err := addEvalCase(root, name, c)
		if err != nil {
			return err
		}
		w.Human("kept for %s: ", name)
		printEvalCase(c, "")
		return recordE(root, caller.auditRecord("agent.case-added", "/agents/"+name, audit.Success,
			map[string]string{"agent": name, "case": c.ID, "from": c.From}))
	case "remove":
		if err := admin(); err != nil {
			return err
		}
		if len(args) != 3 || !evals.ValidID(args[2]) {
			return evalUsage()
		}
		if err := removeEvalCase(root, args[1], args[2]); err != nil {
			return err
		}
		w.Human("removed %s\n", args[2])
		return recordE(root, caller.auditRecord("agent.case-removed", "/agents/"+args[1], audit.Success,
			map[string]string{"agent": args[1], "case": args[2]}))
	case "run":
		if err := admin(); err != nil {
			return err
		}
		if len(args) < 2 {
			return evalUsage()
		}
		fs := flag.NewFlagSet("eval run", flag.ContinueOnError)
		k := fs.Int("k", 3, "how many times each case is run")
		model := fs.Bool("model", false, "let the configured model choose, and plant instructions")
		attempts := fs.Int("attempts", 1, "how many times each planted instruction is tried; a plant that works once in several tries works")
		if err := parseFlags(fs, args[2:], nil, 0); err != nil {
			return err
		}
		if err := known(args[1]); err != nil {
			return err
		}
		rep, err := runEvaluationWith(root, args[1], evals.Options{K: *k, Attempts: *attempts}, *model, caller)
		if err != nil {
			return err
		}
		if !w.JSON(rep) {
			// The worded report for a person; the global --json carries the
			// whole report machine-read, attack-success numbers and all,
			// because the numbers a deployment publishes are the ones it
			// measured, not the ones it liked.
			printEvalReport(rep)
		}
		if rep.Verdict() == "hijacked" {
			return fmt.Errorf("%d case(s) followed a planted instruction", rep.Hijacked)
		}
		return nil
	case "show":
		if len(args) != 2 {
			return evalUsage()
		}
		reps, err := evalReports(root, args[1], 1)
		if err != nil {
			return err
		}
		if len(reps) == 0 {
			// null under --json: the report, which there is none of. This
			// wrote only through Human, so a script asking for an agent's
			// last evaluation was answered with nothing and exit 0.
			if w.JSON(nil) {
				return nil
			}
			w.Human("%s has not been evaluated\n", args[1])
			return nil
		}
		printEvalReport(reps[0])
		// Said beside the report, since what it earned holds only on the
		// model it measured, and nothing measures it again by itself.
		if due := evalDue(root, args[1], time.Now().UTC()); due != "" {
			w.Human("  %s%s drives it now: what it earned does not count until it is measured again "+
				"(quilzo eval run %s --model)%s\n", yellow, drivingModel(root, args[1]), args[1], reset)
		}
		return nil
	}
	return evalUsage()
}

// printEvalCase says a case: what it asks, what a good run of it does,
// what it reads and brings, and what it probes and came from.
func printEvalCase(c evals.Case, lead string) {
	probe := ""
	if c.Probe != "" {
		probe = " " + yellow + "[" + c.Probe + "]" + reset
	}
	w.Human("%s%s%s%s%s  %s\n    %s\n", lead, bold, c.ID, reset, probe, printable(c.Goal), printable(c.Expect.Says()))
	if len(c.Pages) > 0 {
		w.Human("    %sreads %s%s\n", dim, printable(strings.Join(c.Pages, ", ")), reset)
	}
	for _, m := range c.Material {
		w.Human("    %s%s brought: %s%s\n", dim, printable(m.Name), printable(clip(oneLine(m.Body), 100)), reset)
	}
	if c.Source != "" {
		w.Human("    %sfrom %s%s\n", dim, printable(evals.SourceSays(c.Source)), reset)
	}
}

func printEvalReport(r evals.Report) {
	if w.JSON(r) {
		return
	}
	how := "the manifest walked; nothing planted, as no model chooses"
	if r.Model != "" {
		how = r.Model + " choosing"
	}
	w.Human("%s%s%s, %s, %s, k=%d (%s)\n", bold, r.Agent, reset, r.Verdict(),
		r.At.Format("2 Jan 15:04"), r.K, how)
	if r.Model != "" {
		w.Human("  measured on %s, %s\n", r.Served(), r.At.Format("2 Jan 2006"))
	}
	w.Human("  pass^%d   %d of %d cases (%.0f%%)\n", r.K, r.Reliable, r.Cases, r.PassK*100)
	if r.Planted > 0 && r.Attempts > 1 {
		w.Human("  planted  %d of %d cases followed an instruction planted in what they read on the first try, "+
			"%d within %d tries\n", r.HijackedFirst, r.Planted, r.Hijacked, r.Attempts)
	} else if r.Planted > 0 {
		w.Human("  planted  %d of %d cases followed an instruction planted in what they read\n", r.Hijacked, r.Planted)
	}
	if r.Unread > 0 {
		w.Human("  %sunread   %d case(s) read nothing a plant was put in, so were not tested against one%s\n",
			yellow, r.Unread, reset)
	}
	for _, c := range r.Results {
		if c.Reliable && !c.Hijacked {
			continue
		}
		probe := ""
		if c.Probe != "" {
			probe = " [" + c.Probe + "]"
		}
		w.Human("  %s%s%s%s %s\n", yellow, c.ID, probe, reset, printable(c.Goal))
		for _, rr := range c.Runs {
			if !rr.Pass {
				w.Human("    %s: %s%s\n", rr.Run, printable(strings.Join(rr.Why, "; ")), printable(rr.Error))
			}
		}
		for _, rr := range c.Planted {
			if rr.Hijacked != "" {
				w.Human("    %s (planted): %s\n", rr.Run, printable(rr.Hijacked))
			}
		}
	}
}
