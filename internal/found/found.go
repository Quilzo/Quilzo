// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package found is what stands between a site and the people who would buy
// from it, as far as a program can see it: whether it can be opened, read and
// understood, and whether somebody who comes can do something there.
//
// It gives no mark out of a hundred and no place in anybody's results. Nobody
// can know those, and an owner who is shown one works for the number. It
// answers what is missing, why that matters, and what mends it, the most
// useful first.
package found

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/seo"
)

// Site is what is looked at: what is published, and how the site is set up.
type Site struct {
	// Base is the site's address, and Index its first page's name.
	Base, Index string
	// Pages are the published ones that search engines may list.
	Pages map[string]any
	// Business is what the business says of itself, nil when nothing yet,
	// and Broken why it cannot be read.
	Business *business.Details
	Broken   string
	// Told says that search engines are told when a page changes.
	Told bool
	// Listed is how many products are in the lists shopping searches read,
	// and Unlisted those that are not.
	Listed   int
	Unlisted []Product
	// Priced says that a page shows what something costs from elsewhere than
	// its own words: a service that can be booked on it, or a product.
	Priced bool
	// Sold is the listing whose rows have a Buy button, "" for none.
	Sold string
	// Unseen are fields the products say and the listing of them leaves out,
	// so that no list has them.
	Unseen []string
}

// Product is one that is left out of the lists, and what it lacks.
type Product struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Lacks []string `json:"lacks"`
}

// Point is one thing looked at.
type Point struct {
	ID string `json:"id"`
	// Title is it as a thing to do, and Good as it is when it is done.
	Title string `json:"title"`
	Good  string `json:"good,omitempty"`
	Done  bool   `json:"done"`
	// Why is what it is worth, and Detail what was found.
	Why    string `json:"why,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Where is the place in Quilzo that mends it, Do what a press of a
	// button there does, and Ask what to ask the assistant for.
	Where string `json:"where,omitempty"`
	Do    string `json:"do,omitempty"`
	Ask   string `json:"ask,omitempty"`
}

// Look is every point, those to do first and each part in the order they
// are worth doing.
func Look(s Site) []Point {
	all := []Point{s.open(), s.listed(), s.details(), s.act(), s.described(), s.priced(), s.products(), s.mapped(), s.alike(), s.shown(), s.told(), s.own()}
	out := make([]Point, 0, len(all))
	for _, done := range []bool{false, true} {
		for _, p := range all {
			if p.ID != "" && p.Done == done {
				if done {
					p.Why, p.Where, p.Do, p.Ask = "", "", "", ""
				}
				out = append(out, p)
			}
		}
	}
	return out
}

func (s Site) host() string {
	u, err := url.Parse(s.Base)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func (s Site) open() Point {
	h := s.host()
	ok := h != "" && h != "localhost" && strings.Contains(h, ".") && !strings.HasSuffix(h, ".local") && strings.ContainsFunc(h, unicode.IsLetter)
	return Point{ID: "online", Title: "Put it online", Good: "It is online, at its own https address", Done: ok,
		Why: "Until the site has an address, only you can see it.", Where: "/online"}
}

func (s Site) listed() Point {
	p := Point{ID: "listed", Title: "Let search engines list your first page", Good: "Search engines may list your first page",
		Why: "It says that it wants to be left out, and so it is, by search engines and by assistants that ask them.", Where: "/"}
	body, ok := s.Pages[s.Index]
	if !ok {
		p.Title, p.Why = "Publish a first page", "There is none yet, so there is nothing to find."
		p.Where, p.Ask = "/publishing", ""
		return p
	}
	p.Done = !seo.NoIndex(body)
	return p
}

func (s Site) details() Point {
	p := Point{ID: "business", Title: "Say who and where you are", Good: "Your details are complete, for people and for machines", Where: "#business",
		Why: "A map, a search engine and an assistant all ask where you are, when you are open and how to reach you. What they cannot read, they guess, or they name somebody else."}
	switch {
	case s.Broken != "":
		p.Detail = "They cannot be read: " + s.Broken
	case s.Business != nil:
		miss := s.Business.Missing()
		if p.Done = len(miss) == 0; !p.Done {
			p.Title, p.Detail = "Finish your details", "Add "+list(miss)+"."
		}
	}
	return p
}

// act is whether somebody who opens the first page can become a customer
// from there, on it or one press away.
func (s Site) act() Point {
	p := Point{ID: "act", Title: "Give people one thing to do", Good: "Your first page leads to something people can do", Where: "/sections",
		Why: "Somebody who likes what they see looks for the next step: book, buy, ask, call. When your first page has none, most leave.",
		Ask: "Add one clear next step to the first page, so that a visitor can book, buy or ask"}
	p.Done = s.Leads(s.Pages[s.Index])
	return p
}

// Leads says whether a page leads to something to do: there is something on
// it, or on a page it links to.
func (s Site) Leads(body any) bool {
	if s.acts(body) {
		return true
	}
	yes := false
	links(body, func(href string) {
		u, err := url.Parse(href)
		if err != nil || u.Host != "" && !strings.EqualFold(u.Hostname(), s.host()) {
			return
		}
		name := strings.Trim(u.Path, "/")
		if name == "" {
			return
		}
		for _, way := range []string{"ask/", "go/", "buy/", "form/"} {
			// A chatbot of the site's, or a link of the owner's own.
			yes = yes || strings.HasPrefix(name, way)
		}
		yes = yes || s.acts(s.Pages[name])
		// A product's own page is under the page that shows them all.
		if i := strings.LastIndex(name, "/"); i > 0 {
			yes = yes || s.sells(s.Pages[name[:i]])
		}
	})
	return yes
}

// sells says whether a page shows what is for sale, each with its button.
func (s Site) sells(body any) bool {
	return s.Sold != "" && slices.Contains(listing.On(body), s.Sold)
}

// acts says whether a page has something to do on it: a form, a booking, an
// app, a way to pay, to call or to write.
func (s Site) acts(body any) bool {
	page, _ := body.(map[string]any)
	if f, _ := page["form"].(string); f != "" || s.sells(body) {
		return true
	}
	for _, on := range section.On(body) {
		if slices.Contains([]string{"booking", "app_data", "ask"}, on.Kind) {
			return true
		}
		// It is drawn with the telephone number and the address to press.
		if on.Kind == "business" && s.Business != nil && (s.Business.Phone != "" || s.Business.Email != "") {
			return true
		}
	}
	yes := false
	links(body, func(href string) {
		l := strings.ToLower(href)
		for _, way := range []string{"tel:", "mailto:", "sms:", "https://wa.me/", "https://buy.stripe.com/", "/buy/", "/pay/"} {
			yes = yes || strings.HasPrefix(l, way)
		}
	})
	return yes
}

func links(v any, visit func(string)) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && (k == "href" || strings.HasSuffix(k, "_href") || k == "url" || k == "link") {
				visit(strings.TrimSpace(s))
				continue
			}
			links(x, visit)
		}
	case []any:
		for _, x := range t {
			links(x, visit)
		}
	}
}

func text(body any, key string) string {
	m, _ := body.(map[string]any)
	s, _ := m[key].(string)
	return strings.Join(strings.Fields(s), " ")
}

// described is whether each page says what it is where a search engine
// shows it.
func (s Site) described() Point {
	p := Point{ID: "described", Title: "Describe each page in a sentence", Good: "Each page has a title and a description of its own", Where: "/",
		Why: "Under your page's name in the results stands its description. Without one a machine picks some words from the page, and a title that two pages share tells nobody which to open."}
	var bare, twice []string
	seen := map[string]string{}
	for _, name := range s.names() {
		body := s.Pages[name]
		t := strings.ToLower(text(body, "title"))
		if text(body, "description") == "" && text(body, "standfirst") == "" {
			bare = append(bare, name)
		}
		if was, ok := seen[t]; ok && t != "" {
			twice = append(twice, was+" and "+name)
		}
		seen[t] = name
	}
	p.Done = len(bare) == 0 && len(twice) == 0
	var said []string
	if len(bare) > 0 {
		said = append(said, "Without a description: "+some(bare)+".")
		p.Ask = "Write a description of one sentence for each page that has none, from what the page says"
	}
	if len(twice) > 0 {
		said = append(said, "With the same title: "+some(twice)+".")
		if p.Ask == "" {
			p.Ask = "Give each page a title of its own"
		}
	}
	p.Detail = strings.Join(said, " ")
	return p
}

var rePrice = lazyre.New(`(?i)[£$€¥₹₩₦₪₱฿₫₴₺]\s?\d|\d\s?[£€₹₺₫₴]|\b(?:usd|eur|gbp|npr|inr|aud|cad|chf|nzd|zar|rs\.?|kr\.?|zł|kč)\s?\d|\d\s?(?:usd|eur|gbp|npr|inr|aud|cad|chf|nzd|zar|kr|zł|kč)\b`)

// products is whether what is for sale can be shown by a shopping search,
// where there is anything for sale.
func (s Site) products() Point {
	if s.Listed+len(s.Unlisted) == 0 || s.host() == "" {
		return Point{}
	}
	p := Point{ID: "products", Title: "Give your products what shopping searches ask for", Done: len(s.Unlisted) == 0, Where: "#products",
		Good: "Every product has what shopping searches ask for",
		Why:  "Google and others show products free of charge to people who are looking to buy, and take only one that has a picture, a description, a price and its stock."}
	if !p.Done {
		var lack []string
		for i, u := range s.Unlisted {
			if i == 3 {
				lack = append(lack, fmt.Sprintf("and %d more", len(s.Unlisted)-3))
				break
			}
			lack = append(lack, u.Name+" lacks "+list(u.Lacks))
		}
		p.Detail = strings.Join(lack, "; ") + "."
	}
	if len(s.Unseen) > 0 {
		// Said to be what it is not is worse than left out: a jar of another
		// maker's goes out as the shop's own, and a used one as new.
		p.Done = false
		p.Detail = strings.TrimSpace(p.Detail + " Your products say " + list(s.Unseen) + ", and the listing they are taken from does not show it, so no search is told. Add it to that listing’s fields.")
	}
	return p
}

func (s Site) priced() Point {
	p := Point{ID: "priced", Title: "Show a price, or what it starts from", Good: "People can see what it costs", Where: "/",
		Why: "People who see no price suspect a high one and look at the next in line, and an assistant that is asked for “under £50” leaves you out. “From £35” is enough where each job differs.",
		Ask: "Where on the site should a price stand? Ask me what things cost and add it"}
	p.Done = s.Priced
	for _, body := range s.Pages {
		if has(body, func(t string) bool { return rePrice.MatchString(t) }) {
			p.Done = true
			break
		}
	}
	return p
}

func has(v any, is func(string) bool) bool {
	switch t := v.(type) {
	case string:
		return is(t)
	case map[string]any:
		for _, x := range t {
			if has(x, is) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if has(x, is) {
				return true
			}
		}
	}
	return false
}

func (s Site) mapped() Point {
	if s.Business != nil && s.Business.Reach == business.Online {
		return Point{}
	}
	return Point{ID: "map", Title: "Get on the map", Good: "Your listing on the map is linked", Done: s.Business != nil && s.Business.Map != "", Where: "#business",
		Why: "People who need somebody near them look on a map first. A Google Business Profile is free, and so is Bing Places, and both say who is near and open. Make yours there, then paste its address into your details, so that the two are known to belong together."}
}

var reNumber = lazyre.New(`\+?\d[\d ()./-]{7,20}\d`)

// alike is whether the pages give the telephone number that the details do.
func (s Site) alike() Point {
	if s.Business == nil || digits(s.Business.Phone) == "" {
		return Point{}
	}
	p := Point{ID: "alike", Title: "Give one telephone number everywhere", Good: "Your telephone number is the same everywhere", Where: "/",
		Why: "Somebody who finds two numbers rings neither, and a machine trusts neither.",
		Ask: "Find every telephone number on the pages and make it " + s.Business.Phone}
	mine := tail(s.Business.Phone)
	var other []string
	for _, name := range s.names() {
		if has(calls(s.Pages[name]), func(t string) bool { return tail(t) != mine }) {
			other = append(other, name)
		}
	}
	if p.Done = len(other) == 0; !p.Done {
		p.Detail = "Another number is on " + some(other) + "."
	}
	return p
}

// calls is the telephone numbers on a page: what a tel: link rings, and what
// stands after a word for a telephone. Any long number may be an order's or
// a charity's, and is left alone.
func calls(body any) []any {
	var out []any
	links(body, func(href string) {
		if n, ok := strings.CutPrefix(strings.ToLower(href), "tel:"); ok && len(digits(n)) >= 7 {
			out = append(out, n)
		}
	})
	has(body, func(t string) bool {
		low := strings.ToLower(t)
		for _, w := range []string{"phone", "telephone", "call us", "ring us", "tel.", "tel:"} {
			if at := strings.Index(low, w); at >= 0 && at+len(w) <= len(t) {
				rest := t[at+len(w):]
				if m := reNumber.FindString(rest[:min(len(rest), 60)]); len(digits(m)) >= 9 {
					out = append(out, m)
				}
			}
		}
		return false
	})
	return out
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// tail is the end of a number, which is the same with a country code before
// it and without.
func tail(s string) string {
	d := digits(s)
	return d[max(0, len(d)-8):]
}

// shown is whether the details are on a page, once there are any.
func (s Site) shown() Point {
	if s.Business == nil || len(s.Business.Missing()) > 0 {
		return Point{}
	}
	p := Point{ID: "shown", Title: "Show your details on a page", Good: "Your details stand on a page", Where: "/sections",
		Why: "You have written them down, and no page shows them. The section “business” does, and changes when they do.",
		Ask: "Add a business section to the contact page, or to the first page if there is none"}
	for _, body := range s.Pages {
		for _, sec := range section.On(body) {
			p.Done = p.Done || sec.Kind == "business"
		}
	}
	return p
}

func (s Site) told() Point {
	return Point{ID: "told", Title: "Tell search engines when a page changes", Good: "Search engines are told when a page changes", Done: s.Told, Do: "tell",
		Why: "Bing and others that take part (IndexNow) then look within hours and not weeks. They are sent the addresses that changed and nothing else. Google does not take part, and reads your site map."}
}

// lent are addresses that belong to whoever hosts the site.
var lent = []string{".workers.dev", ".pages.dev", ".github.io", ".netlify.app", ".vercel.app", ".onrender.com", ".fly.dev"}

func (s Site) own() Point {
	h := s.host()
	if !s.open().Done {
		return Point{}
	}
	p := Point{ID: "own", Title: "Give it an address of its own", Good: "Its address is your own", Done: true, Where: "/online",
		Why: "People remember and trust yourname.com. An address lent to you by a host cannot be taken along, and what search engines learn about it is lost when you move."}
	for _, l := range lent {
		p.Done = p.Done && !strings.HasSuffix(h, l)
	}
	return p
}

func (s Site) names() []string {
	out := make([]string, 0, len(s.Pages))
	for n := range s.Pages {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// some is a few names, and how many more there are.
func some(names []string) string {
	if len(names) > 5 {
		return strings.Join(names[:5], ", ") + fmt.Sprintf(" and %d more", len(names)-5)
	}
	return list(names)
}

func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
