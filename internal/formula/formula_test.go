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
		"price": Read("12.5"), "quantity": Read("4"), "zero": Read("0"), "tenth": Read("0.1"),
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
		"price / 3":                      "4.166666666666667",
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
		"1e90 * 1e90":                                     "",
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
		n, want string
		dec     int
	}{{"1.005", "1.01", 2}, {"2.675", "2.68", 2}, {"-1.005", "-1.01", 2}, {"1234567", "1234567", -1}, {"100", "100", -1},
		{"100", "100.00", 2}, {"-0.001", "0.00", 2}, {"0", "0", -1}, {"6.02e23", "6.02e+23", -1}, {"1.5e-9", "1.5e-09", -1},
		{"0.5", "1", 0}, {"12345678901234567.89", "12345678901234567.89", 2}, {"12345678901234567.89", "12345678901234567.89", -1}} {
		if got := Text(Read(x.n).N, x.dec); got != x.want {
			t.Errorf("%v with %d decimals is %q, not %q", x.n, x.dec, got, x.want)
		}
	}
	if got := Text(Near(0.1+0.2), -1); got != "0.3" {
		t.Errorf("a computer's 0.1 + 0.2 is %q", got)
	}
	for _, s := range []string{"", "nan", "inf", "-Infinity", "1/3", "1e999", "ten"} {
		if v := Read(s); v.Kind != Nothing {
			t.Errorf("%q is read as %v", s, v.N)
		}
	}
	// And at once, whatever was typed.
	for _, s := range []string{"1e-999999999", "0e999999999", "0." + strings.Repeat("1", 5000), "1e-300"} {
		if v := Read(s); v.Kind != Number || v.N.Denom().BitLen() > maxBits {
			t.Errorf("%.20q is read as %v", s, v.Kind)
		}
	}
}

// Money and days come to what they do on paper.
func TestAFormulaIsExact(t *testing.T) {
	for src, want := range map[string]string{
		"0.1 + 0.2 - 0.3": "0",
		`if(1000000.10 - 1000000 = 0.1, "Same", "Not")`: "Same",
		`if(0.3 - sum(0.1, 0.2) = 0, "Paid", "Due")`:    "Paid",
		"1 / 3 * 3":                        "1",
		"1 / 3 + 1 / 3 + 1 / 3":            "1",
		"round(1.15 * 100) / 100":          "1.15",
		"round(0.285, 2)":                  "0.29",
		"9007199254740993 + 0":             "9007199254740993",
		"4.35 * 100":                       "435",
		`days("0206-05-01", "2026-05-01")`: "664742",
		`days("2026-05-01", "0206-05-01")`: "-664742",
		`days("2024-02-28", "2024-03-01")`: "2",
		`days("2026-03-28", "2026-03-30")`: "2",
		"1e90 * 1e50 / 1e90 / 1e50":        "1",
		"1e-200 * 1e-200":                  "0",
		"1 / (1e-200 * 1e-200)":            "",
	} {
		f, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		if got := said(f.Work(nil, today)); got != want {
			t.Errorf("%s comes to %q, not %q", src, got, want)
		}
	}
	// The largest there may be ends at once, and grows no further.
	f, err := Parse("n" + strings.Repeat("*n", 74))
	if err != nil {
		t.Fatal(err)
	}
	n := Read("1.0000000000000001")
	for range 12 {
		n = f.Work(func(string) Value { return n }, today)
		if n.Kind == Number && n.N.Num().BitLen() > maxBits {
			t.Fatalf("it has %d bits", n.N.Num().BitLen())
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
					return Num(Near(n))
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
