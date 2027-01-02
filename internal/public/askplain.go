// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
)

// Facts are what a business keeps in one place and a page only shows: who it
// is, when it is open, and what can be booked for how much. The questions
// asked of them all day are answered from them, and not from a search of the
// pages: where it is and when it is open (internal/business/asked.go), and
// what a thing costs. The site's chatbots read them, and the owner's trial of
// one, so that both say the same.
type Facts struct {
	// Pages are those a visitor may read now. Only what one of them shows is
	// told: a service that is on no page yet, or an address the owner shows
	// nowhere, is not said here first.
	Pages    map[string]any
	Business *business.Details
	// Name is the site's, and Now the time on the business's own wall.
	Name string
	Now  time.Time
	// Bookings is what can be booked, and Deposit what one asks for when it
	// is, "" for none; nil asks for none.
	Bookings *booking.Setup
	Deposit  func(booking.Service) string
	// Goods is what is for sale, and Catalogue the listing it is taken from;
	// nil sells nothing.
	Goods     func() []Good
	Catalogue string
}

// Good is one thing for sale: what it is called, and its price as a page has
// it.
type Good struct {
	Title, Price string
	SoldOut      bool
	// Page is the path of its own page on this site, "" where it has none.
	Page string
}

// GoodsFrom are a catalogue's rows as that, with their pages (WithPages), on
// the site at base.
func GoodsFrom(rows []listing.Row, base string, shop prodlist.Shop) []Good {
	out := make([]Good, 0, len(rows))
	for _, row := range rows {
		out = append(out, saleOf(row, base, shop).good(base))
	}
	return out
}

func (g forSale) good(base string) Good {
	page := g.page
	if base = strings.TrimRight(base, "/"); base != "" {
		page = strings.TrimPrefix(page, base)
	}
	if u, err := url.Parse(page); err == nil && u.Host == "" && strings.HasPrefix(u.Path, "/") {
		page = u.Path
	} else {
		page = "" // somewhere else, where this site cannot say what is there
	}
	return Good{Title: g.Title, Price: g.says, SoldOut: g.Stock == "out_of_stock", Page: page}
}

func (st *Site) facts(pages map[string]any) Facts {
	f := Facts{Pages: pages, Name: st.Name, Now: st.today(), Catalogue: st.Catalogue}
	f.Goods = func() []Good {
		var out []Good
		for _, g := range st.goods() {
			out = append(out, g.good(st.BaseURL))
		}
		return out
	}
	if d, ok := st.business(); ok {
		f.Business = &d
	}
	if st.bookingsOn() {
		if setup, err := st.Bookings.Setup(); err == nil && setup != nil {
			f.Bookings = setup
			f.Deposit = func(svc booking.Service) string {
				_, amount := st.depositFor(setup, svc)
				return amount
			}
		}
	}
	return f
}

// Passages are the facts as a chatbot's knowledge has them, for the questions
// that are not one of the plain ones.
func (f Facts) Passages(reads func(page string) bool) []assistant.Passage {
	out := f.details(reads)
	for _, s := range f.services(reads) {
		out = append(out, s.from)
	}
	return out
}

func (f Facts) details(reads func(page string) bool) []assistant.Passage {
	if f.Business == nil {
		return nil
	}
	return assistant.Business(f.Pages, reads, f.Business.Text(f.Name, f.Now))
}

// Answer is a plain question's answer and where a visitor can read it, and ""
// for any other question.
func (f Facts) Answer(a assistant.Assistant, question string) (string, []assistant.Passage) {
	if from := f.details(a.Reads); len(from) > 0 {
		if says := f.Business.Asked(question, f.Name, f.Now); says != "" {
			return says, from
		}
	}
	return f.costs(a, question)
}

// priced is something with a price that a page shows, and where.
type priced struct {
	name, line string
	from       assistant.Passage
}

// services are those that can be booked, as the pages with
// their booking sections show them: what each is, what it costs and how long
// it takes. A page holds only which service it books.
func (f Facts) services(reads func(string) bool) []priced {
	setup := f.Bookings
	if setup == nil {
		return nil
	}
	names := make([]string, 0, len(f.Pages))
	for name := range f.Pages {
		if reads(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out []priced
	seen := map[string]bool{}
	for _, page := range names {
		m, _ := f.Pages[page].(map[string]any)
		title, _ := m["title"].(string)
		for _, name := range bookingsOnPage(m) {
			svc, ok := setup.Service(name)
			if !ok || seen[name] {
				continue
			}
			seen[name] = true
			shown := map[string]any{"price": svc.Price, "about": svc.About}
			if f.Deposit != nil {
				saidWithDeposit(shown, svc, setup, f.Deposit(svc))
			}
			cost, _ := shown["price"].(string)
			about, _ := shown["about"].(string)
			text := fmt.Sprintf("%s takes %d minutes. %s", svc.Title, svc.Minutes, about)
			line := ""
			if cost != "" {
				line = fmt.Sprintf("%s: %s. It takes %d minutes.", svc.Title, cost, svc.Minutes)
				text = strings.TrimSpace(line + " " + about)
			}
			out = append(out, priced{svc.Title, line, assistant.Passage{ID: page + "#booking-" + name, Page: page, Title: title,
				Heading: svc.Title + ", its price and how to book it", Text: strings.Join(strings.Fields(text), " ")}})
		}
	}
	return out
}

const theThing = `(?:(?:a|an|the|any|some|your|one|to have a|to have an|to get a|to book a) )?(?P<thing>.+?)`

var (
	askCost = []*lazyre.Regexp{
		lazyre.New(`^how much (?:is|are|for|does|do|would|will|do you charge for|is it for|does it cost for) ` + theThing + `(?: cost| costs| be)?$`),
		lazyre.New(`^what (?:is|are) (?:the|your) (?:price|prices|cost|charge|fee) (?:of|for) ` + theThing + `$`),
		lazyre.New(`^what (?:does|do|would) ` + theThing + ` cost$`),
		lazyre.New(`^what do you charge for ` + theThing + `$`),
		lazyre.New(`^(?:price|prices|cost) (?:of|for) ` + theThing + `$`),
		lazyre.New(`^` + theThing + ` (?:price|prices|cost)$`),
		lazyre.New(`^(?:do|can) you (?:sell|have|stock|do|offer) ` + theThing + `$`),
		lazyre.New(`^(?:can|could|do) (?:i|we) (?:buy|get|order|book) ` + theThing + `(?: here| from you)?$`),
	}
	askCosts = lazyre.New(`^(?:how much (?:is it|does it cost|do you charge|are you|are your (?:services|prices)|do your services cost)|` +
		`what (?:do you charge|does it cost|are your (?:prices|charges|rates|fees))|(?:(?:your|the) )?(?:prices|price list|rates|charges))$`)
)

// mostCosts is how many prices one answer has.
const mostCosts = 8

// costs answers what one thing costs, or what everything that can be booked
// does.
func (f Facts) costs(a assistant.Assistant, question string) (string, []assistant.Passage) {
	q := business.Plainly(question)
	thing, all := "", askCosts.MatchString(q)
	for _, re := range askCost {
		if m := re.FindStringSubmatch(q); m != nil && !all && len(q) <= 100 {
			thing = m[re.SubexpIndex("thing")]
			break
		}
	}
	if thing == "" && !all {
		return "", nil
	}
	have := f.services(a.Reads)
	if !all {
		have = append(have, f.goods(a.Reads)...)
	}
	have = slices.DeleteFunc(have, func(p priced) bool { return p.line == "" })
	if !all {
		have = called(have, thing)
	}
	if len(have) == 0 || len(have) > mostCosts {
		return "", nil
	}
	var lines []string
	var from []assistant.Passage
	for _, p := range have {
		lines = append(lines, p.line)
		if p.from.ID != "" && !slices.ContainsFunc(from, func(f assistant.Passage) bool { return f.Page == p.from.Page }) {
			from = append(from, p.from)
		}
	}
	return strings.Join(lines, " "), from
}

// goods are what is for sale and where it is: on its own page, or else on the
// first that lists it. What is on no page that may be read is not told.
func (f Facts) goods(reads func(string) bool) []priced {
	if f.Goods == nil {
		return nil
	}
	list, title := "", ""
	for name, body := range f.Pages {
		if reads(name) && (list == "" || name < list) && slices.Contains(listing.On(body), f.Catalogue) {
			m, _ := body.(map[string]any)
			list = name
			title, _ = m["title"].(string)
		}
	}
	var out []priced
	for _, g := range f.Goods() {
		if g.Title == "" || g.Price == "" {
			continue
		}
		p := priced{name: g.Title, line: g.Title + ": " + g.Price + "."}
		if g.SoldOut {
			p.line += " It is sold out just now."
		}
		page, on := list, title
		if g.Page != "" {
			page, on = strings.Trim(g.Page, "/"), g.Title
		}
		if page == "" || !reads(page) {
			continue
		}
		p.from = assistant.Passage{ID: page + "#price", Page: page, Title: on, Text: p.line}
		out = append(out, p)
	}
	return out
}

// called are the things somebody means by a name: the one of that name, or
// else each with those words in its name. "A groom" is the full one and the
// puppy's, and both are said.
func called(have []priced, thing string) []priced {
	want := nameWords(thing)
	if len(want) == 0 {
		return nil
	}
	var same, near []priced
	for _, p := range have {
		name := nameWords(p.name)
		if !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(name, w) }) {
			near = append(near, p)
			if len(name) == len(want) {
				same = append(same, p)
			}
		}
	}
	if len(same) > 0 {
		return same
	}
	return near
}

// nameWords are the words of a name, each once, with one and many alike.
func nameWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(business.Plainly(s), func(r rune) bool { return r == ' ' || r == '-' }) {
		if w = oneOf(w); w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// oneOf is an English word for many of a thing as the word for one: brushes,
// puppies and grooms.
func oneOf(w string) string {
	if y, ok := strings.CutSuffix(w, "ies"); ok && len(y) > 1 {
		return y + "y"
	}
	for _, end := range []string{"sh", "ch", "ss", "x"} {
		if one, ok := strings.CutSuffix(w, end+"es"); ok {
			return one + end
		}
	}
	if strings.HasSuffix(w, "ss") {
		return w
	}
	return strings.TrimSuffix(w, "s")
}
