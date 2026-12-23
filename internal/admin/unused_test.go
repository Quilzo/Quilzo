// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/callrule"
)

// What no run of an agent used is a page, where what is ticked is taken out
// of its declaration: that and nothing else, or nothing and why.
func TestWhatAnAgentDoesNotUseIsTakenOutOnItsPage(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	var checked callrule.Rule
	if err := json.Unmarshal([]byte(`{"name":"checked","on":"refund","after":{"call":"verify","within":"1h"},"else":"refuse"}`), &checked); err != nil {
		t.Fatal(err)
	}
	m := refunding(append(refundRules(t), checked)...)
	m.Autonomy, m.Capabilities = agent.AutonomyDraft, []string{"read_page", "search", "write_page"}
	st.declared["refunds"] = m
	if strings.Contains(get(t, srv, "/agents/edit/refunds", token).Body.String(), "/agents/unused/") {
		t.Error("the agent's page leads to what this build cannot say")
	}
	if get(t, srv, "/agents/unused/refunds", token).Code != http.StatusNotFound {
		t.Error("a build that cannot say has a page")
	}

	use := agent.Use{Runs: map[string]agent.UseRun{}, Did: map[agent.Piece]bool{{Kind: agent.PieceCapability, Name: "read_page"}: true, {Kind: agent.PieceTool, Name: "refund"}: true}}
	for i := range agent.UseRuns {
		use.Runs[fmt.Sprint(i)] = agent.UseRun{Began: time.Date(2026, 12, 3, 9, i, 0, 0, time.UTC)}
	}
	var asked []int
	var failing error
	var runs []agent.Record
	srv.Agents.Unused = func(name string, days int, keep, lower []string) (agent.Narrower, error) {
		asked = append(asked, days)
		if failing != nil {
			return agent.Narrower{}, failing
		}
		m := st.declared[name]
		n := agent.NarrowTo(m, use, keep, func(m agent.Manifest) error {
			return m.Validate(map[string]bool{"read_page": true, "search": true, "write_page": true})
		})
		n.Largest = agent.LargestSent(m, runs)
		n.Proposed = agent.LowerLimits(n.Proposed, slices.DeleteFunc(slices.Clone(n.Largest), func(l agent.Largest) bool { return !slices.Contains(lower, l.Rule) }))
		n.Changed = agent.DeltaOf(n.Proposed, m).Widens
		return n, nil
	}
	if !strings.Contains(get(t, srv, "/agents/edit/refunds", token).Body.String(), `href="/agents/unused/refunds"`) {
		t.Error("the agent's page does not lead there")
	}
	page := func(query string) string {
		t.Helper()
		w := get(t, srv, "/agents/unused/refunds"+query, token)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", query, w.Code)
		}
		whole(t, w.Body.String())
		return w.Body.String()
	}
	body := page("")
	for _, want := range []string{"10 runs finished in the last 30 days", `name="take" value="capability:search" checked`, `name="take" value="capability:write_page" checked`, "may now search"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, no := range []string{`value="tool:refund"`, `value="capability:read_page"`, "fewer than", `name="lower"`} {
		if strings.Contains(body, no) {
			t.Errorf("the page has %q", no)
		}
	}
	// verify is what the refund's rule needs, though no run called it.
	if !strings.Contains(body, "it stays") || strings.Contains(body, `value="tool:verify"`) {
		t.Error("what a rule needs is offered, or not said to stay")
	}
	if page("?days=90"); asked[len(asked)-1] != 90 {
		t.Errorf("asked for 90 days, the page went by %d", asked[len(asked)-1])
	}
	if body := page("?days=45"); !strings.Contains(body, `<option value="45" selected>`) {
		t.Error("a number of days not offered is not shown as the one gone by")
	}
	if page("?days=0"); asked[len(asked)-1] != agent.ReplayDays {
		t.Errorf("no number of days went by %d", asked[len(asked)-1])
	}
	take := func(f url.Values) string {
		t.Helper()
		f.Set("do", "narrow")
		f.Set("name", "refunds")
		code, loc := studioAct(t, srv, token, f)
		if code != http.StatusSeeOther {
			t.Fatalf("%v answered %d", f, code)
		}
		return loc
	}
	for _, c := range []struct {
		f    url.Values
		want string
	}{
		{url.Values{"days": {"90"}}, "/agents/unused/refunds?days=90&e=nothing+was+ticked"},
		{url.Values{"take": {"capability:read_page"}}, "has+been+used"},
		{url.Values{"take": {"tool:verify"}}, "so+nothing+was+taken+out"},
		{url.Values{"take": {"nonsense"}}, "so+nothing+was+taken+out"},
		{url.Values{"take": {"capability:search", "capability:search"}}, "so+nothing+was+taken+out"},
		{url.Values{"lower": {"nonsense"}}, "leaves+the+declaration+as+it+is"},
	} {
		if loc := take(c.f); !strings.Contains(loc, c.want) || !strings.HasPrefix(loc, "/agents/unused/refunds?") || len(st.declared["refunds"].Capabilities) != 3 {
			t.Errorf("%v went to %s, and it holds %v", c.f, loc, st.declared["refunds"].Capabilities)
		} else if u, err := url.Parse(loc); err != nil || !strings.Contains(page("?"+u.RawQuery), u.Query().Get("e")) {
			t.Errorf("%v: the page does not say why nothing was taken out", c.f)
		}
	}
	if loc := take(url.Values{"take": {"capability:write_page"}}); !strings.HasPrefix(loc, "/agents/edit/refunds?") || !strings.Contains(loc, "m=Taken+out%3A+capability%3Awrite_page.") {
		t.Errorf("taking one out went to %s", loc)
	}
	if got := st.declared["refunds"]; !slices.Equal(got.Capabilities, []string{"read_page", "search"}) || len(got.Rules) != len(m.Rules) || len(got.Tools) != len(m.Tools) {
		t.Errorf("only what was ticked goes: %+v", got)
	}

	// A limit no call came near is offered, not ticked, and lowered alone.
	r := agent.Record{ID: "20261203-000000-aaaaaaaa", Agent: "refunds", Model: "stand-in"}
	for i := range agent.UseRuns {
		r.Trace.Steps = append(r.Trace.Steps, agent.Step{N: i + 1, Allowed: true, Action: agent.Action{Tool: "refund", Input: map[string]any{"amount": float64(10 + i)}}})
	}
	runs = []agent.Record{r}
	if body := page(""); !strings.Contains(body, `<input type="checkbox" name="lower" value="cap">`) || !strings.Contains(body, "from 500 to 19") {
		t.Errorf("the limit is not offered to be lowered")
	}
	if loc := take(url.Values{"lower": {"cap"}}); !strings.Contains(loc, "cap+now+allows+19.") {
		t.Errorf("lowering it went to %s", loc)
	}
	if got := st.declared["refunds"]; got.Rules[slices.IndexFunc(got.Rules, func(r callrule.Rule) bool { return r.Name == "cap" })].Limit.Max.String() != "19" || len(got.Capabilities) != 2 {
		t.Errorf("lowered to %+v", got)
	}

	use.Runs = map[string]agent.UseRun{"1": {}}
	if body := page(""); !strings.Contains(body, "One run finished in the last 30 days. Nothing is called unused on fewer than 10.") || strings.Contains(body, `name="take"`) {
		t.Error("one run is enough to call something unused")
	}
	failing = errors.New("the log is gone")
	if body := page(""); !strings.Contains(body, "the log is gone") || strings.Contains(body, "Look</button>") {
		t.Error("a log that cannot be read is not said")
	}
	if loc := take(url.Values{"take": {"capability:search"}}); !strings.Contains(loc, "the+log+is+gone") {
		t.Errorf("with no log, taking out went to %s", loc)
	}
	if get(t, srv, "/agents/unused/nobody", token).Code != http.StatusNotFound || get(t, srv, "/agents/unused/refunds", "").Code == http.StatusOK {
		t.Error("an agent nobody declared has a page, or the page opens to nobody signed in")
	}
}
