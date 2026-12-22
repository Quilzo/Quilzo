// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package translate

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// The glossary, checked.
//
// A term kept as it is (a brand, a product) is matched with its case: a
// name has one spelling, and "quilzo" for "Quilzo" is the brand written
// wrong. A term translated one way is matched without case on both sides:
// "Basket" opening a sentence is the same word as "basket", and so is
// "Panier" and "panier". Both are matched as whole words, so "cart" is not
// found in "cartography"; in a script written without spaces between
// words (Chinese, Japanese, Thai) a term is found wherever it is.
//
// Each string is checked against the string at the same place in the
// source: a term the source says there, the translation says there too.
// That is a check of what a draft dropped, which is the failure worth
// catching, and not of every word a translation chose.

// Finding is one place a translation does not do what the glossary says.
type Finding struct {
	// Path is where in the page: sections.0.items.1.body.
	Path string `json:"path"`
	Term string `json:"term"`
	// As is the translation required, or empty for a term kept as written.
	As string `json:"as,omitempty"`
	// Says is what the translation says there, clipped.
	Says string `json:"says"`
}

// Key names a finding in a review's record of what its reviewer accepted.
func (f Finding) Key() string { return f.Path + " | " + f.Term + " | " + f.As }

func (f Finding) String() string {
	if f.As == "" {
		return fmt.Sprintf("%s drops %q, which is kept as it is written", f.Path, f.Term)
	}
	return fmt.Sprintf("%s does not say %q, which is how %q is translated", f.Path, f.As, f.Term)
}

// CheckGlossary is every place translation does not keep a term the
// glossary keeps, or does not use the translation it requires, against the
// source it was made from. l is the translation's language.
func CheckGlossary(terms []i18n.Term, l i18n.Locale, source, translation any, typed Typed) []Finding {
	var applies []i18n.Term
	for _, t := range terms {
		if t.For(l) && strings.TrimSpace(t.Term) != "" {
			applies = append(applies, t)
		}
	}
	if len(applies) == 0 {
		return nil
	}
	var out []Finding
	for _, leaf := range Leaves(source, typed) {
		said, ok := At(translation, leaf.Path)
		if !ok {
			continue
		}
		for _, t := range applies {
			if t.Kept() {
				if Contains(leaf.Text, t.Term, true) && !Contains(said, t.Term, true) {
					out = append(out, Finding{Path: leaf.Where(), Term: t.Term, Says: plaintext.Clip(Normal(said), 120, "…")})
				}
				continue
			}
			if Contains(leaf.Text, t.Term, false) && !Contains(said, t.As, false) {
				out = append(out, Finding{Path: leaf.Where(), Term: t.Term, As: t.As, Says: plaintext.Clip(Normal(said), 120, "…")})
			}
		}
	}
	return out
}

// Contains reports whether text says term as a whole word, with its case
// when cased is set.
func Contains(text, term string, cased bool) bool {
	term = strings.TrimSpace(term)
	if term == "" {
		return false
	}
	if !cased {
		text, term = strings.ToLower(text), strings.ToLower(term)
	}
	first, _ := utf8.DecodeRuneInString(term)
	last, _ := utf8.DecodeLastRuneInString(term)
	for from := 0; from <= len(text); {
		i := strings.Index(text[from:], term)
		if i < 0 {
			return false
		}
		at := from + i
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		after, _ := utf8.DecodeRuneInString(text[at+len(term):])
		if (at == 0 || !joins(before, first)) && (at+len(term) == len(text) || !joins(after, last)) {
			return true
		}
		_, w := utf8.DecodeRuneInString(text[at:])
		from = at + w
	}
	return false
}

// joins reports whether two characters side by side are one word, so a
// term ending at one of them has not ended. Letters and digits join,
// except in a script that does not put spaces between its words.
func joins(neighbour, edge rune) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	if !word(neighbour) || !word(edge) {
		return false
	}
	return !unspaced(neighbour) && !unspaced(edge)
}

// unspaced reports whether a character is of a script written without
// spaces between words.
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai,
		unicode.Lao, unicode.Khmer, unicode.Myanmar)
}
