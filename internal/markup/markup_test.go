// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package markup

import (
	"strings"
	"testing"
)

// Every byte of a page is in one piece of it, however the page is broken.
func TestAPageIsAllItsPieces(t *testing.T) {
	for _, page := range []string{"", "<", "a<b", `<a title="<x>">y</a>`, "<!-- x", "<script>a<b</script>", "<p", "</", "<textarea>", "<p>a</p><!doctype html>", "<style><p></style><p>"} {
		var b strings.Builder
		for p := range Pieces(page) {
			b.WriteString(page[p.From:p.To])
		}
		if b.String() != page {
			t.Errorf("%q came apart as %q", page, b.String())
		}
	}
}

// The same form twice on a page: each label is for the box beside it. Both
// were for the first form's box, so pressing the second's words put somebody
// in the form above, and a box in the second had no name at all.
func TestTheSameFormTwiceHasItsOwnNames(t *testing.T) {
	form := `<form><label for="f-a">A</label><input id="f-a" name="a" aria-describedby="f-a-hint note"><p id="f-a-hint">h</p><a href="#f-a">x</a></form>`
	in := `<main id="main"><p id="note">n</p><section id="book">` + form + `</section><section id="book">` + form + `</section>` + form + `</main>`
	other := func(n string) string {
		return strings.ReplaceAll(strings.ReplaceAll(form, "f-a-hint", "F-hint"), "f-a", "f-a-"+n)
	}
	hint := func(s, n string) string { return strings.ReplaceAll(s, "F-hint", "f-a-hint-"+n) }
	want := `<main id="main"><p id="note">n</p><section id="book">` + form + `</section><section id="book-2">` +
		hint(other("2"), "2") + `</section>` + hint(other("3"), "3") + `</main>`
	if got := Distinct(in); got != want {
		t.Errorf("drawn as\n%s\nnot as\n%s", got, want)
	}
	for _, same := range []string{
		`<form><input id="a"></form><section><p id="b"></p></section>`,
		// Which of two in one form a label is for is not for this to guess.
		`<form><label for="x">1</label><input id="x"><label for="x">2</label><input id="x"></form>`,
		`<p id="">a</p><p id="">b</p>`, `<p id=a>`, `<form><input id="a"`, ``,
	} {
		if got := Distinct(same); got != same {
			t.Errorf("%q was changed to %q", same, got)
		}
	}
	// A name that is taken is not given.
	if got := Distinct(`<section id="a"></section><section id='a'></section><p id="a-2">`); got != `<section id="a"></section><section id="a-3"></section><p id="a-2">` {
		t.Errorf("a name that was taken was given: %s", got)
	}
}
