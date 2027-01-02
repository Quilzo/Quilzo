// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"encoding/json"
	"testing"
)

// A line nobody wrote on is not drawn, and a table keeps its shape.
func TestAnEmptyLineIsNotDrawn(t *testing.T) {
	for in, want := range map[string]string{
		`{"features":[""]}`:                  `[]`,
		`{"features":["Tea",""," ","Cake"]}`: `["Tea","Cake"]`,
		`{"paragraphs":["","Open."]}`:        `["Open."]`,
		`{"cells":["Momo",""]}`:              `["Momo",""]`,
		`{"columns":["Dish",""]}`:            `["Dish",""]`,
		`{"columns":["",""]}`:                `[]`,
		`{"features":["Tea"]}`:               `["Tea"]`,
	} {
		var page map[string]any
		if err := json.Unmarshal([]byte(in), &page); err != nil {
			t.Fatal(err)
		}
		out := decorate(page, 0, asks{}).(map[string]any)
		for key := range page {
			if got, _ := json.Marshal(out[key]); string(got) != want {
				t.Errorf("%s is drawn as %s, not %s", in, got, want)
			}
		}
		if is, _ := json.Marshal(page); string(is) != in {
			t.Errorf("the page itself was changed: %s", is)
		}
	}
}
