// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/aievidence"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/register"
)

func refundRules(t *testing.T) []callrule.Rule {
	t.Helper()
	var rs []callrule.Rule
	if err := json.Unmarshal([]byte(`[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"},
		{"name":"dup","on":"refund","once":{"per":["order_id"],"within":"24h"},"else":"refuse"}]`), &rs); err != nil {
		t.Fatal(err)
	}
	return rs
}

// What an agent's declaration lets it do is a page: the questions it
// raises, answered, and a form that asks one more.
func TestWhatAnAgentCanDoIsAPage(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	st.declared["refunds"] = refunding(refundRules(t)...)
	if body := get(t, srv, "/agents/edit/refunds", token).Body.String(); !strings.Contains(body, `href="/agents/prove/refunds"`) {
		t.Error("the agent's page does not lead there")
	}
	page := func(query string) string {
		t.Helper()
		w := get(t, srv, "/agents/prove/refunds"+query, token)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", query, w.Code)
		}
		whole(t, w.Body.String())
		return w.Body.String()
	}
	body := page("")
	for _, want := range []string{"Can refund go out twice for one order_id within 24h?", "Can refund go out with amount above 500?",
		"24h later, refund with", "if a person agrees", "<code>shop.example</code>", `value="can" checked`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, c := range []struct{ query, want string }{
		{"?call=refund&ask=above&above_field=amount&above_than=499", "Can refund go out with amount above 499?"},
		{"?call=refund&ask=is&is_field=region&is_value=%3Cb%3EUS", "with region &#34;&lt;b&gt;US&#34;?"},
		{"?call=refund&ask=twice&twice_for=order_id&twice_within=12h", "Can refund go out twice for one order_id within 12h?"},
		{"?call=refund&ask=without&without_call=verify", "Can refund go out with no verify answered before it?"},
		{"?call=wipe&ask=can", "Can wipe go out?"},
		// The other kinds' fields are left where they are and not read.
		{"?call=refund&ask=can&above_field=amount&above_than=nonsense", "Can refund go out?"},
		{"?call=refund&ask=above&above_field=amount&above_than=nonsense", "is not a number written in full"},
		{"?call=refund&ask=twice&twice_for=order_id&twice_within=soon", `role="alert"`},
	} {
		if body := page(c.query); !strings.Contains(body, c.want) {
			t.Errorf("%s: no %q", c.query, c.want)
		}
	}
	if body := page("?call=refund&ask=above&above_field=amount&above_than=499"); !strings.Contains(body, `value="above" checked`) ||
		!strings.Contains(body, `value="499"`) || strings.Contains(body, `value="can" checked`) {
		t.Error("the form does not keep what was asked")
	}
	if get(t, srv, "/agents/prove/nobody", token).Code != http.StatusNotFound {
		t.Error("an agent nobody declared has a page")
	}
	if code := get(t, srv, "/agents/prove/refunds", "").Code; code == http.StatusOK {
		t.Error("the page opens to nobody signed in")
	}
}

// The same of a system that runs elsewhere, from the rules it was approved
// with.
func TestWhatASystemElsewhereCanDoIsAPage(t *testing.T) {
	srv, token := setup(t)
	rules, broken := refundRules(t), error(nil)
	srv.AIEvidence = &AIEvidence{
		Inputs: func(int) (aievidence.Inputs, error) {
			return aievidence.Inputs{Name: "Northwind", Now: time.Now()}, nil
		},
		Systems: func() ([]AISystemRow, error) {
			return []AISystemRow{{Name: "helpdesk", Title: "Help desk", Rules: []RuleView{{Name: "cap", Words: "x"}}}}, nil
		},
		System: func(name string) (register.AISystem, error) {
			if name != "helpdesk" {
				return register.AISystem{}, errors.New("no such system")
			}
			return register.AISystem{Name: "helpdesk", Title: "Help desk"}, nil
		},
		RulesOf: func(register.AISystem) ([]callrule.Rule, []string, error) { return rules, []string{"refund"}, broken },
	}
	const at = "/security/ai-evidence/rules/helpdesk"
	if body := get(t, srv, "/security/ai-evidence", token).Body.String(); !strings.Contains(body, `href="`+at+`"`) {
		t.Error("the evidence does not lead there")
	}
	body := get(t, srv, at+"?call=refund&ask=twice&twice_for=order_id", token).Body.String()
	whole(t, body)
	for _, want := range []string{"What Help desk can do", "24h later, refund with", "Can refund go out with amount above 500?"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if get(t, srv, "/security/ai-evidence/rules/nobody", token).Code != http.StatusNotFound {
		t.Error("a system nobody recorded has a page")
	}
	broken = errors.New("the rules are erased")
	if body := get(t, srv, at, token).Body.String(); !strings.Contains(body, "the rules are erased") {
		t.Error("rules that cannot be read are not said to be")
	}
}

// A decision that an AI system may go live is shown with what its
// declaration, or its rules, let through.
func TestAGoLiveDecisionShowsWhatIsLetThrough(t *testing.T) {
	srv, _ := setup(t)
	st := wireStudio(srv)
	st.declared["refunds"] = refunding(refundRules(t)...)
	says := func(v provedView, words string, answer callrule.Verdict) bool {
		for _, a := range v.Answers {
			if a.Question == words {
				return a.Answer == answer
			}
		}
		return false
	}
	const twice = "Can refund go out twice for one order_id?"
	lets, ok := srv.goLiveProved(register.AISystem{Name: "refunds", Here: true})
	if !ok || lets.More != "/agents/prove/refunds" || !says(lets, twice, callrule.Asked) {
		t.Errorf("an agent here: %+v %v", lets, ok)
	}
	rules := refundRules(t)
	srv.AIEvidence = &AIEvidence{RulesOf: func(sys register.AISystem) ([]callrule.Rule, []string, error) {
		if sys.Name == "helpdesk" {
			return rules, []string{"refund"}, nil
		}
		return nil, nil, nil
	}}
	lets, ok = srv.goLiveProved(&register.AISystem{Name: "helpdesk"})
	if !ok || lets.More != "" || !says(lets, twice, callrule.Yes) {
		t.Errorf("a system elsewhere: %+v %v", lets, ok)
	}
	for name, rec := range map[string]register.Record{
		"one with no rules": register.AISystem{Name: "sorter"},
		"an agent not here": register.AISystem{Name: "nobody", Here: true},
		"a risk":            register.Risk{Ref: "R-1", Title: "x"},
		"a nil system":      (*register.AISystem)(nil),
	} {
		if _, ok := srv.goLiveProved(rec); ok {
			t.Errorf("%s is said to let something through", name)
		}
	}
}
