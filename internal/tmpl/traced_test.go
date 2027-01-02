// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tmpl

import (
	"regexp"
	"strings"
	"testing"
)

// The page drawn to be touched is the page drawn for readers and comments, for
// whatever its words hold: the analyser is told so, in .github/codeql.
func TestTracedIsEscapedAsRenderIs(t *testing.T) {
	src := `<head><title>{{ page.title }}</title></head><body><h1 title="{{ page.title }}">{{ page.title }}</h1><a href="{{ page.link }}">{{ page.title }}</a>` +
		`{% for c in page.cards %}<p data-x='{{ c.words }}'>{{ c.words }}</p>{% end %}<textarea>{{ page.title }}</textarea></body>`
	comment := regexp.MustCompile(`<!--/?qz.*?-->`)
	for _, v := range []string{
		`<script>alert(1)</script>`, `"><img src=x onerror=alert(1)>`, `' onmouseover='alert(1)`, `javascript:alert(1)`,
		`--><script>alert(1)</script><!--`, `</title><script>alert(1)</script>`, `<!--qz=page.title-->`, "plain words",
	} {
		data := map[string]any{"page": map[string]any{"title": v, "link": v,
			"cards": []any{map[string]any{"words": v}, map[string]any{"words": "x" + v}}}}
		plain, err := Render(src, data)
		if err != nil {
			t.Fatal(err)
		}
		traced, err := RenderTraced(src, data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(traced, "<!--qz=page.title-->") {
			t.Fatalf("nothing is traced: %s", traced)
		}
		if !strings.Contains(traced, "<!--qz@href=page.link-->") {
			t.Fatalf("nothing in a tag is traced: %s", traced)
		}
		if got := comment.ReplaceAllString(traced, ""); got != plain {
			t.Errorf("%q\nread:    %s\ntouched: %s", v, plain, got)
		}
		if strings.Contains(traced, "<script") || strings.Contains(traced, "<img") {
			t.Errorf("%q got out: %s", v, traced)
		}
	}
}
