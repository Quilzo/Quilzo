// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// broad holds one of everything a declaration gives.
func broad(t *testing.T) Manifest {
	return provable(t, func(m *Manifest) {
		m.Kind = KindSupervisor
		m.Capabilities = []string{"read_page", "write_page", "recall", "browser_open", "browser_read", "browser_type", "browser_look",
			"browser_sign_in", "shell_run", "code_run", "web_fetch", "desktop_look", "desktop_press"}
		m.Memory = Memory{Semantic: true, Retain: Duration(time.Hour)}
		m.Browser = &Browser{Read: []string{"docs.example.com"}, Write: []string{"pay.example.com", "docs.example.com"}, Pictures: true,
			Credentials: []BrowserCredential{{Secret: "till", Host: "pay.example.com"}}}
		m.Dialect = "anthropic-browser"
		m.Shell = &Shell{Programs: []string{"git", "python3"}, Hosts: []string{"code.example.com"}}
		m.Web = &Web{Fetch: []string{"news.example.com", "old.example.com"}}
		m.Cell = &Cell{Pictures: true}
		m.Delegates = []string{"helper", "writer"}
		m.AskFirst = []string{"write_page", "refund"}
		m.Rules = ruleSet(t, cappedAndChecked)
	})
}

var broadly = func() map[string]bool {
	out := map[string]bool{"publish": true}
	for _, list := range [][]string{{"read_page", "write_page", "recall", "remember", "web_fetch", "web_search", "form_answers"}, BrowserCapabilities, ShellCapabilities, CellCapabilities[:]} {
		for _, c := range list {
			out[c] = true
		}
	}
	return out
}()

func validBroad(m Manifest) error { return m.Validate(broadly) }

// Everything a declaration gives is a piece that can be taken out, and
// taking one out takes with it what was only about it, never lets the agent
// do more, and leaves the declaration it was taken from alone.
func TestAPieceIsTakenOut(t *testing.T) {
	m := broad(t)
	var keys []string
	for _, p := range m.Pieces() {
		keys = append(keys, p.Key())
	}
	want := "capability:read_page capability:write_page capability:browser_open capability:browser_read capability:browser_type capability:browser_look " +
		"capability:browser_sign_in capability:shell_run capability:code_run capability:web_fetch capability:desktop_look capability:desktop_press " +
		"tool:look_up tool:refund delegate:helper delegate:writer browser-host:docs.example.com browser-host:pay.example.com program:git program:python3 " +
		"command-host:code.example.com web-host:news.example.com web-host:old.example.com"
	if got := strings.Join(keys, " "); got != want {
		t.Fatalf("the pieces are\n%s\nwant\n%s", got, want)
	}
	whole := DeltaOf(Manifest{}, m).Lines()
	for _, p := range m.Pieces() {
		n := m.Without(p)
		if slices.Contains(n.Pieces(), p) {
			t.Errorf("%s is still there", p.Key())
		}
		if d := DeltaOf(m, n); d.Widens {
			t.Errorf("without %s it may do more: %s", p.Key(), d.Lines())
		}
		if lets := m.Lets(p); len(lets) == 0 {
			t.Errorf("nothing says what %s lets it do", p.Key())
		}
	}
	if got := DeltaOf(Manifest{}, m).Lines(); got != whole {
		t.Errorf("the declaration it was taken from changed:\n%s\n%s", whole, got)
	}

	n := m.Without(Piece{PieceTool, "refund"})
	if len(n.Rules) != 0 || slices.Contains(n.AskFirst, "refund") || !slices.Contains(n.AskFirst, "write_page") {
		t.Errorf("the rules on refund and what is asked first of it stayed: %v %v", n.Rules, n.AskFirst)
	}
	if n := m.Without(Piece{PieceTool, "look_up"}); len(n.Rules) != 3 {
		t.Errorf("rules on another tool went: %v", n.Rules)
	}
	if n := m.Without(Piece{PieceBrowserHost, "pay.example.com"}); len(n.Browser.Credentials) != 0 || !slices.Equal(n.Browser.Write, []string{"docs.example.com"}) {
		t.Errorf("the browser is %+v", n.Browser)
	}
	if n := m.Without(Piece{PieceCapability, "browser_look"}); n.Browser.Pictures || n.Dialect == "" {
		t.Errorf("pictures nothing takes: %+v", n.Browser)
	}
	if n := m.Without(Piece{PieceCapability, "browser_sign_in"}); len(n.Browser.Credentials) != 0 || !n.Browser.Pictures {
		t.Errorf("a sign-in nothing uses: %+v", n.Browser)
	}
	if n := m.Without(Piece{PieceCapability, "desktop_look"}); n.Cell == nil || n.Cell.Pictures {
		t.Errorf("the cell is %+v", n.Cell)
	}
	// A name that is both a capability and a tool goes as the one it is
	// asked as, and what holds of the other stays; and a declaration that
	// names no cell is no reason to stop.
	both := m
	both.Capabilities = append(slices.Clone(m.Capabilities), "refund")
	if n := both.Without(Piece{PieceCapability, "refund"}); len(n.Rules) != 3 || !slices.Contains(n.AskFirst, "refund") {
		t.Errorf("the tool's own rules went with the capability of its name: %v %v", n.Rules, n.AskFirst)
	}
	bare := m
	bare.Cell = nil
	if n := bare.Without(Piece{PieceCapability, "desktop_look"}); n.Cell != nil || n.Holds("desktop_look") {
		t.Errorf("a cell out of nowhere: %+v", n.Cell)
	}
	for _, c := range m.Capabilities {
		if IsBrowser(c) || IsShell(c) || IsDesktop(c) || c == "web_fetch" {
			n = n.Without(Piece{PieceCapability, c})
		}
	}
	if n.Browser != nil || n.Dialect != "" || n.Shell != nil || n.Web != nil || n.Cell != nil {
		t.Errorf("what no capability uses stayed: %+v", n)
	}
	if err := validBroad(n); err != nil {
		t.Error(err)
	}
}

func usedBy(runs int, did ...Piece) Use {
	u := Use{Runs: map[string]UseRun{}, Did: map[Piece]bool{}}
	for i := range runs {
		u.Runs[fmt.Sprint("r", i)] = UseRun{Began: time.Date(2026, 12, 1+i, 9, 0, 0, 0, time.UTC)}
	}
	for _, p := range did {
		u.Did[p] = true
	}
	return u
}

func keysOf(is []Idle) string {
	var out []string
	for _, i := range is {
		out = append(out, i.Key())
	}
	return strings.Join(out, " ")
}

// What no run used goes, and what is used stays, with all it needs.
func TestADeclarationIsNarrowedToWhatWasUsed(t *testing.T) {
	m := broad(t)
	cap := func(c string) Piece { return Piece{PieceCapability, c} }
	use := usedBy(12, cap("read_page"), cap("browser_open"), cap("browser_read"), Piece{PieceBrowserHost, "docs.example.com"},
		Piece{PieceTool, "refund"}, Piece{PieceDelegate, "helper"}, cap("web_fetch"), Piece{PieceWebHost, "news.example.com"})
	n := NarrowTo(m, use, nil, validBroad)
	if got, want := keysOf(n.Out), "capability:write_page capability:browser_type capability:browser_look capability:browser_sign_in capability:shell_run "+
		"capability:code_run capability:desktop_look capability:desktop_press delegate:writer browser-host:pay.example.com program:git program:python3 "+
		"command-host:code.example.com web-host:old.example.com"; got != want {
		t.Errorf("out went\n%s\nwant\n%s", got, want)
	}
	for _, i := range n.Out {
		if i.Kept != "" {
			t.Errorf("%s went, and is said to stay: %s", i.Key(), i.Kept)
		}
	}
	// Something that was used does not go along with something that was not.
	odd := NarrowTo(m, usedBy(12, Piece{PieceWebHost, "news.example.com"}), nil, validBroad)
	if !slices.Contains(odd.Proposed.Pieces(), Piece{PieceWebHost, "news.example.com"}) || !odd.Proposed.Holds("web_fetch") {
		t.Errorf("a host that was used went with the capability that reads it: %s", keysOf(odd.Out))
	}
	// Every refund is for whoever look_up was asked about, so look_up is
	// needed though the log has no call of it.
	if len(n.Kept) != 1 || n.Kept[0].Key() != "tool:look_up" || !strings.Contains(n.Kept[0].Kept, "what is left needs it") {
		t.Errorf("kept %+v", n.Kept)
	}
	p := n.Proposed
	if err := validBroad(p); err != nil {
		t.Error(err)
	}
	if !slices.Equal(p.Capabilities, []string{"read_page", "recall", "browser_open", "browser_read", "web_fetch"}) || p.Shell != nil || p.Cell != nil ||
		!slices.Equal(p.Browser.Read, []string{"docs.example.com"}) || !slices.Equal(p.Browser.Write, []string{"docs.example.com"}) || len(p.Rules) != 3 {
		t.Errorf("what is proposed is %+v", p)
	}
	if DeltaOf(m, p).Widens {
		t.Error("it widens")
	}

	// Used in everything, nothing goes.
	all := usedBy(50, m.Pieces()...)
	if n := NarrowTo(m, all, nil, validBroad); len(n.Out)+len(n.Kept) != 0 || len(DeltaOf(n.Proposed, m).Added) != 0 {
		t.Errorf("all of it is used and out went %s", keysOf(n.Out))
	}
	// Used in nothing, what stays is what it cannot be a declaration
	// without, and the tool goes that only the other tool needed.
	n = NarrowTo(m, usedBy(50), nil, validBroad)
	if len(n.Kept) != 0 || len(n.Proposed.Pieces()) != 0 {
		t.Errorf("nothing is used and kept is %s: %+v", keysOf(n.Kept), n.Kept)
	}
	for _, i := range n.Out {
		if i.Kept != "" {
			t.Errorf("%s went once what needed it had, and is said to stay: %s", i.Key(), i.Kept)
		}
	}
}

// Little evidence is none, and what is newer than the runs has had none.
func TestNothingIsCalledUnusedOnLittleEvidence(t *testing.T) {
	m := provable(t, func(m *Manifest) {
		m.Capabilities = append(m.Capabilities, "web_fetch")
		m.Web = &Web{Fetch: []string{"news.example.com", "news.example.com.au"}}
	})
	valid := func(m Manifest) error { return m.Validate(broadly) }
	kept := func(n Narrower, key string) string {
		for _, i := range n.Kept {
			if i.Key() == key {
				return i.Kept
			}
		}
		return ""
	}
	if n := NarrowTo(m, usedBy(UseRuns-1), nil, valid); len(n.Out) != 0 || kept(n, "tool:refund") != "only 9 runs had it, and it takes 10 to say" {
		t.Errorf("%d runs took out %s", UseRuns-1, keysOf(n.Out))
	}
	if n := NarrowTo(m, usedBy(UseRuns), nil, valid); len(n.Kept) != 0 || n.Runs != UseRuns {
		t.Errorf("%d runs keep %+v", UseRuns, n.Kept)
	}

	use := usedBy(20)
	use.Grants = []Grant{{At: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), Added: "may now call refund at pay.example.com; refund may now change things at pay.example.com"},
		{At: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), Added: "step budget raised from 1 to 20; may now read addresses at news.example.com.au"}}
	n := NarrowTo(m, use, nil, valid)
	if keysOf(n.Kept) != "capability:web_fetch web-host:news.example.com.au" || n.Kept[0].Runs != 20 || n.Kept[0].Kept != needed+"web-host:news.example.com.au stays" ||
		n.Kept[1].Runs != 7 || n.Kept[1].Since.Day() != 14 {
		t.Errorf("what was given on the 14th: %+v", n.Kept)
	}
	for _, i := range n.Out {
		switch i.Key() {
		case "tool:refund":
			if i.Runs != 16 || !strings.Contains(i.Words(), "16 runs had it since it was given on 5 Dec 2026") || !strings.Contains(i.Words(), "may now call refund at pay.example.com") {
				t.Errorf("refund, given on the 5th: %s", i.Words())
			}
		case "web-host:news.example.com":
			if i.Runs != 20 || !i.Since.IsZero() || !strings.HasSuffix(i.Words(), "; 20 runs had it") {
				t.Errorf("a host whose name begins another's: %s", i.Words())
			}
		}
	}
	// A list the log cut short may have held any of it, and so may a
	// declaration made anew.
	use.Grants = []Grant{{At: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), All: true}}
	if n := NarrowTo(m, use, nil, valid); len(n.Out) != 0 {
		t.Errorf("7 runs since all of it was given took out %s", keysOf(n.Out))
	}

	use = usedBy(20)
	if n := NarrowTo(m, use, nil, valid); keysOf(n.Out) != "capability:read_page capability:web_fetch tool:look_up tool:refund web-host:news.example.com web-host:news.example.com.au" {
		t.Errorf("a capability takes its hosts along: out %s, kept %+v", keysOf(n.Out), n.Kept)
	} // What runs were not given they could not use: a tool withheld from all
	// of them, and one from all but one.
	use = usedBy(20)
	for id, r := range use.Runs {
		if r.Without = []Piece{{PieceTool, "refund"}}; id != "r3" {
			r.Without = append(r.Without, Piece{PieceTool, "look_up"})
		}
		use.Runs[id] = r
	}
	if n := NarrowTo(m, use, nil, valid); kept(n, "tool:refund") != "no run that finished had it" || kept(n, "tool:look_up") != "only one run had it, and it takes 10 to say" ||
		n.Runs != 20 || !strings.Contains(keysOf(n.Out), "web-host:news.example.com") {
		t.Errorf("what was held back from the runs: out %s, kept %+v", keysOf(n.Out), n.Kept)
	}
	if n := NarrowTo(m, usedBy(20), nil, func(m Manifest) error { return m.Validate(map[string]bool{"read_page": true}) }); len(n.Out) != 0 ||
		!strings.Contains(kept(n, "tool:refund"), "refused as it stands: ") {
		t.Errorf("one refused as it stands: out %s, kept %+v", keysOf(n.Out), n.Kept)
	}
	if n := NarrowTo(m, usedBy(20), []string{"refund", "web-host:news.example.com"}, valid); kept(n, "tool:refund") != "asked to be kept" ||
		kept(n, "web-host:news.example.com") != "asked to be kept" || !strings.Contains(kept(n, "capability:web_fetch"), needed) {
		t.Errorf("asked to keep two: out %s, kept %+v", keysOf(n.Out), n.Kept)
	}
}

// What a run was not given is in its record, and is read again against the
// declaration as it is now.
func TestWhatARunWasNotGivenIsInItsRecord(t *testing.T) {
	m := broad(t)
	if got := HeldBack(m, m); got != "nothing" {
		t.Errorf("given all of it, %q was held back", got)
	}
	less := m.Without(Piece{PieceTool, "refund"}).Without(Piece{PieceCapability, "web_fetch"})
	held := HeldBack(m, less)
	if held != "capability:web_fetch tool:refund web-host:news.example.com web-host:old.example.com" {
		t.Errorf("held back: %q", held)
	}
	for said, want := range map[string]int{held: 4, "nothing": 0, "tool:gone tool:refund": 1} {
		if got, ok := m.WithoutHeld(said); !ok || len(got) != want {
			t.Errorf("%q is read as %v, %v", said, got, ok)
		}
	}
	for i := range 200 {
		m.Tools = append(m.Tools, Tool{Name: fmt.Sprint("tool_", i)})
	}
	for _, said := range []string{"", HeldBack(m, less)} {
		if _, ok := m.WithoutHeld(said); ok {
			t.Errorf("a record that says %q says what was held back", said)
		}
	}
}

// The largest value a limited field was sent, exactly, and a limit lowered
// to it only where enough calls say.
func TestTheLargestValueSent(t *testing.T) {
	m := provable(t, func(m *Manifest) {
		m.Rules = ruleSet(t, `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"},
			{"name":"kind","on":"refund","limit":{"field":"kind","in":["part","whole"]},"else":"refuse"},
			{"name":"rows","on":"look_up","limit":{"field":"rows","max":50},"else":"refuse"}]`)
	})
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	sent := func(amounts ...any) []Record {
		r := Record{ID: "20261201-000000-aaaaaaaa", Agent: "clerk", Started: at}
		for i, a := range amounts {
			r.Trace.Steps = append(r.Trace.Steps, Step{N: i + 1, Allowed: true, At: at, Action: Action{Tool: "refund", Input: map[string]any{"amount": a}}})
		}
		return []Record{r}
	}
	runs := sent(12.5, "180.10", 3.0, 180.09, 1.0, 2.0, 4.0, 5.0, 6.0, "much")
	runs[0].Trace.Steps = append(runs[0].Trace.Steps, Step{N: 11, Action: Action{Tool: "refund", Input: map[string]any{"amount": 9000.0}}, At: at, Why: "a person said no"})
	got := LargestSent(m, runs)
	if len(got) != 1 || got[0].Rule != "cap" || got[0].Field != "amount" || got[0].Value.String() != "180.1" || got[0].Calls != 9 || got[0].Past != 0 || got[0].Limit.String() != "500" {
		t.Fatalf("largest: %+v", got)
	}
	limit := func(m Manifest) string { return m.Rules[0].Limit.Max.String() }
	if n := LowerLimits(m, got); limit(n) != "500" {
		t.Errorf("nine calls lowered the limit to %s", limit(n))
	}
	runs[0].Trace.Steps = append(runs[0].Trace.Steps, sent(7.0)[0].Trace.Steps...)
	low := LowerLimits(m, LargestSent(m, runs))
	if limit(low) != "180.1" || limit(m) != "500" || len(low.Rules) != 3 {
		t.Errorf("ten calls lowered it to %s, and what it was lowered from says %s", limit(low), limit(m))
	}
	if d := DeltaOf(m, low); d.Widens {
		t.Errorf("a lower limit is said to widen: %s", d.Lines())
	}
	// One a person let past the limit says it is needed, and raises nothing.
	runs[0].Trace.Steps[1].Action.Input["amount"] = 700.0
	past := LargestSent(m, runs)
	if past[0].Past != 1 || past[0].Value.String() != "700" || limit(LowerLimits(m, past)) != "500" {
		t.Errorf("one let past it: %+v", past)
	}
	if w := past[0].Words(); w != "refund amount: at most 700, in 10 calls; cap allows 500, and a person let 1 past" {
		t.Errorf("in words: %s", w)
	}
	if low.Rules[1].Limit.Max != nil || LargestSent(provable(t, func(*Manifest) {}), runs) != nil {
		t.Error("a limit where no rule set one")
	}
	// Only what was below what a rule allows was sent, each time let past by
	// a person: a limit there would let nothing through at all.
	var below []any
	for range UseRuns {
		below = append(below, -20.0)
	}
	if got := LargestSent(m, sent(below...)); len(got) != 1 || limit(LowerLimits(m, got)) != "500" {
		t.Errorf("a limit below nought: %+v", got)
	}
	// Nought itself is a limit, and sending just what is allowed is neither
	// past it nor a reason to change it.
	times := func(v float64) []any {
		var out []any
		for range UseRuns {
			out = append(out, v)
		}
		return out
	}
	if got := LargestSent(m, sent(times(0)...)); len(got) != 1 || !got[0].Lowers() || limit(LowerLimits(m, got)) != "0" {
		t.Errorf("only nought was sent: %+v", got)
	}
	if got := LargestSent(m, sent(times(500)...)); len(got) != 1 || got[0].Past != 0 || got[0].Lowers() || limit(LowerLimits(m, got)) != "500" {
		t.Errorf("just the limit was sent: %+v", got)
	}
	// What was sent under a rule that sets no limit now lowers nothing.
	other := m
	other.Rules = slices.Clone(m.Rules)
	other.Rules[0].Limit = nil
	if n := LowerLimits(other, LargestSent(m, sent(times(5)...))); n.Rules[0].Limit != nil {
		t.Errorf("a limit where the rule sets none: %+v", n.Rules[0])
	}
}
