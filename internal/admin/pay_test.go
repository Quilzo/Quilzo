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
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/pay"
)

// The Payments screen says what has to be true before payments can be
// turned on, asks a second administrator to turn them on, and once they are
// on shows the links, brings them up to date, reads orders from the
// provider, and turns them off. Nobody but an administrator opens it.
func TestThePaymentsScreen(t *testing.T) {
	srv, token := setup(t)
	status := PayStatus{Offers: 12, Catalogue: ""}
	var enabled, disabled, synced int
	var shipTo []string
	srv.Pay = &PayHooks{
		Status: func() (PayStatus, error) { return status, nil },
		Enable: func(s []string, done string, _ Actor) (bool, error) {
			enabled++
			shipTo = s
			return false, nil
		},
		Disable: func(Actor) error { disabled++; return nil },
		Sync:    func(Actor) (int, int, error) { synced++; return 2, 1, nil },
		Orders: func(int, Actor) ([]pay.Order, error) {
			return []pay.Order{{Ref: "cs_1", At: time.Date(2026, 10, 28, 9, 30, 0, 0, time.UTC), Amount: 2400,
				Currency: "GBP", Paid: true, Offer: "letterpress-cards", Name: "Ana Diaz", Email: "ana@example.com",
				Ship: "4 Mill Lane, Leeds"}}, nil
		},
	}

	page := get(t, srv, "/pay", token).Body.String()
	if !strings.Contains(page, "secret set stripe") || strings.Contains(page, `value="enable"`) {
		t.Fatal("with no key the screen offers to turn payments on, or does not say how to set one")
	}
	whole(t, page)

	status.Key = true
	page = get(t, srv, "/pay", token).Body.String()
	if !strings.Contains(page, `value="enable"`) || !strings.Contains(page, "in test mode") {
		t.Fatal("with a test key and a catalogue the screen does not offer to turn payments on")
	}
	whole(t, page)
	code, loc := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"enable"}, "ship_to": {"gb, ie"}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "second+administrator") || enabled != 1 ||
		strings.Join(shipTo, ",") != "GB,IE" {
		t.Fatalf("asking went %d to %q, shipping to %v", code, loc, shipTo)
	}
	// Written as people write them; and what is refused is still in its box.
	postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"enable"}, "ship_to": {"UK, Ireland"}})
	if strings.Join(shipTo, ",") != "GB,IE" || enabled != 2 {
		t.Errorf("shipping to %v", shipTo)
	}
	refused := postForm(t, srv, "/pay/act", token, url.Values{"do": {"enable"}, "ship_to": {"UK, Narnia"}, "done": {"Thank you, <b>friend</b>."}}.Encode())
	if b := refused.Body.String(); refused.Code != http.StatusOK || enabled != 2 || !strings.Contains(b, "Narnia” is no country") ||
		!strings.Contains(b, `value="UK, Narnia"`) || !strings.Contains(b, "Thank you, &lt;b&gt;friend&lt;/b&gt;.</textarea>") {
		t.Errorf("what was refused is gone from its box: %d %s", refused.Code, b)
	}

	status.Waiting = true
	if page := get(t, srv, "/pay", token).Body.String(); !strings.Contains(page, "waits for a second administrator") {
		t.Fatal("a waiting request is not shown")
	}

	status = PayStatus{Provider: pay.ProviderStripe, By: []string{"dana", "sam"}, At: time.Now(), Key: true, LiveKey: true,
		Offers: 12, Live: 11, ToMake: 1, Synced: time.Now(), Options: pay.Options{ShipTo: []string{"GB"}}}
	page = get(t, srv, "/pay", token).Body.String()
	for _, want := range []string{"live: real money", "dana and sam", "1 to make", "Show the latest orders", "Turn payments off"} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen does not say %q", want)
		}
	}
	whole(t, page)
	orders := get(t, srv, "/pay?orders=1", token)
	if b := orders.Body.String(); !strings.Contains(b, "ana@example.com") || !strings.Contains(b, "24.00 GBP") ||
		orders.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the orders are not shown, or a browser may keep them")
	}
	whole(t, orders.Body.String())
	if _, loc := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"sync"}}); !strings.Contains(loc, "2+new") || synced != 1 {
		t.Errorf("syncing went to %q", loc)
	}
	if _, loc := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"disable"}}); !strings.Contains(loc, "off") || disabled != 1 {
		t.Errorf("turning off went to %q", loc)
	}

	if err := srv.Policy.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	rae, _, err := srv.Tokens.IssueSession("rae", "rae", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if code := get(t, srv, "/pay?orders=1", rae).Code; code != http.StatusForbidden {
		t.Errorf("an author read the orders: %d", code)
	}
	if code, _ := postFormLoc(t, srv, rae, "/pay/act", url.Values{"do": {"disable"}}); code != http.StatusForbidden || disabled != 1 {
		t.Errorf("an author turned payments off: %d", code)
	}
}

// What to sell is chosen with a button, a list still to be published says so,
// and what is on the list and not for sale is named with its reason.
func TestWhatIsSoldIsChosenAndWhatIsLeftOutIsNamed(t *testing.T) {
	srv, token := setup(t)
	status, sold := PayStatus{Catalogue: "nothing here has a price yet: name the listing with site.catalogue"}, ""
	srv.Pay = &PayHooks{Status: func() (PayStatus, error) { return status, nil },
		Sell: func(name string, by Actor) error { sold = name; return nil }}
	page := get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, "/make#make-data") || strings.Contains(page, "site.catalogue") {
		t.Error("with nothing to sell the screen does not say how to begin, or names a setting")
	}
	status.Shelves = []PayShelf{{Name: "all_shampoos", Label: "Shampoos", Live: 12}, {Name: "all_treats", Label: "Treats", Drafts: 3}}
	page = get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	for _, want := range []string{">Sell what is in Shampoos<", "12 things with a price", "Treats has 3 things with a price, and is not published yet"} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen does not say %q", want)
		}
	}
	if code, _ := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"sell"}, "listing": {"all_shampoos"}}); code != http.StatusSeeOther || sold != "all_shampoos" {
		t.Errorf("choosing it: %d %q", code, sold)
	}
	status = PayStatus{Shelf: &PayShelf{Name: "all_shampoos"}, Offers: 1, Products: 1,
		LeftOut: []PayLeftOut{{Collection: "shampoos", Record: "r9", Name: "Gift set", Why: "it has no price"}}}
	page = get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, `<a href="/records?c=shampoos&amp;edit=r9#write">Gift set</a>: it has no price.`) {
		t.Error("what is not for sale is not named")
	}
}

// The key is given in a password box, tried, kept and never shown back; one
// that is kept can be changed or removed, and one that is given where Quilzo
// is started is not offered to be. The only administrator is not told to
// wait for another.
func TestTheStripeKeyIsGivenInABox(t *testing.T) {
	srv, token := setup(t)
	status, given, removed, wrong := PayStatus{Offers: 2}, "", 0, error(nil)
	srv.Pay = &PayHooks{
		Status: func() (PayStatus, error) { return status, nil },
		Enable: func([]string, string, Actor) (bool, error) { return true, nil },
		KeepKey: func(_ context.Context, key string, by Actor) (PayKeyKept, error) {
			given = key
			return PayKeyKept{Live: true, On: status.Provider != ""}, wrong
		},
		DropKey: func(Actor) (string, error) { removed++; return "", nil },
	}
	const key = "rk_live_0123456789abcdef"
	page := get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, `name="key" type="password"`) || strings.Contains(page, "A second administrator") || strings.Contains(page, `value="enable"`) {
		t.Fatal("no box for the key, or the only administrator is told to wait for another")
	}
	code, loc := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"key"}, "key": {key}})
	if code != http.StatusSeeOther || given != key || !strings.Contains(loc, "real+money") || strings.Contains(loc, key) {
		t.Fatalf("giving the key: %d %s", code, loc)
	}
	wrong = errors.New("Stripe did not take that key")
	if _, loc := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"key"}, "key": {key}}); !strings.Contains(loc, "e=") || strings.Contains(loc, key) {
		t.Errorf("a key that was refused: %s", loc)
	}

	status.Key, status.LiveKey = true, true
	page = get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	for _, want := range []string{"Change or remove the key", `value="enable"`, ">Turn payments on<", "it takes real money"} {
		if !strings.Contains(page, want) {
			t.Errorf("with a key the screen does not say %q", want)
		}
	}
	if _, loc := postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"key-remove"}}); removed != 1 || !strings.Contains(loc, "gone") {
		t.Errorf("removing it: %s", loc)
	}

	status.Provider, status.At = "stripe", time.Now()
	page = get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, "Remove the key and turn payments off") {
		t.Error("with payments on the key cannot be removed")
	}
	status.KeyOutside = true
	page = get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	if strings.Contains(page, `type="password"`) || !strings.Contains(page, "QUILZO_SECRET_STRIPE") {
		t.Error("a key given where Quilzo is started is offered to be changed here")
	}
	status = PayStatus{KeyProblem: "It cannot be used any more."}
	if page = get(t, srv, "/pay", token).Body.String(); !strings.Contains(page, "cannot be used any more") {
		t.Error("a key of no use is not said to be one")
	}

	if err := srv.Policy.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	rae, _, err := srv.Tokens.IssueSession("rae", "rae", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	given = ""
	if code, _ := postFormLoc(t, srv, rae, "/pay/act", url.Values{"do": {"key"}, "key": {key}}); code != http.StatusForbidden || given != "" {
		t.Errorf("an author gave the key: %d", code)
	}
}

// A voucher code is made from the form, listed with how often it was used,
// and stopped.
func TestVoucherCodesOnThePaymentsScreen(t *testing.T) {
	srv, token := setup(t)
	var made pay.Voucher
	stopped, codes, problem, sells := "", []VoucherNow{}, error(nil), 0
	srv.Pay = &PayHooks{
		Status: func() (PayStatus, error) {
			return PayStatus{Provider: "stripe", Offers: 2, Live: 2, Products: sells, Currency: "EUR", At: time.Now()}, nil
		},
		Vouchers: func(Actor) ([]VoucherNow, error) { return codes, problem },
		AddVoucher: func(v pay.Voucher, _ Actor) (pay.Voucher, error) {
			made = v
			made.Ref = "promo_1"
			return made, nil
		},
		StopVoucher: func(code string, _ Actor) error { stopped = code; return nil },
		LastDay:     func(day string) (time.Time, error) { return time.Parse("2006-01-02", day) },
	}
	// Somebody who sells nothing but appointments is not offered one: no
	// deposit takes a code.
	if page := get(t, srv, "/pay", token).Body.String(); strings.Contains(page, "Make a code") {
		t.Error("a code is offered that nothing here takes")
	}
	sells = 2
	page := get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, "Make a code") || !strings.Contains(page, `value="EUR"`) {
		t.Fatal("no way to make a code")
	}
	form := url.Values{"do": {"voucher"}, "code": {"WELCOME10"}, "off": {"10 %"}, "currency": {"EUR"}, "until": {"2027-01-31"}, "most": {"20"}}
	if _, loc := postFormLoc(t, srv, token, "/pay/act", form); strings.Contains(loc, "e=") || made.Percent != 10 || made.Amount != 0 || made.Most != 20 || made.Until.Day() != 31 {
		t.Errorf("%s %+v", loc, made)
	}
	form.Set("off", "5.00")
	if postFormLoc(t, srv, token, "/pay/act", form); made.Amount != 500 || made.Currency != "EUR" || made.Percent != 0 {
		t.Errorf("an amount: %+v", made)
	}
	for _, bad := range []url.Values{{"off": {"lots"}}, {"off": {"x%"}}, {"off": {"5%"}, "until": {"soon"}}, {"off": {"5%"}, "most": {"many"}}} {
		bad.Set("do", "voucher")
		bad.Set("code", "X10")
		bad.Set("currency", "EUR")
		// Refused, with everything still in its box.
		w := postForm(t, srv, "/pay/act", token, bad.Encode())
		b := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(b, `role="alert"`) || !strings.Contains(b, `name="code" value="X10"`) || !strings.Contains(b, `name="off" value="`+bad.Get("off")+`"`) {
			t.Errorf("%v was taken, or is gone from its box: %d", bad, w.Code)
		}
	}
	codes = []VoucherNow{{Code: "WELCOME10", Off: "10% off", Used: 3, Most: 20, Until: "31 January 2027"}, {Code: "OLD", Off: "€5.00 off", Used: -1, Ended: true}}
	page = get(t, srv, "/pay", token).Body.String()
	whole(t, page)
	for _, w := range []string{"WELCOME10", "3 of 20", "31 January 2027", "not known", "ended"} {
		if !strings.Contains(page, w) {
			t.Errorf("the list does not say %q", w)
		}
	}
	if postFormLoc(t, srv, token, "/pay/act", url.Values{"do": {"voucher-stop"}, "code": {"OLD"}}); stopped != "OLD" {
		t.Errorf("stopped %q", stopped)
	}
}
