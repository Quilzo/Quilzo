// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
// allows by name or nobody has: see totals.go.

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

const (
	// maxSteps is how many days, weeks or months a chart draws; one over it
	// goes by the next step up.
	maxSteps = 100
	// maxSeries is how many choices are told apart in one chart, by colours
	// everybody can tell apart. The rest are drawn together.
	maxSeries = 8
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

// sorted is whether a field says one of a few things, and which.
func (c *Collection) sorted(name string) ([]string, bool) {
	switch k, choices := c.Gives(name); k {
	case form.Choice:
		return choices, true
	case form.Agree:
		return []string{"Yes", "No"}, true
	}
	return nil, false
}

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
	if q.By != "" && !byDate {
		if _, ok := c.sorted(q.By); !ok {
			return fmt.Errorf("it goes by %s, which is neither a choice nor a date of %s; those are %s", q.By, c.Name,
				strings.TrimPrefix(c.named(form.Choice, form.Agree, form.Date)+", "+Added, ", "))
		}
	}
	if q.Every != "" && !slices.Contains(Steps, q.Every) {
		return fmt.Errorf("it goes by %q; a chart over time goes by %s", q.Every, strings.Join(Steps, ", "))
	}
	if q.Split != "" {
		if _, ok := c.sorted(q.Split); !ok || q.Split == q.By || q.By == "" {
			return fmt.Errorf("it is split by %s; a chart is split by a choice of %s that it does not already go by: %s", q.Split, c.Name,
				c.named(form.Choice, form.Agree))
		}
	}
	for f, says := range q.Where {
		if _, ok := c.Field(f); !ok {
			return fmt.Errorf("it is narrowed by %s, which is not a field of %s", f, c.Name)
		}
		choices, ok := c.sorted(f)
		for _, s := range says {
			if ok && !slices.Contains(choices, c.meant(f, s)) {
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
	// Held is a total that is not shown, because it is of too few people.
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

	// The rest are totals' (totals.go): whether some are held back, whether
	// it is drawn without its split for that, and as of when.
	Held    bool      `json:"held,omitempty"`
	NoSplit bool      `json:"no_split,omitempty"`
	AsOf    time.Time `json:"as_of,omitzero"`
}

// Empty is an answer there is nothing to draw of.
func (a Answer) Empty() bool { return a.All.N == 0 && !a.Held }

// Answer is a question answered for somebody, from the records they may read,
// or, with mine, their own. The records come with what is worked out in them
// (Worked).
func (c *Collection) Answer(q Question, recs []Record, member string, mine bool, now time.Time) Answer {
	needs := slices.DeleteFunc(q.Needs(), func(f string) bool {
		_, is := c.Field(f)
		return f == Added && !is
	})
	var in []Record
	for _, r := range recs {
		if mine && (member == "" || r.Owner != member) {
			continue
		}
		reads := c.Reads(r, member)
		if len(reads) == 0 || slices.ContainsFunc(needs, func(f string) bool { return !slices.Contains(reads, f) }) {
			continue
		}
		in = append(in, r)
	}
	w := working{c: c, q: q, now: now}
	return w.answer(w.matching(in), w.step(in))
}

// Made is a question answered from records nobody keeps, for a preview.
func (c *Collection) Made(q Question, recs []Record, now time.Time) Answer {
	w := working{c: c, q: q, now: now}
	return w.answer(w.matching(recs), w.step(recs))
}

// working is a question being answered.
type working struct {
	c   *Collection
	q   Question
	now time.Time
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
func (w working) value(r Record) (float64, bool) {
	if w.q.Show == Count {
		return 1, true
	}
	v := number(r.Values[w.q.Of])
	return v.N, v.Kind == formula.Number
}

func (w working) today() time.Time { return w.now.UTC().Truncate(24 * time.Hour) }

// lately is whether a record is in the last days asked for.
func (w working) lately(r Record) bool {
	if w.q.LastDays <= 0 {
		return true
	}
	d := w.day(r, w.q.Day)
	return !d.IsZero() && !d.After(w.today()) && d.After(w.today().AddDate(0, 0, -w.q.LastDays))
}

func (w working) fits(r Record, f string) bool {
	return slices.ContainsFunc(w.q.Where[f], func(s string) bool { return w.c.meant(f, s) == w.says(r, f) })
}

func (w working) matching(recs []Record) []Record {
	var out []Record
	for _, r := range recs {
		_, has := w.value(r)
		fits := has && w.lately(r)
		for f := range w.q.Where {
			fits = fits && w.fits(r, f)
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

func nextOf(d time.Time, every string) time.Time {
	switch every {
	case "week":
		return d.AddDate(0, 0, 7)
	case "month":
		return d.AddDate(0, 1, 0)
	case "year":
		return d.AddDate(1, 0, 0)
	}
	return d.AddDate(0, 0, 1)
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

// step is what a chart over time goes by: what was asked for, or what suits
// how long it is, and the next one up when there would be too many.
func (w working) step(recs []Record) string {
	if w.q.By == "" || !w.c.dated(w.q.By) {
		return ""
	}
	from, to := w.span(w.matching(recs))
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
	for i := slices.Index(Steps, every); i < len(Steps)-1; i++ {
		if len(stepsBetween(from, to, Steps[i])) <= maxSteps {
			return Steps[i]
		}
	}
	return Steps[len(Steps)-1]
}

// -- sharing out -----------------------------------------------------------

// tally is what some records come to.
type tally struct {
	n              int
	sum, low, high float64
}

func (t *tally) add(x float64) {
	if t.n == 0 {
		t.low, t.high = x, x
	}
	t.n, t.sum, t.low, t.high = t.n+1, t.sum+x, min(t.low, x), max(t.high, x)
}

func (t tally) cell(show string) Cell {
	x := Cell{N: t.n, Given: t.n > 0}
	switch show {
	case Count:
		x.Value, x.Given = float64(t.n), true
	case Sum:
		x.Value, x.Given = t.sum, true
	case Average:
		if t.n > 0 {
			x.Value = t.sum / float64(t.n)
		}
	case Lowest:
		x.Value = t.low
	case Highest:
		x.Value = t.high
	}
	if math.IsInf(x.Value, 0) || math.IsNaN(x.Value) {
		x.Value, x.Given = 0, false
	}
	return x
}

// groups are the choices of a field in the order it offers them, then what
// it once offered and some records still say, then those that do not say.
func (w working) groups(f string, recs []Record) []Group {
	choices, _ := w.c.sorted(f)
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
	a := Answer{Every: every}
	var all tally
	for _, r := range recs {
		x, _ := w.value(r)
		all.add(x)
	}
	a.All = all.cell(w.q.Show)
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
	sums := make([][]tally, len(a.Groups))
	for i := range sums {
		sums[i] = make([]tally, max(1, len(a.Series)))
	}
	for _, r := range recs {
		at, in := 0, 0
		if every != "" {
			var ok bool
			if at, ok = place[startOf(w.day(r, w.q.By), every)]; !ok {
				a.Undated++
				continue
			}
		} else {
			at = placeOf(a.Groups, w.says(r, w.q.By))
		}
		if a.Series != nil {
			in = placeOf(a.Series, w.says(r, w.q.Split))
		}
		x, _ := w.value(r)
		sums[at][in].add(x)
	}
	for _, row := range sums {
		var cells []Cell
		for _, t := range row {
			cells = append(cells, t.cell(w.q.Show))
		}
		a.Cells = append(a.Cells, cells)
	}
	return a
}

// byPeople orders the parts of a total from the fewest people up, the same
// way every time.
func byPeople(parts map[string]*part) []string {
	var keys []string
	for k := range parts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(parts[a].of), len(parts[b].of)), cmp.Compare(a, b))
	})
	return keys
}

// ErrNoTotals is a total no rule allows.
var ErrNoTotals = errors.New("no rule lets anybody see these as totals")
