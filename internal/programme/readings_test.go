// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"errors"
	"slices"
	"testing"

	"github.com/quilzo/quilzo/internal/register"
)

// A test reads what a model read out of a document only once it is
// promoted out of being a model's: code found the quote again in the
// sealed file and a checker on another model held the value to it, or a
// person confirmed it (an approval at the level the policy asks). Any
// other query of readings is refused before it runs, so no test counts a
// model's reading as it read it.
func TestExtractedPromotedOnlyByL3OrSpan(t *testing.T) {
	b := newBench(t)
	reading := func(field string, span, checker register.Verdict) register.Extracted {
		return register.Extracted{Raw: register.Digest(hashOf("report.pdf")), Field: field,
			Value: register.TextValue("2026-03-31"), Quote: register.Text(hashOf(field)), Start: 10, End: 40,
			Route: "local", Span: span, Checker: checker}
	}
	both := reading("period-end", "verified", "verified")
	codeOnly := reading("period-start", "verified", "unchecked")
	refuted := reading("opinion", "verified", "refuted")
	b.put(t, importer, both, codeOnly, refuted)
	// Confirmed as a person confirms one: asked for, and approved by
	// somebody else who may read evidence, under the rule for it.
	confirmed := reading("signed-on", "refuted", "unchecked")
	b.put(t, importer, confirmed)
	if _, err := b.Reg.Propose(dana, "the reading of signed-on, to be confirmed", confirmed); err != nil {
		t.Fatal(err)
	}
	d, err := b.approve(b.approver, mustID(t, confirmed))
	if err != nil {
		t.Fatalf("the confirmation: %v", err)
	}
	if e, err := b.Reg.Get(d.ID); err != nil || e.Record.(register.Extracted).Confirmed == nil ||
		e.Record.(register.Extracted).Confirmed.Rule != "confirmed-reading" {
		t.Fatalf("confirmed, the reading is %+v, %v", e.Record, err)
	}
	// Nobody writes a confirmation by hand.
	forged := reading("signed-by", "refuted", "unchecked")
	forged.Confirmed = b.byHand(t, forged)
	if _, err := b.Reg.Put(dana, "a confirmation by hand", forged); err == nil {
		t.Error("a confirmation made without the approvals was written")
	}
	v := b.view(t)

	term := func(field string, op register.Op, values ...string) register.Term {
		t := register.Term{Field: field, Op: op}
		for _, v := range values {
			t.Values = append(t.Values, register.TextValue(v))
		}
		return t
	}
	verified := []register.Term{term("span", register.OpEquals, "verified"), term("checker", register.OpIn, "verified")}
	for name, terms := range map[string][]register.Term{
		"no term":                     nil,
		"its field":                   {term("field", register.OpEquals, "period-end")},
		"code alone":                  {term("span", register.OpEquals, "verified")},
		"a checker alone":             {term("checker", register.OpEquals, "verified")},
		"verified or refuted by code": {term("span", register.OpIn, "verified", "refuted"), term("checker", register.OpEquals, "verified")},
		"not refuted":                 {term("span", register.OpNotEquals, "refuted"), term("checker", register.OpNotEquals, "refuted")},
		"unconfirmed":                 {term("confirmed", register.OpAbsent)},
		"a confirmation compared":     {term("confirmed", register.OpEquals, "yes")},
	} {
		if _, err := CheckQuery(register.Query{Of: "Extracted", Terms: terms}); !errors.Is(err, register.ErrInvalid) {
			t.Errorf("a query of readings held to %s was answered %v", name, err)
		}
	}
	sel := func(terms ...register.Term) []register.ID {
		t.Helper()
		q := must(CheckQuery(register.Query{Of: "Extracted", Terms: terms}))
		return must(Select(v, q, "")).Members
	}
	if got := sel(verified...); !slices.Equal(got, []register.ID{mustID(t, both)}) {
		t.Errorf("held to code and a checker, it selected %v", got)
	}
	if got := sel(term("confirmed", register.OpExists)); !slices.Equal(got, []register.ID{mustID(t, confirmed)}) {
		t.Errorf("held to a person's confirmation, it selected %v", got)
	}
	// Whatever else it asks, a query held to one of the two selects nothing
	// else.
	if got := sel(append(verified, term("field", register.OpIn, "period-end", "opinion"))...); len(got) != 1 {
		t.Errorf("held to both and a field, it selected %v", got)
	}
	// Another kind's field holding an object is asked only whether it is
	// there.
	if _, err := CheckQuery(register.Query{Of: "Exception", Terms: []register.Term{term("approval", register.OpExists)}}); err != nil {
		t.Errorf("whether an approval is there was refused: %v", err)
	}
}
