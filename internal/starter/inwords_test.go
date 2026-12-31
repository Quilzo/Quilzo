// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package starter

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/markup"
	"github.com/quilzo/quilzo/internal/phrase"
)

var (
	aValue     = regexp.MustCompile(`\{\{[^}]*\}\}`)
	aStatement = regexp.MustCompile(`\{%[^%]*%\}`)
	aWord      = regexp.MustCompile(`[A-Za-z]{2}`)
)

// Every word a layout says itself is one the table of phrases has, so that a
// page in another language says it in that language, or marks it as English.
// One that is not is a word somebody hears read by the wrong rules.
func TestEveryWordOfALayoutIsInTheTable(t *testing.T) {
	now, err := Layouts()
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range now {
		src = aValue.ReplaceAllString(src, "\x01")
		in := ""
		for p := range markup.Pieces(src) {
			switch p.Kind {
			case markup.Open:
				in = p.Name
			case markup.Close:
				in = ""
			case markup.Text:
				said := aStatement.ReplaceAllString(src[p.From:p.To], "")
				if whole := strings.Join(strings.Fields(html.UnescapeString(said)), " "); has(in, whole) {
					continue
				}
				for _, text := range aStatement.Split(src[p.From:p.To], -1) {
					text = strings.TrimPrefix(strings.Join(strings.Fields(html.UnescapeString(text)), " "), "· ")
					if !aWord.MatchString(text) {
						continue
					}
					if !has(in, text) {
						t.Errorf("%s says %q in <%s>, which internal/phrase/words.txt does not have", name, strings.ReplaceAll(text, "\x01", "…"), in)
					}
				}
			}
		}
	}
}

// has says whether the table has a text, whatever stands where a layout puts
// a value into it.
func has(in, text string) bool {
	for _, with := range []string{"5", "Monday 4 January 2027", "x", "12 customers"} {
		if phrase.Has(in, strings.ReplaceAll(text, "\x01", with)) {
			return true
		}
	}
	return false
}
