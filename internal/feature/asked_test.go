// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/section"
)

const groomer = "Dog grooming in Hexham, with a small shop of shampoos, brushes and treats. " +
	"People book a wash, a full groom or nail clipping and pay a deposit. Open Tuesday to Saturday."

// What a sentence asks for and the pages do not have is named, and nothing
// that was not asked for.
func TestWhatWasAskedForAndNotBuiltIsNamed(t *testing.T) {
	for said, want := range map[string]string{
		groomer: "bookings deposit shop hours",
		"A bakery in Leeds: sourdough and rye, open early, with a café upstairs": "hours",
		"We sell handmade candles for sale online":                               "shop",
		"A plumber. Opening hours are nine to five":                              "hours",
		"Customers can book online, by appointment":                              "bookings",
		"Closed on Mondays": "hours",
		"A dog groomer. I want people to book online, sell shampoos and brushes": "bookings shop",
		"Sell my soaps":                                   "shop",
		"My mum sells candles":                            "shop",
		"A farm. Customers buy eggs and honey":            "shop",
		"An agent who sells your home for you":            "",
		"A spa where friends buy gift vouchers":           "shop",
		"For people who want to sell their home":          "",
		"Letting agents, sellers and landlords":           "",
		"A second-hand bookshop with books on every wall": "",
		"An open-source tool, 3 people work on it":        "",
		"A coffee shop and a barber shop under one roof":  "",
		"We are open to ideas and love a good book":       "",
		"A comic book artist who writes about shops":      "",
		"हामी काठमाडौंमा कपाल काट्छौं":                    "",
		"": "",
	} {
		var got []string
		for _, w := range NotBuilt(said, nil) {
			got = append(got, w.Name)
			if w.What == "" || w.Do == "" || !strings.HasPrefix(w.At, "/") || !strings.Contains(NotBuiltNote(w), "once this is installed") {
				t.Errorf("%+v says nothing to press", w)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q asks for %q, want %q", said, got, want)
		}
	}
}

// Services are taken from a sentence only where they can be nothing else.
func TestServicesNamedInTheSentenceAreOnThePages(t *testing.T) {
	for said, want := range map[string]string{
		groomer: "Wash|Full groom|Nail clipping",
		"People book a wash and a full groom and leave happy":                       "Wash|Full groom",
		"We offer boiler repairs, bathroom fitting and emergency call-outs in Hull": "Boiler repairs|Bathroom fitting|Emergency call-outs",
		"Our services: MOT, tyres & exhausts":                                       "MOT|Tyres|Exhausts",
		"We do weddings, birthdays, and corporate events across Kent":               "Weddings|Birthdays|Corporate events",
		"Services are coupe, couleur et brushing":                                   "",
		"We offer free parking, wifi and a warm welcome":                            "",
		"Book a table":           "",
		"Book a table or a room": "",
		"We do everything you could want for the garden and more":                "",
		"We do a, b, c, d, e, f, g and h":                                        "",
		"We offer <b>washing</b> and [[drying]]":                                 "",
		"We do " + strings.Repeat("very ", 300) + "long things and short things": "",
		"": "",
	} {
		if got := strings.Join(ServicesNamed(said), "|"); got != want {
			t.Errorf("%.60q names %q, want %q", said, got, want)
		}
	}
	p, err := BuildSite(SiteBrief{Description: groomer, Name: "Muddy Paws", Kind: "business"}, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "your first service") || strings.Count(string(b), `"title":"Full groom"`) != 2 {
		t.Error("the pages ask for services the sentence named")
	}
	for _, what := range p.BlankWhats() {
		if len(section.Unfilled(map[string]any{"body": section.Mark(what)})) != 1 {
			t.Errorf("%q is not a blank somebody can fill in", what)
		}
	}
	p, err = BuildSite(SiteBrief{Description: "A plumber in York", Name: "Hart", Kind: "business"}, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(p.BlankWhats(), "\n"), "your first service") {
		t.Error("services nobody named are not asked for")
	}
}
