// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"regexp"
	"testing"

	"github.com/quilzo/quilzo/internal/theme"
)

// Every choice on the Look screen is said in words of its own where one
// person works, and the screen has none that only a designer knows.
func TestTheLookIsChosenInPlainWords(t *testing.T) {
	for what, names := range map[string][]string{"style": theme.Styles, "motion": theme.Motions, "corner": theme.Corners,
		"scheme": theme.SchemeChoices, "contrast": theme.ContrastLevels} {
		for _, n := range names {
			if plainLook[what][n] == "" {
				t.Errorf("nothing plain is said of the %s %s", what, n)
			}
		}
		if len(plainLook[what]) != len(names) {
			t.Errorf("%d words for the %d of %s", len(plainLook[what]), len(names), what)
		}
	}
	srv, _ := atTheDesk(t)
	text, ok := deskText(t, srv, "design.html")
	if !ok {
		t.Fatal("there is no such screen")
	}
	for _, all := range plainLook {
		for _, words := range all {
			text += "<p>" + words + "</p>"
		}
	}
	for _, all := range plainCalled {
		for _, words := range all {
			text += "<p>" + words + "</p>"
		}
	}
	if m := regexp.MustCompile(`(?i)>[^<]*\b(tonal|chamfer|radius|palette|contrast|scheme|token|serif|sans|typeface|stylesheet|backdrop|focus|density|translucent|gradient|material|publish gate|display type)\b[^<]*<`).FindAllString(text, -1); len(m) > 0 {
		t.Errorf("it says %q", m)
	}
}
