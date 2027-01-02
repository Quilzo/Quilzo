// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"strings"
	"time"
)

// PlainLines is what a package adds, for one person who makes their own web
// app: the same things the card says (MakeCard), without the names the store
// keeps them under. What asks somebody for something still says what it asks
// for and how long that is kept, because it is that person's to answer for.
func (p *Package) PlainLines() []string {
	var out []string
	said := func(name, label string) string {
		if label != "" {
			return label
		}
		return strings.NewReplacer("-", " ", "_", " ").Replace(name)
	}
	for _, c := range p.Collections {
		line := fmt.Sprintf("A list, “%s”", said(c.Name, ""))
		for _, t := range p.Types {
			var has []string
			for _, f := range t.Fields {
				has = append(has, said(f.Name, f.Label))
			}
			if t.Name == c.Type && len(has) > 0 {
				line += ". Each one has " + joinAnd(has)
			}
		}
		out = append(out, line)
	}
	for _, f := range p.Forms {
		var asks []string
		for _, fl := range f.Fields {
			asks = append(asks, said(fl.Name, fl.Label))
		}
		out = append(out, fmt.Sprintf("A form, “%s”. It asks for %s. What people send is deleted after %d days",
			said(f.Name, f.Label), joinAnd(asks), int(f.Retention()/(24*time.Hour))))
	}
	add := func(lines ...Line) {
		for _, l := range lines {
			out = append(out, l.Text)
		}
	}
	app, _ := p.appLines()
	add(app...)
	if p.Bookings != nil {
		add(bookingsLine(p.Bookings))
	}
	for _, pg := range p.Pages {
		title, _ := pg.Body["title"].(string)
		who := "for everybody"
		if members, _ := pg.Body["members_only"].(bool); members {
			who = "for people who signed in"
		}
		line := fmt.Sprintf("A page, “%s”, %s", said(pg.Name, title), who)
		if signsUp(pg.Body) {
			line += ". People can leave their email address on it for your newsletter"
		}
		out = append(out, line)
	}
	for _, m := range p.Menus {
		if len(m.Items) > 0 {
			out = append(out, "In the menu: "+menuLabels(m))
		}
	}
	if p.Events != "" {
		add(eventsLine(p))
	}
	if p.Blog != "" {
		add(blogLine(p))
	}
	if p.Shop != "" {
		add(sellsPlain(p)...)
	}
	for _, r := range p.Records {
		add(recordsLine(r))
	}
	// What leaves the computer, answers people or works by itself is told in
	// full, whoever reads it.
	card := p.MakeCard()
	add(card.Sends...)
	add(card.Chatbots...)
	add(card.Agents...)
	add(card.Roles...)
	return out
}

// NeedsAnswers is whether some of a package is nothing without somebody at the
// other end: a form, a booking, an account, a chatbot, or work by itself.
func (p *Package) NeedsAnswers() bool {
	signs := false
	for _, pg := range p.Pages {
		members, _ := pg.Body["members_only"].(bool)
		signs = signs || members || signsUp(pg.Body)
	}
	return signs || p.Bookings != nil || p.Accounts != "" ||
		len(p.Forms)+len(p.AppData)+len(p.Chatbots)+len(p.Agents)+len(p.Webhooks)+len(p.Roles) > 0
}
