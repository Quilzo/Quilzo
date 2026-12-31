// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package plaintext

import "testing"

func TestDigitsOfEveryScript(t *testing.T) {
	for in, want := range map[string]string{
		"£１２": "£12", "٠٢٠ ٧٩٤٦": "020 7946", "۰۹۱۲": "0912", "०१२३४५६७८९": "0123456789", "๒๕": "25", "𝟗𝟎": "90",
		"020 7946 0123": "020 7946 0123", "½ kilo": "½ kilo", "": "",
	} {
		if got := Digits(in); got != want {
			t.Errorf("Digits(%q) = %q, want %q", in, got, want)
		}
	}
}
