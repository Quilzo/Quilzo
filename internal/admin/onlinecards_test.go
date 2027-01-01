// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// A card is drawn for what a web app can have, and its switch does what it
// says. Without any the screen is as it was.
func TestTheCardsUnderOnline(t *testing.T) {
	srv, b, _ := customers(t)
	if page := b.do(http.MethodGet, "/online", nil).Body.String(); strings.Contains(page, "What people can do there") {
		t.Error("with nothing to switch there is a card")
	}
	on, by := false, ""
	srv.PagesOnline.Parts = &OnlineParts{
		Write: WriteCard{Switches: []Switch{{Key: "comments", Label: "Comments", Now: func() (SwitchNow, error) {
			return SwitchNow{On: on, Costs: "Free", Says: "You read each first."}, nil
		}, Set: func(_ context.Context, to bool, who Actor) (string, error) {
			on, by = to, who.Name
			return "Comments are on.", nil
		}}}},
		More: MoreCard{Switches: []Switch{{Key: "doors", Label: "Doors", Now: func() (SwitchNow, error) { return SwitchNow{}, errors.New("nobody knows") }},
			{Key: "domain", Label: "A web address", Now: func() (SwitchNow, error) { return SwitchNow{First: "Buy one first.", At: "/settings"}, nil }}}},
	}
	page := b.do(http.MethodGet, "/online", nil).Body.String()
	for _, want := range []string{"<h3>Write to me</h3>", "Comments", "Free", "You read each first. Not online.", "Turn it on", "<summary>More", "obody knows", "Buy one first.", `href="/settings"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen has no %q", want)
		}
	}
	if strings.Contains(page, "Pay me") || strings.Count(page, "Turn it on") != 1 {
		t.Error("a card with nothing in it is drawn, or a switch that cannot be pressed")
	}
	w := b.do(http.MethodPost, "/online/do", url.Values{"do": {"switch"}, "key": {"comments"}, "on": {"1"}})
	if !on || by == "" || !strings.Contains(w.Header().Get("Location"), "m=Comments+are+on.") {
		t.Errorf("pressed, it is %v by %q and leads to %s", on, by, w.Header().Get("Location"))
	}
	w = b.do(http.MethodPost, "/online/do", url.Values{"do": {"switch"}, "key": {"nothing"}, "on": {"1"}})
	if !strings.Contains(w.Header().Get("Location"), "e=") {
		t.Errorf("a switch there is not leads to %s", w.Header().Get("Location"))
	}
}
