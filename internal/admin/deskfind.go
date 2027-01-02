// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/find"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/site"
)

// The search of one person at their own computer. Somebody who types "price"
// or "telephone" wants to do something, so the first answer is the place where
// it is done, called by what is done there; their own pages and pictures
// follow. Nothing of the server is found: `cell.vsock` was the first answer to
// "help".

// deskPlace is somewhere something is done.
type deskPlace struct {
	// Does is what somebody does there, and Says how, in a sentence.
	Does, Says string
	// Path is where, and Key the entry of the menu it belongs to, for a place
	// that is not always there.
	Path, Key string
	// Page is whether it is done on a page: the one that has the word is
	// opened then.
	Page bool
	// Words are what people call it, several words for one thing joined by a
	// hyphen. Verbs are what they want to do with any of them, and say less.
	Words, Verbs string
	// Outside is for help, which opens in the browser.
	Outside bool
}

// deskFinds is every such place.
var deskFinds = []deskPlace{
	{Does: "Get help", Says: "The manual, in your browser. It needs the internet.", Path: deskHelp(""), Outside: true,
		Words: "help manual instruction instructions guide support question questions problem stuck explain tutorial", Verbs: "how learn understand"},
	{Does: "Change the words", Says: "Press any words on the page and write.", Path: "/change", Key: "change", Page: true,
		Words: "text words word sentence sentences spelling mistake typo title heading headline table about about-us paragraph writing offer discount news question-and-answer",
		Verbs: "write edit change correct wrong rewrite update type fix"},
	{Does: "Change a price, your opening hours or your address", Says: "Your card has them: written once, they are on every page.", Path: cardAt, Key: "found",
		Words: "price prices price-list cost costs telephone phone phone-number telephone-number number mobile address street opening-hours opening-times open-hours hours times opening closed closing open holiday holidays menu-card dish dishes food cake cakes email email-address mail-address card your-card",
		Verbs: "write edit change correct wrong update add"},
	{Does: "Change a picture", Says: "Press the picture on the page and choose another.", Path: "/change", Key: "change", Page: true,
		Words: "picture pictures photo photos photograph photographs image images background-picture", Verbs: "change swap replace"},
	{Does: "Put pictures and files in", Says: "Your photographs, your logo, a price list to download.", Path: "/media", Key: "media",
		Words: "logo file files pdf document documents video film videos upload gallery album download add-a-picture add-a-photo add-picture add-photo my-pictures my-photos", Verbs: "add put insert upload picture pictures photo photos image images"},
	{Does: "Take the last change back", Says: "Press Undo above the page. It takes back one change after the other.", Path: "/change?page=index", Key: "change",
		Words: "undo take-back put-back ctrl-z oops", Verbs: "back wrong mistake"},
	{Does: "Go back to an earlier day", Says: "Everything as it was before, whole.", Path: "/history", Key: "history",
		Words: "go-back history earlier yesterday version versions old-version older last-week before restore lost recover rescue", Verbs: "undo back"},
	{Does: "Choose colours and a look", Says: "See your own page in other colours, other letters and another look.", Path: "/design", Key: "design",
		Words: "colour colours color colors look looks design theme style styles font fonts letter letters lettering bold bigger-letters typeface dark light dark-mode background beautiful pretty red blue green pink yellow icons corners motion animation", Verbs: "change"},
	{Does: "Put it online", Says: "So that other people can open it, on your own free account.", Path: "/online", Key: "online",
		Words: "online internet web world on-the-internet public website-address web-address domain url link hosting host cloudflare offline take-down live go-live share google search-engine publish publishing finish finished ready save saving release", Verbs: "put send show"},
	{Does: "Add a page, or take one away", Says: "Every page there is: make a new one, give it another name, or delete it.", Path: "/", Key: "pages",
		Words: "page pages new-page another-page add-page delete-page subpage", Verbs: "delete remove add new rename erase move take-away"},
	{Does: "Change the links at the top", Says: "Which pages the menu on your web app leads to, and in which order.", Path: "/structure", Key: "structure",
		Words: "menu menus link links navigation order top footer", Verbs: "move add delete"},
	{Does: "Read your messages", Says: "What people wrote to you with a form.", Path: "/forms", Key: "forms",
		Words: "message messages form forms contact-form inbox mail answer answers enquiry customer customers reply comment comments", Verbs: "read letter letters people write wrote sent"},
	{Does: "See your bookings", Says: "Who comes, and when.", Path: "/bookings", Key: "bookings",
		Words: "booking bookings appointment appointments reservation reservations calendar diary timetable guests schedule", Verbs: "cancel"},
	{Does: "See how many people came", Says: "How often your pages were opened, and which.", Path: "/analytics", Key: "analytics",
		Words: "visitor visitors visits statistics stats numbers how-many views clicks traffic counter", Verbs: "see count people many"},
	{Does: "Print a code people can scan", Says: "A square code for a poster, a card or a shop window.", Path: "/links", Key: "links",
		Words: "qr qr-code code codes poster flyer print printing sticker scan", Verbs: "print card"},
	{Does: "Take payments", Says: "A button on a page that people pay with.", Path: "/pay", Key: "pay",
		Words: "pay payment payments money sell selling buy shop checkout card cards credit-card stripe cash donation donations order orders", Verbs: "sell buy"},
	{Does: "Keep a copy safe", Says: "Everything in one file, for another disk or a new computer.", Path: "/transfer", Key: "transfer",
		Words: "backup back-up copy copies safe usb usb-stick stick disk new-computer another-computer old-computer export import", Verbs: "save keep move open restore"},
	{Does: "Give your web app another name", Says: "The name at the top of every page, and the clock where you are.", Path: "/settings", Key: "settings",
		Words: "name names settings setting clock time-zone timezone description options preferences title-of-the-web-app", Verbs: "rename change call"},
	{Does: "Connect an assistant", Says: "It writes and changes pages when you ask. Quilzo works without one too.", Path: "/models", Key: "models",
		Words: "assistant ai robot model key api-key chatbot artificial-intelligence", Verbs: "connect"},
	{Does: "Ask for changes", Says: "Say in your own words what should be different.", Path: "/assist", Key: "assist",
		Words: "ask chat tell say", Verbs: "change"},
	{Does: "Look at your lists", Says: "Many things of one kind: what you sell, your team, your events.", Path: "/records", Key: "records",
		Words: "list lists products items team spreadsheet excel csv catalogue", Verbs: "add"},
	{Does: "Make something else", Says: "Another web app in the place of this one. What is here stays under What people saw before.", Path: "/build", Key: "build",
		Words: "start-again start-over begin-again new-website new-web-app another-website something-new something-else template templates home start first-screen", Verbs: "make new begin"},
}

// What a word is worth: one that names the thing outweighs any that only says
// what to do with it, and two that belong together outweigh one.
const (
	findsTwo  = 7
	findsWord = 4
	findsLike = 3
	findsVerb = 1
)

// deskFound is what is shown first, which is as many as somebody reads.
const deskFound = 3

// placesFor are the places for what somebody typed, the likeliest first.
func placesFor(query string) []deskPlace {
	said := strings.Fields(search.FoldLetters(strings.ToLower(strings.Map(func(r rune) rune {
		if strings.ContainsRune("-.,;:!?\"“”()/'’", r) {
			return ' '
		}
		return r
	}, query))))
	type scored struct {
		place deskPlace
		n     int
	}
	var found []scored
	for _, p := range deskFinds {
		if n := worthFinding(said, p); n > 0 {
			found = append(found, scored{p, n})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return b.n - a.n })
	var out []deskPlace
	for _, f := range found[:min(len(found), deskFound)] {
		// One that only shares a verb with what was typed is not near beside
		// one that has the thing itself.
		if f.n >= findsLike || found[0].n < findsLike {
			out = append(out, f.place)
		}
	}
	return out
}

func worthFinding(said []string, p deskPlace) int {
	n := 0
	for _, word := range strings.Fields(p.Words) {
		parts := strings.Split(word, "-")
		if len(parts) > 1 {
			if together(said, parts) {
				n += findsTwo
			}
			continue
		}
		best := 0
		for _, w := range said {
			switch {
			case w == word:
				best = findsWord
			case feature.SoundsLike(w, word):
				best = max(best, findsLike)
			}
		}
		// "picture" and "pictures" are one word said twice.
		if best > 0 && n%findsTwo < findsWord {
			n += best
		}
	}
	for _, verb := range strings.Fields(p.Verbs) {
		if together(said, strings.Split(verb, "-")) {
			n += findsVerb
		}
	}
	return n
}

// together is whether those words stand in what was said, one after the other.
func together(said, parts []string) bool {
	for i := 0; i+len(parts) <= len(said); i++ {
		if slices.Equal(said[i:i+len(parts)], parts) {
			return true
		}
	}
	return false
}

// deskHit is one answer.
type deskHit struct {
	Does string `json:"label"`
	Says string `json:"-"`
	// In is its entry of the menu, by name and by key.
	In      string `json:"section"`
	Key     string `json:"-"`
	Path    string `json:"href"`
	Outside bool   `json:"outside,omitempty"`
}

// smallWords say nothing of what is looked for: what stands around it in a
// sentence, and what somebody wants to do with it.
var smallWords = strings.Fields("the an of my our your to in on at is are was it we do does did how what where when can who for and or with this that from " +
	"me us be not want would like need have has change edit write add delete remove make new put find show see page pages")

// thingsIn are the words of a query that name something.
func thingsIn(query string) []string {
	said := search.Tokenise(search.FoldLetters(query))
	things := slices.DeleteFunc(slices.Clone(said), func(w string) bool { return slices.Contains(smallWords, w) })
	if len(things) == 0 {
		things = said
	}
	return things[:min(len(things), 8)]
}

// pagesWith are the pages that have those words, the one with most of them
// first, each with what it says there.
func (s *Server) pagesWith(words []string) []deskHit {
	pages, err := site.PagesAt(s.Store, site.RefDraft)
	if err != nil || len(pages) == 0 {
		return nil
	}
	idx := search.Build(s.Store.GetRef(site.RefDraft), pages)
	var names []string
	has := map[string]int{}
	for _, w := range words {
		for _, r := range idx.Search(w, len(pages)) {
			if has[r.Page]++; has[r.Page] == 1 {
				names = append(names, r.Page)
			}
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return has[b] - has[a] })
	hits := make([]deskHit, len(names))
	for i, name := range names {
		hits[i] = deskHit{Does: s.called(name), Says: saidThere(pages[name], words), Key: "change", Path: "/change?page=" + url.QueryEscape(name)}
	}
	return hits
}

// saidThere is the line of a page that has most of those words. It reads each
// part of the page by itself, as the index does: as deep, and no deeper.
func saidThere(page any, words []string) string {
	var lines []string
	parts, _ := page.(map[string]any)
	for _, part := range slices.Sorted(maps.Keys(parts)) {
		lines = append(lines, search.Strings(parts[part])...)
	}
	best, most := "", 0
	for _, line := range lines {
		folded, n := search.FoldLetters(line), 0
		for _, w := range words {
			if strings.Contains(folded, w) {
				n++
			}
		}
		if n > most {
			best, most = line, n
		}
	}
	return plaintext.Clip(strings.Join(strings.Fields(reAnyBlank.ReplaceAllString(best, "$1")), " "), 110, "…")
}

// deskFind is what a word leads to: places, and then the person's own pages
// and pictures that have it.
func (s *Server) deskFind(p principal, query string) (places, pages, pictures []deskHit) {
	words := thingsIn(query)
	pages = s.pagesWith(words)
	if s.Media != nil && s.Media.Library != nil {
		if lib, err := s.Media.Library(); err == nil && lib != nil {
			files, _ := lib.List()
			var src find.Sources
			for _, f := range files {
				src.Media = append(src.Media, find.File{ID: f.ID, Alt: f.Alt})
			}
			for _, h := range find.Search(strings.Join(words, " "), src, 20) {
				pictures = append(pictures, deskHit{Does: h.Title, Says: "A picture of yours.", Key: "media", Path: h.Path})
			}
		}
	}
	shown := visibleTo(s, p)
	menuOf := func(key string) (string, bool) {
		i := slices.IndexFunc(shown, func(d destination) bool { return d.Key == key })
		if i < 0 {
			return "", false
		}
		return shown[i].Label, true
	}
	// A page called what was typed is what was meant: in a café the menu is a
	// page, before it is the links at the top.
	called := strings.Join(words, " ")
	if i := slices.IndexFunc(pages, func(h deskHit) bool { return search.FoldLetters(h.Does) == called }); i >= 0 {
		hit := pages[i]
		hit.Does, hit.Says = "Open “"+hit.Does+"”", "Your page. Press the words and pictures on it to change them."
		hit.In, _ = menuOf(hit.Key)
		places, pages = append(places, hit), slices.Delete(pages, i, i+1)
	}
	for _, hit := range s.soldAs(words) {
		hit.In, _ = menuOf(hit.Key)
		places = append(places, hit)
	}
	for _, pl := range placesFor(query) {
		in, there := menuOf(pl.Key)
		hit := deskHit{Does: pl.Does, Says: pl.Says, In: in, Key: pl.Key, Path: pl.Path, Outside: pl.Outside}
		switch {
		case pl.Key != "" && !there && s.nothingMade():
			hit = deskHit{Does: "Make your web app first", Says: "Then this can be done with it.", Key: deskBuild.Key, In: deskBuild.Label, Path: deskBuild.Path}
		case pl.Key != "" && !there:
			continue
		case pl.Page && len(places) > 0 && places[0].Key == pl.Key:
			continue
		case pl.Page && len(pages) > 0:
			hit.Does, hit.Path, hit.Says = "Change it on “"+pages[0].Does+"”", pages[0].Path, pl.Says
			if pages[0].Says != "" {
				hit.Says = "It says “" + pages[0].Says + "” there. Press it and write."
			}
			pages = pages[1:]
		case pl.Page:
			hit.Path = "/change?page=index"
		}
		if !slices.Contains(places, hit) {
			places = append(places, hit)
		}
	}
	return places, pages, pictures
}

// soldAs are the things for sale that are called so, those with the most of the
// words, and no more than a search shows first. What is asked of one may be its
// price or its photo, and both are on its line.
func (s *Server) soldAs(words []string) []deskHit {
	_, all, err := s.shopNow()
	if err != nil {
		return nil
	}
	var out []deskHit
	most := 0
	for _, g := range all {
		called, n := search.Tokenise(search.FoldLetters(g.Name)), 0
		for _, w := range words {
			if slices.Contains(called, w) {
				n++
			}
		}
		if n == 0 || n < most {
			continue
		}
		if n > most {
			most, out = n, nil
		}
		if len(out) < deskFound {
			out = append(out, deskHit{Does: strings.TrimSuffix(g.Name+", "+g.Shown(), ", "), Says: "You sell it. Its name, its price and its photo are on your card.", Key: "found",
				Path: cardAt + "?more=" + url.QueryEscape(g.ID) + "#thing-" + url.QueryEscape(g.ID)})
		}
	}
	return out
}

// handleDeskFind is the search of one person: the screen, and for the box that
// opens with Ctrl+K, the places alone.
func (s *Server) handleDeskFind(w http.ResponseWriter, r *http.Request, p principal) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	places, pages, pictures := s.deskFind(p, query)
	if r.URL.Query().Get("few") == "1" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(append([]deskHit{}, places...))
		return
	}
	s.render(w, r, "find.html", map[string]any{"Title": "Find", "Nav": "find", "Principal": p, "Query": query,
		"Places": places, "Pages": pages, "Pictures": pictures, "Help": deskHelp("")})
}
