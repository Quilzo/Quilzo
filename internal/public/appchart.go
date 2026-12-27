// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// Figures and charts of what an app's people keep: a row of numbers, bars by
// a choice, and columns or a line over time (memberdata/figure.go says what
// each is worked out from, and for whom).
//
// They are drawn here, as SVG in the page with the site's own stylesheet, so
// there is no script to load, nothing asks an address for the data, and a page
// holds no number that whoever asked for it may not see. Places are given in
// parts of a hundred and words in the page's own size, so a chart is as wide
// as there is room for and is read on a phone as anywhere else. Every chart
// has the same numbers in a table under it, for somebody who
// cannot see it or would rather read them. A colour stands for a choice by
// its place among the choices, so it is the same on every chart, and the
// words beside it say which it is.

// figView is what the template draws: figures, or one chart.
type figView struct {
	ID    string
	Tiles []figTile
	// Lead is what all of the chart comes to, and Says what it is of.
	Lead, Says string
	// Bars are drawn across, and Cols up, over time; Lines are drawn over
	// the Cols, which are then only where a pointer reads them.
	Bars  []figRow
	Cols  []figRow
	Lines []figLine
	Key   []figKey
	Ticks []figTick
	Heads []string
	Rows  [][]string
	Notes []string
	// Room is how many letters the longest of the numbers takes, and Alt the
	// chart in a sentence.
	Room int
	Alt  string
	// Empty is said when there is nothing to draw.
	Empty string
}

type figTile struct{ Label, Say, Note string }

// Room is how many characters its number is.
func (t figTile) Room() int { return max(1, utf8.RuneCountInString(t.Say)) }

type figKey struct{ Class, Name string }

// figTick is a word beside the chart, at so many parts of a hundred across or
// down it.
type figTick struct {
	At   float64
	Say  string
	Wide bool // left out where there is little room
}

// figRow is one group: its bars, or its column, and what it says.
type figRow struct {
	Name string
	Bars []figBar
	// X and W are where a column is, and Label is under it, when there is
	// room. Left is on which side of it its words go.
	X, W  float64
	Label *figTick
	Left  bool
	Tip   []figTip
}

// figBar is one bar, of one part or of several one after another.
type figBar struct {
	Parts []figPart
	End   float64
	Say   string
}

// figPart is from one side to so far, in parts of a hundred; Down is less than
// nought.
type figPart struct {
	Class      string
	From, Size float64
	Down       bool
}

// Top is where a part of a column begins, from the top.
func (p figPart) Top() float64 { return hundredths(100 - p.From - p.Size) }

type figTip struct{ Class, Name, Say string }

type figLine struct {
	Class, Path, Dots, Area string
}

// figDrawing is a chart as it is drawn.
type figDrawing struct {
	c      *memberdata.Collection
	f      memberdata.Figure
	a      memberdata.Answer
	line   bool
	totals bool
	lang   string
	lo, hi float64
}

// drawFigures draws what a section asks for whoever is asking. recs come
// with what is worked out in them.
func (st *Site) drawFigures(v *appView, c *memberdata.Collection, l appLook, recs []memberdata.Record, m member.Member) {
	now, links := st.formsNow(), st.linking(m)
	named := func(in, id string) string { s, _ := links.says(in, id); return s }
	see := false
	v.figures(c, l, st.siteLang(), func(f memberdata.Figure) (memberdata.Answer, error) {
		if err := f.Check(c); err != nil {
			return memberdata.Answer{}, err
		}
		if l.asks.Totals {
			if err := c.CheckTotal(f.Question, m.ID != ""); err != nil {
				return memberdata.Answer{}, err
			}
			see = true
			return st.MemberData.Store.Total(c, f.Question)
		}
		see = see || m.ID != "" || !l.asks.Mine && c.Answers(f.Question, c.Shared(false))
		return c.Answer(f.Question, recs, readerOf(m), l.asks.Mine, now).Linked(c, f.By, named), nil
	})
	if m.ID == "" && !see {
		v.SignIn, v.SignInSays = accountAt(v.At, l.key), "Sign in to see this"
	}
}

func (v *appView) figures(c *memberdata.Collection, l appLook, lang string, answer func(memberdata.Figure) (memberdata.Answer, error)) {
	v.Fig = &figView{ID: l.key}
	for _, f := range l.asks.Figures {
		a, err := answer(f)
		d := figDrawing{c: c, f: f, a: a, line: l.asks.View == memberdata.Line, totals: l.asks.Totals, lang: lang}
		switch {
		case l.asks.View == memberdata.Figures && err != nil:
			v.Fig.Tiles = append(v.Fig.Tiles, figTile{Label: d.label(), Say: "—"})
		case l.asks.View == memberdata.Figures:
			t := figTile{Label: d.label(), Say: d.say(a.All)}
			if n := f.LastDays; n > 0 {
				t.Note = lastDays(n)
			}
			v.Fig.Tiles = append(v.Fig.Tiles, t)
		case err != nil:
			v.Fig.Empty = "This could not be worked out just now."
		default:
			d.draw(v.Fig, l.empty)
		}
		if l.asks.Totals && err == nil && len(v.Fig.Notes) == 0 {
			v.Fig.Notes = append(v.Fig.Notes, fmt.Sprintf("Everybody’s together, on %s. The numbers are near what they are and not exact, "+
				"and there is none for fewer than %d people.", a.AsOf.Format("2 January 2006"), c.Least()))
		}
	}
}

func lastDays(n int) string {
	if n == 1 {
		return "today"
	}
	return "last " + strconv.Itoa(n) + " days"
}

// -- words -------------------------------------------------------------------

func figLabel(c *memberdata.Collection, name string) string {
	fl, is := c.Field(name)
	if !is {
		return ""
	}
	if fl.Label != "" {
		return strings.TrimRight(fl.Label, " ?:.")
	}
	return fl.Name
}

// label is what a figure is called: what the page says, or what it is.
func (d figDrawing) label() string {
	if d.f.Label != "" {
		return d.f.Label
	}
	of := figLabel(d.c, d.f.Of)
	switch d.f.Show {
	case memberdata.Sum:
		return "Total: " + of
	case memberdata.Average:
		return "Average: " + of
	case memberdata.Lowest:
		return "Lowest: " + of
	case memberdata.Highest:
		return "Highest: " + of
	}
	// "57 Hours" is a length of time where what is kept is called Hours.
	return "How many: " + d.c.Title
}

// says is what a chart is of, for the line above it.
func (d figDrawing) says() string {
	out := d.label()
	if d.a.Every != "" {
		out += ", by " + d.a.Every
	} else {
		out += ", by " + figLabel(d.c, d.f.By)
	}
	if d.f.Split != "" {
		out += " and " + figLabel(d.c, d.f.Split)
	}
	if d.f.LastDays > 0 {
		out += ", " + lastDays(d.f.LastDays)
	}
	return out
}

// say is a number as somebody reads it.
func (d figDrawing) say(x memberdata.Cell) string {
	switch {
	case x.Held:
		return "Too few to show"
	case !x.Given:
		return "—"
	}
	return d.number(x.Value)
}

func (d figDrawing) number(x float64) string {
	if d.f.Show == memberdata.Count {
		return memberdata.Say(x, 0, "", d.lang)
	}
	fl, _ := d.c.Field(d.f.Of)
	if one := d.f.Show == memberdata.Lowest || d.f.Show == memberdata.Highest; one && fl.Kind == form.Number && fl.Unit == "" && fl.Decimals == nil {
		// One that somebody typed, as the lists show it: it may be a year.
		return strconv.FormatFloat(x, 'g', 15, 64)
	}
	decimals := memberdata.Few
	if fl.Decimals != nil && !d.totals {
		decimals = *fl.Decimals
	}
	return memberdata.Say(x, decimals, fl.Unit, d.lang)
}

func groupName(g memberdata.Group, every string) string {
	switch {
	case g.None:
		return "Not set"
	case g.Other:
		return "Others"
	case every == "":
		return g.Name
	case every == "week":
		return "Week of " + g.Day.Format("2 January 2006")
	}
	return g.Day.Format(map[string]string{"day": "2 January 2006", "month": "January 2006", "year": "2006"}[every])
}

// colour is the class of a choice's colour.
func colour(series []memberdata.Group, i int) string {
	switch {
	case series == nil:
		return "c0"
	case series[i].None:
		return "cn"
	case series[i].Other:
		return "co"
	}
	return "c" + strconv.Itoa(i+1)
}

// -- drawing -----------------------------------------------------------------

func (d figDrawing) draw(v *figView, empty string) {
	a := d.a
	if !d.shows() {
		v.Empty = empty
		switch {
		case a.All.Held:
			v.Empty = "There are too few people to show this yet."
		case empty == "":
			v.Empty = "Nothing here yet."
		}
		return
	}
	v.Says = d.says()
	if d.f.Show == memberdata.Count || d.f.Show == memberdata.Sum || d.f.Show == memberdata.Average {
		v.Lead = d.say(a.All)
	}
	if a.Undated > 0 {
		v.Notes = append(v.Notes, fmt.Sprintf("%d with no date is not in the chart.", a.Undated))
		if a.Undated > 1 {
			v.Notes[0] = fmt.Sprintf("%d with no date are not in the chart.", a.Undated)
		}
	}
	series := max(1, len(a.Series))
	for j := range a.Series {
		v.Key = append(v.Key, figKey{colour(a.Series, j), groupName(a.Series[j], "")})
	}
	// One after another when they add up, and side by side when not: an
	// average of averages is no height.
	stack := a.Series != nil && (d.f.Show == memberdata.Count || d.f.Show == memberdata.Sum) && d.least() >= 0
	d.line = a.Every != "" && (d.line || a.Series != nil && !stack)
	d.lo, d.hi = d.reach(stack && !d.line)
	var ticks []float64
	if a.Every != "" {
		ticks = d.ticks()
		d.lo, d.hi = ticks[0], ticks[len(ticks)-1]
		for _, t := range ticks {
			v.Ticks = append(v.Ticks, figTick{At: hundredths(100 - d.at(t)), Say: d.number(t)})
			v.Room = max(v.Room, utf8.RuneCountInString(d.number(t)))
		}
	}
	names, last := make([]string, len(a.Groups)), len(a.Groups)-1
	for i, g := range a.Groups {
		names[i] = groupName(g, a.Every)
		wide := min(70/float64(last+1), 5)
		row := figRow{Name: names[i], Left: 2*i > last, Label: d.under(i), W: hundredths(wide)}
		row.X = hundredths(middle(i, last+1) - wide/2)
		if stack && !d.line {
			row.Bars = []figBar{d.stacked(a.Cells[i])}
		} else {
			for j, x := range a.Cells[i] {
				row.Bars = append(row.Bars, d.bar(x, colour(a.Series, j)))
			}
		}
		cells := []string{names[i]}
		for j, x := range a.Cells[i] {
			t := figTip{Say: d.say(x)}
			if a.Series != nil {
				t.Class, t.Name = v.Key[j].Class, v.Key[j].Name
			}
			row.Tip = append(row.Tip, t)
			cells = append(cells, t.Say)
			if a.Every == "" {
				v.Room = max(v.Room, utf8.RuneCountInString(t.Say))
			}
		}
		v.Rows = append(v.Rows, cells)
		if a.Every != "" {
			v.Cols = append(v.Cols, row)
		} else {
			v.Bars = append(v.Bars, row)
		}
	}
	if d.line {
		for j := range series {
			v.Lines = append(v.Lines, d.lineOf(j))
		}
		for i := range v.Cols {
			v.Cols[i].Bars = nil
		}
	}
	v.Heads = []string{map[bool]string{true: "When", false: figLabel(d.c, d.f.By)}[a.Every != ""]}
	for _, k := range v.Key {
		v.Heads = append(v.Heads, k.Name)
	}
	if a.Series == nil {
		v.Heads = append(v.Heads, d.label())
	}
	v.Alt = d.sentence(names, v.Says)
}

func (d figDrawing) shows() bool {
	for _, row := range d.a.Cells {
		if slices.ContainsFunc(row, func(x memberdata.Cell) bool { return x.Given && (x.N > 0 || d.totals) }) {
			return true
		}
	}
	return false
}

func (d figDrawing) least() float64 {
	least := 0.0
	for _, row := range d.a.Cells {
		for _, x := range row {
			least = min(least, x.Value)
		}
	}
	return least
}

// reach is the lowest and the highest that are drawn. Bars begin at nought,
// and a line of averages may begin where they are.
func (d figDrawing) reach(stacked bool) (lo, hi float64) {
	first := true
	for _, row := range d.a.Cells {
		sum := 0.0
		for _, x := range row {
			if !x.Given {
				continue
			}
			sum += x.Value
			y := x.Value
			if stacked {
				y = sum
			}
			if first {
				lo, hi, first = y, y, false
			}
			lo, hi = min(lo, y), max(hi, y)
		}
	}
	adds := d.f.Show == memberdata.Count || d.f.Show == memberdata.Sum
	if !d.line || adds || lo > 0 && lo < hi/2 || lo == hi {
		lo, hi = min(0, lo), max(0, hi)
	}
	if lo == hi {
		hi = 1
	}
	return lo, hi
}

// ticks are a few round numbers that hold what is drawn.
func (d figDrawing) ticks() []float64 {
	raw := (d.hi - d.lo) / 4
	pow := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * pow
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*pow >= raw*0.999 {
			step = m * pow
			break
		}
	}
	if d.f.Show == memberdata.Count {
		step = math.Max(1, math.Ceil(step))
	}
	var out []float64
	for i := math.Floor(d.lo/step + 1e-9); len(out) < 12; i++ {
		out = append(out, i*step)
		if i*step >= d.hi-step*1e-9 && len(out) > 1 {
			break
		}
	}
	return out
}

func (d figDrawing) at(x float64) float64 { return (x - d.lo) / (d.hi - d.lo) * 100 }

func hundredths(x float64) float64 { return math.Round(x*100) / 100 }

// middle is how far across the middle of one of n columns is.
func middle(i, n int) float64 { return (float64(i) + 0.5) * 100 / float64(n) }

func (d figDrawing) part(from, to float64, class string) figPart {
	a, b := d.at(min(from, to)), d.at(max(from, to))
	return figPart{Class: class, From: hundredths(a), Size: hundredths(b - a), Down: to < from}
}

func (d figDrawing) bar(x memberdata.Cell, class string) figBar {
	b := figBar{Say: d.say(x), End: hundredths(d.at(0))}
	if x.Given {
		b.Parts = []figPart{d.part(0, x.Value, class)}
		b.End = hundredths(d.at(max(0, x.Value)))
	}
	return b
}

func (d figDrawing) stacked(row []memberdata.Cell) figBar {
	b, sum, held := figBar{}, 0.0, false
	for j, x := range row {
		held = held || x.Held
		if x.Given && x.Value > 0 {
			b.Parts = append(b.Parts, d.part(sum, sum+x.Value, colour(d.a.Series, j)))
			sum += x.Value
		}
	}
	b.End = hundredths(d.at(sum))
	if !held {
		b.Say = d.number(sum)
	}
	return b
}

// under is the label under a column: a few of them, evenly spaced.
func (d figDrawing) under(i int) *figTick {
	n := len(d.a.Groups)
	wide := (n + 7) / 8
	narrow := wide * ((n + 4*wide - 1) / (4 * wide))
	if d.a.Every == "" || i%wide != 0 {
		return nil
	}
	day, say := d.a.Groups[i].Day, ""
	years := d.a.Groups[0].Day.Year() != d.a.Groups[n-1].Day.Year()
	turned := i == 0 || d.a.Groups[i-wide].Day.Year() != day.Year()
	switch d.a.Every {
	case "year":
		say = day.Format("2006")
	case "month":
		say = day.Format("Jan")
	default:
		say = day.Format("2 Jan")
	}
	if d.a.Every != "year" && years && turned {
		say += " " + day.Format("2006")
	}
	return &figTick{At: hundredths(middle(i, n)), Say: say, Wide: i%narrow != 0}
}

// lineOf is one series as a line, broken where there is no number, in a
// square of a thousand each way.
func (d figDrawing) lineOf(j int) figLine {
	l := figLine{Class: colour(d.a.Series, j)}
	var path, dots, area strings.Builder
	n := len(d.a.Groups)
	from, on := 0, false
	x := func(i int) string { return strconv.Itoa(int(10 * middle(i, n))) }
	base := strconv.Itoa(int(math.Round(1000 - 10*d.at(max(0, d.lo)))))
	close := func(i int) {
		if on {
			fmt.Fprintf(&area, "L%s %sL%s %sZ", x(i-1), base, x(from), base)
		}
		on = false
	}
	for i := range n {
		cell := d.a.Cells[i][j]
		if !cell.Given {
			close(i)
			continue
		}
		at := x(i) + " " + strconv.Itoa(int(math.Round(1000-10*d.at(cell.Value))))
		if on {
			path.WriteString("L" + at)
			area.WriteString("L" + at)
		} else {
			from, on = i, true
			path.WriteString("M" + at)
			area.WriteString("M" + at)
		}
		if n <= 31 || i == n-1 {
			dots.WriteString("M" + at + "h0")
		}
	}
	close(n)
	l.Path, l.Dots = path.String(), dots.String()
	if d.a.Series == nil {
		l.Area = area.String()
	}
	return l
}

// sentence is a chart for somebody who cannot see it: what it is of, and
// each of its numbers or, when there are many, where it is highest. All of
// them are in the table.
func (d figDrawing) sentence(names []string, says string) string {
	var out []string
	best := -1
	for i, row := range d.a.Cells {
		if len(row) == 1 && row[0].Given && (best < 0 || row[0].Value > d.a.Cells[best][0].Value) {
			best = i
		}
		if len(row) == 1 {
			out = append(out, names[i]+" "+d.say(row[0]))
		}
	}
	switch {
	case best < 0:
		return says + ". The numbers are in the table below."
	case len(out) <= 8:
		return says + ". " + strings.Join(out, ", ") + "."
	}
	return says + ", from " + names[0] + " to " + names[len(names)-1] + ". The highest is " + out[best] + ". The numbers are in the table below."
}

// -- made up, for a preview ----------------------------------------------------

// sampleDay is when a preview is drawn, so it is the same each time.
var sampleDay = time.Date(2026, 5, 20, 9, 0, 0, 0, time.UTC)

// sampleFigures draws a section's figures from rows nobody keeps.
func (v *appView) sampleFigures(c *memberdata.Collection, l appLook) {
	var recs []memberdata.Record
	for i := range 24 {
		rec := memberdata.Record{ID: strconv.Itoa(i), Values: map[string]string{}, Created: sampleDay.AddDate(0, 0, -i)}
		for _, fl := range c.Fields {
			switch rec.Values[fl.Name] = sampleOf(fl, (i*i+i/3)%7); fl.Kind {
			case form.Number:
				rec.Values[fl.Name] = strconv.Itoa(20 + (i*37)%50)
			case form.Date:
				rec.Values[fl.Name] = sampleDay.AddDate(0, 0, -(i*5)%28).Format(time.DateOnly)
			}
		}
		recs = append(recs, rec)
	}
	recs = c.WorkedAll(recs, sampleDay)
	v.figures(c, l, "en", func(f memberdata.Figure) (memberdata.Answer, error) {
		a := c.Made(f.Question, recs, sampleDay)
		a.AsOf = sampleDay
		return a.Linked(c, f.By, func(_, id string) string { return "Example " + id }), nil
	})
}
