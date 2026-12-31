// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/golink"
)

func TestALinkAndTheTillLeadOnAndAreCounted(t *testing.T) {
	c, err := analytics.Open(t.TempDir(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	set := &golink.Set{}
	if _, err := set.Add("", "Window", "/book#free", time.Now()); err != nil {
		t.Fatal(err)
	}
	st := &Site{Analytics: c, Links: func() (*golink.Set, error) { return set, nil },
		Buy: func(map[string]any) (string, string) { return "https://buy.stripe.com/7sIabc", "£12.00" },
		Till: func(end string) (string, string, bool) {
			return "https://buy.stripe.com/7sIabc", "mug", end == "7sIabc"
		}}
	ask := func(h http.HandlerFunc, key, value, referer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "https://harts.example/x", nil)
		r.SetPathValue(key, value)
		r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Firefox/140.0")
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		res := httptest.NewRecorder()
		h(res, r)
		return res
	}
	if href, price := st.buyThrough(nil); href != "/buy/7sIabc" || price != "£12.00" {
		t.Errorf("the button goes to %q for %q", href, price)
	}
	// Whoever says nothing of where they came from is sent to pay with
	// nothing said.
	if at := ask(st.goToPay, "end", "7sIabc", "").Header().Get("Location"); at != "https://buy.stripe.com/7sIabc" {
		t.Errorf("sent to %q", at)
	}
	// A browser that fetches ahead has not pressed anything.
	for h, end := range map[string]string{"end": "7sIabc", "name": "Window"} {
		r := httptest.NewRequest(http.MethodGet, "https://harts.example/x", nil)
		r.SetPathValue(h, end)
		r.Header.Set("Sec-Purpose", "prefetch")
		res := httptest.NewRecorder()
		if h == "end" {
			st.goToPay(res, r)
		} else {
			st.followLink(res, r)
		}
		if res.Code != http.StatusServiceUnavailable || res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("Location") != "" {
			t.Errorf("fetched ahead: %d %v", res.Code, res.Header())
		}
	}
	res := ask(st.followLink, "name", "Window", "")
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/book#free" || res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("X-Robots-Tag") != "noindex" {
		t.Errorf("the link: %d %v", res.Code, res.Header())
	}
	if at := ask(st.goToPay, "end", "7sIabc", "").Header().Get("Location"); at != "https://buy.stripe.com/7sIabc?client_reference_id=link-window" {
		t.Errorf("after the link, sent to %q", at)
	}
	if got := PaidFrom("link-window"); got != "your link window" || PaidFrom("maps") != "maps" || PaidFrom("<b>") != "" {
		t.Errorf("an order says %q", got)
	}
	if n := c.Today().Links["window"]; n != 1 {
		t.Errorf("counted %d times", n)
	}

	if res := ask(st.followLink, "name", "nobody", ""); res.Code != http.StatusNotFound {
		t.Errorf("a link there is none of: %d", res.Code)
	}
	// A price that changed while the page was open: back to the page, which
	// has the new one, and never to another site.
	if res := ask(st.goToPay, "end", "old", "https://harts.example/shop?page=2"); res.Header().Get("Location") != "/shop?page=2" {
		t.Errorf("an old button leads to %q", res.Header().Get("Location"))
	}
	for _, from := range []string{"https://evil.example/x", "https://harts.example//evil.example", "https://harts.example/buy/old", ""} {
		if res := ask(st.goToPay, "end", "old", from); res.Code != http.StatusNotFound {
			t.Errorf("an old button from %q: %d to %q", from, res.Code, res.Header().Get("Location"))
		}
	}

	// A copy with nobody behind it sells straight from the provider.
	st.Analytics = nil
	if href, _ := st.buyThrough(nil); href != "https://buy.stripe.com/7sIabc" {
		t.Errorf("a copy's button goes to %q", href)
	}
}
