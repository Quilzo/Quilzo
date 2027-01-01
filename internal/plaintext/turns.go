// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package plaintext

import "strings"

// Turns reports the controls that open a run of text in a direction of their
// own, and the ones that close it: embeddings, overrides and isolates. Nobody
// types them; text carries them to make what follows read as something else:
// "hello \u202egnp.exe" is shown as "hello exe.png". The marks that only order
// the characters beside them (U+200E, U+200F, U+061C) are not among them,
// because Arabic and Hebrew beside Latin and numbers need them.
func Turns(r rune) bool {
	return (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069')
}

// Unturned is s without them.
func Unturned(s string) string {
	return strings.Map(func(r rune) rune {
		if Turns(r) {
			return -1
		}
		return r
	}, s)
}
