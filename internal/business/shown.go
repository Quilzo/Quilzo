// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// twelve are the countries whose shop doors say 5:30 pm.
var twelve = []string{"US", "CA", "AU", "NZ", "PH", "IN"}

// Shown is the details as a page draws them. site is the site's name, and now
// decides which special days are still to come.
func (d Details) Shown(site string, now time.Time) map[string]any {
	out := map[string]any{"name": d.called(site)}
	if k, ok := kindOf(d.Kind); ok && d.Kind != "other" {
		out["kind"] = k.Label
	}
	if lines := d.lines(); len(lines) > 0 {
		var l []any
		for _, s := range lines {
			l = append(l, s)
		}
		out["address"] = l
	}
	for k, v := range map[string]string{"area": d.Area, "phone": d.Phone, "email": d.Email, "map": d.Map} {
		if v != "" {
			out[k] = v
		}
	}
	if d.Phone != "" {
		out["call"] = "tel:" + dialled(d.Phone)
	}
	if d.Owner != "" {
		out["owner"] = d.Owner
	}
	if d.Map == "" && d.Reach == Visit && d.Street != "" && d.Town != "" {
		// Asked for by address on a map the reader's own program chooses.
		out["map"] = "https://www.openstreetmap.org/search?" + url.Values{"query": {strings.Join(d.lines(), ", ")}}.Encode()
	}
	if w := d.week(); len(w) > 0 {
		out["week"] = w
	}
	if s := d.coming(now, 60*24*time.Hour); len(s) > 0 {
		out["special"] = s
	}
	var links []any
	for _, l := range d.Links {
		links = append(links, map[string]any{"label": nameOf(l), "href": l})
	}
	if links != nil {
		out["links"] = links
	}
	return out
}

// Text is the same as lines somebody could read aloud, for a page's plain
// copy, for llms.txt and for the assistant.
func (d Details) Text(site string, now time.Time) string {
	var b strings.Builder
	s := d.Shown(site, now)
	say := func(label, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%s: %s\n", label, v)
		}
	}
	str := func(k string) string { v, _ := s[k].(string); return v }
	say("Name", str("name"))
	say("Kind", str("kind"))
	say("Run by", d.Owner)
	say("Address", strings.Join(d.lines(), ", "))
	switch d.Reach {
	case Come:
		say("Comes to customers in", d.Area)
	case Online:
		say("Where", "online only")
	}
	say("Telephone", d.Phone)
	say("Email", d.Email)
	for _, k := range []string{"week", "special"} {
		rows, _ := s[k].([]any)
		for _, r := range rows {
			m := r.(map[string]any)
			say(m["days"].(string), m["hours"].(string))
		}
	}
	say("Map", d.Map)
	say("Also at", strings.Join(d.Links, ", "))
	return b.String()
}

func (d Details) called(site string) string {
	if d.Name != "" {
		return d.Name
	}
	return site
}

// Where is how a customer comes to it, in a line or two for a letter, and ""
// where there is nothing to say.
func (d Details) Where() string {
	switch d.Reach {
	case Visit:
		return strings.Join(d.lines(), ", ")
	case Come:
		return "We come to you."
	}
	return ""
}

// MapName is what somebody calls the place its listing is on.
func (d Details) MapName() string {
	u, err := url.Parse(d.Map)
	if err != nil || d.Map == "" {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	for part, name := range map[string]string{"google.": "Google", "g.page": "Google", "goo.gl": "Google", "bing.com": "Bing", "apple.com": "Apple Maps",
		"yelp.": "Yelp", "tripadvisor.": "Tripadvisor", "openstreetmap.org": "OpenStreetMap"} {
		if strings.Contains("."+h, "."+part) {
			return name
		}
	}
	return strings.TrimPrefix(h, "www.")
}

// lines is the address as it goes on a letter. One of somebody who goes to
// their customers is the town alone.
func (d Details) lines() []string {
	var out []string
	town := strings.TrimSpace(d.Town)
	switch d.Country {
	case "US", "CA", "AU": // Leeds, AL 35094
		if tail := strings.TrimSpace(d.Region + " " + d.Postcode); tail != "" {
			if town += ", "; d.Country == "AU" {
				town = d.Town + " "
			}
			town += tail
		}
		out = []string{d.Street, town}
	case "GB", "IE", "NZ", "IN", "ZA", "":
		out = []string{d.Street, town, d.Region, d.Postcode}
	default: // 10115 Berlin
		out = []string{d.Street, strings.TrimSpace(d.Postcode + " " + town), d.Region}
	}
	if d.Reach != Online {
		out = append(out, CountryName(d.Country))
	}
	return slices.DeleteFunc(out, func(s string) bool { return strings.Trim(s, " ,") == "" })
}

var days = [7]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// week is the days that are alike together, as people say them.
func (d Details) week() []any {
	if d.Hours == nil {
		return nil
	}
	var out []any
	for i := 0; i < 7; {
		j := i
		for j < 6 && d.Hours[j+1] == d.Hours[i] {
			j++
		}
		name := days[i]
		switch {
		case i == 0 && j == 6:
			name = "Every day"
		case j == i+1:
			name += " and " + days[j]
		case j > i:
			name += " to " + days[j]
		}
		out = append(out, map[string]any{"days": name, "hours": d.said(d.Hours[i])})
		i = j + 1
	}
	return out
}

// coming is the special days not yet over that begin within a time.
func (d Details) coming(now time.Time, within time.Duration) []any {
	var out []any
	today, far := now.Format(time.DateOnly), now.Add(within).Format(time.DateOnly)
	for _, s := range d.Special {
		if max(s.From, s.To) < today || s.From > far {
			continue
		}
		from, err := time.Parse(time.DateOnly, s.From)
		if err != nil {
			continue
		}
		when := from.Format("Monday 2 January")
		if to, err := time.Parse(time.DateOnly, s.To); err == nil {
			when = from.Format("2 January") + " to " + to.Format("2 January")
		}
		out = append(out, map[string]any{"days": when, "hours": d.said(s.Hours)})
	}
	return out
}

// Said is a day's hours as a shop's door says them, as a day of Week has them.
func (d Details) Said(h string) string { return d.said(h) }

// said is a day's hours as a shop's door says them.
func (d Details) said(h string) string {
	switch h {
	case "":
		return "Closed"
	case "00:00-24:00":
		return "Open all day"
	}
	var out []string
	for _, p := range strings.Split(h, ", ") {
		a, b, _ := strings.Cut(p, "-")
		if slices.Contains(twelve, d.Country) {
			a, b = pm(a), pm(b)
		}
		out = append(out, a+" to "+b)
	}
	return strings.Join(out, ", ")
}

// Clock is a time of day as a door in that country says it.
func Clock(t time.Time, country string) string {
	s := t.Format("15:04")
	if slices.Contains(twelve, country) {
		return pm(s)
	}
	return s
}

func pm(s string) string {
	at, ok := clock(s, true)
	if !ok {
		return s
	}
	h, m, half := at/60%24, at%60, "am"
	if h >= 12 {
		half = "pm"
	}
	if h %= 12; h == 0 {
		h = 12
	}
	if m == 0 {
		return fmt.Sprintf("%d %s", h, half)
	}
	return fmt.Sprintf("%d:%02d %s", h, m, half)
}

func dialled(phone string) string {
	return strings.Map(func(r rune) rune {
		if r == '+' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
}

// nameOf is what somebody calls the place a link goes to.
func nameOf(l string) string {
	u, err := url.Parse(l)
	if err != nil {
		return l
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	for part, name := range map[string]string{"instagram.com": "Instagram", "facebook.com": "Facebook", "tiktok.com": "TikTok",
		"youtube.com": "YouTube", "linkedin.com": "LinkedIn", "x.com": "X", "pinterest.com": "Pinterest", "tripadvisor.com": "Tripadvisor",
		"yelp.com": "Yelp", "etsy.com": "Etsy", "trustpilot.com": "Trustpilot", "bsky.app": "Bluesky", "wa.me": "WhatsApp"} {
		if host == part || strings.HasSuffix(host, "."+part) {
			return name
		}
	}
	return host
}

// LD is the details as schema.org has them, for the head of a page. base is
// the site's address. Without one there is no telling whose they are, so
// there is nothing to say.
func (d Details) LD(site, about, base string, now time.Time) string {
	name := d.called(site)
	base = strings.TrimRight(base, "/")
	if name == "" || base == "" {
		return ""
	}
	doc := map[string]any{"@context": "https://schema.org", "@type": "Organization", "@id": base + "/#business", "name": name, "url": base + "/"}
	set := func(k, v string) {
		if v != "" {
			doc[k] = v
		}
	}
	set("description", about)
	set("telephone", d.Phone)
	set("email", d.Email)
	if len(d.Links) > 0 {
		doc["sameAs"] = d.Links
	}
	if d.Reach == Online {
		if d.Kind == "shop" {
			doc["@type"] = "OnlineStore"
		}
	} else {
		if k, ok := kindOf(d.Kind); ok {
			doc["@type"] = k.Type
		}
		address := map[string]any{"@type": "PostalAddress"}
		for k, v := range map[string]string{"streetAddress": d.Street, "addressLocality": d.Town, "addressRegion": d.Region,
			"postalCode": d.Postcode, "addressCountry": d.Country} {
			if v != "" {
				address[k] = v
			}
		}
		if len(address) > 1 {
			doc["address"] = address
		}
		set("areaServed", d.Area)
		set("hasMap", d.Map)
		if h := d.openings(now); len(h) > 0 {
			doc["openingHoursSpecification"] = h
		}
	}
	b, err := json.Marshal(doc)
	if err != nil || strings.Contains(strings.ToLower(string(b)), "</script") {
		return ""
	}
	return `<script type="application/ld+json">` + string(b) + "</script>\n"
}

func (d Details) openings(now time.Time) []any {
	var out []any
	if d.Hours != nil {
		on := map[string][]string{}
		var order []string
		for i, h := range d.Hours {
			for _, p := range strings.Split(h, ", ") {
				if p == "" {
					continue
				}
				if on[p] == nil {
					order = append(order, p)
				}
				on[p] = append(on[p], days[i])
			}
		}
		for _, p := range order {
			a, b := opening(p)
			out = append(out, map[string]any{"@type": "OpeningHoursSpecification", "dayOfWeek": on[p], "opens": a, "closes": b})
		}
	}
	today := now.Format(time.DateOnly)
	for _, s := range d.Special {
		last := max(s.From, s.To)
		if last < today {
			continue
		}
		parts := strings.Split(s.Hours, ", ")
		for _, p := range parts {
			a, b := opening(p)
			out = append(out, map[string]any{"@type": "OpeningHoursSpecification", "validFrom": s.From, "validThrough": last, "opens": a, "closes": b})
		}
	}
	return out
}

// opening is one opening as Google reads it: closed is midnight to midnight,
// and a whole day ends at 23:59.
func opening(p string) (opens, closes string) {
	if p == "" {
		return "00:00", "00:00"
	}
	a, b, _ := strings.Cut(p, "-")
	if b == "24:00" {
		b = "23:59"
	}
	return a, b
}
