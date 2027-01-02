// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"strings"
	"testing"
)

func readOut(t *testing.T, page map[string]any, prefix string) string {
	t.Helper()
	var out []string
	fields, err := Fields(page, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		if strings.HasPrefix(f.Path, prefix) {
			out = append(out, f.Value)
		}
	}
	return strings.Join(out, " ")
}

const twoPrices = `{"sections":[{"pricing":{"items":[
	{"name":"Wash","features":["a","b","c"]},{"name":"Cut","features":["d","e"]},{"name":"Both"}]}}]}`

func TestALineIsOfTheCardItIsIn(t *testing.T) {
	page := pageOf(t, twoPrices)
	at := "sections.0.pricing.items.1.features."
	for _, c := range []struct{ path, do, want string }{
		{at + "1", "up", "e d"}, {at + "0", "down", "e d"}, {at + "0", "copy", "d d e"}, {at + "0", "remove", "e"},
	} {
		next, err := EditLine(page, c.path, c.do)
		if err != nil {
			t.Fatalf("%s %s: %v", c.do, c.path, err)
		}
		if got := readOut(t, next, "items.1.features"); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.do, c.path, got, c.want)
		}
		if got := readOut(t, next, "items.0.features"); got != "a b c" {
			t.Errorf("the other price changed: %q", got)
		}
	}
	if readOut(t, page, "items.1.features") != "d e" {
		t.Error("the page passed in was changed")
	}
	for _, c := range [][2]string{{at + "0", "up"}, {at + "1", "down"}, {at + "9", "remove"}, {at + "-1", "remove"}, {at + "0", "paint"},
		{"sections.0.pricing.items.1", "remove"}, {"sections.0.pricing.items.1.name", "remove"}, {"sections.7.pricing.items.0.features.0", "up"}, {"title", "up"}} {
		if _, err := EditLine(page, c[0], c[1]); err == nil {
			t.Errorf("%s %s was done", c[1], c[0])
		}
	}
}

func TestACardWithNoLinesTakesOne(t *testing.T) {
	page := pageOf(t, twoPrices)
	next, err := AddLine(page, "sections.0.pricing.items.2.features")
	if err != nil || readOut(t, next, "items.2.features") != "Another thing" {
		t.Fatalf("%v %v", next, err)
	}
	if next, err = AddLine(page, "sections.0.pricing.items.0.features"); err != nil || readOut(t, next, "items.0.features") != "a b c Another thing" {
		t.Fatalf("%v %v", next, err)
	}
	for _, bad := range []string{"sections.0.pricing.items.0.name", "sections.0.pricing.items.0.wishes", "sections.0.pricing.items", "sections.0.pricing.items.9.features", "hero", ""} {
		if _, err := AddLine(page, bad); err == nil {
			t.Errorf("a line was added at %q", bad)
		}
	}
	for range maxItems + 2 {
		if next, err = AddLine(next, "sections.0.pricing.items.0.features"); err != nil {
			return
		}
	}
	t.Error("a card took more lines than fit")
}

func TestAColumnIsItsHeadingAndItsBoxes(t *testing.T) {
	page := pageOf(t, `{"sections":[{"table":{"columns":["A","B","C"],"rows":[{"cells":["1","2","3"]},{"cells":["4"]},{"cells":[]}]}}]}`)
	for _, c := range []struct{ path, do, heads string }{
		{"columns.0", "down", "B A C"}, {"rows.0.cells.1", "remove", "A C"},
		{"rows.1.cells.2", "copy", "A B C C"},
	} {
		next, err := EditColumn(page, "sections.0.table."+c.path, c.do)
		if err != nil {
			t.Fatalf("%s %s: %v", c.do, c.path, err)
		}
		heads := strings.Count(c.heads, " ") + 1
		if got := readOut(t, next, "columns"); got != c.heads {
			t.Errorf("%s %s: headings %q, want %q", c.do, c.path, got, c.heads)
		}
		for i, r := range next["sections"].([]any)[0].(map[string]any)["table"].(map[string]any)["rows"].([]any) {
			if n := len(r.(map[string]any)["cells"].([]any)); n != heads {
				t.Errorf("%s %s: row %d has %d boxes under %d headings", c.do, c.path, i, n, heads)
			}
		}
	}
	one := pageOf(t, `{"sections":[{"table":{"columns":["A"],"rows":[{"cells":["1"]}]}}]}`)
	if _, err := EditColumn(one, "sections.0.table.columns.0", "remove"); err == nil {
		t.Error("a table lost its only column")
	}
	for _, bad := range []string{"sections.0.table.columns.3", "sections.0.table.title", "sections.0.table.rows.0"} {
		if _, err := EditColumn(page, bad, "copy"); err == nil {
			t.Errorf("%q was taken for a column", bad)
		}
	}
}
