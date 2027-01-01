// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Asked answers the plain questions everybody asks a business: where it is,
// how to reach it, when it is open, whether it is open now or on a day they
// name. It is one line, from the details, and "" for any other question.
//
// A search of the pages answered "Where are you?" with "this site does not
// say", since those words are on no page, and "Are you open on Saturday?" with
// everything the business says of itself. The whole question has to be one of
// these: with more in it, it is for the search or the model, which read all of
// it. English only, and a question in another language is theirs too.
func (d Details) Asked(question, site string, now time.Time) string {
	q := Plainly(question)
	if name := Plainly(d.called(site)); len(name) > 2 && name != q {
		q = strings.Join(strings.Fields(strings.ReplaceAll(" "+q+" ", " "+name+" ", " you ")), " ")
	}
	if q == "" || len(q) > maxAsked {
		return ""
	}
	if slices.ContainsFunc(askWhere, func(re *lazyre.Regexp) bool { return re.MatchString(q) }) {
		return d.saysWhere()
	}
	for _, re := range askReach {
		if m := re.FindStringSubmatch(q); m != nil {
			return d.saysReach(m[re.SubexpIndex("by")])
		}
	}
	if reNow.MatchString(q) {
		return d.saysNow(now)
	}
	for _, re := range askWhen {
		if re.MatchString(q) {
			return d.saysWeek(now)
		}
	}
	for _, re := range askDay {
		if m := re.FindStringSubmatch(q); m != nil {
			return d.saysDay(m[re.SubexpIndex("day")], verb(m, re), now)
		}
	}
	return ""
}

// maxAsked is the longest question that is one plain one.
const maxAsked = 100

const (
	// place is the business, as whoever asks it calls it.
	place   = `(?:you|u|they|it|(?:the|your|this) (?:shop|store|salon|studio|cafe|café|restaurant|bar|pub|office|place|bakery|garage|clinic|surgery|gym|business|premises|building|hotel))(?: guys| lot| all)?`
	onDay   = `(?: (?:on|for|over|during|at|this|next|coming|the))* (?P<day>.+)`
	hoursIs = `(?:what (?:are|is) )?(?:(?:your|the) )?(?:(?:opening|business|shop|store|open) )?(?:hours|times)`
	whenDo  = `(?:when|what time|what times|what days|which days|what hours|until when|how late) (?:are|is|do|does|will) ` + place + `(?: be)? (?:open|close|closed|shut)(?: until| till)?`
)

var (
	askWhere = []*lazyre.Regexp{
		lazyre.New(`^where (?:are|is) ` + place + `(?: (?:based|located|situated|exactly|at|now))*$`),
		lazyre.New(`^(?:what is )?(?:(?:your|the) )?(?:(?:full|exact|street|postal|shop|business) )?(?:address|location|postcode|post code|zip code)$`),
		lazyre.New(`^(?:where|how) (?:can|do|could|would) (?:i|we) (?:find|get to|visit|come to) ` + place + `$`),
	}
	askReach = []*lazyre.Regexp{
		lazyre.New(`^(?:what is )?(?:(?:your|the) )?(?:contact )?(?P<by>(?:phone|telephone|mobile|contact) ?number|number|telephone|phone|e-?mail(?: address)?|(?:contact )?details|contact)$`),
		lazyre.New(`^(?:how|where) (?:can|do|could|would|should) (?:i|we) (?P<by>contact|reach|call|ring|phone|e-?mail|message|write to|speak to|talk to|get in touch with|get hold of) ` + place + `$`),
		lazyre.New(`^(?:how|where) (?:can|do|could|would|should) (?:i|we) (?P<by>get in touch)$`),
		lazyre.New(`^(?:can|could|may) (?:i|we) (?P<by>call|ring|phone|e-?mail) ` + place + `$`),
	}
	reNow   = lazyre.New(`^(?:are|is) ` + place + ` (?:open|closed|shut)(?: (?:right now|now|just now|at the moment|currently|yet|still))?$`)
	askWhen = []*lazyre.Regexp{
		lazyre.New(`^` + whenDo + `$`), lazyre.New(`^` + hoursIs + `$`),
		lazyre.New(`^(?:` + whenDo + `|` + hoursIs + `) (?:in the week|on weekdays|during the week|usually|normally)$`),
	}
	askDay = []*lazyre.Regexp{
		lazyre.New(`^(?:are|is|will|do|does) ` + place + `(?: be)? (?P<verb>open|closed|close|shut)` + onDay + `$`),
		lazyre.New(`^(?:` + whenDo + `|` + hoursIs + `)` + onDay + `$`),
		lazyre.New(`^(?:open|opening)` + onDay + `$`),
	}
	reCall  = lazyre.New(`phone|number|mobile|call|ring|speak|talk`)
	fillers = lazyre.New(`^(?:hi|hello|hey|please|ok|so|and|excuse me|sorry|good (?:morning|afternoon|evening)|(?:can|could|would) you (?:please )?tell me|tell me|do you know|i would like to know|i want to know) | (?:please|thanks|thank you|then|exactly)$`)
)

// Plainly is a question without capitals, marks, or the words of greeting
// round it.
func Plainly(q string) string {
	if len(q) > 8*maxAsked {
		return ""
	}
	q = strings.NewReplacer("’", "'", "‘", "'").Replace(strings.ToLower(q))
	q = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '\'' || r == '-' {
			return r
		}
		return ' '
	}, q)
	words := strings.Fields(q)
	for i, w := range words {
		switch w {
		case "what's", "whats", "where's", "wheres", "when's", "how's":
			words[i] = strings.TrimSuffix(strings.TrimSuffix(w, "s"), "'") + " is"
		case "o'clock":
			words[i] = ""
		}
	}
	q = strings.Join(strings.Fields(strings.Join(words, " ")), " ")
	for range 4 {
		next := strings.TrimSpace(fillers.ReplaceAllString(q, ""))
		if next == q {
			break
		}
		q = next
	}
	return q
}

func verb(m []string, re *lazyre.Regexp) string {
	if i := re.SubexpIndex("verb"); i > 0 {
		return m[i]
	}
	return ""
}

func (d Details) saysWhere() string {
	at := strings.Join(d.lines(), ", ")
	switch {
	case d.Reach == Online:
		return "We are online only, so there is no address to visit."
	case d.Reach == Come && d.Area != "":
		return "We come to you: " + d.Area + "."
	case d.Reach == Come:
		return "We come to you."
	case at == "" || d.Street == "" && d.Town == "":
		return ""
	case d.Street == "":
		return "We are in " + at + "."
	}
	return "We are at " + at + "."
}

// saysReach is the telephone number or the address for mail, whichever was
// asked for, and both where neither was or only the other is there.
func (d Details) saysReach(by string) string {
	phone, mail := d.Phone, d.Email
	switch {
	case mail != "" && strings.Contains(by, "mail"):
		phone = ""
	case phone != "" && reCall.MatchString(by):
		mail = ""
	}
	switch {
	case phone != "" && mail != "":
		return "Our telephone number is " + phone + ", and our email address is " + mail + "."
	case phone != "":
		return "Our telephone number is " + phone + "."
	case mail != "":
		return "Our email address is " + mail + "."
	}
	return ""
}

// on is a day's hours: as the week has them, or as that day has them where it
// is not as its week. known is false where neither says.
func (d Details) on(day time.Time) (h string, special, known bool) {
	date := day.Format(time.DateOnly)
	for _, s := range d.Special {
		if s.From <= date && date <= max(s.From, s.To) {
			return s.Hours, true, true
		}
	}
	if d.Hours == nil {
		return "", false, false
	}
	return d.Hours[(int(day.Weekday())+6)%7], false, true
}

// spans are a day's openings, in minutes from its midnight; one that closes
// after the next midnight ends past 24 hours.
func spans(h string) (out [][2]int) {
	for _, p := range strings.Split(h, ", ") {
		a, b, ok := strings.Cut(p, "-")
		from, ok1 := clock(a, false)
		to, ok2 := clock(b, true)
		if !ok || !ok1 || !ok2 {
			continue
		}
		if to <= from {
			to += 24 * 60
		}
		out = append(out, [2]int{from, to})
	}
	return out
}

// at is a time of day in minutes, as this country says it.
func (d Details) at(minutes int) string {
	return Clock(time.Date(2026, 1, 1, minutes/60%24, minutes%60, 0, 0, time.UTC), d.Country)
}

func (d Details) saysNow(now time.Time) string {
	h, _, known := d.on(now)
	if !known {
		return ""
	}
	mins := now.Hour()*60 + now.Minute()
	// What began yesterday and closes after midnight is open still.
	before, _, _ := d.on(now.AddDate(0, 0, -1))
	for _, s := range spans(before) {
		if s[1] > 24*60 && mins < s[1]-24*60 {
			return "Yes. We are open until " + d.at(s[1]) + "."
		}
	}
	for _, s := range spans(h) {
		switch {
		case s == [2]int{0, 24 * 60}:
			return "Yes. We are open all day today."
		case mins >= s[0] && mins < s[1] && s[1] == 24*60:
			return "Yes. We are open until midnight."
		case mins >= s[0] && mins < s[1]:
			return "Yes. We are open until " + d.at(s[1]) + "."
		case mins < s[0]:
			return "Not just now. We open today at " + d.at(s[0]) + "."
		}
	}
	for n := 1; n <= 14; n++ {
		day := now.AddDate(0, 0, n)
		h, _, _ := d.on(day)
		if s := spans(h); len(s) > 0 {
			when := "tomorrow"
			if n > 1 {
				when = "on " + day.Format("Monday 2 January")
			}
			return "No, we are closed just now. We open again " + when + " at " + d.at(s[0][0]) + "."
		}
	}
	return "No, we are closed just now."
}

// saysWeek is the week as somebody would say it, and the days soon that are
// not as it says.
func (d Details) saysWeek(now time.Time) string {
	if d.Hours == nil {
		return ""
	}
	var open, shut []string
	for _, r := range d.week() {
		m := r.(map[string]any)
		days, h := m["days"].(string), m["hours"].(string)
		switch {
		case h == "Closed":
			shut = append(shut, days)
		case days == "Every day":
			open = append(open, "every day, "+lowered(h))
		default:
			open = append(open, days+", "+lowered(h))
		}
	}
	out := "We are open " + strings.Join(open, "; ") + "."
	if len(shut) > 0 {
		out += " We are closed " + strings.Join(shut, ", ") + "."
	}
	for _, r := range d.coming(now, 14*24*time.Hour) {
		m := r.(map[string]any)
		out += " " + m["days"].(string) + ": " + lowered(m["hours"].(string)) + "."
	}
	return out
}

func lowered(h string) string { return strings.ToLower(h[:1]) + h[1:] }

// saysDay answers for the days somebody names; asked is what they asked
// whether it is, open or closed, and "" where they asked when.
func (d Details) saysDay(named, asked string, now time.Time) string {
	switch named {
	case "weekday", "weekdays", "week":
		return d.saysWeek(now)
	case "tonight", "evening", "afternoon", "morning", "today":
		if named != "today" {
			asked = "" // the hours say it, and a yes might not hold at eight
		}
		return d.saysDate(now, "Today", asked)
	case "tomorrow":
		return d.saysDate(now.AddDate(0, 0, 1), "Tomorrow", asked)
	case "weekend", "weekends":
		sat := now.AddDate(0, 0, (13-int(now.Weekday()))%7)
		if now.Weekday() == time.Sunday {
			return d.saysDate(now, dated(now), asked)
		}
		a, b := d.saysDate(sat, dated(sat), ""), d.saysDate(sat.AddDate(0, 0, 1), dated(sat.AddDate(0, 0, 1)), "")
		return strings.TrimSpace(a + " " + b)
	}
	if one, many := strings.CutSuffix(named, "s"); many && weekday(one) >= 0 {
		return d.saysEvery(weekday(one), asked, now)
	}
	if n := weekday(named); n >= 0 {
		day := now.AddDate(0, 0, (n-(int(now.Weekday())+6)%7+7)%7)
		return d.saysDate(day, dated(day), asked)
	}
	if day, name, ok := holiday(named, now); ok {
		h, special, known := d.on(day)
		if !special && known && h != "" {
			// It may be that they did not think of it. Nobody is sent to a
			// closed door on Christmas Day by the hours of a Friday.
			return "We have not said yet whether we open on " + name + ". It is a " + day.Format("Monday") +
				", and then we are usually open " + lowered(d.said(h)) + "."
		}
		return d.saysDate(day, "On "+name+", "+day.Format("Monday 2 January")+",", asked)
	}
	if day, ok := date(named, now); ok {
		return d.saysDate(day, dated(day), asked)
	}
	return ""
}

func dated(day time.Time) string { return "On " + day.Format("Monday 2 January") }

func (d Details) saysDate(day time.Time, when, asked string) string {
	h, _, known := d.on(day)
	if !known {
		return ""
	}
	return answered(h != "", asked) + when + " we are " + d.is(h) + "."
}

func (d Details) is(h string) string {
	if h == "" {
		return "closed"
	}
	if h == "00:00-24:00" {
		return "open all day"
	}
	return "open " + d.said(h)
}

// saysEvery is a day of every week, and the next of them where it is not as
// the others are.
func (d Details) saysEvery(n int, asked string, now time.Time) string {
	if d.Hours == nil {
		return ""
	}
	out := answered(d.Hours[n] != "", asked) + "On " + days[n] + "s we are " + d.is(d.Hours[n]) + "."
	next := now.AddDate(0, 0, (n-(int(now.Weekday())+6)%7+7)%7)
	if h, special, _ := d.on(next); special && h != d.Hours[n] {
		out += " " + dated(next) + " we are " + d.is(h) + "."
	}
	return out
}

// answered is the yes or no that a question asked for.
func answered(open bool, asked string) string {
	switch {
	case asked == "":
		return ""
	case open == (asked == "open"):
		return "Yes. "
	}
	return "No. "
}

// weekday is a day's place in a week from Monday, by its name or the start of
// it, and -1 for anything else.
func weekday(s string) int {
	return slices.IndexFunc(days[:], func(d string) bool {
		d = strings.ToLower(d)
		return s == d || len(s) >= 3 && len(s) <= 5 && strings.HasPrefix(d, s)
	})
}

// holiday is a day people call by a name, the next time it comes.
func holiday(s string, now time.Time) (day time.Time, name string, ok bool) {
	s = strings.ReplaceAll(s, "'", "")
	for _, h := range []struct {
		said       string
		name       string
		month, day int
	}{
		{"christmas eve", "Christmas Eve", 12, 24}, {"christmas day", "Christmas Day", 12, 25}, {"christmas", "Christmas Day", 12, 25},
		{"xmas", "Christmas Day", 12, 25}, {"xmas day", "Christmas Day", 12, 25}, {"boxing day", "Boxing Day", 12, 26},
		{"new years eve", "New Year’s Eve", 12, 31}, {"new year eve", "New Year’s Eve", 12, 31},
		{"new years day", "New Year’s Day", 1, 1}, {"new year day", "New Year’s Day", 1, 1}, {"new year", "New Year’s Day", 1, 1}, {"new years", "New Year’s Day", 1, 1},
		{"valentines day", "Valentine’s Day", 2, 14}, {"valentines", "Valentine’s Day", 2, 14}, {"halloween", "Halloween", 10, 31},
	} {
		if s == h.said {
			return comes(now, time.Month(h.month), h.day), h.name, true
		}
	}
	after, name := 0, ""
	switch s {
	case "good friday":
		after, name = -2, "Good Friday"
	case "easter", "easter sunday", "easter day":
		name = "Easter Sunday"
	case "easter monday":
		after, name = 1, "Easter Monday"
	default:
		return day, "", false
	}
	day = easter(now.Year()).AddDate(0, 0, after)
	if day.Format(time.DateOnly) < now.Format(time.DateOnly) {
		day = easter(now.Year()+1).AddDate(0, 0, after)
	}
	return day, name, true
}

// comes is the next time a day of the year comes, today included.
func comes(now time.Time, m time.Month, n int) time.Time {
	day := time.Date(now.Year(), m, n, 12, 0, 0, 0, time.UTC)
	if day.Format(time.DateOnly) < now.Format(time.DateOnly) {
		day = time.Date(now.Year()+1, m, n, 12, 0, 0, 0, time.UTC)
	}
	return day
}

// easter is Easter Sunday of a year, by the Gregorian reckoning.
func easter(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	h := (19*a + b - b/4 - (b-(b+8)/25+1)/3 + 15) % 30
	l := (32 + 2*(b%4) + 2*(c/4) - h - c%4) % 7
	m := (a + 11*h + 22*l) / 451
	n := h + l - 7*m + 114
	return time.Date(y, time.Month(n/31), n%31+1, 12, 0, 0, 0, time.UTC)
}

var (
	reDayFirst   = lazyre.New(`^(?:[a-z]+ )?(\d{1,2})(?:st|nd|rd|th)?(?: of)? ([a-z]{3,9})(?: (\d{4}))?$`)
	reMonthFirst = lazyre.New(`^(?:[a-z]+ )?([a-z]{3,9}) (?:the )?(\d{1,2})(?:st|nd|rd|th)?(?: (\d{4}))?$`)
	reISO        = lazyre.New(`^(\d{4})-(\d{2})-(\d{2})$`)
	reOnlyDay    = lazyre.New(`^(\d{1,2})(?:st|nd|rd|th)$`)
)

// date is a date as people write one, the next time it comes where they give
// no year. One that is over, and 03/04, which is two days, are not answered.
func date(s string, now time.Time) (time.Time, bool) {
	year, month, day := 0, "", ""
	if m := reISO.FindStringSubmatch(s); m != nil {
		t, err := time.Parse(time.DateOnly, s)
		return t, err == nil && s >= now.Format(time.DateOnly)
	} else if m := reDayFirst.FindStringSubmatch(s); m != nil {
		day, month = m[1], m[2]
		year, _ = strconv.Atoi(m[3])
	} else if m := reMonthFirst.FindStringSubmatch(s); m != nil {
		month, day = m[1], m[2]
		year, _ = strconv.Atoi(m[3])
	} else if m := reOnlyDay.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		for i := range 3 {
			t := time.Date(now.Year(), now.Month()+time.Month(i), n, 12, 0, 0, 0, time.UTC)
			if t.Day() == n && t.Format(time.DateOnly) >= now.Format(time.DateOnly) {
				return t, true
			}
		}
		return time.Time{}, false
	} else {
		return time.Time{}, false
	}
	n, _ := strconv.Atoi(day)
	for m := time.January; m <= time.December; m++ {
		name := strings.ToLower(m.String())
		if month != name && (len(month) > 4 || !strings.HasPrefix(name, month)) {
			continue
		}
		t := comes(now, m, n)
		if year != 0 {
			t = time.Date(year, m, n, 12, 0, 0, 0, time.UTC)
		}
		return t, t.Day() == n && t.Format(time.DateOnly) >= now.Format(time.DateOnly)
	}
	return time.Time{}, false
}

// Day is a day somebody names, the next time it comes: by its name, such as
// Boxing Day, or by its date. One that is over, and 03/04, which is two days,
// are not answered.
func Day(s string, now time.Time) (time.Time, bool) {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	if day, _, ok := holiday(s, now); ok {
		return day, true
	}
	return date(s, now)
}

// DayNames are the days of a week, from Monday.
func DayNames() [7]string { return days }

// Days is which days of the week a phrase names, Monday being 0: "monday to
// friday", "sat and sun", "weekends".
func Days(s string) []int { return daysOf(s) }
