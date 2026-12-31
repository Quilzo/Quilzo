// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func pageOf(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

const touchable = `{"title":"T","members_only":true,"hero":{"title":"H"},"sections":[
	{"id":"one","features":{"title":"F","items":[{"title":"a"},{"title":"b"},{"title":"c"}]}},
	{"id":"two","table":{"rows":[{"cells":["1","2"]}]}},
	{"id":"three","bars":{"items":[{"name":"n","pct":48}]}},
	{"id":"four","block":{"page":"footer"}}]}`

func TestATouchedPathIsReadStrictly(t *testing.T) {
	was := pageOf(t, touchable)
	for path, want := range map[string]string{
		"title": "ok", "hero.title": "ok", "hero.lead": "ok", "hero.nonsense": "", "hero": "", "hero.title.x": "",
		"sections.0.features.title": "ok", "sections.0.features.items.1.title": "ok", "sections.0.features.items.1.body": "ok",
		"sections.0.features.items.1.nonsense": "", "sections.0.features.items.3.title": "", "sections.0.features.items": "",
		"sections.0.table.title": "", "sections.0.features": "", "sections.0": "", "sections": "", "sections.9.features.title": "",
		"sections.1.table.rows.0.cells.1": "ok", "sections.1.table.rows.0.cells.2": "", "sections.2.bars.items.0.pct": "ok",
		"sections.3.block.page": "", "sections.0.id": "", "members_only": "", "nothing": "", "": "", "sections.-1.features.title": "",
		"Sections.0.features.title": "", "sections.0.features.items.0.title.x.y.z.w.v": "", "__proto__": "",
	} {
		next, err := Set(was, path, "7")
		if (err == nil) != (want == "ok") {
			t.Errorf("%q: %v", path, err)
			continue
		}
		if err == nil && reflect.DeepEqual(next, was) {
			t.Errorf("%q changed nothing", path)
		}
	}
	if !reflect.DeepEqual(was, pageOf(t, touchable)) {
		t.Error("the page that was read was written to")
	}
	next, err := Set(was, "sections.2.bars.items.0.pct", "7")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(next); !strings.Contains(string(b), `"pct":7`) {
		t.Errorf("a number became words: %s", b)
	}
}

func TestATouchedCardIsCopiedAndMoved(t *testing.T) {
	was := pageOf(t, touchable)
	titles := func(body map[string]any) string {
		var out []string
		for _, e := range body[Field].([]any)[0].(map[string]any)["features"].(map[string]any)["items"].([]any) {
			out = append(out, e.(map[string]any)["title"].(string))
		}
		return strings.Join(out, "")
	}
	spot, err := Find(was, "sections.0.features.items.1.title")
	if err != nil || spot.At != 0 || spot.List != "items" || spot.Item != 1 || spot.Kind != "features" {
		t.Fatal(spot, err)
	}
	next, err := CopyItem(was, 0, "items", 1)
	if err != nil || titles(next) != "abbc" {
		t.Fatal(titles(next), err)
	}
	if next, err = MoveItem(was, 0, "items", 1, -1); err != nil || titles(next) != "bac" {
		t.Fatal(titles(next), err)
	}
	if _, err = MoveItem(was, 0, "items", 0, -1); err == nil {
		t.Error("the first card went further up")
	}
	if _, err = MoveItem(was, 0, "items", 2, 1); err == nil {
		t.Error("the last card went further down")
	}
	ids := func(body map[string]any) string {
		var out []string
		seen := map[string]bool{}
		for _, e := range body[Field].([]any) {
			id := IDOf(e)
			if id == "" || seen[id] {
				t.Errorf("a part has the name %q, which is none or another's", id)
			}
			seen[id] = true
			if len(id) > 5 {
				id = "new"
			}
			out = append(out, id)
		}
		return strings.Join(out, " ")
	}
	if next, err = Copy(was, 1); err != nil || !strings.HasPrefix(ids(next), "one two ") || len(next[Field].([]any)) != 5 {
		t.Fatal(ids(next), err)
	}
	if next, err = MoveTo(was, 0, 2); err != nil || ids(next) != "two three one four" {
		t.Fatal(ids(next), err)
	}
	if next, err = MoveTo(was, 3, 0); err != nil || ids(next) != "four one two three" {
		t.Fatal(ids(next), err)
	}
	if titles(was) != "abc" || !reflect.DeepEqual(was, pageOf(t, touchable)) {
		t.Error("the page that was read was written to")
	}
}
