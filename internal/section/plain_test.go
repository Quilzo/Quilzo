// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"encoding/xml"
	"strings"
	"testing"
)

// Every kind has a name somebody who never made a page would know, said once,
// and a picture that is one.
func TestEveryKindIsSaidInEverydayWords(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range InPlainWords() {
		if _, known := Lookup(p.Kind); !known {
			t.Errorf("%s is named and is no kind", p.Kind)
		}
		if p.Name == "" || p.For == "" || seen[p.Kind] || seen[p.Name] {
			t.Errorf("%+v: a name or what it is for is missing or said twice", p)
		}
		seen[p.Kind], seen[p.Name] = true, true
		for _, word := range []string{"section", "listing", "layout", "JSON", "script", "render", "CTA", "FAQ", "hero", "carousel"} {
			if strings.Contains(p.Name+" "+p.For, word) {
				t.Errorf("%s is described with the word %q", p.Kind, word)
			}
		}
		if err := xml.Unmarshal([]byte(p.Drawn()), new(struct{})); err != nil || !strings.Contains(p.Drawn(), "class=") || strings.Count(p.Drawn(), "/>") < 2 {
			t.Errorf("%s: %v, %s", p.Kind, err, p.Drawn())
		}
	}
	for _, k := range Kinds() {
		if !seen[k.Name] {
			t.Errorf("%s has no name in everyday words", k.Name)
		}
	}
}
