// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/section"
)

const soldByAModel = `{"name":"shop","title":"Shop","purpose":"Sell what the kiln makes.",
"sells":[{"name":"Blue bowl","about":"Thrown by hand.","price":"£18"},{"name":"Cup","price":"9,50"},
{"name":"Big jug","price":"£64","stock":"made_to_order"},{"name":"Blue bowl"}],
"pages":[{"name":"kiln","body":{"title":"The kiln","sections":[{"prose":{"title":"The kiln","paragraphs":["It is old."]}}]}}]}`

// What a model says is sold becomes the shop the card has: the same type, a
// record for each, a page that shows them all. A price that nobody said is
// left out, and one without any money waits for its owner to say which.
func TestWhatAModelSaysIsSoldIsTheShopOfTheCard(t *testing.T) {
	p, notes, err := ReadDraft(soldByAModel, map[string]bool{"prose": true}, "me", "a shop", "m", time.Unix(0, 0), Around{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Shop != goods.Listing || len(p.Things) != 4 || !hasPage(p, goods.Page) || !hasPage(p, goods.Each) {
		t.Fatalf("the shop is %q with %d things: %+v %v", p.Shop, len(p.Things), p.Pages, notes)
	}
	if _, err := p.Digest(); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(Checks{}); err != nil {
		t.Errorf("it does not pass: %v", err)
	}
	said := p.LeaveOutUnsaid(section.Heard{Said: []string{"I sell a blue bowl for £18.00, and cups for 9.50. And a big jug."}})
	if len(said) != 1 || !strings.Contains(said[0], "Big jug") {
		t.Errorf("of the price nobody said: %v", said)
	}
	for home, want := range map[string][]string{
		"GBP": {"Blue bowl|1800 GBP||blue-bowl|in_stock", "Cup|950 GBP||cup|in_stock", "Big jug|||big-jug|made_to_order", "Blue bowl|||blue-bowl-2|in_stock"},
		"":    {"Blue bowl|1800 GBP||blue-bowl|in_stock", "Cup||9,50|cup|in_stock", "Big jug|||big-jug|made_to_order", "Blue bowl|||blue-bowl-2|in_stock"},
	} {
		rows, err := p.InTheShop(home)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.CheckRows(rows.Collection, rows.Records); err != nil {
			t.Errorf("they do not fit their type: %v", err)
		}
		for i, f := range rows.Records {
			b, _ := json.Marshal(f)
			var r struct {
				Name, Currency, Slug, Availability string
				Price                              json.Number
				Words                              string `json:"price_display"`
			}
			if err := json.Unmarshal(b, &r); err != nil {
				t.Fatal(err)
			}
			if got := r.Name + "|" + strings.TrimSpace(r.Price.String()+" "+r.Currency) + "|" + r.Words + "|" + r.Slug + "|" + r.Availability; got != want[i] {
				t.Errorf("with %q as the money at home it is %s, want %s", home, got, want[i])
			}
		}
	}
	var plain []string
	for _, l := range p.PlainLines() {
		plain = append(plain, l)
	}
	if said := strings.Join(plain, "\n"); !strings.Contains(said, "Blue bowl, £18") || !strings.Contains(said, "Big jug (no price yet)") {
		t.Errorf("before it is added one person reads: %s", said)
	}
}

// A shop that a model wrote the words of is still a shop, whatever it left out
// of its answer.
func TestAShopAModelWroteTheWordsOfStaysAShop(t *testing.T) {
	b := SiteBrief{Description: "A shop for bowls at £18", Name: "Clay", Kind: "shop", PagesOnly: true}
	start, err := BuildSite(b, "me", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	asked, err := SiteRequest(b, start)
	if err != nil {
		t.Fatal(err)
	}
	for _, not := range []string{`"types"`, `"collections"`, `"listings"`, `"detail"`} {
		if strings.Contains(asked, not) {
			t.Errorf("the model is shown %s, which is made here", not)
		}
	}
	answer := `{"name":"clay","title":"Clay","purpose":"Bowls.","site":{"name":"Clay"},
"sells":[{"name":"Blue bowl","price":"£18"},{"name":"Red bowl","price":"£20"}],
"pages":[{"name":"index","body":{"title":"Clay","hero":{"lead":"Bowls."},"sections":[{"prose":{"title":"Bowls","paragraphs":["Made here."]}}]}}]}`
	p, notes, err := ReadSiteDraft(answer, b, start, "me", "m", time.Unix(0, 0), Around{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(Checks{}); err != nil {
		t.Errorf("it does not pass: %v", err)
	}
	if p.Shop == "" || !hasPage(p, goods.Page) || !hasPage(p, goods.Each) || len(p.Things) != 2 || p.Things[0].Price == "" || p.Things[1].Price != "" {
		t.Errorf("the shop is %q with %+v: %v", p.Shop, p.Things, notes)
	}
}
