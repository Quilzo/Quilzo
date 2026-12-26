// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

func two() *int { n := 2; return &n }

// costs is what people spend: their own, and by its rules in nobody else's
// sight. What each comes to, and whether it is much, is worked out.
func costs(more ...Rule) Collection {
	all := []string{"what", "price", "number", "area", "day", "comes_to", "size"}
	asked := all[:5]
	return Collection{Name: "costs", Title: "Costs", Notice: "You see your own.",
		Purpose: "to show you what you spend", Basis: "contract", UntilErased: true,
		Fields: []form.Field{
			{Name: "what", Label: "What", Kind: form.Line, Required: true},
			{Name: "price", Label: "Price", Kind: form.Number, Unit: "£", Decimals: two()},
			{Name: "number", Label: "How many", Kind: form.Number},
			{Name: "area", Label: "Area", Kind: form.Choice, Choices: []string{"North", "South", "East"}},
			{Name: "day", Label: "Day", Kind: form.Date},
			{Name: "comes_to", Label: "Comes to", Kind: form.Formula, Formula: "price * number", Unit: "£", Decimals: two()},
			{Name: "size", Label: "Size", Kind: form.Formula, Formula: `if(comes_to >= 100, "Big", "Small")`},
		},
		Rules: append([]Rule{
			{Who: Owner, May: Read, Fields: all},
			{Who: Owner, May: Create, Fields: asked},
			{Who: Owner, May: Change, Fields: asked},
			{Who: Owner, May: Delete},
		}, more...)}
}

func opened(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func person(n int) string { return fmt.Sprintf("%032x", n+1) }

func keepOne(t *testing.T, st *Store, c *Collection, owner string, values map[string]string) Record {
	t.Helper()
	r, err := st.Create(c, owner, values)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func spent(price, area, day string) map[string]string {
	return map[string]string{"what": "Thing", "price": price, "number": "1", "area": area, "day": day}
}

func TestWhatIsWorkedOutIsAskedOfNobodyAndKeptNowhere(t *testing.T) {
	c := costs()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	st := opened(t)
	r := keepOne(t, st, &c, ana, map[string]string{"what": "Paint", "price": "12.5", "number": "10", "comes_to": "1"})
	if _, kept := r.Values["comes_to"]; kept {
		t.Errorf("somebody wrote what is worked out: %v", r.Values)
	}
	w := c.Worked(r, time.Now())
	if w.Values["comes_to"] != "125.00" || w.Values["size"] != "Big" {
		t.Errorf("worked out as %v", w.Values)
	}
	if _, kept := r.Values["comes_to"]; kept {
		t.Error("working one out changed the record")
	}
	if _, _, err := c.Decide(c.FieldsFor(Who{Kind: Owner}, Change), map[string]string{"comes_to": "1"}); err == nil {
		t.Error("somebody may set what is worked out")
	}
	// A record whose file says otherwise is still worked out.
	r.Values["size"] = "Enormous"
	if got := c.Worked(r, time.Now()).Values["size"]; got != "Big" {
		t.Errorf("what a file says stood: %q", got)
	}
	// With one missing there is nothing to say, and no error either.
	r.Values["number"] = ""
	if got := c.Worked(r, time.Now()).Values; got["comes_to"] != "" || got["size"] != "" {
		t.Errorf("worked out of nothing: %v", got)
	}
	for _, f := range c.asForm(nil).Fields {
		if f.Kind == form.Formula || f.Unit != "" || f.Decimals != nil {
			t.Errorf("the form asks %+v", f)
		}
	}
	if k, choices := c.Gives("size"); k != form.Choice || strings.Join(choices, " ") != "Big Small" {
		t.Errorf("size gives %v %v", k, choices)
	}
	if got := strings.Join(c.From("size"), " "); got != "price number" {
		t.Errorf("size is from %q", got)
	}
}

func TestAFormulaThatWouldTellOrCannotWorkIsRefused(t *testing.T) {
	for why, change := range map[string]func(*Collection){
		"let them read both, or neither": func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Member, May: Read, Fields: []string{"what", "price", "comes_to"}})
		},
		"nobody writes it":                          func(c *Collection) { c.Rules[2].Fields = append(slices.Clone(c.Rules[2].Fields), "comes_to") },
		"it names itself":                           func(c *Collection) { c.Fields[5].Formula = "comes_to + 1" },
		"worked out after it; put it below size":    func(c *Collection) { c.Fields[5].Formula = `if(size = "Big", 1, 0)` },
		"what, which holds whatever somebody types": func(c *Collection) { c.Fields[5].Formula = "what * 2" },
		"there are price, number, area, day":        func(c *Collection) { c.Fields[5].Formula = "cost * 2" },
		"the end is where a number":                 func(c *Collection) { c.Fields[5].Formula = "price *" },
		"is of the kind formula":                    func(c *Collection) { c.Fields[1].Formula = "1 + 1" },
		"which only a number has":                   func(c *Collection) { c.Fields[0].Unit = "£" },
		"which have no unit and no decimals":        func(c *Collection) { c.Fields[6].Unit = "£" },
		"a unit is a few letters or a sign":         func(c *Collection) { c.Fields[1].Unit = "pounds and pence" },
		"it is between 0 and 10":                    func(c *Collection) { n := 11; c.Fields[1].Decimals = &n },
		"not required of anybody":                   func(c *Collection) { c.Fields[5].Required = true },
	} {
		c := costs()
		change(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, and not %q", err, why)
		}
	}
	// And a form, which is not a record, has none.
	f := form.Form{Name: "f", Purpose: "to know", Basis: "contract", RetentionDays: 10, Notice: "We read it.",
		Fields: []form.Field{{Name: "a", Label: "A", Kind: form.Number, Unit: "kg"}}}
	if err := f.Validate(); err == nil || !strings.Contains(err.Error(), "for what people keep in an app") {
		t.Errorf("a form took a unit: %v", err)
	}
}

// A field worked out of others is shown on a record only where its writer
// was told that all of those would be.
func TestAFormulaIsShownWhereWhatItIsFromIs(t *testing.T) {
	was := costs(Rule{Who: Member, May: Read, Fields: []string{"what", "price"}})
	st := opened(t)
	r := keepOne(t, st, &was, ana, spent("7", "North", ""))
	now := costs(Rule{Who: Member, May: Read, Fields: []string{"what", "price", "number", "comes_to"}})
	if err := now.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := sees(now, r, bob); got != "what price" {
		t.Errorf("one written before is shown %q", got)
	}
	if got := sees(now, keepOne(t, st, &now, ana, spent("7", "North", "")), bob); got != "what price number comes_to" {
		t.Errorf("one written now is shown %q", got)
	}
}

func TestNumbersAreWrittenAsPeopleReadThem(t *testing.T) {
	for _, x := range []struct {
		n                float64
		dec              int
		unit, lang, want string
	}{
		{1234.5, 2, "£", "en", "£1234.50"}, {12345.678, 2, "£", "en-GB", "£12,345.68"}, {-12, 0, "£", "en", "-£12"},
		{1234567.5, -1, "", "de", "1.234.567,5"}, {12.5, 1, "€", "fr", "12,5\u00a0€"}, {3, -1, "kg", "en", "3\u00a0kg"},
		{45.25, 1, "%", "en", "45.3%"}, {45, 0, "%", "de", "45\u00a0%"}, {6.02e23, -1, "", "en", "6.02 × 10²³"}, {1.5e-9, -1, "m", "de", "1,5 × 10⁻⁹\u00a0m"},
		{0, 2, "", "en", "0.00"}, {-0.001, 2, "", "en", "0.00"},
	} {
		if got := Figure(x.n, x.dec, x.unit, x.lang); got != x.want {
			t.Errorf("%v is %q, not %q", x, got, x.want)
		}
	}
	// A number that says nothing of itself is left as it was typed: a year.
	if got := Written(form.Field{Kind: form.Number}, "12026", "en"); got != "12026" {
		t.Errorf("a plain number is written %q", got)
	}
	if got := Written(form.Field{Kind: form.Number, Unit: "£"}, "nan", "en"); got != "nan" {
		t.Errorf("what is no number is written %q", got)
	}
}

// -- figures and charts ----------------------------------------------------

func values(a Answer) string {
	var out []string
	for i, g := range a.Groups {
		name := g.Name
		switch {
		case !g.Day.IsZero():
			name = g.Day.Format("02 Jan")
		case g.None:
			name = "-"
		case g.Other:
			name = "other"
		}
		var row []string
		for _, x := range a.Cells[i] {
			switch {
			case x.Held:
				row = append(row, "held")
			case !x.Given:
				row = append(row, "none")
			default:
				row = append(row, strconv.FormatFloat(x.Value, 'g', 6, 64))
			}
		}
		out = append(out, name+"="+strings.Join(row, "/"))
	}
	return strings.Join(out, " ")
}

func TestAChartIsOfWhatSomebodyMayRead(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	open := Rule{Who: Member, May: Read, Fields: []string{"what", "area", "day"}}
	c := costs(open)
	st := opened(t)
	st.Now = func() time.Time { return now }
	for _, v := range []map[string]string{spent("100", "North", "2026-06-01"), spent("5", "South", "2026-06-09"), spent("", "", "2026-06-10")} {
		keepOne(t, st, &c, ana, v)
	}
	bobs := keepOne(t, st, &c, bob, spent("7777", "North", "2026-06-09"))
	raw, _, _, err := st.Look(c.Name)
	if err != nil {
		t.Fatal(err)
	}
	recs := c.WorkedAll(raw, now)
	ask := func(q Question, who string, mine bool) string {
		if err := q.Check(&c); err != nil {
			t.Fatal(err)
		}
		a := c.Answer(q, recs, who, mine, now)
		return strings.TrimSpace(strconv.FormatFloat(a.All.Value, 'g', -1, 64) + " " + values(a))
	}
	// Everybody signed in sees whose area each is in, and not what it cost:
	// the count is of all four, and the sum of their own.
	if got := ask(Question{Show: Count, By: "area"}, ana, false); got != "4 North=2 South=1 East=0 -=1" {
		t.Errorf("Ana's count is %q", got)
	}
	if got := ask(Question{Show: Sum, Of: "price", By: "area"}, ana, false); got != "105 North=100 South=5 East=0" {
		t.Errorf("Ana's sum is %q", got)
	}
	if got := ask(Question{Show: Sum, Of: "comes_to"}, bob, false); got != "7777" {
		t.Errorf("Bob's sum is %q", got)
	}
	if got := ask(Question{Show: Highest, Of: "price"}, bob, true); got != "7777" {
		t.Errorf("Bob's highest is %q", got)
	}
	// What narrows it is read too: how many cost over something says what
	// somebody else's cost.
	if got := ask(Question{Show: Count, Where: map[string][]string{"size": {"Big"}}}, ana, false); got != "1" {
		t.Errorf("Ana counts %q big ones, and knows of one", got)
	}
	if got := ask(Question{Show: Count, By: "size"}, ana, false); got != "3 Big=1 Small=1 -=1" {
		t.Errorf("Ana's sizes are %q", got)
	}
	// A visitor sees nothing: no rule shows them anything.
	if a := c.Answer(Question{Show: Count, By: "area"}, recs, "", false, now); !a.Empty() {
		t.Errorf("a visitor is shown %+v", a)
	}
	if a := c.Answer(Question{Show: Count}, recs, "", true, now); !a.Empty() {
		t.Errorf("a visitor's own are %+v", a)
	}
	// One that waits for staff is in nobody's figures but its writer's.
	if _, err := st.Hold(c.Name, bobs.ID); err != nil {
		t.Fatal(err)
	}
	raw, _, _, _ = st.Look(c.Name)
	if a := c.Answer(Question{Show: Count}, raw, ana, false, now); a.All.N != 3 {
		t.Errorf("a held one is counted: %+v", a.All)
	}
}

func TestAChartGoesByDaysWeeksAndMonths(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC) // a Wednesday
	c := costs()
	var recs []Record
	add := func(price, day string) {
		recs = append(recs, Record{ID: strconv.Itoa(len(recs)), Owner: ana, Created: now, Values: spent(price, "North", day)})
	}
	add("1", "2026-06-10")
	add("2", "2026-06-08")
	add("4", "2026-06-07")
	add("8", "2026-05-31")
	add("16", "")
	add("32", "0206-06-01")
	for _, x := range []struct {
		q    Question
		want string
		step string
	}{
		{Question{Show: Sum, Of: "price", By: "day", LastDays: 4, Day: "day"}, "07 Jun=4 08 Jun=2 09 Jun=0 10 Jun=1", "day"},
		{Question{Show: Sum, Of: "price", By: "day", Every: "week"}, "25 May=8 01 Jun=4 08 Jun=3", "week"},
		{Question{Show: Average, Of: "price", By: "day", Every: "month"}, "01 May=8 01 Jun=2.33333", "month"},
		{Question{Show: Count, By: Added, Every: "day"}, "10 Jun=6", "day"},
		{Question{Show: Count, By: "day", LastDays: 3000, Every: "day", Day: "day"}, "", "month"},
		{Question{Show: Average, Of: "price", By: "area"}, "North=10.5 South=none East=none", ""},
	} {
		if err := x.q.Check(&c); err != nil {
			t.Fatal(err)
		}
		a := c.Answer(x.q, recs, ana, false, now)
		if got := values(a); x.want != "" && got != x.want || a.Every != x.step {
			t.Errorf("%s: %q by %q, not %q by %q", x.q.Key(), got, a.Every, x.want, x.step)
		}
		if x.q.By == "day" && x.q.LastDays == 0 && a.Undated != 2 {
			t.Errorf("%d are said to have no day", a.Undated)
		}
	}
}

func TestAQuestionThatCannotBeAskedSaysWhy(t *testing.T) {
	c := costs()
	for why, q := range map[string]Question{
		`it shows "median"`:                                              {Show: "median"},
		"needs of, the number it is the sum of":                          {Show: Sum},
		"not a number of costs; its numbers are price, number, comes_to": {Show: Sum, Of: "what"},
		"neither a choice nor a date":                                    {Show: Count, By: "what"},
		"goes by day, week, month, year":                                 {Show: Count, By: "day", Every: "hour"},
		"split by a choice":                                              {Show: Count, By: "day", Split: "day"},
		`area is never "West"`:                                           {Show: Count, Where: map[string][]string{"area": {"West"}}},
		"not a field of costs":                                           {Show: Count, Where: map[string][]string{"town": {"West"}}},
		"which is not a date of costs":                                   {Show: Count, LastDays: 3, Day: "area"},
		"the most is":                                                    {Show: Count, LastDays: 99999, Day: "day"},
	} {
		if err := q.Check(&c); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, and not %q", err, why)
		}
	}
}

// -- totals of what somebody may not read ----------------------------------

func totalled(least int, fields ...string) Rule {
	return Rule{Who: Anyone, May: Total, Fields: fields, Least: least}
}

func TestATotalIsShownWhereARuleSaysSo(t *testing.T) {
	c := costs()
	q := Question{Show: Sum, Of: "price", By: "area"}
	if err := c.CheckTotal(q, true); err != ErrNoTotals {
		t.Errorf("totals with no rule: %v", err)
	}
	c = costs(Rule{Who: Member, May: Total, Fields: []string{"price", "area", Added}})
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckTotal(q, true); err != nil {
		t.Error(err)
	}
	if err := c.CheckTotal(q, false); err != ErrNoTotals {
		t.Errorf("a visitor is shown what members are: %v", err)
	}
	for why, q := range map[string]Question{
		"always one person's own":             {Show: Highest, Of: "price"},
		"no rule lets it be totalled by day":  {Show: Count, By: "day"},
		"no rule lets it be totalled by size": {Show: Count, Where: map[string][]string{"size": {"Big"}}},
		"picked out by it":                    {Show: Count, Where: map[string][]string{"what": {"Thing"}}},
	} {
		if err := c.CheckTotal(q, true); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, and not %q", err, why)
		}
	}
	// No rule to read is one to read the totals, nor the other way about.
	if got := c.Shared(true); len(got) != 0 {
		t.Errorf("a rule for totals shows records: %v", got)
	}
	if got := c.SeenBy(); !strings.Contains(got, "Nobody else sees what is written here") || !strings.Contains(got, "only for 5 people or more") {
		t.Errorf("whoever writes one is told %q", got)
	}
	for why, r := range map[string]Rule{
		"between 3 and 1000 people":           {Who: Member, May: Total, Fields: []string{"price"}, Least: 2},
		"holds words, which come to no total": {Who: Member, May: Total, Fields: []string{"what"}},
		"for people who may not read":         {Who: Staff, May: Total, Fields: []string{"price"}},
		"for a rule that allows totals":       {Who: Member, May: Read, Fields: []string{"price"}, Least: 9},
	} {
		c := costs(r)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, and not %q", err, why)
		}
	}
}

// ask is a total as somebody is shown it.
func askTotal(t *testing.T, st *Store, c *Collection, q Question, now time.Time) Answer {
	t.Helper()
	if err := c.CheckTotal(q, false); err != nil {
		t.Fatal(err)
	}
	a, err := st.Totals(c, []Question{q}, q, now)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestATotalOfTooFewIsHeldBack(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	sum, byArea := Question{Show: Sum, Of: "price"}, Question{Show: Sum, Of: "price", By: "area"}
	count := Question{Show: Count, By: "area"}
	each := func(n int, price, area string) (out []map[string]string) {
		for range n {
			out = append(out, spent(price, area, "2026-06-01"))
		}
		return out
	}
	for name, x := range map[string]struct {
		people [][]map[string]string
		q      Question
		want   string // the bars, or "all" when nothing is shown
		all    float64
	}{
		"four people are too few":                 {[][]map[string]string{each(1, "10", "North"), each(1, "10", "North"), each(1, "10", "North"), each(1, "10", "North")}, sum, "all", 0},
		"one person with many records is one":     {[][]map[string]string{each(30, "10", "North")}, sum, "all", 0},
		"five are enough":                         {[][]map[string]string{each(1, "10", ""), each(1, "10", ""), each(1, "10", ""), each(1, "10", ""), each(1, "10", "")}, sum, "", 50},
		"one who is nearly all of it is alone":    {[][]map[string]string{each(1, "9000", ""), each(1, "10", ""), each(1, "10", ""), each(1, "10", ""), each(1, "10", "")}, sum, "all", 0},
		"everybody the same says it of each":      {[][]map[string]string{each(1, "1", "North"), each(1, "2", "North"), each(1, "3", "North"), each(1, "4", "North"), each(1, "5", "North"), each(1, "6", "North")}, count, "all", 0},
		"one bar held takes the next with it":     {append(append(many(6, "10", "North"), many(5, "10", "South")...), many(1, "10", "East")...), byArea, "North=60 South=held East=held", 120},
		"two of too few that are enough together": {append(append(many(6, "10", "North"), many(3, "10", "South")...), many(4, "10", "East")...), byArea, "North=60 South=held East=held", 130},
		"none held when all are of enough":        {append(append(many(6, "10", "North"), many(5, "10", "South")...), many(5, "10", "East")...), byArea, "North=60 South=50 East=50", 160},
	} {
		t.Run(name, func(t *testing.T) {
			c, st := costs(totalled(5, "price", "area")), opened(t)
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
			for i, theirs := range x.people {
				for _, v := range theirs {
					keepOne(t, st, &c, person(i), v)
				}
			}
			a := askTotal(t, st, &c, x.q, now)
			if x.want == "all" {
				if !a.Held || a.All != (Cell{}) || a.Groups != nil || a.Cells != nil {
					t.Errorf("shown %+v", a)
				}
				return
			}
			if got := values(a); got != x.want || a.All.Value != x.all {
				t.Errorf("shown %q of %v, not %q of %v", got, a.All.Value, x.want, x.all)
			}
			if a.All.N > 1 {
				t.Errorf("a sum says how many it is of: %+v", a.All)
			}
		})
	}
}

func many(n int, price, area string) (out [][]map[string]string) {
	for range n {
		out = append(out, []map[string]string{spent(price, area, "2026-06-01")})
	}
	return out
}

// Narrowed and shared out at once, every part must be of enough, or the
// split goes, or the whole of it.
func TestATotalSharedOutTwoWaysIsAllOrNothing(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	c, st := costs(totalled(5, "price", "area", "size", "day")), opened(t)
	n := 0
	add := func(k int, price, area, day string) {
		for range k {
			keepOne(t, st, &c, person(n), spent(price, area, day))
			n++
		}
	}
	add(6, "200", "North", "2026-06-01")
	add(6, "10", "North", "2026-06-02")
	add(6, "200", "South", "2026-05-01")
	add(5, "10", "South", "2026-05-02")
	q := Question{Show: Count, By: "area", Split: "size"}
	if a := askTotal(t, st, &c, q, now); values(a) != "North=6/6 South=6/5 East=0/0" || a.NoSplit || a.Held {
		t.Errorf("%s %+v", values(a), a)
	}
	// One more, alone where they are: the split goes, since which of its
	// parts is of one person could be worked out from the rest.
	st = opened(t)
	n = 0
	add(6, "200", "North", "2026-06-01")
	add(6, "10", "North", "2026-06-02")
	add(6, "200", "South", "2026-05-01")
	add(1, "10", "South", "2026-05-02")
	if a := askTotal(t, st, &c, q, now); values(a) != "North=12 South=7 East=0" || !a.NoSplit {
		t.Errorf("%s %+v", values(a), a)
	}
	// Narrowed to a part of too few, it is not shown at all.
	if a := askTotal(t, st, &c, Question{Show: Count, Where: map[string][]string{"area": {"South"}}, By: "size"}, now); !a.Held || a.Groups != nil {
		t.Errorf("%+v", a)
	}
	// Days of too few become the weeks, or the months, that are of enough.
	st = opened(t)
	n = 0
	for d := 1; d <= 9; d++ {
		add(1, "10", "North", fmt.Sprintf("2026-05-%02d", d))
		add(1, "10", "North", fmt.Sprintf("2026-06-%02d", d))
	}
	if a := askTotal(t, st, &c, Question{Show: Count, By: "day", Every: "day"}, now); values(a) != "01 May=9 01 Jun=9" || a.Every != "month" {
		t.Errorf("%s by %s", values(a), a.Every)
	}
}

// Whatever people keep, nothing that is shown, nor what is left when it is
// taken from the whole, is of fewer people than the rule says.
func TestNoTotalCanBeTakenApart(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	c := costs(totalled(3, "price", "area", "day"))
	areas := []string{"North", "South", "East", ""}
	shownSome := 0
	for round := range 3000 {
		var recs []Record
		for p := range 1 + rnd.Intn(14) {
			for range 1 + rnd.Intn(3) {
				recs = append(recs, Record{ID: strconv.Itoa(len(recs)), Owner: person(p), Created: now,
					Values: spent(strconv.Itoa(1+rnd.Intn(50)), areas[min(3, rnd.Intn(6)/2+rnd.Intn(2))], fmt.Sprintf("2026-05-%02d", 1+rnd.Intn(25)))})
			}
		}
		people := func(in func(Record) bool) int {
			who := map[string]bool{}
			for _, r := range recs {
				if in(r) {
					who[r.Owner] = true
				}
			}
			return len(who)
		}
		q := []Question{{Show: Sum, Of: "price", By: "area"}, {Show: Count, By: "area"}, {Show: Average, Of: "price", By: "day", Every: "week"}}[round%3]
		a := c.total(q, recs, 3, now)
		if a.All.N == 0 {
			if a.Groups != nil || a.All.Value != 0 {
				t.Fatalf("round %d: withheld, and says %+v", round, a)
			}
			continue
		}
		shownSome++
		of := func(g Group) func(Record) bool {
			return func(r Record) bool {
				if q.By == "area" {
					return r.Values["area"] == g.Name
				}
				d, _ := time.Parse(time.DateOnly, r.Values["day"])
				return !d.Before(g.Day) && d.Before(nextOf(g.Day, a.Every))
			}
		}
		shown := func(r Record) bool { return false }
		for i, g := range a.Groups {
			n, x := people(of(g)), a.Cells[i][0]
			if !x.Held && n > 0 && n < 3 {
				t.Fatalf("round %d: %v is of %d people: %s", round, g, n, values(a))
			}
			if x.Held && (x.N != 0 || x.Value != 0 || x.Given) {
				t.Fatalf("round %d: a held one says %+v", round, x)
			}
			if !x.Held {
				was, in := shown, of(g)
				shown = func(r Record) bool { return was(r) || in(r) }
			}
		}
		if rest := people(func(r Record) bool { return !shown(r) }); rest > 0 && rest < 3 {
			t.Fatalf("round %d: what is left is of %d people: %s", round, rest, values(a))
		}
	}
	if shownSome < 500 {
		t.Errorf("only %d of 3000 showed anything, so this shows nothing", shownSome)
	}
}

// A total that moved each time somebody added something would say what they
// added. It moves when as many have as the smallest group is.
func TestATotalWaitsUntilEnoughPeopleHaveChangedIt(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	c, st := costs(totalled(5, "price")), opened(t)
	q := Question{Show: Sum, Of: "price"}
	see := func() string {
		now = now.Add(time.Hour)
		a := askTotal(t, st, &c, q, now)
		if a.Held {
			return "held"
		}
		return strconv.FormatFloat(a.All.Value, 'f', -1, 64)
	}
	for i := range 4 {
		keepOne(t, st, &c, person(i), spent("10", "", ""))
		if got := see(); got != "held" {
			t.Fatalf("of %d people it is %s", i+1, got)
		}
	}
	keepOne(t, st, &c, person(4), spent("10", "", ""))
	if got := see(); got != "50" {
		t.Fatalf("of five it is %s", got)
	}
	// One person, however often they change theirs, is one.
	r := keepOne(t, st, &c, person(9), spent("7", "", ""))
	for i := range 8 {
		if _, err := st.Change(c.Name, person(9), r.ID, []string{"price"}, map[string]string{"price": strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
		if got := see(); got != "50" {
			t.Fatalf("one person's change shows: %s", got)
		}
	}
	// It stays so for a store that has only the file to go by.
	again, err := Open(st.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if a := askTotal(t, again, &c, q, now); a.All.Value != 50 {
		t.Errorf("after starting again it is %v", a.All.Value)
	}
	for i := range 3 {
		keepOne(t, st, &c, person(10+i), spent("20", "", ""))
	}
	if got := see(); got != "50" {
		t.Fatalf("four people's changes show: %s", got)
	}
	// Somebody who goes is one more who changed it.
	if _, err := st.EraseOwner(person(0)); err != nil {
		t.Fatal(err)
	}
	if got := see(); got != "107" {
		t.Errorf("after five it is %s", got)
	}
}

func TestWhoeverIsErasedLeavesTheTotals(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	c, st := costs(totalled(5, "price")), opened(t)
	for i := range 7 {
		keepOne(t, st, &c, person(i), spent("1234567", "", ""))
	}
	q := Question{Show: Sum, Of: "price"}
	before := askTotal(t, st, &c, q, now)
	path := filepath.Join(st.Dir, c.Name, totalsFile)
	read := func() (kept, string) {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var k kept
		if err := json.Unmarshal(body, &k); err != nil {
			t.Fatal(err)
		}
		return k, string(body)
	}
	k, body := read()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others may read %v %v", fi.Mode(), err)
	}
	if strings.Contains(body, person(3)) || strings.Contains(body, "1234567\"") {
		t.Errorf("the file names somebody, or what they wrote: %s", body)
	}
	if _, err := st.EraseOwner(person(3)); err != nil {
		t.Fatal(err)
	}
	after, _ := read()
	if _, still := after.People[k.name(person(3))]; still || len(after.People) != 6 || after.Left != 1 {
		t.Errorf("after they were erased it holds %d people and %d who left", len(after.People), after.Left)
	}
	if a := askTotal(t, st, &c, q, now); a.All.Value != before.All.Value {
		t.Errorf("one person going shows what theirs was: %v, and %v before", a.All.Value, before.All.Value)
	}
	// Everybody going leaves nothing that is shown of them.
	for i := range 7 {
		if _, err := st.EraseOwner(person(i)); err != nil {
			t.Fatal(err)
		}
	}
	if a := askTotal(t, st, &c, q, now); !a.Held {
		t.Errorf("with nobody left it says %+v", a)
	}
}

// Somebody who was told that nobody would see totals of theirs is in none.
func TestOnlyWhatWasWrittenKnowingOfTheTotalsIsInThem(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	was, c, st := costs(), costs(totalled(5, "price", "area")), opened(t)
	q := Question{Show: Count}
	for i := range 6 {
		keepOne(t, st, &was, person(i), spent("10", "North", ""))
	}
	if a := askTotal(t, st, &c, q, now); !a.Held {
		t.Errorf("shown %+v", a)
	}
	for i := range 6 {
		keepOne(t, st, &c, person(20+i), spent("10", "North", ""))
	}
	if a := askTotal(t, st, &c, q, now); a.All.N != 6 {
		t.Errorf("shown %+v", a.All)
	}
}
