// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pii

import (
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Telephone numbers as people write them at home, with no + and no country.
//
// Only a mask looks for these. What it takes for a number and is not one,
// such as an order's, is put back into the answer, so nothing is lost; a
// check that stops a page from being published has no such way back, and
// looks for the ones with a + alone (Scan).
var (
	// 0114 278 1234, (020) 7123 4567, 07911123456, 01 42 68 53 00, 0049 30 123456.
	reTrunk = lazyre.New(`(?:^|[^\pL\d_.:/+-])(\(?0\d{1,5}\)?(?:[ ./-]?\d{2,8}){1,6})\b`)
	// (415) 262-7788, 415-262-7788, 1 415 262 7788.
	reAmerican = lazyre.New(`(?:^|[^\pL\d_.:/+-])((?:1[ .-])?(?:\([2-9]\d{2}\) ?|[2-9]\d{2}[ .-])[2-9]\d{2}[ .-]\d{4})\b`)
	// 9812345678, 98123 45678.
	reTen = lazyre.New(`(?:^|[^\pL\d_.:/+-])([6-9]\d{4} ?\d{5})\b`)
	// Any other, after a word that says it is one.
	reCalled = lazyre.New(`(?i)(?:phone|tel|mobile|mobil|cell|whats ?app|call|ring|sms|fax|text me|t[ée]l[ée]fono?|telefone|portable|m[óo]vil|celular|handy|numer)[^\d]{0,40}(\d[\d ().-]{5,18}\d)\b`)
	reDated  = lazyre.New(`^(?:\d{4}[ ./-]\d{1,2}[ ./-]\d{1,2}|\d{1,2}[ ./-]\d{1,2}[ ./-](?:19|20)\d{2})(?:\D|$)`)
	reGoesOn = lazyre.New(`^[-./:]?[\pL\d_]`)
)

// homePhones is where they are in text.
func homePhones(text string) [][]int {
	var out [][]int
	look := func(re *lazyre.Regexp, ok func(digits string) bool) {
		for _, l := range re.FindAllStringSubmatchIndex(text, -1) {
			s := text[l[2]:l[3]]
			// A date, or the start of something longer such as an identifier.
			if reDated.MatchString(s) || reGoesOn.MatchString(text[l[3]:]) || !ok(onlyDigits(s)) {
				continue
			}
			out = append(out, []int{l[2], l[3]})
		}
	}
	look(reTrunk, func(d string) bool {
		if strings.HasPrefix(d, "00") {
			return !strings.HasPrefix(d, "000") && len(d) >= 11 && len(d) <= 17
		}
		return len(d) >= 9 && len(d) <= 12
	})
	look(reAmerican, func(string) bool { return true })
	look(reTen, func(string) bool { return true })
	look(reCalled, func(d string) bool { return len(d) >= 7 && len(d) <= 15 })
	return out
}
