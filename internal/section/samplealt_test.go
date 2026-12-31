// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"testing"

	"github.com/quilzo/quilzo/internal/a11y"
)

// TestTheSampleDescriptionIsCaught: a picture shown with the words a new part
// carries for one is refused at Publish. They describe no picture, and went
// out under somebody's cake.
func TestTheSampleDescriptionIsCaught(t *testing.T) {
	for alt, blocked := range map[string]bool{SampleAlt: true, " " + SampleAlt + " ": true, "A birthday cake": false, "": false} {
		r := a11y.Check("p", `<html lang="en"><head><title>x</title></head><body><main><h1>x</h1><img src="/a.jpg" alt="`+alt+`"></main></body></html>`)
		found := false
		for _, f := range r.Findings {
			found = found || f.Rule == "image-alt-is-the-sample" && f.Severity == a11y.Blocking
		}
		if found != blocked {
			t.Errorf("described as %q: refused %v, want %v", alt, found, blocked)
		}
	}
}
