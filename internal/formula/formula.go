// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package formula works out a value from the other fields of one record: a
// price times a quantity, the days between two dates, "High" when a score is
// over fifteen.
//
// # What it can say, and why no more
//
// Numbers, words in quotes, the names of the record's fields, + - * / and
// brackets, comparisons, and a closed list of functions (Functions). There is
// no loop, no name that is not a field of the record, no way to read another
// record, a file or an address, and nothing that a formula changes. It is
// read once into a tree of at most MaxParts parts, MaxDepth deep, and working
// it out visits each part at most once, so what one costs is known before it
// is ever run.
//
// # A value that is not there
//
// A field nobody filled in is not zero. What is added, multiplied or compared
// with one is not there either, and is shown as nothing, as is anything
// divided by zero: a wrong number in a report is worse than a gap in one. To
// add up what may be left empty there is sum(a, b, c), which, like average,
// min and max, goes by those that are there.
//
// # Numbers are exact
//
// They are kept as fractions of whole numbers and not as a computer's usual
// ones, in which 0.1 + 0.2 is a little more than 0.3 and what is left of a
// bill that was paid in full is not quite nothing. A third three times is one.
// Only a number of more than some hundred and fifty figures is cut to the
// nearest that a computer's usual ones have, so none grows without end.
package formula

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limits. A formula over one of them is refused when it is declared.
const (
	// MaxLength is the longest a formula is, in bytes.
	MaxLength = 500
	// MaxParts is how many numbers, names, signs and functions it has.
	MaxParts = 150
	// MaxDepth is how many of them are inside one another.
	MaxDepth = 24
	// MaxDecimals is the most decimals round, or a field, may ask for.
	MaxDecimals = 10
)

// Kind is what a value is.
type Kind int

// The kinds. A formula gives a Number or Words; the others are what a field
// may be, and what if and the comparisons work with.
const (
	Nothing Kind = iota
	Number
	Words
	Day
	Truth
)

func (k Kind) String() string {
	return [...]string{"nothing", "a number", "words", "a day", "a yes or no"}[k]
}

// Field is a field a formula may name.
type Field struct {
	Kind Kind
	// Choices are what a field of Words may say, and what a formula that
	// gives words may give.
	Choices []string
}

// Value is what a formula, or a field of the record, comes to. Its kind is
// Nothing when there is none.
type Value struct {
	Kind Kind
	N    *big.Rat // never changed once it is here
	S    string
	D    time.Time
	T    bool
}

// maxBits is how long either half of a fraction may be. A longer one is cut,
// and is then nothing past a one with a hundred noughts, and nought as far the
// other way, so what the next sign costs has an end too.
const (
	maxBits = 512
	huge    = 1e100
)

// Num is a number, or nothing when it is too large to be one.
func Num(n *big.Rat) Value {
	if n.Num().BitLen() > maxBits || n.Denom().BitLen() > maxBits {
		x, _ := n.Float64()
		if math.Abs(x) > huge {
			return Value{}
		}
		if math.Abs(x) < 1/huge {
			x = 0
		}
		n = new(big.Rat).SetFloat64(x)
	}
	return Value{Kind: Number, N: n}
}

// Read is a number as somebody typed it, exactly, and nothing when it is not
// one.
func Read(s string) Value {
	s = strings.TrimSpace(s)
	x, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(x, 0) || math.IsNaN(x) {
		return Value{}
	}
	if x == 0 {
		return Num(new(big.Rat)) // however many noughts it was written with
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return Value{}
	}
	return Num(n)
}

// Near is a number a computer worked out in its usual way, by the fifteen
// figures it is sure of.
func Near(x float64) *big.Rat {
	n, ok := new(big.Rat).SetString(strconv.FormatFloat(x, 'e', 14, 64))
	if !ok {
		return new(big.Rat)
	}
	return n
}

// Functions are the functions there are, each with how it is written, for
// whoever writes one.
var Functions = []struct{ Name, Use string }{
	{"if", "if(condition, value, otherwise)"},
	{"sum", "sum(a, b, …), of those that are filled in"},
	{"average", "average(a, b, …), of those that are filled in"},
	{"min", "min(a, b, …)"},
	{"max", "max(a, b, …)"},
	{"round", "round(number, decimals)"},
	{"abs", "abs(number)"},
	{"days", "days(from, to), the days from one date to another"},
	{"today", "today(), the day it is"},
}

func functionNames() string {
	var out []string
	for _, f := range Functions {
		out = append(out, f.Name)
	}
	return strings.Join(out, ", ")
}

// Formula is one, read. It is not changed by being worked out, so one may be
// worked out by several at once.
type Formula struct {
	root   *part
	fields []string
}

// Fields are the names in it, each once, in the order they are met.
func (f *Formula) Fields() []string { return slices.Clone(f.fields) }

// part is a number, words, a field, a sign or a function.
type part struct {
	op   string // "number", "words", "field", a sign, or a function's name
	n    *big.Rat
	s    string
	args []*part
}

// -- reading one -----------------------------------------------------------

type token struct {
	kind string // "number", "words", "name", "sign" or "end"
	s    string
	n    *big.Rat
}

func (t token) words() string {
	switch t.kind {
	case "end":
		return "the end"
	case "words":
		return "the words in quotes " + strconv.Quote(t.s)
	}
	return strconv.Quote(t.s)
}

var signs = []string{"<=", ">=", "<>", "!=", "==", "+", "-", "*", "/", "(", ")", ",", "<", ">", "=", "≤", "≥", "≠", "×", "÷", "−"}

// written are signs that are also written another way, by hand or by a word
// processor.
var written = map[string]string{"==": "=", "<>": "!=", "≤": "<=", "≥": ">=", "≠": "!=", "×": "*", "÷": "/", "−": "-"}

// quotes are how words are begun, with what ends them.
var quotes = map[string]string{`"`: `"`, "'": "'", "“": "”", "‘": "’"}

func opened(s string) (string, string, bool) {
	for from, to := range quotes {
		if strings.HasPrefix(s, from) {
			return from, to, true
		}
	}
	return "", "", false
}

func split(src string) ([]token, error) {
	var out []token
	for i := 0; i < len(src); {
		c := src[i]
		if from, to, ok := opened(src[i:]); ok {
			said, _, ended := strings.Cut(src[i+len(from):], to)
			if !ended {
				return nil, errors.New("some words begin with a quote and do not end with one")
			}
			out, i = append(out, token{kind: "words", s: said}), i+len(from)+len(said)+len(to)
			continue
		}
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9' || c == '.':
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.') {
				j++
			}
			// 6.02e23, and not the start of a name.
			if j < len(src) && (src[j] == 'e' || src[j] == 'E') {
				k := j + 1
				if k < len(src) && (src[k] == '+' || src[k] == '-') {
					k++
				}
				if k < len(src) && src[k] >= '0' && src[k] <= '9' {
					for j = k; j < len(src) && src[j] >= '0' && src[j] <= '9'; {
						j++
					}
				}
			}
			n := Read(src[i:j])
			if n.Kind != Number {
				return nil, fmt.Errorf("%q is not a number a formula can use", src[i:j])
			}
			out, i = append(out, token{"number", src[i:j], n.N}), j
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_':
			j := i
			for j < len(src) && (src[j] >= 'a' && src[j] <= 'z' || src[j] >= 'A' && src[j] <= 'Z' ||
				src[j] >= '0' && src[j] <= '9' || src[j] == '_') {
				j++
			}
			out, i = append(out, token{kind: "name", s: src[i:j]}), j
		default:
			at := slices.IndexFunc(signs, func(s string) bool { return strings.HasPrefix(src[i:], s) })
			if at < 0 {
				r := []rune(src[i:])[0]
				return nil, fmt.Errorf("%q means nothing in a formula; it has numbers, fields, words in quotes, "+
					"+ - * / ( ) and comparisons", string(r))
			}
			s := signs[at]
			i += len(s)
			if as, ok := written[s]; ok {
				s = as
			}
			out = append(out, token{kind: "sign", s: s})
		}
	}
	return append(out, token{kind: "end"}), nil
}

type reader struct {
	toks          []token
	at            int
	parts, inside int
	fields        []string
}

func (r *reader) next() token { return r.toks[r.at] }

func (r *reader) is(kind, s string) bool {
	t := r.next()
	return t.kind == kind && strings.EqualFold(t.s, s)
}

func (r *reader) take(kind, s string) bool {
	if r.is(kind, s) {
		r.at++
		return true
	}
	return false
}

func (r *reader) make(p *part) (*part, error) {
	if r.parts++; r.parts > MaxParts {
		return nil, fmt.Errorf("it has more than %d parts; work some of it out in a field of its own", MaxParts)
	}
	return p, nil
}

// deeper reads something inside something else, no more than MaxDepth down.
func (r *reader) deeper(read func() (*part, error)) (*part, error) {
	if r.inside++; r.inside > MaxDepth {
		return nil, fmt.Errorf("more than %d of its brackets and signs are inside one another", MaxDepth)
	}
	defer func() { r.inside-- }()
	return read()
}

// cached are the formulas read before: the same few are worked out for every
// record of every page.
var cached = struct {
	sync.Mutex
	m map[string]*Formula
}{m: map[string]*Formula{}}

// Parse reads a formula. What it names is not known here: see Check.
func Parse(src string) (*Formula, error) {
	if len(src) > MaxLength {
		return nil, fmt.Errorf("it is %d characters long; the most is %d", len(src), MaxLength)
	}
	cached.Lock()
	f := cached.m[src]
	cached.Unlock()
	if f != nil {
		return f, nil
	}
	if strings.TrimSpace(src) == "" {
		return nil, errors.New("it is empty; write what it comes to, such as price * quantity")
	}
	toks, err := split(src)
	if err != nil {
		return nil, err
	}
	r := &reader{toks: toks}
	root, err := r.either()
	if err != nil {
		return nil, err
	}
	if t := r.next(); t.kind != "end" {
		return nil, fmt.Errorf("%s is where the formula should have ended or gone on with a sign such as +", t.words())
	}
	f = &Formula{root: root, fields: r.fields}
	cached.Lock()
	defer cached.Unlock()
	if len(cached.m) >= 512 {
		clear(cached.m)
	}
	cached.m[src] = f
	return f, nil
}

func (r *reader) joined(sign string, read func() (*part, error)) (*part, error) {
	left, err := read()
	for err == nil && r.take("name", sign) {
		var right *part
		if right, err = read(); err == nil {
			left, err = r.make(&part{op: sign, args: []*part{left, right}})
		}
	}
	return left, err
}

func (r *reader) either() (*part, error) { return r.joined("or", r.both) }
func (r *reader) both() (*part, error)   { return r.joined("and", r.not) }

func (r *reader) not() (*part, error) {
	if !r.take("name", "not") {
		return r.compared()
	}
	x, err := r.deeper(r.not)
	if err != nil {
		return nil, err
	}
	return r.make(&part{op: "not", args: []*part{x}})
}

func (r *reader) compared() (*part, error) {
	left, err := r.added()
	if err != nil {
		return nil, err
	}
	t := r.next()
	if t.kind != "sign" || !slices.Contains([]string{"=", "!=", "<", "<=", ">", ">="}, t.s) {
		return left, nil
	}
	r.at++
	right, err := r.added()
	if err != nil {
		return nil, err
	}
	if t := r.next(); t.kind == "sign" && strings.ContainsAny(t.s, "=<>") {
		return nil, errors.New("it compares three things at once; say it as two, such as a < b and b < c")
	}
	return r.make(&part{op: t.s, args: []*part{left, right}})
}

func (r *reader) run(signs string, read func() (*part, error)) (*part, error) {
	left, err := read()
	for err == nil {
		t := r.next()
		if t.kind != "sign" || !strings.Contains(signs, t.s) {
			break
		}
		r.at++
		var right *part
		if right, err = read(); err == nil {
			left, err = r.make(&part{op: t.s, args: []*part{left, right}})
		}
	}
	return left, err
}

func (r *reader) added() (*part, error)      { return r.run("+-", r.multiplied) }
func (r *reader) multiplied() (*part, error) { return r.run("*/", r.signed) }

func (r *reader) signed() (*part, error) {
	if r.take("sign", "+") {
		return r.deeper(r.signed)
	}
	if !r.take("sign", "-") {
		return r.one()
	}
	x, err := r.deeper(r.signed)
	if err != nil {
		return nil, err
	}
	return r.make(&part{op: "minus", args: []*part{x}})
}

func (r *reader) one() (*part, error) {
	t := r.next()
	r.at++
	switch t.kind {
	case "number":
		return r.make(&part{op: "number", n: t.n})
	case "words":
		return r.make(&part{op: "words", s: t.s})
	case "name":
		low := strings.ToLower(t.s)
		if r.is("sign", "(") {
			if !slices.ContainsFunc(Functions, func(f struct{ Name, Use string }) bool { return f.Name == low }) {
				return nil, fmt.Errorf("there is no function called %s; there are %s", t.s, functionNames())
			}
			return r.call(low)
		}
		if low == "and" || low == "or" || low == "not" {
			return nil, fmt.Errorf("%q is where a number, a field or a bracket should be", t.s)
		}
		if !slices.Contains(r.fields, t.s) {
			r.fields = append(r.fields, t.s)
		}
		return r.make(&part{op: "field", s: t.s})
	case "sign":
		if t.s != "(" {
			break
		}
		x, err := r.deeper(r.either)
		if err != nil {
			return nil, err
		}
		if !r.take("sign", ")") {
			return nil, fmt.Errorf("a bracket is opened and not closed; %s is where it should close", r.next().words())
		}
		return x, nil
	}
	if t.kind == "end" {
		r.at--
	}
	return nil, fmt.Errorf("%s is where a number, a field or a bracket should be", t.words())
}

// takes is how many values each function works with: at least, and at most.
var takes = map[string][2]int{"if": {3, 3}, "sum": {1, 20}, "average": {1, 20}, "min": {1, 20}, "max": {1, 20},
	"round": {1, 2}, "abs": {1, 1}, "days": {2, 2}, "today": {0, 0}}

func (r *reader) call(name string) (*part, error) {
	r.at++ // the bracket
	p := &part{op: name}
	for !r.take("sign", ")") {
		if len(p.args) > 0 && !r.take("sign", ",") {
			return nil, fmt.Errorf("%s is where %s should have a comma or its closing bracket", r.next().words(), name)
		}
		x, err := r.deeper(r.either)
		if err != nil {
			return nil, err
		}
		p.args = append(p.args, x)
	}
	if n := takes[name]; len(p.args) < n[0] || len(p.args) > n[1] {
		at := slices.IndexFunc(Functions, func(f struct{ Name, Use string }) bool { return f.Name == name })
		return nil, fmt.Errorf("%s is written %s", name, Functions[at].Use)
	}
	return r.make(p)
}

// -- checking one ----------------------------------------------------------

// Check holds a formula to the fields there are, and answers what it gives: a
// number, or one of some words. field answers what a name is, and false for
// one there is not.
func (f *Formula) Check(field func(name string) (Field, bool)) (Field, error) {
	got, err := f.root.check(field)
	if err != nil {
		return got, err
	}
	switch got.Kind {
	case Number:
		return got, nil
	case Words:
		if len(got.Choices) == 0 {
			return got, errors.New("it always comes to nothing")
		}
		return got, nil
	case Day:
		return got, errors.New("it comes to a day; it must come to a number or to words. The days between two are days(from, to)")
	case Truth:
		return got, errors.New(`it comes to a yes or no; say what to show, such as if(cost > budget, "Over", "Within")`)
	}
	return got, errors.New("it always comes to nothing")
}

func (p *part) check(field func(string) (Field, bool)) (Field, error) {
	number, truth := Field{Kind: Number}, Field{Kind: Truth}
	var got []Field
	for _, a := range p.args {
		x, err := a.check(field)
		if err != nil {
			return Field{}, err
		}
		got = append(got, x)
	}
	numbers := func(from int) error {
		for i, x := range got[from:] {
			if x.Kind != Number {
				return fmt.Errorf("%s works with numbers, and %s is %s", p.name(), p.args[from+i].name(), x.Kind)
			}
		}
		return nil
	}
	switch p.op {
	case "number":
		return number, nil
	case "words":
		if p.s == "" {
			return Field{Kind: Nothing}, nil
		}
		return Field{Kind: Words, Choices: []string{p.s}}, nil
	case "field":
		x, ok := field(p.s)
		if !ok {
			return x, fmt.Errorf("it names %s, which is not a field it can use", p.s)
		}
		return x, nil
	case "+", "-", "*", "/", "minus", "sum", "average", "min", "max", "abs":
		return number, numbers(0)
	case "round":
		if len(p.args) == 2 && (p.args[1].op != "number" || !p.args[1].n.IsInt() || p.args[1].n.Cmp(big.NewRat(MaxDecimals, 1)) > 0) {
			return number, fmt.Errorf("round takes how many decimals to keep, a whole number from 0 to %d", MaxDecimals)
		}
		return number, numbers(0)
	case "and", "or", "not":
		for i, x := range got {
			if x.Kind != Truth {
				return truth, fmt.Errorf("%q joins comparisons, and %s is %s", p.op, p.args[i].name(), x.Kind)
			}
		}
		return truth, nil
	case "today":
		return Field{Kind: Day}, nil
	case "days":
		for i, x := range got {
			if x.Kind != Day && p.args[i].day().IsZero() {
				return number, fmt.Errorf("days works with two dates, and %s is %s", p.args[i].name(), x.Kind)
			}
		}
		return number, nil
	case "if":
		if got[0].Kind != Truth {
			return Field{}, fmt.Errorf("if begins with a comparison, such as cost > 100, and %s is %s", p.args[0].name(), got[0].Kind)
		}
		return p.checkEither(got[1], got[2])
	}
	return truth, p.checkCompared(got[0], got[1])
}

// checkEither is what an if gives: what both of its values are, where either
// may be nothing.
func (p *part) checkEither(yes, no Field) (Field, error) {
	switch {
	case yes.Kind == Nothing:
		return no, nil
	case no.Kind == Nothing:
		return yes, nil
	case yes.Kind != no.Kind:
		return yes, fmt.Errorf("if gives %s one way and %s the other; both must be the same kind", yes.Kind, no.Kind)
	case yes.Kind == Truth:
		return yes, errors.New("if gives a yes or no; join comparisons with and, or and not")
	}
	out := Field{Kind: yes.Kind, Choices: slices.Clone(yes.Choices)}
	for _, c := range no.Choices {
		if !slices.Contains(out.Choices, c) {
			out.Choices = append(out.Choices, c)
		}
	}
	return out, nil
}

func (p *part) checkCompared(a, b Field) error {
	same := p.op == "=" || p.op == "!="
	switch {
	case a.Kind == Truth || b.Kind == Truth:
		return errors.New("a yes or no is not compared with anything; use it as it is, or with not")
	case a.Kind == Day && !p.args[1].day().IsZero(), b.Kind == Day && !p.args[0].day().IsZero():
		return nil
	case a.Kind == Nothing || b.Kind == Nothing:
		if !same {
			return errors.New(`"" is a field nobody filled in: compare with it by = or !=`)
		}
		return nil
	case a.Kind != b.Kind:
		return fmt.Errorf("it compares %s, which is %s, with %s, which is %s", p.args[0].name(), a.Kind, p.args[1].name(), b.Kind)
	case a.Kind == Words && !same:
		return errors.New("words are compared by = or !=")
	case a.Kind == Words:
		// A choice compared with something nobody can choose is never so,
		// which is a slip and not a comparison.
		for i, side := range []Field{a, b} {
			other, says := []Field{b, a}[i], p.args[1-i]
			if says.op == "words" && p.args[i].op != "words" && !slices.Contains(side.Choices, says.s) {
				return fmt.Errorf("%s is never %q; it is %s", p.args[i].name(), other.Choices[0], strings.Join(side.Choices, ", "))
			}
		}
	}
	return nil
}

// day is the day that words in quotes name, as 2026-05-31, and no day when
// they do not.
func (p *part) day() time.Time {
	if p.op != "words" {
		return time.Time{}
	}
	t, err := time.Parse(time.DateOnly, p.s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// name is a part as an error calls it.
func (p *part) name() string {
	switch p.op {
	case "number":
		return Text(p.n, -1)
	case "words":
		return strconv.Quote(p.s)
	case "field":
		return p.s
	case "minus":
		return "-"
	}
	return p.op
}

// -- working one out -------------------------------------------------------

// Work is what a formula comes to for one record. field answers what each of
// its names says there, of the kind Check was told; today is the day it is.
func (f *Formula) Work(field func(name string) Value, today time.Time) Value {
	v := f.root.work(field, today)
	if v.Kind != Number && v.Kind != Words {
		return Value{}
	}
	return v
}

func (p *part) work(field func(string) Value, today time.Time) Value {
	get := func(i int) Value { return p.args[i].work(field, today) }
	switch p.op {
	case "number":
		return Num(p.n)
	case "words":
		if p.s == "" {
			return Value{}
		}
		return Value{Kind: Words, S: p.s}
	case "field":
		return field(p.s)
	case "today":
		return Value{Kind: Day, D: dayOf(today)}
	case "minus", "abs", "round":
		x := get(0)
		if x.Kind != Number {
			return Value{}
		}
		switch {
		case p.op == "minus":
			return Num(new(big.Rat).Neg(x.N))
		case p.op == "abs":
			return Num(new(big.Rat).Abs(x.N))
		case len(p.args) == 2:
			return Num(Round(x.N, int(p.args[1].n.Num().Int64())))
		}
		return Num(Round(x.N, 0))
	case "+", "-", "*", "/":
		a, b := get(0), get(1)
		if a.Kind != Number || b.Kind != Number {
			return Value{}
		}
		n := new(big.Rat)
		switch {
		case p.op == "+":
			n.Add(a.N, b.N)
		case p.op == "-":
			n.Sub(a.N, b.N)
		case p.op == "*":
			n.Mul(a.N, b.N)
		case b.N.Sign() == 0:
			return Value{}
		default:
			n.Quo(a.N, b.N)
		}
		return Num(n)
	case "sum", "average", "min", "max":
		return p.several(get)
	case "days":
		a, b := p.dayAt(0, get(0)), p.dayAt(1, get(1))
		if a.IsZero() || b.IsZero() {
			return Value{}
		}
		return Num(big.NewRat((b.Unix()-a.Unix())/(24*60*60), 1))
	case "and", "or":
		a := get(0)
		if a.Kind == Truth && a.T == (p.op == "or") {
			return a
		}
		b := get(1)
		if b.Kind == Truth && b.T == (p.op == "or") {
			return b
		}
		if a.Kind != Truth || b.Kind != Truth {
			return Value{}
		}
		return a
	case "not":
		x := get(0)
		x.T = x.Kind == Truth && !x.T
		return x
	case "if":
		is := get(0)
		if is.Kind != Truth {
			return Value{}
		}
		if is.T {
			return get(1)
		}
		return get(2)
	}
	return p.compare(get)
}

func (p *part) several(get func(int) Value) Value {
	var out *big.Rat
	n := int64(0)
	for i := range p.args {
		x := get(i)
		if x.Kind != Number {
			continue
		}
		n++
		switch {
		case out == nil:
			out = x.N
		case p.op == "min" || p.op == "max":
			if (x.N.Cmp(out) < 0) == (p.op == "min") {
				out = x.N
			}
		default:
			out = new(big.Rat).Add(out, x.N)
		}
	}
	if out == nil {
		return Value{}
	}
	if p.op == "average" {
		out = new(big.Rat).Quo(out, big.NewRat(n, 1))
	}
	return Num(out)
}

// dayAt is the day one of its values is, which may be written in quotes.
func (p *part) dayAt(i int, v Value) time.Time {
	if d := p.args[i].day(); !d.IsZero() {
		return d
	}
	return v.D
}

func (p *part) compare(get func(int) Value) Value {
	a, b := get(0), get(1)
	if a.Kind == Day || b.Kind == Day {
		a, b = Value{Kind: Day, D: p.dayAt(0, a)}, Value{Kind: Day, D: p.dayAt(1, b)}
		empty := p.args[0].op == "words" && p.args[0].s == "" || p.args[1].op == "words" && p.args[1].s == ""
		if !empty && (a.D.IsZero() || b.D.IsZero()) {
			return Value{}
		}
	}
	// Whether something was filled in is a question with an answer, and so
	// is whether a choice nobody made is a certain one. What is less than
	// nothing is not.
	words := a.Kind == Words || b.Kind == Words || p.args[0].op == "words" || p.args[1].op == "words"
	if (a.Kind == Nothing || b.Kind == Nothing) && !words {
		return Value{}
	}
	way := 0
	switch {
	case a.Kind != b.Kind:
		way = 1
	case a.Kind == Number:
		way = a.N.Cmp(b.N)
	case a.Kind == Words:
		way = strings.Compare(a.S, b.S)
	case a.Kind == Day:
		way = a.D.Compare(b.D)
	}
	is := map[string]bool{"=": way == 0, "!=": way != 0, "<": way < 0, "<=": way <= 0, ">": way > 0, ">=": way >= 0}[p.op]
	return Value{Kind: Truth, T: is}
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// -- writing a number ------------------------------------------------------

// most is where a number is too big to write out, and least where one is too
// small to, when nobody said how many decimals.
var most, least = big.NewRat(1e18, 1), big.NewRat(1, 1e6)

// Round rounds a number to some decimals as a person does it: halves go away
// from zero.
func Round(n *big.Rat, decimals int) *big.Rat {
	out, ok := new(big.Rat).SetString(n.FloatString(min(decimals, MaxDecimals)))
	if !ok {
		return n
	}
	return out
}

// Text is a number as it is kept and compared: plain digits, with this many
// decimals, or as many as it has, up to fifteen, when decimals is less than
// zero. What is too big or too small to write out is written 1.5e+20.
func Text(n *big.Rat, decimals int) string {
	size := new(big.Rat).Abs(n)
	if size.Cmp(most) >= 0 || n.Sign() != 0 && size.Cmp(least) < 0 && decimals < 0 {
		x, _ := n.Float64()
		return strconv.FormatFloat(x, 'g', 6, 64)
	}
	var s string
	if decimals >= 0 {
		s = n.FloatString(min(decimals, MaxDecimals))
	} else if s = n.FloatString(15); strings.Contains(s, ".") {
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	}
	if strings.Trim(s, "-0.") == "" {
		s = strings.TrimPrefix(s, "-") // no less than nothing
	}
	return s
}
