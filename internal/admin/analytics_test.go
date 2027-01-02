// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
)

func TestTheAnalyticsScreenShowsTheDays(t *testing.T) {
	srv, token := setup(t)
	srv.Analytics = &Analytics{Read: func(days int) ([]analytics.Day, error) {
		out := make([]analytics.Day, days)
		out[days-1] = analytics.Day{Date: "2026-09-29", Views: 40, Visitors: 12, Prefetch: 5,
			Pages:     map[string]analytics.Page{"/<b>x</b>": {Views: 30, Visitors: 10}},
			Referrers: map[string]int{"news.example": 4},
			Goals:     map[string]int{"form:contact": 3, "booking": 12},
			// One visitor who booked twice and wrote is one visitor.
			Acted:   map[string]map[string]int{"did": {"news.example": 1, "direct": 2}},
			Missing: map[string]int{"/about": 4, "/abuot": 2}}
		return out, nil
	}, Redirect: func(seo.Redirect, string) error { return nil }}
	live, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	c, err := site.SaveDraft(srv.Store, live, "live", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetRef(site.RefLive, c); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/analytics?days=7", token).Body.String()
	for _, want := range []string{"<svg", "news.example", "form:contact", "25.0%", "Prefetched"} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}
	if !strings.Contains(body, `name="from" value="/abuot"`) {
		t.Error("an address nobody found is not offered its page")
	}
	if strings.Contains(body, "125.0%") || strings.Contains(body, `name="from" value="/about"`) {
		t.Error("goals were added up to more than everybody, or a page is offered a redirect to itself")
	}
	if strings.Contains(body, "<b>x</b>") {
		t.Fatal("a path from a request reached the page unescaped")
	}
	reader, rtoken := asRole(t, auth.RoleReader)
	reader.Analytics = srv.Analytics
	if w := get(t, reader, "/analytics", rtoken); w.Code == 200 {
		t.Fatal("a reader opened the analytics")
	}
}
