// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/render"
)

// shopProvider is a payment provider in memory. Its key is in test mode
// until live is set; like Stripe, a key sells through and sees only the
// links made in its own mode.
type shopProvider struct {
	n       int
	made    []pay.Offer
	retired []string
	orders  []pay.Order
	fail    error
	live    bool
	modes   map[string]string
	// through is what each link sold, and unread why that cannot be read.
	through map[string][]pay.Order
	unread  error
	// used is how often each code was, and took what links were told of codes.
	used map[string]int
	took []string
}

func (p *shopProvider) Name() string { return pay.ProviderStripe }

func (p *shopProvider) Mode() string {
	if p.live {
		return pay.ModeLive
	}
	return pay.ModeTest
}

func (p *shopProvider) Make(_ context.Context, o pay.Offer, _ pay.Options) (pay.Link, error) {
	if p.fail != nil {
		return pay.Link{}, p.fail
	}
	p.n++
	p.made = append(p.made, o)
	ref := fmt.Sprintf("plink_%d", p.n)
	if p.modes == nil {
		p.modes = map[string]string{}
	}
	p.modes[ref] = p.Mode()
	return pay.Link{Offer: o, URL: fmt.Sprintf("https://buy.stripe.com/t_%d", p.n), Provider: pay.ProviderStripe,
		Ref: ref, Made: time.Now(), Mode: p.Mode()}, nil
}

func (p *shopProvider) Retire(_ context.Context, l pay.Link) error {
	if p.fail != nil {
		return p.fail
	}
	p.retired = append(p.retired, l.Ref)
	return nil
}

func (p *shopProvider) Selling(context.Context) (map[string]bool, error) {
	if p.fail != nil {
		return nil, p.fail
	}
	out := map[string]bool{}
	for ref, mode := range p.modes {
		if mode == p.Mode() && !slices.Contains(p.retired, ref) {
			out[ref] = true
		}
	}
	return out, nil
}

func (p *shopProvider) Orders(context.Context, int) ([]pay.Order, error) { return p.orders, nil }
func (p *shopProvider) OrdersSince(context.Context, time.Time) ([]pay.Order, error) {
	return p.orders, nil
}
func (p *shopProvider) PaidThrough(_ context.Context, l pay.Link, _ time.Time) ([]pay.Order, error) {
	return p.through[l.Ref], p.unread
}

func (p *shopProvider) MakeVoucher(_ context.Context, v pay.Voucher, had int) (pay.Voucher, error) {
	if p.fail != nil {
		return pay.Voucher{}, p.fail
	}
	v.Ref = fmt.Sprintf("promo_%s_%d", v.Code, had)
	return v, nil
}
func (p *shopProvider) StopVoucher(context.Context, pay.Voucher) error { return p.fail }
func (p *shopProvider) Used(_ context.Context, v pay.Voucher) (int, bool, error) {
	return p.used[v.Code], true, p.fail
}
func (p *shopProvider) TakeCodes(_ context.Context, l pay.Link, on bool) error {
	if p.fail == nil {
		p.took = append(p.took, fmt.Sprintf("%s %v", l.ID, on))
	}
	return p.fail
}

// shopStore is the demonstration shop, published, with a provider in memory.
func shopStore(t *testing.T) (string, *shopProvider) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdDemo(root, []string{"--templates", filepath.Join(root, "templates")}); err != nil {
		t.Fatal(err)
	}
	p := &shopProvider{}
	payProviderSeam = func(string) (pay.Provider, error) { return p, nil }
	t.Cleanup(func() { payProviderSeam = nil })
	return root, p
}

var buyRow = regexp.MustCompile(`<p>([^|<]*)\|([^|<]*)\|([^|<]*)\|([^<]*)</p>`)

// shopPage is what the live shop page offers: each product's name, price
// and where its Buy button goes. Read by name, listings.catalogue.rows, as
// a shop's own layout reads them; the arranged feeds carry the same.
func shopPage(t *testing.T, root string) map[string][2]string {
	t.Helper()
	page, _ := shopPageTagged(t, root)
	return page
}

func shopPageTagged(t *testing.T, root string) (map[string][2]string, string) {
	t.Helper()
	st, err := siteFor(root, &Design{Layouts: render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
		`{% for row in listings.catalogue.rows %}<p>{{ row.slug }}|{{ row.price }}|{{ row.buy_href }}|{{ row.buy_price }}</p>{% end %}` +
		`{% for feed in feeds %}{% for row in feed.rows %}<i>{{ row.slug }}|{{ row.buy_href }}</i>{% end %}{% end %}</body></html>`)}, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/shop", nil))
	for _, m := range feedRow.FindAllStringSubmatch(w.Body.String(), -1) {
		if !strings.Contains(w.Body.String(), "<p>"+m[1]+"|") || !strings.Contains(w.Body.String(), "|"+m[2]+"|") {
			t.Errorf("the feed and the named listing disagree about %s", m[1])
		}
	}
	out := map[string][2]string{}
	for _, m := range buyRow.FindAllStringSubmatch(w.Body.String(), -1) {
		out[m[1]] = [2]string{m[2], m[3]}
		// A button says what it charges, and it is what the record says.
		if m[3] != "" && !strings.HasPrefix(m[4], "£") {
			t.Errorf("%s's Buy button charges %q", m[1], m[4])
		}
	}
	if len(out) == 0 {
		t.Fatalf("the shop page lists nothing: %d %s", w.Code, w.Body)
	}
	return out, w.Header().Get("ETag")
}

var feedRow = regexp.MustCompile(`<i>([^|<]*)\|([^<]*)</i>`)

// reprice changes a product's price in the draft.
func reprice(t *testing.T, root, slug string, price int) {
	t.Helper()
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := draftTree(s)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(s, tree, "products", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range idx.Records {
		if r.Fields["slug"] == slug {
			r.Fields["price"] = float64(price)
			if err := commitTree(s, "dana", func(tree string) (string, string, error) {
				next, _, err := collection.PutMany(s, tree, "products", []collection.Record{{ID: r.ID, Fields: r.Fields}}, time.Now())
				return next, "reprice " + slug, err
			}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no product %s", slug)
}

// A shop sells through the provider's checkout once payments are on: every
// product for sale gets a link and a Buy button, a product that cannot be
// bought gets neither, a new price gets a new link after it is published
// and the old one is retired, and a price no link charges yet shows no
// button at all.
func TestAShopSellsAtExactlyThePublishedPrice(t *testing.T) {
	root, prov := shopStore(t)
	before := shopPage(t, root)
	for slug, v := range before {
		if v[1] != "" {
			t.Fatalf("%s has a Buy button before payments are on", slug)
		}
	}

	on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe, ShipTo: []string{"GB"}}, "", asAdmin("dana"))
	if err != nil || !on {
		t.Fatalf("turning payments on: %v %v", on, err)
	}
	made, retired, err := syncPay(root, asAdmin("dana"))
	if err != nil || len(made) == 0 || len(retired) != 0 {
		t.Fatalf("the first sync made %d and retired %d: %v", len(made), len(retired), err)
	}
	page := shopPage(t, root)
	selling, notForSale := 0, ""
	for slug, v := range page {
		if v[1] == "" {
			notForSale = slug
			continue
		}
		selling++
		if !strings.HasPrefix(v[1], "https://buy.stripe.com/") {
			t.Errorf("%s's Buy button goes to %s", slug, v[1])
		}
	}
	if selling != len(made) {
		t.Fatalf("%d links made and %d Buy buttons", len(made), selling)
	}
	if notForSale == "" {
		t.Error("every product has a Buy button; the demonstration has one that cannot be bought")
	}

	// A new price, published: the new link is made and the old one retired.
	slug := prov.made[0].ID
	old := page[slug][1]
	reprice(t, root, slug, int(prov.made[0].Amount)+100)
	if err := runPublish(t, root, "--no-a11y-check", "--reason", "no templates here"); err != nil {
		t.Fatal(err)
	}
	after := shopPage(t, root)
	if after[slug][1] == "" || after[slug][1] == old {
		t.Fatalf("after a new price the button goes to %q (was %q)", after[slug][1], old)
	}
	if len(prov.retired) != 1 {
		t.Fatalf("the old price's link was not retired: %v", prov.retired)
	}

	// The provider is down when the next price changes: that product shows
	// no button rather than one charging the old price, and the rest sell.
	prov.fail = errors.New("connection refused")
	reprice(t, root, slug, int(prov.made[0].Amount)+200)
	if err := runPublish(t, root, "--no-a11y-check", "--reason", "no templates here"); err != nil {
		t.Fatalf("a provider being down stopped a publish: %v", err)
	}
	down := shopPage(t, root)
	if down[slug][1] != "" {
		t.Fatalf("a price no link charges has a Buy button: %s", down[slug][1])
	}
	others := 0
	for s, v := range down {
		if s != slug && v[1] != "" {
			others++
		}
	}
	if others != selling-1 {
		t.Fatalf("%d other products still sell, not %d", others, selling-1)
	}
	if st, _ := loadPayState(root); !strings.Contains(st.Problem, "connection refused") {
		t.Fatalf("the failure was not kept for the screen: %q", st.Problem)
	}
	prov.fail = nil
	if _, _, err := syncPay(root, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if shopPage(t, root)[slug][1] == "" {
		t.Fatal("once the provider answered, the product still had no button")
	}

	// Orders are named by what their link sold, and the record says
	// somebody looked and nothing about the buyer.
	prov.orders = []pay.Order{{Ref: "cs_1", Amount: 2400, Currency: "GBP", Paid: true, Link: "plink_1",
		Name: "Ana Diaz", Email: "ana@example.com", Ship: "4 Mill Lane, Leeds"}}
	orders, err := readOrders(root, 10, asAdmin("dana"))
	if err != nil || len(orders) != 1 || orders[0].Offer != slug {
		t.Fatalf("orders %+v: %v", orders, err)
	}
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		for k, v := range e.Detail {
			if strings.Contains(v, "ana@example.com") || strings.Contains(v, "Mill Lane") || strings.Contains(v, "Ana Diaz") {
				t.Fatalf("the audit log kept a buyer's details under %s in %s", k, e.Action)
			}
		}
	}

	// Off: the buttons go at once and every link is retired, and the page is
	// not the one a cache holds.
	_, onTag := shopPageTagged(t, root)
	if err := payDisable(root, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	offPage, offTag := shopPageTagged(t, root)
	for s, v := range offPage {
		if v[1] != "" {
			t.Fatalf("%s still has a Buy button with payments off", s)
		}
	}
	if onTag == "" || onTag == offTag {
		t.Fatalf("the shop page answers %s with payments on and off, so a cache keeps a Buy button", onTag)
	}
	book, _ := loadPayBook(root)
	for _, l := range book.Links {
		if l.Live() {
			t.Fatalf("%s still sells with payments off", l.ID)
		}
	}
}

// A shop given its live key sells through links the live key made.
//
// A link was taken as selling for as long as its price was unchanged, so a
// shop set up on a test key and then given its live key kept every Buy
// button on test-mode checkout, where real cards are refused: pay sync said
// the links matched, and pay status counted them all as selling.
func TestALiveKeySellsThroughLinksTheLiveKeyMade(t *testing.T) {
	root, prov := shopStore(t)
	if on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe}, "", asAdmin("dana")); err != nil || !on {
		t.Fatalf("turning payments on: %v %v", on, err)
	}
	made, _, err := syncPay(root, asAdmin("dana"))
	if err != nil || len(made) == 0 {
		t.Fatalf("the first sync made %d: %v", len(made), err)
	}
	testLinks := map[string]bool{}
	for _, l := range made {
		testLinks[l.URL] = true
	}

	prov.live = true
	old := w
	t.Cleanup(func() { w = old })
	status := func() map[string]any {
		t.Helper()
		var buf bytes.Buffer
		w = out.New(true)
		w.Out = &buf
		err := payStatus(root)
		w = old
		var doc map[string]any
		if err != nil || json.Unmarshal(buf.Bytes(), &doc) != nil {
			t.Fatalf("pay status: %v\n%s", err, buf.String())
		}
		return doc
	}
	if st := status(); st["live_links"] != 0.0 || st["to_make"] != float64(len(made)) || st["to_retire"] != float64(len(made)) {
		t.Fatalf("with the live key and only test links, the status says %v", st)
	}
	again, retired, err := syncPay(root, asAdmin("dana"))
	if err != nil || len(again) != len(made) || len(retired) != len(made) {
		t.Fatalf("with the live key a sync made %d and retired %d: %v", len(again), len(retired), err)
	}
	for slug, v := range shopPage(t, root) {
		if testLinks[v[1]] {
			t.Errorf("%s's Buy button still goes to the test-mode link %s", slug, v[1])
		}
	}
	if st := status(); st["live_links"] != float64(len(made)) || st["to_make"] != 0.0 || st["to_retire"] != 0.0 {
		t.Fatalf("after the sync the status says %v", st)
	}
}

// Two administrators turn payments on: one asks, another approves, and the
// links are made when they do.
func TestPaymentsWaitForASecondAdministrator(t *testing.T) {
	root, prov := shopStore(t)
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"sam", "admin"})
	on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe}, "", asAdmin("dana"))
	if err != nil || on {
		t.Fatalf("one administrator turned payments on: %v %v", on, err)
	}
	if st, _ := loadPayState(root); st.Provider != "" {
		t.Fatal("payments are on before anybody approved")
	}
	if !payPending(root) {
		t.Fatal("the request is not waiting")
	}
	pend, err := dualStore(root).Pending(time.Now())
	if err != nil || len(pend) != 1 {
		t.Fatalf("%v %v", pend, err)
	}
	r, err := dualStore(root).Approve(pend[0].ID, "sam", false, signedAny(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := applyDual(root, r, "sam"); err != nil {
		t.Fatal(err)
	}
	st, _ := loadPayState(root)
	if st.Provider != pay.ProviderStripe || strings.Join(st.By, ",") != "dana,sam" {
		t.Fatalf("approved, payments are %+v", st)
	}
	if len(prov.made) == 0 {
		t.Fatal("approving made no links")
	}

	// Without a catalogue there is nothing to sell, and nobody is asked.
	if err := cmdConfig(root, []string{"unset", "site.catalogue"}); err != nil {
		t.Fatal(err)
	}
	if _, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe}, "", asAdmin("dana")); err == nil ||
		!strings.Contains(err.Error(), "site.catalogue") {
		t.Fatalf("payments for no catalogue: %v", err)
	}
}

// A store that sells nothing is not written to when its links are brought
// up to date, after every publish. Taking the lock first made the payments
// folder each time, and over the agent interface that happened after the
// publish had answered, while the store was being removed or closed.
func TestSyncingPaymentsThatAreOffTouchesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := publishedShop(t)
	made, retired, err := syncPay(root, asAdmin("dana"))
	if err != nil || len(made)+len(retired) != 0 {
		t.Fatalf("payments off synced %d and %d: %v", len(made), len(retired), err)
	}
	if _, err := os.Stat(payDir(root)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("payments off made %s: %v", payDir(root), err)
	}
}
