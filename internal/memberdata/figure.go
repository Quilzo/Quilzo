// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/formula"
)

// Figures and charts: how many there are, what they come to, and how that is
// shared out among the choices of a field or over time.
//
// # Worked out from what whoever is asking may read
//
// A chart is one more way of reading records, and it would be the easiest one
// to get wrong: the sum of a column nobody may see is still that column. So
// an answer is made only from records the rules show somebody, and only where
// they may read every field it needs, the ones it is narrowed by among them
// (Collection.Answer). Two people looking at one chart see two answers when
// the rules show them different records, and a member shown only their own
// sees their own figures.
//
// Totals of records somebody may not read are another thing, which a rule
// allows by name or nobody has: totals.go.

// What a figure shows.
const (
	Count   = "count"
	Sum     = "sum"
	Average = "average"
	Lowest  = "lowest"
	Highest = "highest"
)

// Shows is what a figure may show, in the order somebody chooses from.
var Shows = []string{Count, Sum, Average, Lowest, Highest}

// Steps are what a chart over time goes by.
var Steps = []string{"day", "week", "month", "year"}

// Added is the day a record was made, for a chart over time and for the last
// days of one, in a collection that has no field of that name.
const Added = "added"

// Chart views of a page's section, and a row of figures.
const (
	Figures = "figures"
	Bars    = "bars"
	Columns = "columns"
	Line    = "line"
)

const (
	// maxFigures is how many figures one section shows.
	maxFigures = 8
	// maxSteps is how many days, weeks or months a chart draws; one over it
	// goes by the next step up.
	maxSteps = 100
	// maxSeries is how many choices are told apart in one chart, by colours
	// everybody can tell apart. The rest are drawn together.
	maxSeries = 8
	// maxLinked is how many records a chart that goes by one has bars for:
	// those that come to most, and the rest together.
	maxLinked = 20
	// MaxLastDays is the furthest back a figure may ask for.
	MaxLastDays = 3660
	// farOff is how many years from now a date is still drawn over time: one
	// typed as 0206 would otherwise make a chart of eighteen centuries.
	farOff = 100
)

// Question is one figure, or one chart, asked of a collection's records.
type Question struct {
	Show string `json:"show"`
	// Of is the number it is of; count needs none.
	Of string `json:"of,omitempty"`
	// By is what a chart goes by: a choice, or a date and then Every step.
	By    string `json:"by,omitempty"`
	Every string `json:"every,omitempty"`
	// Split tells the choices of another field apart.
	Split string `json:"split,omitempty"`
	// Where narrows it to records whose field is one of these.
	Where map[string][]string `json:"where,omitempty"`
	// LastDays narrows it to the last few days by Day, a date.
	LastDays int    `json:"last_days,omitempty"`
	Day      string `json:"day,omitempty"`
}

// Key is a word for the question, the same for the same one.
func (q Question) Key() string {
	b, _ := json.Marshal(q) // a map's keys are written in order
	return string(b)
}

// Needs are the fields it reads, each once.
func (q Question) Needs() []string {
	var out []string
	add := func(f string) {
		if f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	if q.Show != Count {
		add(q.Of)
	}
	add(q.By)
	add(q.Split)
	for f := range q.Where {
		add(f)
	}
	if q.LastDays > 0 {
		add(q.Day)
	}
	slices.Sort(out)
	return out
}

// named are the collection's fields of some kinds, for an error to offer.
func (c *Collection) named(kinds ...form.Kind) string {
	var out []string
	for _, fl := range c.Fields {
		if k, _ := c.Gives(fl.Name); slices.Contains(kinds, k) {
			out = append(out, fl.Name)
		}
	}
	return strings.Join(out, ", ")
}

// dated is whether a name is a date: a field, or the day a record was added.
func (c *Collection) dated(name string) bool {
	k, _ := c.Gives(name)
	_, is := c.Field(name)
	return k == form.Date || name == Added && !is
}

// choices are the few things a field says; none when it says anything.
func (c *Collection) choices(name string) []string {
	k, choices := c.Gives(name)
	if k == form.Agree {
		return []string{"Yes", "No"}
	}
	return choices
}

// linked is whether a field says which other record this one belongs to.
func (c *Collection) linked(name string) bool { fl, _ := c.Field(name); return fl.Kind == form.Record }

func (c *Collection) sorted(name string) bool { return len(c.choices(name)) > 0 }

// Check says in plain words why a question cannot be asked of a collection.
func (q Question) Check(c *Collection) error {
	if !slices.Contains(Shows, q.Show) {
		return fmt.Errorf("it shows %q; what it may show is %s", q.Show, strings.Join(Shows, ", "))
	}
	if q.Show != Count {
		if k, _ := c.Gives(q.Of); k != form.Number {
			has := c.named(form.Number)
			switch {
			case has == "":
				return fmt.Errorf("the %s needs a number, and %s has none; count counts its records", q.Show, c.Name)
			case q.Of == "":
				return fmt.Errorf("the %s needs of, the number it is the %s of: %s", q.Show, q.Show, has)
			}
			return fmt.Errorf("it shows the %s of %s, which is not a number of %s; its numbers are %s", q.Show, q.Of, c.Name, has)
		}
	}
	byDate := q.By != "" && c.dated(q.By)
	if q.By != "" && !byDate && !c.sorted(q.By) && !c.linked(q.By) {
		return fmt.Errorf("it goes by %s, which is neither a choice nor a date of %s; those are %s", q.By, c.Name,
			strings.TrimPrefix(c.named(form.Choice, form.Agree, form.Record, form.Date)+", "+Added, ", "))
	}
	if q.Every != "" && !slices.Contains(Steps, q.Every) {
		return fmt.Errorf("it goes by %q; a chart over time goes by %s", q.Every, strings.Join(Steps, ", "))
	}
	if q.Split != "" && (!c.sorted(q.Split) || q.Split == q.By || q.By == "") {
		return fmt.Errorf("it is split by %s; a chart is split by a choice of %s that it does not already go by: %s", q.Split, c.Name,
			c.named(form.Choice, form.Agree))
	}
	for f, says := range q.Where {
		if _, ok := c.Field(f); !ok {
			return fmt.Errorf("it is narrowed by %s, which is not a field of %s", f, c.Name)
		}
		choices := c.choices(f)
		for _, s := range says {
			if choices != nil && !slices.Contains(choices, c.meant(f, s)) {
				return fmt.Errorf("%s is never %q; it is %s", f, s, strings.Join(choices, ", "))
			}
		}
		if len(says) == 0 {
			return fmt.Errorf("it is narrowed by %s, and to nothing", f)
		}
	}
	if q.LastDays < 0 || q.LastDays > MaxLastDays {
		return fmt.Errorf("it goes back %d days; the most is %d", q.LastDays, MaxLastDays)
	}
	if q.LastDays > 0 && !c.dated(q.Day) {
		return fmt.Errorf("the last days are by %s, which is not a date of %s; its dates are %s", q.Day, c.Name,
			strings.TrimPrefix(c.named(form.Date)+", "+Added, ", "))
	}
	return nil
}

// Group is one bar, column or point of a chart, or one of its colours.
type Group struct {
	Name string `json:"name,omitempty"`
	// Day is the first day of one that is a time.
	Day time.Time `json:"day,omitzero"`
	// None are records that do not say, and Other the choices drawn together
	// because there are too many to tell apart.
	None  bool `json:"none,omitempty"`
	Other bool `json:"other,omitempty"`
}

// Cell is one number of an answer.
type Cell struct {
	// N is how many records it is from, and Given whether it comes to
	// anything: the average of none does not.
	N     int     `json:"n,omitempty"`
	Value float64 `json:"value,omitempty"`
	Given bool    `json:"given,omitempty"`
	// Held is a total that is not shown (totals.go).
	Held bool `json:"held,omitempty"`
}

// Answer is what a question comes to.
type Answer struct {
	Groups []Group `json:"groups,omitempty"`
	// Series are the choices it is split by; none when it is not.
	Series []Group `json:"series,omitempty"`
	// Cells are a number for each group and, in it, each series.
	Cells [][]Cell `json:"cells,omitempty"`
	All   Cell     `json:"all"`
	// Every is the step a chart over time went by, which is the one asked
	// for unless there were too many.
	Every string `json:"every,omitempty"`
	// Undated is how many records had no day to be drawn at.
	Undated int `json:"undated,omitempty"`
	// AsOf is when a total was worked out (totals.go).
	AsOf time.Time `json:"as_of,omitzero"`
}

// Answer is a question answered for somebody, from the records they may read,
// or, with mine, their own. The records come with what is worked out in them
// (Worked).
func (c *Collection) Answer(q Question, recs []Record, who Reader, mine bool, now time.Time) Answer {
	var in []Record
	for _, r := range recs {
		if mine && (who.ID == "" || r.Owner != who.ID) {
			continue
		}
		if c.Answers(q, c.Reads(r, who)) {
			in = append(in, r)
		}
	}
	return c.Made(q, in, now)
}

// Answers is whether somebody who reads these fields of a record may have it
// in an answer: every field the question looks at is among them.
func (c *Collection) Answers(q Question, reads []string) bool {
	return len(reads) > 0 && !slices.ContainsFunc(q.Needs(), func(f string) bool {
		_, is := c.Field(f)
		return !slices.Contains(reads, f) && (is || f != Added)
	})
}

// Made is a question answered from all of some records: nobody's, for a
// preview.
func (c *Collection) Made(q Question, recs []Record, now time.Time) Answer {
	w := working{c: c, q: q, now: now}
	w.cell = w.adds
	recs = w.matching(recs)
	return w.answer(recs, w.steps(recs)[0])
}

// working is a question being answered.
type working struct {
	c   *Collection
	q   Question
	now time.Time
	// cell is what some of the records come to.
	cell func([]Record) Cell
}

// says is what a record says in a field that says one of a few things.
func (w working) says(r Record, f string) string {
	if fl, _ := w.c.Field(f); fl.Kind == form.Agree {
		if r.Values[f] != "" {
			return "Yes"
		}
		return "No"
	}
	return r.Values[f]
}

// meant is a value as somebody writing a question means it: a box is "yes".
func (c *Collection) meant(f, says string) string {
	if fl, _ := c.Field(f); fl.Kind == form.Agree {
		switch strings.ToLower(says) {
		case "yes", "true", "on":
			return "Yes"
		case "no", "false", "":
			return "No"
		}
	}
	return says
}

// day is when a record is, by a date of it: no day when it does not say, or
// says one too far off to be meant.
func (w working) day(r Record, f string) time.Time {
	d := r.Created.UTC().Truncate(24 * time.Hour)
	if _, is := w.c.Field(f); is {
		var err error
		if d, err = time.Parse(time.DateOnly, r.Values[f]); err != nil {
			return time.Time{}
		}
	}
	if y := w.now.UTC().Year(); d.Year() < y-farOff || d.Year() > y+farOff {
		return time.Time{}
	}
	return d
}

// value is the number a record adds, and false when it has none: it is then
// in no figure, and not counted as nothing.
func (w working) value(r Record) (*big.Rat, bool) {
	if w.q.Show == Count {
		return one, true
	}
	v := formula.Read(r.Values[w.q.Of])
	return v.N, v.Kind == formula.Number
}

var one = big.NewRat(1, 1)

func (w working) today() time.Time { return w.now.UTC().Truncate(24 * time.Hour) }

// lately is whether a record is in the last days asked for.
func (w working) lately(r Record) bool {
	if w.q.LastDays <= 0 {
		return true
	}
	d := w.day(r, w.q.Day)
	return !d.IsZero() && !d.After(w.today()) && d.After(w.today().AddDate(0, 0, -w.q.LastDays))
}

// Fits is whether a record says one of these in a field.
func (c *Collection) Fits(r Record, f string, says []string) bool {
	return slices.ContainsFunc(says, func(s string) bool { return c.meant(f, s) == working{c: c}.says(r, f) })
}

func (w working) matching(recs []Record) []Record {
	var out []Record
	for _, r := range recs {
		_, has := w.value(r)
		fits := has && w.lately(r)
		for f, says := range w.q.Where {
			fits = fits && w.c.Fits(r, f, says)
		}
		if fits {
			out = append(out, r)
		}
	}
	return out
}

// -- over time -------------------------------------------------------------

func startOf(d time.Time, every string) time.Time {
	switch every {
	case "week":
		return d.AddDate(0, 0, -(int(d.Weekday())+6)%7)
	case "month":
		return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
	case "year":
		return time.Date(d.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return d
}

// nextOf is the start of the next one: a day that is surely in it, begun.
func nextOf(d time.Time, every string) time.Time {
	return startOf(d.AddDate(0, 0, map[string]int{"day": 1, "week": 7, "month": 31, "year": 366}[every]), every)
}

// span is the first and the last day a chart over time draws: the days asked
// for, or as far as the records go.
func (w working) span(recs []Record) (from, to time.Time) {
	if w.q.LastDays > 0 && w.q.Day == w.q.By {
		return w.today().AddDate(0, 0, 1-w.q.LastDays), w.today()
	}
	for _, r := range recs {
		d := w.day(r, w.q.By)
		if d.IsZero() {
			continue
		}
		if from.IsZero() || d.Before(from) {
			from = d
		}
		if d.After(to) {
			to = d
		}
	}
	return from, to
}

func stepsBetween(from, to time.Time, every string) []time.Time {
	var out []time.Time
	if from.IsZero() {
		return nil
	}
	for d := startOf(from, every); !d.After(to) && len(out) <= 3*farOff; d = nextOf(d, every) {
		out = append(out, d)
	}
	return out
}

// steps are what a chart over time may go by: what was asked for, or what
// suits how long it is, or the next one up while there would be too many,
// and then those longer. A chart that is not over time has one, without a
// name.
func (w working) steps(recs []Record) []string {
	if w.q.By == "" || !w.c.dated(w.q.By) {
		return []string{""}
	}
	from, to := w.span(recs)
	every := w.q.Every
	if every == "" {
		switch days := int(to.Sub(from).Hours()/24) + 1; {
		case days <= 31:
			every = "day"
		case days <= 26*7:
			every = "week"
		case days <= 5*366:
			every = "month"
		default:
			every = "year"
		}
	}
	i := slices.Index(Steps, every)
	for i < len(Steps)-1 && len(stepsBetween(from, to, Steps[i])) > maxSteps {
		i++
	}
	return Steps[i:]
}

// -- sharing out -----------------------------------------------------------

// adds is what some records come to, for somebody who may read them.
func (w working) adds(recs []Record) Cell {
	all, n := new(big.Rat), 0
	for _, r := range recs {
		v, has := w.value(r)
		switch {
		case !has:
			continue
		case n == 0:
			all.Set(v)
		case w.q.Show == Lowest || w.q.Show == Highest:
			if (v.Cmp(all) < 0) == (w.q.Show == Lowest) {
				all.Set(v)
			}
		default:
			all.Add(all, v)
		}
		n++
	}
	if w.q.Show == Average && n > 0 {
		all.Quo(all, big.NewRat(int64(n), 1))
	}
	// Exact until it is drawn, and then the nearest there is.
	x, _ := all.Float64()
	if math.IsInf(x, 0) {
		return Cell{N: n}
	}
	return Cell{N: n, Value: x, Given: n > 0 || w.q.Show == Count || w.q.Show == Sum}
}

// groups are the choices of a field in the order it offers them, then what
// it once offered and some records still say, then those that do not say.
func (w working) groups(f string, recs []Record) []Group {
	if w.c.linked(f) {
		return w.belongs(f, recs)
	}
	choices := w.c.choices(f)
	var out []Group
	for _, x := range choices {
		out = append(out, Group{Name: x})
	}
	var old []string
	none := false
	for _, r := range recs {
		switch s := w.says(r, f); {
		case s == "":
			none = true
		case !slices.Contains(choices, s) && !slices.Contains(old, s):
			old = append(old, s)
		}
	}
	slices.Sort(old)
	for _, x := range old {
		out = append(out, Group{Name: x})
	}
	if none {
		out = append(out, Group{None: true})
	}
	return out
}

// belongs are the records others belong to, by their ids: those that come to
// most first, and past so many the rest together.
func (w working) belongs(f string, recs []Record) []Group {
	in := map[string][]Record{}
	for _, r := range recs {
		in[r.Values[f]] = append(in[r.Values[f]], r)
	}
	_, none := in[""]
	delete(in, "")
	come := map[string]float64{}
	for id, some := range in {
		come[id] = w.cell(some).Value
	}
	ids := slices.SortedFunc(maps.Keys(in), func(a, b string) int { return cmp.Or(cmp.Compare(come[b], come[a]), cmp.Compare(a, b)) })
	var out []Group
	for i, id := range ids {
		if i == maxLinked {
			out = append(out, Group{Other: true})
			break
		}
		out = append(out, Group{Name: id})
	}
	if none {
		out = append(out, Group{None: true})
	}
	return out
}

// Linked names the records an answer goes by, as whoever looks may read them.
func (a Answer) Linked(c *Collection, by string, name func(in, id string) string) Answer {
	fl, _ := c.Field(by)
	if fl.Kind != form.Record {
		return a
	}
	a.Groups = slices.Clone(a.Groups)
	for i, g := range a.Groups {
		if g.Name != "" {
			a.Groups[i].Name = name(fl.In, g.Name)
		}
	}
	return a
}

// series are the groups a chart tells apart by colour. Which colour a choice
// has goes by its place among the choices, so it is the same whatever is
// drawn.
func (w working) series(f string, recs []Record) []Group {
	all := w.groups(f, recs)
	none := len(all) > 0 && all[len(all)-1].None
	if none {
		all = all[:len(all)-1]
	}
	if len(all) > maxSeries {
		all = append(slices.Clone(all[:maxSeries-1]), Group{Other: true})
	}
	if none {
		all = append(all, Group{None: true})
	}
	return all
}

func placeOf(groups []Group, says string) int {
	at := slices.IndexFunc(groups, func(g Group) bool {
		return says == "" && g.None || says != "" && !g.None && !g.Other && g.Name == says
	})
	if at < 0 {
		at = slices.IndexFunc(groups, func(g Group) bool { return g.Other })
	}
	return at
}

// answer works a question out from the records that match it.
func (w working) answer(recs []Record, every string) Answer {
	a := Answer{Every: every, All: w.cell(recs)}
	if w.q.By == "" {
		return a
	}
	if w.q.Split != "" {
		a.Series = w.series(w.q.Split, recs)
	}
	place := map[time.Time]int{}
	if every != "" {
		from, to := w.span(recs)
		for i, d := range stepsBetween(from, to, every) {
			a.Groups = append(a.Groups, Group{Day: d})
			place[d] = i
		}
	} else {
		a.Groups = w.groups(w.q.By, recs)
	}
	in := make([][][]Record, len(a.Groups))
	for i := range in {
		in[i] = make([][]Record, max(1, len(a.Series)))
	}
	for _, r := range recs {
		at, col := 0, 0
		if every == "" {
			at = placeOf(a.Groups, w.says(r, w.q.By))
		} else if i, ok := place[startOf(w.day(r, w.q.By), every)]; ok {
			at = i
		} else {
			a.Undated++
			continue
		}
		if a.Series != nil {
			col = placeOf(a.Series, w.says(r, w.q.Split))
		}
		in[at][col] = append(in[at][col], r)
	}
	for _, row := range in {
		var cells []Cell
		for _, some := range row {
			cells = append(cells, w.cell(some))
		}
		a.Cells = append(a.Cells, cells)
	}
	return a
}

// -- what a page asks ------------------------------------------------------

// Asked is what a section of a page asks (app_data): its row of figures, or
// its one chart. View is none of the views above when it shows the records
// themselves.
type Asked struct {
	View string
	// Mine is of whoever is asking alone, and Totals of everybody's
	// together, for people who may not read them.
	Mine, Totals bool
	Figures      []Figure
}

// Figure is one of them, and what it is called.
type Figure struct {
	Label string
	Question
}

// Asks reads what a section asks of the collection.
func (c *Collection) Asks(d map[string]any) Asked {
	a := Asked{View: said(d, "view"), Mine: said(d, "whose") == "mine", Totals: said(d, "whose") == "totals"}
	switch a.View {
	case Figures:
		list, _ := d["figures"].([]any)
		for _, x := range list {
			if one, ok := x.(map[string]any); ok && len(a.Figures) < maxFigures {
				a.Figures = append(a.Figures, c.asks(d, one))
			}
		}
		if len(a.Figures) == 0 {
			a.Figures = []Figure{c.asks(nil, d)}
		}
	case Bars, Columns, Line:
		// One figure said as a list of figures is said is that one.
		f := c.asks(nil, d)
		if list, _ := d["figures"].([]any); len(list) == 1 && said(d, "show") == "" && said(d, "of") == "" {
			if x, ok := list[0].(map[string]any); ok {
				f = c.asks(d, x)
			}
		}
		f.By, f.Split, f.Every = said(d, "group"), said(d, "split"), said(d, "every")
		if f.By == "" && a.View != Bars {
			f.By = Added
		}
		for _, fl := range c.Fields {
			if f.By == "" && c.sorted(fl.Name) {
				f.By = fl.Name
			}
		}
		if f.LastDays > 0 && said(d, "date") == "" && c.dated(f.By) {
			f.Day = f.By
		}
		a.Figures = []Figure{f}
	}
	return a
}

// asks is one figure, narrowed as the section it is in is and by its own.
func (c *Collection) asks(section, d map[string]any) Figure {
	q := Question{Show: said(d, "show"), Of: said(d, "of"), Day: said(d, "date")}
	if q.Show == "" && q.Of == "" {
		q.Show = Count
	} else if q.Show == "" {
		q.Show = Sum
	}
	if q.Show == Count {
		q.Of = ""
	}
	for _, from := range []map[string]any{section, d} {
		if n, ok := from["last_days"].(float64); ok {
			q.LastDays = int(n)
		}
		for f, says := range WhereOf(from) {
			if q.Where == nil {
				q.Where = map[string][]string{}
			}
			q.Where[f] = says
		}
	}
	if q.Day == "" {
		q.Day = said(section, "date")
	}
	if q.LastDays == 0 {
		q.Day = ""
	} else if q.Day == "" {
		q.Day = Added
	}
	return Figure{Label: said(d, "label"), Question: q}
}

func said(d map[string]any, key string) string {
	s, _ := d[key].(string)
	return strings.TrimSpace(s)
}

// WhereOf is what a section, or a figure of one, is narrowed to: a field's
// one answer, or any of several.
func WhereOf(d map[string]any) map[string][]string {
	where, _ := d["where"].(map[string]any)
	out := map[string][]string{}
	for f, v := range where {
		out[f] = []string{}
		if s, ok := v.(string); ok {
			out[f] = []string{s}
		}
		list, _ := v.([]any)
		for _, x := range list {
			if s, ok := x.(string); ok {
				out[f] = append(out[f], s)
			}
		}
	}
	return out
}

// CheckAsks says in plain words why what a section asks cannot be shown.
func (c *Collection) CheckAsks(d map[string]any) error {
	a := c.Asks(d)
	if a.Totals && len(a.Figures) == 0 {
		return fmt.Errorf(`whose is "totals", which only figures and charts show: say view "%s", "%s", "%s" or "%s"`, Figures, Bars, Columns, Line)
	}
	list, _ := d["figures"].([]any)
	if a.View == Figures && len(list) > maxFigures {
		return fmt.Errorf("it shows %d figures; the most in one part of a page is %d", len(list), maxFigures)
	}
	for _, f := range a.Figures {
		err := f.Check(c)
		if err == nil && a.Totals {
			err = c.CheckTotal(f.Question, true)
		}
		if err != nil && f.Label != "" {
			return fmt.Errorf("the figure “%s”: %w", f.Label, err)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
