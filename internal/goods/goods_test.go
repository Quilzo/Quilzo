// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package goods

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/schema"
)

// Everything a listing of them shows is a field they have, and the type is one
// a store takes.
func TestATypeAndAListingThatFit(t *testing.T) {
	reg := &schema.Registry{}
	if err := reg.Add(Kind()); err != nil {
		t.Fatal(err)
	}
	if err := (&listing.Set{}).Add(List()); err != nil {
		t.Fatal(err)
	}
	for _, f := range List().Fields {
		if !slices.ContainsFunc(Kind().Fields, func(k schema.Field) bool { return k.Name == f }) {
			t.Errorf("the listing shows %s, which a thing for sale does not have", f)
		}
	}
}

// What is written in the boxes is what is kept, and nothing is guessed.
func TestWhatIsWrittenIsWhatIsKept(t *testing.T) {
	for _, c := range []struct {
		price, money   string
		shown, typed   string
		priced, asking bool
	}{
		{"4.50", "GBP", "£4.50", "4.50", true, false},
		{"4,50", "EUR", "€4.50", "4.50", true, false},
		{"£4.50", "", "£4.50", "£4.50", true, false},
		{"$5", "NPR", "$5.00", "5.00 USD", true, false},
		{"from 25", "GBP", "from 25", "from 25", false, false},
		{"ask us", "", "ask us", "ask us", false, false},
		{"", "GBP", "", "", false, false},
		{"4.50", "", "", "", false, true},
	} {
		p := Product{ID: "1"}
		err := p.Set(map[string]string{"name": "  Plum   cake ", "price": c.price}, c.money)
		if c.asking {
			if !errors.Is(err, ErrWhichMoney) {
				t.Errorf("%q with no money said: %v", c.price, err)
			}
			continue
		}
		if err != nil || p.Name != "Plum cake" || p.Priced != c.priced || p.Shown() != c.shown {
			t.Errorf("%q in %q: %+v, shown as %q, %v", c.price, c.money, p, p.Shown(), err)
		}
		if got := p.Typed(c.money); c.money != "" && got != c.typed {
			t.Errorf("%q in %q stands in its box as %q, want %q", c.price, c.money, got, c.typed)
		}
		if (p.NoPrice() == "") != c.priced {
			t.Errorf("%q: %q is said beside it", c.price, p.NoPrice())
		}
		// Read back it is the same thing.
		if back := Of(p.Record()); !back.Same(p) {
			t.Errorf("%q comes back as %+v, was %+v", c.price, back, p)
		}
	}
}

func TestANumberIsABarcodeOrTheirOwn(t *testing.T) {
	for typed, want := range map[string][2]string{"4006381333931": {"4006381333931", ""}, "4 006381 333931": {"4006381333931", ""}, "K-17": {"", "K-17"}, "17": {"", "17"}, "": {"", ""}} {
		var p Product
		if err := p.Set(map[string]string{"code": typed}, ""); err != nil || p.GTIN != want[0] || p.Number != want[1] {
			t.Errorf("%q: barcode %q, number %q, %v", typed, p.GTIN, p.Number, err)
		}
	}
	var p Product
	var w Wrong
	if err := p.Set(map[string]string{"code": "4006381333932"}, ""); !errors.As(err, &w) || w.Box != "code" {
		t.Errorf("a barcode with a wrong figure: %v", err)
	}
}

// A record keeps what somebody else put in it beside what the card writes.
func TestWhatElseARecordHasStays(t *testing.T) {
	p := Of(collection.Record{ID: "1", Fields: map[string]any{"name": "Mug", "slug": "mug", "price": float64(450), "currency": "GBP", "stock": float64(7), "title": "Mug"}})
	if err := p.SetPrice("5", "GBP"); err != nil {
		t.Fatal(err)
	}
	f := p.Record().Fields
	if f["stock"] != float64(7) || f["price"] != float64(500) || f["title"] != nil {
		t.Errorf("kept as %v", f)
	}
}

func TestEachHasAnAddressOfItsOwn(t *testing.T) {
	taken := map[string]bool{"plum-cake": true, "plum-cake-2": true}
	has := func(s string) bool { return taken[s] }
	for name, want := range map[string]string{"Plum cake": "plum-cake-3", "Rye!": "rye", "सेल रोटी": "", "": "thing"} {
		got := Address(name, has)
		if want != "" && got != want || got == "" || len(got) > maxAddress {
			t.Errorf("%q is at %q", name, got)
		}
		if bad := schema.Validate(schema.Type{Name: "a", Fields: []schema.Field{{Name: "s", Kind: schema.Slug}}}, map[string]any{"s": got}); len(bad) > 0 {
			t.Errorf("%q: %v", got, bad)
		}
	}
	if got := Address(strings.Repeat("long words ", 20), has); len(got) > maxAddress || strings.HasSuffix(got, "-") {
		t.Errorf("%q has %d letters", got, len(got))
	}
}

// Moving one line writes one record again, and the order is the one that was
// asked for.
func TestMovingOneWritesOne(t *testing.T) {
	all := []Product{{ID: "a", Place: 1}, {ID: "b", Place: 2}, {ID: "c", Place: 3}, {ID: "d", Place: 4}}
	for _, ids := range [][]string{{"d", "a", "b", "c"}, {"a", "c", "b", "d"}, {"b", "c", "d", "a"}, {"d", "c", "b", "a"}, {"b"}} {
		now := slices.Clone(all)
		Ordered(now, ids)
		changed := 0
		for i, p := range now {
			if i > 0 && now[i-1].Place >= p.Place {
				t.Errorf("%v: %s is at %v after %s at %v", ids, p.ID, p.Place, now[i-1].ID, now[i-1].Place)
			}
			if i < len(ids) && p.ID != ids[i] {
				t.Errorf("%v came out as %v", ids, now)
			}
			if all[slices.IndexFunc(all, func(o Product) bool { return o.ID == p.ID })].Place != p.Place {
				changed++
			}
		}
		if most := map[string]int{"d": 1, "a": 1, "b": 1}[ids[0]]; len(ids) == 4 && ids[1] != "c" && changed > most {
			t.Errorf("%v wrote %d of them again", ids, changed)
		}
	}
}

// Somebody reads what is different in words, and not that a list is.
func TestWhatIsDifferentIsSaidInWords(t *testing.T) {
	mug := Product{ID: "1", Name: "Mug", Price: 450, Priced: true, Currency: "GBP", Stock: InStock, Place: 1}
	dear, gone, other := mug, mug, mug
	dear.Price, gone.Stock, other.Name = 500, SoldOut, "Cup"
	jar := Product{ID: "2", Name: "Jar", Price: 900, Priced: true, Currency: "GBP", Stock: InStock, Place: 2}
	for _, c := range []struct {
		was, now []Product
		says     string
	}{
		{[]Product{mug}, []Product{dear}, "Mug: £4.50 is now £5.00"},
		{[]Product{mug}, []Product{gone}, "Mug: sold out"},
		{[]Product{gone}, []Product{mug}, "Mug: people can have it now"},
		{[]Product{mug}, []Product{other}, "Mug is now called Cup"},
		{[]Product{mug}, []Product{mug, jar}, "New in your shop: Jar, £9.00"},
		{[]Product{mug, jar}, []Product{jar}, "Not in your shop any more: Mug"},
		{[]Product{mug, jar}, []Product{jar, mug}, "The order of what you sell"},
		{[]Product{mug}, []Product{mug}, ""},
	} {
		if got := strings.Join(Differs(c.was, c.now), "|"); got != c.says {
			t.Errorf("says %q, want %q", got, c.says)
		}
	}
}

// A visitor of a shop with nothing in it is not told that there is nothing: a
// first page is without that part, and the page that has nothing else says
// that it is coming.
func TestAnEmptyShopSaysThatItIsComing(t *testing.T) {
	pages := map[string]any{
		"index": map[string]any{"title": "Hill", "sections": []any{Part("In the shop", 3), map[string]any{"cta": map[string]any{"title": "Ask"}}}},
		"shop":  map[string]any{"title": "Shop", "sections": []any{Part("", 0)}},
		"about": map[string]any{"title": "About", "sections": []any{map[string]any{"prose": map[string]any{}}}},
	}
	out, less := WithoutNothing(pages, Listing, "Coming soon.")
	first := out["index"].(map[string]any)["sections"].([]any)
	shop := out["shop"].(map[string]any)["sections"].([]any)
	if !less || len(first) != 1 || Shows(first[0], Listing) || len(shop) != 1 || Shows(shop[0], Listing) {
		t.Errorf("%v %v", first, shop)
	}
	if len(pages["index"].(map[string]any)["sections"].([]any)) != 2 {
		t.Error("the person's own page was changed")
	}
	if _, less := WithoutNothing(map[string]any{"about": pages["about"]}, Listing, "x"); less {
		t.Error("a page that sells nothing is another one to visitors")
	}
	for _, e := range Examples() {
		if name, _ := e.(map[string]any)["name"].(string); !strings.HasPrefix(name, "Example: ") {
			t.Errorf("%q could be taken for a thing that is for sale", name)
		}
	}
}
