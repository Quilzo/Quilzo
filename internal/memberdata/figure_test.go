// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"fmt"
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
	if w.Values["comes_to"] != "125" || w.Values["size"] != "Big" {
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
		"nobody writes it":                       func(c *Collection) { c.Rules[2].Fields = append(slices.Clone(c.Rules[2].Fields), "comes_to") },
		"it names itself":                        func(c *Collection) { c.Fields[5].Formula = "comes_to + 1" },
		"worked out after it; put it below size": func(c *Collection) { c.Fields[5].Formula = `if(size = "Big", 1, 0)` },
		"what, and a formula uses only numbers":  func(c *Collection) { c.Fields[5].Formula = "what * 2" },
		"there are price, number, area, day":     func(c *Collection) { c.Fields[5].Formula = "cost * 2" },
		"the end is where a number":              func(c *Collection) { c.Fields[5].Formula = "price *" },
		"is of the kind formula":                 func(c *Collection) { c.Fields[1].Formula = "1 + 1" },
		"which only a number has":                func(c *Collection) { c.Fields[0].Unit = "£" },
		"which have no unit and no decimals":     func(c *Collection) { c.Fields[6].Unit = "£" },
		"a unit is a few letters or a sign":      func(c *Collection) { c.Fields[1].Unit = "pounds and pence" },
		"it is between 0 and 10":                 func(c *Collection) { n := 11; c.Fields[1].Decimals = &n },
		"not required of anybody":                func(c *Collection) { c.Fields[5].Required = true },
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
		{1234.5, 2, "£", "en", "£1,234.50"}, {12345.678, 2, "£", "en-GB", "£12,345.68"}, {-12, 0, "£", "en", "-£12"},
		{1234567.5, -1, "", "de", "1.234.567,5"}, {1250, 2, "£", "en", "£1,250.00"}, {1250, -1, "", "de", "1.250"},
		{1250, -1, "", "es", "1250"}, {12500, -1, "", "es", "12.500"}, {999, -1, "", "en", "999"}, {-1250, -1, "", "en", "-1,250"},
		{12.5, 1, "€", "fr", "12,5\u00a0€"}, {3, -1, "kg", "en", "3\u00a0kg"},
		{45.25, 1, "%", "en", "45.3%"}, {45, 0, "%", "de", "45\u00a0%"}, {6.02e23, -1, "", "en", "6.02 × 10²³"}, {1.5e-9, -1, "m", "de", "1,5 × 10⁻⁹\u00a0m"},
		{0, 2, "", "en", "0.00"}, {-0.001, 2, "", "en", "0.00"},
	} {
		if got := Say(x.n, x.dec, x.unit, x.lang); got != x.want {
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
		a := c.Answer(q, recs, Reader{ID: who}, mine, now)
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
	if a := c.Answer(Question{Show: Count, By: "area"}, recs, Visitor, false, now); a.All.N != 0 || a.shows() && a.All.Value != 0 {
		t.Errorf("a visitor is shown %+v", a)
	}
	if a := c.Answer(Question{Show: Count}, recs, Visitor, true, now); a.All.N != 0 || a.shows() && a.All.Value != 0 {
		t.Errorf("a visitor's own are %+v", a)
	}
	// One that waits for staff is in nobody's figures but its writer's.
	if _, err := st.Hold(c.Name, bobs.ID); err != nil {
		t.Fatal(err)
	}
	raw, _, _, _ = st.Look(c.Name)
	if a := c.Answer(Question{Show: Count}, raw, Reader{ID: ana}, false, now); a.All.N != 3 {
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
		a := c.Answer(x.q, recs, Reader{ID: ana}, false, now)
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

// What things cost adds up to the penny, however many there are.
func TestSumsAreExact(t *testing.T) {
	c := costs()
	var recs []Record
	for i := range 10_000 {
		recs = append(recs, Record{ID: strconv.Itoa(i), Values: map[string]string{"price": "0.07", "number": "3"}})
	}
	recs = c.WorkedAll(recs, time.Now())
	for q, want := range map[string]float64{"price": 700, "comes_to": 2100} {
		if got := c.Made(Question{Show: Sum, Of: q}, recs, time.Now()).All.Value; got != want {
			t.Errorf("%s comes to %v, not %v", q, got, want)
		}
	}
	if got := c.Made(Question{Show: Average, Of: "price"}, recs, time.Now()).All.Value; got != 0.07 {
		t.Errorf("the average is %v", got)
	}
}

// However often one formula names another, it is known at once what each
// gives: each time over again, these would take longer than anybody lives.
func TestFormulasOfFormulasEnd(t *testing.T) {
	c, name := costs(), "comes_to"
	c.Fields = c.Fields[:6]
	for i := range MaxWorked - 1 {
		next := fmt.Sprintf("x%d", i)
		c.Fields = append(c.Fields, form.Field{Name: next, Label: next, Kind: form.Formula, Formula: name + strings.Repeat("+"+name, 40)})
		c.Rules[0].Fields = append(c.Rules[0].Fields[:len(c.Rules[0].Fields):len(c.Rules[0].Fields)], next)
		name = next
	}
	c.Rules[0].Fields = slices.DeleteFunc(c.Rules[0].Fields, func(f string) bool { return f == "size" })
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if k, _ := c.Gives(name); k != form.Number {
		t.Errorf("the last gives %v", k)
	}
	if got := strings.Join(c.From(name), " "); got != "price number" {
		t.Errorf("it is from %s", got)
	}
	w := c.Worked(Record{Values: map[string]string{"price": "0.1", "number": "3"}}, time.Now())
	if w.Values[name] != "165098709514874532.3" { // 0.3 times 41, eleven times over
		t.Errorf("it comes to %q", w.Values[name])
	}
}

// Hours by job: the job that took most first, and past so many the rest
// together. Whoever looks reads the names they may.
func TestAChartGoesByWhatRecordsBelongTo(t *testing.T) {
	c := costs()
	c.Fields = append(c.Fields, form.Field{Name: "job", Label: "Job", Kind: form.Record, In: "jobs"})
	c.Rules[0].Fields = append(slices.Clone(c.Rules[0].Fields), "job")
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	job := func(n int) string { return fmt.Sprintf("%032x", n) }
	var recs []Record
	for n := range 30 {
		for range 1 + n%2 {
			recs = append(recs, Record{ID: job(100 + len(recs)), Owner: "a", Values: map[string]string{"price": strconv.Itoa(n), "number": "1", "job": job(n)}})
		}
	}
	recs = append(recs, Record{ID: job(999), Owner: "a", Values: map[string]string{"price": "5", "number": "1"}})
	q := Question{Show: Sum, Of: "price", By: "job"}
	if err := q.Check(&c); err != nil {
		t.Fatal(err)
	}
	a := c.Answer(q, recs, Reader{ID: "a"}, true, time.Now())
	if len(a.Groups) != maxLinked+2 || a.Groups[0].Name != job(29) || !a.Groups[maxLinked].Other || !a.Groups[maxLinked+1].None {
		t.Fatalf("%+v", a.Groups)
	}
	total := 0.0
	for _, row := range a.Cells {
		total += row[0].Value
	}
	if total != a.All.Value || a.Cells[0][0].Value != 58 {
		t.Errorf("the bars come to %v, and all of it to %v", total, a.All.Value)
	}
	named := a.Linked(&c, "job", func(in, id string) string { return in + " " + id[30:] })
	if named.Groups[0].Name != "jobs 1d" || a.Groups[0].Name != job(29) {
		t.Errorf("named: %+v", named.Groups[0])
	}
	if err := (Question{Show: Count, By: "area", Split: "job"}).Check(&c); err == nil {
		t.Error("a chart is split by what records belong to, which has no end")
	}
}
