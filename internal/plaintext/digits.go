// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package plaintext

import (
	"strings"
	"unicode"
)

// Digits is text with every decimal digit of another script written as the
// ASCII digit it is: a price in full-width digits, a telephone number typed on
// an Arabic or a Nepali keyboard.
func Digits(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x80 || !unicode.IsDigit(r) {
			return r
		}
		// Every script's digits are ten in a row from its zero, and the
		// table's ranges start at a zero.
		for _, r16 := range unicode.Nd.R16 {
			if rune(r16.Lo) <= r && r <= rune(r16.Hi) {
				return '0' + (r-rune(r16.Lo))%10
			}
		}
		for _, r32 := range unicode.Nd.R32 {
			if rune(r32.Lo) <= r && r <= rune(r32.Hi) {
				return '0' + (r-rune(r32.Lo))%10
			}
		}
		return r
	}, text)
}
