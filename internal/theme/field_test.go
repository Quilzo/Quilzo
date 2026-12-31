// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"fmt"
	"strings"
	"testing"
)

// The edge of a box is seen in every style, and in every palette this
// program makes from one colour, on everything a form is drawn on.
func TestEveryBoxToTypeInHasAnEdge(t *testing.T) {
	for _, style := range Styles {
		th, _ := New(map[string]string{"style": style}, nil)
		if f := th.checkFields(); len(f) > 0 {
			t.Errorf("the %s style: %s", style, f[0].Detail)
		}
	}
	for hue := 0; hue < 360; hue += 15 {
		for _, sat := range []float64{0.1, 0.5, 0.95} {
			for _, light := range []float64{0.15, 0.5, 0.85} {
				seed := fromHSL(float64(hue), sat, light)
				tokens, err := Generate(seed)
				if err != nil {
					continue
				}
				th, _ := New(tokens, nil)
				if f := th.checkFields(); len(f) > 0 {
					t.Errorf("a palette from %s: %s", seed, f[0].Detail)
				}
			}
		}
	}
}

// An outline that passes against the page and is lost on a card is refused.
func TestAnEdgeLostOnACardIsRefused(t *testing.T) {
	th, _ := New(map[string]string{"surface": "#ffffff", "surface-container": "#8a8a8a",
		"surface-container-lowest": "#ffffff", "outline": "#949494", "on-surface": "#505050"}, nil)
	if !strings.Contains(fmt.Sprint(th.Check()), "the edge of a box to type in") {
		t.Error("an edge nobody can see on a card passed")
	}
}
