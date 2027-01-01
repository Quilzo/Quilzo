// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/qr"
)

// Visitors, for one person at their own computer: what was counted where the
// web app is online, and nothing that was not. Nobody is told apart there, so
// it has visits and no visitors, and no screen here says how many people that
// were.

// visitSpans are how far back it can be read, in days.
var visitSpans = []int{7, 30, 90}

// visitsShown is how long each list on it is.
const visitsShown = 15

// visitLine is one line of a list: a page, a place or a printed code.
type visitLine struct {
	Name  string
	Count int
}

// visitDay is one day in words, for whoever does not see the bars.
type visitDay struct {
	Day           string
	Views, Visits int
}

// visitsIn are the days as they were counted online, and whether anything was
// ever counted there. Without the letterbox it is nothing, and not a zero.
func (s *Server) visitsIn(days int) ([]analytics.Day, bool, error) {
	if s.Answers == nil || s.Answers.Visits == nil {
		return nil, false, nil
	}
	list, err := s.Answers.Visits(days)
	return list, err == nil && len(list) > 0, err
}

// visitors is the screen.
func (s *Server) visitors(w http.ResponseWriter, r *http.Request, p principal, days int) {
	q := r.URL.Query()
	card := s.answersFor(p, "analytics", s.freshTo(r, p, "analytics", nil))
	data := map[string]any{"Nav": "analytics", "Title": "Visitors", "Principal": p, "Message": q.Get("m"), "Error": q.Get("e"), "Days": days, "Spans": visitSpans, "Card": card}
	list, counted, err := s.visitsIn(days)
	if err != nil {
		data["Error"] = "The counts could not be read: " + asNotice(err.Error())
	}
	// Nobody came, or nobody could ask: only the first is said where a look
	// has brought the counts.
	data["Counted"] = counted
	// A letterbox that was not reached may count all the same.
	data["Stopped"] = card.Problem == "" && !card.Full && card.On && card.Ready && card.Other == "" && !card.Counting && !card.Last.At.IsZero()
	if until := card.CountedUntil; !until.IsZero() {
		data["StoppedAt"] = saidWhen(until, time.Now())
	}
	if counted {
		sum := analytics.Summarise(list)
		data["Views"], data["Visits"] = sum.Views, sum.Visitors
		bars, peak := barsOf(list, "page opened", "pages opened")
		data["Bars"], data["Peak"] = bars, peak
		data["From"], data["Until"] = shortDate(list[0].Date), shortDate(list[len(list)-1].Date)
		var said []visitDay
		for _, d := range list {
			if at, err := time.Parse(time.DateOnly, d.Date); err == nil && d.Views+d.Visitors > 0 {
				said = append(said, visitDay{Day: at.Format("Monday 2 January"), Views: d.Views, Visits: d.Visitors})
			}
		}
		data["ByDay"] = said
		data["Pages"] = visitLines(sum.Pages, pageVisited)
		data["Places"] = visitLines(sum.Referrers, func(host string) string { return host })
		data["Codes"] = s.codesUsed(list)
	}
	since := time.Now().AddDate(0, 0, 1-days)
	since = time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, since.Location())
	data["Messages"], data["Bookings"] = s.takenSince(since)
	s.render(w, r, "analytics.html", data)
}

// takenSince is how many messages and bookings came since a moment, by what is
// kept on this computer. What is probably junk is no message.
func (s *Server) takenSince(since time.Time) (messages, bookings int) {
	all, _ := s.allMessages()
	for _, m := range all {
		if m.Junk == "" && time.Unix(m.At, 0).After(since) {
			messages++
		}
	}
	if s.Bookings == nil || s.Bookings.List == nil {
		return messages, 0
	}
	list, _ := s.Bookings.List(bookedBack, bookedAhead)
	for _, b := range list {
		if !b.When.Blocked && !b.When.NeverPaid() && b.Who.Source != booking.Here && b.Who.At.After(since) {
			bookings++
		}
	}
	return messages, bookings
}

// codesUsed is each printed code by the name its owner gave it, with how often
// somebody came by it.
func (s *Server) codesUsed(list []analytics.Day) []visitLine {
	count := map[string]int{}
	for _, d := range list {
		for name, n := range d.Links {
			count[name] += n
		}
	}
	if s.Links == nil || s.Links.Now == nil {
		return nil
	}
	now, err := s.Links.Now(linksDays)
	if err != nil {
		return nil
	}
	var out []visitLine
	for _, l := range now.Links {
		out = append(out, visitLine{Name: l.Title, Count: count[l.Name]})
	}
	return out
}

// printed is where a code to print leads, which is site, the web app's address
// online, and never the one it has on this computer. It is "" without one.
func printed(site, name string) string {
	if site == "" {
		return ""
	}
	return strings.TrimRight(site, "/") + golink.Path + name
}

// printedCode draws it.
func (s *Server) printedCode(l golink.Link, as string) ([]byte, error) {
	at := printed(s.pagesNow().Site, l.Name)
	if at == "" {
		return nil, golink.ErrNone
	}
	c, err := qr.Encode(at)
	if err != nil {
		return nil, err
	}
	if as == "png" {
		return c.PNG(1200)
	}
	return []byte(c.SVG("Code for " + l.Title)), nil
}

// linksOnline puts what was counted where the web app is online in the place of
// what was counted here, where nobody but its owner comes by a printed code. It
// answers whether anything was counted there.
func (s *Server) linksOnline(now *LinksNow) bool {
	now.Missing = ""
	site := s.pagesNow().Site
	if site == "" {
		now.Missing = "A code to print needs the address your web app has online. Put it online first."
	}
	list, known, _ := s.visitsIn(linksDays)
	for i := range now.Links {
		l := &now.Links[i]
		l.Came, l.Did = 0, 0
		for _, d := range list {
			l.Came += d.Links[l.Name]
		}
		if l.Address = printed(site, l.Name); l.Address == "" {
			l.Address = golink.Path + l.Name
		}
	}
	return known
}

func visitLines(ranked []analytics.Ranked, said func(string) string) []visitLine {
	var out []visitLine
	for _, v := range ranked[:min(len(ranked), visitsShown)] {
		name := said(v.Name)
		if v.Name == analytics.Other {
			name = "All the others"
		}
		out = append(out, visitLine{Name: name, Count: v.Count})
	}
	return out
}

// pageVisited is a page by its words, from the address that was opened.
func pageVisited(path string) string {
	name := strings.Trim(path, "/")
	if name == "" {
		name = "index"
	}
	return wordsOf(name)
}

// barsOf are the days as a chart draws them, and the highest of them.
func barsOf(list []analytics.Day, one, many string) ([]bar, int) {
	peak := 1
	for _, d := range list {
		peak = max(peak, d.Views)
	}
	const width, height = 600.0, 140.0
	step := width / float64(len(list))
	var bars []bar
	for i, d := range list {
		label := d.Date
		if one != "" {
			label = shortDate(label) + ": " + counted(d.Views, one, many)
		}
		h := float64(d.Views) / float64(peak) * (height - 4)
		bars = append(bars, bar{X: float64(i)*step + 1, Y: height - h, H: h, W: step - 2, Label: label, Views: d.Views})
	}
	return bars, peak
}

// shortDate is a day as it is counted, said as people say it.
func shortDate(date string) string {
	if at, err := time.Parse(time.DateOnly, date); err == nil {
		return at.Format("2 January")
	}
	return date
}

// pageChoice is a page a printed code can open.
type pageChoice struct {
	At, Says string
	On       bool
}

// pageChoices are the pages people can open, the first page first, and after
// them where this code leads when that is none of them.
func pageChoices(pages []string, now string) []pageChoice {
	out := []pageChoice{{At: "/", Says: pageVisited("/"), On: now == "/"}}
	for _, name := range pages {
		if at := "/" + name; name != "index" {
			out = append(out, pageChoice{At: at, Says: pageVisited(at), On: at == now})
		}
	}
	if now != "" && !slices.ContainsFunc(out, func(c pageChoice) bool { return c.On }) {
		out = append(out, pageChoice{At: now, Says: now, On: true})
	}
	return out
}
