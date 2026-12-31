// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
)

// TestTheListMovesColumns: chosen by its heading beside the buttons, and every
// box under it goes along.
func TestTheListMovesColumns(t *testing.T) {
	const one, two = "sections.0.table.columns", "sections.0.table.rows"
	for do, want := range map[string]string{
		"column-up":     `["From","Day","To"] [{"cells":["9","Sat","17"]},{"cells":["closed","Sun","closed"]}]`,
		"column-down":   `["Day","To","From"] [{"cells":["Sat","17","9"]},{"cells":["Sun","closed","closed"]}]`,
		"column-copy":   `["Day","From","From","To"] [{"cells":["Sat","9","9","17"]},{"cells":["Sun","closed","closed","closed"]}]`,
		"column-remove": `["Day","To"] [{"cells":["Sat","17"]},{"cells":["Sun","closed"]}]`,
	} {
		srv, token := draftWith(t, openingHours)
		page, form := changeList(t, srv, token, "/change?page=index&view=list")
		if form.Get("column.0") == "" || !strings.Contains(page, do+"@sections.0") {
			t.Fatalf("the list has no %s, or no choice of columns: %v", do, form)
		}
		code, loc := postFormLoc(t, srv, token, "/change", with(form, "column.0", one+".1", "do", do+"@sections.0"))
		if got := inJSON(t, valueAt(t, srv, "index", one)) + " " + inJSON(t, valueAt(t, srv, "index", two)); code != http.StatusSeeOther || got != want {
			t.Errorf("%s answered %d (%s) and left %s", do, code, loc, got)
		}
	}
}

// TestTheListSaysWhatWasChanged: one box by its words, several by how many
// were saved, and a box emptied in a table is not a line taken away.
func TestTheListSaysWhatWasChanged(t *testing.T) {
	srv, token := draftWith(t, openingHours)
	save := func(set ...string) string {
		t.Helper()
		_, form := changeList(t, srv, token, "/change?page=index&view=list")
		code, loc := postFormLoc(t, srv, token, "/change", with(form, append(set, "do", "fields@")...))
		if code != http.StatusSeeOther {
			t.Fatalf("%v answered %d to %s", set, code, loc)
		}
		_, a := touch(t, srv, token, url.Values{"do": {"undo"}})
		_, _ = touch(t, srv, token, url.Values{"do": {"redo"}})
		return a.Say
	}
	const cell = "v.sections.0.table.rows.0.cells."
	if say := save(cell+"1", "10"); !strings.Contains(say, "“10”") {
		t.Errorf("one box is told of as %q", say)
	}
	if say := save(cell+"1", "11", cell+"2", "18"); strings.Contains(say, "11") || strings.Contains(say, "18") {
		t.Errorf("two boxes are told of as one: %q", say)
	}
	save(cell+"1", "")
	if got := inJSON(t, valueAt(t, srv, "index", "sections.0.table.rows.0.cells")); got != `["Sat","","18"]` {
		t.Errorf("an emptied box of a table left %s", got)
	}
}

// TestTheOnlyParagraphIsEmptiedAndKept: there is a place to write in again.
func TestTheOnlyParagraphIsEmptiedAndKept(t *testing.T) {
	const only = "sections.0.prose.paragraphs"
	srv, token := draftWith(t, `[{"prose":{"title":"We","paragraphs":["Only this."]}}]`)
	_, form := changeList(t, srv, token, "/change?page=index&view=list")
	if code, _ := postFormLoc(t, srv, token, "/change", with(form, "v."+only+".0", "", "do", "fields@")); code != http.StatusSeeOther || inJSON(t, valueAt(t, srv, "index", only)) != `[""]` {
		t.Errorf("answered %d and left %s", code, inJSON(t, valueAt(t, srv, "index", only)))
	}
	if _, form = changeList(t, srv, token, "/change?page=index&view=list"); form["v."+only+".0"] == nil {
		t.Errorf("there is no box to write in any more: %v", form)
	}
	if _, a := touch(t, srv, token, with(say(only+".0", "Again."), "was", "")); a.Error != "" || inJSON(t, valueAt(t, srv, "index", only)) != `["Again."]` {
		t.Errorf("writing in it answered %+v", a)
	}
}

// TestNoListGrowsWithoutEnd: a button held down makes no page of a thousand
// cards, and says why it stops.
func TestNoListGrowsWithoutEnd(t *testing.T) {
	var cards, lines []string
	for n := range 60 {
		cards = append(cards, fmt.Sprintf(`{"q":"Q%d","a":"A"}`, n))
		lines = append(lines, fmt.Sprintf(`"L%d"`, n))
	}
	srv, token := draftWith(t, `[{"faq":{"items":[`+strings.Join(cards, ",")+`]}},{"pricing":{"items":[{"name":"N","features":[`+strings.Join(lines, ",")+`]}]}}]`)
	for _, form := range []url.Values{
		does("copy", "sections.0.faq.items.3.q"),
		does("line", "sections.1.pricing.items.0.features"),
		does("copy", "sections.1.pricing.items.0.features.3", "of", "line"),
	} {
		code, a := touch(t, srv, token, form)
		if code != http.StatusConflict || !strings.Contains(a.Error, "60") {
			t.Errorf("%v answered %d %+v", form, code, a)
		}
	}
}

// TestANameGivenToAPartIsNoChange: a part kept without a name is given one by
// the next change, and the page is shown where the change was.
func TestANameGivenToAPartIsNoChange(t *testing.T) {
	part := func(text, id string) map[string]any {
		m := map[string]any{"quote": map[string]any{"text": text}}
		if id != "" {
			m[section.IDField] = id
		}
		return m
	}
	page := func(parts ...any) map[string]any {
		return map[string]any{"index": map[string]any{section.Field: parts}}
	}
	for _, c := range []struct {
		before, after map[string]any
		want          int
	}{
		{page(part("a", ""), part("b", "")), page(part("a", "11111111"), part("c", "22222222")), 1},
		{page(part("a", ""), part("b", "")), page(part("a", "11111111"), part("b", "22222222")), -1},
		{page(part("a", ""), part("b", ""), part("c", "")), page(part("a", "1"), part("c", "3")), 0},
		{page(part("a", "")), page(part("a", "1"), part("b", "2")), 1},
	} {
		if got := firstChanged("index", c.before, c.after); got != c.want {
			t.Errorf("%v to %v is shown at %d, not %d", c.before, c.after, got, c.want)
		}
	}
}

// TestABlankInsideWordsIsAskedForInTheList: the box says the sentence, and the
// blank is still asked for above.
func TestABlankInsideWordsIsAskedForInTheList(t *testing.T) {
	srv, token := draftWith(t, `[{"prose":{"title":"Call us","paragraphs":["Ring [[your telephone number]] before nine."]}}]`)
	page, form := changeList(t, srv, token, "/change?page=index&view=list")
	if got := form.Get("v.sections.0.prose.paragraphs.0"); got != "Ring [[your telephone number]] before nine." {
		t.Errorf("the box holds %q", got)
	}
	if !strings.Contains(strings.ToLower(page), "your telephone number") {
		t.Error("nothing asks for the telephone number")
	}
	if code, _ := postFormLoc(t, srv, token, "/change", with(form, "do", "fields@")); code != http.StatusSeeOther {
		t.Errorf("saving nothing answered %d", code)
	}
	if _, a := touch(t, srv, token, url.Values{"do": {"fill"}, "asks": {"your telephone number"}, "value": {"020 7946 0123"}}); a.Error != "" || valueAt(t, srv, "index", "sections.0.prose.paragraphs.0") != "Ring 020 7946 0123 before nine." {
		t.Errorf("answered %+v", a)
	}
}
