// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image/color"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/store"
)

// What somebody sells, from the card to what a visitor and a search get of it,
// in the whole program as one person has it.

var (
	lineOnCard  = regexp.MustCompile(`(?s)<li data-line[^>]*>(.*?)</li>`)
	boxOfLine   = regexp.MustCompile(`^g-[^-]+-(.+)$`)
	stockOnCard = regexp.MustCompile(`(?s)<select name="g-[^"]*-stock"[^>]*>.*?<option value="([^"]*)" selected`)
	saysOfLine  = regexp.MustCompile(`data-note>([^<]*)<`)
	areaOfLine  = regexp.MustCompile(`(?s)<textarea[^>]*>(.*?)</textarea>`)
)

// sellingDesk is a web app of one person who sells something.
type sellingDesk struct {
	*oneDeskRun
	root, templates string
}

func sellsSomething(t *testing.T, kind string) *sellingDesk {
	t.Helper()
	dir := t.TempDir()
	r := &sellingDesk{insideStudio(t, dir), filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")}
	if code, _, page := r.press("/build", url.Values{"kind": {kind}, "name": {"Hill Bakery"}}); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, wordsIn(page))
	}
	return r
}

// sold is each line of what is sold as the card has it, by its name.
func (r *sellingDesk) lines() map[string]map[string]string {
	r.t.Helper()
	_, _, page := r.get("/found")
	_, part, ok := strings.Cut(page, "data-goods")
	if !ok {
		r.t.Fatalf("nothing is sold on the card: %.300s", wordsIn(page))
	}
	part, _, _ = strings.Cut(part, "</section>")
	out := map[string]map[string]string{}
	for _, li := range lineOnCard.FindAllStringSubmatch(part, -1) {
		line := map[string]string{}
		for _, box := range boxOnCard.FindAllString(li[1], -1) {
			n, v := nameOfBox.FindStringSubmatch(box), saysInBox.FindStringSubmatch(box)
			if n == nil || v == nil {
				continue
			}
			if m := boxOfLine.FindStringSubmatch(n[1]); m != nil {
				line[m[1]] = html.UnescapeString(v[1])
			}
		}
		if m := stockOnCard.FindStringSubmatch(li[1]); m != nil {
			line["stock"] = m[1]
		}
		if m := saysOfLine.FindStringSubmatch(li[1]); m != nil {
			line["note"] = html.UnescapeString(m[1])
		}
		if m := areaOfLine.FindStringSubmatch(li[1]); m != nil {
			line["about"] = html.UnescapeString(m[1])
		}
		if line["name"] != "" {
			out[line["name"]] = line
		}
	}
	return out
}

// writes sends boxes of the card, as the window does when one is left.
func (r *sellingDesk) writes(form url.Values) string {
	r.t.Helper()
	code, _, page := r.press("/found/do", form)
	if code != http.StatusOK || strings.Contains(page, "shopcard-said bad") {
		r.t.Fatalf("the card: %d %.400s", code, wordsIn(page))
	}
	return page
}

// puts writes a line of its own, and sets the boxes of one that is there.
func (r *sellingDesk) puts(boxes ...string) { r.t.Helper(); r.writes(lineSent("new0", "", boxes...)) }

func (r *sellingDesk) sets(name string, boxes ...string) {
	r.t.Helper()
	line, ok := r.lines()[name]
	if !ok {
		r.t.Fatalf("%q is not on the card", name)
	}
	r.writes(lineSent("0", line["id"], boxes...))
}

func lineSent(key, id string, boxes ...string) url.Values {
	form := url.Values{"g": {key}, "g-" + key + "-id": {id}}
	for i := 0; i < len(boxes); i += 2 {
		form.Set("g-"+key+"-"+boxes[i], boxes[i+1])
	}
	return form
}

// online puts it online as a whole, and gives the finished web app.
func (r *sellingDesk) online() map[string][]byte {
	r.t.Helper()
	if code, said := r.publish(nil); code != http.StatusOK {
		r.t.Fatalf("%d %.300s", code, said)
	}
	done, err := finishSite(r.root, r.templates, shopAt)
	if err != nil {
		r.t.Fatal(err)
	}
	return done.Files
}

func (r *sellingDesk) photo(w, h int) string {
	r.t.Helper()
	_, _, answer := r.sendsFileAs("/media/upload", url.Values{"alt": {"A plum cake on a plate"}}, "file",
		map[string][]byte{"cake.png": aPhoto(r.t, w, h, color.RGBA{120, 30, 90, 255})})
	var up struct{ ID string }
	if err := json.Unmarshal([]byte(answer), &up); err != nil || up.ID == "" {
		r.t.Fatalf("the photo: %.300s", answer)
	}
	return "/media/" + up.ID
}

// A menu of an earlier version, which stands as words on a page, becomes
// things with a record each in one press: nothing that was on it is gone, a
// price that is no amount of money stays the words it was and is said, and
// the page is as it was before after one more press.
func TestAListInWordsIsTakenOverAndCanBeTakenBack(t *testing.T) {
	r := sellsSomething(t, "business")
	menu := map[string]any{"title": "Menu", "description": "What we bake.", "sections": []any{
		map[string]any{"prose": map[string]any{"paragraphs": []any{"Served from eight."}}},
		map[string]any{"table": map[string]any{"title": "Bread and cake", "caption": "What we bake, with prices",
			"columns": []any{"What", "In a few words", "Price"}, "rows": []any{
				map[string]any{"cells": []any{"Plum cake", "With plums from the hill", "£4.50"}},
				map[string]any{"cells": []any{"Rye loaf", "Baked for an hour", "3"}},
				map[string]any{"cells": []any{"Wedding cake", "Made for the day", "from £80"}}}}},
		map[string]any{"prose": map[string]any{"paragraphs": []any{"Ask us about flour."}}},
	}}
	putDraftPage(t, r.root, "menu", menu)
	_, _, card := r.get("/found")
	if !strings.Contains(card, `value="take"`) {
		t.Fatalf("the card does not offer to take the list over: %.600s", wordsIn(card))
	}

	// Without a country nobody knows what "3" is, and nothing is guessed.
	if _, _, page := r.press("/found/do", url.Values{"do": {"take"}}); !strings.Contains(page, "Choose your country first") {
		t.Fatalf("it takes a price in no money: %.300s", wordsIn(page))
	}
	r.writes(url.Values{"country": {"GB"}, "phone": {"+44 113 496 0000"}})
	r.writes(url.Values{"do": {"take"}})

	got := r.lines()
	want := map[string][3]string{"Plum cake": {"4.50", "With plums from the hill", ""}, "Rye loaf": {"3.00", "Baked for an hour", ""},
		"Wedding cake": {"from £80", "Made for the day", "one price"}}
	if len(got) != len(want) {
		t.Errorf("%d things were taken over: %v", len(got), got)
	}
	for name, w := range want {
		l := got[name]
		if l["price"] != w[0] || l["about"] != w[1] || w[2] != "" && !strings.Contains(l["note"], w[2]) || w[2] == "" && strings.Contains(l["note"], "price") {
			t.Errorf("%s is %v on the card, want %v", name, l, w)
		}
	}
	_, _, page := r.get("/preview/menu?plain=1")
	for _, said := range []string{"Served from eight.", "Bread and cake", "What we bake, with prices", "Plum cake", "With plums from the hill", "£4.50",
		"Rye loaf", "£3", "Wedding cake", "from £80", "Ask us about flour."} {
		if !strings.Contains(html.UnescapeString(page), said) {
			t.Errorf("%q is gone from the page", said)
		}
	}

	r.writes(url.Values{"do": {"undo"}})
	pages, err := draftPages(r.root)
	if err != nil {
		t.Fatal(err)
	}
	was, _ := json.Marshal(menu)
	is, _ := json.Marshal(pages["menu"])
	var a, b any
	_, _ = json.Unmarshal(was, &a), json.Unmarshal(is, &b)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("taken back, the page is %s, was %s", is, was)
	}
	if _, _, card := r.get("/found"); !strings.Contains(card, `value="take"`) || strings.Contains(card, "data-goods") {
		t.Errorf("taken back, the card still has the things: %.600s", wordsIn(card))
	}
}

// A new name gives a thing a new address for as long as nobody can have it,
// and leaves it alone once it was online.
func TestANewNameKeepsTheAddressThatWasOnline(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Plum cake", "price", "4.50")
	r.sets("Plum cake", "name", "Plum tart")
	files := r.online()
	if pageOf(files, "product/plum-tart") == "" {
		t.Fatalf("the thing has no page by its name: %v", namesLike(files, "product"))
	}
	r.sets("Plum tart", "name", "Damson tart")
	files = r.online()
	page := pageOf(files, "product/plum-tart")
	if !strings.Contains(page, "<h1>Damson tart</h1>") || strings.Contains(page, "Plum tart") {
		t.Errorf("its old address does not open it under its new name: %v %.300s", namesLike(files, "product"), wordsIn(page))
	}
	if n := len(namesLike(files, "product/")); n != 1 {
		t.Errorf("one thing has %d pages: %v", n, namesLike(files, "product/"))
	}
}

// read is the words of a finished page.
func read(page string) string {
	return strings.TrimSpace(html.UnescapeString(spaces.ReplaceAllString(notWords.ReplaceAllString(page, " "), " ")))
}

// pageOf is the finished page at an address.
func pageOf(files map[string][]byte, at string) string { return string(files[at+"/index.html"]) }

func namesLike(files map[string][]byte, begins string) []string {
	var out []string
	for name := range files {
		if strings.HasPrefix(name, begins) && strings.HasSuffix(name, ".html") {
			out = append(out, name)
		}
	}
	return out
}

// Whether it can be had, and who makes it, is said once and is the same
// wherever it is read; and nothing is claimed that nobody said.
func TestStockAndMakerAreTheSameInFivePlaces(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"US"}})
	r.puts("name", "Plum cake", "price", "4.50", "image", r.photo(800, 600))
	for _, c := range []struct {
		stock, maker     string
		said, page, word string
		brand            string
	}{
		{"in_stock", "own", "in_stock", "in_stock", "", "Hill Bakery"},
		// A shopping search has no word for something made to order that can be
		// ordered now, and its own pages say to call that in stock.
		{"made_to_order", "bought", "in_stock", "in_stock", "Made to order", ""},
		{"sold_out", "used", "out_of_stock", "out_of_stock", "Sold out", ""},
	} {
		r.sets("Plum cake", "stock", c.stock)
		r.writes(url.Values{"maker": {c.maker}})
		if got := r.lines()["Plum cake"]["stock"]; got != c.stock {
			t.Errorf("the card says %q, want %q", got, c.stock)
		}
		files := r.online()
		at := fivePlaces(t, r.oneDeskRun, files, "Plum cake")
		for _, place := range []string{"/products.xml", "/products.jsonl", "the page's hidden data"} {
			if got := at[place]; got.stock != c.said || got.brand != c.brand {
				t.Errorf("%s, %s: %s says %q of %q, want %q of %q", c.stock, c.maker, place, got.stock, got.brand, c.said, c.brand)
			}
		}
		page := pageOf(files, "product/plum-cake")
		if c.word != "" && !strings.Contains(read(page), c.word) {
			t.Errorf("its page does not say %q: %.300s", c.word, read(page))
		}
		for _, list := range []string{"products.xml", "products.jsonl"} {
			says := string(files[list])
			if strings.Contains(says, "identifier_exists") || (strings.Contains(says, "condition") && !strings.Contains(says, "used")) != (c.maker != "used" && strings.Contains(says, "condition")) {
				t.Errorf("%s: %s claims what nobody said: %s", c.maker, list, says)
			}
			if used := strings.Contains(says, "used"); used != (c.maker == "used") {
				t.Errorf("%s: %s says used: %v", c.maker, list, used)
			}
		}
	}
}

// A new shop shows its maker three examples, which say that they are; nobody
// else ever sees one, and an empty shop says that it is coming.
func TestTheExamplesOfAShopAreNeverOnline(t *testing.T) {
	r := sellsSomething(t, "shop")
	_, _, page := r.get("/preview/shop?plain=1&waits=1")
	if n := strings.Count(page, "Example"); n < 3 {
		t.Fatalf("there are %d examples in its preview: %.400s", n, wordsIn(page))
	}
	_, _, review := r.get("/review")
	if !strings.Contains(review, "/found#h-goods") {
		t.Errorf("before going online nothing says that the shop is empty: %.600s", wordsIn(review))
	}
	files := r.online()
	for name, body := range files {
		if strings.Contains(string(body), "Example") || strings.HasPrefix(name, "product/") || strings.Contains(string(body), "<item>") {
			t.Errorf("an example is online, in %s", name)
		}
	}
	if shop := pageOf(files, "shop"); !strings.Contains(read(shop), "Coming soon") || strings.Contains(shop, "with its price") {
		t.Errorf("an empty shop says %.300s", read(shop))
	}
	// With one thing in it the examples are gone from the preview as well.
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Plum cake", "price", "4.50")
	if _, _, page := r.get("/preview/shop?plain=1&waits=1"); strings.Contains(page, "Example") || !strings.Contains(page, "Plum cake") {
		t.Errorf("with one thing in it the shop shows %.300s", wordsIn(page))
	}
}

// Any web app can begin to sell, and stop as if it never had. A line that
// was not sent is not touched, and a photo that is too small is said.
func TestAWebAppBeginsToSellAndTakesItBack(t *testing.T) {
	r := sellsSomething(t, "portfolio")
	before, err := draftPages(r.root)
	if err != nil {
		t.Fatal(err)
	}
	r.writes(url.Values{"do": {"sell"}})
	now, _ := draftPages(r.root)
	if now[goods.Page] == nil || now[goods.Each] == nil {
		t.Fatalf("it has no page to sell on: %v", now)
	}
	if _, _, page := r.get("/preview/index?plain=1"); !strings.Contains(page, "/"+goods.Page+`"`) && !strings.Contains(page, "/"+goods.Page+"?") {
		t.Errorf("its menu does not lead there: %.300s", page)
	}
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Print", "price", "20", "image", r.photo(300, 200))
	r.puts("name", "Poster", "price", "12")
	r.sets("Poster", "price", "14")
	got := r.lines()
	if got["Print"]["price"] != "20.00" || got["Poster"]["price"] != "14.00" {
		t.Errorf("the card has %v", got)
	}
	if !strings.Contains(got["Print"]["note"], "This photo is small") || got["Poster"]["note"] != "" {
		t.Errorf("of a small photo it says %q, and of none %q", got["Print"]["note"], got["Poster"]["note"])
	}
	for range 5 { // the price, two lines, the country, and the beginning
		r.writes(url.Values{"do": {"undo"}})
	}
	after, _ := draftPages(r.root)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("taken back, its pages are %v, were %v", after, before)
	}
	if _, _, page := r.get("/preview/index?plain=1"); strings.Contains(page, "/"+goods.Page+`"`) || strings.Contains(page, "/"+goods.Page+"?") {
		t.Error("the menu still leads to a page that is gone")
	}
}

// Payments says where the shop stands and has one thing to do next, and what
// is sold needs no choosing there.
func TestPaymentsHasOneWayOn(t *testing.T) {
	r := sellsSomething(t, "shop")
	says := func(when, heading, leads string) {
		t.Helper()
		_, _, page := r.get("/pay")
		main := mainPart.FindString(page)
		if !strings.Contains(main, heading) || !strings.Contains(main, leads) {
			t.Errorf("%s, Payments has no %q and %q: %.600s", when, heading, leads, wordsIn(page))
		}
		for _, not := range []string{`href="/records`, "What do you sell?", "site.catalogue", "catalogue", "What people send"} {
			if strings.Contains(main, not) {
				t.Errorf("%s, Payments says %q", when, not)
			}
		}
		if n := strings.Count(main, `class="btn"`); n > 1 {
			t.Errorf("%s, Payments has %d ways on", when, n)
		}
	}
	says("with nothing in the shop", "First, what you sell", `href="/found#h-goods"`)
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Plum cake", "price", "4.50")
	says("before it is online", "Put your web app online first", `href="/review"`)
	r.online()
	says("once it is online", "Let people pay with a card", `name="key" type="password"`)
}

// Three hundred things are a shop, and not too many for a page or a list.
func TestThreeHundredThingsAreAShop(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"US"}})
	took := func(what string, most time.Duration, do func()) {
		t.Helper()
		from := time.Now()
		do()
		if d := time.Since(from); d > most {
			t.Errorf("%s took %v", what, d)
		} else {
			t.Logf("%s took %v", what, d.Round(time.Millisecond))
		}
	}
	form := url.Values{}
	for i := range 300 {
		for k, v := range lineSent(fmt.Sprint("new", i), "", "name", fmt.Sprintf("Cup number %d", i+1), "price", fmt.Sprint(i+1)) {
			form[k] = append(form[k], v...)
		}
	}
	// Long enough for a slow computer that does other work, and short enough
	// that what grows with each thing in the shop is found out.
	took("writing 300 lines", 20*time.Second, func() { r.writes(form) })
	took("opening the card", 5*time.Second, func() {
		if n := len(r.lines()); n != 300 {
			t.Fatalf("%d things are on the card", n)
		}
	})
	took("changing one price", 5*time.Second, func() { r.sets("Cup number 250", "price", "9") })
	var files map[string][]byte
	took("putting it online", 60*time.Second, func() { files = r.online() })
	if n := strings.Count(string(files["products.xml"]), "<item>"); n != 0 {
		t.Errorf("%d things without a photo are in the list for shopping searches, which takes none", n)
	}
	if n := len(namesLike(files, "product/")); n != 300 {
		t.Errorf("%d things have a page", n)
	}
	if n := strings.Count(pageOf(files, "shop"), `href="/product/`); n < 300 {
		t.Errorf("%d things stand on the page of the shop", n)
	}
}

// An assistant that is asked for another price says the price and no more: the
// rest of the thing stays, its address too, and it is the record the card has.
func TestAnAssistantWritesTheRecordTheCardHas(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Plum cake", "price", "4.50", "about", "With plums.", "image", r.photo(600, 600))
	was := r.lines()["Plum cake"]

	s, err := open(r.root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(r.root, s, theOwner(t, r.root), r.templates)
	write := func(id string, fields map[string]any) string {
		t.Helper()
		args := map[string]any{"operation": "write_record", "arguments": map[string]any{"collection": "products", "fields": fields, "id": id}}
		params, _ := json.Marshal(map[string]any{"name": "quilzo_write", "arguments": args})
		b, _ := json.Marshal(srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}))
		return string(b)
	}
	if said := write(was["id"], map[string]any{"price": "£5", "slug": "another-address"}); !strings.Contains(said, "wrote ") {
		t.Fatalf("another price: %s", said)
	}
	if said := write("", map[string]any{"name": "Plum cake", "price": "3"}); !strings.Contains(said, "wrote ") {
		t.Fatalf("one more: %s", said)
	}
	tree, err := draftTree(s)
	if err != nil {
		t.Fatal(err)
	}
	recs, _, err := collection.List(s, tree, "products", collection.Query{})
	if err != nil {
		t.Fatal(err)
	}
	all := goods.In(recs)
	if len(all) != 2 {
		t.Fatalf("there are %d things", len(all))
	}
	a, b := all[0], all[1]
	if a.Price != 500 || a.Currency != "GBP" || a.About != "With plums." || a.Image != was["image"] || a.Slug != "plum-cake" {
		t.Errorf("after another price it is %+v", a)
	}
	if b.Price != 300 || b.Currency != "GBP" || b.Slug != "plum-cake-2" || b.Stock != goods.InStock || b.Place <= a.Place {
		t.Errorf("the new one is %+v", b)
	}
}

// A new web app in the place of a shop begins with nothing of it, and what
// was there is whole when somebody goes back to it.
func TestANewShopBeginsWithNothingOfTheLast(t *testing.T) {
	for first, sell := range map[string]bool{"shop": false, "portfolio": true} {
		t.Run(first, func(t *testing.T) {
			r := sellsSomething(t, first)
			if sell {
				r.writes(url.Values{"do": {"sell"}})
			}
			r.writes(url.Values{"shop-country": {"GB"}})
			r.puts("name", "Plum cake", "price", "4.50")
			if code, at, page := r.press("/build", url.Values{"kind": {"shop"}, "name": {"Second"}, "replace": {"1"}}); code != http.StatusOK || !strings.HasPrefix(at, "/found") {
				t.Fatalf("%d at %s: %.400s", code, at, wordsIn(page))
			}
			if got := r.lines(); len(got) != 0 {
				t.Errorf("the new shop has %v in it", got)
			}
			files := r.online()
			for name, body := range files {
				if strings.Contains(string(body), "Plum cake") {
					t.Errorf("the thing of the last shop is online, in %s", name)
				}
			}
			back := slices.DeleteFunc(r.toGoBackTo(), func(f url.Values) bool { return !f.Has("was") })
			if len(back) == 0 {
				t.Fatal("there is nothing to go back to")
			}
			if code, _, page := r.press("/rollback", back[0]); code != http.StatusOK {
				t.Fatalf("going back: %d %.300s", code, wordsIn(page))
			}
			if l := r.lines()["Plum cake"]; l["price"] != "4.50" {
				t.Errorf("after going back the card has %v", r.lines())
			}
		})
	}
}

// A computer that stopped while a web app was made leaves what was written by
// then: a type, a place for the things and a list, and no web app they belong
// to. One that sells is made all the same, also as the first one there is.
// What somebody keeps in a list of that name is not let go of for it.
func TestWhatAStoppedMakingLeftIsInNobodysWay(t *testing.T) {
	for _, c := range []struct {
		name, first  string
		lists, holds bool
	}{{"the first one", "", false, false}, {"the first one, with its list", "", true, false},
		{"another one", "portfolio", false, false}, {"another one, with its list", "portfolio", true, false},
		{"somebody keeps things there", "portfolio", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, ".quilzo")
			r := insideStudio(t, dir)
			if c.first != "" {
				r.press("/build", url.Values{"kind": {c.first}, "name": {"Ana Draws"}})
			}
			r.end(t)
			types, err := schema.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(types.Registry.Add(goods.Kind()), types.BindCollection(goods.Collection, goods.Type), types.Save()); err != nil {
				t.Fatal(err)
			}
			if c.lists {
				set, err := loadListings(root)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(set.Add(goods.List()), saveListings(root, set)); err != nil {
					t.Fatal(err)
				}
			}
			if c.holds {
				cake := goods.Product{Name: "Plum cake", Slug: "plum-cake", Place: 1}
				if _, err := putCheckedRecords(root, goods.Collection, []map[string]any{cake.Record().Fields}, theOwner(t, root)); err != nil {
					t.Fatal(err)
				}
			}
			r = insideStudio(t, dir)
			code, at, page := r.press("/build", url.Values{"kind": {"shop"}, "name": {"Hill Shop"}, "replace": {"1"}})
			if c.holds {
				if code == http.StatusOK && isMade(at) {
					t.Errorf("it took the place of what somebody keeps: %s", at)
				}
				if set, err := loadListings(root); err != nil || !slices.Contains(set.Names(), goods.Listing) {
					t.Errorf("their list is gone: %v", err)
				}
				return
			}
			if code != http.StatusOK || !isMade(at) {
				t.Fatalf("it cannot be made: %d %s %.400s", code, at, wordsIn(page))
			}
			shop := &sellingDesk{r, root, filepath.Join(dir, "templates")}
			shop.writes(url.Values{"shop-country": {"GB"}})
			shop.puts("name", "Plum cake", "price", "4.50")
			if l := shop.lines()["Plum cake"]; l["price"] != "4.50" {
				t.Errorf("on the card: %v", shop.lines())
			}
		})
	}
}

// A price that came without any money waits until its owner says where they
// are, and is one then: they wrote the figures, and nobody guessed them.
func TestAPriceWithoutMoneyWaitsForTheCountry(t *testing.T) {
	r := sellsSomething(t, "shop")
	s, err := open(r.root)
	if err != nil {
		t.Fatal(err)
	}
	p := goods.Product{Name: "Plum cake", Slug: "plum-cake", Words: "4,50", Place: 1}
	if err := s.Together(func(tx *store.Store) error {
		tree, err := draftTree(tx)
		if err != nil {
			return err
		}
		next, _, err := collection.Put(tx, tree, "products", p.Record(), time.Now(), recordGate(r.root))
		if err != nil {
			return err
		}
		return commitTreeNoLock(tx, next, "records: bring one", "dana")
	}); err != nil {
		t.Fatal(err)
	}
	if l := r.lines()["Plum cake"]; l["price"] != "4,50" {
		t.Fatalf("before the country is said it is %v", l)
	}
	r.writes(url.Values{"shop-country": {"DE"}})
	if l := r.lines()["Plum cake"]; l["price"] != "4.50" || strings.Contains(l["note"], "price") {
		t.Errorf("once it is said it is %v", l)
	}
}

// Whoever looks for a thing by its name is led to its line on the card.
func TestASearchFindsWhatIsSold(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Plum cake", "price", "4.50")
	r.puts("name", "Honey cake", "price", "6")
	r.puts("name", "Rye loaf", "price", "3")
	lines := r.lines()
	at := func(name string) string { return "/found?more=" + lines[name]["id"] + "#thing-" + lines[name]["id"] }
	for said, want := range map[string][]string{
		"change the price of the plum cake": {"Plum cake"},
		"photo of rye loaf":                 {"Rye loaf"},
		"cake":                              {"Plum cake", "Honey cake"},
		"price":                             nil,
	} {
		_, _, answer := r.get("/find?few=1&q=" + url.QueryEscape(said))
		var hits []struct{ Label, Href string }
		if err := json.Unmarshal([]byte(answer), &hits); err != nil || len(hits) < len(want) {
			t.Fatalf("%q: %v %.300s", said, err, answer)
		}
		for i, name := range want {
			if hits[i].Href != at(name) || !strings.HasPrefix(hits[i].Label, name+", £") {
				t.Errorf("%q leads to %+v, and not to %s", said, hits[i], name)
			}
		}
		if n := strings.Count(answer, "#thing-"); n != len(want) {
			t.Errorf("%q finds %d things", said, n)
		}
	}
	if code, _, page := r.get(strings.Split(at("Plum cake"), "#")[0]); code != http.StatusOK || !strings.Contains(page, `id="thing-`+lines["Plum cake"]["id"]) {
		t.Errorf("its line is not there: %d", code)
	}
}
