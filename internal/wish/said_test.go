// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/pricelist"
	"github.com/quilzo/quilzo/internal/section"
)

// ofOne is a web app somebody in said.txt has.
func ofOne(t testing.TB, name string) Site {
	t.Helper()
	table := func(caption string, lines ...string) any {
		rows := make([]any, 0, len(lines))
		for _, l := range lines {
			what, costs, _ := strings.Cut(l, " = ")
			rows = append(rows, map[string]any{"cells": []any{what, costs}})
		}
		return map[string]any{"table": map[string]any{"title": "What we sell", "caption": caption, "columns": []any{"What", "Price"}, "rows": rows}}
	}
	page := func(title, lead string, parts ...any) map[string]any {
		return map[string]any{"title": title, "hero": map[string]any{"title": title, "lead": lead, "cta_label": "Find us", "cta_href": "/visit", "image": "/media/bakery-door.jpg", "alt": "A door"}, "sections": parts}
	}
	prose := func(title string, says ...any) any {
		return map[string]any{"prose": map[string]any{"title": title, "paragraphs": says}}
	}
	shop := func(show string) any {
		return map[string]any{"business": map[string]any{"title": "Come and see us", "show": show}}
	}
	week := "monday: 08:00-17:00\ntuesday: 08:00-17:00\nwednesday: 08:00-17:00\nthursday: 08:00-17:00\nfriday: 08:00-17:00\nsaturday: 08:00-13:00"
	s := Site{Now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), Hours: true, Reach: true, Colours: []string{"Red", "Orange", "Gold", "Green", "Sea green", "Sky blue", "Blue", "Violet", "Pink", "Brown", "Grey"}}
	switch name {
	case "bakery":
		s.Name = "Hill Bakery"
		s.Pages = map[string]any{
			"index": page("Hill Bakery", "Fresh bread every morning, and our Christmas cake on Fridays.",
				map[string]any{"features": map[string]any{"title": "On the menu", "columns": "3", "items": []any{
					map[string]any{"icon": "star", "title": "Plum cake", "body": "With plums from our own garden."},
					map[string]any{"icon": "star", "title": "Country loaf", "body": "Baked for an hour."}}}}, shop("")),
			"menu":    page("Menu", "Served all day.", table("Cakes and bread", "Plum cake = 4.50", "Apple tart = 3.80", "Country loaf = 3.20", "Rye bread = 4.10", "Cinnamon buns = 2.20", "Coffee = 2.50", "Tea = 2.00")),
			"visit":   page("Visit", "Where to find us, and when we are open.", shop("hours"), prose("Getting here", "The bus stops at the door of the bakery.")),
			"about":   page("About", "A bakery on a hill.", prose("Our story", "My grandmother opened the bakery in 1962.", "We bake with flour from the mill next door.", "Every loaf is made by hand."), prose("Allergies", "Our nut cake has nuts in it. Ask us about the others.")),
			"contact": page("Contact", "Send us a message.", shop("reach")),
		}
		s.Card = map[string]string{"kind": "bakery", "reach": business.Visit, "phone": "+44 113 496 0000", "email": "hello@hillbakery.example", "street": "3 Mill Lane", "town": "Leeds", "country": "GB", "hours": week}
	case "baeckerei":
		s.Name = "Bäckerei Huber"
		s.Pages = map[string]any{
			"index": page("Bäckerei Huber", "Brot, jeden Tag frisch gebacken.", shop("")),
			"menu":  page("Brot und Kuchen", "", table("Preise", "Zwetschkenkuchen = 4,50 €", "Apfelstrudel = 4,20 €", "Hausbrot = 5,10 €")),
		}
		s.Card = map[string]string{"kind": "bakery", "reach": business.Visit, "phone": "+43 1 111 11 11", "street": "Hauptstraße 1", "town": "Linz", "postcode": "4020", "country": "AT", "hours": strings.ReplaceAll(week, "08:00", "07:00")}
	case "momo":
		s.Name = "Everest Momo"
		s.Pages = map[string]any{
			"index": page("Everest Momo", "Steamed while you wait.", shop("")),
			"menu":  page("Menu", "From eleven to nine.", table("Food", "Buff momo = Rs 220", "Chicken momo = Rs 240", "Veg momo = Rs 160", "Milk tea = Rs 40")),
		}
		s.Card = map[string]string{"kind": "restaurant", "reach": business.Visit, "phone": "+977 1 444 0000", "town": "Kathmandu", "country": "NP", "hours": "sunday: 10:00-18:00\n" + week}
	case "plumber":
		s.Name = "Tom's Plumbing"
		s.Pages = map[string]any{
			"index":    page("Tom's Plumbing", "Leeds and round about, day and night."),
			"services": page("What I do", "Prices before tax.", table("Jobs", "Call out = 50", "Boiler service = 85", "New boiler = 2,200", "Radiators = 120"), shop("reach")),
		}
		s.Card = map[string]string{"kind": "plumber", "reach": business.Come, "area": "Leeds", "phone": "+44 7700 900000"}
		s.Hours = false
	case "pots":
		s.Name = "Anna makes pots"
		s.Pages = map[string]any{
			"index":   page("Anna makes pots", "Cups and bowls, turned by hand in a shed by the river."),
			"work":    page("Work", "Some I like.", map[string]any{"gallery": map[string]any{"title": "This year", "items": []any{map[string]any{"image": "/media/a.jpg", "alt": "A blue bowl", "caption": "The blue bowl"}}}}),
			"contact": page("Contact", "Write to me.", shop("reach")),
		}
		s.Card = map[string]string{"kind": "other", "reach": business.Online, "email": "hello@pots.example"}
		s.Hours = false
	default:
		t.Fatalf("there is no web app %q", name)
	}
	s.Called = func(page string) string {
		m, _ := s.Pages[page].(map[string]any)
		title, _ := m["title"].(string)
		return title
	}
	s.Places = func(said string) []Place {
		if strings.Contains(said, "pic") || strings.Contains(said, "photo") || strings.Contains(said, "page") {
			return []Place{{Label: "Somewhere", On: OnScreens, Path: "/somewhere"}}
		}
		if strings.Contains(said, "online") {
			return []Place{{Label: "Put it online", On: OnOnline, Path: "/online"}}
		}
		return nil
	}
	return s
}

// comesTo is what a reply does to a web app, in the words of said.txt. It looks
// at the web app after it, and not at what the reply says of itself.
func comesTo(t testing.TB, s Site, r Reply) string {
	t.Helper()
	switch r.Kind {
	case Unknown:
		return "nothing"
	case Look:
		if len(r.Places) == 0 {
			t.Errorf("it leads nowhere: %+v", r)
			return "at"
		}
		return "at " + r.Places[0].On
	case Answer:
		return "answer " + r.Say
	case Undo, Online:
		return string(r.Kind)
	}
	var out []string
	now := s.with(r)
	a, _ := pricelist.Find(s.Pages)
	b, _ := pricelist.Find(now.Pages)
	left := slices.Clone(b.Lines)
	for _, was := range a.Lines {
		at := slices.IndexFunc(left, func(n pricelist.Line) bool { return n.Name == was.Name })
		if at < 0 {
			// The one that stands in its place, where the list is as long.
			if len(a.Lines) == len(b.Lines) && b.Lines[was.At].Price == was.Price {
				out = append(out, "name "+was.Name+" "+b.Lines[was.At].Name)
				left = slices.DeleteFunc(left, func(n pricelist.Line) bool { return n.Name == b.Lines[was.At].Name })
				continue
			}
			out = append(out, "gone "+was.Name)
			continue
		}
		if left[at].Price != was.Price {
			out = append(out, "price "+was.Name+" "+left[at].Price)
		}
		left = slices.Delete(left, at, at+1)
	}
	for _, n := range left {
		out = append(out, "add "+n.Name+" "+n.Price)
	}
	days := func(c map[string]string) map[string]string {
		out := map[string]string{}
		for _, l := range strings.Split(c["hours"], "\n") {
			d, h, _ := strings.Cut(l, ": ")
			out[strings.ToLower(d)] = h
		}
		return out
	}
	was, is := days(s.Card), days(now.Card)
	for _, d := range business.DayNames() {
		d = strings.ToLower(d)
		switch {
		case was[d] == is[d]:
		case is[d] == "":
			out = append(out, "hours "+d+" closed")
		default:
			out = append(out, "hours "+d+" "+is[d])
		}
	}
	for _, l := range strings.Split(now.Card["special"], "\n") {
		if l != "" && !strings.Contains(s.Card["special"], l) {
			from, to := spanOf(l)
			_, h, _ := strings.Cut(l, ": ")
			out = append(out, "days "+from+" "+to+" "+h)
		}
	}
	for _, f := range business.Fields {
		if k := f.Key; k != "hours" && k != "special" && now.Card[k] != s.Card[k] {
			out = append(out, strings.TrimSpace(k+" "+now.Card[k]))
		}
	}
	for _, name := range now.pageNames() {
		was := map[string]bool{}
		section.Texts(s.Pages[name], func(path, text string) { was[path+"\n"+text] = true })
		section.Texts(now.Pages[name], func(path, text string) {
			if !was[path+"\n"+text] && !strings.Contains(path, ".table.") && r.Lines == nil {
				out = append(out, "text "+name+" "+text)
			}
		})
	}
	if r.Colour != "" {
		out = append(out, "colour "+r.Colour)
	}
	if r.Page != "" {
		out = append(out, "page "+r.Page)
	}
	if now.Name != s.Name {
		out = append(out, "called "+now.Name)
	}
	return strings.Join(out, "; ")
}

// saidBy is one line of the file.
type saidBy struct{ who, site, said, wants string }

func everythingSaid(t testing.TB, file string) []saidBy {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []saidBy
	who, site := "", ""
	for _, l := range strings.Split(string(b), "\n") {
		if head, ok := strings.CutPrefix(l, "== "); ok {
			who, site, _ = strings.Cut(head, " | ")
			continue
		}
		said, wants, ok := strings.Cut(l, " => ")
		if !ok || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, saidBy{who, site, said, wants})
	}
	return out
}

// judged reads every line of a file, and says how many of the wishes in it were
// understood. A change that was not wished for fails the test, whatever else.
func judged(t *testing.T, file string) (wishes, understood int) {
	t.Helper()
	all := everythingSaid(t, file)
	for _, one := range all {
		s := ofOne(t, one.site)
		r := Read(s, one.said)
		got := comesTo(t, s, r)
		right := got == one.wants
		if says, ok := strings.CutPrefix(one.wants, "answer "); ok {
			right = r.Kind == Answer && strings.Contains(r.Say, says)
		}
		changes := r.Kind == Change || r.Kind == Undo || r.Kind == Online
		if changes && !right {
			t.Errorf("WRONG: %s\n  said   %s\n  wanted %s\n  got    %s", one.who, one.said, one.wants, got)
		}
		if changes && (len(r.Changes) == 0 && r.Kind == Change || r.Say == "") {
			t.Errorf("%q changes something and does not say what: %+v", one.said, r)
		}
		if one.wants == "nothing" {
			continue
		}
		wishes++
		if right {
			understood++
		} else {
			t.Logf("not understood: %-70s %s  (%s)", one.said, one.wants, got)
		}
	}
	if len(all) == 0 {
		t.Fatal("nobody said anything")
	}
	t.Logf("%d sentences, %d of them wishes, %d understood: %d in 100", len(all), wishes, understood, understood*100/wishes)
	return wishes, understood
}

func TestWhatTenPeopleSayIsNeverTakenWrongly(t *testing.T) {
	wishes, understood := judged(t, "testdata/said.txt")
	if understood*100 < wishes*60 {
		t.Errorf("only %d of %d are understood", understood, wishes)
	}
}

// The rules were mended on what stands in said.txt. What stands here was said
// afterwards, and a rule is changed for it only where it did something wrong.
func TestWhatIsSaidLaterIsNeverTakenWrongly(t *testing.T) {
	wishes, understood := judged(t, "testdata/saidlater.txt")
	if understood*100 < wishes*60 {
		t.Errorf("only %d of %d are understood", understood, wishes)
	}
}
