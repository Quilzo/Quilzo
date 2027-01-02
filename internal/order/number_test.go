// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"errors"
	"testing"
)

// Every single wrong figure and every two neighbours that changed places are
// noticed, and no number is given out twice.
func TestANumber(t *testing.T) {
	given := map[string]bool{}
	for range 20000 {
		s, err := NewNumber(func(n string) bool { return given[n] })
		if err != nil || given[s] || !ValidNumber(s) {
			t.Fatalf("%q, given %v, %v", s, given[s], err)
		}
		given[s] = true
		for i := range len(s) {
			for d := byte('0'); d <= '9'; d++ {
				if wrong := s[:i] + string(d) + s[i+1:]; wrong != s && ValidNumber(wrong) {
					t.Fatalf("%s is taken for %s", wrong, s)
				}
			}
			if i > 0 && s[i] != s[i-1] {
				if wrong := s[:i-1] + string(s[i]) + string(s[i-1]) + s[i+1:]; ValidNumber(wrong) {
					t.Fatalf("%s is taken for %s", wrong, s)
				}
			}
		}
	}
	if _, err := NewNumber(func(string) bool { return true }); err == nil {
		t.Error("it gives out a number when all are taken")
	}
}

func TestANumberAsSomebodyTypesIt(t *testing.T) {
	for _, typed := range []string{"48271357", "4827 1357", " 4827-1357 ", "४८२७ १३५७", "4827\u00a01357", "٤٨٢٧١٣٥٧", "４８２７１３５７", "4 8 2 7 1 3 5 7"} {
		if s, err := ReadNumber(typed); err != nil || s != "48271357" {
			t.Errorf("%q is read %q, %v", typed, s, err)
		}
	}
	for typed, want := range map[string]error{"": ErrFigures, "4827135": ErrFigures, "482713577": ErrFigures, "4827 135x": ErrFigures, "4827 1375": ErrTypo,
		"4827 1356": ErrTypo, "08271357": ErrTypo, "00000000": ErrTypo, "<b>48271357": ErrFigures, "48271357482713574827135748271357": ErrFigures} {
		if s, err := ReadNumber(typed); !errors.Is(err, want) {
			t.Errorf("%q is read %q, %v, and not %v", typed, s, err, want)
		}
	}
	if s := SaidNumber("48271357"); s != "4827 1357" {
		t.Errorf("it is said %q", s)
	}
}
