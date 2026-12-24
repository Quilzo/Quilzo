// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
)

// A programme is decided on the command line from end to end: a risk raised
// by one person and accepted by another, an exception that names its day, a
// decision with its minute kept and given back byte for byte, a metric
// drafted, approved and counted, an appetite two people set, and then where
// it all stands, with what is due.
func TestAProgrammeIsDecidedOnTheCommandLine(t *testing.T) {
	scored := regexp.MustCompile(`(?i)(score[sd]?|percent(age)?s?|rating)\b|\d\s?%`)
	root, owner := accessStore(t)
	lee := programmeApprover(t, root, owner)
	r, by, err := registerWriter(root, &Caller{Name: "owner", Role: auth.RoleAdmin, Scope: "/", Kind: audit.KindHuman, Verified: true})
	if err != nil {
		t.Fatal(err)
	}
	entra := register.Source{Name: "entra", Title: "Entra ID", Type: "import", Fresh: 86400, Grade: register.GradeConnector}
	eid, _ := register.IDOf(entra)
	recs := []register.Record{entra}
	for i, enrolled := range []bool{true, true, false} {
		who := register.ID(strings.Repeat("0", 31) + string(rune('1'+i)))
		recs = append(recs, register.Observation{Source: eid, About: who, Fact: "mfa.registered",
			Value: register.BoolValue(enrolled), Grade: register.GradeConnector})
	}
	if _, err := r.Put(by, "three accounts", recs...); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(want int, who string, args ...string) string {
		t.Helper()
		o, e, code := cliRun(t, root, who, args...)
		if code != want {
			t.Fatalf("`quilzo %s` exited %d, want %d: %s", strings.Join(args, " "), code, want, firstLines(e, 4))
		}
		// No answer holds a score or a percentage, in words or as JSON.
		if found := scored.FindString(o); found != "" {
			t.Errorf("`quilzo %s` says %q", strings.Join(args, " "), found)
		}
		return o
	}
	says := func(o string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(o, p) {
				t.Errorf("it does not say %q:\n%s", p, o)
			}
		}
	}

	// With nothing written each list says so, and how to begin.
	for cmd, begin := range map[string]string{"risk": "risk raise", "exception": "exception ask", "decision": "decision record",
		"metric": "metric draft", "programme": "control add"} {
		says(run(0, owner, cmd), "quilzo "+begin)
	}
	says(run(0, owner, "metric", "appetite"), "no appetite is set")

	run(0, owner, "control", "add", "AC-01", "--title", "A second factor", "--domain", "identity")

	// A risk: its numbers come from its facts, and somebody else accepts it.
	o := run(0, owner, "risk", "raise", "R-1", "--title", "Shared accounts", "--seen", "here", "--controls", "AC-01", "--data", "restricted")
	says(o, "the risk R-1", "likelihood", "impact")
	run(2, owner, "risk", "raise", "R-2", "--title", "Nothing", "--seen", "sometimes")
	run(2, owner, "risk", "raise", "R-2", "--title", "Nothing")
	run(4, owner, "risk", "raise", "R-2", "--title", "Nothing", "--seen", "here", "--controls", "ZZ-99")
	before := run(0, owner, "--json", "risk", "show", "R-1")
	run(0, owner, "risk", "revise", "R-1", "--outside", "--why", "They can be reached from outside.")
	var was, is struct {
		Risk register.Risk
		Why  []string
	}
	if json.Unmarshal([]byte(before), &was) != nil || json.Unmarshal([]byte(run(0, owner, "--json", "risk", "show", "R-1")), &is) != nil {
		t.Fatal("risk show does not answer a document")
	}
	if is.Risk.Likelihood <= was.Risk.Likelihood || is.Risk.Seen != "here" || is.Risk.Data != "restricted" || len(is.Risk.Controls) != 1 || len(is.Why) == 0 {
		t.Errorf("a fact said again changed more than that fact: %+v", is.Risk)
	}
	o = run(0, owner, "--json", "risk", "accept", "R-1", "--why", "Few of them are left.")
	run(3, owner, "risk", "approve", waitingID(t, o), "--surface", shownOf(t, o))
	run(0, lee, "risk", "approve", waitingID(t, o), "--surface", shownOf(t, o))
	says(run(0, owner, "risk", "show", "R-1"), "accepted", "answered for by owner", "treated by AC-01", "last said of it: Few of them are left.",
		"approval with authentication evidence", "lee")
	says(run(0, owner, "risk", "list"), "R-1", "accepted")

	// An exception runs for its days, and says what it is to.
	run(2, owner, "exception", "ask", "EX-1", "--control", "AC-01", "--risk", "R-1", "--days", "30", "--why", "x")
	run(2, owner, "exception", "ask", "EX-1", "--control", "AC-01", "--days", "30", "--why", "The part is on its way.", "--starts", "tomorrow")
	run(2, owner, "exception", "ask", "EX-1", "--control", "AC-01", "--days", "9999", "--why", "The part is on its way.")
	o = run(0, owner, "--json", "exception", "ask", "EX-1", "--control", "AC-01", "--days", "30", "--why", "The part is on its way.")
	run(0, lee, "exception", "approve", waitingID(t, o), "--surface", shownOf(t, o))
	says(run(0, owner, "exception", "show", "EX-1"), "an exception to the control", "running", "why: The part is on its way.", "answered for by owner")
	says(run(0, owner, "exception", "list"), "EX-1", "running", time.Now().UTC().Add(30*24*time.Hour).Format("2 Jan 2006"))

	// A decision keeps the paper it rests on.
	paper := "%PDF-1.7 the signed extract of minute 7"
	run(2, owner, "decision", "record", "D-1", "--title", "Buy the keys", "--authority", "minuted", "--minute", "M-7")
	o = run(0, owner, "--json", "decision", "record", "D-1", "--title", "Buy the keys", "--authority", "minuted", "--minute", "M-7",
		"--extract", write("m7.pdf", paper), "--decided", "2026-01-31", "--words", "Keys for everybody by June.")
	run(0, lee, "decision", "approve", waitingID(t, o), "--surface", shownOf(t, o))
	says(run(0, owner, "decision", "show", "D-1"), "Buy the keys", "31 Jan 2026", "M-7", "Keys for everybody by June.", "decision extract D-1")
	back := filepath.Join(dir, "back.pdf")
	run(0, owner, "decision", "extract", "D-1", "-o", back)
	if b, err := os.ReadFile(back); err != nil || string(b) != paper {
		t.Errorf("the extract came back as %q: %v", b, err)
	}
	o = run(0, owner, "--json", "decision", "record", "D-2", "--title", "Buy nothing", "--authority", "management", "--reverses", "D-1")
	run(0, lee, "decision", "approve", waitingID(t, o), "--surface", shownOf(t, o))
	says(run(0, owner, "decision", "list"), "reversed by D-2")
	run(2, owner, "decision", "extract", "D-2", "-o", filepath.Join(dir, "none"))

	// A metric is counted once it is approved, and says n of N.
	query := write("q.json", `{"of":"Observation","member":"about","terms":[{"field":"fact","op":"equals","values":["mfa.registered"]}]}`)
	run(0, owner, "population", "define", "accounts", "--source", "entra", "--query", query, "--title", "Enabled accounts")
	draft := write("mfa.json", `{"name":"mfa","title":"Accounts with a second factor","population":"accounts",
		"target":{"direction":"at-least","in_hundred":95},
		"query":{"of":"Observation","member":"about","terms":[{"field":"fact","op":"equals","values":["mfa.registered"]},
			{"field":"value","op":"equals","values":[true]}]}}`)
	o = run(0, owner, "--json", "metric", "draft", draft, "--owner", "kim")
	run(4, owner, "metric", "measure", "mfa")
	var proposed struct{ ID string }
	if err := json.Unmarshal([]byte(o), &proposed); err != nil || proposed.ID == "" {
		t.Fatalf("metric draft answered no metric: %s", firstLines(o, 4))
	}
	id := proposed.ID
	var shown struct{ Surface string }
	if err := json.Unmarshal([]byte(run(0, lee, "--json", "approval", "show", id)), &shown); err != nil || shown.Surface == "" {
		t.Fatalf("approval show does not say what the metric's approver is shown: %v", err)
	}
	run(0, lee, "metric", "approve", id, "--surface", shown.Surface)
	says(run(0, owner, "metric", "measure", "mfa"), "2 of 3")
	says(run(0, owner, "metric", "list"), "mfa", "not met", "2 of 3", "at least 95 in every 100")
	says(run(0, owner, "metric", "show", "mfa"), "Enabled accounts", "2 of 3", "answered for by kim")

	// The appetite takes two who did not raise it.
	run(2, owner, "metric", "appetite", "set", "2027", "--allow", "mfa=95")
	run(4, owner, "metric", "appetite", "set", "2027", "--allow", "ghost>=95")
	o = run(0, owner, "--json", "metric", "appetite", "set", "2027", "--allow", "mfa>=90", "--words", "Accounts come first.")
	if !strings.Contains(o, `"needed": 2`) {
		t.Errorf("the appetite does not take two: %s", o)
	}

	// Where it stands: counts, and what waits. Nothing in it is a score.
	o = run(0, owner, "programme")
	says(o, "identity", "0 of 1 control pass, 0 fail, 1 have no evidence", "1 metric; no appetite is set", "1 decision needed", "no control covers:")
	if low := strings.ToLower(o); strings.Contains(low, "score") || strings.Contains(low, "%") {
		t.Errorf("the posture holds a score: %s", o)
	}
	says(run(0, owner, "programme", "due"), "waits for approval", "2027")
	run(2, owner, "programme", "score")
	for _, c := range []string{"risk", "exception", "decision", "metric"} {
		run(4, owner, c, "show", "nothing")
		run(2, owner, c, "nonsense")
	}
}

// What is allowed of each metric is read as it is written, and a line that
// says something else is refused before anything is asked of the store.
func TestTolerancesAreReadAsTheyAreWritten(t *testing.T) {
	got, err := tolerancesOf("mfa>=95, overdue <= 2.5")
	if err != nil || len(got) != 2 || got["mfa"] != (register.Target{Direction: "at-least", InHundred: 95}) ||
		got["overdue"] != (register.Target{Direction: "at-most", InHundred: 2.5}) {
		t.Errorf("two tolerances were read as %+v: %v", got, err)
	}
	for _, bad := range []string{"mfa", "mfa=95", ">=95", "mfa>=", "mfa>=many", "mfa>=95,mfa<=99"} {
		if got, err := tolerancesOf(bad); err == nil {
			t.Errorf("%q was read as %+v", bad, got)
		}
	}
}
