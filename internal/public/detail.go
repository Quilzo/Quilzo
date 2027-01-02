// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/etag"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/spend"
	"github.com/quilzo/quilzo/internal/tmpl"
	"github.com/quilzo/quilzo/internal/ucp"
)

// A page for one record, so a product has a URL.
//
// # The gap this closes
//
// Records were reachable only through a listing embedded in a page. That is
// enough for a feed and useless for a shop: a product nobody can link to
// cannot be shared, cannot be the target of a search result, cannot be what a
// shopping agent points a buyer at, and cannot carry its own metadata. The
// catalogue feed said a thing was for sale and there was nowhere to send
// anybody.
//
// # Why the detail reads through a listing rather than the collection
//
// The obvious implementation looks up the record by id and renders it, and it
// leaks. A listing carries a field allow-list — the shop's catalogue excludes
// the SKU deliberately — and a detail route that read the collection directly
// would be a second answer to "what of this record is public", written by
// somebody who was thinking about templates rather than about disclosure.
//
// So a detail page names a listing, and the record is fetched through it. The
// allow-list, the parameters and the conditions are the ones already declared.
// The consequences fall out rather than being implemented: a record the listing
// filters out has no page, so an unpublished or out-of-scope product cannot be
// reached by guessing its URL, and the fields on the page are exactly the
// fields in the feed.
//
// # Why the key is declared and not the record id
//
// A URL built from a 32-character random id is not a URL anybody types, links
// or reads, and it makes the address of a thing an implementation detail of
// where it was stored. The page names which field is the key — "slug" for the
// shop — and the lookup matches on it.
//
// Two records sharing a key is a conflict, not a race: it is answered as
// ambiguous rather than by picking the first, because picking is a decision
// made by whatever order the index happened to return and nobody reviewed it.

// Detail and DetailOf now live in internal/render, because the exporter needs
// the same answer and got a different one — see the note there. Aliased rather
// than re-declared so this file still reads as the place the route is served.
type Detail = render.Detail

func detailOf(body any) (Detail, bool) { return render.DetailOf(body) }

// findRecord returns the one record a detail URL names, through the listing
// the page declares. The lookup itself is listing.Resolver.Record, shared with
// the admin's preview so the two cannot disagree about what is visible.
func (st *Site) findRecord(d Detail, key string, args map[string]string) (
	listing.Row, error) {

	if !d.Declared() {
		return nil, fmt.Errorf(
			"this page declares a detail route with %s missing, so it cannot "+
				"answer for any record", missingHalf(d))
	}
	if st.Listings == nil || st.Listings.Set == nil {
		return nil, fmt.Errorf("no listings are declared")
	}
	return st.Listings.Record(d.Listing, d.Key, key, args)
}

// matchOne is listing.MatchOne, named here for the tests beside the route.
func matchOne(rows []listing.Row, field, want string) (listing.Row, error) {
	return listing.MatchOne(rows, field, want)
}

func missingHalf(d Detail) string {
	switch {
	case d.Listing == "":
		return "the listing it reads through"
	case d.Key == "":
		return "the field that appears in the URL"
	}
	return "nothing"
}

// errNoRecord is listing.ErrNoRecord: absent and excluded answer the same.
var errNoRecord = listing.ErrNoRecord

// detailRoute answers a URL of the form /page/key when the page declares one.
//
// Returns false when this is not a detail request, so the caller falls through
// to the ordinary page lookup and a two-segment path that is simply not a page
// still 404s the way it always did.
func (st *Site) detailRoute(w http.ResponseWriter, r *http.Request,
	pages map[string]any, path string) bool {

	base, key, ok := strings.Cut(path, "/")
	if !ok || base == "" || key == "" || strings.Contains(key, "/") {
		return false
	}
	body, exists := pages[base]
	if !exists {
		return false
	}
	d, declared := detailOf(body)
	if !declared {
		return false
	}

	args := firstOf(r.URL.Query())
	theirs := st.ownTabs(w, r)
	// A form that was not taken, to be shown again on this page.
	again, onIt := formBack(r), false
	draw := func() (string, string, error) {
		row, err := st.findRecord(d, key, args)
		if err != nil {
			return "", "", err
		}
		html, stamps, err := st.drawDetail(r, base, body, row, args)
		if err != nil {
			return "", "", err
		}
		if again != nil {
			html, onIt = again.into(html)
		}
		html = st.native(r, saysPage(html, path), r.URL.Path, theirs)
		html = st.annotateTools(InItsWords(html))
		return html, st.drawnTag(html, stamps), nil
	}
	h := w.Header()
	// Whoever asks in the same second is given the same drawing, unless
	// something on it is drawn for one visitor, as page decides it.
	shared := r.URL.RawQuery == "" && r.Header.Get(CopyHeader) == "" && again == nil
	control := "no-cache"
	switch {
	case len(appOn(body)) > 0 && st.memberDataOn(), len(bookingsOnPage(body)) > 0 && st.bookingsOn():
		shared, control = false, "no-store"
	case len(st.asksOn(base, body, st.runnableScripts())) > 0:
		shared, control = false, "private, no-cache"
		h.Add("Vary", "Cookie")
		h.Add("Vary", "Sec-GPC")
	case theirs:
		shared, control = false, "private, no-cache"
	}
	var html, tag string
	var err error
	if shared {
		from := st.timedTag(renderTag(st.hashOf(base), st.dataTree(), []string{d.Listing}, nil),
			append(st.readsListings(body), d.Listing))
		if st.BuyTag != nil {
			from += "-" + st.BuyTag()
		}
		html, tag, err = st.drawings.get(r.URL.Path+"\x00"+from, draw)
	} else {
		html, tag, err = draw()
	}
	if again != nil && (err != nil || !onIt) {
		st.formAlone(w, r, again)
		return true
	}
	if err == errNoRecord {
		// The record's Markdown copy, when KEY.md is not a record's own key:
		// a page of its own has one, as every page does. Answered 404, an
		// agent that followed a listing's link to the copy found nothing.
		if slug, isCopy := strings.CutSuffix(key, ".md"); isCopy && slug != "" {
			if row, err := st.findRecord(d, slug, args); err == nil {
				st.recordMarkdown(w, base, slug, d, row)
				return true
			}
		}
		st.notFound(w, r)
		return true
	}
	if err != nil {
		// A declaration that cannot work is the operator's problem and is
		// said out loud, because a misconfigured detail route that 404s looks
		// exactly like a record that is not there. A value in the address
		// the listing refuses is the visitor's: see unassembled.
		problem := err.Error()
		if errors.Is(err, errTemplate) {
			problem = "template error"
		}
		st.unassembled(w, err, problem)
		return true
	}
	st.languageOf(base, base, nil).announce(h)
	if again != nil {
		control = "no-store"
	} else {
		h.Set("ETag", tag)
	}
	h.Set("Cache-Control", control)
	if control != "no-store" && etag.Matches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(html)))
	if again != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
	}
	_, _ = io.WriteString(w, html)
	return true
}

// hashOf is the hash of a page's content as published, or nothing.
func (st *Site) hashOf(name string) string {
	_, tree, err := st.pages()
	if err != nil {
		return ""
	}
	return tree[name]
}

// drawDetail is a detail page drawn with the record in scope, and the form
// stamps in it.
//
// The record lands under "record", beside "page". Merging it into the page's
// own fields was the alternative and is worse: a record with a "title" would
// silently replace the page's, and which one a template got would depend on
// what somebody named a product field. Two names, no collision, and a template
// says which it means.
func (st *Site) drawDetail(r *http.Request, name string, body any, row listing.Row,
	args map[string]string) (string, []string, error) {

	src, stamps := stampsIn(st.sourcesFor(r))
	ctx, err := src.For(name, body, args)
	if err != nil {
		return "", nil, err
	}
	st.sources().WithRecord(ctx, map[string]any(row))
	d, _ := detailOf(body)
	event := st.Events != "" && d.Listing == st.Events
	post := !event && st.Blog != "" && d.Listing == st.Blog
	if rec, ok := ctx["record"].(map[string]any); ok {
		if !event && !post {
			shareProduct(ctx["page"], rec)
		}
		switch {
		case event:
			// When and where, as the page shows them and a calendar takes
			// them.
			if v := st.eventView(row); v != nil {
				rec["event"] = v
			}
		case post:
			// When it went out and who wrote it, as the page says them; and
			// to whoever shares it, an article. The page is this request's
			// own copy, so saying so changes nothing anybody else reads.
			if v := postView(row, st.linksFor(st.Blog)); v != nil {
				st.aroundPost(v, row)
				rec["post"] = v
				if pg, ok := ctx["page"].(map[string]any); ok && pg["og_type"] == nil {
					pg["og_type"] = "article"
				}
			}
		}
	}

	_, layout, err := st.Layouts.For(body)
	if err != nil {
		return "", nil, err
	}
	out, err := tmpl.Render(layout, ctx)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errTemplate, err)
	}
	// The same head injection every page gets, so a detail page carries the
	// manifest link, the catalogue pointer and the provenance marking. A
	// legal marking present on the shop page and missing from the product
	// page is a marking that is missing where the product actually is.
	//
	// At the record's own address: its canonical link and its Markdown copy
	// named the page it is drawn with, so every post said it was a copy of
	// /post, and the copy offered an agent was /post.md, which is empty.
	key, _ := row[d.Key].(string)
	out = st.injectHeadAt(out, name, key, "", body)
	// In the language of the page it is drawn with. Without links to other
	// languages: those name the page, not this record.
	out = st.languageOf(name, name, nil).in(out)
	// The structured data, injected like the rest of the head so it cannot be
	// missing from the one template nobody checked.
	ld := productLD(st.WithPages(d.Listing, []listing.Row{row})[0], st.seller(), st.BaseURL)
	if event {
		// An event, not a product: a record with a name read through the
		// events listing is somewhere to be, not something to buy.
		ld = st.eventLD(row)
	} else if post {
		ld = st.postLD(row)
	}
	if ld != "" {
		out = insertBeforeHead(out, ld)
	}
	return out, *stamps, nil
}

// productLD renders a record as schema.org structured data.
//
// # Why this is on the detail page and not the listing
//
// The catalogue feed is what a shopping agent reads once it knows this site
// exists. Structured data on the page is how it finds out — a crawler, a
// shopping surface and an agent arriving from a search result all read the
// page, and a product page with no machine-readable price is a product that
// exists only for people who were already looking at it.
//
// # Emitted from the same row the page renders
//
// Not from the record, from the row the listing returned. So the field
// allow-list applies to the structured data exactly as it applies to the
// visible page, and there is no second path by which the SKU reaches a
// crawler. Two renderers reading different sources is how a page says one
// price and its metadata says another.
//
// # Only what is actually known
//
// Fields absent from the row are absent from the output rather than emitted
// empty. A JSON-LD block asserting an empty brand is a claim that this shop
// has no brand, and structured data is read by machines that do not apply
// charity to blank strings.
func productLD(row listing.Row, shop prodlist.Shop, base string) string {
	str := func(k string) string { v, _ := row[k].(string); return v }

	name := str("name")
	if name == "" {
		return ""
	}
	doc := map[string]any{
		"@context": "https://schema.org",
		"@type":    "Product",
		"name":     name,
	}
	// Only fields the row actually carries. There is no sku here and there
	// cannot be: it is not on the listing's allow-list, so it never reached
	// this row, which is the point of rendering from the row rather than from
	// the record.
	for key, field := range map[string]string{
		"description": "description",
		"material":    "material",
	} {
		if v := str(field); v != "" {
			doc[key] = v
		}
	}
	if doc["description"] == nil && strings.TrimSpace(str("summary")) != "" {
		doc["description"] = str("summary")
	}
	// Whose make it is, its number and that it was used, as the lists for
	// shopping searches say them, and only where somebody did: the shop's name
	// stood here as the maker of everything in it.
	brand, mpn, condition := shop.Said(row)
	if brand != "" {
		doc["brand"] = map[string]any{"@type": "Brand", "name": brand}
	}
	if mpn != "" {
		doc["mpn"] = mpn
	}
	condition = map[string]string{"new": "NewCondition", "used": "UsedCondition", "refurbished": "RefurbishedCondition"}[condition]
	// Its picture and its address, read as every list of products reads them.
	// A shopping result is a picture and a price: without the first there is
	// none, and no product page here had said which picture was its own.
	if p, bad := ucp.FromRow(row, base); bad == "" {
		if len(p.Media) > 0 {
			doc["image"] = p.Media[0].URL
		}
		if p.URL != "" {
			doc["url"] = p.URL
		}
	}
	if g := prodlist.GTIN(str("gtin")); prodlist.ValidGTIN(g) {
		doc["gtin"] = g
	}

	// The offer. Price is the number, not the written-out string: a consumer
	// of structured data has to compare it, and "£24.00" is not a number in
	// any locale's arithmetic.
	//
	// In the currency's own minor unit, and its code as the Buy button and
	// the catalogue feed read it. Every price was divided by a hundred, so a
	// yen product sold at ¥1500 told crawlers it cost 15.00 and a dinar
	// price came out ten times too large, and "eur" went out as no ISO 4217
	// code at all.
	if minor, ok := numberOf(row["price"]); ok {
		currency := strings.ToUpper(strings.TrimSpace(str("currency")))
		places := spend.Decimals(currency)
		offer := map[string]any{
			"@type":         "Offer",
			"price":         fmt.Sprintf("%.*f", places, minor/math.Pow10(places)),
			"priceCurrency": currency,
			"availability":  availabilityLD(str("availability")),
		}
		if condition != "" {
			offer["itemCondition"] = "https://schema.org/" + condition
		}
		doc["offers"] = offer
	}

	b, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	return `<script type="application/ld+json">` + string(b) + `</script>`
}

// availabilityLD maps the closed availability set onto schema.org's.
//
// A mapping rather than passing the token through, because "made_to_order" is
// this shop's word. Google reads the page and the list for shopping searches
// beside each other, and turns a product away where they differ: in stock is
// what it calls a thing that is ordered now and made then. Pre-order, which
// stood here, is for what is not released yet, and it asks for the day; its
// list of words has none for made to order. An unknown token maps to
// nothing at all rather than to InStock: guessing in the available direction
// is how a sold-out product stays listed as buyable.
func availabilityLD(v string) string {
	switch v {
	case "in_stock", "low_stock", "made_to_order":
		return "https://schema.org/InStock"
	case "sold_out":
		return "https://schema.org/OutOfStock"
	}
	return ""
}

// numberOf reads a JSON number however it decoded.
func numberOf(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	}
	return 0, false
}

// recordURL is the address of one record's page on this site, as the
// sitemap lists it; "" when the site has no address.
func (st *Site) recordURL(name, key string) string {
	base := strings.TrimSuffix(st.BaseURL, "/")
	if strings.TrimSpace(base) == "" {
		return ""
	}
	return base + "/" + name + "/" + url.PathEscape(key)
}

// recordEntries is a sitemap entry for each record a page stands for, at
// its own address, up to max: every one its listing keeps, as the detail
// route would serve it. The listing is returned so the caller knows whether
// what it keeps depends on the clock.
func (st *Site) recordEntries(base, name string, body any, max int) ([]seo.Entry, *listing.Listing) {
	d, ok := detailOf(body)
	if !ok || !d.Declared() || max <= 0 || st.Listings == nil || st.Listings.Set == nil {
		return nil, nil
	}
	l, ok := st.Listings.Set.Get(d.Listing)
	if !ok {
		return nil, nil
	}
	idx, err := st.Listings.Index.For(st.Listings.Store, st.Listings.At(), l.Collection)
	if err != nil {
		return nil, l
	}
	rows, _, err := listing.Every(l, idx, nil, max)
	if err != nil {
		return nil, l
	}
	var out []seo.Entry
	for _, row := range rows {
		key, _ := row[d.Key].(string)
		if key == "" || strings.ContainsAny(key, "/?#") {
			continue
		}
		e := seo.Entry{Loc: base + "/" + name + "/" + url.PathEscape(key)}
		if n, ok := row["updated"].(int64); ok && n > 0 {
			e.LastMod = time.Unix(n, 0).UTC()
		}
		out = append(out, e)
	}
	return out, l
}
