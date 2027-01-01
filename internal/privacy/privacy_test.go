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

// The same of what a later letterbox has.
func TestEachPartIsSaidWhereItIsOn(t *testing.T) {
	form := App{Shop: "Hart's Bakery", Forms: true}
	said := func(a App) string { return "\n" + strings.Join(Sentences(a), "\n") + "\n" }
	for says, on := range map[string]func(*App){
		"one cookie remembers it":                              func(a *App) { a.Accounts = true },
		"on your account page":                                 func(a *App) { a.Accounts = true },
		"stays until you or Hart's Bakery delete it":           func(a *App) { a.Shared = true },
		"Files are locked in your browser":                     func(a *App) { a.Files = true },
		"No words are in the ring":                             func(a *App) { a.Rings = true },
		"Hart's Bakery sees that you paid, never your card":    func(a *App) { a.Deposits = true },
		"A machine at Cloudflare reads the question":           func(a *App) { a.Model = true },
		"it is kept for Hart's Bakery, locked":                 func(a *App) { a.Unanswered = true },
		"Hart's Bakery keeps your address and when you agreed": func(a *App) { a.News = true },
		"Hart's Bakery reads comments before they are shown":   func(a *App) { a.Comments = true },
	} {
		if strings.Contains(said(form), says) {
			t.Errorf("it is said without being so: %q", says)
		}
		with := form
		on(&with)
		if !strings.Contains(said(with), says) {
			t.Errorf("it is not said: %q", says)
		}
		for _, s := range Sentences(with) {
			if !Ours(s) || !OfLetterbox(s) || strings.Contains(s, "SHOP") {
				t.Errorf("not known again as one of ours: %q", s)
			}
		}
	}
	// With accounts there is a cookie, and not all that is kept is locked.
	in := form
	in.Accounts = true
	if got := said(in); strings.Contains(got, "sets no cookies") || strings.Contains(got, "still locked") || !strings.Contains(got, "\nCloudflare can restore deleted data for up to 30 more days.\n") {
		t.Errorf("with accounts it says %s", got)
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
