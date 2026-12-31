// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package whatnext is the one thing most worth doing this week, with its
// reason in the site's own figures.
//
// One, because a list of ten is a list nobody starts. The same one all week,
// because advice that changes on every look is not followed either. Chosen by
// rules in a fixed order and never by a model, so that anybody can say why
// it was this one; and where the figures are too few to say anything, it
// says that.
package whatnext

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/found"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Step is one thing to do.
type Step struct {
	// ID is what the week remembers it by, and what a "not for us" is about.
	ID    string `json:"id"`
	Title string `json:"title"`
	// Why is its reason: what was counted, and what that means.
	Why string `json:"why"`
	// Where is the place in Quilzo it is done at, with Button for its words,
	// and Ask what to ask the assistant for where it can do it.
	Where  string `json:"where"`
	Button string `json:"-"`
	Ask    string `json:"ask,omitempty"`
}

// Facts are what is looked at.
type Facts struct {
	// Waiting is how many people have waited a day or more for an answer,
	// and Longest the longest of them.
	Waiting int
	Longest time.Duration
	// Unanswered are reviews of three stars or fewer that nobody answered.
	Unanswered int
	// Points are what stands between the site and its buyers.
	Points []found.Point
	// Days are the last four weeks.
	Days []analytics.Day
	// Site is what the points were found in: its pages, and what is sold.
	Site found.Site
	// Letters says that customers are written to about what they booked, and
	// Asks that they are asked how it was.
	Letters, Asks bool
	// Links is how many links of their own the owner has.
	Links int
}

const (
	// Looked is how many days are looked at.
	Looked = 28
	// Rest is how long one that is not for them is left out.
	Rest = 90 * 24 * time.Hour
	// Few is how many visitor-days in four weeks are too few to learn from.
	Few = 40
)

// All is every step the facts call for, the most worth doing first.
func All(f Facts) []Step {
	var out []Step
	add := func(ok bool, s Step) {
		if ok {
			out = append(out, s)
		}
	}
	point := func(ids ...string) {
		for _, id := range ids {
			for _, p := range f.Points {
				if p.ID == id && !p.Done {
					why := p.Why
					if p.Detail != "" {
						why = p.Detail + " " + why
					}
					out = append(out, Step{ID: "found:" + id, Title: p.Title, Why: why, Where: "/found", Button: "Open Get found", Ask: p.Ask})
				}
			}
		}
	}

	// Somebody who already wants something comes before anybody who may.
	add(f.Waiting > 0, Step{ID: "waiting", Title: "Answer " + count(f.Waiting, "person", "people") + " who wrote to you", Where: "/inbox", Button: "Open the inbox",
		Why: fmt.Sprintf("%s waited a day or more, the longest %s. They already want something from you.", has(f.Waiting), days(f.Longest))})
	point("online", "listed")
	add(f.Unanswered > 0, Step{ID: "reviews", Title: "Answer what " + count(f.Unanswered, "customer", "customers") + " said", Where: "/reviews", Button: "Open Reviews",
		Why: count(f.Unanswered, "review", "reviews") + " of three stars or fewer " + isAre(f.Unanswered) + " without a word from you. Whoever reads them next reads your answer as well, or that there is none."})
	point("business", "act")

	sum := analytics.Summarise(f.Days)
	rows := analytics.Sources(f.Days)
	did, booked, seen := 0, 0, 0
	for _, r := range rows {
		did, booked, seen = did+r.Did, booked+r.Booked, seen+r.Visitors
	}

	// Each that is called for and not only the first of its kind: this week's
	// is found among them for as long as it is, whatever has overtaken it, and
	// one that is not for them makes room for the next.
	for _, m := range top(sum.Missing, 5) {
		add(true, Step{ID: "missing:" + m.Name, Title: "Send " + plaintext.Clip(m.Name, 60, "…") + " somewhere", Where: "/analytics", Button: "Open Analytics",
			Why: fmt.Sprintf("Somebody asked for it %d times in four weeks and found nothing there. A link somewhere is out of date, and one press sends whoever follows it to the right page.", m.Count)})
	}
	for _, m := range top(sum.NoResults, 3) {
		words := plaintext.Clip(m.Name, 60, "…")
		add(true, Step{ID: "search:" + m.Name, Title: "Say something about “" + words + "”", Where: "/analytics", Button: "Open Analytics",
			Why: fmt.Sprintf("It was searched for %d times on your site in four weeks, and nothing was found. If you have it, no visitor can tell; if you do not, a line saying so saves them asking.", m.Count),
			Ask: "Visitors search the site for “" + words + "” and find nothing. Ask me what is true of it, then add it where it belongs"})
	}
	for _, m := range deadEnds(f, sum) {
		add(true, Step{ID: "leads:" + m.Name, Title: "Give /" + m.Name + " a next step", Where: "/sections", Button: "Open Sections",
			Why: fmt.Sprintf("It was read %d times in four weeks, and there is nothing to do at the end of it: no way to book, buy, write or call, and no button that leads to one.", m.Count),
			Ask: "Add one clear next step to the page " + m.Name + ", so that whoever has read it can book, buy or ask"})
	}
	add(!f.Letters && booked >= 3, Step{ID: "letters", Title: "Let customers be reminded", Where: "/letters", Button: "Open Letters",
		Why: fmt.Sprintf("%s booked in four weeks, and none of them hears from you again before the day. A reminder goes out by itself, and somebody who cannot come says so in time.", count(booked, "visitor", "visitors"))})
	add(f.Letters && !f.Asks && booked >= 3, Step{ID: "asks", Title: "Ask customers how it was", Where: "/letters", Button: "Open Letters",
		Why: fmt.Sprintf("%s booked in four weeks and nobody was asked afterwards. What they say is shown on your site, and new customers believe it before they believe you.", count(booked, "visitor", "visitors"))})
	for _, r := range rows {
		// Twice as often as the rest do, and enough of them that it is not
		// luck.
		rest, others := did-r.Did, seen-r.Visitors
		if r.Source == analytics.FromNowhere || r.Did < 5 || r.Visitors < 20 || others < 20 || r.Did*others < 2*rest*r.Visitors {
			continue
		}
		title := r.Title
		if strings.HasPrefix(r.Source, analytics.LinkSource) {
			title = "your link “" + strings.TrimPrefix(r.Source, analytics.LinkSource) + "”"
		}
		add(true, Step{ID: "more:" + r.Source, Title: "Do more where your buyers come from", Where: "/links", Button: "Open Links",
			Why: fmt.Sprintf("Of %d who came from %s, %d booked, wrote or went to pay; of %d from everywhere else, %d did. An hour spent there is worth more than one spent anywhere else.", r.Visitors, title, r.Did, others, rest)})
		break
	}
	if did >= analytics.Enough && rows[0].Source == analytics.FromNowhere && 2*rows[0].Did > did {
		add(true, Step{ID: "apart", Title: "Find out what brings your buyers", Where: "/links", Button: "Open Links",
			Why: fmt.Sprintf("%d of the %d who booked, wrote or went to pay in four weeks came without saying from where: typed in, or from an app or a piece of paper. A link of its own on each poster, card and profile tells them apart.", rows[0].Did, did)})
	}
	point("described", "priced", "products", "mapped", "alike", "shown", "told", "own")
	add(sum.Visitors < Few && f.Links == 0, Step{ID: "first", Title: "Put your address where your customers already are", Where: "/links", Button: "Make a link",
		Why: fmt.Sprintf("%s in four weeks is too few to learn anything from. A code to scan at the counter, on the receipt, on the van or in the window reaches people who know you already, and they are the first to come back.", count(sum.Visitors, "visit", "visits"))})
	return out
}

// most is how many of a kind are called for at once.
const most = 20

// top is those counted often enough, the most first. What the counter had no
// room to name apart is nothing anybody can mend.
func top(rows []analytics.Ranked, few int) []analytics.Ranked {
	var out []analytics.Ranked
	for _, m := range rows {
		if m.Count < few || len(out) == most {
			break
		}
		if m.Name != analytics.Other {
			out = append(out, m)
		}
	}
	return out
}

// deadEnds are the pages that are read enough to matter and lead to nothing,
// the most read first.
func deadEnds(f Facts, sum analytics.Summary) []analytics.Ranked {
	s := f.Site
	var out []analytics.Ranked
	for _, p := range sum.Pages {
		if p.Count < 50 || len(out) == most {
			break
		}
		name := strings.Trim(p.Name, "/")
		// The first page is a point of its own.
		if body, ok := s.Pages[name]; ok && name != s.Index && !s.Leads(body) {
			out = append(out, analytics.Ranked{Name: name, Count: p.Count})
		}
	}
	return out
}

// Kept is what is remembered from week to week.
type Kept struct {
	// Week is the ISO week, 2026-W53, and Step the one it has.
	Week string `json:"week,omitempty"`
	Step Step   `json:"step"`
	// Not are the ones that are not for them, and since when.
	Not map[string]time.Time `json:"not,omitempty"`
}

// Parse reads what was kept.
func Parse(b []byte) (Kept, error) {
	var k Kept
	err := json.Unmarshal(b, &k)
	return k, err
}

// Now is a week's one step as it stands.
type Now struct {
	Step *Step `json:"step,omitempty"`
	// Done says that this week's was done; the next is chosen on Monday.
	Done bool `json:"done,omitempty"`
	// Says is what there is to say when there is no step to take.
	Says string `json:"says,omitempty"`
}

// Of is the one for this week, and what to keep. It is chosen the first
// time it is asked for and stays, with its figures as they are now; when it
// is no longer called for it was done, and the next is Monday's.
func (k Kept) Of(f Facts, now time.Time) (Now, Kept) {
	y, w := now.ISOWeek()
	week := fmt.Sprintf("%d-W%02d", y, w)
	not := map[string]time.Time{}
	for id, at := range k.Not {
		if now.Sub(at) < Rest {
			not[id] = at
		}
	}
	k.Not = not
	all := All(f)
	if k.Week == week {
		for _, s := range all {
			if s.ID == k.Step.ID {
				k.Step = s
				return Now{Step: &s}, k
			}
		}
		if k.Step.ID != "" {
			return Now{Done: true, Says: "This week’s is done: " + lower(k.Step.Title) + ". The next one comes on Monday."}, k
		}
	}
	k.Week, k.Step = week, Step{}
	for _, s := range all {
		if _, no := k.Not[s.ID]; !no {
			k.Step = s
			return Now{Step: &s}, k
		}
	}
	return Now{Says: "Nothing stands out this week. Everything that can be checked is in order."}, k
}

// ErrNone is a "not for us" about something that is not this week's.
var ErrNone = errors.New("that is not this week’s suggestion any more; open Today again")

// Without leaves this week's out for three months, and the next one that is
// called for takes its place.
func (k Kept) Without(id string, now time.Time) (Kept, error) {
	if id == "" || k.Step.ID != id {
		return k, ErrNone
	}
	not := map[string]time.Time{id: now.UTC()}
	for i, at := range k.Not {
		if i != id {
			not[i] = at
		}
	}
	return Kept{Not: not}, nil
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func has(n int) string {
	if n == 1 {
		return "One has"
	}
	return fmt.Sprintf("%d have", n)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func days(d time.Duration) string { return count(max(1, int(d/(24*time.Hour))), "day", "days") }

// lower is a title inside a sentence.
func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
