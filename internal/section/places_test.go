// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func pageWith(t *testing.T, parts string) map[string]any {
	t.Helper()
	var list []any
	if err := json.Unmarshal([]byte(parts), &list); err != nil {
		t.Fatal(err)
	}
	return map[string]any{Field: list}
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestWhatIsLeftOutLeavesItsPlace: a box of a table stands under its heading
// and a text keeps one place to write in, whatever is left out.
func TestWhatIsLeftOutLeavesItsPlace(t *testing.T) {
	for _, c := range []struct{ was, want string }{
		{`[{"table":{"columns":["Day","From","To"],"rows":[{"cells":["Mon","[[x]]","17"]}]}}]`, `[{"table":{"columns":["Day","From","To"],"rows":[{"cells":["Mon","","17"]}]}}]`},
		{`[{"table":{"columns":["Day","[[x]]","To"],"rows":[{"cells":["Mon","9","17"]}]}}]`, `[{"table":{"columns":["Day","","To"],"rows":[{"cells":["Mon","9","17"]}]}}]`},
		{`[{"prose":{"title":"We","paragraphs":["[[x]]"]}}]`, `[{"prose":{"paragraphs":[""],"title":"We"}}]`},
		{`[{"prose":{"paragraphs":["a","[[x]]","b"]}}]`, `[{"prose":{"paragraphs":["a","b"]}}]`},
		{`[{"prose":{"paragraphs":[]}}]`, `[{"prose":{"paragraphs":[]}}]`},
	} {
		got, _ := Fill(pageWith(t, c.was), map[string]string{"x": ""})
		if s := asJSON(got.(map[string]any)[Field]); s != c.want {
			t.Errorf("%s leaves %s", c.was, s)
		}
	}
}

func TestOneIsAlwaysLeftToWriteIn(t *testing.T) {
	page := pageWith(t, `[{"faq":{"items":[{"q":"Why?","a":"So."}]}}]`)
	if _, err := RemoveItem(page, 0, "items", 0); err == nil || !strings.Contains(err.Error(), "only one") {
		t.Errorf("the only question goes: %v", err)
	}
}

// TestAPathThatNamesNoListIsRefused: it arrives from a form, and made the
// server stop answering.
func TestAPathThatNamesNoListIsRefused(t *testing.T) {
	page := pageWith(t, `[{"prose":{"paragraphs":["a","b"]}}]`)
	for _, path := range []string{"sections.0.prose.3", "sections.0.prose", "sections.0", "sections.0.prose.paragraphs.9", "sections.0.prose.paragraphs.x", "hero.3", "", "3.3"} {
		for _, do := range []string{"up", "down", "copy", "remove", "x"} {
			if _, err := EditLine(page, path, do); err == nil {
				t.Errorf("%s of %q is done", do, path)
			}
			_, _ = EditColumn(page, path, do)
			_, _ = AddLine(page, path)
		}
	}
}

// TestALongTableIsListed: a price list of seventy rows has a box for each.
func TestALongTableIsListed(t *testing.T) {
	row := func(n int) string {
		return fmt.Sprintf(`{"cells":["a%d","b","c","d","e"]}`, n)
	}
	var rows []string
	for n := range 70 {
		rows = append(rows, row(n))
	}
	page := pageWith(t, `[{"table":{"columns":["1","2","3","4","5"],"rows":[`+strings.Join(rows, ",")+`]}}]`)
	fields, err := Fields(page, 0)
	if err != nil || len(fields) != 355 || FieldsCut(page, 0) {
		t.Errorf("%d boxes, cut %v (%v)", len(fields), FieldsCut(page, 0), err)
	}
	for n := 70; n < 500; n++ {
		rows = append(rows, row(n))
	}
	page = pageWith(t, `[{"table":{"columns":["1","2","3","4","5"],"rows":[`+strings.Join(rows, ",")+`]}}]`)
	if fields, _ := Fields(page, 0); len(fields) != maxFields || !FieldsCut(page, 0) {
		t.Errorf("%d boxes of 2505, and nothing says there are more", len(fields))
	}
}
