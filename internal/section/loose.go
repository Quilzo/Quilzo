// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"strings"
	"unicode"
)

// Loose is a sentence that stays when what it waited for is left out. "You can
// also complain to [[your authority]]." reads "You can also complain to." then,
// and only a person can say whether it still says something.
type Loose struct {
	// Field is where it is, as Blank has it, and Says the sentence without it.
	Field, Says string
	// More is whether other words stand beside it, so that it can go alone.
	More bool
}

// LooseWithout are the sentences that would lose a part of themselves if a
// blank were left out, in the order somebody reads them.
func LooseWithout(body any, asks string) []Loose {
	var out []Loose
	leave := map[string]string{asks: ""}
	walk("", body, func(path, s string) {
		if !strings.Contains(s, "[[") {
			return
		}
		all := sentences(s)
		for i, one := range all {
			v, n := Fill(one, leave)
			left, _ := v.(string)
			if n == 0 || !hasWords(left) {
				continue
			}
			more := false
			for k, other := range all {
				more = more || k != i && hasWords(other)
			}
			out = append(out, Loose{Field: path, Says: left, More: more})
		}
	})
	return out
}

func hasWords(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// sentences are the words between one full stop, or end of a line, and the
// next, in the marks of the scripts people write here. What a blank asks for is
// never cut, whatever it is written with.
func sentences(s string) []string {
	var out []string
	from, in := 0, false
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		switch {
		case i+1 < len(r) && r[i] == '[' && r[i+1] == '[':
			in = true
		case i+1 < len(r) && r[i] == ']' && r[i+1] == ']':
			in = false
		case in:
		case r[i] == '\n' || strings.ContainsRune("。！？", r[i]) || strings.ContainsRune(".!?…؟।", r[i]) && (i+1 == len(r) || unicode.IsSpace(r[i+1])):
			out = append(out, strings.TrimSpace(string(r[from:i+1])))
			from = i + 1
		}
	}
	return append(out, strings.TrimSpace(string(r[from:])))
}
