// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/handoff"
)

// Whoever may say who is told has a box for it where they look for bookings,
// enquiries and reviews, with the business's own address in it already.
func TestTellMeByMail(t *testing.T) {
	srv, token := setup(t)
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) {
			return &booking.Setup{Zone: "UTC", Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45}}}, nil
		},
		List: func(int, int) ([]booking.Booking, error) { return nil, nil },
	}
	srv.Inbox = &Inbox{List: func() ([]handoff.Conversation, error) { return nil, nil }}
	srv.Reviews = &ReviewHooks{Now: func() (ReviewsNow, error) { return ReviewsNow{}, nil }}
	screens := []string{"bookings", "inbox", "reviews"}
	for _, at := range screens {
		if page := get(t, srv, "/"+at, token).Body.String(); strings.Contains(page, "Tell me by mail") {
			t.Errorf("%s offers what is not wired in", at)
		}
	}

	now := TellNow{Suggest: "hello@harts.example"}
	var did []string
	srv.Tell = &TellHooks{
		Now: func(string) TellNow { return now },
		Set: func(about, address string, _ Actor) error {
			if !strings.Contains(address, "@") {
				return errors.New("that is not an address mail can go to")
			}
			did = append(did, "set "+about+" "+address)
			return nil
		},
		Stop: func(about, address string, _ Actor) error { did = append(did, "stop "+about+" "+address); return nil },
	}
	if page := get(t, srv, "/bookings", token).Body.String(); !strings.Contains(page, "Set up mail first") || strings.Contains(page, `id="tell-to"`) {
		t.Error("with no mail set up, it does not say to do that first")
	}
	now.Mail = true
	for _, at := range screens {
		page := get(t, srv, "/"+at, token).Body.String()
		whole(t, page)
		if !strings.Contains(page, `value="hello@harts.example"`) || !strings.Contains(page, `name="about" value="`+at+`"`) {
			t.Errorf("%s does not offer to tell the business's own address", at)
		}
		res := postForm(t, srv, "/tell", token, url.Values{"about": {at}, "address": {"me at home"}}.Encode())
		if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), `value="me at home"`) || !strings.Contains(res.Body.String(), `id="tell-to-error"`) {
			t.Errorf("%s: %d, and what was typed is lost", at, res.Code)
		}
		if _, loc := postFormLoc(t, srv, token, "/tell", url.Values{"about": {at}, "address": {" me@example.com "}}); !strings.HasPrefix(loc, "/"+at+"?") || !strings.Contains(loc, "From+now+on") || strings.Contains(loc, "example.com") {
			t.Errorf("%s went to %s", at, loc)
		}
	}
	now.To = []string{"me@example.com"}
	if page := get(t, srv, "/inbox", token).Body.String(); !strings.Contains(page, "telling me@example.com") || strings.Contains(page, `value="hello@harts.example"`) {
		t.Error("who is told cannot be stopped, or is offered again")
	}
	postForm(t, srv, "/tell", token, url.Values{"about": {"inbox"}, "do": {"stop"}, "address": {"me@example.com"}}.Encode())
	if got := strings.Join(did, "; "); got != "set bookings me@example.com; set inbox me@example.com; set reviews me@example.com; stop inbox me@example.com" {
		t.Errorf("did %s", got)
	}
	if res := postForm(t, srv, "/tell", token, url.Values{"about": {"people"}, "address": {"me@example.com"}}.Encode()); res.Code != http.StatusNotFound {
		t.Errorf("a screen with no such box: %d", res.Code)
	}
}

// Who is told is not shown to somebody who may not say it, nor changed by them.
func TestOnlyWhoMaySaysWhoIsTold(t *testing.T) {
	srv, token := asJob(t, "support")
	srv.Inbox = &Inbox{List: func() ([]handoff.Conversation, error) { return nil, nil }}
	srv.Tell = &TellHooks{
		Now: func(string) TellNow { return TellNow{Mail: true, To: []string{"owner@example.com"}} },
		Set: func(string, string, Actor) error { t.Error("changed"); return nil },
	}
	page := get(t, srv, "/inbox", token)
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), "owner@example.com") {
		t.Errorf("%d, or an address is shown", page.Code)
	}
	if res := postForm(t, srv, "/tell", token, url.Values{"about": {"inbox"}, "address": {"me@example.com"}}.Encode()); res.Code != http.StatusForbidden {
		t.Errorf("a helper was let in: %d", res.Code)
	}
}
