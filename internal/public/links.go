// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/quilzo/quilzo/internal/analytics"
)

// The owner's own links (internal/golink), and the way to the till.
//
// Both are addresses of this site that lead on at once, so that what came of
// a poster, and how many went to pay, is known without a script, a cookie or
// a company in between.

// followLink answers /go/NAME.
func (st *Site) followLink(w http.ResponseWriter, r *http.Request) {
	if notYet(w, r) {
		return
	}
	if st.Links == nil {
		st.notFound(w, r)
		return
	}
	set, err := st.Links()
	if err != nil {
		st.notFound(w, r)
		return
	}
	l, ok := set.Get(r.PathValue("name"))
	if !ok {
		st.notFound(w, r)
		return
	}
	if st.Analytics != nil {
		st.Analytics.Came(r, l.Name)
	}
	onward(w, r, l.To)
}

// buyThrough is a Buy button's address by way of this site, where visits are
// counted, and the provider's own where they are not: a copy of the site
// with no server behind it sells too.
func (st *Site) buyThrough(row map[string]any) (href, price string) {
	href, price = st.Buy(row)
	if href == "" || st.Analytics == nil || st.Till == nil {
		return href, price
	}
	if end := tillEnd(href); end != "" {
		return "/buy/" + end, price
	}
	return href, price
}

// buying is what a page's Buy buttons are made with; nil sells nothing.
func (st *Site) buying() func(map[string]any) (string, string) {
	if st.Buy == nil {
		return nil
	}
	return st.buyThrough
}

// tillEnd is the last part of a checkout's address, which names it.
func tillEnd(href string) string {
	u, err := url.Parse(href)
	if err != nil || u.RawQuery != "" {
		return ""
	}
	end := path.Base(u.Path)
	if end == "." || end == "/" || strings.Trim(end, tillLetters) != "" {
		return ""
	}
	return end
}

const tillLetters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"

// goToPay answers /buy/END: it counts that somebody went to pay, and sends
// them to the payment company with the kind of place they came from today, so
// that an order says it too. Nothing in that says who they are.
func (st *Site) goToPay(w http.ResponseWriter, r *http.Request) {
	if notYet(w, r) {
		return
	}
	if st.Till == nil {
		st.notFound(w, r)
		return
	}
	to, offer, ok := st.Till(r.PathValue("end"))
	if !ok {
		// The price changed while the page was open. The page has the new one.
		if back, err := url.Parse(r.Referer()); err == nil && back.Path != "" && strings.EqualFold(back.Host, r.Host) && !strings.HasPrefix(back.Path, "/buy/") && !strings.HasPrefix(back.Path, "//") {
			onward(w, r, (&url.URL{Path: back.Path, RawQuery: back.RawQuery}).String())
			return
		}
		st.notFound(w, r)
		return
	}
	if st.Analytics != nil {
		st.convert(r, analytics.PayGoal+offer)
		if from := payFrom(st.Analytics.From(r)); from != "" {
			to += "?client_reference_id=" + from
		}
	}
	onward(w, r, to)
}

// payFrom is a place as the provider takes one, and "" for none.
func payFrom(source string) string {
	if source == analytics.FromNowhere {
		return ""
	}
	source = strings.Replace(source, ":", "-", 1)
	if len(source) > 200 || strings.Trim(source, tillLetters) != "" {
		return ""
	}
	return source
}

// PaidFrom is the place an order says its buyer came from, as payFrom sent
// it, in words.
func PaidFrom(ref string) string {
	switch ref {
	case analytics.FromSearch, analytics.FromMaps, analytics.FromAssistants, analytics.FromSocial, analytics.FromLetters, analytics.FromSites:
		return analytics.SourceTitle(ref)
	}
	if strings.HasPrefix(ref, BookingRef) {
		return "a booking"
	}
	if name, ok := strings.CutPrefix(ref, "link-"); ok {
		return "your link " + name
	}
	return ""
}

// onward sends somebody on, and asks nobody to remember it: the link may
// lead elsewhere tomorrow.
func onward(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// notYet turns away a browser fetching ahead of a press that may never come.
// It keeps what it fetched, and then the press itself is never seen or counted.
func notYet(w http.ResponseWriter, r *http.Request) bool {
	if !analytics.Prefetch(r) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "only when it is pressed", http.StatusServiceUnavailable)
	return true
}
