// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"reflect"
	"testing"
)

// What a part of an app asks for reaches the site as the page wrote it, and
// everything else on the page has its companions still.
func TestWhatAnAppsPartAsksIsLeftAsWritten(t *testing.T) {
	where := func() map[string]any { return map[string]any{"project": []any{"Garden"}} }
	figures := func() []any {
		return []any{map[string]any{"show": "count", "where": map[string]any{"length": "Long day"}}}
	}
	body := map[string]any{"title": "Mine", "sections": []any{
		map[string]any{"app_data": map[string]any{"name": "hours", "where": where(), "figures": figures()}},
		map[string]any{"visit": map[string]any{"where": map[string]any{"title": "The yard"}}},
	}}
	sections := decoratePage(body, asks{}).(map[string]any)["sections"].([]any)
	app := sections[0].(map[string]any)["app_data"].(map[string]any)
	if !reflect.DeepEqual(app["where"], where()) || !reflect.DeepEqual(app["figures"], figures()) {
		t.Errorf("a part of an app asks for %v and %v", app["where"], app["figures"])
	}
	if app["unlinked"] != true {
		t.Error("the part itself lost its companions, which its layout reads")
	}
	if visit := sections[1].(map[string]any)["visit"].(map[string]any)["where"].(map[string]any); visit["unlinked"] != true {
		t.Error("another section's where lost its companions")
	}
	// One nested past the end of the walk is the page's own, and stays so.
	deep := map[string]any{"app_data": map[string]any{"where": where()}}
	was := deep["app_data"]
	out := decorate(deep, maxDeriveDepth, asks{}).(map[string]any)
	out["app_data"].(map[string]any)["body"] = "drawn"
	if _, wrote := was.(map[string]any)["body"]; wrote {
		t.Error("drawing one page wrote into what every request reads")
	}
}

// A page called what its first part is says so once in sight. What is under
// another part, or called something else, keeps its heading.
func TestAnAppsPageSaysWhatItIsCalledOnce(t *testing.T) {
	part := func(title string) any {
		return map[string]any{"app_data": map[string]any{"name": "jobs", "title": title}}
	}
	for name, x := range map[string]struct {
		body map[string]any
		want []bool
	}{
		"the same":           {map[string]any{"title": "Jobs", "sections": []any{part("jobs "), part("Jobs")}}, []bool{true, false}},
		"another":            {map[string]any{"title": "Jobs", "sections": []any{part("This week"), part("Jobs")}}, []bool{false, false}},
		"under a hero":       {map[string]any{"title": "Work", "hero": map[string]any{"title": "Jobs"}, "sections": []any{part("Jobs")}}, []bool{true}},
		"not what it says":   {map[string]any{"title": "Jobs", "hero": map[string]any{"title": "Welcome"}, "sections": []any{part("Jobs")}}, []bool{false}},
		"with its own title": {map[string]any{"title": "Jobs", "head_title": "What we do", "sections": []any{part("Jobs")}}, []bool{false}},
		"with none":          {map[string]any{"title": "", "sections": []any{part("")}}, []bool{false}},
	} {
		sections := decoratePage(x.body, asks{}).(map[string]any)["sections"].([]any)
		for i, want := range x.want {
			if got := sections[i].(map[string]any)["app_data"].(map[string]any)["titled"] == true; got != want {
				t.Errorf("%s: part %d is headed by the page: %v", name, i, got)
			}
		}
		if _, wrote := x.body["sections"].([]any)[0].(map[string]any)["app_data"].(map[string]any)["titled"]; wrote {
			t.Errorf("%s: drawing it wrote into the page", name)
		}
	}
}
