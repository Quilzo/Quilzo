// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"time"

	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/section"
)

// A sample is a beginning as somebody made it up had filled it in: what a
// person chooses between is the page they will have, and not a drawing of it.

// sampled is what one of them is called and says: each blank of its first
// page by the words that ask for it, and what is left empty for a picture.
type sampled struct {
	name     string
	says     map[string]string
	pictures []string
	goods    []sampleGood
}

// sampleGood is a thing that is for sale in one: its name, a few words, what
// it costs, with the sign of no country since its readers are in all of them,
// and its picture.
type sampleGood struct{ name, about, price, picture string }

// SampleGoods are the things for sale in the sample of a kind, as its pages
// show them.
func SampleGoods(kind string) []any {
	var out []any
	for _, g := range samples[kind].goods {
		row := map[string]any{"name": g.name, "summary": g.about, listing.PriceDisplay: g.price}
		if g.picture != "" {
			row["image"] = g.picture
		}
		out = append(out, row)
	}
	return out
}

var samples = map[string]sampled{
	"business": {name: "Green Gate Gardens", says: map[string]string{
		"a sentence on what you do and who it is for":         "We look after gardens, big and small, all year round.",
		"your first service":                                  "Mowing and hedges",
		"what your first service is, and who it is for":       "Every two weeks, from March to October.",
		"your second service":                                 "Planting",
		"what your second service is, and who it is for":      "Flowers and trees that like your soil.",
		"your third service":                                  "Winter care",
		"what your third service is, and who it is for":       "Leaves cleared and roses covered.",
		"what happens after somebody gets in touch":           "We come and look, and say what it costs.",
		"how the work is done, and how long it usually takes": "Most gardens take a morning.",
		"the area you cover":                                  "In town and ten miles around it.",
		"how you price your work":                             "By the hour, or one price for the whole garden.",
		"how far ahead you are booked":                        "Most weeks we can come within ten days.",
	}},
	"product": {name: "Moon Jump", says: map[string]string{
		"a sentence on what it does and who it is for":     "A small game about a fox who wants to touch the moon.",
		"the first thing it does":                          "Thirty skies",
		"why the first thing matters to somebody using it": "Each one is a new puzzle.",
		"the second thing it does":                         "Made for families",
		"why the second thing matters":                     "No adverts, and nothing to buy in it.",
		"the third thing it does":                          "Plays anywhere",
		"why the third thing matters":                      "On the train too, without the internet.",
		"who it is for":                                    "Everybody from five years on.",
		"what it costs, or that it is free":                "It is free.",
		"where data is kept and who can see it":            "On your own telephone, and nowhere else.",
		"the one thing to do to start":                     "Begin with the first sky.",
	}},
	"restaurant": {name: "Hill Bakery", goods: []sampleGood{
		{"Plum cake", "Plums from our own trees.", "3.20", ""},
		{"Country loaf", "Rye and wheat, baked for an hour.", "4.50", ""},
		{"Cinnamon buns", "Warm from eight o'clock.", "2.80", ""},
	}, says: map[string]string{
		"a sentence on the food and the place": "Bread, cakes and coffee, made here every morning.",
	}},
	"shop": {name: "Clay and Candle", goods: []sampleGood{
		{"Blue bowl", "For soup, or for apples.", "18.00", "/art/arches.jpg"},
		{"Evening candle", "Burns for forty hours.", "9.50", "/art/spheres.jpg"},
		{"Two small cups", "Turned by hand.", "24.00", "/art/blocks.jpg"},
	}, says: map[string]string{
		"a sentence on what you sell and who it is for": "Bowls, cups and candles for a calm table.",
	}},
	"portfolio": {name: "Anna makes pots", pictures: []string{"/art/arches.jpg", "/art/petals.jpg", "/art/blocks.jpg"}, says: map[string]string{
		"a sentence on the work you make": "Cups, bowls and vases, turned by hand.",
		"a piece of work":                 "Morning cups",
		"another piece":                   "The blue bowl",
		"a third piece":                   "Three vases",
	}},
	"community": {name: "The Village Choir", says: map[string]string{
		"a sentence on what you do and for whom": "We sing together every Tuesday, and everybody can come.",
		"something you do":                       "Evenings of song",
		"who that helps, and how":                "No notes to read, and tea in the break.",
		"something else you do":                  "Concerts",
		"who the second thing helps, and how":    "In summer on the green, in winter by candles.",
		"a third thing you do":                   "Songs for children",
		"who the third thing helps, and how":     "On Saturdays, with their grandparents.",
		"what happens next":                      "Come once and listen.",
		"how a new person is welcomed":           "Somebody saves you a chair.",
		"where and when you meet":                "In the hall, on Tuesdays at seven.",
	}},
	"event": {name: "Mia and Tom", says: map[string]string{
		"a sentence on what the event is and who it is for":      "We are getting married, and we would love to have you there.",
		"the date and the place, in a few words":                 "12 June, in the garden",
		"the main thing that happens":                            "The wedding",
		"why somebody would come for the main thing":             "At three, under the old apple tree.",
		"something else that happens":                            "Dinner",
		"why somebody would come for that":                       "Long tables, and something for everybody.",
		"a third thing that happens":                             "Dancing",
		"why somebody would come for the third":                  "Until the last one sits down.",
		"the venue and how to get there":                         "The garden behind the mill. A bus stops in front.",
		"what it costs, or that it is free":                      "Nothing. Bring yourselves.",
		"step-free access, seating and anything else people ask": "The garden is level, and there are chairs for all.",
	}},
}

// Sample is the whole of a beginning with its first page filled in like that.
func Sample(k SiteKind) (*Package, error) {
	s, ok := samples[k.Name]
	if !ok {
		return nil, fmt.Errorf("there is no sample of %s", k.Name)
	}
	p, err := BuildSite(SiteBrief{Kind: k.Name, Name: s.name, PagesOnly: true}, "", time.Time{})
	if err != nil {
		return nil, err
	}
	first := p.Pages[0].Body
	if len(s.pictures) > 0 {
		hang(first, s.pictures)
	}
	filled, _ := section.Fill(first, s.says)
	p.Pages[0].Body, _ = filled.(map[string]any)
	return p, nil
}

// hang puts pictures in the empty places of a page's galleries.
func hang(page map[string]any, pictures []string) {
	parts, _ := page["sections"].([]any)
	for _, part := range parts {
		m, _ := part.(map[string]any)
		g, _ := m["gallery"].(map[string]any)
		items, _ := g["items"].([]any)
		for i, it := range items {
			if m, _ := it.(map[string]any); m != nil && i < len(pictures) {
				m["image"], m["alt"] = pictures[i], m["caption"]
			}
		}
	}
}
