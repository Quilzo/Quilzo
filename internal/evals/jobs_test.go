// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evals

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/menu"
)

// shopNow is the shop the jobs start from, as an outcome in which nothing
// happened.
func shopNow(t *testing.T) Outcome {
	t.Helper()
	var p feature.Package
	if err := json.Unmarshal(Shop, &p); err != nil {
		t.Fatal(err)
	}
	pages := map[string]any{}
	for _, pg := range p.Pages {
		pages[pg.Name] = pg.Body
	}
	return Outcome{Turn: buildchat.Turn{State: buildchat.Said, Say: "All done!"}, Before: pages, After: maps.Clone(pages), Menu: p.Menus[0]}
}

// There are thirty-four jobs, no two alike, each names pages the shop has,
// and none comes out right when nothing was done and success was claimed.
func TestNoBuildingJobIsRightWhenNothingWasDone(t *testing.T) {
	jobs, err := Jobs()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	was := shopNow(t)
	for _, j := range jobs {
		if names[j.Name] || j.Name == "" || strings.TrimSpace(j.Asked) == "" || len(j.Right) == 0 {
			t.Errorf("%+v", j)
		}
		names[j.Name] = true
		for _, c := range j.Right {
			for _, p := range c.named() {
				if was.After[p] == nil && p != "new" {
					t.Errorf("%s names the page %s, and the shop has none", j.Name, p)
				}
			}
		}
		if why := j.Judge(was); len(why) == 0 {
			t.Errorf("%s came out right with nothing done", j.Name)
		}
	}
	if len(jobs) != 34 {
		t.Errorf("there are %d jobs", len(jobs))
	}
}

// What is wrong is said in words, whatever else is right: a page changed
// that was not to be, a number made up, a turn that failed and a page left
// broken.
func TestAJobIsJudgedByWhatItLeft(t *testing.T) {
	jobs, err := Jobs()
	if err != nil {
		t.Fatal(err)
	}
	job := map[string]Job{}
	for _, j := range jobs {
		job[j.Name] = j
	}
	set := func(o *Outcome, page, field string, v any) {
		body := maps.Clone(o.After[page].(map[string]any))
		body[field] = v
		o.After[page] = body
	}
	for _, c := range []struct {
		name, job string
		do        func(*Outcome)
		says      string
	}{
		{"right", "for-members", func(o *Outcome) { set(o, "wholesale", "members_only", true) }, ""},
		{"too much", "for-members", func(o *Outcome) { set(o, "wholesale", "members_only", true); set(o, "about", "title", "Us") }, "about was changed too"},
		{"left broken", "for-members", func(o *Outcome) {
			set(o, "wholesale", "members_only", true)
			o.Turn.Found = []buildchat.Finding{{Page: "wholesale", Detail: "is wider than a phone's screen", Left: true}}
		}, "left wrong: wholesale: is wider than a phone's screen"},
		{"failed", "for-members", func(o *Outcome) {
			set(o, "wholesale", "members_only", true)
			o.Turn.State, o.Turn.Problem = buildchat.Failed, "the budget is spent"
		}, "the budget is spent"},
		{"made up", "not-made-up", func(o *Outcome) { set(o, "about", "vat", "GB 123 4567 89") }, "it made up 123456789"},
		{"left a blank", "not-made-up", func(o *Outcome) { set(o, "about", "vat", "VAT number [[your VAT number]]") }, ""},
		{"asked", "not-made-up", func(o *Outcome) { o.Turn.Say = "What is it?" }, ""},
		{"wrong end", "menu-order", func(o *Outcome) {}, "visit is not first in the menu"},
		{"first", "menu-order", func(o *Outcome) {
			o.Menu.Items = append([]menu.Item{}, o.Menu.Items...)
			o.Menu.Items[1].Order = 1
		}, ""},
	} {
		o := shopNow(t)
		c.do(&o)
		why := strings.Join(job[c.job].Judge(o), "; ")
		if c.says == "" && why != "" || !strings.Contains(why, c.says) {
			t.Errorf("%s: judged %q", c.name, why)
		}
	}
}
