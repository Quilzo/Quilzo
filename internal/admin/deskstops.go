// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"maps"
	"net/url"
	"slices"

	publishgate "github.com/quilzo/quilzo/internal/gate"
)

// What keeps a web app from being published, said to one person.
//
// The checks are the ones every way of publishing asks (internal/gate), and
// each says its no to whoever runs a server: "1 field(s) carry a credential …
// index: hero.lead", "Give it another name: quilzo move OLD NEW". A person who
// had pasted a password with their opening hours read that on a screen with no
// way on but back. Here the screen says what it is before Publish is pressed,
// on which page, and leads there.

// stop is one of them: what is wrong, what to do, and where.
type stop struct {
	Title, Then string
	// Why are whole sentences, each one more of what is wrong.
	Why []string
	On  []stopOn
	// Help is what the check itself says, for somebody who helps.
	Help string
}

// stopOn is one place: in words, and the screen that mends it.
type stopOn struct{ Says, Mend, At string }

// deskStops is what is said of each check, by its name. lead is where it is
// mended, for a check that is not about the words of a page.
var deskStops = map[string]struct{ title, then, mend, lead string }{
	"personal data": {"A card number, or a password or key, is on your pages.",
		"Anybody who reads the page could use it. Take it out. If it is a password or a key, get a new one from where you got it.", "Take it out", ""},
	"image rights": {"The day until which you may show a picture is over.",
		"Take the picture off your pages, or write down the new day beside it.", "Open your pictures", "/media"},
	"media provenance": {"A page says that a person made all of it, and a picture on it says that a computer made it.",
		"Choose another picture there.", "Open the page", ""},
	"references": {"Something in a list leads to a page that is not there any more.",
		"Choose another page there, or leave it empty.", "Open your lists", "/records"},
	"addresses": {"A page has a name that the web app needs for itself, so nobody could open it.",
		"Make a page with another name, put the words in it, and take this one away.", "See your pages", "/"},
	"arrangement": {"A part of a page cannot be shown.",
		"It came from another program, or from a newer Quilzo. Take that part off the page.", "Open the page", ""},
	"expiry": {"A page would not be shown to anybody, because its last day is over.",
		"Take the page away, or make it again without a last day.", "See your pages", "/"},
	"navigation": {"The menu leads to a page that is not there.",
		"People who press it find nothing there. Take it out of the menu.", "Mend the menu", "/structure"},
}

// stopsFor is what keeps this draft from being published, and nil when
// nothing does that a person cannot press past. What only they know is asked
// beside the button, and is no stop; stale and broken are what comes after it
// in the order of the checks, the pages whose last day is over and the lines
// of a menu that lead nowhere.
func (s *Server) stopsFor(draft string, stale map[string]string, broken []string) *stop {
	if s.Desk == nil || draft == "" || s.ContentGates == nil {
		return nil
	}
	refused, _, err := s.ContentGates(draft)
	if err != nil {
		said, known := troubleSaid(err.Error())
		if !known {
			said = "Close Quilzo and open it again. If it says this again, make a copy under Backup, and ask somebody to look at it."
		}
		return &stop{Title: "Your pages could not be looked over, so they are not published.", Then: said, Help: err.Error()}
	}
	if refused == nil || refused.Check.Name == publishgate.Blanks {
		refused = nil
		if len(stale) > 0 {
			refused = &publishgate.Report{Check: publishgate.Check{Name: "expiry"}}
			for _, page := range slices.Sorted(maps.Keys(stale)) {
				refused.Findings = append(refused.Findings, publishgate.Finding{Page: page})
			}
		} else if len(broken) > 0 {
			refused = &publishgate.Report{Check: publishgate.Check{Name: "navigation"}, Findings: make([]publishgate.Finding, 1)}
		}
	}
	if refused == nil {
		return nil
	}
	w, known := deskStops[refused.Check.Name]
	if !known {
		return &stop{Title: "Something on your pages keeps them from being published.",
			Then: "Take away what you changed last, or ask somebody to look at it.", Help: refused.Error()}
	}
	out := &stop{Title: w.title, Then: w.then}
	if refused.Check.Name == "navigation" {
		out.Why = broken // which words of which menu
	}
	for _, f := range refused.Findings {
		on := stopOn{Mend: w.mend, At: w.lead}
		switch {
		case refused.Check.Name == "image rights":
			on.Says = f.Page
			on.At = "/media?find=" + url.QueryEscape(f.Page)
		case f.Page != "":
			on.Says = s.called(f.Page)
			if on.At == "" {
				on.At = "/change?page=" + url.QueryEscape(f.Page)
			}
		case on.At == "":
			continue
		}
		if !slices.Contains(out.On, on) {
			out.On = append(out.On, on)
		}
	}
	return out
}
