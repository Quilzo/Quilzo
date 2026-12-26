// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package formula

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

var (
	today = time.Date(2026, 6, 10, 15, 0, 0, 0, time.UTC)
	kinds = map[string]Field{
		"price": {Kind: Number}, "quantity": {Kind: Number}, "zero": {Kind: Number}, "empty": {Kind: Number}, "tenth": {Kind: Number},
		"due": {Kind: Day}, "sent": {Kind: Day}, "never": {Kind: Day},
		"status": {Kind: Words, Choices: []string{"To do", "Done"}}, "unset": {Kind: Words, Choices: []string{"To do", "Done"}},
		"ok": {Kind: Truth}, "no": {Kind: Truth},
	}
	says = map[string]Value{
		"price": Num(12.5), "quantity": Num(4), "zero": Num(0), "tenth": Num(0.1),
		"due":    {Kind: Day, D: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)},
		"sent":   {Kind: Day, D: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)},
		"status": {Kind: Words, S: "Done"}, "ok": {Kind: Truth, T: true}, "no": {Kind: Truth},
	}
)

func known(n string) (Field, bool) { f, ok := kinds[n]; return f, ok }

func said(v Value) string {
	if v.Kind == Number {
		return Text(v.N, -1)
	}
	return v.S
}

func TestWhatAFormulaComesTo(t *testing.T) {
	for src, want := range map[string]string{
		"price * quantity":               "50",
		"1 + 2 * 3 - 4 / 2":              "5",
		"(1 + 2) * 3":                    "9",
		"10 - 3 - 2":                     "5",
		"-price + 2":                     "-10.5",
		"2 * -3":                         "-6",
		"tenth * 3":                      "0.3",
		"price / 3":                      "4.16666666666667",
		"round(price / 3, 2)":            "4.17",
		"round(1.005, 2)":                "1.01",
		"round(-2.5)":                    "-3",
		"abs(-7)":                        "7",
		"min(price, quantity, 9)":        "4",
		"MAX(price, quantity)":           "12.5",
		"6.02e2 + 1":                     "603",
		"price × quantity ÷ 2 − 1":       "24",
		"days(sent, due)":                "92",
		"days(due, today())":             "9",
		`days("2026-05-31", due)`:        "1",
		`if(price >= 10, "High", "Low")`: "High",
		`if(price > 10 and quantity > 10, "High", "Low")`: "Low",
		`if(price > 10 or quantity > 10, "High", "Low")`:  "High",
		`if(not (price > 10), 1, 2)`:                      "2",
		`if(status = "Done", 1, 0)`:                       "1",
		`if(status = “To do”, 1, 0)`:                      "0",
		`if(due < today(), "Overdue", "On time")`:         "Overdue",
		`if(due > "2026-05-01", 1, 0)`:                    "1",
		`if(ok, price, 0)`:                                "12.5",
		`if(no, price, 0)`:                                "0",
		`if(tenth + 0.2 = 0.3, "Same", "Not the same")`:   "Same",
		`if(price > 100, "A", if(price > 10, "B", "C"))`:  "B",
		`if(price > 100, price, "")`:                      "",
		`if(price <> 1, status, "Other")`:                 "Done",
		`if(empty = "", "Not filled in", "Filled in")`:    "Not filled in",
		`if(price = "", "Not filled in", "Filled in")`:    "Filled in",
		`if(unset != "Done", "Open", "Closed")`:           "Open",
		`if(never = "", "No date", "Dated")`:              "No date",
		"price / zero":                                    "",
		"zero / zero":                                     "",
		"1 + price / zero":                                "",
		"if(price / zero > 1, 1, 0)":                      "",
		"price * empty":                                   "",
		"price + empty":                                   "",
		"sum(price, empty, 1)":                            "13.5",
		"average(price, empty, 7.5)":                      "10",
		"min(empty, 3)":                                   "3",
		"sum(empty)":                                      "",
		"days(never, today())":                            "",
		`if(never < today(), 1, 0)`:                       "",
		`if(empty > 1, 1, 0)`:                             "",
		`if(empty > 1 or price > 1, 1, 0)`:                "1",
		`if(empty > 1 and price > 100, 1, 0)`:             "0",
		"1e300 * 1e300":                                   "",
		"price ":                                          "12.5",
	} {
		f, err := Parse(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if _, err := f.Check(known); err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if got := said(f.Work(func(n string) Value { return says[n] }, today)); got != want {
			t.Errorf("%s comes to %q, not %q", src, got, want)
		}
	}
}

// Each says in plain words what is wrong, for whoever wrote it to put right.
func TestAFormulaThatCannotWorkSaysWhy(t *testing.T) {
	for src, why := range map[string]string{
		"":                              "it is empty",
		"price *":                       "the end is where a number, a field or a bracket should be",
		"price quantity":                `"quantity" is where the formula should have ended`,
		"(price + 1":                    "opened and not closed",
		"price + 1)":                    `")" is where the formula should have ended`,
		"cost * 2":                      "it names cost, which is not a field it can use",
		"sqrt(price)":                   "there is no function called sqrt; there are if, sum",
		"price; quantity":               `";" means nothing in a formula`,
		"price.quantity":                "is not a number",
		`if(status = "Dome", 1, 0)`:     `status is never "Dome"; it is To do, Done`,
		`if(price > 1, "High", 2)`:      "both must be the same kind",
		"if(price, 1, 0)":               "if begins with a comparison",
		"if(price > 1)":                 "if is written if(condition, value, otherwise)",
		"price > 1":                     "it comes to a yes or no",
		"today()":                       "it comes to a day",
		"due + 1":                       "+ works with numbers, and due is a day",
		"status * 2":                    "* works with numbers, and status is words",
		`price = "ten"`:                 "it compares price, which is a number",
		`if(status > "Done", 1, 0)`:     "words are compared by = or !=",
		`if(price > "", 1, 0)`:          "nobody filled in",
		"if(1 < price < 20, 1, 0)":      "compares three things at once",
		"days(price, due)":              "days works with two dates",
		`"open`:                         "do not end with one",
		`""`:                            "it always comes to nothing",
		"round(price, quantity)":        "a whole number from 0 to 10",
		"round(price, 99)":              "a whole number from 0 to 10",
		"min()":                         "min is written min(a, b, …)",
		"and":                           "is where a number, a field or a bracket should be",
		strings.Repeat("1+", 300) + "1": "the most is 500",
		strings.Repeat("1+", 100) + "1": "more than 150 parts",
		strings.Repeat("(", 40) + "1" + strings.Repeat(")", 40):    "are inside one another",
		strings.Repeat("-", 100) + "1":                             "are inside one another",
		strings.Repeat("not ", 90) + "ok":                          "are inside one another",
		strings.Repeat("abs(", 60) + "1" + strings.Repeat(")", 60): "are inside one another",
	} {
		f, err := Parse(src)
		if err == nil {
			_, err = f.Check(known)
		}
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%.40s: %v, and not %q", src, err, why)
		}
	}
}

// What a formula in words may come to is known before it is ever worked out,
// so a chart can be drawn by it.
func TestAFormulaInWordsHasChoices(t *testing.T) {
	f, err := Parse(`if(price > 100, "High", if(price > 10, "Middle", status))`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Check(known)
	if err != nil || strings.Join(got.Choices, "|") != "High|Middle|To do|Done" {
		t.Errorf("%v %v", got, err)
	}
	if strings.Join(f.Fields(), " ") != "price status" {
		t.Errorf("it names %v", f.Fields())
	}
}

func TestANumberIsWrittenAsAPersonWouldRoundIt(t *testing.T) {
	for _, x := range []struct {
		n    float64
		dec  int
		want string
	}{{1.005, 2, "1.01"}, {2.675, 2, "2.68"}, {-1.005, 2, "-1.01"}, {0.1 + 0.2, -1, "0.3"}, {1234567, -1, "1234567"}, {100, -1, "100"},
		{100, 2, "100.00"}, {-0.001, 2, "0.00"}, {0, -1, "0"}, {1e15, 2, "1e+15"}, {6.02e23, -1, "6.02e+23"}, {1.5e-9, -1, "1.5e-09"},
		{0.5, 0, "1"}, {math.NaN(), 2, ""}, {math.Inf(1), -1, ""}} {
		if got := Text(x.n, x.dec); got != x.want {
			t.Errorf("%v with %d decimals is %q, not %q", x.n, x.dec, got, x.want)
		}
	}
}

// Whatever is written, a formula is read or refused, and one that is read
// comes to a number that can be written or to some of the words it said it
// would, whatever the record holds.
func FuzzFormula(f *testing.F) {
	for _, s := range []string{"price * quantity", `if(price > 10 and not ok, "High", status)`, "round(-price / zero, 2)", `days("2026-01-01", due)`,
		`if(due != "", sum(empty, 1), "")`, "((((", "1e", "“", "not not not ok", "min(1,,2)", "\xff", "a<b<c", strings.Repeat("if(ok,", 30)} {
		f.Add(s, 1.5, "2026-06-01")
	}
	f.Fuzz(func(t *testing.T, src string, n float64, day string) {
		fo, err := Parse(src)
		if err != nil {
			if err.Error() == "" {
				t.Error("refused with nothing said")
			}
			return
		}
		gives, err := fo.Check(known)
		if err != nil {
			return
		}
		for _, filled := range []bool{true, false} {
			v := fo.Work(func(name string) Value {
				if !filled {
					return Value{}
				}
				switch k := kinds[name]; k.Kind {
				case Number:
					return Num(n)
				case Day:
					if d, err := time.Parse(time.DateOnly, day); err == nil {
						return Value{Kind: Day, D: d}
					}
					return Value{}
				case Words:
					return Value{Kind: Words, S: k.Choices[0]}
				case Truth:
					return Value{Kind: Truth, T: n > 0}
				}
				t.Errorf("%q asks for %q, which Check let by", src, name)
				return Value{}
			}, today)
			switch v.Kind {
			case Nothing:
			case Number:
				if x, err := strconv.ParseFloat(Text(v.N, -1), 64); gives.Kind != Number || err != nil || math.IsInf(x, 0) || math.IsNaN(x) {
					t.Errorf("%q comes to %v (%q), and gives %v", src, v, Text(v.N, -1), gives)
				}
			case Words:
				ok := false
				for _, c := range gives.Choices {
					ok = ok || c == v.S
				}
				if !ok {
					t.Errorf("%q comes to %q, which is none of %q", src, v.S, gives.Choices)
				}
			default:
				t.Errorf("%q comes to %v", src, v)
			}
		}
	})
}
