// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"testing"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/booking"
)

// Trying a chatbot from the owner's side gives the answers visitors get.
func TestTryingAChatbotAnswersPlainQuestionsAsTheSiteDoes(t *testing.T) {
	root, _ := siteStore(t)
	liveWith(t, root, map[string]any{
		"contact": map[string]any{"title": "Contact", "description": "Find us.", "sections": []any{map[string]any{"business": map[string]any{"title": "Find us"}}}},
		"book":    map[string]any{"title": "Book", "description": "Book a time.", "sections": []any{map[string]any{"booking": map[string]any{"title": "Book", "service": "full"}}}}})
	if err := os.WriteFile(businessPath(root), []byte(`{"kind":"other","reach":"visit","street":"4 Mill Lane","town":"Hexham","country":"GB"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setup := booking.Setup{Zone: "Europe/London", Currency: "GBP", Services: []booking.Service{{Name: "full", Title: "Full groom", Minutes: 90, Price: "£45"}},
		Week: map[string][]booking.Span{"tue": {{From: "09:00", To: "17:00"}}}}
	if err := saveBookingSetup(root, &setup, asAdmin("dana"), "test"); err != nil {
		t.Fatal(err)
	}
	a := assistant.Assistant{Name: "help", Title: "Help"}
	idx, err := assistantIndex(root, a)
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]string{"Where are you?": "We are at 4 Mill Lane, Hexham, United Kingdom.", "How much is a full groom?": "Full groom: £45. It takes 90 minutes."} {
		ans, err := assistant.Respond(context.Background(), a, idx, nil, q)
		if err != nil || ans.Refused || ans.Text != want || len(ans.Sources) != 1 {
			t.Errorf("%q: %+v %v", q, ans, err)
		}
	}
}
