// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/spend"
)

// Paying a booking's deposit (internal/booking/deposit.go).
//
// On a page of its own, drawn here, rather than in the page's booking
// section: a site's layout may be its owner's own, and one that did not know
// of deposits would have said "You are booked" of a time that was only held.

// DepositPath is where a held booking is paid for and looked at.
const DepositPath = "/book/deposit"

// depositFor is the way to pay a service's deposit, and it as a person reads
// it; "" where none is asked for or none can be paid, when a booking is made
// as if there were none.
func (st *Site) depositFor(setup *booking.Setup, svc booking.Service) (href, amount string) {
	if svc.Deposit <= 0 || st.Bookings.Deposit == nil {
		return "", ""
	}
	href, ok := st.Bookings.Deposit(svc, setup.Currency)
	if !ok || href == "" {
		return "", ""
	}
	return href, spend.Display(svc.Deposit, setup.Currency, "")
}

// saidWithDeposit adds what a deposit is, and when it comes back, to what a
// page says of a service, before anybody books it.
func saidWithDeposit(out map[string]any, svc booking.Service, setup *booking.Setup, amount string) {
	if amount == "" {
		return
	}
	price := amount + " deposit when you book"
	if svc.Price != "" {
		price = svc.Price + ", " + amount + " of it when you book"
	}
	about := strings.TrimSpace(svc.About)
	if about != "" && !strings.ContainsAny(about[len(about)-1:], ".!?") {
		about += "."
	}
	out["price"], out["about"] = price, strings.TrimSpace(about+" "+setup.DepositTerms)
}

// depositAt is the address of a held booking's own page.
func depositAt(id, token, page string) string {
	return DepositPath + "?" + url.Values{"b": {id + "." + token}, "p": {page}}.Encode()
}

// toDeposit sends whoever opens a booking that is not simply kept to the page
// that says how it stands. It answers whether it did.
func (st *Site) toDeposit(w http.ResponseWriter, r *http.Request, page string) bool {
	if !st.bookingsOn() {
		return false
	}
	id, token, ok := strings.Cut(r.URL.Query().Get("booking"), ".")
	if !ok {
		return false
	}
	x, err := st.Bookings.Book.Find(id)
	if err != nil || !x.Matches(token) || !(x.NeverPaid() || x.Unkept()) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, depositAt(id, token, page), http.StatusSeeOther)
	return true
}

type depositView struct {
	Site, Title, What, When, Zone string
	// Pay is where the deposit is paid, Amount what it is, Terms when it
	// comes back and Until when the time is let go.
	Pay, Amount, Terms, Until string
	// Kept, Gone, Cancelled and Paid are how it stands once it no longer
	// waits: Back says that a deposit paid goes back whatever the terms are,
	// Late that somebody else had the time by then, Theirs that they gave the
	// time up themselves, and Done that it has gone back.
	Kept, Gone, Cancelled, Paid bool
	Back, Late, Theirs, Done    bool
	// Twice says that more than one payment came, where not all of them go
	// back, and Past that the deposit came once the day itself had passed.
	Twice, Past bool
	// See is the booking on its page, Page that page, and Self this one.
	See, Page, Self string
	// Again is where to choose another time.
	Again         string
	ID, Token, On string
}

// bookingDeposit draws it, for whoever holds the booking's token.
func (st *Site) bookingDeposit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, token, _ := strings.Cut(q.Get("b"), ".")
	x, err := st.Bookings.Book.Find(id)
	setup, serr := st.Bookings.Setup()
	if err != nil || serr != nil || setup == nil || !x.Matches(token) || x.Hold == nil && x.Paid == nil {
		st.notFound(w, r)
		return
	}
	loc, err := setup.Location()
	if err != nil {
		loc = time.UTC
	}
	svc, known := setup.Service(x.Service)
	name := q.Get("p")
	page, ok := st.bookingPage(name, "")
	if !ok {
		page = "/"
	}
	v := depositView{Site: st.siteLabel(), What: svc.Title, When: x.Start.In(loc).Format("Monday 2 January 2006 at 15:04"), Zone: zoneLabel(setup.Zone), Terms: setup.DepositTerms,
		Page: page, Self: depositAt(id, token, name), ID: id, Token: token, On: name, See: page + "?" + url.Values{"booking": {id + "." + token}}.Encode() + "#book"}
	if v.Again = page + "#book"; known {
		v.Again = page + "?" + url.Values{bookAsked: {svc.Name}}.Encode() + "#book"
	} else {
		v.What = "Your booking"
	}
	switch {
	case x.Kept():
		v.Title, v.Kept, v.Twice = "You are booked", true, x.Extra > 0 && !x.ByHand()
	case x.Unkept():
		v.Title, v.Paid, v.Back, v.Late, v.Done = "This booking is cancelled", true, x.GoesBack(), x.By == booking.Unpaid && x.Paid.Before(x.Start), x.Back != nil && x.Extra == 0
		v.Past = x.By == booking.Unpaid && !v.Late
		v.Twice = x.Extra > 0 && !x.ByHand() && !(v.Back && x.Back == nil)
		v.Theirs = x.By == "visitor"
	case x.By == booking.Unpaid:
		v.Title, v.Gone = "This time was let go", true
	case !x.Live():
		v.Title, v.Cancelled = "This booking is cancelled", true
	default:
		v.Title, v.Until = "Pay the deposit to keep your time", x.Hold.In(loc).Format("15:04")
		if href, amount := st.depositFor(setup, svc); href != "" {
			v.Amount = amount
			if st.bookingNow().Before(*x.Hold) {
				v.Pay = href + "?" + url.Values{"client_reference_id": {BookingRef + id}}.Encode()
			}
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "no-referrer")
	st.writeNative(w, http.StatusOK, DepositPath, false, depositTemplate, map[string]any{"V": v, "Icon": template.HTML(st.iconLink())})
}

// BookingRef comes before a booking's id in what its payment carries.
const BookingRef = "booking-"

var depositTemplate = template.Must(template.New("deposit").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.V.Title}} — {{.V.Site}}</title>
<meta name="robots" content="noindex">
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="/ask.css">
{{.Icon}}</head>
<body class="qz-ask qz-account qz-deposit"><main>
<p class="qz-home"><a href="/">{{.V.Site}}</a></p>
<h1>{{.V.Title}}</h1>
<p>{{.V.What}}, {{.V.When}}, {{.V.Zone}}.</p>
{{if .V.Kept}}<p class="qz-notice" role="status">Your deposit is paid and the time is yours.</p>
{{if .V.Twice}}<p class="qz-problem" role="alert">It was paid more than once. {{.V.Site}} gives back what was paid too much, by hand; ask them if you do not see it within a week.</p>
{{end}}<p class="qz-actions"><a class="qz-button" href="{{.V.See}}">See, save or cancel your booking</a></p>
{{else if .V.Paid}}{{if .V.Done}}<p class="qz-notice" role="status">{{.V.Site}} has given your deposit back. A bank can take some days to show it.</p>
{{else if .V.Twice}}<p class="qz-problem" role="alert">It was paid more than once. {{.V.Site}} gives back what was paid too much, by hand; ask them if you do not see it within a week. {{.V.Terms}}</p>
{{else if .V.Past}}<p class="qz-problem" role="alert">Your deposit came after the time it was for, which had been let go by then, so it goes back to you. {{.V.Site}} gives it back by hand; ask them if you do not see it within a week.</p>
{{else if .V.Late}}<p class="qz-problem" role="alert">Your deposit came after the time had gone to somebody else, so it goes back to you. {{.V.Site}} gives it back by hand; ask them if you do not see it within a week.</p>
{{else if and .V.Back .V.Theirs}}<p class="qz-problem" role="alert">You gave this time up, and your deposit came after that, so it goes back to you. {{.V.Site}} gives it back by hand; ask them if you do not see it within a week.</p>
{{else if .V.Back}}<p class="qz-problem" role="alert">{{.V.Site}} cancelled it, so your deposit goes back to you. They give it back by hand; ask them if you do not see it within a week.</p>
{{else}}<p>You paid a deposit. {{.V.Terms}}</p>{{end}}
<p class="qz-actions"><a class="qz-button-quiet" href="{{.V.Again}}">Choose another time</a></p>
{{else if .V.Cancelled}}<p>No deposit has come for it. If you have just paid, <a href="{{.V.Self}}">look again</a> in a few minutes: it goes back to you.</p>
<p class="qz-actions"><a class="qz-button-quiet" href="{{.V.Again}}">Choose another time</a></p>
{{else if .V.Gone}}<p class="qz-problem" role="alert">The deposit did not come in time, so the time is free again.</p>
<p>If you have just paid, wait a few minutes and <a href="{{.V.Self}}">look again</a>: when the time is still free, it is yours.</p>
<p class="qz-actions"><a class="qz-button-quiet" href="{{.V.Again}}">Choose another time</a></p>
{{else}}<p>This time is kept for you until <strong>{{.V.Until}}</strong>.</p>
{{if .V.Pay}}<p class="qz-actions"><a class="qz-button" href="{{.V.Pay}}" rel="noopener">Pay {{.V.Amount}}</a></p>
<p class="qz-small">You pay on Stripe’s own page, and {{.V.Site}} never sees your card.{{with .V.Terms}} About the deposit: {{.}}{{end}}</p>{{end}}
<p>Have you paid already? Do not pay again. It shows here within a few minutes: <a href="{{.V.Self}}">look again</a>. Keep this page’s address until then.</p>
<form method="post" action="/book/cancel"><input type="hidden" name="page" value="{{.V.On}}"><input type="hidden" name="id" value="{{.V.ID}}"><input type="hidden" name="token" value="{{.V.Token}}">
<p><button type="submit" class="qz-button-quiet">Give this time back</button></p></form>{{end}}
<p class="qz-small"><a href="{{.V.Page}}">Back to {{.V.Site}}</a></p>
</main></body></html>
`))
