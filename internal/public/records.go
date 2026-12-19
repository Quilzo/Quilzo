// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/render"
)

// What a chatbot may read of the site's records.
//
// # The gap this closes
//
// A chatbot given a collection read every published record in it, and every
// field but those named for a person. The site shows records only through
// listings: a listing names the fields it shows and the records it keeps,
// and it is shown on a page, which may be for members or outside its
// publish window. So a visitor could ask a chatbot for a cost price or a
// supplier no page shows, a record no listing keeps, or a record only
// members can see.
//
// # Read as a visitor is shown them
//
// A chatbot reads a record only as the published site shows it to a visitor
// who is not signed in, worked out by the code that shows it:
//
//   - The pages are the ones a visitor can open now (pages, VisibleAt). No
//     page for members, none outside its publish window, and no block.
//   - A page that names a listing (listing.On) shows the rows the page
//     draws at its own address with no query (listing.Resolver.For), up to
//     the listing's number of rows. A page that stands for the listing's
//     records shows every record the listing keeps (render.DetailRows, as
//     the sitemap counts them), each at its own address. An events section
//     shows the events still to come, as the calendar keeps them. A posts
//     section shows every post, a page at a time.
//   - A listing keeps what its conditions keep with no parameter given. A
//     filter a visitor would have to type keeps nothing here. A listing of
//     what is still to come keeps it by the clock.
//   - A record is read with the fields of the listings that show it: the
//     rows they hand a page, so the union of their Fields, and every field
//     for a listing that names none. Fields named for a person are left out
//     after that whatever a listing says (assistant.ChunkRecords).
//
// A record with a page of its own is cited at that page, and any other
// record at the first page that lists it.
//
// What is left out: a record only a page for members, a parameter or a page
// whose window has not opened would show; a record at its own address when
// another record has the same key, which the address answers as ambiguous;
// and a record whose address is the name of another page, which is served
// there instead. A collection that no public page lists gives a chatbot
// nothing, and the owner is told so (Shown.Notes).

// Shown is what the published site shows a visitor who is not signed in of
// some record collections.
type Shown struct {
	// Records are each collection's records as the pages show them, in the
	// order the pages show them.
	Records map[string][]assistant.RecordText
	// Unshown says, for each collection that gives no records, why.
	Unshown map[string]string
}

// Passages are the records as a chatbot's passages, collection by
// collection in the order named.
func (s Shown) Passages(collections []string) []assistant.Passage {
	var out []assistant.Passage
	for _, c := range collections {
		out = append(out, assistant.ChunkRecords(c, s.Records[c])...)
	}
	return out
}

// Notes say, for the owner, which of the collections give a chatbot nothing
// and why, in the order named.
func (s Shown) Notes(collections []string) []string {
	var out []string
	for _, c := range collections {
		if why, ok := s.Unshown[c]; ok {
			out = append(out, why)
		}
	}
	return out
}

// How a page shows records.
type showKind string

const (
	// listedOn is a page naming a listing, in a section or its listings
	// field.
	listedOn showKind = "listed"
	// standsFor is a page with an address for each record (detail.go).
	standsFor showKind = "detail"
	// eventsOn is a page with an events section (events.go).
	eventsOn showKind = "events"
	// postsOn is a page with a posts section (posts.go).
	postsOn showKind = "posts"
)

// showing is one place a page shows the records of a listing.
type showing struct {
	page string
	kind showKind
	l    *listing.Listing
	// d is the detail route, for standsFor.
	d Detail
}

// showings is every place one of pages shows the records of one of the
// collections, in page order. events and blog are the listings site.events
// and site.blog name.
func showings(pages map[string]any, set *listing.Set, events, blog string, collections []string) []showing {
	if set == nil || len(collections) == 0 {
		return nil
	}
	want := map[string]bool{}
	for _, c := range collections {
		want[c] = true
	}
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []showing
	for _, name := range names {
		body := pages[name]
		add := func(kind showKind, of string, d Detail) {
			if l, ok := set.Get(of); ok && want[l.Collection] {
				out = append(out, showing{page: name, kind: kind, l: l, d: d})
			}
		}
		if d, ok := detailOf(body); ok && d.Declared() {
			add(standsFor, d.Listing, d)
		}
		for _, of := range listing.On(body) {
			add(listedOn, of, Detail{})
		}
		if events != "" && eventsSection(body) {
			add(eventsOn, events, Detail{})
		}
		if blog != "" && postsSection(body) {
			add(postsOn, blog, Detail{})
		}
	}
	return out
}

// shownRecord is one record as the pages show it, so far.
type shownRecord struct {
	collection, id string
	fields         map[string]any
	// own is its own page's address, and listed the first page listing it.
	own, listed string
}

// ShownRecords is what pages show a visitor who is not signed in of the
// records of some collections, through the listings lr declares. pages are
// the pages that visitor can open now: the site's own set, or VisibleAt
// over a published set. members are the names of the published pages for
// members only, which the site answers at their address with the way to
// sign in, so a record whose own address one of them takes is not shown
// there; any such page counts, whether or not members can sign in now,
// since saying less is the safe way to be wrong. events and blog are the
// listings site.events and site.blog name, empty for none.
func ShownRecords(pages map[string]any, members map[string]bool, lr *listing.Resolver, events, blog string, collections []string) Shown {
	out := Shown{Records: map[string][]assistant.RecordText{}, Unshown: map[string]string{}}
	var set *listing.Set
	if lr != nil {
		set = lr.Set
	}
	shows := showings(pages, set, events, blog, collections)
	byID := map[string]*shownRecord{}
	var order []*shownRecord
	take := func(sh showing, row listing.Row, own string) {
		id, _ := row["id"].(string)
		if id == "" {
			return
		}
		k := sh.l.Collection + "\x00" + id
		r, ok := byID[k]
		if !ok {
			r = &shownRecord{collection: sh.l.Collection, id: id, fields: map[string]any{}}
			byID[k] = r
			order = append(order, r)
		}
		for f, v := range row {
			if rowMeta(f, v) {
				continue
			}
			r.fields[f] = v
		}
		if own != "" && r.own == "" {
			r.own = own
		}
		if own == "" && r.listed == "" {
			r.listed = sh.page
		}
	}
	// What each page draws at its own address, resolved once a page.
	drawn := map[string]map[string]any{}
	lists := map[string]bool{}
	for _, sh := range shows {
		lists[sh.l.Collection] = true
		body := pages[sh.page]
		switch sh.kind {
		case listedOn:
			data, ok := drawn[sh.page]
			if !ok {
				// The page's listings as the page is drawn with them. A page
				// whose listings cannot be resolved is not drawn at all, so it
				// shows nothing.
				data, _ = lr.For(body, nil)
				drawn[sh.page] = data
			}
			entry, _ := data[sh.l.Name].(map[string]any)
			rows, _ := entry["rows"].([]any)
			for _, x := range rows {
				if row, ok := x.(map[string]any); ok {
					take(sh, listing.Row(row), "")
				}
			}
		case standsFor:
			for _, at := range recordAddresses(pages, members, lr, sh) {
				take(sh, at.row, at.addr)
			}
		case eventsOn:
			for _, row := range everyRow(lr, sh.l, listing.MaxRows) {
				// As the section and the calendar keep them: an event with a
				// time, and not over.
				if t, ok := readEventTimes(row); ok && !t.over() {
					take(sh, row, "")
				}
			}
		case postsOn:
			for _, row := range everyRow(lr, sh.l, 0) {
				// As the section lists them: a post with a title.
				if postView(row, recordLink{}) != nil {
					take(sh, row, "")
				}
			}
		}
	}
	for _, r := range order {
		page := r.own
		if page == "" {
			page = r.listed
		}
		out.Records[r.collection] = append(out.Records[r.collection],
			assistant.RecordText{ID: r.id, Fields: r.fields, Page: page})
	}
	for _, c := range collections {
		switch {
		case !lists[c]:
			out.Unshown[c] = fmt.Sprintf("%s is on no public page, so the chatbot answers nothing from it", c)
		case len(out.Records[c]) == 0:
			out.Unshown[c] = fmt.Sprintf("the public pages that list %s show none of its records now, "+
				"so the chatbot answers nothing from it", c)
		}
	}
	return out
}

// rowMeta says a row's field is what every row carries about its record
// (listing.project): its id, and when it was created and changed. Not
// something the record says, and the id is the record's name already.
func rowMeta(field string, v any) bool {
	switch field {
	case "id":
		return true
	case "created", "updated":
		_, stamp := v.(int64)
		return stamp
	}
	return false
}

// everyRow is every row a listing keeps with no parameter given, up to max
// (every one for 0).
func everyRow(lr *listing.Resolver, l *listing.Listing, max int) []listing.Row {
	idx, err := lr.Index.For(lr.Store, lr.At(), l.Collection)
	if err != nil {
		return nil
	}
	if max <= 0 {
		max = len(idx.Records) + 1
	}
	rows, _, err := listing.Every(l, idx, nil, max)
	if err != nil {
		return nil
	}
	return rows
}

// recordAt is a record at its own address.
type recordAt struct {
	row  listing.Row
	addr string
}

// recordAddresses is every record a page standing for records shows at its
// own address, as the detail route answers it. The route reads a page's
// name and a key from the first "/" of the address, so a page whose own
// name has one answers for no record. A key with a "/", "?" or "#" in it is
// linked by nothing here (recordLink.href). A key two records share is
// answered as ambiguous, and an address that is the name of a page is that
// page.
func recordAddresses(pages map[string]any, members map[string]bool, lr *listing.Resolver, sh showing) []recordAt {
	if strings.Contains(sh.page, "/") {
		return nil
	}
	keys, rows, err := render.DetailRows(render.Sources{Listings: lr}, sh.page, pages[sh.page], sh.d)
	if err != nil {
		return nil
	}
	shared := map[string]int{}
	for _, k := range keys {
		shared[k]++
	}
	var out []recordAt
	for i, k := range keys {
		if shared[k] > 1 || strings.ContainsAny(k, "/?#") {
			continue
		}
		if _, isPage := pages[sh.page+"/"+k]; isPage || members[sh.page+"/"+k] {
			continue
		}
		out = append(out, recordAt{row: rows[i], addr: sh.page + "/" + url.PathEscape(k)})
	}
	return out
}

// shownRecords is ShownRecords for this site: through its listings, given
// the pages a visitor can open now.
func (st *Site) shownRecords(pages map[string]any, collections []string) Shown {
	return ShownRecords(pages, st.memberNames(), st.Listings, st.Events, st.Blog, collections)
}

// memberNames are the names of the live pages for members only.
func (st *Site) memberNames() map[string]bool {
	live := st.Store.GetRef(st.ref())
	if live == "" {
		return nil
	}
	set, err := st.decoded(live)
	if err != nil {
		return nil
	}
	return set.members
}

// MemberNames are the names of the pages in a published set that are for
// members only.
func MemberNames(published map[string]any) map[string]bool {
	out := map[string]bool{}
	for name, body := range published {
		if membersOnly(body) {
			out[name] = true
		}
	}
	return out
}

// recordsKey names everything what a chatbot reads of the collections'
// records depends on, given the pages a visitor can open now and their
// hashes: the records' tree, the declared listings and which ones are the
// site's events and blog, the pages a visitor can open (a record's address
// that is a page's name is that page), the pages showing the records as
// they are now, and the minute when what is shown goes by the clock.
func (st *Site) recordsKey(pages map[string]any, hashes map[string]string, collections []string) string {
	h := sha256.New()
	if st.Listings == nil || st.Listings.Set == nil {
		return "no listings"
	}
	h.Write([]byte(st.Listings.At() + "\x00" + st.Events + "\x00" + st.Blog + "\x00"))
	decl, _ := json.Marshal(st.Listings.Set)
	h.Write(decl)
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	h.Write([]byte{1})
	for _, n := range names {
		h.Write([]byte(n + "\x00"))
	}
	timed := false
	for _, sh := range showings(pages, st.Listings.Set, st.Events, st.Blog, collections) {
		h.Write([]byte("\x02" + sh.page + "\x00" + hashes[sh.page] + "\x00" + string(sh.kind) + "\x00" + sh.l.Name))
		if sh.l.Timed() || sh.kind == eventsOn {
			timed = true
		}
	}
	if timed {
		// An event that is over goes from the events section and from a
		// listing of what is to come with nothing published.
		h.Write([]byte("\x03" + listing.Now()))
	}
	return hex.EncodeToString(h.Sum(nil))
}
