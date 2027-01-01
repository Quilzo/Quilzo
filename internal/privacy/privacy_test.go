// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package privacy

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Each sentence stands where it is true, and only there.
func TestEachSentenceStandsOnlyWhereItIsTrue(t *testing.T) {
	plain := App{Shop: "Hart's Bakery"}
	form, book := plain, plain
	form.Forms, book.Bookings = true, true
	both := form
	both.Bookings = true
	others := plain
	others.Others = true
	for _, c := range []struct {
		says     string
		yes, not []App
	}{
		{"sets no cookies", []App{plain, form, book, both}, []App{others}},
		{"We count how often", []App{plain, form, book, both, others}, nil},
		{"What you write in a form is locked", []App{form}, []App{plain, book, both, others}},
		{"What you write in a booking is locked", []App{book}, []App{plain, form, both, others}},
		{"What you write in a form or a booking is locked", []App{both}, []App{plain, form, book, others}},
		{"Hart's Bakery opens it on its own computer", []App{form, book, both}, []App{plain, others}},
		{"The time and the service of a booking are not locked", []App{book, both}, []App{plain, form, others}},
		{"14 days after Hart's Bakery has fetched it, and after 180 days", []App{form, book, both}, []App{plain, others}},
		{"restore deleted data for up to 30 more days", []App{form, book, both}, []App{plain, others}},
		{"Cloudflare keeps these pages", []App{plain, form, book, both, others}, nil},
		{"a mark made from its address for two days", []App{form, book, both}, []App{plain, others}},
	} {
		for _, a := range c.yes {
			if !strings.Contains(strings.Join(Sentences(a), "\n"), c.says) {
				t.Errorf("%+v is not told %q", a, c.says)
			}
		}
		for _, a := range c.not {
			if strings.Contains(strings.Join(Sentences(a), "\n"), c.says) {
				t.Errorf("%+v is told %q, which is not so", a, c.says)
			}
		}
	}
	for _, a := range []App{plain, form, book, both, others} {
		for _, s := range Sentences(a) {
			if !Ours(s) {
				t.Errorf("not known again as one of ours: %q", s)
			}
			for _, never := range []string{"asks you for nothing", "nobody can", "ever", "SHOP", "WHERE"} {
				if strings.Contains(s, never) && !(never == "ever" && strings.Contains(s, "never does")) {
					t.Errorf("%+v is told %q", a, s)
				}
			}
		}
	}
}

// What the owner wrote stays, word for word, and so does a sentence of ours
// they changed.
func TestTheOwnersWordsAreNeverPutAway(t *testing.T) {
	now := Sentences(App{Shop: "Hart's Bakery", Forms: true})
	mine := []any{"We bake.", "This site sets no cookies. Our cat does.", "We keep nothing."}
	page := map[string]any{"title": "Privacy", "sections": []any{map[string]any{"prose": map[string]any{"paragraphs": mine}}}}
	if got, told := Retold(page, Ours, now); told || !reflect.DeepEqual(got, page) {
		t.Errorf("the owner's own words became %v", got)
	}
	for _, was := range [][]string{Before, {Served}, Sentences(App{Shop: "Another name", Bookings: true})} {
		list := []any{"The site is run by Ana."}
		for _, s := range was {
			list = append(list, s)
		}
		list = append(list, "You can complain.")
		page := map[string]any{"sections": []any{map[string]any{"prose": map[string]any{"paragraphs": list}}}}
		before := slices.Clone(list)
		got, told := Retold(page, Ours, now)
		is := got.(map[string]any)["sections"].([]any)[0].(map[string]any)["prose"].(map[string]any)["paragraphs"].([]any)
		want := []any{"The site is run by Ana."}
		for _, s := range now {
			want = append(want, s)
		}
		want = append(want, "You can complain.")
		if !told || !reflect.DeepEqual(is, want) {
			t.Errorf("from %q it says %q", was, is)
		}
		if !reflect.DeepEqual(list, before) {
			t.Error("the page itself was changed")
		}
	}
}
