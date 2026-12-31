// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/store"
)

func storeAt(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A code is made by whoever may turn payments on, every checkout is told of
// it, the assistant can say what there is, and the box goes when the last one
// ends.
func TestAVoucherCodeFromMakingToItsLastDay(t *testing.T) {
	root, prov := shopStore(t)
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"ann", "author"})
	dana := asAdmin("dana")
	ten := pay.Voucher{Code: "welcome10", Percent: 10}
	if _, err := addVoucher(root, ten, dana); err == nil || !strings.Contains(err.Error(), "payments are off") {
		t.Fatalf("with no checkout: %v", err)
	}
	if on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe}, "", dana); err != nil || !on {
		t.Fatal(on, err)
	}
	if _, _, err := syncPay(root, dana); err != nil {
		t.Fatal(err)
	}
	links := len(prov.made)
	if len(prov.took) != 0 {
		t.Fatalf("told of a code there is none of: %v", prov.took)
	}
	author := human("ann")
	author.Role = "author"
	if _, err := addVoucher(root, ten, author); err == nil {
		t.Error("an author gave money away")
	}
	if _, err := addVoucher(root, pay.Voucher{Code: "ALL", Amount: 1_000_00, Currency: prov.made[0].Currency}, dana); err == nil || !strings.Contains(err.Error(), "nothing to pay for") {
		t.Errorf("a code for more than a product costs: %v", err)
	}
	v, err := addVoucher(root, ten, dana)
	if err != nil || v.Code != "WELCOME10" || len(prov.took) != links {
		t.Fatalf("%+v %v, told %d of %d", v, err, len(prov.took), links)
	}
	prov.used = map[string]int{"WELCOME10": 4}
	now, err := vouchersNow(root, dana)
	if err != nil || len(now) != 1 || now[0].Used != 4 || now[0].Off != "10% off" {
		t.Fatalf("%+v %v", now, err)
	}
	srv := buildMCP(root, storeAt(t, root), dana, "")
	said, rerr := callTool(t, srv, "quilzo_read", "buyers_read", map[string]any{})
	if rerr != nil || !strings.Contains(said, `"WELCOME10"`) || !strings.Contains(said, "10% off") {
		t.Errorf("the assistant is told %v %s", rerr, said)
	}
	// The payment company away: the codes are shown, and how often each was
	// used is not made up.
	prov.fail = pay.ErrUnreachable
	if now, err := vouchersNow(root, dana); !errors.Is(err, pay.ErrUnreachable) || len(now) != 1 || now[0].Used != -1 {
		t.Errorf("%+v %v", now, err)
	}
	prov.fail = nil
	// The catalogue gone: a code that can still be typed is still shown, to be
	// stopped.
	c, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	was := c.Raw("site.catalogue")
	for _, name := range []string{"not-there", was} {
		if err := c.Set("site.catalogue", name, "", "dana"); err != nil {
			t.Fatal(err)
		}
		if err := saveConfig(root, c); err != nil {
			t.Fatal(err)
		}
		if now, err := vouchersNow(root, dana); len(now) != 1 || (err == nil) != (name == was) {
			t.Errorf("with the catalogue %q: %+v %v", name, now, err)
		}
	}

	if err := stopVoucher(root, "welcome10", dana); err != nil {
		t.Fatal(err)
	}
	if len(prov.took) != 2*links || !strings.HasSuffix(prov.took[len(prov.took)-1], "false") {
		t.Errorf("the box is still there: %v", prov.took)
	}
	// One that ends by itself: the job sees it, once.
	day := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	until, err := lastDay(root, day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addVoucher(root, pay.Voucher{Code: "WEEKEND", Percent: 20, Until: until}, dana); err != nil {
		t.Fatal(err)
	}
	if now, _ := vouchersNow(root, dana); len(now) != 1 || now[0].Until != until.Add(-time.Second).Format("2 January 2006") {
		t.Errorf("its last day reads %+v", now)
	}
	if at, ok, err := nextDue(root, time.Now()); err != nil || !ok || at.After(until.Add(time.Minute)) {
		t.Errorf("nothing is due at its end: %v %v %v", at, ok, err)
	}
	all, _ := loadVouchers(root)
	all.All[len(all.All)-1].Until = time.Now().Add(-time.Minute)
	if err := saveJSON(voucherPath(root), all); err != nil {
		t.Fatal(err)
	}
	job := vouchersJob(root)
	if n, err := job.Do(time.Now()); n != 1 || err != nil {
		t.Errorf("ended, and the job did %d: %v", n, err)
	}
	if n, err := job.Do(time.Now()); n != 0 || err != nil {
		t.Errorf("and again %d: %v", n, err)
	}
	log := auditText(t, root)
	for _, w := range []string{"pay.voucher-added", "pay.voucher-stopped"} {
		if !strings.Contains(log, w) {
			t.Errorf("%s is not on the record", w)
		}
	}
}

// The thank-you letter ends with a page to pass on, by a link of the owner's
// own; a code goes with it while anybody can use it.
func TestTheThankYouLetterOffersAPageToPassOn(t *testing.T) {
	root, _ := lettersStore(t)
	dana := asAdmin("dana")
	liveWith(t, root, map[string]any{"book": map[string]any{"title": "Book", "description": "Book a time."}})
	look := func() string {
		t.Helper()
		l, err := lookAtLetter(root, "thanks")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(l.Text, "/go/") != strings.Contains(l.HTML, "/go/") {
			t.Errorf("the letter and its plain text differ:\n%s", l.Text)
		}
		return l.Text
	}
	if strings.Contains(look(), "/go/") {
		t.Fatal("it is offered before anybody turned it on")
	}
	job := asAdmin("dana")
	job.Actor = "agent/helper"
	if err := setFriend(root, true, friendOf("", "/book", ""), job); err == nil {
		t.Error("a job changed what customers are sent")
	}
	if err := setFriend(root, true, friendOf("", "/nowhere", ""), dana); err == nil {
		t.Error("a page there is none of")
	}
	if err := setFriend(root, true, friendOf("", "/book", "FREE"), dana); err == nil || !strings.Contains(err.Error(), "not a code") {
		t.Errorf("a code there is none of: %v", err)
	}
	if err := setFriend(root, true, friendOf("", "/book", ""), dana); err != nil {
		t.Fatal(err)
	}
	if got := look(); !strings.Contains(got, "Know somebody who would like this too? Pass this on to them:\nhttps://harts.example/go/bring-a-friend\n") {
		t.Errorf("the letter:\n%s", got)
	}
	for _, kind := range []string{"booked", "before", "cancelled", "paid"} {
		if l, err := lookAtLetter(root, kind); err != nil || strings.Contains(l.Text, "/go/") {
			t.Errorf("%s says it too: %v", kind, err)
		}
	}
	w := httptest.NewRecorder()
	siteAsServed(t, root).ServeHTTP(w, httptest.NewRequest("GET", "/go/bring-a-friend", nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/book" {
		t.Errorf("the link: %d %v", w.Code, w.Header())
	}

	// With a code, and then with one that has ended.
	p := &shopProvider{}
	payProviderSeam = func(string) (pay.Provider, error) { return p, nil }
	t.Cleanup(func() { payProviderSeam = nil })
	if err := savePayState(root, payState{Provider: pay.ProviderStripe}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(voucherPath(root), pay.Vouchers{All: []pay.Voucher{{Code: "HELLO5", Percent: 5, Ref: "promo_1", Mode: pay.ModeTest, Made: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, storeAt(t, root), dana, "")
	if _, err := callTool(t, srv, "quilzo_publish", "letters_set", map[string]any{"friend": "on", "words": "Tell a friend.", "friend_opens": "/book", "friend_code": "hello5"}); err != nil {
		t.Fatal(err)
	}
	// One thing changed leaves the others as they were, left out or null.
	for _, more := range []map[string]any{{}, {"friend_opens": nil, "friend_code": nil}, {"friend_opens": ""}} {
		more["friend"], more["words"] = "on", "Tell a friend."
		if _, err := callTool(t, srv, "quilzo_publish", "letters_set", more); err != nil {
			t.Fatal(err)
		}
		if l, err := loadGoLinks(root); err != nil || len(l.Links) != 1 || l.Links[0].To != "/book" {
			t.Errorf("%v repoints the link in customers' letters: %+v %v", more, l, err)
		}
	}
	if got := look(); !strings.Contains(got, "Tell a friend.\nhttps://harts.example/go/bring-a-friend\nThe code HELLO5 takes 5% off for them.") {
		t.Errorf("the letter:\n%s", got)
	}
	links, err := loadGoLinks(root)
	if err != nil || len(links.Links) != 1 {
		t.Errorf("changing it made another link: %+v %v", links, err)
	}
	if err := saveJSON(voucherPath(root), pay.Vouchers{}); err != nil {
		t.Fatal(err)
	}
	s, _ := loadLetters(root)
	if got := look(); strings.Contains(got, "HELLO5") || !strings.Contains(got, "/go/bring-a-friend") {
		t.Errorf("a dead code is passed on:\n%s", got)
	}
	if now := friendNow(root, s); !strings.Contains(now.Problem, "has ended") {
		t.Errorf("nobody is told: %+v", now)
	}
	// Sent, and not only shown.
	var got []mail.Message
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m); return nil }
	t.Cleanup(func() { deliverMail = old })
	if n, err := testLetters(root, "dana@example.com", dana); err != nil || n != 5 || !strings.Contains(got[4].HTML, "/go/bring-a-friend") {
		t.Errorf("sent %d %v", n, err)
	}
	if err := setFriend(root, false, friendOf("", "", ""), dana); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(look(), "/go/") {
		t.Error("still offered after it was turned off")
	}
}

// A shop's products are in the lists that shopping searches read, once the
// site has its https address, and the owner is told which are not and why.
func TestAShopsProductsAreListedForShoppingSearches(t *testing.T) {
	root, _ := shopStore(t)
	served := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		siteAsServed(t, root).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w := served("/products.xml"); w.Code != http.StatusNotFound {
		t.Errorf("a list of addresses nobody can open: %d", w.Code)
	}
	setSite(t, root)
	f, err := foundSite(root)
	if err != nil || f.Listed == 0 {
		t.Fatalf("%+v %v", f, err)
	}
	w := served("/products.xml")
	if w.Code != http.StatusOK || strings.Count(w.Body.String(), "<item>") != f.Listed || !strings.Contains(w.Body.String(), "<g:price>") {
		t.Errorf("%d, %d in the list and %d said:\n%.600s", w.Code, strings.Count(w.Body.String(), "<item>"), f.Listed, w.Body)
	}
	// The one that has to say where a shop sells waits to be told.
	if w := served("/products.jsonl"); w.Code != http.StatusNotFound {
		t.Errorf("a list for nowhere: %d", w.Code)
	}
	if on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe, ShipTo: []string{"GB", "US"}}, "", asAdmin("dana")); err != nil || !on {
		t.Fatal(on, err)
	}
	w = served("/products.jsonl")
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	if w.Code != http.StatusOK || len(lines) != f.Listed {
		t.Fatalf("%d with %d lines, not %d", w.Code, len(lines), f.Listed)
	}
	var one map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &one); err != nil || one["item_id"] == "" || !strings.HasPrefix(one["url"].(string), "https://harts.example/") {
		t.Errorf("the first line: %v %v", err, one)
	}
	srv := buildMCP(root, storeAt(t, root), asAdmin("dana"), "")
	if said, err := callTool(t, srv, "quilzo_read", "found_check", map[string]any{}); err != nil || !strings.Contains(said, `"products_in_shopping_lists"`) {
		t.Errorf("the assistant is told %v %.300s", err, said)
	}

	// Somebody's own assistant is told the same, and the site can show OpenAI
	// whose it is.
	if a := siteAsked(root, f); a.At != "https://harts.example/mcp" || !a.Sells || a.Free || a.Proof != "" {
		t.Errorf("%+v", a)
	}
	if err := keepProof(root, "<b>word</b>", asAdmin("dana")); err == nil {
		t.Error("anything is served as the word")
	}
	if err := keepProof(root, "abc-123", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if w := served(public.ProofPath); w.Code != http.StatusOK || w.Body.String() != "abc-123" {
		t.Errorf("the word: %d %q", w.Code, w.Body)
	}
	if err := keepProof(root, "", asAdmin("dana")); err != nil || served(public.ProofPath).Code != http.StatusNotFound {
		t.Errorf("taken away: %v", err)
	}
}

func friendOf(words, to, code string) friendSet { return friendSet{&words, &to, &code} }
