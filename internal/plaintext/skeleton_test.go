// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package plaintext

import "testing"

// A word spelled in look-alikes reads as the word; text in Cyrillic or
// Greek that is not a look-alike of a Latin word is still that text, and
// ASCII is returned as it is.
func TestSkeletonReadsLookAlikesAsTheWord(t *testing.T) {
	for in, want := range map[string]string{
		"ｃｏｍｐｌｉａｎｔ":              "compliant",
		"𝐜𝐨𝐦𝐩𝐥𝐢𝐚𝐧𝐭":              "compliant",
		"сompliant":              "compliant", // Cyrillic es
		"certifiеd":              "certified", // Cyrillic ie
		"СЕRTIFIЕD":              "CERTIFIED",
		"ορen":                   "open", // Greek omicron and rho
		"plain ASCII, unchanged": "plain ASCII, unchanged",
		"Привет":                 "Пpивeт",
	} {
		if got := Skeleton(in); got != want {
			t.Errorf("Skeleton(%q) = %q, want %q", in, got, want)
		}
	}
}
