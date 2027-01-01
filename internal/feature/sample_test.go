// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"testing"

	"github.com/quilzo/quilzo/internal/section"
)

// Each beginning that is offered has a sample, and nobody choosing one reads a
// blank on it.
func TestEveryBeginningHasASampleWithNoBlankOnIt(t *testing.T) {
	for _, k := range SiteKinds() {
		if k.Name == "app" {
			continue
		}
		p, err := Sample(k)
		if err != nil {
			t.Error(err)
			continue
		}
		if p.Pages[0].Name != "index" {
			t.Errorf("%s begins with %s", k.Name, p.Pages[0].Name)
		}
		for _, b := range section.Unfilled(p.Pages[0].Body) {
			t.Errorf("the sample of %s asks for %q", k.Name, b.What)
		}
		for what := range samples[k.Name].says {
			asked := false
			for _, pg := range begun(t, k).Pages {
				for _, b := range section.Unfilled(pg.Body) {
					asked = asked || b.What == what
				}
			}
			if !asked {
				t.Errorf("the sample of %s answers %q, which nothing asks", k.Name, what)
			}
		}
	}
}

func begun(t *testing.T, k SiteKind) *Package {
	t.Helper()
	p, err := BuildSite(SiteBrief{Kind: k.Name, Name: "X", PagesOnly: true}, "", buildTime)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
