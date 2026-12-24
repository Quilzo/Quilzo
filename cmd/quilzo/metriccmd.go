// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// `quilzo metric`: the numbers leadership follows, and what it will accept
// of them. A metric is a typed query over a population, drafted by a person
// or a model and approved by somebody else; its values are stored when they
// are counted, and a trend is those values.

func init() {
	registerCLI(cliModule{
		module:  "metric",
		command: "metric",
		heading: "security programme: metrics and the appetite (a number is n of N, counted by an approved query)",
		help: "  quilzo metric list                       the metrics, each with its newest value and whether it is met\n" +
			"  quilzo metric show NAME                  one metric, with every value stored\n" +
			"  quilzo metric schema                     the JSON schema a metric's draft fills in\n" +
			"  quilzo metric draft FILE                 propose a metric from a draft (FILE, or - for standard input);\n" +
			"                                            --owner NAME says who answers for it\n" +
			"  quilzo metric approve ID --surface HASH  approve a metric or an appetite that waits for you, typing back\n" +
			"                                            the hash `quilzo approval show ID` gives\n" +
			"  quilzo metric measure NAME | --due       count one approved metric now, or every one that is due\n" +
			"  quilzo metric appetite                   the appetite in force: what is allowed of each metric\n" +
			"  quilzo metric appetite set NAME --allow METRIC>=N,METRIC<=N  set the appetite, N in every hundred; two\n" +
			"                                            people approve it; --words TEXT is what leadership said of it\n",
		run: cmdMetric,
		needs: map[string]need{
			"metric":              {action: auth.ActApprove},
			"metric list":         {action: auth.ActView},
			"metric show":         {action: auth.ActView},
			"metric schema":       {action: auth.ActView},
			"metric appetite":     {action: auth.ActView},
			"metric appetite set": {action: auth.ActEditDraft},
			"metric draft":        {action: auth.ActEditDraft},
			"metric approve":      {action: auth.ActApprove},
			"metric measure":      {action: auth.ActEditDraft},
		},
		area:   register.Area,
		bare:   "list",
		reads:  [][]string{{"metric", "list"}, {"metric", "schema"}, {"metric", "appetite"}},
		absent: []string{"metric", "show", "nothing"},
		ops:    metricOps,
		jobs:   func(root string) []upkeep.Job { return []upkeep.Job{metricsJob(root)} },
		notForRuns: "a metric is proposed by a person and approved by another, and a run that drafted one would choose " +
			"the number it is judged by; a run reads them under the class of data its model accepts",
		runReads: map[string]dataclass.Class{"metric_list": dataclass.Internal, "metric_show": dataclass.Internal},
	})
}

func cmdMetric(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["metric"]}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return metricList(root)
	case "show":
		pos, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{fmt.Errorf("usage: quilzo metric show NAME; `quilzo metric list` names them")}
		}
		return metricShow(root, pos[0])
	case "schema":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		if w.JSON(programme.MetricSchema()) {
			return nil
		}
		b, err := json.MarshalIndent(programme.MetricSchema(), "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	case "draft":
		return metricDraft(root, args[1:])
	case "approve":
		return approveDecision(root, args[1:], "metric", register.KindMetric, register.KindRiskAppetite)
	case "measure":
		return metricMeasure(root, args[1:])
	case "appetite":
		if len(args) > 1 && args[1] == "set" {
			return appetiteSet(root, args[2:])
		}
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return appetiteShow(root)
	default:
		return errMisused{fmt.Errorf("unknown metric command %q; try list, show, schema, draft, approve, measure or appetite", args[0])}
	}
}

func metricDraft(root string, args []string) error {
	fs := flag.NewFlagSet("metric draft", flag.ContinueOnError)
	owner := fs.String("owner", "", "who answers for it; whoever approves it when not given")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo metric draft FILE (or - for standard input); `quilzo metric schema` is what it holds")}
	}
	var b []byte
	var err error
	if pos[0] == "-" {
		b, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	} else {
		b, err = atomicfile.Read(pos[0])
	}
	if err != nil {
		return err
	}
	d, err := programme.ParseMetric(b)
	if err != nil {
		return errMisused{err}
	}
	p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
	if err != nil {
		return err
	}
	var who register.ID
	if *owner != "" {
		if who, err = p.Reg.SubjectFor(*owner, "person"); err != nil {
			return err
		}
	}
	got, err := p.ProposeMetric(by, d, who)
	if err != nil {
		return programmeError(err)
	}
	if w.JSON(got) {
		return nil
	}
	fmt.Printf("  the metric %s%s%s waits for somebody who did not draft it: on Sign-off in the admin, or at the console, "+
		"where `quilzo approval show %s` shows it and the hash they type back to\n    quilzo metric approve %s --surface HASH\n",
		bold, d.Name, reset, got.ID, got.ID)
	fmt.Printf("  %snothing counts it until then, and its query is filed under %s%s\n", dim, got.Query.Digest, reset)
	return nil
}

func metricMeasure(root string, args []string) error {
	fs := flag.NewFlagSet("metric measure", flag.ContinueOnError)
	due := fs.Bool("due", false, "count every approved metric that is due")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if *due == (len(pos) == 1) {
		return errMisused{fmt.Errorf("usage: quilzo metric measure NAME | --due")}
	}
	p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
	if err != nil {
		return err
	}
	if *due {
		n, err := p.MeasureDue(by)
		if w.JSON(map[string]any{"measured": n}) {
			return registerError(err)
		}
		fmt.Printf("  counted %s\n", count(n, "metric"))
		return registerError(err)
	}
	l, _, err := p.MetricNamed(pos[0])
	if err != nil {
		return programmeError(err)
	}
	m, err := p.MeasureMetric(by, l.ID)
	if err != nil {
		return programmeError(err)
	}
	if m.Problem != "" {
		return fmt.Errorf("%s was not counted: %s", clip(pos[0], 40), m.Problem)
	}
	if w.JSON(m) {
		return nil
	}
	fmt.Printf("  %d of %d, on facts that are %s at the weakest\n", m.Value.Numerator, m.Value.Denominator, m.Value.Grade)
	if m.Receipt.Commit != "" {
		fmt.Printf("  %sthe register stands at %s%s\n", dim, m.Receipt.Commit, reset)
	}
	return nil
}

// metricValueWords is a metric's newest value in words: n of N and when, or that
// there is none.
func metricValueWords(l programme.MetricLine) string {
	val, ok := l.Latest()
	if !ok {
		return "no value yet"
	}
	return fmt.Sprintf("%d of %d on %s, %s", val.Numerator, val.Denominator, val.At.At().Format("2 Jan 2006"),
		strings.ToLower(seckit.GradeWord(val.Grade)))
}

func metricList(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	list, v, err := p.Metrics()
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"metrics": list, "head": v.Commit()}) {
		return nil
	}
	if len(list) == 0 {
		fmt.Println("  no metric is approved yet; `quilzo metric draft FILE` proposes one, and `quilzo metric schema` is what the file holds")
		return nil
	}
	for _, l := range list {
		fmt.Printf("  %s%-16s%s %-16s %s; the target is %s\n", bold, printable(l.Metric.Name), reset, l.State, metricValueWords(l),
			programme.TargetWords(l.Metric.Target))
		sayMetricTrouble(l, "                   ")
	}
	return nil
}

func sayMetricTrouble(l programme.MetricLine, indent string) {
	if l.Breach != "" {
		fmt.Printf("%s%soutside the appetite: %s%s\n", indent, bold, printable(l.Breach), reset)
	}
	if l.Problem != "" {
		fmt.Printf("%s%snot counted now: %s%s\n", indent, bold, printable(l.Problem), reset)
	}
}

func metricShow(root, name string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	l, _, err := p.MetricNamed(name)
	if err != nil {
		return programmeError(err)
	}
	if w.JSON(l) {
		return nil
	}
	fmt.Printf("  %s%s%s  %s, counted over: %s\n", bold, printable(l.Metric.Name), reset, printable(l.Metric.Title), printable(l.Population))
	fmt.Printf("  %s; the target is %s\n", l.State, programme.TargetWords(l.Metric.Target))
	sayMetricTrouble(l, "  ")
	if l.Metric.Owner != "" {
		fmt.Printf("  answered for by %s\n", printable(p.Who(l.Metric.Owner)))
	}
	fmt.Println()
	for i, val := range l.Trend {
		if l.ChangedAt(i) {
			fmt.Printf("    %swhat it counts changed here%s\n", dim, reset)
		}
		fmt.Printf("    %s  %d of %d  %s%s%s\n", val.At.At().Format("2 Jan 2006 15:04"), val.Numerator, val.Denominator, dim, val.Grade, reset)
	}
	sayApproval(p, l.Metric.Approval)
	return nil
}

// tolerancesOf reads METRIC>=N and METRIC<=N, separated by commas.
func tolerancesOf(words string) (map[string]register.Target, error) {
	out := map[string]register.Target{}
	for _, part := range splitList(words) {
		name, number, way := "", "", register.Direction("at-least")
		var ok bool
		if name, number, ok = strings.Cut(part, ">="); !ok {
			if name, number, ok = strings.Cut(part, "<="); !ok {
				return nil, fmt.Errorf("%q is not a metric and what is allowed of it, as mfa>=95 or overdue<=5", clip(part, 40))
			}
			way = "at-most"
		}
		name = strings.TrimSpace(name)
		n, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		if err != nil || name == "" {
			return nil, fmt.Errorf("%q is not a metric and what is allowed of it, as mfa>=95 or overdue<=5", clip(part, 40))
		}
		if _, twice := out[name]; twice {
			return nil, fmt.Errorf("%q is given twice", clip(name, 40))
		}
		out[name] = register.Target{Direction: way, InHundred: n}
	}
	return out, nil
}

func appetiteSet(root string, args []string) error {
	fs := flag.NewFlagSet("metric appetite set", flag.ContinueOnError)
	allow := fs.String("allow", "", "what is allowed of each metric, as mfa>=95,overdue<=5")
	words := fs.String("words", "", "what leadership said of it")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 || *allow == "" {
		return errMisused{fmt.Errorf("usage: quilzo metric appetite set NAME --allow 'METRIC>=N,METRIC<=N'")}
	}
	ask := programme.AppetiteAsk{Name: pos[0], Words: *words}
	var err error
	if ask.Tolerances, err = tolerancesOf(*allow); err != nil {
		return errMisused{err}
	}
	p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
	if err != nil {
		return err
	}
	d, err := p.SetAppetite(by, ask)
	if err != nil {
		return programmeError(err)
	}
	return sayDecided(d, "metric")
}

// appetiteRow is one tolerance of the appetite in force, beside how the
// metric stands to it.
type appetiteRow struct {
	Metric string                `json:"metric"`
	Allows register.Target       `json:"allows"`
	State  programme.MetricState `json:"state"`
	Breach string                `json:"breach,omitempty"`
}

// appetiteRows is the appetite in force as every surface shows it.
func appetiteRows(p *programme.Programme) (a register.RiskAppetite, set bool, rows []appetiteRow, err error) {
	if a, set, err = p.Appetite(); err != nil || !set {
		return a, set, nil, err
	}
	list, _, err := p.Metrics()
	if err != nil {
		return a, set, nil, err
	}
	for _, l := range list {
		if l.Tolerance != nil {
			rows = append(rows, appetiteRow{Metric: l.Metric.Name, Allows: *l.Tolerance, State: l.State, Breach: l.Breach})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Metric < rows[j].Metric })
	return a, set, rows, nil
}

func appetiteShow(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	a, set, rows, err := appetiteRows(p)
	if err != nil {
		return err
	}
	if !set {
		if w.JSON(map[string]any{"appetite": nil}) {
			return nil
		}
		fmt.Println("  no appetite is set; `quilzo metric appetite set NAME --allow 'METRIC>=N'` sets one, and two people approve it")
		return nil
	}
	words, _ := p.Words(a.Words)
	if w.JSON(map[string]any{"appetite": a, "words": words, "allows": rows}) {
		return nil
	}
	fmt.Printf("  %s%s%s, set %s\n", bold, printable(a.Name), reset, a.Decided.At().Format("2 Jan 2006"))
	if words != "" {
		fmt.Printf("  %s\n", printable(words))
	}
	for _, r := range rows {
		where := "within it"
		if r.Breach != "" {
			where = bold + "outside it: " + reset + printable(r.Breach)
		}
		fmt.Printf("  %-16s %s; %s\n", printable(r.Metric), programme.TargetWords(r.Allows), where)
	}
	sayApproval(p, a.Approval)
	return nil
}

// metricsJob counts the approved metrics that are due, on the admin
// server's timer, as the scheduler.
func metricsJob(root string) upkeep.Job {
	return upkeep.Job{Name: "metrics", Do: func(now time.Time) (int, error) {
		s, err := open(root)
		if err != nil {
			return 0, err
		}
		r := register.Open(s)
		r.Audit = func(rec audit.Record) error { return recordE(root, rec) }
		r.Ready = func() error { return auditReady(root) }
		p := &programme.Programme{Reg: r, Now: func() time.Time { return now }}
		return p.MeasureDue(programme.Scheduler())
	}}
}

func metricOps(srv *mcp.Server, root string, caller *Caller) {
	may := programmeMay(root, caller)
	srv.Register(mcp.Operation{
		Name: "metric_list", NeedsRole: "reader", Area: register.Area,
		Summary: "the security programme's metrics: each as n of N at its newest count, whether its target is met, and whether it is outside the appetite",
		Detail: "Every value was counted by an approved query and stored; none is worked out here. state says when a value is too " +
			"old or rests on facts too weak to say anything. Quote n and N as they are, with the day.",
		Keywords: []string{"programme", "metric", "number", "target", "trend", "appetite", "tolerance", "percentage", "kpi"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		list, v, err := p.Metrics()
		if err != nil {
			return nil, err
		}
		a, set, rows, err := appetiteRows(p)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"metrics": list, "head": v.Commit()}
		if set {
			out["appetite"] = map[string]any{"name": a.Name, "decided": a.Decided, "allows": rows}
		}
		return out, nil
	})
	srv.Register(mcp.Operation{
		Name: "metric_show", NeedsRole: "reader", Area: register.Area,
		Summary:  "one metric with every value stored, the oldest first",
		Args:     map[string]string{"name": "the metric's machine name, as metric_list names it"},
		Required: []string{"name"},
		Keywords: []string{"programme", "metric", "trend", "history"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		name, _ := a["name"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, &mcp.ArgumentError{Reason: "metric_show needs arguments.name, as metric_list names it"}
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		l, _, err := p.MetricNamed(name)
		if err != nil {
			return nil, opError(err)
		}
		return l, nil
	})
	srv.Register(mcp.Operation{
		Name: "metric_draft", NeedsRole: "author", Area: register.Area, Writes: true,
		Summary: "propose a metric: a typed query over a population and a target, which waits for a person",
		Detail: "The arguments are the draft's schema (quilzo metric schema) and nothing else: a field it does not have is " +
			"refused. The draft waits on the register's proposals ref; nothing counts it until a person who did not " +
			"draft it approves it.",
		Args: map[string]string{"name": "the metric's machine name", "title": "what it counts, in a line",
			"population": "the population's machine name", "query": "the typed query: of, member and terms",
			"target":    "direction, at-least or at-most, and in_hundred, from 0 to 100",
			"min_grade": "optional, the weakest grade of facts a value may rest on",
			"every":     "optional, seconds between counts, at least 3600"},
		Types:    map[string]string{"every": "number", "query": "object", "target": "object"},
		Keywords: []string{"programme", "metric", "draft", "query", "propose"},
		Required: []string{"name", "title", "population", "query", "target"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, register.Area); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		b, err := json.Marshal(a)
		if err != nil {
			return nil, &mcp.ArgumentError{Reason: err.Error()}
		}
		d, err := programme.ParseMetric(b)
		if err != nil {
			return nil, &mcp.ArgumentError{Reason: err.Error()}
		}
		p, by, err := programmeWriter(root, caller)
		if err != nil {
			return nil, err
		}
		got, err := p.ProposeMetric(by, d, "")
		return got, opError(err)
	})
}
