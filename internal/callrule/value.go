// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// scalar is a value a rule compares: text, a number, or true or false.
type scalar struct {
	kind byte // 's', 'n' or 'b'
	text string
	num  *big.Rat
	yes  bool
}

func scalarOf(v any) (scalar, error) {
	switch x := v.(type) {
	case string:
		return scalar{kind: 's', text: x}, nil
	case bool:
		return scalar{kind: 'b', yes: x}, nil
	}
	if n, ok := number(v); ok {
		return scalar{kind: 'n', num: n}, nil
	}
	return scalar{}, fmt.Errorf("%s is not text, a number, or true or false", kindOf(v))
}

// same is exact: text letter for letter, numbers by value, and never one
// kind for another. "42" and 42 are two values, because which of them a far
// side takes for the other is not known here.
func (a scalar) same(b scalar) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case 's':
		return a.text == b.text
	case 'n':
		return a.num.Cmp(b.num) == 0
	}
	return a.yes == b.yes
}

func (a scalar) words() string {
	switch a.kind {
	case 's':
		return strconv.Quote(a.text)
	case 'n':
		return Decimal{a.num}.String()
	case 'b':
		return strconv.FormatBool(a.yes)
	}
	return ""
}

// folded is the value as a key is made of it. Two that differ only in
// capitals, in spaces around them, or in being text or a number are one
// key: where they go may well take them for one, and "ORD-7" after "ord-7"
// is then the second refund a rule was to stop. Counting two orders as one
// refuses a call that might have gone; the other way round lets one out.
func (a scalar) folded() string {
	switch a.kind {
	case 's':
		return strings.ToLower(strings.TrimSpace(a.text))
	case 'n':
		return Decimal{a.num}.String()
	}
	return strconv.FormatBool(a.yes)
}

// number is a JSON number exactly as it is sent: the shortest decimal that
// is that number, which is what encoding/json writes. Printed to a fixed
// number of places instead, 500.0000004 would be within a limit of 500 and
// go out as it was.
func number(v any) (*big.Rat, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, false
		}
		return new(big.Rat).SetString(strconv.FormatFloat(x, 'f', -1, 64))
	case int:
		return new(big.Rat).SetInt64(int64(x)), true
	case int64:
		return new(big.Rat).SetInt64(x), true
	case json.Number:
		// Digit for digit, so two long account numbers that are one as a
		// float64 stay two. One with an exponent is read as a float64:
		// 1e999999999 written out in full would be a gigabyte.
		if t := x.String(); len(t) <= 64 && !strings.ContainsAny(t, "eE") {
			return new(big.Rat).SetString(t)
		}
		f, err := x.Float64()
		if err != nil {
			return nil, false
		}
		return number(f)
	}
	return nil, false
}

var reTyped = lazyre.New(`^-?(0|[1-9][0-9]{0,14})(\.[0-9]{1,9})?$`)

// ParseValue reads a value as a person writes one in a form: true or false,
// a number, or text. In double quotes it is text whatever it looks like, so
// "42" is the text and 42 the number; and 007 is text, which no number is
// written as.
func ParseValue(s string) any {
	s = strings.TrimSpace(s)
	switch {
	case s == "true", s == "false":
		return s == "true"
	case len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"':
		return s[1 : len(s)-1]
	case reTyped.MatchString(s):
		return json.Number(s)
	}
	return s
}

// declared refuses a value a declaration cannot hold a call to: one of no
// kind compared here, or a number too long to be read back as it was
// written, which would then match another.
func declared(v any) error {
	s, err := scalarOf(v)
	if err != nil {
		return err
	}
	if s.kind == 'n' && new(big.Rat).Abs(s.num).Cmp(new(big.Rat).SetInt64(1<<53)) >= 0 {
		return errors.New("a number that long is not read back as it was written; where the call sends it as text, write it as text")
	}
	return nil
}

// amount is a field as a number: a JSON number, or text that is one
// written in full, as many APIs take an amount.
func amount(v any) (*big.Rat, error) {
	if n, ok := number(v); ok {
		return n, nil
	}
	if s, ok := v.(string); ok {
		// Not quoted: what a rule says of a call is told to the model as
		// this program's own words, and this text is not.
		d, err := ParseDecimal(s)
		if err != nil {
			return nil, errors.New("it is text and not a number written in full, such as 500 or 12.50")
		}
		return d.r, nil
	}
	return nil, fmt.Errorf("%s is not a number", kindOf(v))
}

// Sent is the number a call sent in the field l limits.
func (l Limit) Sent(args map[string]any) (Decimal, error) {
	v, err := Field(args, l.Field)
	if err != nil {
		return Decimal{}, err
	}
	n, err := amount(v)
	return Decimal{n}, err
}

func kindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "text"
	case bool:
		return "true or false"
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	case float64, int, int64, json.Number:
		return "a number"
	}
	return fmt.Sprintf("a %T", v)
}

// Field reads a call's argument as a rule names it: body. and a path walks
// the body, and any other name is a top-level argument of exactly that
// name. An argument literally called "body.amount" is never read for the
// body's amount, which is the one the call is about.
//
// Each step must be the only one of its spelling in any case. JSON's names
// are case-sensitive and many readers of it are not: {"amount": 1,
// "Amount": 900} is one amount here and may be the other where it goes.
func Field(args map[string]any, name string) (any, error) {
	path := []string{name}
	if in, ok := strings.CutPrefix(name, "body."); ok {
		path = append([]string{"body"}, strings.Split(in, ".")...)
	}
	return walk(args, path, name)
}

// output reads a field of what a call answered, which must be a JSON
// object.
func output(answer, name string) (any, error) {
	var v any
	dec := json.NewDecoder(strings.NewReader(answer))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, fmt.Errorf("its answer is not JSON, so there is no %s to read", name)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("its answer is %s and not an object, so there is no %s to read", kindOf(v), name)
	}
	return walk(m, strings.Split(name, "."), name)
}

func walk(m map[string]any, path []string, name string) (any, error) {
	var cur any = m
	for _, step := range path {
		at, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("there is no %s", name)
		}
		found := 0
		for k := range at {
			if strings.EqualFold(k, step) {
				found++
			}
		}
		if found > 1 {
			return nil, fmt.Errorf("%s is there twice, in capitals and not", name)
		}
		v, ok := at[step]
		if !ok {
			return nil, fmt.Errorf("there is no %s", name)
		}
		cur = v
	}
	if cur == nil {
		return nil, fmt.Errorf("%s is empty", name)
	}
	return cur, nil
}
