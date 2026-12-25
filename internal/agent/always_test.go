// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"strings"
	"testing"
)

// What a rule of the site has a person agree to is asked each time, named to
// whoever is asked, and is never earned away; what one forbids is refused
// with the rule and not as something nobody declared.
func TestARuleOfTheSiteHoldsARun(t *testing.T) {
	m := drafter()
	m.EarnAfter, m.AskFirst = 3, nil
	write := Action{Op: "write_page", Input: map[string]any{"page": "a"}}
	run := func(m Manifest) (Trace, *doer) {
		d, p := &doer{}, &scripted{plan: []Action{write}}
		tr, err := Runner{Decide: p.decide, Perform: d.perform, Pause: true, Earned: func(string) string { return "ran without asking: earned" }}.
			Run(context.Background(), NewSession(m, nil), "tidy")
		if err != nil {
			t.Fatal(err)
		}
		return tr, d
	}
	m.Always = map[string]string{"write_page": "a rule of this site says: Show me every change"}
	tr, d := run(m)
	if tr.Waiting == nil || len(d.did) != 0 || !strings.Contains(tr.Waiting.Why, "Show me every change") {
		t.Fatalf("it did not wait, or whoever is asked is not told which rule: %+v %v", tr.Waiting, d.did)
	}
	if bound := drafter().Narrow(m); bound.Always["write_page"] == "" {
		t.Error("work handed on is not asked about")
	}

	m = drafter()
	m.Capabilities = []string{"read_page"}
	m.Withheld = map[string]string{"write_page": "a rule of this site says: Never touch the pages"}
	tr, d = run(m)
	if len(d.did) != 0 || len(tr.Steps) == 0 || tr.Steps[0].Allowed || !strings.Contains(tr.Steps[0].Why, "Never touch the pages") {
		t.Errorf("%+v %v", tr.Steps, d.did)
	}
}
