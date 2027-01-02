// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package pricelist is what somebody sells, as it stands on their pages: a
// list of names with prices, read from the page that has it and written back
// there.
//
// The list stands in one place, the table or the price cards of one page.
// Other pages name some of it again, as the first page of a bakery does its
// best-known cake, and those follow: a cake that is called something else, or
// is not made any more, is so everywhere.
package pricelist

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/section"
)

// Line is one thing somebody sells.
type Line struct {
	// At is which line of the list it is, and -1 for a new one.
	At    int    `json:"at"`
	Name  string `json:"name"`
	Price string `json:"price"`
	// Image is a picture beside it, and Alt what is on that picture.
	Image string `json:"image,omitempty"`
	Alt   string `json:"alt,omitempty"`
}

// List is the one that is on the pages.
type List struct {
	Page  string `json:"page"`
	Title string `json:"title"`
	Lines []Line `json:"lines"`
	// Pictures is whether a line can have one.
	Pictures bool `json:"pictures"`

	part  int
	kind  string
	rows  []any
	items string
}

// Most is how many lines there can be: a long price list, and not a shop's
// whole stock.
const Most = 200

// prices is what stands over the prices of a table.
var prices = []string{"price", "prices", "cost", "costs", "what it costs", "preis", "prix", "precio", "prezzo", "prijs", "preço"}

// Find is the list on some pages, and false where there is none. A table with
// its prices last comes before price cards, and a page earlier in the alphabet
// before a later one, so that the answer is the same each time.
func Find(pages map[string]any) (List, bool) {
	var cards *List
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		page, _ := pages[name].(map[string]any)
		parts, _ := page[section.Field].([]any)
		for i, p := range parts {
			part, _ := p.(map[string]any)
			if t, _ := part["table"].(map[string]any); t != nil && pricedLast(t) {
				rows, _ := t["rows"].([]any)
				title, _ := t["title"].(string)
				l := List{Page: name, Title: title, Pictures: true, part: i, kind: "table", rows: rows, items: "rows"}
				l.Lines = l.read()
				return l, true
			}
			if t, _ := part["pricing"].(map[string]any); t != nil && cards == nil {
				rows, _ := t["items"].([]any)
				title, _ := t["title"].(string)
				cards = &List{Page: name, Title: title, part: i, kind: "pricing", rows: rows, items: "items"}
				cards.Lines = cards.read()
			}
		}
	}
	if cards != nil {
		return *cards, true
	}
	return List{}, false
}

func pricedLast(table map[string]any) bool {
	columns, _ := table["columns"].([]any)
	if len(columns) < 2 {
		return false
	}
	last, _ := columns[len(columns)-1].(string)
	return slices.Contains(prices, strings.ToLower(strings.TrimSpace(last)))
}

// read is the lines as they are, a place nobody wrote in being empty.
func (l List) read() []Line {
	out := make([]Line, 0, len(l.rows))
	for i, r := range l.rows {
		row, _ := r.(map[string]any)
		n := Line{At: i}
		if l.kind == "table" {
			if cells := cellsOf(row); len(cells) > 1 {
				n.Name, n.Price = cells[0], cells[len(cells)-1]
			}
			n.Image, _ = row["image"].(string)
			n.Alt, _ = row["alt"].(string)
		} else {
			n.Name, _ = row["name"].(string)
			n.Price, _ = row["price"].(string)
		}
		n.Name, n.Price = written(n.Name), written(n.Price)
		out = append(out, n)
	}
	return out
}

// ByPiece is whether the lines are things that are sold one by one. What costs
// so much a month is not, and has no place in a list of goods.
func (l List) ByPiece() bool {
	for _, r := range l.rows {
		row, _ := r.(map[string]any)
		if period, _ := row["period"].(string); l.kind == "pricing" && strings.TrimSpace(period) != "" {
			return false
		}
	}
	return true
}

// Besides is what stands beside a line that is neither its name nor its price:
// the other columns of a table, or the words of a card.
func (l List) Besides(at int) string {
	if at < 0 || at >= len(l.rows) {
		return ""
	}
	row, _ := l.rows[at].(map[string]any)
	var says []string
	if l.kind == "table" {
		if cells := cellsOf(row); len(cells) > 2 {
			says = cells[1 : len(cells)-1]
		}
	} else {
		body, _ := row["body"].(string)
		says = []string{body}
		more, _ := row["features"].([]any)
		for _, m := range more {
			line, _ := m.(string)
			says = append(says, line)
		}
	}
	says = slices.DeleteFunc(says, func(s string) bool { return written(s) == "" })
	return strings.Join(says, "\n")
}

// Instead is the page with something else in the place of the list, and the
// words that stood over it.
func (l List) Instead(pages map[string]any, part func(title, intro string) map[string]any) map[string]any {
	now := clone(pages[l.Page])
	parts, _ := now[section.Field].([]any)
	was, _ := parts[l.part].(map[string]any)
	list, _ := was[l.kind].(map[string]any)
	title, _ := list["title"].(string)
	intro, _ := list["intro"].(string)
	if caption, _ := list["caption"].(string); intro == "" {
		intro = caption
	}
	parts[l.part] = part(written(title), written(intro))
	return now
}

func cellsOf(row map[string]any) []string {
	list, _ := row["cells"].([]any)
	out := make([]string, len(list))
	for i, c := range list {
		out[i], _ = c.(string)
	}
	return out
}

// written is a text, and "" for one that still asks for something.
func written(s string) string {
	if len(section.Unfilled(s)) > 0 {
		return ""
	}
	return strings.TrimSpace(s)
}

// With is the pages that change when the list has these lines, in their order:
// the page with the list, and every other that names one of them.
func (l List) With(pages map[string]any, lines []Line) map[string]map[string]any {
	now := clone(pages[l.Page])
	parts, _ := now[section.Field].([]any)
	part, _ := parts[l.part].(map[string]any)
	list, _ := part[l.kind].(map[string]any)

	kept := map[int]bool{}
	var rows []any
	says := map[string]string{} // what a place asked for, or said before, and says now
	shows := map[string]Line{}  // the picture of each, by its name
	for _, n := range lines {
		n.Name, n.Price = strings.TrimSpace(n.Name), strings.TrimSpace(n.Price)
		if n.Name == "" && n.Price == "" {
			if l.asking(n.At) && !kept[n.At] {
				kept[n.At] = true
				rows = append(rows, l.rows[n.At])
			}
			continue
		}
		var was map[string]any
		if n.At >= 0 && n.At < len(l.rows) && !kept[n.At] {
			kept[n.At] = true
			was, _ = l.rows[n.At].(map[string]any)
			l.follow(was, n, says)
		}
		rows = append(rows, l.row(was, n))
		if n.Image != "" {
			shows[n.Name] = n
		}
	}
	gone := map[string]bool{}
	for i, n := range l.Lines {
		if !kept[i] && n.Name != "" && !slices.ContainsFunc(lines, func(x Line) bool { return strings.TrimSpace(x.Name) == n.Name }) {
			gone[n.Name] = true
		}
	}
	if len(rows) == 0 {
		rows = []any{l.row(nil, Line{Name: section.Mark("something you sell"), Price: section.Mark("what it costs")})}
	}
	list[l.items] = rows

	out := map[string]map[string]any{}
	if !same(now, pages[l.Page]) {
		out[l.Page] = now
	}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		page, _ := pages[name].(map[string]any)
		if name == l.Page {
			page = now
		}
		next, _ := l.elsewhere(page, name == l.Page, says, gone, shows).(map[string]any)
		if next != nil && !same(next, page) {
			out[name] = next
		}
	}
	return out
}

// asking is whether a line is one nobody wrote in yet: its questions stay until
// it is taken away.
func (l List) asking(at int) bool {
	return at >= 0 && at < len(l.Lines) && l.Lines[at].Name == "" && l.Lines[at].Price == ""
}

// Places is where each of these lines stands once the list has them, and -1
// for one that is not on it.
func (l List) Places(lines []Line) []int {
	out, kept, n := make([]int, len(lines)), map[int]bool{}, 0
	for i, x := range lines {
		if strings.TrimSpace(x.Name) == "" && strings.TrimSpace(x.Price) == "" && (!l.asking(x.At) || kept[x.At]) {
			out[i] = -1
			continue
		}
		kept[x.At] = true
		out[i] = n
		n++
	}
	return out
}

// follow writes down what the places that say the same as a line say now.
func (l List) follow(was map[string]any, n Line, says map[string]string) {
	name, price := "", ""
	if cells := cellsOf(was); l.kind == "table" && len(cells) > 1 {
		name, price = cells[0], cells[len(cells)-1]
	} else if l.kind == "pricing" {
		name, _ = was["name"].(string)
		price, _ = was["price"].(string)
	}
	if name != "" && n.Name != "" && name != n.Name {
		says[name] = n.Name
	}
	// A price said somewhere else may be another thing's. A question after it is
	// this one's.
	if n.Price != "" && len(section.Unfilled(price)) > 0 {
		says[price] = n.Price
	}
}

// row is a line as the page keeps it, with what stood beside it before.
func (l List) row(was map[string]any, n Line) map[string]any {
	out := maps.Clone(was)
	if out == nil {
		out = map[string]any{}
		if l.kind == "pricing" && len(l.rows) > 0 {
			// As the others are, without what was said of one of them.
			first, _ := l.rows[0].(map[string]any)
			for k, v := range first {
				if k != "featured" && k != "features" && k != "id" {
					out[k] = v
				}
			}
			out["body"] = ""
		}
	}
	if l.kind == "pricing" {
		out["name"], out["price"] = n.Name, n.Price
		return out
	}
	cells := cellsOf(was)
	if len(cells) < 2 {
		cells = make([]string, max(2, l.wide()))
	}
	cells[0], cells[len(cells)-1] = n.Name, n.Price
	list := make([]any, len(cells))
	for i, c := range cells {
		list[i] = c
	}
	out["cells"] = list
	delete(out, "image")
	delete(out, "alt")
	if n.Image != "" {
		out["image"], out["alt"] = n.Image, n.Alt
		if n.Alt == "" {
			out["alt"] = n.Name
		}
	}
	return out
}

// wide is how many boxes a row of the table has.
func (l List) wide() int {
	most := 0
	for _, r := range l.rows {
		row, _ := r.(map[string]any)
		most = max(most, len(cellsOf(row)))
	}
	return most
}

// elsewhere is a page whose other words follow. own is whether the list is on
// it, whose lines are as they were given.
func (l List) elsewhere(page map[string]any, own bool, says map[string]string, gone map[string]bool, shows map[string]Line) any {
	var walk func(path string, v any) any
	walk = func(path string, v any) any {
		switch t := v.(type) {
		case string:
			if now, ok := says[t]; ok && !section.IsLook(path) {
				return now
			}
			return t
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, e := range t {
				out[k] = walk(k, e)
			}
			// A card that is about one of them has its picture too.
			if title, _ := out["title"].(string); title != "" {
				if n, ok := shows[title]; ok && out["icon"] != nil {
					out["image"], out["alt"] = n.Image, n.Alt
					if n.Alt == "" {
						out["alt"] = n.Name
					}
				}
			}
			return out
		case []any:
			out := make([]any, 0, len(t))
			for _, e := range t {
				m, _ := e.(map[string]any)
				title, _ := m["title"].(string)
				if gone[title] && m["icon"] != nil && len(t) > 1 {
					continue // the card of something that is not sold any more
				}
				out = append(out, walk(path, e))
			}
			return out
		}
		return v
	}
	if !own {
		return walk("", page)
	}
	out := clone(page)
	parts, _ := out[section.Field].([]any)
	for i := range parts {
		if i != l.part {
			parts[i] = walk("", parts[i])
		}
	}
	return out
}

func clone(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func same(a, b any) bool {
	x, err := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err == nil && err2 == nil && string(x) == string(y)
}
