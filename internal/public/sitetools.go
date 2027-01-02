// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/sameorigin"
)

// What a customer's own assistant can ask of the site, at /mcp.
//
// Somebody planning a Saturday in Claude or ChatGPT wants to know whether the
// bakery is open, what a cake costs and when there is a free table, and an
// assistant that can ask is one that names the bakery. So beside ask there is
// a tool for each of those the site has: its products, its free times and the
// business itself. Each answers what the page of it says, from the same
// source, and gives the page's address.
//
// All of them read. None books, buys or signs anybody up, and none gives the
// address of a checkout: a person does that on the page, where the price, the
// terms and who they are dealing with are in front of them, and it is what
// the makers of those assistants ask of a shop.

// siteTool is one of them.
type siteTool struct {
	name, title, about string
	// takes is what its arguments are held to, and shown.
	takes map[string]any
	run   func(r *http.Request, args map[string]any) (out any, problem string)
}

func (t siteTool) described() map[string]any {
	return map[string]any{"name": t.name, "title": t.title, "description": t.about, "inputSchema": t.takes,
		"annotations": map[string]any{"title": t.title, "readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}}
}

func takes(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func wordsOf(about string) map[string]any {
	return map[string]any{"type": "string", "description": about}
}

// siteTools are those this site has, ask first.
func (st *Site) siteTools() []siteTool {
	name := st.siteLabel()
	out := []siteTool{{name: "ask", title: "Ask " + name,
		about: "Ask " + name + " in plain words. Answers with the published pages that match, as schema.org objects, and in summarize or generate mode the site's own answer with its sources.",
		takes: takes([]string{"query"}, map[string]any{
			"query": wordsOf("The question or the words to look for."),
			// Which three there are is said in words and held by readNLWebQuery,
			// so a fourth is told them.
			"mode": wordsOf("list (the default) for matching pages; summarize or generate for an answer too."),
		}), run: st.toolAsk}}
	if d, ok := st.business(); ok && len(d.Text(st.Name, st.today())) > 0 {
		out = append(out, siteTool{name: "business_details", title: "Opening hours, address and contact of " + name,
			about: "When " + name + " is open, today and on the holidays coming up, where it is or where it goes to, and how to reach it, as its own pages say. Use it for any question about opening times, directions or a telephone number.",
			takes: takes(nil, map[string]any{}), run: st.toolBusiness})
	}
	if len(st.goods()) > 0 {
		out = append(out, siteTool{name: "products", title: "What " + name + " sells",
			about: "What " + name + " sells now, with the price, whether it is in stock and the page of each. Give words to look for, or none for the first of them. Somebody buys on the product's page; nothing is ordered here.",
			takes: takes(nil, map[string]any{"query": wordsOf("Words to look for in a product's name and description.")}), run: st.toolProducts})
	}
	if len(st.bookable()) > 0 {
		out = append(out, siteTool{name: "free_times", title: "Free appointments at " + name,
			about: "The services " + name + " takes bookings for, with how long each takes, its price and any deposit, and its next free times. Somebody books on the page given; nothing is booked here, and a time can go in the meantime.",
			takes: takes(nil, map[string]any{"service": wordsOf("One service by its name or title; every one when left out."), "from": wordsOf("The first day to look at, such as 2027-01-31; today when left out.")}), run: st.toolFreeTimes})
	}
	return out
}

func (st *Site) toolAsk(r *http.Request, args map[string]any) (any, string) {
	v := url.Values{}
	for _, k := range []string{"query", "mode"} {
		if s, ok := args[k].(string); ok {
			v.Set(k, s)
		}
	}
	inner := r.Clone(r.Context())
	inner.Method, inner.URL = http.MethodGet, &url.URL{Path: "/ask", RawQuery: v.Encode()}
	q, problem := readNLWebQuery(inner)
	if problem != "" {
		return nil, problem
	}
	return st.nlwebAnswer(r, q), ""
}

func (st *Site) toolBusiness(*http.Request, map[string]any) (any, string) {
	d, ok := st.business()
	if !ok {
		return nil, "the site does not say"
	}
	return map[string]any{"says": d.Text(st.Name, st.today()), "site": st.absoluteURL("/")}, ""
}

// forSale is one of the catalogue's products, as it is told of.
type forSale struct {
	prodlist.Item
	// lacks is what the lists of shopping searches would turn it away for,
	// says its price as the page has it, and page where it is.
	lacks      []string
	says, page string
}

// shelf is the catalogue worked out once for what is published, and not again
// for every question an assistant asks.
type shelf struct {
	mu    sync.Mutex
	tag   string
	goods []forSale
}

// goodsTag names the catalogue as it stands: what is published, what the
// listing of it says, and what an answer is made with. "" when there is none.
func (st *Site) goodsTag() (string, *listing.Listing) {
	if st.Catalogue == "" || st.Listings == nil || st.Listings.Set == nil {
		return "", nil
	}
	l, ok := st.Listings.Set.Get(st.Catalogue)
	if !ok {
		return "", nil
	}
	def, err := json.Marshal(l)
	if err != nil {
		return "", nil
	}
	return st.timedTag(renderTag(st.Catalogue, st.dataTree(), []string{l.Collection, st.Listings.At()},
		map[string]string{"listing": string(def), "shop": st.Name, "goods": st.Goods, "base": strings.TrimRight(st.BaseURL, "/")}), []string{st.Catalogue}), l
}

// saleOf is a row of the catalogue as a thing for sale, on the site at base.
func saleOf(row listing.Row, base string, shop prodlist.Shop) forSale {
	g := forSale{}
	g.Item, g.lacks = prodlist.Of(row, strings.TrimRight(base, "/"), shop)
	g.says = g.Price
	if text, ok := listing.WrittenPrice(row); ok {
		// As the page has it, and with how often it is paid where that is not
		// once: of what is sold out too.
		g.says = text
	} else if text, _ := row[listing.PriceDisplay].(string); g.Price == "" {
		g.says = strings.TrimSpace(text) // such as "Ask us", where a price would be
	}
	g.page, _ = row["url"].(string)
	return g
}

// goods are the catalogue's products, each with the address of its page.
func (st *Site) goods() []forSale {
	tag, l := st.goodsTag()
	if tag == "" {
		return nil
	}
	// And by the minute: a product's page may be up until a day, and nothing
	// is published when it goes.
	tag += st.now().UTC().Format("|200601021504")
	st.shelf.mu.Lock()
	defer st.shelf.mu.Unlock()
	if st.shelf.tag == tag {
		return st.shelf.goods
	}
	idx, err := st.Listings.Index.For(st.Listings.Store, st.Listings.At(), l.Collection)
	if err != nil {
		return nil
	}
	rows, _, err := listing.Every(l, idx, nil, prodlist.Most)
	if err != nil {
		return nil
	}
	out := make([]forSale, 0, len(rows))
	for _, row := range st.WithPages(st.Catalogue, rows) {
		g := saleOf(row, st.BaseURL, st.seller())
		if g.page != "" {
			g.page = st.onSite(g.page)
		}
		out = append(out, g)
	}
	st.shelf.tag, st.shelf.goods = tag, out
	return out
}

// toolShown is how many products or days one answer has: enough to choose
// from, and short enough to read.
const toolShown = 12

func (st *Site) toolProducts(_ *http.Request, args map[string]any) (any, string) {
	goods := st.goods()
	if len(goods) == 0 {
		return nil, "nothing is for sale just now"
	}
	words := strings.Fields(strings.ToLower(text(args, "query")))
	if len(words) > 12 {
		words = words[:12]
	}
	type found struct {
		hits int
		m    map[string]any
	}
	var all []found
	for _, it := range goods {
		if it.Title == "" || it.Price == "" {
			continue
		}
		hits, name, in := 0, strings.ToLower(it.Title), strings.ToLower(it.Title+" "+it.Description+" "+it.Brand)
		for _, w := range words {
			switch {
			case strings.Contains(name, w):
				hits += 3
			case strings.Contains(in, w):
				hits++
			}
		}
		if len(words) > 0 && hits == 0 {
			continue
		}
		m := map[string]any{"name": it.Title, "price": it.says}
		if it.Stock != "" {
			// Left out where the shop does not say: that is not "no".
			m["in_stock"] = it.Stock == "in_stock"
		}
		if it.Description != "" {
			m["about"] = clipped(it.Description, 200)
		}
		if it.page != "" {
			m["page"] = it.page
		}
		all = append(all, found{hits, m})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].hits > all[j].hits })
	shown := []any{}
	for _, f := range all[:min(len(all), toolShown)] {
		shown = append(shown, f.m)
	}
	return map[string]any{"products": shown, "found": len(all)}, ""
}

// onSite is an address in full, when it is one of this site's.
func (st *Site) onSite(at string) string {
	if sameorigin.Path(at) {
		return st.absoluteURL(at)
	}
	return at
}

func clipped(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// BookedOn is the services a page has times to book for.
func BookedOn(body any) []string { return bookingsOnPage(body) }

// bookable is each service that a published page books, and that page.
func (st *Site) bookable() map[string]string {
	if !st.bookingsOn() {
		return nil
	}
	setup, err := st.Bookings.Setup()
	if err != nil || setup == nil || setup.Paused {
		return nil
	}
	pages, _, err := st.pages()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	out := map[string]string{}
	for _, name := range names {
		for _, service := range bookingsOnPage(pages[name]) {
			if _, ok := setup.Service(service); ok && out[service] == "" {
				out[service] = st.pagePath(name)
			}
		}
	}
	return out
}

func (st *Site) toolFreeTimes(_ *http.Request, args map[string]any) (any, string) {
	at := st.bookable()
	if len(at) == 0 {
		return nil, "no bookings are taken just now"
	}
	setup, err := st.Bookings.Setup()
	if err != nil {
		return nil, "the free times cannot be read just now"
	}
	now := st.bookingNow()
	busy, err := st.Bookings.Book.Window(setup, now)
	if err != nil {
		return nil, "the free times cannot be read just now"
	}
	want, from := text(args, "service"), text(args, "from")
	if from != "" {
		loc, err := setup.Location()
		if err != nil {
			loc = time.UTC
		}
		day, err := time.ParseInLocation(time.DateOnly, from, loc)
		if err != nil {
			return nil, "from is a day written such as " + now.In(loc).AddDate(0, 0, 7).Format(time.DateOnly) + "; leave it out for the next free times"
		}
		if last := now.In(loc).AddDate(0, 0, setup.Ahead()); day.After(last) {
			return nil, "bookings are taken up to " + last.Format("2 January 2006") + ", and not yet for that day"
		}
	}
	out := []any{}
	for _, svc := range setup.Services {
		page := at[svc.Name]
		if page == "" || want != "" && !strings.EqualFold(want, svc.Name) && !strings.Contains(strings.ToLower(svc.Title), strings.ToLower(want)) {
			continue
		}
		days, err := booking.Free(setup, svc, busy, now)
		if err != nil {
			continue
		}
		free := []any{}
		for _, d := range days {
			if d.Date < from {
				continue
			}
			times := make([]string, 0, len(d.Slots))
			for _, s := range d.Slots {
				times = append(times, s.Label)
			}
			free = append(free, map[string]any{"day": d.Date, "says": d.Label, "times": times})
			if len(free) == bookingDays {
				break
			}
		}
		m := map[string]any{"service": svc.Title, "minutes": svc.Minutes, "free": free, "book_on": st.absoluteURL(page) + "?" + url.Values{bookAsked: {svc.Name}}.Encode() + "#book"}
		if svc.Price != "" {
			m["price"] = svc.Price
		}
		if svc.About != "" {
			m["about"] = svc.About
		}
		if _, amount := st.depositFor(setup, svc); amount != "" {
			m["deposit"], m["deposit_terms"] = amount, setup.DepositTerms
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil, "there is no service called that; call this with none to see them all"
	}
	return map[string]any{"services": out, "clock": zoneLabel(setup.Zone)}, ""
}

// ProofPath is where OpenAI looks for the word that says a site is its
// owner's, when they put its tools forward for ChatGPT.
const ProofPath = "/.well-known/openai-apps-challenge"

// proof answers it: the word alone, as it was given.
func (st *Site) proof(w http.ResponseWriter, r *http.Request) {
	if st.OpenAIProof == "" {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(st.OpenAIProof))
}

// toolText is what a tool answers, as the text a model reads.
func toolText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
