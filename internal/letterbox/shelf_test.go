// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/memberdata"
)

func shelfOf(t *testing.T, c *memberdata.Collection) letterbox.Shelf {
	t.Helper()
	s, err := letterbox.ShelfOf(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The mark is another one when the rule is, or what people are told of it, and
// the same one otherwise.
func TestTheMarkOfARule(t *testing.T) {
	base := func() *memberdata.Collection {
		c := *judged["offers"]
		c.Rules, c.Fields = slices.Clone(c.Rules), slices.Clone(c.Fields)
		return &c
	}
	was := shelfOf(t, base())
	if len(was.Mark) != 16 || shelfOf(t, base()).Mark != was.Mark {
		t.Errorf("the mark is %q, and then %q", was.Mark, shelfOf(t, base()).Mark)
	}
	for name, change := range map[string]func(c *memberdata.Collection){
		"who reads":      func(c *memberdata.Collection) { c.Rules[5].Fields = []string{"contact", "place"} },
		"its sentence":   func(c *memberdata.Collection) { c.Notice = "We keep it for a year." },
		"that it waits":  func(c *memberdata.Collection) { c.Review = false },
		"a field's kind": func(c *memberdata.Collection) { c.Fields[4].By = "" },
		"how many":       func(c *memberdata.Collection) { c.PerMember = 3 },
	} {
		c := base()
		change(c)
		if shelfOf(t, c).Mark == was.Mark {
			t.Errorf("%s changed, and the mark did not", name)
		}
	}
	// What the page is called by others is no part of what was agreed to.
	b := letterbox.BoardShelf(judgedBoards["board-news"], false)
	c := b
	c.Fields = slices.Clone(b.Fields)
	c.Fields[0].Of = []string{"index"}
	if b.Mark != c.Mark || b.Mark == letterbox.BoardShelf(judgedBoards["board-news"], true).Mark {
		t.Error("the mark of a board")
	}
}

func TestWhoReadsMoreThanBefore(t *testing.T) {
	c := *judged["tasks"]
	was := shelfOf(t, &c)
	if more := was.Wider(was); len(more) != 0 {
		t.Errorf("the same rule is wider by %v", more)
	}
	c.Rules = append(slices.Clone(c.Rules), rule("role:team", "read", "details"), rule("anyone", "read", "title"))
	now := shelfOf(t, &c)
	if more := now.Wider(was); !reflect.DeepEqual(more, []string{"role:team details", "visitor title"}) {
		t.Errorf("it is wider by %v", more)
	}
	if more := was.Wider(now); len(more) != 0 {
		t.Errorf("a narrower rule is wider by %v", more)
	}
	if more := was.Wider(letterbox.Shelf{}); !slices.Contains(more, "member title") || !slices.Contains(more, "owner details") {
		t.Errorf("a new list is wider by %v", more)
	}
}

// A rule that gives to one and takes from another takes at once.
func TestWhatARuleTakesAwayGoesAtOnce(t *testing.T) {
	c := *judged["tasks"]
	was := shelfOf(t, &c)
	if same := was.Within(was); !reflect.DeepEqual(same, was) {
		t.Errorf("nothing was taken, and it is another: %+v", same)
	}
	c.Rules = slices.Clone(c.Rules)
	c.Rules[4].Fields = []string{"title", "details"} // members no longer read state, nor change it
	c.Rules = slices.Delete(c.Rules, 5, 6)
	now := shelfOf(t, &c)
	got := was.Within(now)
	if !slices.Equal(got.See["member"], []string{"title"}) || got.Change["member"] != nil || !reflect.DeepEqual(got.See["owner"], was.See["owner"]) {
		t.Errorf("members read %v and change %v, and its owner reads %v", got.See["member"], got.Change["member"], got.See["owner"])
	}
	if len(got.Wider(was)) != 0 || len(got.Wider(now)) != 0 || got.Mark == was.Mark || got.Mark == now.Mark || got.Mark == "" {
		t.Errorf("it is wider than one of them, or called like one: %q, %q, %q", was.Mark, now.Mark, got.Mark)
	}
	if again := got.Within(now); again.Mark != got.Mark {
		t.Errorf("asked again it is called %q and not %q", again.Mark, got.Mark)
	}
	c.Fields, c.Review = slices.Delete(slices.Clone(c.Fields), 2, 3), true
	for i := range c.Rules {
		c.Rules[i].Fields = slices.DeleteFunc(slices.Clone(c.Rules[i].Fields), func(f string) bool { return f == "details" })
	}
	if got = was.Within(shelfOf(t, &c)); !got.Hold || len(got.Fields) != 4 || slices.Contains(got.Add["owner"], "details") {
		t.Errorf("a field that is no more, and that somebody looks first: %+v", got)
	}
}

// What the letterbox is told is whole: nothing in it is null that it goes
// through, and a list that cannot be is not told.
func TestAShelfIsWhole(t *testing.T) {
	for name, s := range judgedShelves(t) {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"fields", "see", "add", "change", "decide", "weighed"} {
			if v[k] == nil {
				t.Errorf("%s: %s is null", name, k)
			}
		}
		for _, f := range v["fields"].([]any) {
			if f.(map[string]any)["of"] == nil {
				t.Errorf("%s: a field has null for what there is to choose", name)
			}
		}
		if len(b) > 8<<10 {
			t.Errorf("%s takes %d bytes", name, len(b))
		}
	}
	bad := *judged["tasks"]
	bad.Purpose = ""
	if _, err := letterbox.ShelfOf(&bad); err == nil {
		t.Error("a list that does not say what it is for is told")
	}
}

func TestWhatAShelfSaysOfItsFields(t *testing.T) {
	c := *judged["expenses"]
	c.Fields = slices.Clone(c.Fields)
	c.Fields[5].Accept = []string{"image", "document"}
	s := shelfOf(t, &c)
	at := func(n string) letterbox.ShelfField {
		i := slices.IndexFunc(s.Fields, func(f letterbox.ShelfField) bool { return f.N == n })
		return s.Fields[i]
	}
	if f := at("gross"); f.K != string(form.Formula) || f.Max != 0 || !reflect.DeepEqual(f.From, []string{"net", "rate"}) {
		t.Errorf("gross is %+v", f)
	}
	if f := at("receipt"); f.Max != 0 || !slices.Contains(f.Of, "image") {
		t.Errorf("receipt is %+v", f)
	}
	if f := at("net"); f.Max != form.MaxValue || f.Req != 1 {
		t.Errorf("net is %+v", f)
	}
	b := letterbox.BoardShelf(board.Board{Name: "x", Title: "X", Moderation: "post", MaxLength: 300}, false)
	if b.Hold || b.Fields[1].Max != 300 || b.Fields[1].K != letterbox.KindPost || b.Each != 200 || !strings.HasPrefix(letterbox.BoardName("x"), "board-") {
		t.Errorf("a board is %+v", b)
	}
}
