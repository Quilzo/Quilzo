// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package plaintext

import "testing"

func TestTextIsNotTurnedRoundAndKeepsItsMarks(t *testing.T) {
	for in, want := range map[string]string{
		"hello \u202egnp.exe":            "hello gnp.exe",
		"\u2066a\u2069\u202ab\u202c":     "ab",
		"السعر \u200f12\u200e kg\u061c":  "السعر \u200f12\u200e kg\u061c",
		"नमस्ते":                         "नमस्ते",
		"\u202d\u202e\u202b\u2067\u2068": "",
	} {
		if got := Unturned(in); got != want {
			t.Errorf("%+q became %+q, and should be %+q", in, got, want)
		}
	}
}
