// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import "testing"

func TestLettersAreAsTheStyleDrawsThemUntilSomebodyChooses(t *testing.T) {
	plain, problems := New(nil, nil)
	if len(problems) > 0 || plain.Letters() != "normal" || plain.LettersCSS() != "" {
		t.Errorf("a theme nobody changed has %q letters: %v", plain.Letters(), problems)
	}
	said := map[string]bool{"": true}
	for _, l := range Letters[1:] {
		th, problems := New(map[string]string{"letters": l}, nil)
		if len(problems) > 0 || th.Letters() != l || said[th.LettersCSS()] {
			t.Errorf("%s gives %q letters, %v, and rules like another's or none", l, th.Letters(), problems)
		}
		said[th.LettersCSS()] = true
		if LettersWords[l] == "" {
			t.Errorf("%s has no words", l)
		}
	}
	if th, problems := New(map[string]string{"letters": "enormous"}, nil); len(problems) == 0 || th.Letters() != "normal" {
		t.Error("letters nobody knows are taken")
	}
}
