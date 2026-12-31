// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"html"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/business"
)

// The question box answers where, when and how much from what the business
// keeps, in a line, and only what a page it may read shows.
func TestTheQuestionBoxAnswersPlainQuestions(t *testing.T) {
	st := published(t, map[string]any{
		"index":   map[string]any{"title": "Muddy Paws", "intro": "Dog grooming in Hexham."},
		"contact": map[string]any{"title": "Contact", "sections": []any{map[string]any{"business": map[string]any{"title": "Find us"}}}},
		"book": map[string]any{"title": "Book", "sections": []any{
			map[string]any{"booking": map[string]any{"title": "Book a groom", "service": "full"}},
			map[string]any{"booking": map[string]any{"title": "Book a puppy", "service": "puppy"}},
			map[string]any{"booking": map[string]any{"title": "Book a wash", "service": "wash"}}}},
	})
	st.Name = "Muddy Paws"
	d := business.Details{Reach: business.Visit, Street: "4 Mill Lane", Town: "Hexham", Country: "GB",
		Hours: &business.Week{"", "09:00-17:00", "09:00-17:00", "09:00-17:00", "09:00-17:00", "10:00-16:00", ""}, Special: []business.Special{{From: "2027-01-01"}}}
	st.Business = func() (*business.Details, error) { return &d, nil }
	st.Zone = func() *time.Location { return time.UTC }
	st.Federation = &Federation{Now: func() time.Time { return time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC) }}
	book, err := booking.Open(t.TempDir() + "/bookings")
	if err != nil {
		t.Fatal(err)
	}
	setup := &booking.Setup{Zone: "Europe/London", Week: map[string][]booking.Span{"tue": {{From: "09:00", To: "17:00"}}}, Services: []booking.Service{
		{Name: "full", Title: "Full groom", Minutes: 90, Price: "£45", About: "Bath, clip and a tidy face"}, {Name: "puppy", Title: "Puppy groom", Minutes: 45, Price: "£25"},
		{Name: "wash", Title: "Wash", Minutes: 30}, {Name: "secret", Title: "Winter special", Minutes: 30, Price: "£99"}}}
	st.Bookings = &Bookings{Setup: func() (*booking.Setup, error) { return setup, nil }, Book: book}
	set := &assistant.Set{}
	asked := 0
	for _, a := range []assistant.Assistant{{Name: "help", Title: "Ask", Public: true, UseModel: true, Refusal: "This site does not say."},
		{Name: "narrow", Title: "Ask", Public: true, Pages: []string{"index"}, Refusal: "This site does not say."}} {
		if err := set.Put(a); err != nil {
			t.Fatal(err)
		}
	}
	unanswered := 0
	st.Assistants = &Assistants{Set: func() (*assistant.Set, error) { return set, nil },
		Model: func(assistant.Assistant) assistant.Model { asked++; return nil }, Unanswered: func(string, string) { unanswered++ }}

	for q, want := range map[string]string{
		"Where are you?":                  "We are at 4 Mill Lane, Hexham, United Kingdom.",
		"Are you open on New Year’s Day?": "No. On New Year’s Day, Friday 1 January, we are closed.",
		"When are you open on Saturday?":  "On Saturday 2 January we are open 10:00 to 16:00.",
		"How much is a full groom?":       "Full groom: £45. It takes 90 minutes.",
		"What does a groom cost?":         "Full groom: £45. It takes 90 minutes. Puppy groom: £25. It takes 45 minutes.",
		"full grooms price":               "Full groom: £45. It takes 90 minutes.",
		"What are your prices?":           "Full groom: £45. It takes 90 minutes. Puppy groom: £25. It takes 45 minutes.",
	} {
		w := askPost(st, "help", q)
		if body := html.UnescapeString(w.Body.String()); w.Code != http.StatusOK || !strings.Contains(body, "<p>"+want) {
			t.Errorf("%q is not answered with %q:\n%s", q, want, body)
		}
	}
	if body := askPost(st, "help", "Where are you?").Body.String(); !strings.Contains(body, `href="/contact"`) {
		t.Error("the answer does not say which page it is on")
	}
	if unanswered != 0 {
		t.Errorf("%d answered questions were kept as unanswered", unanswered)
	}
	// What is on no page it may read is not told, nor a price nobody gave.
	for name, qs := range map[string][]string{"help": {"How much is the winter special?", "How much is a wash?", "How much is a pony?"},
		"narrow": {"Where are you?", "How much is a full groom?"}} {
		for _, q := range qs {
			if body := askPost(st, name, q).Body.String(); strings.Contains(body, "£") || strings.Contains(body, "Mill Lane") {
				t.Errorf("%s was told of %q", name, q)
			}
		}
	}
	// A question in other words finds the price by the search.
	if body := askPost(st, "help", "full groom price and how long for a spaniel").Body.String(); !strings.Contains(body, "£45") {
		t.Error("the services are not in what the box searches")
	}
	setup.Services[0].Price = "£50"
	if body := askPost(st, "help", "full groom price and how long for a spaniel").Body.String(); !strings.Contains(body, "£50") {
		t.Error("a price changed since is answered with the old one")
	}
}
