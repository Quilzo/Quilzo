// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
)

// withDecisions is that small programme with something decided about it: a
// risk accepted, an exception to the control that failed, a decision with
// its minute, and a metric counted once.
func withDecisions(t *testing.T, s *Server) {
	t.Helper()
	r := register.Open(s.Store)
	if _, _, err := (&programme.Programme{Reg: r}).RiskNamed("BR/2026/1"); err == nil {
		return // an example before this one wrote it all
	}
	withProgramme(t, s)
	r.Audit = func(audit.Record) error { return nil }
	r.Now = func() time.Time { return time.Date(2026, 11, 24, 11, 0, 0, 0, time.UTC) }
	allow := func(auth.Action, string) error { return nil }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	id, err := r.SubjectFor("olu", "person")
	must(err)
	olu := register.Actor{Name: "olu", Subject: id, Kind: audit.KindHuman, Verified: true, May: allow}
	p := &programme.Programme{Reg: r, Now: r.Now}
	decided := func(id register.ID, err error) {
		t.Helper()
		must(err)
		a, err := (&approval.Approvals{Root: s.Store.Root(), Register: r}).Ask(id)
		must(err)
		_, err = p.Approve(approval.Person{Name: "olu", Kind: audit.KindHuman, Verified: true, Console: true, May: allow}, id,
			approval.Proof{Console: &approval.ConsoleProof{Typed: a.Hash, Verified: true}})
		must(err)
	}
	_, _, err = p.RaiseRisk(olu, programme.RiskAsk{Ref: "BR/2026/1", Title: "Shared accounts", Description: "Two teams share one.",
		RiskFacts: programme.RiskFacts{Seen: "here", Controls: []string{"AC-01"}}})
	must(err)
	d, err := p.AcceptRisk(olu, "BR/2026/1", "Few of them are left.")
	decided(d.ID, err)
	d, err = p.AskException(olu, programme.ExceptionAsk{Ref: "EX-1", Control: "AC-01", Days: 30, Reason: "The part is on its way."})
	decided(d.ID, err)
	d, err = p.RecordDecision(olu, programme.DecisionAsk{Ref: "D-1", Title: "Buy the keys", Authority: "minuted", Minute: "M-7",
		Extract: []byte("%PDF-1.7 the signed extract"), Words: "Keys for everybody."})
	decided(d.ID, err)
	m, err := p.ProposeMetric(olu, programme.MetricDraft{Name: "mfa", Title: "Accounts with a second factor", Population: "accounts",
		Target: register.Target{Direction: "at-least", InHundred: 95},
		Query: programme.DraftQuery{Of: "Observation", Member: "about", Terms: []register.Term{
			{Field: "fact", Op: register.OpEquals, Values: []register.Scalar{register.TextValue("mfa.registered")}},
			{Field: "value", Op: register.OpEquals, Values: []register.Scalar{register.BoolValue(true)}}}}}, "")
	decided(m.ID, err)
	_, err = p.MeasureMetric(programme.Scheduler(), m.ID)
	must(err)
}

func init() {
	for path, example := range map[string]string{
		"/api/v1/programme/posture": "/api/v1/programme/posture",
		"/api/v1/risks":             "/api/v1/risks",
		"/api/v1/risks/{ref}":       "/api/v1/risks/BR/2026/1",
		"/api/v1/exceptions":        "/api/v1/exceptions",
		"/api/v1/exceptions/{ref}":  "/api/v1/exceptions/EX-1",
		"/api/v1/decisions":         "/api/v1/decisions",
		"/api/v1/decisions/{ref}":   "/api/v1/decisions/D-1",
		"/api/v1/metrics":           "/api/v1/metrics",
		"/api/v1/metrics/{name}":    "/api/v1/metrics/mfa",
	} {
		moduleExamples[path] = func(t *testing.T, s *Server) (string, string) {
			withDecisions(t, s)
			return example, officer(t, s)
		}
	}
}

// The routes read what was decided, with its words, and count nothing for
// themselves; a reference with a stroke in it is one reference; and what
// is not there is 404.
func TestTheDecidingRoutesReadWhatWasDecided(t *testing.T) {
	scored := regexp.MustCompile(`(?i)(score[sd]?|percent(age)?s?|rating)\b|\d\s?%`)
	s, _, _ := setup(t)
	tok := officer(t, s)
	get := func(path string) string {
		t.Helper()
		w := req(t, s, "GET", path, tok, nil, nil)
		if w.Code != http.StatusOK || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("GET %s answered %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	// With nothing in the register a list is empty and not null.
	for path, want := range map[string]string{"/api/v1/risks": `"risks":[]`, "/api/v1/exceptions": `"exceptions":[]`,
		"/api/v1/decisions": `"decisions":[]`, "/api/v1/metrics": `"metrics":[]`, "/api/v1/programme/posture": `"due":[]`} {
		if got := get(path); !strings.Contains(got, want) {
			t.Errorf("GET %s with nothing there does not hold %s: %s", path, want, got)
		}
	}
	withDecisions(t, s)
	for path, want := range map[string][]string{
		"/api/v1/risks":             {`"ref":"BR/2026/1"`, `"status":"accepted"`},
		"/api/v1/risks/BR/2026/1":   {`"description_words":"Two teams share one."`, `"reason_words":"Few of them are left."`, `"why":[`},
		"/api/v1/exceptions":        {`"ref":"EX-1"`, `"unmet":true`},
		"/api/v1/exceptions/EX-1":   {`"reason_words":"The part is on its way."`},
		"/api/v1/decisions":         {`"ref":"D-1"`, `"minute":"M-7"`},
		"/api/v1/decisions/D-1":     {`"words_text":"Keys for everybody."`, `"extract_state":"` + register.TextHeld + `"`},
		"/api/v1/metrics":           {`"numerator":1`, `"denominator":2`, `"appetite":null`},
		"/api/v1/metrics/mfa":       {`"trend":[`, `"population":"accounts"`},
		"/api/v1/programme/posture": {`"domain":"identity"`, `"failing":1`, `"excepted":1`, `"alone":2`},
	} {
		got := get(path)
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Errorf("GET %s does not hold %s: %s", path, part, got)
			}
		}
		if strings.Contains(got, "%PDF") || scored.MatchString(got) {
			t.Errorf("GET %s hands out the extract, or a score: %q", path, scored.FindString(got))
		}
	}
	for _, path := range []string{"/api/v1/risks/", "/api/v1/risks/nothing", "/api/v1/exceptions/nothing", "/api/v1/decisions/nothing",
		"/api/v1/metrics/No%20Such"} {
		if w := req(t, s, "GET", path, tok, nil, nil); w.Code != http.StatusNotFound {
			t.Errorf("GET %s answered %d %s", path, w.Code, w.Body)
		}
	}
}
