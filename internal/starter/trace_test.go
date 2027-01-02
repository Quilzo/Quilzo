// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package starter

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/tmpl"
)

var (
	reTraced   = regexp.MustCompile(`<!--qz[=@][^>]*-->|<!--/qz-->`)
	reTracedAs = regexp.MustCompile(`(?s)<!--qz=([^>]*?)-->(.*?)<!--/qz-->`)
	reDate     = regexp.MustCompile(`^\d{4}-\d\d-\d\d`)
	reTracedAt = regexp.MustCompile(`<!--qz@([^>]*?)-->`)
)

// everyKind is a page with one of each section there is, with a word in every
// field that takes one.
func everyKind(t *testing.T) map[string]any {
	t.Helper()
	var body any = map[string]any{"title": "Everything", "hero": map[string]any{"title": "All of it", "lead": "In one page.",
		"cta_label": "Look", "cta_href": "/look"}}
	for i, k := range section.Kinds() {
		next, err := section.Insert(body, k.Name, i)
		if err != nil {
			t.Fatalf("%s: %v", k.Name, err)
		}
		body = next
		fields, err := section.Fields(body, i)
		if err != nil {
			continue
		}
		for _, f := range fields {
			if f.Value == "" {
				if with, err := section.Apply(body, i, map[string]string{f.Path: "Words for " + f.Path}); err == nil {
					body = with
				}
			}
		}
	}
	return body.(map[string]any)
}

// A page drawn for somebody to touch is the page a reader gets, with comments
// added and nothing else; and each comment names a place that is there.
func TestATracedPageIsThePageWithComments(t *testing.T) {
	pages := map[string]map[string]any{"every kind": everyKind(t)}
	for _, st := range All() {
		pages[st.Name] = st.Sample
	}
	for _, st := range All() {
		src, err := st.HTML()
		if err != nil {
			t.Fatal(err)
		}
		for name, body := range pages {
			ctx := served(body)
			plain, err := tmpl.Render(src, ctx)
			if err != nil {
				t.Fatal(err)
			}
			traced, err := tmpl.RenderTraced(src, ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if reTraced.ReplaceAllString(traced, "") != plain {
				t.Errorf("%s through %s is another page when it is traced", name, st.Name)
			}
			for _, m := range reTracedAs.FindAllStringSubmatch(traced, -1) {
				v := at(ctx, m[1])
				// A date is written out, and prose is drawn.
				if s, ok := v.(string); ok && html.UnescapeString(m[2]) != s && !reDate.MatchString(s) && !strings.HasPrefix(m[2], "<") {
					t.Errorf("%s through %s: %q is said to be %s, which is %q", name, st.Name, m[2], m[1], s)
				} else if up := m[1][:strings.LastIndexByte(m[1], '.')]; v == nil && at(ctx, up) == nil {
					// The words of the layout's own where the page has none
					// (| default:) are a field to fill, in a section that is there.
					t.Errorf("%s through %s: %s is nowhere", name, st.Name, m[1])
				}
			}
			if name == st.Name && !strings.Contains(traced, "<!--qz=") {
				t.Errorf("nothing on %s can be touched", name)
			}
			for _, m := range reTracedAt.FindAllStringSubmatch(traced, -1) {
				for _, one := range strings.Fields(m[1]) {
					if _, p, ok := strings.Cut(one, "="); !ok || at(ctx, p) == nil {
						t.Errorf("%s through %s: %s is nowhere", name, st.Name, one)
					}
				}
			}
		}
	}
}

// at is what is at a path in the data.
func at(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}

// Whatever can be touched can be changed: every word a layout says is a page's
// own is one that can be set where it says it is, and drawing the page again
// shows the new one in its place. What a layout draws from something else is
// said by name here, so a new field is not forgotten quietly.
func TestWhateverCanBeTouchedCanBeChanged(t *testing.T) {
	derived := regexp.MustCompile(`\.(icon_svg|date_on|published_on)$|\.(events|posts|reviews|booking|app_data|comments|business)\.[a-z_]+\.`)
	for _, st := range All() {
		src, err := st.HTML()
		if err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]map[string]any{"every kind": everyKind(t), st.Name: st.Sample} {
			traced, err := tmpl.RenderTraced(src, served(body), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range reTracedAs.FindAllStringSubmatch(traced, -1) {
				path := strings.TrimPrefix(m[1], "page.")
				if derived.MatchString(m[1]) {
					continue
				}
				if s, _ := at(body, path).(string); reDate.MatchString(s) {
					if _, err := section.Set(body, path, "some day"); err == nil {
						t.Errorf("%s through %s: %s is a day and was given words", name, st.Name, path)
					}
					continue
				}
				next, err := section.Set(body, path, "Touched & changed")
				if err != nil {
					t.Errorf("%s through %s: %s: %v", name, st.Name, path, err)
					continue
				}
				again, err := tmpl.RenderTraced(src, served(next), nil)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(again, "<!--qz="+m[1]+"-->Touched &amp; changed<!--/qz-->") &&
					!strings.Contains(again, "<!--qz="+m[1]+"--><p>Touched &amp; changed</p>") {
					t.Errorf("%s through %s: %s was changed and is not on the page", name, st.Name, path)
				}
			}
		}
	}
}
