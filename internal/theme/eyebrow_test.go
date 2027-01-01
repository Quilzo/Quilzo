// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"strings"
	"testing"
)

// The links at the top lie over the opening of every crafted look. The line
// above the name, which is the day and the place of an event, was under them.
func TestTheDayAndThePlaceStandBelowTheLinks(t *testing.T) {
	const below = ".hero:not(.hero-plain) > .chip:has(+ .hero-split) { position: absolute; z-index: 2; inset-block-start: 5.25rem;"
	for _, style := range Designed {
		th, _ := New(map[string]string{"style": style}, nil)
		if !strings.Contains(th.Designed(), below) {
			t.Errorf("in %s the line is where the links are", style)
		}
	}
}
