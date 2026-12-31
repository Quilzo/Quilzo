// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package i18n

import (
	"slices"
	"strings"
	"testing"
)

// TestALanguageIsAddedByItsName: nobody has to know that Ukrainian is uk.
func TestALanguageIsAddedByItsName(t *testing.T) {
	seen := map[Locale]bool{}
	for _, n := range Names() {
		if seen[n.Tag] {
			t.Errorf("%s is offered twice", n.Tag)
		}
		seen[n.Tag] = true
		for _, typed := range []string{string(n.Tag), n.English, strings.ToLower(n.English), " " + n.Own + " "} {
			if got, err := ParseLocale(typed); err != nil || got != n.Tag {
				t.Errorf("%q became %q, %v; %s was meant", typed, got, err, n.Tag)
			}
		}
	}
	if !slices.IsSortedFunc(Names(), func(a, b Name) int { return strings.Compare(a.English, b.English) }) {
		t.Error("the names are not in order, so somebody looking for one passes it")
	}
	for tag, want := range map[Locale]string{"fr": "French", "en-GB": "English (GB)", "xx": "xx", "pt-BR": "Portuguese, Brazil"} {
		if got := tag.Called(); got != want {
			t.Errorf("%s is called %q", tag, got)
		}
	}
	if _, err := ParseLocale("Klingonish"); err == nil {
		t.Error("a language nobody has a tag for was taken")
	}
}
