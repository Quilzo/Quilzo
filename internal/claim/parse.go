// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package claim

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// Type is how a field's value is written, and so how code reads it back out
// of the words a claim quotes.
type Type string

const (
	// TypeDate is a calendar date, written 2026-03-31.
	TypeDate Type = "date"
	// TypeCount is a whole number of things, written in digits.
	TypeCount Type = "count"
	// TypeMoney is an amount in a currency: "EUR 1250", "$ 99.5".
	TypeMoney Type = "money"
	// TypeYesNo is yes or no, as a form or a questionnaire answers it.
	TypeYesNo Type = "yes-no"
	// TypeText is words the source states.
	TypeText Type = "text"
)

// Types are the field types, in the order they are listed.
var Types = []Type{TypeDate, TypeCount, TypeMoney, TypeYesNo, TypeText}

// Valid says whether t is a field type.
func (t Type) Valid() bool {
	for _, v := range Types {
		if v == t {
			return true
		}
	}
	return false
}

func typeList() string {
	s := make([]string, len(Types))
	for i, t := range Types {
		s[i] = string(t)
	}
	return strings.Join(s, ", ")
}

// Normal is a value as its type writes it, or why it is not one: a date as
// 2026-03-31, a count in digits, money as its currency and amount, yes or
// no, text with its white space made single spaces. A value that states
// two of its type, or none, is refused: it is one value.
func Normal(t Type, value string) (string, error) {
	v := strings.Join(strings.Fields(value), " ")
	if v == "" {
		return "", errors.New("it is empty")
	}
	if t == TypeText {
		return v, nil
	}
	vs := Parse(t, v)
	switch len(vs) {
	case 0:
		return "", fmt.Errorf("%q is not a %s", plaintext.Clip(v, 60, "…"), t)
	case 1:
		return vs[0], nil
	}
	return "", fmt.Errorf("%q states more than one %s", plaintext.Clip(v, 60, "…"), t)
}

// Reproduces says whether words state a value, read as its type: the value,
// as Normal writes it, is one Parse finds in them, or, for text, the words
// hold it whatever its letters' case.
func Reproduces(t Type, words, want string) bool {
	if t == TypeText {
		w := strings.ToLower(strings.Join(strings.Fields(words), " "))
		return want != "" && strings.Contains(w, strings.ToLower(want))
	}
	for _, v := range Parse(t, words) {
		if v == want {
			return true
		}
	}
	return false
}

// Parse is every value of a type that words state, as Normal writes them,
// each once, in order. Text has no values to list; it is held by
// Reproduces.
func Parse(t Type, words string) []string {
	var vs []string
	switch t {
	case TypeDate:
		vs = dates(words)
	case TypeCount:
		vs = counts(words)
	case TypeMoney:
		vs = amounts(words)
	case TypeYesNo:
		for _, w := range strings.FieldsFunc(strings.ToLower(words), func(r rune) bool { return !unicode.IsLetter(r) }) {
			switch w {
			case "yes", "true":
				vs = append(vs, "yes")
			case "no", "false":
				vs = append(vs, "no")
			}
		}
	}
	return once(vs)
}

func once(vs []string) []string {
	seen := map[string]bool{}
	out := vs[:0]
	for _, v := range vs {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

var months = map[string]time.Month{
	"january": 1, "february": 2, "march": 3, "april": 4, "may": 5, "june": 6, "july": 7,
	"august": 8, "september": 9, "october": 10, "november": 11, "december": 12,
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "sept": 9,
	"oct": 10, "nov": 11, "dec": 12,
}

// monthAlternation lists the month names longest first, so "march" is read
// before "mar" can be.
func monthAlternation() string {
	names := make([]string, 0, len(months))
	for n := range months {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if len(names[i]) != len(names[j]) {
			return len(names[i]) > len(names[j])
		}
		return names[i] < names[j]
	})
	return strings.Join(names, "|")
}

var (
	reISODate     = regexp.MustCompile(`(\d{4})-(\d{1,2})-(\d{1,2})`)
	reDayMonth    = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?(?:\s+of)?\s+(` + monthAlternation() + `)\.?,?\s+(\d{4})\b`)
	reMonthDay    = regexp.MustCompile(`(?i)\b(` + monthAlternation() + `)\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})\b`)
	reNumericDate = regexp.MustCompile(`(\d{1,2})[/.](\d{1,2})[/.](\d{4})`)
)

// dates are the calendar dates words state. A date written 03/04/2026 is
// read only when it could not be the other way round: the third of April
// and the fourth of March are both written so, and code that guessed would
// reproduce whichever value it was handed.
func dates(words string) []string {
	type at struct {
		pos  int
		date string
	}
	var found []at
	add := func(pos, y, m, d int) {
		t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
		if y < 1000 || y > 9999 || t.Year() != y || int(t.Month()) != m || t.Day() != d {
			return
		}
		found = append(found, at{pos, t.Format("2006-01-02")})
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	for _, m := range reISODate.FindAllStringSubmatchIndex(words, -1) {
		if !digitsEnd(words, m[0], m[1]) {
			continue
		}
		add(m[0], num(words[m[2]:m[3]]), num(words[m[4]:m[5]]), num(words[m[6]:m[7]]))
	}
	for _, m := range reDayMonth.FindAllStringSubmatchIndex(words, -1) {
		add(m[0], num(words[m[6]:m[7]]), int(months[strings.ToLower(words[m[4]:m[5]])]), num(words[m[2]:m[3]]))
	}
	for _, m := range reMonthDay.FindAllStringSubmatchIndex(words, -1) {
		add(m[0], num(words[m[6]:m[7]]), int(months[strings.ToLower(words[m[2]:m[3]])]), num(words[m[4]:m[5]]))
	}
	for _, m := range reNumericDate.FindAllStringSubmatchIndex(words, -1) {
		if !digitsEnd(words, m[0], m[1]) {
			continue
		}
		a, b, y := num(words[m[2]:m[3]]), num(words[m[4]:m[5]]), num(words[m[6]:m[7]])
		switch {
		case a == b:
			add(m[0], y, a, b)
		case a > 12:
			add(m[0], y, b, a)
		case b > 12:
			add(m[0], y, a, b)
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.date
	}
	return out
}

var countWords = map[string]string{
	"zero": "0", "one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6",
	"seven": "7", "eight": "8", "nine": "9", "ten": "10", "eleven": "11", "twelve": "12",
	"thirteen": "13", "fourteen": "14", "fifteen": "15", "sixteen": "16", "seventeen": "17",
	"eighteen": "18", "nineteen": "19", "twenty": "20", "thirty": "30", "forty": "40",
	"fifty": "50", "sixty": "60", "seventy": "70", "eighty": "80", "ninety": "90",
}

var reGroupedCount = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)

// counts are the whole numbers words state, in digits or as a word up to
// twenty and the tens. A number with a decimal point is not a count, and
// neither is one inside a name ("ISO27001", "v2") or an ordinal ("5th").
func counts(words string) []string {
	var out []string
	for _, n := range numerals(words) {
		if strings.Contains(n, ".") {
			continue
		}
		if strings.Contains(n, ",") {
			if !reGroupedCount.MatchString(n) {
				continue
			}
			n = strings.ReplaceAll(n, ",", "")
		}
		out = append(out, canonicalInteger(n))
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(words), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if d, ok := countWords[w]; ok {
			out = append(out, d)
		}
	}
	return out
}

func canonicalInteger(n string) string {
	n = strings.TrimLeft(n, "0")
	if n == "" {
		return "0"
	}
	return n
}

// numerals are the runs of digits, grouping commas and points in words that
// stand on their own: not joined to a letter or digit on either side. A
// point or comma that ends a run ends a sentence or a clause.
func numerals(words string) []string {
	var out []string
	for i := 0; i < len(words); {
		r, size := utf8.DecodeRuneInString(words[i:])
		if r < '0' || r > '9' {
			i += size
			continue
		}
		j := i
		for j < len(words) && (words[j] >= '0' && words[j] <= '9' || words[j] == ',' || words[j] == '.') {
			j++
		}
		run := strings.TrimRight(words[i:j], ",.")
		end := i + len(run)
		before, _ := utf8.DecodeLastRuneInString(words[:i])
		after, _ := utf8.DecodeRuneInString(words[end:])
		standing := (i == 0 || !unicode.IsLetter(before) && !unicode.IsDigit(before)) &&
			(end == len(words) || !unicode.IsLetter(after) && !unicode.IsDigit(after))
		if standing {
			out = append(out, run)
		}
		i = j
	}
	return out
}

// currencyCodes are the ISO 4217 codes read as a currency. A list, not any
// three capitals: "SOC 2" is a report, not two of something.
var currencyCodes = []string{"AED", "AUD", "BDT", "BRL", "CAD", "CHF", "CNY", "CZK", "DKK", "EUR", "GBP",
	"HKD", "HUF", "IDR", "ILS", "INR", "JPY", "KRW", "LKR", "MXN", "MYR", "NOK", "NPR", "NZD", "PHP",
	"PKR", "PLN", "SAR", "SEK", "SGD", "THB", "TRY", "TWD", "USD", "ZAR"}

// symbols are the currency signs read, as the code each stands for where it
// stands for one. "$" and "¥" are kept as they are written: several
// currencies write each, and code that chose would reproduce a currency the
// source never named.
var symbols = map[string]string{"€": "EUR", "£": "GBP", "₹": "INR", "$": "$", "¥": "¥"}

var (
	amountPattern = `(\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?)`
	currency      = `([$€£¥₹]|\b(?:` + strings.Join(currencyCodes, "|") + `)\b)`
	reMoneyBefore = regexp.MustCompile(currency + `\s?` + amountPattern)
	reMoneyAfter  = regexp.MustCompile(amountPattern + `\s?` + currency)
)

// amounts are the sums of money words state, each as its currency and its
// amount without grouping or trailing zeros: "EUR 1250", "$ 99.5".
func amounts(words string) []string {
	type at struct {
		pos int
		v   string
	}
	var found []at
	add := func(pos int, cur, amt string) {
		if s, ok := symbols[cur]; ok {
			cur = s
		}
		amt = strings.ReplaceAll(amt, ",", "")
		if i := strings.IndexByte(amt, '.'); i >= 0 {
			amt = strings.TrimRight(amt, "0")
			amt = strings.TrimSuffix(amt, ".")
		}
		found = append(found, at{pos, cur + " " + canonicalInteger(amt[:intEnd(amt)]) + amt[intEnd(amt):]})
	}
	for _, m := range reMoneyBefore.FindAllStringSubmatchIndex(words, -1) {
		if !numberEnds(words, m[5]) {
			continue
		}
		add(m[2], words[m[2]:m[3]], words[m[4]:m[5]])
	}
	for _, m := range reMoneyAfter.FindAllStringSubmatchIndex(words, -1) {
		if !numberStarts(words, m[2]) {
			continue
		}
		add(m[2], words[m[4]:m[5]], words[m[2]:m[3]])
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.v
	}
	return out
}

func intEnd(amt string) int {
	if i := strings.IndexByte(amt, '.'); i >= 0 {
		return i
	}
	return len(amt)
}

// digitsEnd says a match is not part of a longer run of digits on either
// side, so 12026-03-31 is no date and 2026-03-31T10:00 is one.
func digitsEnd(words string, start, end int) bool {
	return (start == 0 || !isDigit(words[start-1])) && (end == len(words) || !isDigit(words[end]))
}

// numberEnds says an amount that ends at end is the whole number written:
// not followed by a digit, nor by a point or comma and a digit.
func numberEnds(words string, end int) bool {
	if end < len(words) && isDigit(words[end]) {
		return false
	}
	return !(end+1 < len(words) && (words[end] == '.' || words[end] == ',') && isDigit(words[end+1]))
}

// numberStarts says an amount that starts at start is the whole number
// written: not after a digit, nor after a digit and a point or comma.
func numberStarts(words string, start int) bool {
	if start > 0 && isDigit(words[start-1]) {
		return false
	}
	return !(start > 1 && (words[start-1] == '.' || words[start-1] == ',') && isDigit(words[start-2]))
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }
