// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func base() Manifest {
	return Manifest{Name: "buyer", Kind: KindTask, Purpose: "buy",
		Capabilities: []string{"read_page", "browser_open"}, Autonomy: AutonomyPropose,
		Budget: Budget{Steps: 10, Tools: 2, Duration: Duration(time.Minute)}}
}

// Every widening is named, in words a reader reads, and nothing that
// narrows or stays is.
func TestEveryWideningIsNamed(t *testing.T) {
	old := base()
	old.Browser = &Browser{Read: []string{"docs.example.com"}}
	old.Shell = &Shell{Programs: []string{"ls"}, Hosts: nil, Ask: []string{"network", "write"}}

	nw := base()
	nw.Capabilities = []string{"read_page", "browser_open", "write_page"}
	nw.Autonomy = AutonomyPublish
	nw.Browser = &Browser{Read: []string{"docs.example.com", "shop.example.com"},
		Write: []string{"payments.example.com"}, Pictures: true}
	nw.Shell = &Shell{Programs: []string{"ls", "git"}, Hosts: []string{"github.com"}, Ask: []string{"network"}}
	nw.Delegates = []string{"researcher"}
	nw.Budget = Budget{Steps: 40, Tools: 9, Duration: Duration(time.Hour)}

	d := DeltaOf(old, nw)
	if !d.Widens {
		t.Fatal("a widening on every axis was not one")
	}
	got := d.Lines()
	for _, want := range []string{
		"may now write_page",
		"may now read shop.example.com",
		"may now act on payments.example.com",
		"may now be shown pictures",
		"may now run git",
		"may now reach github.com",
		"stopped asking a person before a command that writes",
		"may now hand work to researcher",
		"autonomy raised from propose to publish",
		"step budget raised from 10 to 40",
		"time budget raised",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the diff does not say %q:\n%s", want, got)
		}
	}
}

// Narrowing and standing still are not widenings, and no line is invented
// for them.
func TestNarrowingIsNotAWidening(t *testing.T) {
	old := base()
	old.Browser = &Browser{Read: []string{"docs.example.com", "shop.example.com"}}
	nw := base()
	nw.Browser = &Browser{Read: []string{"docs.example.com"}}
	nw.Budget = Budget{Steps: 5, Tools: 1, Duration: Duration(30 * time.Second)}
	if d := DeltaOf(old, nw); d.Widens || len(d.Added) != 0 {
		t.Fatalf("narrowing widened: %+v", d)
	}
	if d := DeltaOf(old, old); d.Widens {
		t.Fatal("an unchanged declaration widened")
	}
}

// What a declaration holds beyond capabilities and hosts widens too: a
// capability that stops asking, approval switched off, a cap dropped, a
// tool, a sign-in, pictures of a desktop, a wider read, memory switched
// on, a different program, a different workspace, another kind.
func TestTheQuietWideningsAreNamed(t *testing.T) {
	old := base()
	old.AskFirst = []string{"browser_open"}
	old.HumanApproval = true
	old.Budget.Tokens, old.Budget.Money = 1000, "0.50"
	old.Tools = []Tool{{Name: "crm", Host: "crm.example.com", Purpose: "look up"}}
	old.Browser = &Browser{Read: []string{"docs.example.com"}}
	old.Cell = &Cell{}
	old.Retrieval = Retrieval{Types: []string{"page"}, Path: "help"}
	old.Program = &Program{Command: []string{"/opt/agent/run"}}
	old.Shell = &Shell{Workspace: "reports"}

	nw := base()
	nw.Capabilities = append(nw.Capabilities, CellCapabilities[:]...)
	nw.Budget.Money = ""
	nw.Budget.Tokens = 5000
	nw.Tools = []Tool{{Name: "crm", Host: "crm.example.com", Purpose: "look up", Writes: true},
		{Name: "pay", Host: "pay.example.com", Purpose: "pay"}}
	nw.Browser = &Browser{Read: []string{"docs.example.com"},
		Credentials: []BrowserCredential{{Secret: "shop-login", Host: "docs.example.com"}}}
	nw.Cell = &Cell{Pictures: true}
	nw.Retrieval = Retrieval{Ref: "draft", Path: "", KeepInstructions: true}
	nw.Memory = Memory{Semantic: true, Retain: Duration(24 * time.Hour)}
	nw.Program = &Program{Command: []string{"/opt/agent/run", "--unsafe"}, Env: map[string]string{"TOKEN": "x"}}
	nw.Shell = &Shell{Workspace: "/"}
	nw.Kind = KindSupervisor

	got := DeltaOf(old, nw).Lines()
	for _, want := range []string{
		"stopped asking a person before browser_open",
		"no longer waits for a person's approval",
		"token budget raised from 1000 to 5000",
		"money budget raised from 0.50 to no cap",
		"may now call pay at pay.example.com",
		"crm may now change things at crm.example.com",
		"may now sign in with shop-login on docs.example.com",
		"pictures of the desktop",
		"now reads ref draft rather than the live site",
		"may now read all content types",
		"may now read everything rather than only help",
		"sentences addressed to an AI",
		"now remembers what it concluded",
		"now runs /opt/agent/run --unsafe",
		"environment now sets TOKEN",
		`its workspace is now "/" rather than "reports"`,
		"is now of kind supervisor rather than task",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("not named: %q\nin: %s", want, got)
		}
	}
	if strings.Contains(got, "=x") {
		t.Error("an environment value was written into the list")
	}
	// The same declaration, narrowed back, adds nothing to read.
	if d := DeltaOf(nw, old); strings.Contains(d.Lines(), "stopped asking") || strings.Contains(d.Lines(), "may now call") {
		t.Errorf("narrowing was listed as widening: %s", d.Lines())
	}
}

// Every part of a declaration is said when a change to it lets the agent do
// more, or is here with why a change to it never does: the web an agent may
// read was a part nobody had asked about, and opening all of it to one was
// recorded as an amendment that widened nothing.
func TestEveryPartOfADeclarationIsAskedAbout(t *testing.T) {
	never := map[string]string{
		"name": "another name is another agent", "purpose": "said to people, and part of what its approval covers (Reach)",
		"instructions": "how, and never what is possible", "skills": "how, and never what is possible", "model": "which model, and never what it may do", "dialect": "widens nothing",
		"steps.instructions": "how", "steps.model": "which model", "steps.fields": "what a reader is asked for", "steps.decider": "which decider is asked",
		"tools.purpose": "said to people", "triggers.goal": "what a run is asked to do", "triggers.zone": "when", "triggers.day": "when", "rules": "TestARuleLoosenedIsAWidening",
	}
	hour := Duration(time.Hour)
	full := func() Manifest {
		m := base()
		m.Browser, m.Shell, m.Web, m.Cell = &Browser{}, &Shell{}, &Web{}, &Cell{}
		m.Program = &Program{Command: []string{"/opt/run"}, Digest: "sha256:a"}
		m.Tools = []Tool{{Name: "crm", Host: "crm.example.com"}}
		m.Triggers = []Trigger{{On: "schedule", Every: hour}}
		m.Memory = Memory{Episodic: true, Retain: hour}
		m.Budget.Tokens, m.Budget.Money = 10, "0.10"
		return m
	}
	says := map[string]struct {
		change func(*Manifest)
		want   string
	}{
		"kind":                        {func(m *Manifest) { m.Kind = KindSupervisor }, "is now of kind supervisor"},
		"capabilities":                {func(m *Manifest) { m.Capabilities = append(m.Capabilities, "write_page") }, "may now write_page"},
		"autonomy":                    {func(m *Manifest) { m.Autonomy = AutonomyDraft }, "autonomy raised"},
		"retrieval.ref":               {func(m *Manifest) { m.Retrieval.Ref = "draft" }, "now reads ref draft"},
		"retrieval.types":             {func(m *Manifest) { m.Retrieval.Types = nil }, "all content types"},
		"retrieval.locales":           {func(m *Manifest) { m.Retrieval.Locales = nil }, "all languages"},
		"retrieval.path":              {func(m *Manifest) { m.Retrieval.Path = "" }, "may now read everything"},
		"retrieval.keep_instructions": {func(m *Manifest) { m.Retrieval.KeepInstructions = true }, "addressed to an AI"},
		"memory.episodic":             {func(m *Manifest) { m.Memory.Episodic = true }, "now remembers what happened"},
		"memory.semantic":             {func(m *Manifest) { m.Memory.Semantic = true }, "now remembers what it concluded"},
		"memory.procedural":           {func(m *Manifest) { m.Memory.Procedural = true }, "now remembers procedures"},
		"memory.retain":               {func(m *Manifest) { m.Memory.Retain = 2 * hour }, "keeps what it remembers for"},
		"tools.name":                  {func(m *Manifest) { m.Tools = append(m.Tools, Tool{Name: "pay", Host: "pay.example.com"}) }, "may now call pay"},
		"tools.host":                  {func(m *Manifest) { m.Tools = []Tool{{Name: "crm", Host: "b.example.com"}} }, "crm now reaches b.example.com"},
		"tools.writes":                {func(m *Manifest) { m.Tools = []Tool{{Name: "crm", Host: "crm.example.com", Writes: true}} }, "may now change things"},
		"tools.secret":                {func(m *Manifest) { m.Tools = []Tool{{Name: "crm", Host: "crm.example.com", Secret: "k"}} }, "may now use the secret k"},
		"budget.steps":                {func(m *Manifest) { m.Budget.Steps++ }, "step budget raised"},
		"budget.tool_calls":           {func(m *Manifest) { m.Budget.Tools++ }, "tool budget raised"},
		"budget.duration":             {func(m *Manifest) { m.Budget.Duration = hour }, "time budget raised"},
		"budget.tokens":               {func(m *Manifest) { m.Budget.Tokens = 0 }, "token budget raised"},
		"budget.money":                {func(m *Manifest) { m.Budget.Money = "" }, "money budget raised"},
		"delegates":                   {func(m *Manifest) { m.Delegates = []string{"helper"} }, "may now hand work to helper"},
		"human_approval":              {func(m *Manifest) { m.HumanApproval = false }, "no longer waits for a person's approval"},
		"ask_first":                   {func(m *Manifest) { m.AskFirst = nil }, "stopped asking a person before browser_open"},
		"earn_after":                  {func(m *Manifest) { m.EarnAfter = MinEarnAfter }, "may stop asking"},
		"program.command":             {func(m *Manifest) { m.Program.Command = []string{"/opt/other"} }, "now runs /opt/other"},
		"program.backend":             {func(m *Manifest) { m.Program.Backend = "openshell" }, "in a box of openshell rather than native"},
		"program.read":                {func(m *Manifest) { m.Program.Read = []string{"/data"} }, "may now read /data"},
		"program.env":                 {func(m *Manifest) { m.Program.Env = map[string]string{"A": "b"} }, "environment now sets A"},
		"program.image":               {func(m *Manifest) { m.Program.Image = "other" }, "now runs in other"},
		"program.memory_mb":           {func(m *Manifest) { m.Program.MemoryMB = 4096 }, "more memory or CPU"},
		"program.cpu_seconds":         {func(m *Manifest) { m.Program.CPUSeconds = 601 }, "more memory or CPU"},
		"program.digest":              {func(m *Manifest) { m.Program.Digest = "sha256:b" }, "not the one reviewed"},
		"browser.read":                {func(m *Manifest) { m.Browser.Read = []string{"a.example"} }, "may now read a.example"},
		"browser.write":               {func(m *Manifest) { m.Browser.Write = []string{"a.example"} }, "may now act on a.example"},
		"browser.credentials":         {func(m *Manifest) { m.Browser.Credentials = []BrowserCredential{{Secret: "s", Host: "a.example"}} }, "may now sign in with s"},
		"browser.pictures":            {func(m *Manifest) { m.Browser.Pictures = true }, "pictures of the page"},
		"shell.programs":              {func(m *Manifest) { m.Shell.Programs = []string{"git"} }, "may now run git"},
		"shell.hosts":                 {func(m *Manifest) { m.Shell.Hosts = []string{"a.example"} }, "commands may now reach a.example"},
		"shell.ask":                   {func(m *Manifest) { m.Shell.Ask = nil }, "stopped asking a person before a command that networks"},
		"shell.workspace":             {func(m *Manifest) { m.Shell.Workspace = "/w" }, "its workspace is now"},
		"shell.timeout":               {func(m *Manifest) { m.Shell.Timeout = Duration(3 * time.Minute) }, "run longer"},
		"shell.memory_mb":             {func(m *Manifest) { m.Shell.MemoryMB = 2049 }, "run longer"},
		"shell.quota_mb":              {func(m *Manifest) { m.Shell.QuotaMB = 2049 }, "run longer"},
		"web.fetch":                   {func(m *Manifest) { m.Web.Fetch = []string{"a.example"} }, "may now read addresses at a.example"},
		"web.any":                     {func(m *Manifest) { m.Web.Any = true }, "may now read any public address"},
		"cell.pictures":               {func(m *Manifest) { m.Cell.Pictures = true }, "pictures of the desktop"},
		"triggers.on":                 {func(m *Manifest) { m.Triggers[0] = Trigger{On: "page.published"} }, "starts on its own"},
		"triggers.where":              {func(m *Manifest) { m.Triggers[0] = Trigger{On: "page.published", Where: "/a"} }, "starts on its own"},
		"triggers.every":              {func(m *Manifest) { m.Triggers[0].Every = hour / 2 }, "starts on its own"},
		"triggers.at":                 {func(m *Manifest) { m.Triggers[0].Every, m.Triggers[0].At = 24*hour, "07:30" }, "starts on its own"},
		"triggers.per_day":            {func(m *Manifest) { m.Triggers[0].PerDay = 500 }, "starts up to 500 runs a day"},
		"steps.name":                  {func(m *Manifest) { m.Steps = nil }, "no longer has the checker step second"},
		"steps.role":                  {func(m *Manifest) { m.Steps = append(m.Steps, PipelineStep{Name: "w", Role: RoleWriter}) }, "has a writer step"},
	}
	// Where the wider value is the empty one, or another than none, the
	// declaration it is widened from has the narrower.
	before := map[string]func(*Manifest){
		"retrieval.types": func(m *Manifest) { m.Retrieval.Types = []string{"page"} }, "retrieval.locales": func(m *Manifest) { m.Retrieval.Locales = []string{"en"} },
		"retrieval.path": func(m *Manifest) { m.Retrieval.Path = "help" }, "memory.episodic": func(m *Manifest) { m.Memory.Episodic = false },
		"human_approval": func(m *Manifest) { m.HumanApproval = true }, "ask_first": func(m *Manifest) { m.AskFirst = []string{"browser_open"} },
		"shell.ask": func(m *Manifest) { m.Shell.Ask = []string{"network"} }, "steps.role": func(m *Manifest) { m.Kind = KindPipeline }, "steps.name": func(m *Manifest) { m.Steps = []PipelineStep{{Name: "second", Role: RoleChecker}} },
	}
	var walk func(rt reflect.Type, at string)
	walk = func(rt reflect.Type, at string) {
		for i := range rt.NumField() {
			f := rt.Field(i)
			tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if tag == "-" {
				continue
			}
			path, ft := strings.TrimPrefix(at+"."+tag, "."), f.Type
			if ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft.PkgPath() == rt.PkgPath() && path != "browser.credentials" {
				walk(ft, path)
				continue
			}
			c, ok := says[path]
			if ok == (never[path] != "") {
				t.Errorf("%s: say here what a change to it lets the agent do, or why it never does", path)
				continue
			}
			if !ok {
				continue
			}
			old, wider := full(), full()
			if b := before[path]; b != nil {
				b(&old)
				b(&wider)
			}
			c.change(&wider)
			d := DeltaOf(old, wider)
			if !d.Widens || !strings.Contains(d.Lines(), c.want) {
				t.Errorf("%s: %q does not say %q", path, d.Lines(), c.want)
			}
			if d := DeltaOf(old, old); d.Widens {
				t.Errorf("%s: standing still is said to widen: %s", path, d.Lines())
			}
		}
	}
	walk(reflect.TypeOf(Manifest{}), "")
}

// A limit left out is its default, so leaving out one that was lower raises
// it, and writing the default down raises nothing.
func TestALimitLeftOutIsItsDefault(t *testing.T) {
	low, none, same := base(), base(), base()
	low.Shell, none.Shell, same.Shell = &Shell{Timeout: Duration(time.Minute)}, &Shell{}, &Shell{Timeout: Duration(2 * time.Minute), MemoryMB: 2048, QuotaMB: 2048}
	low.Program, none.Program, same.Program = &Program{MemoryMB: 64}, &Program{}, &Program{MemoryMB: 2048, CPUSeconds: 600, Backend: "native"}
	if got := DeltaOf(low, none).Lines(); !strings.Contains(got, "its commands may run longer") || !strings.Contains(got, "more memory or CPU time") {
		t.Errorf("lower limits left out: %q", got)
	}
	for _, d := range []Delta{DeltaOf(none, same), DeltaOf(same, none), DeltaOf(none, low)} {
		if d.Widens {
			t.Errorf("nothing was raised: %s", d.Lines())
		}
	}
	// A host is not gained by one that could read them all.
	all, one := base(), base()
	all.Web, one.Web = &Web{Any: true}, &Web{Fetch: []string{"a.example"}}
	if d := DeltaOf(all, one); d.Widens {
		t.Errorf("one host of all of them: %s", d.Lines())
	}
}
