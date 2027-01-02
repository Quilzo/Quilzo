// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"encoding/xml"
	"html"
	"image/color"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// shopAt is the address the finished web app of these tests will have.
const shopAt = "https://hill.example"

var (
	boxOnCard = regexp.MustCompile(`<(?:input|select|textarea)\b[^>]*>`)
	nameOfBox = regexp.MustCompile(`\sname="([^"]*)"`)
	saysInBox = regexp.MustCompile(`\svalue="([^"]*)"`)
	fileNamed = regexp.MustCompile(`(?:https://hill\.example)?(/media/[0-9a-f]{64}[a-z0-9.]*)`)
	scripts   = regexp.MustCompile(`(?s)<script\b.*?</script>`)
	goesTo    = regexp.MustCompile(`\s(?:href|src)="(?:https://hill\.example)?(/[^"#?]*)`)
	inScript  = regexp.MustCompile(`(?s)<script.*?</script>`)
	inHidden  = regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)
)

// soldBoxes is the first line of what is sold on a card: what each of its
// boxes is sent as, and what it says.
func soldBoxes(t *testing.T, page string) (names, says map[string]string) {
	t.Helper()
	_, part, ok := strings.Cut(page, "data-sells")
	if !ok {
		t.Fatalf("nothing can be sold on the card: %.300s", wordsIn(page))
	}
	names, says = map[string]string{}, map[string]string{}
	for _, box := range boxOnCard.FindAllString(part, -1) {
		m := nameOfBox.FindStringSubmatch(box)
		if m == nil {
			continue
		}
		for _, what := range []string{"name", "price", "image"} {
			if strings.HasSuffix(m[1], "-"+what) && names[what] == "" {
				names[what] = m[1]
				if v := saysInBox.FindStringSubmatch(box); v != nil {
					says[what] = html.UnescapeString(v[1])
				}
			}
		}
	}
	return names, says
}

// sold is one product as one of the places says it.
type sold struct{ name, price, money, stock, brand, picture string }

// fivePlaces reads one product from the card, its page, what its page tells a
// search engine, and both lists.
func fivePlaces(t *testing.T, r *oneDeskRun, files map[string][]byte, called string) map[string]sold {
	t.Helper()
	out := map[string]sold{}

	_, _, card := r.get("/found")
	_, says := soldBoxes(t, card)
	out["the card"] = sold{name: says["name"], price: says["price"], picture: strings.TrimPrefix(says["image"], "/media/")}

	var x struct {
		Items []struct {
			Title string `xml:"title"`
			Link  string `xml:"link"`
			Price string `xml:"http://base.google.com/ns/1.0 price"`
			Stock string `xml:"http://base.google.com/ns/1.0 availability"`
			Brand string `xml:"http://base.google.com/ns/1.0 brand"`
			Image string `xml:"http://base.google.com/ns/1.0 image_link"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(files["products.xml"], &x); err != nil {
		t.Fatalf("there is no list for shopping searches: %v %.200s", err, files["products.xml"])
	}
	page := ""
	for _, it := range x.Items {
		if it.Title == called {
			n, money, _ := strings.Cut(it.Price, " ")
			out["/products.xml"] = sold{it.Title, n, money, it.Stock, it.Brand, strings.TrimPrefix(it.Image, shopAt+"/media/")}
			page = strings.TrimPrefix(it.Link, shopAt+"/")
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(string(files["products.jsonl"])), "\n") {
		var it map[string]any
		if json.Unmarshal([]byte(line), &it) != nil || it["title"] != called {
			continue
		}
		str := func(k string) string { s, _ := it[k].(string); return s }
		n, money, _ := strings.Cut(str("price"), " ")
		out["/products.jsonl"] = sold{str("title"), n, money, str("availability"), str("brand"), strings.TrimPrefix(str("image_url"), shopAt+"/media/")}
	}

	own := string(files[page+"/index.html"])
	if own == "" {
		t.Fatalf("%s has no page of its own", called)
	}
	words := wordsIn(own)
	p := sold{}
	if strings.Contains(words, called) {
		p.name = called
	}
	if m := regexp.MustCompile(`<span class="amount">([^<]*)</span>`).FindStringSubmatch(own); m != nil {
		p.price = html.UnescapeString(m[1])
	}
	if m := fileNamed.FindStringSubmatch(mainPart.FindString(own)); m != nil {
		p.picture = strings.TrimPrefix(m[1], "/media/")
	}
	p.stock = "in_stock"
	if strings.Contains(words, "Sold out") {
		p.stock = "out_of_stock"
	}
	out["its page"] = p

	for _, m := range inHidden.FindAllStringSubmatch(own, -1) {
		var ld struct {
			Type, Name, Image string
			Brand             struct{ Name string }
			Offers            struct{ Price, PriceCurrency, Availability string }
		}
		raw := strings.NewReplacer(`"@type":"Product"`, `"Type":"Product"`).Replace(m[1])
		if json.Unmarshal([]byte(raw), &ld) == nil && ld.Type == "Product" {
			stock := map[string]string{"https://schema.org/InStock": "in_stock", "https://schema.org/OutOfStock": "out_of_stock"}[ld.Offers.Availability]
			out["the page's hidden data"] = sold{ld.Name, ld.Offers.Price, ld.Offers.PriceCurrency, stock, ld.Brand.Name, strings.TrimPrefix(ld.Image, shopAt+"/media/")}
		}
	}
	return out
}

// everythingOpens looks whether each picture and each page that a finished
// folder names is there.
func everythingOpens(t *testing.T, files map[string][]byte) {
	t.Helper()
	there := func(at string) bool {
		at = strings.Trim(html.UnescapeString(at), "/")
		if u, err := url.PathUnescape(at); err == nil {
			at = u
		}
		_, file := files[at]
		_, page := files[strings.TrimPrefix(at+"/index.html", "/")]
		return file || page
	}
	for name, body := range files {
		switch filepath.Ext(name) {
		case ".html", ".xml", ".jsonl", ".json", ".txt", ".md", ".css":
		default:
			continue
		}
		for _, m := range fileNamed.FindAllSubmatch(body, -1) {
			if !there(string(m[1])) {
				t.Errorf("%s shows %s, which is not there", name, m[1])
			}
		}
		if filepath.Ext(name) != ".html" {
			continue
		}
		for _, m := range goesTo.FindAllSubmatch(inScript.ReplaceAll(body, nil), -1) {
			if !there(string(m[1])) {
				t.Errorf("%s leads to %s, which is not there", name, m[1])
			}
		}
	}
}

// What stands on the card is what the product's page says to people and to
// machines, and what both lists say, in the folder that goes online; and a
// price that is changed is changed in all five.
func TestOneProductIsTheSameInFivePlaces(t *testing.T) {
	for _, kind := range []string{"shop", "restaurant"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			root, templates := filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")
			r := insideStudio(t, dir)
			if code, _, page := r.press("/build", url.Values{"kind": {kind}, "name": {"Hill Bakery"}}); code != http.StatusOK {
				t.Fatalf("there is no such beginning: %d %.300s", code, wordsIn(page))
			}
			if code, _, page := r.press("/found/do", url.Values{"country": {"US"}, "phone": {"+1 503 555 0100"}}); code != http.StatusOK {
				t.Fatalf("%d %.300s", code, wordsIn(page))
			}
			_, _, answer := r.sendsFileAs("/media/upload", url.Values{"alt": {"A plum cake on a plate"}}, "file",
				map[string][]byte{"cake.png": aPhoto(t, 800, 600, color.RGBA{120, 30, 90, 255})})
			var up struct{ ID string }
			if json.Unmarshal([]byte(answer), &up); up.ID == "" {
				t.Fatalf("the photo: %.300s", answer)
			}
			write := func(price string) map[string][]byte {
				t.Helper()
				_, _, card := r.get("/found")
				form := url.Values{}
				boxes, _ := soldBoxes(t, card)
				for _, box := range boxOnCard.FindAllString(card, -1) {
					// A line is sent with what its other boxes say.
					n, v := nameOfBox.FindStringSubmatch(box), saysInBox.FindStringSubmatch(box)
					if n != nil && v != nil && (strings.HasPrefix(n[1], "row-") || strings.HasPrefix(n[1], "g")) {
						form.Add(n[1], html.UnescapeString(v[1]))
					}
				}
				set := func(box, v string) {
					if all := form[box]; len(all) > 0 {
						all[0] = v
					} else {
						form.Set(box, v)
					}
				}
				set(boxes["name"], "Plum cake")
				set(boxes["price"], price)
				set(boxes["image"], "/media/"+up.ID)
				if code, _, page := r.press("/found/do", form); code != http.StatusOK || strings.Contains(page, "shopcard-said bad") {
					t.Fatalf("the card: %d %.300s", code, wordsIn(page))
				}
				if code, said := r.publish(nil); code != http.StatusOK {
					t.Fatalf("%d %.300s", code, said)
				}
				done, err := finishSite(root, templates, shopAt)
				if err != nil {
					t.Fatal(err)
				}
				return done.Files
			}
			for _, c := range []struct{ typed, number string }{{"4.50", "4.50"}, {"5", "5.00"}} {
				files := write(c.typed)
				everythingOpens(t, files)
				at := fivePlaces(t, r, files, "Plum cake")
				if len(at) != 5 {
					t.Errorf("it is in %d of five places: %v", len(at), at)
				}
				for _, place := range []string{"/products.xml", "/products.jsonl", "the page's hidden data"} {
					want := sold{"Plum cake", c.number, "USD", "in_stock", "", up.ID + ".png"}
					if got := at[place]; got != want {
						t.Errorf("%s says %+v, want %+v", place, got, want)
					}
				}
				if got := at["its page"]; got.name != "Plum cake" || !strings.Contains(got.price, strings.TrimSuffix(c.number, ".00")) || !strings.Contains(got.price, "$") ||
					got.stock != "in_stock" || !strings.HasPrefix(got.picture, up.ID) {
					t.Errorf("its page says %+v", got)
				}
				if got := at["the card"]; got.name != "Plum cake" || !slices.Contains([]string{c.typed, c.number}, strings.TrimPrefix(got.price, "$")) || got.picture != up.ID {
					t.Errorf("the card says %+v", got)
				}
			}
		})
	}
}
