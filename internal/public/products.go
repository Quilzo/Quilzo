// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"maps"
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/etag"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
)

// Where the product lists are (internal/prodlist): the one Google reads, and
// the one ChatGPT's shopping reads.
const (
	ProductsPath     = "/products.xml"
	ProductLinesPath = "/products.jsonl"
)

// productList serves what the catalogue has, as the lists shopping searches
// fetch every day. The same rows as /catalogue.json, so nothing is public
// here that was not; and a product that lacks what they ask for is left out,
// which Get found tells its owner.
//
// Served once the site has an https address: every product in it is a link,
// and a list of links to nowhere is what gets a shop turned away.
func (st *Site) productList(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(st.BaseURL, "/")
	if st.Catalogue == "" || st.Listings == nil || st.Listings.Set == nil || !strings.HasPrefix(base, "https://") {
		http.NotFound(w, r)
		return
	}
	lines := r.URL.Path == ProductLinesPath
	var to []string
	if lines {
		if st.SellsTo != nil {
			to = st.SellsTo()
		}
		if len(to) == 0 {
			http.NotFound(w, r)
			return
		}
	}
	l, ok := st.Listings.Set.Get(st.Catalogue)
	if !ok {
		http.Error(w, "the configured catalogue listing does not exist", http.StatusInternalServerError)
		return
	}
	idx, err := st.Listings.Index.For(st.Listings.Store, st.Listings.At(), l.Collection)
	if err != nil {
		http.Error(w, "the catalogue could not be read", http.StatusInternalServerError)
		return
	}
	tag := `"` + st.timedTag(renderTag(st.Catalogue, st.dataTree(), []string{l.Collection},
		map[string]string{"list": r.URL.Path, "shop": st.Name, "base": base, "to": strings.Join(to, " ")}), []string{st.Catalogue}) + `"`
	h := w.Header()
	h.Set("ETag", tag)
	h.Set("Cache-Control", "public, max-age=0, must-revalidate")
	if etag.Matches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	rows, _, err := listing.Every(l, idx, nil, prodlist.Most)
	if err != nil {
		// A listing that needs to be told something, which nobody can here.
		http.Error(w, "the catalogue's listing cannot be read whole", http.StatusInternalServerError)
		return
	}
	items := make([]prodlist.Item, 0, len(rows))
	for _, row := range st.WithPages(st.Catalogue, rows) {
		if it, lacks := prodlist.Of(row, base, st.Name); len(lacks) == 0 {
			items = append(items, it)
		}
	}
	var out []byte
	kind := "application/xml; charset=utf-8"
	if lines {
		kind = "application/jsonl; charset=utf-8"
		out, err = prodlist.Lines(st.Name, base, to, items)
	} else {
		out, err = prodlist.XML(st.Name, base, items)
	}
	if err != nil {
		http.Error(w, "the list could not be written", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	// For the searches it is given to by address, and not a page to be found.
	h.Set("X-Robots-Tag", "noindex")
	st.tdmHeaders(w)
	_, _ = w.Write(out)
}

// WithPages gives each row of a listing the address of its own page where
// its record does not say one: the page that draws that listing's records,
// at the record's key. Rows are not changed but copied.
func (st *Site) WithPages(name string, rows []listing.Row) []listing.Row {
	links := st.linksFor(name)
	return withPages(rows, links.href)
}

// WithPages is the same from a set of pages, for whoever has no site.
func WithPages(pages map[string]any, name string, rows []listing.Row) []listing.Row {
	return withPages(rows, linksIn(pages, name).href)
}

func withPages(rows []listing.Row, href func(listing.Row) string) []listing.Row {
	out := make([]listing.Row, len(rows))
	for i, row := range rows {
		out[i] = row
		if s, _ := row["url"].(string); s != "" {
			continue
		}
		if at := href(row); at != "" {
			out[i] = maps.Clone(row)
			out[i]["url"] = at
		}
	}
	return out
}
