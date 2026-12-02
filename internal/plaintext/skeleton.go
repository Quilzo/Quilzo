// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package plaintext

import "strings"

// Skeleton is text as it looks, for finding a word in it: each letter
// that is drawn as a Latin one is that Latin letter. Fullwidth forms
// (ｃｏｍｐｌｉａｎｔ), the mathematical alphanumerics (𝐜𝐨𝐦𝐩𝐥𝐢𝐚𝐧𝐭), and the
// Cyrillic and Greek letters that look Latin (сompliant with a Cyrillic с)
// read as the word a reader sees. It is the idea of Unicode's confusable
// skeleton (UTS #39) for the letters a claim is written in, with no table
// beyond them, and is for matching only: a skeleton is never shown, and
// Cyrillic or Greek words are not changed anywhere but in a comparison.
//
// A check for a word that compared code points was passed by a word
// spelled in look-alikes, which every reader sees as the word.
func Skeleton(s string) string {
	if isASCII(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(skeletonRune(r))
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func skeletonRune(r rune) rune {
	switch {
	case r < 0x80:
		return r
	case r >= 0xff01 && r <= 0xff5e: // fullwidth ASCII
		return r - 0xfee0
	case r >= 0x1d400 && r <= 0x1d6a3: // mathematical alphanumerics, A-Z a-z in each style
		off := (r - 0x1d400) % 52
		if off < 26 {
			return 'A' + off
		}
		return 'a' + off - 26
	}
	if l, ok := lookAlike[r]; ok {
		return l
	}
	return r
}

// lookAlike are the Cyrillic, Greek and Latin letters drawn as another
// Latin letter in the common typefaces.
var lookAlike = map[rune]rune{
	// Cyrillic
	'а': 'a', 'А': 'A', 'В': 'B', 'е': 'e', 'Е': 'E', 'ё': 'e', 'Ё': 'E', 'К': 'K', 'к': 'k',
	'М': 'M', 'Н': 'H', 'о': 'o', 'О': 'O', 'р': 'p', 'Р': 'P', 'с': 'c', 'С': 'C', 'Т': 'T',
	'у': 'y', 'У': 'Y', 'х': 'x', 'Х': 'X', 'і': 'i', 'І': 'I', 'ї': 'i', 'Ї': 'I', 'ј': 'j',
	'Ј': 'J', 'ѕ': 's', 'Ѕ': 'S', 'ԁ': 'd', 'ԛ': 'q', 'ԝ': 'w', 'һ': 'h', 'ӏ': 'l', 'Ӏ': 'I',
	// Greek
	'α': 'a', 'Α': 'A', 'Β': 'B', 'ε': 'e', 'Ε': 'E', 'Ζ': 'Z', 'Η': 'H', 'ι': 'i', 'Ι': 'I',
	'κ': 'k', 'Κ': 'K', 'Μ': 'M', 'Ν': 'N', 'ν': 'v', 'ο': 'o', 'Ο': 'O', 'ρ': 'p', 'Ρ': 'P',
	'Τ': 'T', 'υ': 'u', 'Υ': 'Y', 'χ': 'x', 'Χ': 'X',
	// Latin letters drawn as others
	'ı': 'i', 'ɡ': 'g', 'ℓ': 'l', 'ꭵ': 'i',
}
