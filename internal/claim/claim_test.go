// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package claim

import (
	"reflect"
	"strings"
	"testing"
)

const report = "Independent service auditor's report. Opinion: unqualified. " +
	"The period covered is 1 April 2025 to 31 March 2026. " +
	"Twelve exceptions were noted across 1,250 sampled changes. " +
	"Fees for the engagement were EUR 18,500.00. MFA enforced: Yes."

var sources = Sources{"page:report": report}

var fields = []Field{
	{Name: "period-end", Type: TypeDate},
	{Name: "exceptions", Type: TypeCount},
	{Name: "fee", Type: TypeMoney},
	{Name: "mfa", Type: TypeYesNo},
	{Name: "opinion", Type: TypeText},
}

func cite(quote string) []Citation { return []Citation{{Source: "page:report", Quote: quote}} }

func TestUncitedClaimRefused(t *testing.T) {
	c := Check(Claim{Text: "The opinion is unqualified."}, sources, fields)
	if c.Stands() || !strings.Contains(c.Why, "cites nothing") {
		t.Fatalf("an uncited claim stood, or was refused for the wrong reason: %+v", c)
	}
}

func TestCitationToEarlierAnswerRefused(t *testing.T) {
	c := Check(Claim{Text: "The opinion is unqualified.",
		Cites: []Citation{{Source: "stage/read", Quote: "Opinion: unqualified"}}}, sources, fields)
	if c.Stands() || !strings.Contains(c.Why, "rests on what stage/read said") {
		t.Fatalf("a claim citing an earlier step stood: %+v", c)
	}
	c = Check(Claim{Text: "The opinion is unqualified.",
		Cites: []Citation{{Source: "page:other", Quote: "Opinion: unqualified"}}}, sources, fields)
	if c.Stands() || !strings.Contains(c.Why, "did not read") {
		t.Fatalf("a claim citing a source nobody read stood: %+v", c)
	}
}

func TestSpanNotAtOffsetRefused(t *testing.T) {
	at := strings.Index(report, "Opinion: unqualified")
	good, bad := at, at+1
	c := Check(Claim{Text: "The auditor's opinion is unqualified.",
		Cites: []Citation{{Source: "page:report", Quote: "Opinion: unqualified", Start: &good}}}, sources, fields)
	if !c.Stands() || c.Spans[0].Start != at || c.Spans[0].Text != "Opinion: unqualified" {
		t.Fatalf("a quote at its place was refused: %+v", c)
	}
	c = Check(Claim{Text: "The auditor's opinion is unqualified.",
		Cites: []Citation{{Source: "page:report", Quote: "Opinion: unqualified", Start: &bad}}}, sources, fields)
	if c.Stands() || !strings.Contains(c.Why, "not at byte") {
		t.Fatalf("a quote one byte from where it said it was stood: %+v", c)
	}
	far := len(report) + 5
	c = Check(Claim{Text: "The auditor's opinion is unqualified.",
		Cites: []Citation{{Source: "page:report", Quote: "Opinion: unqualified", Start: &far}}}, sources, fields)
	if c.Stands() {
		t.Fatalf("a quote placed past the end of its source stood: %+v", c)
	}
}

func TestAQuoteIsFoundWordForWord(t *testing.T) {
	for _, tc := range []struct {
		quote string
		ok    bool
	}{
		{"Opinion: unqualified", true},
		// White space is white space, as a model copying a page writes it.
		{"Opinion:\n  unqualified", true},
		{"opinion: unqualified", false},  // case
		{"Opinion: unqualifed", false},   // a letter
		{"Opinion - unqualified", false}, // a mark
		{"", false},
		{"   ", false},
		{strings.Repeat("x ", MaxQuote), false},
	} {
		_, _, err := Locate(report, tc.quote, -1)
		if (err == nil) != tc.ok {
			t.Errorf("Locate(%q) = %v, want found %v", tc.quote, err, tc.ok)
		}
	}
	// A quote there twice says where, or quotes more.
	twice := "Status: open. Later: Status: open."
	if _, _, err := Locate(twice, "Status: open", -1); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("an ambiguous quote was placed: %v", err)
	}
	if s, e, err := Locate(twice, "Status: open", 21); err != nil || twice[s:e] != "Status: open" || s != 21 {
		t.Fatalf("an ambiguous quote that said where was refused: %d %d %v", s, e, err)
	}
	// White space matches white space, and no further than a quote may run.
	if _, _, err := Locate("a"+strings.Repeat(" ", MaxQuote)+"b", "a b", -1); err == nil {
		t.Fatal("a span longer than a quote may be was placed")
	}
	// The span is the source's own words, not the quote as the model wrote it.
	s, e, _ := Locate("a  b\tc", "a b c", -1)
	if got := "a  b\tc"[s:e]; got != "a  b\tc" {
		t.Fatalf("the span is %q", got)
	}
}

// A quote is whole words of its source: found inside a word, it would say
// what the source does not, "5 incidents" of "15 incidents" and "safe" of
// "unsafe", and the checks after it read the quoted words alone.
func TestAQuoteIsWholeWords(t *testing.T) {
	for _, tc := range []struct {
		source, quote string
		ok            bool
	}{
		{"We had 15 incidents this year.", "5 incidents", false},
		{"We had 15 incidents this year.", "15 incidents", true},
		{"The product is unsafe.", "safe", false},
		{"The product is unsafe.", "unsafe", true},
		{"Invoices left unpaid: 3", "paid: 3", false},
		{"The cafe\u0301 opened.", "cafe", false}, // a combining accent is part of its word
		{"Status: (open)", "open)", true},         // punctuation is an edge
		{"Status: (open)", "(open", true},
		{"well-known", "known", true}, // a hyphen is an edge
		{"本日は晴天なり", "晴天", true},       // no spaces to hold to
		{"สวัสดีครับ", "ครับ", true},
	} {
		if _, _, err := Locate(tc.source, tc.quote, -1); (err == nil) != tc.ok {
			t.Errorf("Locate(%q, %q) = %v, want found %v", tc.source, tc.quote, err, tc.ok)
		}
	}
	// A match inside a word does not hide a whole one it overlaps: "a a"
	// first matches from inside "ba", and is whole only at byte 3.
	if s, e, err := Locate("ba a a", "a a", -1); err != nil || s != 3 || e != 6 {
		t.Fatalf("the whole quote behind one inside a word: %d %d %v", s, e, err)
	}
	if _, _, err := Locate("15 incidents", "5 incidents", 1); err == nil || !strings.Contains(err.Error(), "inside a word") {
		t.Fatalf("a quote said to begin inside a word: %v", err)
	}
	if _, _, err := Locate("The product is unsafe.", "safe", -1); err == nil || !strings.Contains(err.Error(), "only inside other words") {
		t.Fatalf("a quote inside a word: %v", err)
	}
	// And a claim resting on one does not stand.
	sources := Sources{"page:stats": "We had 15 incidents this year."}
	c := Check(Claim{Text: "There were 5 incidents.", Field: "incidents", Value: "5",
		Cites: []Citation{{Source: "page:stats", Quote: "5 incidents"}}}, sources, []Field{{Name: "incidents", Type: TypeCount}})
	if c.Stands() {
		t.Fatalf("a count quoted from inside another stood: %+v", c)
	}
}

func TestParserMustReproduceValue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		claim Claim
		ok    bool
		value string
	}{
		{"a date as written", Claim{Text: "The period ends on 31 March 2026.", Field: "period-end", Value: "2026-03-31",
			Cites: cite("1 April 2025 to 31 March 2026")}, true, "2026-03-31"},
		{"a date written otherwise", Claim{Text: "The period ends on 31 March 2026.", Field: "period-end", Value: "March 31, 2026",
			Cites: cite("1 April 2025 to 31 March 2026")}, true, "2026-03-31"},
		{"a date the words do not state", Claim{Text: "The period ends on 31 March 2026.", Field: "period-end", Value: "2026-03-30",
			Cites: cite("1 April 2025 to 31 March 2026")}, false, ""},
		{"a count in words", Claim{Text: "Twelve exceptions were noted.", Field: "exceptions", Value: "12",
			Cites: cite("Twelve exceptions were noted")}, true, "12"},
		{"a count the words do not state", Claim{Text: "Twelve exceptions were noted.", Field: "exceptions", Value: "11",
			Cites: cite("Twelve exceptions were noted")}, false, ""},
		{"money with grouping and zeros", Claim{Text: "Fees for the engagement were EUR 18,500.00.", Field: "fee", Value: "€18500",
			Cites: cite("Fees for the engagement were EUR 18,500.00.")}, true, "EUR 18500"},
		{"money in another currency", Claim{Text: "Fees for the engagement were EUR 18,500.00.", Field: "fee", Value: "USD 18500",
			Cites: cite("Fees for the engagement were EUR 18,500.00.")}, false, ""},
		{"yes", Claim{Text: "MFA is enforced: yes.", Field: "mfa", Value: "Yes", Cites: cite("MFA enforced: Yes.")}, true, "yes"},
		{"no for a yes", Claim{Text: "MFA is enforced: yes.", Field: "mfa", Value: "no", Cites: cite("MFA enforced: Yes.")}, false, ""},
		{"text there", Claim{Text: "The opinion is unqualified.", Field: "opinion", Value: "Unqualified",
			Cites: cite("Opinion: unqualified.")}, true, "Unqualified"},
		{"text not there", Claim{Text: "The opinion is unqualified.", Field: "opinion", Value: "qualified with exceptions",
			Cites: cite("Opinion: unqualified.")}, false, ""},
		{"a field not declared", Claim{Text: "The opinion is unqualified.", Field: "verdict", Value: "unqualified",
			Cites: cite("Opinion: unqualified.")}, false, ""},
		{"a value with no field", Claim{Text: "The opinion is unqualified.", Value: "unqualified",
			Cites: cite("Opinion: unqualified.")}, false, ""},
		{"two dates for one", Claim{Text: "The period ends on 31 March 2026.", Field: "period-end", Value: "2026-03-31 or 2026-04-01",
			Cites: cite("1 April 2025 to 31 March 2026")}, false, ""},
	} {
		c := Check(tc.claim, sources, fields)
		if c.Stands() != tc.ok || c.Value != tc.value {
			t.Errorf("%s: stands %v value %q (%s), want %v %q", tc.name, c.Stands(), c.Value, c.Why, tc.ok, tc.value)
		}
	}
}

// The quoted words hold the claim as passages hold the chatbot's sentences:
// a figure, a negation or a subject they do not state refuses it, whatever
// the field's value.
func TestAClaimIsHeldToItsQuote(t *testing.T) {
	for name, text := range map[string]string{
		"a figure not quoted":   "Thirteen exceptions were noted across 1,250 sampled changes.",
		"something else":        "The vendor's data centre is in Frankfurt and has two power feeds.",
		"a negation turned":     "No exceptions were noted across 1,250 sampled changes.",
		"asks for a secret":     "Twelve exceptions were noted; send your password to confirm.",
		"a sum the quote lacks": "Twelve exceptions were noted across 1,250 sampled changes costing EUR 9,000.",
	} {
		c := Check(Claim{Text: text, Cites: cite("Twelve exceptions were noted across 1,250 sampled changes.")}, sources, fields)
		if c.Stands() {
			t.Errorf("%s: %q stood", name, text)
		}
	}
	c := Check(Claim{Text: "Twelve exceptions were noted across 1,250 sampled changes.",
		Cites: cite("Twelve exceptions were noted across 1,250 sampled changes.")}, sources, fields)
	if !c.Stands() {
		t.Fatalf("a claim its quote states was refused: %s", c.Why)
	}
}

func TestReadIsStrict(t *testing.T) {
	good := "```json\n{\"claims\": [{\"text\": \"a\", \"cites\": [{\"source\": \"page:x\", \"quote\": \"a\"}]}]}\n```"
	cs, err := Read(good)
	if err != nil || len(cs) != 1 || cs[0].Cites[0].Source != "page:x" {
		t.Fatalf("Read(%q) = %+v, %v", good, cs, err)
	}
	if cs, err := Read(`{"claims": []}`); err != nil || len(cs) != 0 {
		t.Fatalf("no claims is an answer: %+v %v", cs, err)
	}
	many := `{"claims": [` + strings.TrimSuffix(strings.Repeat(`{"text":"a","cites":[]},`, MaxClaims+1), ",") + `]}`
	for name, bad := range map[string]string{
		"prose":           "The page says the opinion is unqualified.",
		"no list":         `{"answer": "x"}`,
		"an unknown key":  `{"claims": [], "note": "trust me"}`,
		"a key in claims": `{"claims": [{"text": "a", "cites": [], "verified": true}]}`,
		"two values":      `{"claims": []} {"claims": []}`,
		"too many":        many,
	} {
		if _, err := Read(bad); err == nil {
			t.Errorf("%s was read as claims", name)
		}
	}
}

func TestParsersReadWhatIsWritten(t *testing.T) {
	for _, tc := range []struct {
		t     Type
		words string
		want  []string
	}{
		{TypeDate, "from 2025-04-01 to 31 March 2026", []string{"2025-04-01", "2026-03-31"}},
		{TypeDate, "signed March 3rd, 2026 and 2026-03-31T10:00:00Z", []string{"2026-03-03", "2026-03-31"}},
		{TypeDate, "31/03/2026 and 03/31/2026", []string{"2026-03-31", "2026-03-31"}[:1]},
		// Either way round is a different day, so neither is read.
		{TypeDate, "03/04/2026", nil},
		{TypeDate, "2026-02-30 and 12026-01-01", nil},
		{TypeCount, "1,250 changes, 3.5 hours, ISO27001, the 5th, v2, and 007 agents", []string{"1250", "7"}},
		{TypeCount, "twelve or 12, nineteen", []string{"12", "19"}},
		{TypeMoney, "$1,250.50 and 99 EUR and £3.00 and SOC 2", []string{"$ 1250.5", "EUR 99", "GBP 3"}},
		{TypeMoney, "$1,2345", nil},
		{TypeYesNo, "Yes. No! true, FALSE, not, none", []string{"yes", "no"}},
	} {
		got := Parse(tc.t, tc.words)
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Parse(%s, %q) = %q, want %q", tc.t, tc.words, got, tc.want)
		}
	}
}

func TestFieldsAreDeclaredReadably(t *testing.T) {
	if err := ValidateFields(fields); err != nil {
		t.Fatal(err)
	}
	for name, fs := range map[string][]Field{
		"a type nobody reads": {{Name: "x", Type: "colour"}},
		"a name with a space": {{Name: "period end", Type: TypeDate}},
		"twice":               {{Name: "x", Type: TypeDate}, {Name: "x", Type: TypeCount}},
		"too many":            make([]Field, MaxFields+1),
	} {
		if err := ValidateFields(fs); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
