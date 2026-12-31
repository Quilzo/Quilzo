// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package rated

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Summary is how many said how it was, and what it comes to.
type Summary struct {
	Count int
	// Sum is of the stars, so the average is never a figure somebody typed.
	Sum int
	// Each is how many gave one star, two, and so on.
	Each [5]int
}

// Average is the stars to one decimal, rounded to the nearest and never up
// to five when somebody gave less.
func (s Summary) Average() string {
	if s.Count == 0 {
		return ""
	}
	tenths := (s.Sum*20 + s.Count) / (s.Count * 2)
	if tenths == 50 && s.Sum < s.Count*5 {
		tenths = 49
	}
	return strconv.FormatFloat(float64(tenths)/10, 'f', 1, 64)
}

// Sum is the summary of what was said about something, or about all of it
// when of is "".
func Sum(all []Entry, of string) Summary {
	var s Summary
	for _, e := range about(all, of) {
		s.Count++
		s.Sum += e.Said.Stars
		s.Each[e.Said.Stars-1]++
	}
	return s
}

func about(all []Entry, of string) []Entry {
	var out []Entry
	for _, e := range all {
		if e.Said != nil && (of == "" || e.Of == of || strings.HasSuffix(e.Of, ":"+of)) {
			out = append(out, e)
		}
	}
	return out
}

// Stars are drawn as five, so many of them full.
func Stars(n int) string {
	n = max(0, min(5, n))
	return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
}

// Shown is a page's section: what it comes to, and the newest of them.
func Shown(all []Entry, answers Answers, of string, most int, business string, zone *time.Location) map[string]any {
	s := Sum(all, of)
	if s.Count == 0 {
		return nil
	}
	from := "1 customer"
	if s.Count > 1 {
		from = fmt.Sprint(s.Count, " customers")
	}
	var rows []any
	plain := []string{s.Average() + " out of 5, from " + from}
	for _, e := range about(all, of) {
		if len(rows) >= most {
			break
		}
		a := answers[e.ID]
		why := reason(a.Hidden)
		who := e.Said.Name
		if who == "" || why != "" {
			// A name can hold what the words were hidden for.
			who = "A customer"
		}
		when := e.Day.In(zone).Format("January 2006")
		row := map[string]any{"stars": Stars(e.Said.Stars), "out_of": fmt.Sprintf("%d out of 5", e.Said.Stars), "who": who, "what": e.What, "when": when}
		line := fmt.Sprintf("%d out of 5, %s, %s, %s", e.Said.Stars, who, e.What, when)
		switch {
		case why != "":
			row["hidden"] = "The words are not shown because " + why + ". The stars are counted."
			line += ". " + row["hidden"].(string)
		case e.Said.Words != "":
			row["words"] = paragraphs(e.Said.Words)
			line += ": " + strings.Join(strings.Fields(e.Said.Words), " ")
		}
		if a.Words != "" {
			by := business
			// Taken back and said again is another review as well.
			if e.Said.Changed.After(a.At) || e.Said.At.After(a.At) {
				by = "Before this was changed, " + business
			}
			row["answer"], row["by"] = paragraphs(a.Words), by
			line += " " + by + " answered: " + strings.Join(strings.Fields(a.Words), " ")
		}
		rows = append(rows, row)
		plain = append(plain, line)
	}
	return map[string]any{"average": s.Average(), "from": from, "stars": Stars((s.Sum*2 + s.Count) / (s.Count * 2)), "rows": rows, "plain": strings.Join(plain, "\n")}
}

func paragraphs(s string) []any {
	var out []any
	for _, p := range strings.Split(s, "\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
