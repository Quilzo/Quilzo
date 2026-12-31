// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/theme"
)

// hoursKept is what people log of their work, each their own, with a pay
// worked out from it. rules are more than their own.
func hoursKept(rules ...memberdata.Rule) memberdata.Collection {
	asked, two := []string{"day", "project", "hours", "rate"}, 2
	return memberdata.Collection{Name: "hours", Title: "Hours", Notice: "Only you see it.", Purpose: "to pay you", Basis: "contract", UntilErased: true,
		Fields: []form.Field{
			{Name: "day", Label: "Day", Kind: form.Date},
			{Name: "project", Label: "Project", Kind: form.Choice, Choices: []string{"Garden", "Kitchen"}},
			{Name: "hours", Label: "Hours", Kind: form.Number, Unit: "h"},
			{Name: "rate", Label: "Rate", Kind: form.Number},
			{Name: "pay", Label: "Pay", Kind: form.Formula, Formula: "hours * rate", Unit: "£", Decimals: &two},
		},
		Rules: append([]memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: append(asked[:4:4], "pay")},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: asked},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: asked},
			{Who: memberdata.Owner, May: memberdata.Delete},
		}, rules...)}
}

// figureSite is a site with one page of each part of c given.
func figureSite(t *testing.T, c memberdata.Collection, looks ...map[string]any) (st *Site, store *memberdata.Store, ana, bo *visitor) {
	t.Helper()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	st, store, ana, bo, _ = appSite(t, nil)
	pages := map[string]any{"index": map[string]any{"title": "Home"}}
	for i, look := range looks {
		look["name"] = c.Name
		pages[fmt.Sprintf("p%d", i)] = map[string]any{"title": "Figures", "sections": []any{map[string]any{"app_data": look}}}
	}
	drawn := published(t, pages)
	drawn.Layouts, drawn.Members, drawn.MemberData = render.OneLayout(appLayout), st.Members, st.MemberData
	set := &memberdata.Set{Collections: []memberdata.Collection{c}}
	drawn.MemberData.Set = func() (*memberdata.Set, error) { return set, nil }
	ana.st, bo.st = drawn, drawn
	return drawn, store, ana, bo
}

func logged(t *testing.T, store *memberdata.Store, c memberdata.Collection, owner, day, project, hours, rate string) {
	t.Helper()
	if _, err := store.Create(&c, owner, map[string]string{"day": day, "project": project, "hours": hours, "rate": rate}); err != nil {
		t.Fatal(err)
	}
}

func see(v *visitor, page int) string {
	return v.do(http.MethodGet, fmt.Sprintf("/p%d", page), nil, "").Body.String()
}

var figureLooks = func() []map[string]any {
	return []map[string]any{
		{"view": "figures", "figures": []any{
			map[string]any{"label": "Worked", "show": "sum", "of": "hours"},
			map[string]any{"show": "sum", "of": "pay"},
			map[string]any{"label": "In the garden", "show": "count", "where": map[string]any{"project": "Garden"}}}},
		{"view": "bars", "group": "project", "show": "sum", "of": "pay"},
		{"view": "columns", "group": "day", "every": "week", "show": "sum", "of": "hours", "split": "project"},
		{"view": "line", "group": "day", "every": "month", "show": "highest", "of": "hours"},
		{"view": "table"},
		{"view": "bars", "group": "project", "show": "sum", "of": "hours", "where": map[string]any{"project": []any{"Garden"}}},
	}
}

// Nothing in a chart is of a record that whoever looks may not read: each
// sees figures of their own, and a visitor is asked to sign in.
func TestAFigureIsOfWhatWhoeverLooksMayRead(t *testing.T) {
	c := hoursKept()
	_, store, ana, bo := figureSite(t, c, figureLooks()...)
	logged(t, store, c, ana.memberID(t), "2026-03-02", "Garden", "3", "20")
	logged(t, store, c, ana.memberID(t), "2026-03-11", "Kitchen", "4.5", "10.1")
	logged(t, store, c, bo.memberID(t), "2026-03-04", "Garden", "777", "1000")
	// As it is written on a page: the three digits alone also turn up in a
	// page's own random words.
	bos := []string{">777", " 777", `"777"`, "777\u00a0h", "777,000", "1,554", "784.5", "777,105.45"}

	for page, want := range [][]string{
		{"<dt>Worked</dt><dd>7.5\u00a0h</dd>", "<dt>Total: Pay</dt><dd>£105.45</dd>", "<dt>In the garden</dt><dd>1</dd>"},
		{"£105.45", `<th scope="row">Garden</th><td>£60.00</td>`, `<th scope="row">Kitchen</th><td>£45.45</td>`, `role="img" aria-label="`},
		{"Week of 2 March 2026", "Week of 9 March 2026", "3\u00a0h", "4.5\u00a0h", `<th scope="col">Garden</th>`, `class="qz-fig-dot c1"`},
		{"March 2026", "4.5\u00a0h", "<svg"},
		{"£45.45", "£60.00"},
		{`<th scope="row">Garden</th><td>3`, `<th scope="row">Kitchen</th><td>0`},
	} {
		got := see(ana, page)
		holdsAll(t, fmt.Sprintf("Ana's page %d", page), got, want...)
		holdsNone(t, fmt.Sprintf("Ana's page %d", page), got, bos...)
		nobody := &visitor{t: t, st: ana.st, site: "same-origin"}
		out := see(nobody, page)
		holdsAll(t, fmt.Sprintf("a visitor's page %d", page), out, "Sign in")
		holdsNone(t, fmt.Sprintf("a visitor's page %d", page), out, append(bos, "105.45", "7.5\u00a0h", ">7.5", "£", "qz-fig")...)
	}
	holdsAll(t, "Bo's figures", see(bo, 0), "<dd>777\u00a0h</dd>", "£777,000.00")
	// Nor by asking for it in the address: no figure is narrowed by one.
	holdsNone(t, "an address that asks", ana.do(http.MethodGet, "/p0?hours-q=777&hours-project=Garden&whose=everybody", nil, "").Body.String(), bos...)

	// On the pages of their own records too, with what it is in.
	mine := ana.do(http.MethodGet, "/my/hours", nil, "").Body.String()
	holdsAll(t, "Ana's records", mine, `<span class="qz-small">(h)</span>`)
	recs, _ := store.Owned("hours", ana.memberID(t))
	one := ana.do(http.MethodGet, "/my/hours/"+recs[0].ID, nil, "").Body.String()
	if !strings.Contains(one, "£60.00") && !strings.Contains(one, "£45.45") {
		t.Errorf("what a record comes to is not on its page:\n%s", one)
	}
	holdsNone(t, "the form", one, `name="pay"`)

	// Nobody writes what is worked out.
	w := ana.form("/app/hours", url.Values{AppPage: {"p4"}, AppKey: {"hours"}, "hours": {"1"}, "rate": {"2"}, "pay": {"9999"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("adding one: %d\n%s", w.Code, w.Body)
	}
	holdsAll(t, "the page", see(ana, 4), "£2.00")
	holdsNone(t, "the page", see(ana, 4), "9999", "9,999")
}

// What others may read is counted for them, and a figure that would need
// anything else is not.
func TestAFigureNeedsEveryFieldItIsOf(t *testing.T) {
	c := hoursKept(memberdata.Rule{Who: memberdata.Anyone, May: memberdata.Read, Fields: []string{"project", "day"}})
	c.Notice = "Everybody sees the project."
	_, store, ana, bo := figureSite(t, c,
		map[string]any{"view": "bars", "group": "project"},
		map[string]any{"view": "bars", "group": "project", "show": "sum", "of": "pay"},
		map[string]any{"view": "bars", "group": "project", "whose": "mine"})
	logged(t, store, c, ana.memberID(t), "2026-03-02", "Garden", "3", "20")
	logged(t, store, c, bo.memberID(t), "2026-03-02", "Garden", "777", "20")
	logged(t, store, c, bo.memberID(t), "2026-03-02", "Kitchen", "777", "20")
	nobody := &visitor{t: t, st: ana.st, site: "same-origin"}
	for who, v := range map[string]*visitor{"a visitor": nobody, "Ana": ana} {
		holdsAll(t, "how many, for "+who, see(v, 0), `<th scope="row">Garden</th><td>2</td>`, `<th scope="row">Kitchen</th><td>1</td>`)
	}
	holdsNone(t, "what they come to, for a visitor", see(nobody, 1), "15,", "£")
	holdsAll(t, "what they come to, for Ana", see(ana, 1), "£60.00")
	holdsNone(t, "what they come to, for Ana", see(ana, 1), "15,")
	holdsAll(t, "Ana's own", see(ana, 2), `<th scope="row">Garden</th><td>1</td>`, `<th scope="row">Kitchen</th><td>0</td>`)
}

// Everybody's together is shown where a rule allows it, of enough people,
// near what it is; and nothing else of what they wrote is.
func TestTotalsAreShownWhereARuleAllowsThem(t *testing.T) {
	looks := func() []map[string]any {
		return []map[string]any{
			{"view": "figures", "whose": "totals", "show": "sum", "of": "hours"},
			{"view": "bars", "whose": "totals", "group": "project"},
			{"view": "figures", "whose": "totals", "show": "sum", "of": "pay"},
			{"view": "figures", "show": "sum", "of": "hours"},
		}
	}
	c := hoursKept(memberdata.Rule{Who: memberdata.Anyone, May: memberdata.Total, Fields: []string{"hours", "project"}, Least: 4})
	st, store, ana, _ := figureSite(t, c, looks()...)
	nobody := &visitor{t: t, st: ana.st, site: "same-origin"}
	for i := range 3 {
		logged(t, store, c, strings.Repeat(fmt.Sprint(i), 32), "2026-03-02", "Garden", fmt.Sprint(30+i), "20")
	}
	holdsAll(t, "a total of three", see(nobody, 0), "Too few to show")
	holdsNone(t, "a total of three", see(nobody, 0), "93", "Sign in")

	for i := 3; i < 9; i++ {
		logged(t, store, c, strings.Repeat(fmt.Sprint(i), 32), "2026-03-02", "Garden", fmt.Sprint(30+i), "20")
	}
	logged(t, store, c, ana.memberID(t), "2026-03-02", "Kitchen", "31", "20")
	first := see(nobody, 0)
	holdsAll(t, "a total of ten", first, "The numbers are near what they are", "none for fewer than 4 people", "\u00a0h</dd>")
	holdsNone(t, "a total of ten", first, "Too few to show", "Sign in")
	if again := see(nobody, 0); again != first {
		t.Error("looking again says something else")
	}
	bars := see(nobody, 1)
	holdsAll(t, "the choice of one person", bars, `<th scope="row">Kitchen</th><td>Too few to show</td>`)
	// What the rule does not name is not told of, nor is a figure that is
	// not of totals.
	holdsNone(t, "pay", see(nobody, 2), "£")
	holdsAll(t, "a figure of what they may read", see(nobody, 3), "Sign in")
	holdsAll(t, "Ana's own figure", see(ana, 3), "<dd>31\u00a0h</dd>")
	// The one who writes is told.
	holdsAll(t, "Ana's form", ana.do(http.MethodGet, "/my/hours", nil, "").Body.String(), "otal")

	// It changes by itself with the total and not with each record, or
	// whoever listens would see when somebody writes.
	told := func() string { return st.appVersion(&c, memberdata.Visitor) + st.appTotals(&c, "p0", false) }
	was := told()
	logged(t, store, c, ana.memberID(t), "2026-03-02", "Kitchen", "8", "20")
	if told() != was {
		t.Error("a visitor who sees totals is told that somebody wrote")
	}
	for i := range 3 {
		logged(t, store, c, strings.Repeat(fmt.Sprint(i), 32), "2026-03-02", "Garden", "37", "20")
	}
	if told() == was {
		t.Error("a total never changes")
	}
	for page, may := range map[string]bool{"p0": true, "p1": true, "p2": false, "p3": false} {
		if got := st.openOn(&c, page); got != may {
			t.Fatalf("whether a visitor may listen to %s is %v", page, got)
		}
		if drawn := strings.Contains(string(st.drawApp(&c, lookOf(&c, looks()[page[1]-'0'], 1), member.Member{}, page, nil, nil, false)), "data-live="); drawn != may {
			t.Errorf("whether %s listens for a visitor is %v", page, drawn)
		}
	}
	// Asked once it is known to answer: one that listens does not come back.
	if w := nobody.do(http.MethodGet, "/live/app/hours/p3", nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("a visitor may listen to a page that shows them no totals: %d", w.Code)
	}
	// Without the rule there are none.
	none := hoursKept()
	st.MemberData.Set = func() (*memberdata.Set, error) {
		return &memberdata.Set{Collections: []memberdata.Collection{none}}, nil
	}
	for page := range 3 {
		holdsNone(t, "totals nobody allowed", see(nobody, page), "\u00a0h</dd>", "near what they are", `scope="row">Garden`)
		holdsNone(t, "totals nobody allowed", see(ana, page), "\u00a0h</dd>", "near what they are", `scope="row">Garden`)
	}
}

// What is worked out and a file stand side by side: in a table, on a page of
// one's own, and in a preview. A form asks for the file and not for the other.
func TestAFileAndWhatIsWorkedOutStandSideBySide(t *testing.T) {
	c := hoursKept(memberdata.Rule{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"day", "hours", "rate", "pay", "sheet"}})
	c.Notice = "Your team sees what you add."
	c.Fields = append([]form.Field{{Name: "sheet", Label: "Timesheet", Kind: form.File, Accept: []string{"image"}}}, c.Fields...)
	for i := range 3 {
		c.Rules[i].Fields = append(c.Rules[i].Fields, "sheet")
	}
	table := map[string]any{"view": "table"}
	st, _, ana, bo := figureSite(t, c, table, map[string]any{"view": "figures", "show": "highest", "of": "rate"})
	st.StampKey = []byte("a key for this test, thirty two b")
	w := sendFiles(ana, "/app/hours", url.Values{AppPage: {"p0"}, AppKey: {"hours"}, "form_started": {earlier(ana, "/app/hours")}, "day": {"2026-03-02"},
		"project": {"Garden"}, "hours": {"4.5"}, "rate": {"1000"}, "pay": {"9999"}}, map[string][]byte{"sheet": picture(t, 40, 30)})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("adding one: %d\n%s", w.Code, w.Body)
	}
	for who, page := range map[string]string{"Ana": see(ana, 0), "Bo": see(bo, 0), "her own page": ana.do(http.MethodGet, "/my/hours", nil, "").Body.String()} {
		holdsNone(t, who, page, "9999", "9,999", `name="pay"`)
		holdsAll(t, who, page, `name="sheet" type="file"`)
	}
	for who, page := range map[string]string{"Ana": see(ana, 0), "Bo": see(bo, 0)} {
		holdsAll(t, who, page, "£4,500.00", "/sheet?v=", `<th scope="col">Pay</th>`, `<th scope="col">Timesheet</th>`)
	}
	// A number that says nothing of itself may be a year, and has no marks.
	holdsAll(t, "the highest rate", see(ana, 1), "<dd>1000</dd>")
	// How long a number is goes with it, so a long one is made to fit its card.
	holdsAll(t, "the highest rate", see(ana, 1), `style="--room:4"`)
	table["name"] = "hours"
	made := string(st.appDataSample(table, 1, "p0", nil))
	holdsAll(t, "a preview", made, "£", `aria-label="Timesheet"`, `<th scope="col">Pay</th>`)
	holdsNone(t, "a preview", made, `name="pay"`)
}

// Before it is published it is drawn of made-up numbers, or says what is
// wrong with it.
func TestAChartIsDrawnOfMadeUpNumbersFirst(t *testing.T) {
	c := hoursKept(memberdata.Rule{Who: memberdata.Member, May: memberdata.Total, Fields: []string{"hours"}})
	st, store, ana, _ := figureSite(t, c, figureLooks()...)
	logged(t, store, c, ana.memberID(t), "2026-03-02", "Garden", "777", "1000")
	for i, look := range figureLooks()[:4] {
		look["name"] = "hours"
		got := string(st.appDataSample(look, 1, "p0", nil))
		holdsAll(t, fmt.Sprint(i), got, "Made-up numbers")
		holdsNone(t, fmt.Sprint(i), got, "777,000", "data-live", "cannot be shown", "Nothing")
	}
	for why, look := range map[string]map[string]any{
		"wages, which is neither":     {"view": "bars", "group": "wages"},
		"hours":                       {"view": "bars", "group": "hours"},
		"which only figures and":      {"view": "table", "whose": "totals"},
		"always one person&#39;s own": {"view": "figures", "whose": "totals", "show": "highest", "of": "hours"},
		"pay":                         {"view": "figures", "whose": "totals", "show": "sum", "of": "pay"},
	} {
		look["name"] = "hours"
		got := string(st.appDataSample(look, 1, "p0", nil))
		holdsAll(t, why, got, "This cannot be shown", why)
		holdsNone(t, why, got, "Made-up", "<form")
	}
}

// The words of a choice are somebody's, and are words wherever a chart puts
// them; and no part of one is drawn by joining what somebody typed.
func TestAChartsWordsAreWords(t *testing.T) {
	c := hoursKept()
	c.Fields[1].Choices = []string{`<b onclick="x">`, "Kitchen"}
	c.Fields[2].Unit = `"><i>`
	_, store, ana, _ := figureSite(t, c, figureLooks()...)
	logged(t, store, c, ana.memberID(t), "2026-03-02", `<b onclick="x">`, "3", "20")
	for page := range 5 {
		got := see(ana, page)
		holdsNone(t, fmt.Sprint(page), got, `<b onclick`, `"><i>`, "ZgotmplZ")
	}
	holdsAll(t, "the bars", see(ana, 1), "&lt;b onclick")
}

func TestTheChartsClassesAreStyled(t *testing.T) {
	drawn, _ := os.ReadFile("appchart.go")
	for _, m := range regexp.MustCompile(`qz-fig[a-z-]*`).FindAllString(appHTML+string(drawn), -1) {
		if !strings.Contains(appCSS, "."+m) {
			t.Errorf("%s is not styled", m)
		}
	}
}

// Each colour stands out from every ground a chart is on, light and dark, by
// what WCAG 1.4.11 asks of what is not words.
func TestTheChartsColoursStandOut(t *testing.T) {
	colours := regexp.MustCompile(`\.(c[0-9on])\{--c:(?:var\(--primary,)?(#[0-9a-f]{6})`).FindAllStringSubmatch(appCSS, -1)
	if len(colours) != 11 {
		t.Fatalf("%d colours", len(colours))
	}
	site, _ := theme.New(nil, nil)
	for _, dark := range []bool{false, true} {
		for _, ground := range []string{"surface", "surface-container-low", "surface-container"} {
			on, _ := site.Value(ground, dark)
			for _, c := range colours {
				if got := theme.Contrast(c[2], on); got < 3 {
					t.Errorf("%s, %s, is %.2f to 1 on %s %s", c[1], c[2], got, ground, on)
				}
			}
		}
	}
}
