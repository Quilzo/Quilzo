// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// When it is open and when it is closed, in a sentence.
//
// A weekday means every week and a date means that day. "We are closed on
// Monday" can be both, so what it is taken for is shown, with the other one
// beside it.

const (
	day1  = `(?:(?:mon|tues|wednes|thurs|fri|satur|sun)days?|mon|tues?|weds?|thurs?|thu|fri|sat|sun)`
	days1 = `(?P<days>(?:every ?day|daily|weekdays|weekends?|the weekend|all week|` + day1 + `(?:(?: ?- ?| to | till | until | through | and | , )(?:on )?` + day1 + `)*))`
	// each is what stands before a weekday and says that it is every one.
	each   = `(?:(?P<each>on every|every|each|on all|all|always on|always) |on the |the |on |on a |from |for )?`
	month1 = `(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	feast  = `(?:christmas eve|christmas day|boxing day|new year'?s eve|new year'?s day|new years eve|new years day|good friday|easter sunday|easter monday|halloween)`
	nth    = `\d{1,2}(?:st|nd|rd|th)?`
	date1  = `(?:(?:` + day1 + `(?: ,)? )?(?:the )?` + nth + `(?: of)? ` + month1 + `(?: \d{4})?|(?:` + day1 + `(?: ,)? )?` + month1 + ` (?:the )?` + nth + `(?: \d{4})?|\d{4}-\d\d-\d\d|\d{1,2}[./]\d{1,2}(?:[./](?:\d{4})?)?|` + feast + `|today|tomorrow|this ` + day1 + `|next ` + day1 + `)`
	till   = `(?: ?- ?| to | until | till | through | and | up to )`
	dates1 = `(?:on |for |from |between |over )?(?:(?P<one>` + date1 + `)(?:` + till + `(?P<last>` + date1 + `))?|(?:the )?(?P<n1>` + nth + `)` + till + `(?:the )?(?P<n2>` + nth + `)(?: of)? (?P<month>` + month1 + `)(?: (?P<year>\d{4}))?|(?P<month2>` + month1 + `) (?P<m1>` + nth + `)` + till + `(?P<m2>` + nth + `))`
	time1  = `(?:\d{1,2}(?:[:.h]\d{2})?(?: ?(?:am|pm|a\.m\.|p\.m\.|o'?clock|h))?|noon|midday|midnight|` + numbers + `)`
	span1  = time1 + `(?: ?- ?| to | till | until )` + time1
	hours1 = `(?P<hours>` + span1 + `(?:(?: and | , | and from )` + span1 + `)?)`
	who    = `(?:(?:we|i|it|the (?:shop|bakery|cafe|store|restaurant|business|kitchen|office|studio|salon|bar|place))(?: (?:are|am|is|will be|shall be|will|have|has|stay|stays|remain|'re))?(?: (?:now|always|usually))? |we're |we'll be |we'll |it's |i'm )?`
	shut   = `(?:closed|close|closes|shut|not open)`
	opened = `(?:open|opens|opening)`
)

var (
	reShutWeek = []*lazyre.Regexp{
		lazyre.New(`^` + who + `(?:now )?` + shut + ` ` + each + days1 + `(?: now)?(?: (?P<week>every week))?$`),
		lazyre.New(`^(?:we |i )?(?:do not|don't|no longer|will not|won't|are not|aren't|are no longer)(?: be)? open(?: any ?more)? ` + each + days1 + `(?: any ?more)?(?: now)?$`),
		lazyre.New(`^(?:on )?(?:(?P<each>every|each|all) )?` + days1 + `(?: :)? (?:we are |it is |is |are |we're )?(?:now )?` + shut + `(?: now)?$`),
		lazyre.New(`^(?:change|set|make|put) ` + each + days1 + ` (?:to |as |on )?` + shut + `$`),
	}
	reShutDates = []*lazyre.Regexp{
		lazyre.New(`^` + who + `(?:now )?(?:` + shut + `|on holidays?|away|on vacation|on leave)(?: for holidays?)? ` + dates1 + `$`),
		lazyre.New(`^(?:we|i) (?:(?:have|take|make|go on|are on|will have|will take|will be on) )(?:(?:a|our|my|the) )?(?:holidays?|vacation|leave) ` + dates1 + `$`),
		lazyre.New(`^(?:our |my |the )?(?:holidays?|vacation)(?: (?:is|are|will be))?(?: :)? ` + dates1 + `$`),
		lazyre.New(`^(?:we |i )?(?:do not|don't|will not|won't|are not)(?: be)? open ` + dates1 + `$`),
		lazyre.New(`^(?:we|i) (?:are having|have|are taking|take) (?:a day|some days|days|a week) off ` + dates1 + `$`),
		lazyre.New(`^` + dates1 + `(?: :)? (?:we are |it is |is |are |we're )?` + shut + `$`),
	}
	reOpenWeek = []*lazyre.Regexp{
		lazyre.New(`^` + who + `(?:now )?` + opened + ` ` + each + days1 + `(?: ,)? (?:from |between |at )?` + hours1 + `(?: now)?$`),
		lazyre.New(`^` + who + `(?:now )?` + opened + ` (?:from |between )?` + hours1 + `(?: ,)? ` + each + days1 + `(?: now)?$`),
		lazyre.New(`^(?:on |from |the )?(?:(?P<each>every|each|all) )?` + days1 + `(?: :)? (?:we are |it is |is |are |we're |we )?(?:now )?(?:` + opened + ` )?(?:from |between )?` + hours1 + `(?: now)?$`),
		lazyre.New(`^` + the + `(?:new )?(?:opening )?(?:hours|times)(?: (?:are|is))?(?: now)?(?: :)? (?:from )?` + hours1 + `(?: ,)? ` + each + days1 + `$`),
		lazyre.New(`^` + the + `(?:new )?(?:opening )?(?:hours|times)(?: (?:are|is))?(?: now)?(?: :)? ` + each + days1 + `(?: [:,])? (?:from )?` + hours1 + `$`),
		lazyre.New(`^(?:change|set|make|put) ` + the + `(?:(?:opening )?(?:hours|times) )?` + each + days1 + ` (?:to |at )?(?:from )?` + hours1 + `$`),
	}
	reOpenDates = []*lazyre.Regexp{
		lazyre.New(`^` + who + opened + ` ` + dates1 + `(?: ,)? (?:only )?(?:from |between )` + hours1 + `$`),
		lazyre.New(`^` + dates1 + `(?: :)? (?:we are |it is |is |are |we're )?(?:` + opened + ` )(?:only )?(?:from |between )?` + hours1 + `$`),
	}
	// A day that ends or begins at another time than it does now.
	reEnds = []*lazyre.Regexp{
		lazyre.New(`^(?:on )?` + days1 + ` (?:we |it |the shop )?(?:now )?(?P<end>close|closes|open|opens) (?:now )?at (?P<time>` + time1 + `)(?: now)?$`),
		lazyre.New(`^(?:we |it |the shop )?(?:now )?(?P<end>close|closes|open|opens) at (?P<time>` + time1 + `) ` + each + days1 + `(?: now)?$`),
		lazyre.New(`^(?:we |it |the shop )?(?:now )?(?P<end>close|closes|open|opens) ` + each + days1 + ` at (?P<time>` + time1 + `)(?: now)?$`),
		lazyre.New(`^` + who + `(?:now )?open (?P<end>until|till) (?P<time>` + time1 + `) ` + each + days1 + `(?: now)?$`),
		lazyre.New(`^` + who + `(?:now )?open ` + each + days1 + ` (?P<end>until|till) (?P<time>` + time1 + `)(?: now)?$`),
	}
	// What is about hours, and says too little or too much to be one change.
	reAboutHours = lazyre.New(`^` + who + `(?:now )?(?:` + shut + `|` + opened + `|on holidays?)\b|\b(?:opening|open) (?:hours|times)\b|\b(?:hours|closing time)\b`)
)

// week is the week as the card has it, and whether it says anything.
func (s Site) week() (business.Week, bool) {
	d, err := business.Details{}.With(map[string]string{"kind": "other", "reach": business.Online, "hours": s.Card["hours"]})
	if err != nil || d.Hours == nil {
		return business.Week{}, false
	}
	return *d.Hours, true
}

func (s Site) saidOf(h string) string {
	d := business.Details{Country: s.Card["country"]}
	if h == "" {
		return "closed"
	}
	return d.Said(h)
}

func toHours(label string) Place { return Place{Label: label, On: OnHours} }

func noHours() Reply {
	return look("Your pages do not say when you are open.", Place{Label: "Change the pages", On: OnPage, Page: "index"})
}

func closed(s Site, t text) Reply {
	if m, ok := t.first(true, reShutWeek...); ok {
		if !s.Hours {
			return noHours()
		}
		on := daysIn(m["days"].low)
		week, known := s.week()
		if len(on) == 1 && reFrom.MatchString(t.words()) {
			// From Monday on, and nobody said until when.
			return look("Say until when as well, or choose the days on your card.", toHours("Days that are different this year"))
		}
		if !known {
			return look("Write when you are open first. Then a day can be closed.", toHours("When you are open"))
		}
		next := week
		for _, d := range on {
			next[d] = ""
		}
		r := s.weekChange(week, next, on)
		if len(on) == 1 && m["each"].low == "" && m["week"].low == "" && !strings.HasSuffix(m["days"].low, "s") && r.Kind == Change {
			date := s.coming(on[0])
			r.Say = "Every " + business.DayNames()[on[0]] + "?"
			r.Or = []Choice{{"Only on " + date.Format("Monday 2 January"), "closed on " + date.Format("2 January 2006")}}
		}
		return r
	}
	if m, ok := t.first(true, reShutDates...); ok {
		return s.special(m, "")
	}
	return Reply{}
}

func opens(s Site, t text) Reply {
	if m, ok := t.first(true, reOpenWeek...); ok {
		if !s.Hours {
			return noHours()
		}
		h, ok := hoursIn(m["hours"].low)
		if !ok {
			return look("Write the hours on your card, such as 8 to 5.", toHours("When you are open"))
		}
		on := daysIn(m["days"].low)
		week, _ := s.week()
		next := week
		for _, d := range on {
			next[d] = h
		}
		return s.weekChange(week, next, on)
	}
	if m, ok := t.first(true, reOpenDates...); ok {
		h, ok := hoursIn(m["hours"].low)
		if !ok {
			return look("Write the hours on your card, such as 8 to 5.", toHours("When you are open"))
		}
		return s.special(m, h)
	}
	if m, ok := t.first(true, reEnds...); ok {
		return s.ends(m)
	}
	if reAboutHours.MatchString(t.words()) && s.Hours && len(t.toks) < 14 {
		return look("Your card has when you are open. Change it there.", toHours("When you are open"))
	}
	return Reply{}
}

// ends moves the end or the beginning of days that have one opening.
func (s Site) ends(m found) Reply {
	if !s.Hours {
		return noHours()
	}
	on := daysIn(m["days"].low)
	week, _ := s.week()
	next := week
	for _, d := range on {
		from, to, ok := strings.Cut(week[d], "-")
		if !ok || strings.Contains(to, "-") {
			return look("Write the hours of that day on your card, such as 8 to 5.", toHours("When you are open"))
		}
		said := clockIn(m["time"].low)
		if strings.HasPrefix(m["end"].low, "open") {
			from = said
		} else {
			to = said
		}
		h, err := business.Hours(from + "-" + to)
		if err != nil {
			return look("Write the hours of that day on your card, such as 8 to 5.", toHours("When you are open"))
		}
		next[d] = h
	}
	return s.weekChange(week, next, on)
}

// weekChange is a week that becomes another one.
func (s Site) weekChange(was, next business.Week, on []int) Reply {
	if next == was {
		return Reply{Kind: Answer, Say: "Your card says so already."}
	}
	if next == (business.Week{}) {
		return look("Then you are never open. Write the days on your card.", toHours("When you are open"))
	}
	r := Reply{Kind: Change, Say: "Change when you are open?", Card: map[string]string{"hours": weekText(next)}}
	names := business.DayNames()
	for i := 0; i < 7; {
		if was[i] == next[i] && !(s.Card["hours"] == "" && next[i] == "") {
			i++
			continue
		}
		j := i
		for j+1 < 7 && was[j+1] == was[i] && next[j+1] == next[i] {
			j++
		}
		what := names[i]
		if j == i+1 {
			what += " and " + names[j]
		} else if j > i {
			what += " to " + names[j]
		}
		before := s.saidOf(was[i])
		if s.Card["hours"] == "" {
			before = ""
		}
		r.Changes = append(r.Changes, Difference{what, before, s.saidOf(next[i])})
		i = j + 1
	}
	if s.Card["hours"] == "" && len(on) < 7 {
		r.Say = "Write when you are open? The other days are closed then."
	}
	return r
}

func weekText(w business.Week) string {
	var out []string
	for i, h := range w {
		if h != "" {
			out = append(out, business.DayNames()[i]+": "+h)
		}
	}
	return strings.Join(out, "\n")
}

// daysIn is which days a phrase names.
func daysIn(said string) []int {
	said = strings.NewReplacer(" till ", " to ", " until ", " to ", " through ", " to ", " on ", " ").Replace(said)
	switch said {
	case "the weekend":
		said = "weekend"
	case "all week":
		said = "daily"
	}
	return business.Days(said)
}

// hoursIn is a day's opening as it is kept.
func hoursIn(said string) (string, bool) {
	said = strings.NewReplacer(" and from ", " and ").Replace(said)
	var out []string
	for _, w := range strings.Fields(strings.NewReplacer("-", " - ", ",", " , ").Replace(said)) {
		out = append(out, clockIn(w))
	}
	h, err := business.Hours(strings.NewReplacer(" am", "am", " pm", "pm", " - ", "-", " , ", ", ").Replace(strings.Join(out, " ")))
	return h, err == nil && h != ""
}

// clockIn is a time as business.Hours reads one.
func clockIn(w string) string {
	switch w {
	case "noon", "midday":
		return "12:00"
	case "midnight":
		return "24:00"
	case "till", "until":
		return "to"
	case "o'clock", "oclock", "h":
		return ""
	}
	w = strings.TrimSpace(strings.NewReplacer(" o'clock", "", " oclock", "", "a.m.", "am", "p.m.", "pm", " h", "").Replace(w))
	return figures(w)
}

func (s Site) coming(weekday int) time.Time {
	d := s.Now
	for (int(d.Weekday())+6)%7 != weekday {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// dateOf is a day somebody names. Next Friday, said on a Monday, is two days,
// and is not answered.
func (s Site) dateOf(said string) (time.Time, bool) {
	said = strings.TrimPrefix(said, "the ")
	switch said {
	case "today":
		return s.Now, true
	case "tomorrow":
		return s.Now.AddDate(0, 0, 1), true
	}
	if of, name, ok := strings.Cut(said, " "); ok && (of == "this" || of == "next") {
		on := daysIn(name)
		if len(on) != 1 {
			return time.Time{}, false
		}
		d := s.coming(on[0])
		if of == "next" {
			if sameDay(d, s.Now) {
				d = d.AddDate(0, 0, 7)
			}
			_, a := d.ISOWeek()
			_, b := s.Now.ISOWeek()
			return d, a != b
		}
		return d, true
	}
	if m := reNumbers.FindStringSubmatch(said); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[3])
		switch {
		case m[2] == "." || a > 12 && b <= 12:
		case b > 12 && a <= 12:
			a, b = b, a
		case a != b:
			return time.Time{}, false // 03/04 is two days
		}
		if b < 1 || b > 12 {
			return time.Time{}, false
		}
		said = strconv.Itoa(a) + " " + strings.ToLower(time.Month(b).String())
		if m[4] != "" {
			said += " " + m[4]
		}
	}
	// A weekday before a date is said to be sure, and has to fit it.
	if first, rest, ok := strings.Cut(strings.ReplaceAll(said, ",", ""), " "); ok && reOneDay.MatchString(first) {
		d, ok := business.Day(strings.TrimPrefix(rest, "the "), s.Now)
		on := daysIn(first)
		return d, ok && len(on) == 1 && (int(d.Weekday())+6)%7 == on[0]
	}
	said = strings.NewReplacer(" the ", " ", "sept ", "sep ").Replace(said + " ")
	return business.Day(said, s.Now)
}

var (
	reFrom    = lazyre.New(`\bfrom\b`)
	reNumbers = lazyre.New(`^(\d{1,2})([./])(\d{1,2})(?:[./](\d{4})?)?$`)
	reOneDay  = lazyre.New(`^` + day1 + `$`)
)

func sameDay(a, b time.Time) bool {
	return a.Format(time.DateOnly) == b.Format(time.DateOnly)
}

// special is a day or several that are not as the week says.
func (s Site) special(m found, hours string) Reply {
	if !s.Hours {
		return noHours()
	}
	unsure := look("I am not sure which day you mean. Choose it on your card.", toHours("Days that are different this year"))
	one, last := m["one"].low, m["last"].low
	if a, b := m["n1"].low, m["n2"].low; a != "" {
		one, last = a+" "+m["month"].low, b+" "+m["month"].low
		if y := m["year"].low; y != "" {
			one, last = one+" "+y, last+" "+y
		}
	} else if a, b := m["m1"].low, m["m2"].low; a != "" {
		one, last = a+" "+m["month2"].low, b+" "+m["month2"].low
	}
	from, ok := s.dateOf(one)
	if !ok {
		return unsure
	}
	to := from
	if last != "" {
		if to, ok = s.dateOf(last); !ok {
			return unsure
		}
		if to.Before(from) && !reYear.MatchString(last) {
			to = to.AddDate(1, 0, 0) // from 30 December to 2 January
		}
		if to.Before(from) || to.Sub(from) > 180*24*time.Hour {
			return unsure
		}
	}
	line := from.Format(time.DateOnly)
	said := from.Format("Monday 2 January")
	if !sameDay(from, to) {
		line += " to " + to.Format(time.DateOnly)
		said += " to " + to.Format("Monday 2 January")
		if from.Year() != to.Year() {
			said += " " + strconv.Itoa(to.Year())
		}
	}
	then := "closed"
	if hours != "" {
		then = hours
	}
	var lines []string
	for _, l := range strings.Split(s.Card["special"], "\n") {
		if l == "" {
			continue
		}
		a, b := spanOf(l)
		switch {
		case a == from.Format(time.DateOnly) && b == to.Format(time.DateOnly):
			if l == line+": "+then {
				return Reply{Kind: Answer, Say: "Your card says so already."}
			}
			continue
		case a <= to.Format(time.DateOnly) && b >= from.Format(time.DateOnly):
			return look("Your card says something else for a day of these. Change it there.", toHours("Days that are different this year"))
		}
		lines = append(lines, l)
	}
	lines = append(lines, line+": "+then)
	slices.Sort(lines)
	return Reply{Kind: Change, Say: "Write it on your card?", Changes: []Difference{{said, "as in every week", s.saidOf(hours)}}, Card: map[string]string{"special": strings.Join(lines, "\n")}}
}

var reYear = lazyre.New(`\d{4}`)

// spanOf is the first and the last day of a line of them.
func spanOf(line string) (from, to string) {
	when, _, _ := strings.Cut(line, ": ")
	from, to, ok := strings.Cut(when, " to ")
	if !ok {
		to = from
	}
	return from, to
}

func itoa(n int) string { return strconv.Itoa(n) }
