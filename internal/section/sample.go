// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The words a part comes with are an example: "Something happened. A sentence
// about it.", a table that says 42. They show what goes where, and nobody
// means them. Published, a visitor read them as they stood.

// means are the words of an example that somebody may well keep: a heading
// that says what stands under it, the name of a step, a button.
var means = map[string]bool{
	"First": true, "Second": true, "Third": true, "Then": true, "Finally": true, "Small": true, "Larger": true, "And it is done.": true,
	"For one person.": true, "For a team.": true, "Everything in Small": true, "Start": true, "Choose this": true, "/month": true,
	"featured": true, "positive": true, "caution": true, "bolt": true, "shield": true, "schedule": true, "/contact": true, "How do I start?": true, "What does it cost?": true,
}

// atTheTop are words beside a part's list that are an example all the same.
var atTheTop = map[string]bool{
	"One idea, with a picture": true, "A heading": true, "Say what the difference between them is.": true, "What this table is of.": true,
	"A caption. A transcript link belongs here too.": true, "Something somebody actually said.": true, "Who said it": true, "and what they do": true,
	"Something worth saying at the top": true, "One or two sentences.": true, "Tell somebody the one thing to do.": true,
}

// Samples lists the parts of a page that still say some of what they came
// with, each once, by the first of it somebody reads.
func Samples(body any) []Blank {
	page, _ := body.(map[string]any)
	list, _ := page[Field].([]any)
	var out []Blank
	for i, e := range list {
		part, _ := e.(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(part)) {
			kind, known := Lookup(name)
			has, is := part[name].(map[string]any)
			if !known || !is {
				continue
			}
			if what := sampleIn(has, kind.Stub); what != "" {
				out = append(out, Blank{Field: Field + "." + strconv.Itoa(i) + "." + name, What: what})
			}
		}
	}
	return out
}

func sampleIn(has, stub map[string]any) string {
	for _, field := range byReading(has) {
		switch came := stub[field].(type) {
		case string:
			if has[field] == came && atTheTop[came] {
				return came
			}
		case []any:
			// What a table's columns are called is about the rows under it.
			if field == "columns" {
				continue
			}
			now, _ := has[field].([]any)
			if what := sampleAmong(now, came); what != "" {
				return what
			}
		}
	}
	return ""
}

// sampleAmong is what the lines of a list still have of those it came with: a
// whole line as it was, or one of its sentences. Lines of one word each, as
// the names in a row, are an example when all of them are still there.
func sampleAmong(now, came []any) string {
	if len(now) == 0 || len(came) == 0 {
		return ""
	}
	if _, words := came[0].(string); words {
		for i, v := range now {
			s, _ := v.(string)
			if !means[s] && (slices.Equal(now, came) || i < len(came) && s == came[i] && strings.Contains(s, " ")) {
				return s
			}
		}
		return ""
	}
	said := map[string]bool{}
	for _, line := range came {
		walk("", line, func(_, s string) {
			// One word, or a figure, may be somebody's own by chance.
			if strings.Contains(s, " ") && !means[s] {
				said[s] = true
			}
		})
	}
	for _, v := range now {
		line, _ := v.(map[string]any)
		starts, example, meant := "", "", true
		for _, field := range byReading(line) {
			walk("", line[field], func(_, s string) {
				if starts == "" && field != "icon" {
					starts = s
				}
				if example == "" && said[s] {
					example = s
				}
				meant = meant && means[s]
			})
		}
		if example != "" {
			return example
		}
		if !meant && slices.ContainsFunc(came, func(c any) bool { return sameLine(line, c) }) {
			return starts
		}
	}
	return ""
}

// sameLine is whether a line is as it came, its name aside.
func sameLine(line map[string]any, came any) bool {
	c, _ := came.(map[string]any)
	for k, v := range line {
		if k != IDField && fmt.Sprint(v) != fmt.Sprint(c[k]) {
			return false
		}
	}
	return len(line) > 0
}

// byReading are the fields of a line in the order somebody reads them.
func byReading(m map[string]any) []string {
	keys := slices.Sorted(maps.Keys(m))
	slices.SortStableFunc(keys, func(a, b string) int {
		x, y := first[a], first[b]
		if x == 0 {
			x = 9
		}
		if y == 0 {
			y = 9
		}
		return x - y
	})
	return keys
}
