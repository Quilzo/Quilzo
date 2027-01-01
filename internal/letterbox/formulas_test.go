// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/formula"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// testdata/formulas.json holds what this program works out of a record
// (internal/formula), and the page that does it while this computer is off, to
// the same answers. Every answer in it was given by this program. It is written
// by
//
//	go test ./internal/letterbox -run TestFormulasAsGoSays -update

const formulasFile = "testdata/formulas.json"

var formulasAbout = []string{
	"does work: fields as the letterbox is told them, each formula as a tree (formula.Tree); values as they are kept; today is the day in UTC. want has what each formula comes to, as it is kept and compared, and nothing of one that comes to nothing. Fields are worked out from the top, and a formula uses the number of one above it, not its text. says is that as somebody reads it, by language.",
	"does say: one field's value as somebody reads it in a language: unit and decimals as the field has them. A number without either is left as it was typed.",
	"Of a tree: op is number (n is a fraction of two whole numbers), words (s; d is the day they name; s \"\" stands for nothing filled in), field (s), a sign (+ - * / = != < <= > >= minus and or not) or a function (if sum average min max round abs days today); of is what it works with.",
	"A number field is read as the letterbox takes it, exactly, by its figures and never through a number of the page. A box is a yes where it has any word and a no where it is empty. A choice or a day that is empty is nothing.",
	"A fraction of more than 512 bits above or below the line becomes the nearest number of 64 bits, and nothing above 1e100, and 0 below 1e-100.",
}

type formulaField struct {
	N        string          `json:"n"`
	K        string          `json:"k"`
	Unit     string          `json:"unit,omitempty"`
	Decimals *int            `json:"decimals,omitempty"`
	Tree     json.RawMessage `json:"tree,omitempty"`
}

type formulaCase struct {
	Name   string                       `json:"name"`
	Does   string                       `json:"does"`
	Fields []formulaField               `json:"fields"`
	Values map[string]string            `json:"values"`
	Today  string                       `json:"today,omitempty"`
	Want   map[string]string            `json:"want,omitempty"`
	Says   map[string]map[string]string `json:"says"`
}

var formulaLangs = []string{"en", "de", "fr", "es", "ne"}

func TestFormulasAsGoSays(t *testing.T) {
	var cases []formulaCase
	field := func(fl form.Field) formulaField {
		out := formulaField{N: fl.Name, K: string(fl.Kind), Unit: fl.Unit, Decimals: fl.Decimals}
		if fl.Kind == form.Formula {
			f, err := formula.Parse(fl.Formula)
			if err != nil {
				t.Fatalf("%s: %v", fl.Formula, err)
			}
			out.Tree = f.Tree()
		}
		return out
	}
	says := func(fl form.Field, value string) map[string]string {
		out := map[string]string{}
		for _, lang := range formulaLangs {
			out[lang] = memberdata.Written(fl, value, lang)
		}
		return out
	}

	zero, ten := 0, 10
	number := func(name string) form.Field { return form.Field{Name: name, Kind: form.Number} }
	asked := []form.Field{number("a"), number("b"), number("c"), {Name: "from", Kind: form.Date}, {Name: "to", Kind: form.Date},
		{Name: "size", Kind: form.Choice, Choices: []string{"small", "large"}}, {Name: "box", Kind: form.Agree}}
	work := func(name string, values map[string]string, want string, worked ...form.Field) {
		t.Helper()
		c := kept("sums", memberdata.Collection{Fields: fields(append(append([]form.Field{}, asked...), worked...)...),
			Rules: []memberdata.Rule{rule("owner", "create", "a", "b", "c", "from", "to", "size", "box"), rule("owner", "read", "a", "b", "c", "from", "to", "size", "box")}})
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		x := formulaCase{Name: name, Does: "work", Values: values, Today: start.Format(time.DateOnly), Want: map[string]string{}, Says: map[string]map[string]string{}}
		r := c.Worked(memberdata.Record{Values: values}, start)
		for _, fl := range c.Fields {
			if _, filled := values[fl.Name]; filled || fl.Kind == form.Formula || bytes.Contains([]byte(worked[0].Formula), []byte(fl.Name)) {
				x.Fields = append(x.Fields, field(fl))
			}
			if got, ok := r.Values[fl.Name]; ok && fl.Kind == form.Formula {
				x.Want[fl.Name], x.Says[fl.Name] = got, says(fl, got)
			}
		}
		if got := r.Values[worked[len(worked)-1].Name]; got != want {
			t.Errorf("%s comes to %q, and should to %q", name, got, want)
		}
		cases = append(cases, x)
	}
	sum := func(f string) form.Field { return form.Field{Name: "x", Kind: form.Formula, Formula: f} }
	v := words

	work("0.1 and 0.2 are 0.3", v("a", "0.1", "b", "0.2"), "0.3", sum("a + b"))
	work("1.1 three times less 3.3 is nothing", v("a", "1.1", "b", "3.3"), "0", sum("a * 3 - b"))
	work("a third three times is one", v("a", "1", "b", "3"), "1", sum("a / b * 3"))
	work("a third is written with fifteen decimals", v("a", "1", "b", "3"), "0.333333333333333", sum("a / b"))
	work("two thirds are rounded up at the end", v("a", "2", "b", "3"), "0.666666666666667", sum("a / b"))
	work("divided by nothing", v("a", "1", "b", "0"), "", sum("a / b"))
	work("divided by what was not filled in", v("a", "1"), "", sum("a / b"))
	work("an empty one is not zero", v("a", "5"), "", sum("a + b"))
	work("a zero is one", v("a", "5", "b", "0"), "5", sum("a + b"))
	work("sum goes by what is there", v("a", "5", "c", "2.5"), "7.5", sum("sum(a, b, c)"))
	work("sum of nothing", v("size", "small"), "", sum("sum(a, b, c)"))
	work("average goes by what is there", v("a", "5", "c", "2"), "3.5", sum("average(a, b, c)"))
	work("min goes by what is there", v("a", "5", "c", "-2"), "-2", sum("min(a, b, c)"))
	work("max goes by what is there", v("a", "5", "c", "-2"), "5", sum("max(a, b, c)"))
	work("a half is rounded away from nothing", v("a", "2.5"), "3", sum("round(a)"))
	work("a half below nothing is rounded away from it too", v("a", "-2.5"), "-3", sum("round(a)"))
	work("1.005 is rounded as it was typed", v("a", "1.005"), "1.01", sum("round(a, 2)"))
	work("rounded to nothing is no less than nothing", v("a", "-0.001"), "0", sum("round(a, 2)"))
	work("without its sign", v("a", "-4.20"), "4.2", sum("abs(a)"))
	work("the other way", v("a", "-4.20"), "4.2", sum("-a"))
	work("signs before signs", v("a", "3", "b", "4"), "11", sum("a + b * 2"))
	work("brackets before signs", v("a", "3", "b", "4"), "14", sum("(a + b) * 2"))
	work("from the left", v("a", "10", "b", "3", "c", "2"), "5", sum("a - b - c"))
	work("the noughts at its end go", v("a", "10.50", "b", "2"), "21", sum("a * b"))
	work("a percentage of an amount in yen", v("a", "1980", "b", "10"), "198", form.Field{Name: "x", Kind: form.Formula, Formula: "round(a * b / 100)", Unit: "¥", Decimals: &zero})
	work("half a yen is rounded up", v("a", "1985", "b", "10"), "199", form.Field{Name: "x", Kind: form.Formula, Formula: "round(a * b / 100)", Unit: "¥", Decimals: &zero})
	work("pounds with their pence", v("a", "40.5", "b", "3"), "121.5", form.Field{Name: "x", Kind: form.Formula, Formula: "a * b", Unit: "£", Decimals: &two})
	work("thousands apart", v("a", "1234567.891", "b", "1"), "1234567.891", form.Field{Name: "x", Kind: form.Formula, Formula: "a * b", Unit: "£", Decimals: &two})
	work("four figures", v("a", "1250", "b", "1"), "1250", form.Field{Name: "x", Kind: form.Formula, Formula: "a * b", Unit: "kg"})
	work("a percentage", v("a", "1", "b", "3"), "33.333333333333333", form.Field{Name: "x", Kind: form.Formula, Formula: "a / b * 100", Unit: "%"})
	work("a small number is shown by the figures that say something", v("a", "1", "b", "81"), "0.012345679012346", sum("a / b"))
	work("a tiny number", v("a", "1", "b", "7000000"), "1.42857e-07", sum("a / b"))
	work("a large number", v("a", "1e18", "b", "150"), "1.5e+20", sum("a * b"))
	work("just below what is written short", v("a", "999999999999999999", "b", "1"), "999999999999999999", sum("a * b"))
	work("large and below nothing", v("a", "-1e20", "b", "3"), "-3e+20", sum("a * b"))
	work("exact where a page's numbers are not", v("a", "9007199254740993", "b", "2"), "18014398509481986", sum("a * b"))
	work("as exact below the point", v("a", "0.1234567890123", "b", "0.0000000000001"), "0.1234567890124", sum("a + b"))
	work("too large to be a number", v("a", "1e300", "b", "1e300"), "", sum("a * b"))
	work("large, and made small again", v("a", "1e99", "b", "1e99"), "1", sum("a / b"))
	work("more figures than are kept", v("a", "1."+strings.Repeat("3", 200), "b", "3"), "4", sum("round(a * b, 3)"))
	work("too small to tell from nothing", v("a", "1e-200", "b", "1"), "0", sum("a * b"))
	work("a number with an e", v("a", "1.5E3", "b", "+2"), "3000", sum("a * b"))
	work("numbers without a nought before or after the point", v("a", ".5", "b", "5."), "5.5", sum("a + b"))
	work("ten decimals", v("a", "1", "b", "3"), "0.3333333333", form.Field{Name: "x", Kind: form.Formula, Formula: "round(a / b, 10)", Decimals: &ten})

	work("the days of a stay", v("from", "2027-03-27", "to", "2027-03-29"), "2", sum("days(from, to)"))
	work("the days of a year in which the clocks change twice", v("from", "2027-01-01", "to", "2028-01-01"), "365", sum("days(from, to)"))
	work("the days of a leap year", v("from", "2028-01-01", "to", "2029-01-01"), "366", sum("days(from, to)"))
	work("days the other way", v("from", "2027-03-29", "to", "2027-03-27"), "-2", sum("days(from, to)"))
	work("days to a day in quotes", v("from", "2027-03-27"), "279", sum(`days(from, "2027-12-31")`))
	work("days from today", v("to", "2027-04-01"), "5", sum("days(today(), to)"))
	work("days to a day that is not said", v("from", "2027-03-27"), "", sum("days(from, to)"))
	work("before a day", v("from", "2027-03-27"), "early", sum(`if(from < "2027-03-28", "early", "late")`))
	work("on a day", v("from", "2027-03-28"), "late", sum(`if(from < "2027-03-28", "early", "late")`))
	work("one day after another", v("from", "2027-03-28", "to", "2027-03-28"), "yes", sum(`if(to >= from, "yes", "no")`))
	work("no day yet", v("a", "1"), "open", sum(`if(to = "", "open", "done")`))
	work("a day is there", v("to", "2027-03-28"), "done", sum(`if(to = "", "open", "done")`))

	work("more than a number", v("a", "15.01"), "High", sum(`if(a > 15, "High", "Low")`))
	work("just the number", v("a", "15.00"), "Low", sum(`if(a > 15, "High", "Low")`))
	work("more than nothing that was filled in", v("b", "1"), "", sum(`if(a > 15, "High", "Low")`))
	work("the same number written another way", v("a", "1.50", "b", "1.5"), "same", sum(`if(a = b, "same", "other")`))
	work("a number nobody filled in", v("b", "1"), "empty", sum(`if(a = "", "empty", "there")`))
	work("a nought is filled in", v("a", "0"), "there", sum(`if(a = "", "empty", "there")`))
	work("a choice", v("size", "large", "a", "10"), "20", sum(`if(size = "large", a * 2, a)`))
	work("a choice nobody made is not that one", v("a", "10"), "10", sum(`if(size = "large", a * 2, a)`))
	work("a choice nobody made is another", v("a", "10"), "20", sum(`if(size != "large", a * 2, a)`))
	work("a box that is ticked", v("box", "yes", "a", "10"), "9", sum(`if(box, a * 0.9, a)`))
	work("a box that is not", v("a", "10"), "10", sum(`if(box, a * 0.9, a)`))
	work("not a box", v("a", "10"), "9", sum(`if(not box, a * 0.9, a)`))
	work("both", v("a", "5", "b", "6"), "yes", sum(`if(a > 1 and b > 1, "yes", "no")`))
	work("either, where one is not there", v("a", "5"), "yes", sum(`if(a > 1 or b > 1, "yes", "no")`))
	work("neither is known", v("a", "0"), "", sum(`if(a > 1 or b > 1, "yes", "no")`))
	work("both, where one is not there and one is not so", v("a", "0"), "no", sum(`if(a > 1 and b > 1, "yes", "no")`))
	work("one inside another", v("a", "7"), "middle", sum(`if(a < 5, "small", if(a < 10, "middle", "large"))`))
	work("nothing one way", v("a", "3"), "", sum(`if(a > 5, "Over", "")`))
	work("words with marks in them", v("a", "9"), "über 5 – नमस्ते <b>", sum(`if(a > 5, "über 5 – नमस्ते <b>", "")`))

	work("one works with another, exactly", v("a", "1", "b", "3"), "1", form.Field{Name: "third", Kind: form.Formula, Formula: "a / b", Decimals: &two}, sum("third * 3"))
	work("one works with the words of another", v("a", "9"), "18", form.Field{Name: "level", Kind: form.Formula, Formula: `if(a > 5, "High", "Low")`}, sum(`if(level = "High", a * 2, a)`))
	work("one works with another that came to nothing", v("a", "9"), "", form.Field{Name: "level", Kind: form.Formula, Formula: "a / b"}, sum("level + 1"))
	work("one asks whether another came to nothing", v("a", "9"), "9", form.Field{Name: "level", Kind: form.Formula, Formula: "a / b"}, sum(`if(level = "", a, level)`))

	// Numbers as they were filled in.
	say := func(name string, fl form.Field, value, en string) {
		t.Helper()
		fl.Name = "x"
		got := says(fl, value)
		if got["en"] != en {
			t.Errorf("%s is read as %q, and should be as %q", name, got["en"], en)
		}
		cases = append(cases, formulaCase{Name: name, Does: "say", Fields: []formulaField{{N: "x", K: string(fl.Kind), Unit: fl.Unit, Decimals: fl.Decimals}},
			Values: v("x", value), Says: map[string]map[string]string{"x": got}})
	}
	n := form.Number
	say("a plain number stays as it was typed", form.Field{Kind: n}, "1250.50", "1250.50")
	say("a year", form.Field{Kind: n}, "2027", "2027")
	say("pounds", form.Field{Kind: n, Unit: "£", Decimals: &two}, "1250.5", "£1,250.50")
	say("pounds less than nothing", form.Field{Kind: n, Unit: "£", Decimals: &two}, "-1250.5", "-£1,250.50")
	say("yen", form.Field{Kind: n, Unit: "¥", Decimals: &zero}, "1000000", "¥1,000,000")
	say("half a yen", form.Field{Kind: n, Unit: "¥", Decimals: &zero}, "0.5", "¥1")
	say("rupees in letters", form.Field{Kind: n, Unit: "Rs", Decimals: &zero}, "1250", "1,250\u00a0Rs")
	say("rupees by their sign", form.Field{Kind: n, Unit: "₹", Decimals: &two}, "99999.999", "₹100,000.00")
	say("kilograms", form.Field{Kind: n, Unit: "kg"}, "0.25", "0.25\u00a0kg")
	say("a percentage that was typed", form.Field{Kind: n, Unit: "%"}, "12.50", "12.5%")
	say("decimals and no unit", form.Field{Kind: n, Decimals: &two}, "1.005", "1.01")
	say("many figures", form.Field{Kind: n, Unit: "m"}, "0.123456789012345678", "0.123456789012346\u00a0m")
	say("a very large one", form.Field{Kind: n, Unit: "m"}, "2.5e21", "2.5 × 10²¹\u00a0m")
	say("a very small one", form.Field{Kind: n, Unit: "m"}, "0.00000025", "2.5 × 10⁻⁷\u00a0m")
	say("a very small one with two decimals", form.Field{Kind: n, Unit: "m", Decimals: &two}, "0.00000025", "0.00\u00a0m")
	say("less than nothing by less than is shown", form.Field{Kind: n, Unit: "m", Decimals: &two}, "-0.001", "0.00\u00a0m")
	say("nothing filled in", form.Field{Kind: n, Unit: "m", Decimals: &two}, "", "")
	say("words that are worked out", form.Field{Kind: form.Formula}, "High", "High")
	say("worked out and large", form.Field{Kind: form.Formula}, "1234567.891", "1,234,567.89")
	say("worked out and small", form.Field{Kind: form.Formula}, "0.000123456", "0.000123")
	say("worked out and just below one", form.Field{Kind: form.Formula}, "0.999999", "1")
	say("worked out and just one thousand", form.Field{Kind: form.Formula}, "1000", "1,000")
	say("worked out and below nothing", form.Field{Kind: form.Formula}, "-0.0456", "-0.0456")

	var out bytes.Buffer
	line := func(v any) string {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	out.WriteString("{\"about\":[\n")
	for i, x := range formulasAbout {
		out.WriteString(line(x) + comma(i, len(formulasAbout)))
	}
	out.WriteString("],\"cases\":[\n")
	for i, c := range cases {
		out.WriteString(line(c) + comma(i, len(cases)))
	}
	out.WriteString("]}\n")
	t.Logf("%d cases", len(cases))
	asGiven(t, formulasFile, out.Bytes())
}
