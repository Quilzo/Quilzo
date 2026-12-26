// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package claim holds what a model says it read to what it read.
//
// A claim is a statement with the words it rests on: each citation names a
// source the run read and quotes it. Code, not a model, then finds the
// quote in the source, and refuses the claim when it is not there, when it
// is there more than once and the claim does not say where, when it rests
// on what a step said rather than on what was read, or when a value it
// gives for a declared field cannot be read back out of the quoted words by
// a parser for that field's type. What is left is held to the quoted words
// by assistant.Verify, the check the site's chatbot and research reports
// already make, so a figure, a negation or an opposite the source does not
// say is refused here as it is there.
//
// None of this proves a claim true. It proves the claim's words are in the
// source where it says they are, and that its value is the one they state:
// a second model, shown only those words, still says whether they support
// it (internal/agent's checker step).
package claim

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Limits on what one answer may claim.
const (
	// MaxQuote is the longest quote, in bytes: a checker is shown only the
	// quoted words, and at most this many of them.
	MaxQuote = 600
	// MaxCites is how many places one claim may rest on.
	MaxCites = 3
	// MaxClaims is how many claims one answer may make.
	MaxClaims = 20
	// MaxText bounds a claim's statement, and MaxValue its value.
	MaxText  = 500
	MaxValue = 200
	// MaxFields is how many fields one step may declare.
	MaxFields = 16
)

// Citation is where a claim rests: a source this run read, and the words
// quoted from it. Start, when given, is where in the source's text the
// quote begins, in bytes; without it the quote must be found exactly once.
type Citation struct {
	Source string `json:"source"`
	Quote  string `json:"quote"`
	Start  *int   `json:"start,omitempty"`
}

// Claim is one statement a model made about what it read.
type Claim struct {
	Text string `json:"text"`
	// Field and Value are a declared field's value, when the claim gives
	// one: the value is then read back out of the quoted words by code.
	Field string     `json:"field,omitempty"`
	Value string     `json:"value,omitempty"`
	Cites []Citation `json:"cites"`
}

// Span is a quote as code found it: the source's own words, at their place.
type Span struct {
	Source string `json:"source"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Text   string `json:"text"`
}

// Checked is a claim with what code found.
type Checked struct {
	Text  string `json:"text"`
	Field string `json:"field,omitempty"`
	// Value is the claim's value as its field's parser writes it.
	Value string `json:"value,omitempty"`
	Spans []Span `json:"spans,omitempty"`
	// Why says why the claim was refused; empty when it stands.
	Why string `json:"why,omitempty"`
}

// Stands says whether code found nothing wrong with the claim.
func (c Checked) Stands() bool { return c.Why == "" }

// Field is a value a step is asked to read, and how its value is written.
type Field struct {
	Name string `json:"name"`
	Type Type   `json:"type"`
	// About says what the field is, for the model that reads it.
	About string `json:"about,omitempty"`
}

var reFieldName = lazyre.New(`^[a-z][a-z0-9-]{0,39}$`)

// Validate refuses a field that could not be read.
func (f Field) Validate() error {
	if !reFieldName.MatchString(f.Name) {
		return fmt.Errorf("%q is not a field's name: lower-case letters, digits and hyphens", plaintext.Clip(f.Name, 40, "…"))
	}
	if !f.Type.Valid() {
		return fmt.Errorf("the field %s has the type %q; use one of %s", f.Name, plaintext.Clip(string(f.Type), 40, "…"), typeList())
	}
	if len(f.About) > 300 {
		return fmt.Errorf("the field %s is described in more than 300 bytes", f.Name)
	}
	return nil
}

// ValidateFields refuses a list of fields that could not all be read.
func ValidateFields(fs []Field) error {
	if len(fs) > MaxFields {
		return fmt.Errorf("%d fields are declared and a step reads at most %d", len(fs), MaxFields)
	}
	seen := map[string]bool{}
	for _, f := range fs {
		if err := f.Validate(); err != nil {
			return err
		}
		if seen[f.Name] {
			return fmt.Errorf("the field %s is declared twice", f.Name)
		}
		seen[f.Name] = true
	}
	return nil
}

// ErrUnreadable is a model's answer that is not a list of claims.
var ErrUnreadable = errors.New("the answer is not a list of claims")

// Read is the claims in a model's answer: JSON only, {"claims": [...]},
// read strictly. A code fence around it is allowed, as models add one.
func Read(answer string) ([]Claim, error) {
	t := strings.TrimSpace(answer)
	if strings.HasPrefix(t, "```") {
		if j := strings.IndexByte(t, '\n'); j >= 0 {
			t = t[j+1:]
		}
		t = strings.TrimSuffix(strings.TrimSpace(t), "```")
	}
	var v struct {
		Claims []Claim `json:"claims"`
	}
	dec := json.NewDecoder(strings.NewReader(t))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: something follows the JSON", ErrUnreadable)
	}
	if v.Claims == nil {
		return nil, fmt.Errorf("%w: it has no \"claims\" list", ErrUnreadable)
	}
	if len(v.Claims) > MaxClaims {
		return nil, fmt.Errorf("%w: it makes %d claims and at most %d are read", ErrUnreadable, len(v.Claims), MaxClaims)
	}
	return v.Claims, nil
}

// Sources are the texts a run read, by the name a citation gives them.
type Sources map[string]string

// Check is what code finds of one claim, against the sources the run read
// and the fields the step declared.
func Check(c Claim, sources Sources, fields []Field) Checked {
	out := Checked{Text: strings.TrimSpace(plaintext.Clean(c.Text)), Field: c.Field}
	refuse := func(why string) Checked {
		// Kept to say what was refused, and no longer than a claim may be.
		out.Text, out.Field = plaintext.Clip(out.Text, MaxText, "…"), plaintext.Clip(out.Field, 40, "…")
		out.Why, out.Spans, out.Value = why, nil, ""
		return out
	}
	switch {
	case out.Text == "":
		return refuse("it states nothing")
	case len(out.Text) > MaxText:
		return refuse(fmt.Sprintf("it is %d bytes long and a claim is at most %d", len(out.Text), MaxText))
	case len(c.Cites) == 0:
		return refuse("it cites nothing, so nothing it rests on was read")
	case len(c.Cites) > MaxCites:
		return refuse(fmt.Sprintf("it cites %d places and a claim rests on at most %d", len(c.Cites), MaxCites))
	}
	for i, ct := range c.Cites {
		src, ok := sources[ct.Source]
		if !ok {
			if strings.HasPrefix(ct.Source, "stage/") {
				return refuse(fmt.Sprintf("citation %d rests on what %s said, and a claim rests on what was read", i+1, ct.Source))
			}
			return refuse(fmt.Sprintf("citation %d names %q, which this run did not read", i+1, plaintext.Clip(ct.Source, 80, "…")))
		}
		start := -1
		if ct.Start != nil {
			start = *ct.Start
		}
		s, e, err := Locate(src, ct.Quote, start)
		if err != nil {
			return refuse(fmt.Sprintf("citation %d: %v", i+1, err))
		}
		out.Spans = append(out.Spans, Span{Source: ct.Source, Start: s, End: e, Text: src[s:e]})
	}
	switch {
	case c.Field == "" && c.Value != "":
		return refuse("it gives a value for no field; a value is read for a field the step declares")
	case c.Field != "":
		var typ Type
		for _, f := range fields {
			if f.Name == c.Field {
				typ = f.Type
			}
		}
		if typ == "" {
			return refuse(fmt.Sprintf("it gives the field %q, which the step does not declare", plaintext.Clip(c.Field, 40, "…")))
		}
		if len(c.Value) > MaxValue {
			return refuse(fmt.Sprintf("its value is %d bytes long and a value is at most %d", len(c.Value), MaxValue))
		}
		want, err := Normal(typ, c.Value)
		if err != nil {
			return refuse(fmt.Sprintf("its value for %s: %v", c.Field, err))
		}
		found := false
		for _, sp := range out.Spans {
			found = found || Reproduces(typ, sp.Text, want)
		}
		if !found {
			return refuse(fmt.Sprintf("its value %s for %s is not what the quoted words state, read as a %s", want, c.Field, typ))
		}
		out.Value = want
	}
	// Held to its quoted words as the chatbot's sentences are to their
	// passages: every figure stated there, most words there, no negation or
	// opposite turned.
	hits := make([]assistant.Hit, len(out.Spans))
	marks := ""
	for i, sp := range out.Spans {
		hits[i] = assistant.Hit{Passage: assistant.Passage{ID: sp.Source, Text: sp.Text}}
		marks += " [" + strconv.Itoa(i+1) + "]"
	}
	if v := assistant.Verify(out.Text+marks, hits); !v.Supported {
		return refuse("not supported by the words it quotes: " + v.Why)
	}
	return out
}

// Locate is where a quote is in a source's text, as byte offsets. Runs of
// white space match runs of white space, and nothing else is forgiven: a
// letter's case, a mark and a digit are as the source has them. With start
// at 0 or more the quote must begin there; with start below 0 it must be
// found once, and a quote found more than once must say where or quote
// more.
//
// A quote is whole words: it neither begins nor ends inside a word of its
// source (wordEdge). Found inside words, "5 incidents" stood quoted from
// "15 incidents", with the value 5, and "safe" from "unsafe", since the
// checks after this one read the quoted span alone.
func Locate(source, quote string, start int) (int, int, error) {
	words := strings.Fields(quote)
	switch {
	case len(words) == 0:
		return 0, 0, errors.New("it quotes nothing")
	case len(quote) > MaxQuote:
		return 0, 0, fmt.Errorf("it quotes %d bytes and a quote is at most %d", len(quote), MaxQuote)
	}
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	pattern := strings.Join(words, `[\s\p{Z}\x{85}]+`)
	if start >= 0 {
		if start > len(source) {
			return 0, 0, fmt.Errorf("it says the quote begins at byte %d of a source %d bytes long", start, len(source))
		}
		re := regexp.MustCompile(`^(?:` + pattern + `)`)
		loc := re.FindStringIndex(source[start:])
		if loc == nil {
			return 0, 0, fmt.Errorf("the quote is not at byte %d of its source", start)
		}
		if !wordEdge(source, start) || !wordEdge(source, start+loc[1]) {
			return 0, 0, fmt.Errorf("the quote at byte %d begins or ends inside a word of its source", start)
		}
		return spanned(start, start+loc[1])
	}
	found, err := wholeWords(source, pattern, 2)
	switch {
	case err != nil:
		return 0, 0, err
	case len(found) == 1:
		return spanned(found[0][0], found[0][1])
	}
	return 0, 0, errors.New("the quote is in its source more than once: quote enough to say which, or say where it starts")
}

// First is where a quote is first found in source, as Locate finds it
// without a place: word for word, whole words, white space for white
// space. A quote found more than once is found, at its first place: what
// it is asked for is that the words are there, not which of them.
func First(source, quote string) (int, int, error) {
	words := strings.Fields(quote)
	switch {
	case len(words) == 0:
		return 0, 0, errors.New("it quotes nothing")
	case len(quote) > MaxQuote:
		return 0, 0, fmt.Errorf("it quotes %d bytes and a quote is at most %d", len(quote), MaxQuote)
	}
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	found, err := wholeWords(source, strings.Join(words, `[\s\p{Z}\x{85}]+`), 1)
	if err != nil {
		return 0, 0, err
	}
	return spanned(found[0][0], found[0][1])
}

// wholeWords is up to limit places pattern is found in source as whole
// words, or why it is found at none.
func wholeWords(source, pattern string, limit int) ([][2]int, error) {
	// Every place it is found, each tried from one character past where the
	// last began, so a match inside a word does not hide a whole one it
	// overlaps.
	re := regexp.MustCompile(pattern)
	var found [][2]int
	inWord := false
	for pos := 0; pos <= len(source) && len(found) < limit; {
		loc := re.FindStringIndex(source[pos:])
		if loc == nil {
			break
		}
		s, e := pos+loc[0], pos+loc[1]
		if wordEdge(source, s) && wordEdge(source, e) {
			found = append(found, [2]int{s, e})
		} else {
			inWord = true
		}
		_, size := utf8.DecodeRuneInString(source[s:])
		pos = s + max(size, 1)
	}
	if len(found) == 0 {
		if inWord {
			return nil, errors.New("the quote is in its source only inside other words: quote whole words")
		}
		return nil, errors.New("the quote is not in its source, word for word")
	}
	return found, nil
}

// wordEdge reports whether byte i of source is not inside a word: the
// characters on either side of it are not both a letter, a digit or a mark.
// Scripts written without spaces between words have no edge to hold to, so
// a quote may begin or end anywhere among their characters.
func wordEdge(source string, i int) bool {
	if i <= 0 || i >= len(source) {
		return true
	}
	before, _ := utf8.DecodeLastRuneInString(source[:i])
	after, _ := utf8.DecodeRuneInString(source[i:])
	return !inWord(before) || !inWord(after) || unspaced(before) || unspaced(after)
}

func inWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

// unspaced is a character of a script written without spaces between words.
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao,
		unicode.Khmer, unicode.Myanmar, unicode.Tibetan)
}

// spanned refuses a span longer than a quote may be: white space matches
// white space, and "a b" found as "a", ten thousand spaces and "b" would
// show a checker more than it is ever shown.
func spanned(start, end int) (int, int, error) {
	if end-start > MaxQuote {
		return 0, 0, fmt.Errorf("the quoted words run to %d bytes in the source, and a quote is at most %d", end-start, MaxQuote)
	}
	return start, end, nil
}
