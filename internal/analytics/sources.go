// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"net/http"
	"sort"
	"strings"
)

// Where buyers came from.
//
// The list of referring sites says who sent the most lookers. What an owner
// pays for with their money and their evenings is buyers, and the two are
// often different. So the place a visitor first came from today is
// remembered beside the day's own mark for them, in memory, and when they
// book, write or go to pay it is counted for that place. The mark is
// forgotten with the day (package analytics): what is kept is a number.

// The places, as they are kept. A link of the owner's own is LinkSource and
// its name.
const (
	FromSearch     = "search"
	FromMaps       = "maps"
	FromAssistants = "assistants"
	FromSocial     = "social"
	FromLetters    = "letters"
	FromSites      = "sites"
	// FromNowhere said nothing: the address typed or kept, or an app that
	// does not say.
	FromNowhere = "direct"
	LinkSource  = "link:"
)

// SourceTitle is a place in words, for a screen and for a sentence: "maps",
// as in "came from maps".
func SourceTitle(source string) string {
	switch source {
	case FromSearch:
		return "search engines"
	case FromMaps:
		return "maps"
	case FromAssistants:
		return "AI assistants"
	case FromSocial:
		return "social media"
	case FromLetters:
		return "your letters"
	case FromSites:
		return "other sites"
	case FromNowhere:
		return "nowhere that says so"
	}
	return strings.TrimPrefix(source, LinkSource)
}

// placed says which kind of place a host is, by the end of its name.
var placed = []struct {
	kind  string
	hosts []string
}{
	// Before the search engines, whose names some of these end in.
	{FromMaps, []string{"maps.google.com", "maps.apple.com", "maps.app.goo.gl", "openstreetmap.org", "waze.com", "here.com", "mapquest.com", "tripadvisor.com", "yelp.com"}},
	{FromAssistants, []string{"chatgpt.com", "chat.openai.com", "openai.com", "claude.ai", "perplexity.ai", "gemini.google.com", "bard.google.com", "copilot.microsoft.com", "copilot.com",
		"chat.deepseek.com", "deepseek.com", "grok.com", "x.ai", "meta.ai", "chat.mistral.ai", "mistral.ai", "you.com", "poe.com", "notebooklm.google.com", "duck.ai"}},
	{FromLetters, []string{"mail.google.com", "outlook.live.com", "outlook.office.com", "outlook.office365.com", "mail.yahoo.com", "mail.proton.me", "webmail"}},
	{FromSearch, []string{"bing.com", "duckduckgo.com", "ecosia.org", "yahoo.com", "baidu.com", "naver.com", "startpage.com", "qwant.com", "search.brave.com", "kagi.com",
		"seznam.cz", "sogou.com", "daum.net", "marginalia-search.com", "mojeek.com", "swisscows.com"}},
	{FromSocial, []string{"facebook.com", "fb.com", "instagram.com", "t.co", "x.com", "twitter.com", "linkedin.com", "lnkd.in", "pinterest.com", "pin.it", "tiktok.com", "youtube.com", "youtu.be",
		"reddit.com", "threads.net", "threads.com", "bsky.app", "whatsapp.com", "wa.me", "t.me", "telegram.org", "nextdoor.com", "nextdoor.co.uk", "vk.com", "snapchat.com", "discord.com",
		"mastodon.social", "messenger.com", "quora.com", "weibo.com", "line.me"}},
}

// Source is the kind of place a request says it came from, and "" when it
// says nothing, or came from this site.
func Source(r *http.Request) string {
	from := strings.ToLower(referrer(r))
	if from == "" {
		return ""
	}
	return kindOf(from)
}

// kindOf is the kind of place a name in small letters stands for.
func kindOf(from string) string {
	switch from {
	case "letter", "newsletter", "email", "e-mail", "mail":
		return FromLetters
	case "meta", "fb", "ig", "an", "msg", "facebook_ads", "facebook-ads", "instagram_ads", "instagram-ads", "wa", "yt", "li":
		// What Meta's own tags and the usual habits call them. Said before
		// the assistants, one of which is meta.ai.
		return FromSocial
	case "com.google.android.googlequicksearchbox":
		return FromSearch
	case "google_business", "google-business", "gbp", "gmb", "googlemaps", "google-maps", "google_maps", "maps":
		return FromMaps
	}
	for _, p := range placed {
		for _, h := range p.hosts {
			// A campaign often gives the bare name, "facebook", and a site
			// its whole one, "m.facebook.com".
			if name, _, _ := strings.Cut(h, "."); from == h || strings.HasSuffix(from, "."+h) || strings.HasPrefix(from, h+":") || from == name && len(name) > 2 && name != "mail" && name != "chat" && name != "search" {
				return p.kind
			}
		}
	}
	// Google and Yandex have an address for every country.
	host := strings.TrimPrefix(from, "www.")
	for _, s := range []string{"google", "yandex"} {
		if host == s || strings.HasPrefix(host, s+".") {
			return FromSearch
		}
	}
	return FromSites
}

// Came remembers that whoever makes this request came by a link of the
// owner's own, and counts them for it once a day.
func (c *Counter) Came(r *http.Request, link string) {
	if !Human(r) || Prefetch(r) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	fill(&c.day)
	c.dirty = true
	link = clean(link)
	if _, known := c.day.Links[link]; !known && len(c.day.Links) >= MaxLinks {
		return
	}
	v := c.visitor(r)
	if c.came[link] == nil {
		c.came[link] = map[uint64]bool{}
	}
	if c.came[link][v] || len(c.came[link]) >= MaxVisitors {
		return
	}
	c.came[link][v] = true
	c.day.Links[link]++
	c.place(v, LinkSource+link)
}

// From is where the visitor making this request came from today, in a form
// that can be sent on with a payment: letters, digits and dashes.
func (c *Counter) From(r *http.Request) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	return c.fromOf(c.visitor(r))
}

func (c *Counter) fromOf(v uint64) string {
	if s := c.from[v]; s != "" {
		return s
	}
	return FromNowhere
}

// place gives a visitor the place they came from, the first that says one
// today. Called with the lock.
func (c *Counter) place(v uint64, source string) {
	was, known := c.from[v]
	if source == "" {
		source = FromNowhere
	}
	if known && (was != FromNowhere || source == FromNowhere) || !known && len(c.from) >= MaxVisitors {
		return
	}
	if known && c.acts(v) {
		// What they did is counted for where they came from when they did it,
		// and they are left beside it.
		return
	}
	if known {
		if c.day.Sources[was]--; c.day.Sources[was] <= 0 {
			delete(c.day.Sources, was)
		}
	}
	c.from[v] = source
	c.day.Sources[source]++
}

// The kinds of thing people do, and did for any that is worth money or an
// answer.
const (
	booked = "booked"
	wrote  = "wrote"
	paying = "paying"
	joined = "joined"
	did    = "did"
)

// kindsOf is what reaching a goal counts as.
func kindsOf(goal string) []string {
	switch {
	case strings.HasPrefix(goal, "booking:"):
		return []string{booked, did}
	case strings.HasPrefix(goal, "form:"):
		return []string{wrote, did}
	case strings.HasPrefix(goal, PayGoal):
		return []string{paying, did}
	case goal == "newsletter":
		return []string{joined}
	}
	return nil
}

// acted counts a goal for the place its visitor came from, people and not
// presses: somebody who opens four things to pay for them goes to pay once.
// Called with the lock.
func (c *Counter) acted(v uint64, goal string) {
	for _, kind := range kindsOf(goal) {
		if c.did[kind] == nil {
			c.did[kind] = map[uint64]bool{}
		}
		if c.did[kind][v] || len(c.did[kind]) >= MaxVisitors {
			continue
		}
		c.did[kind][v] = true
		if c.day.Acted[kind] == nil {
			c.day.Acted[kind] = map[string]int{}
		}
		c.day.Acted[kind][c.fromOf(v)]++
	}
}

// acts says that a visitor did something today.
func (c *Counter) acts(v uint64) bool {
	for _, who := range c.did {
		if who[v] {
			return true
		}
	}
	return false
}

// SourceRow is one place: how many came, and how many of them did each thing.
type SourceRow struct {
	Source, Title string
	Visitors      int
	// Booked, Wrote, Paying and Joined are the visitors who booked a time,
	// sent a form, went to pay, and joined the newsletter. Did is those who
	// did any of the first three, each once.
	Booked, Wrote, Paying, Joined, Did int
}

// PayGoal is what a visitor who goes to pay reaches, before the offer's name.
const PayGoal = "pay:"

// Sources adds days up by place, the most buyers first and then the most
// visitors.
func Sources(days []Day) []SourceRow {
	rows := map[string]*SourceRow{}
	of := func(source string) *SourceRow {
		if rows[source] == nil {
			rows[source] = &SourceRow{Source: source, Title: SourceTitle(source)}
		}
		return rows[source]
	}
	for _, d := range days {
		for s, n := range d.Sources {
			of(s).Visitors += n
		}
		for kind, by := range d.Acted {
			for s, n := range by {
				switch r := of(s); kind {
				case booked:
					r.Booked += n
				case wrote:
					r.Wrote += n
				case paying:
					r.Paying += n
				case joined:
					r.Joined += n
				case did:
					r.Did += n
				}
			}
		}
	}
	out := make([]SourceRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Did != b.Did {
			return a.Did > b.Did
		}
		if a.Visitors != b.Visitors {
			return a.Visitors > b.Visitors
		}
		return a.Source < b.Source
	})
	return out
}

// Enough is how many must have booked, written or gone to pay before a
// sentence is made of it: three of four is not three in four.
const Enough = 10

// Says is one sentence about where buyers come from, and "" when there are
// too few to say.
func Says(rows []SourceRow) string {
	did, seen := 0, 0
	var silent, top SourceRow
	for _, r := range rows {
		did += r.Did
		seen += r.Visitors
		switch {
		case r.Source == FromNowhere:
			silent = r
		case r.Did > top.Did:
			top = r
		}
	}
	if did < Enough {
		return ""
	}
	const apart = " A link of its own on each poster, card and profile tells you."
	if 2*silent.Did > did || top.Did == 0 {
		return "Most who booked, wrote or went to pay came without saying from where." + apart
	}
	if silent.Did >= top.Did {
		return "Of those who say where they came from, the most who booked, wrote or went to pay came from " + top.Title + "." + apart
	}
	says := share(top.Did, did) + " who booked, wrote or went to pay came from " + top.Title + "."
	// Few lookers and many buyers is the news worth having, from enough of
	// them that it is not luck.
	if top.Did >= Enough/2 && top.Visitors > 0 && top.Did*seen >= 2*did*top.Visitors {
		says += " They do so at least twice as often as visitors do on average."
	}
	return says
}

// share is a part of a whole as somebody would say it.
func share(n, of int) string {
	switch p := n * 100 / of; {
	case p >= 88:
		return "Nearly all"
	case p >= 70:
		return "Three in four"
	case p >= 60:
		return "Two in three"
	case p >= 45:
		return "Half of those"
	case p >= 29:
		return "One in three"
	case p >= 22:
		return "One in four"
	}
	return "The largest part"
}
