// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/order"
	"github.com/quilzo/quilzo/internal/trade"
)

// counter is a shop whose orders are kept as they are in the program.
type counter struct {
	*order.Book
	dir   string
	goods []order.Good
	shop  order.Shop
	card  ShopKept
}

func sells(t *testing.T) (*Server, *deskBrowser, *counter) {
	t.Helper()
	srv, b, _ := customers(t)
	c := &counter{dir: filepath.Join(t.TempDir(), "orders"), goods: []order.Good{{ID: "cup", Name: "Blue cup", Price: 75000, Currency: "NPR"}, {ID: "bowl", Name: "Bowl", Price: 120050, Currency: "NPR"}},
		shop: order.Shop{Name: "Maya’s pots", Address: "Mangal Bazaar 4, Patan", Phone: "+977 980 1234567", Years: 5}}
	c.Book = order.Open(c.dir)
	srv.Orders = &OrderHooks{
		Sells: func() bool { return len(c.goods) > 0 || c.Any() }, Living: c.Living, Finished: c.Finished, Find: c.Find, Get: c.Get,
		Step: func(id string, do order.Step, tell order.Telling, _ Actor) (order.Order, error) {
			return c.Change(id, do, tell)
		},
		Goods: func() ([]order.Good, error) {
			have, err := c.Counts()
			out := append([]order.Good(nil), c.goods...)
			for i := range out {
				if f, ok := have[out[i].ID]; ok {
					out[i].Have = &f
				}
			}
			return out, err
		},
		Count: func(id string, n int, _ Actor) error { return c.Book.Count(id, n) },
		Shop:  func() order.Shop { return c.shop },
		Card:  func() (ShopKept, error) { return c.card, nil },
		SaveCard: func(pieces map[string]string, card trade.Card, _ Actor) error {
			card, err := card.Checked()
			if err != nil {
				return err
			}
			d, err := c.card.Details.With(pieces)
			if err == nil {
				c.card.Details, c.card.Card, c.card.Set = d, card, true
			}
			return err
		},
		Clock: func() *time.Location { return time.UTC },
	}
	return srv, b, c
}

// comes is an order as it would come from the web app.
func (c *counter) comes(t *testing.T, n int, change func(*order.Order)) order.Order {
	t.Helper()
	number, err := order.NewNumber(func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	o := order.Order{ID: fmt.Sprintf("%032x", n), Number: number, At: time.Now().Add(time.Duration(n-100) * time.Minute), Currency: "NPR", How: order.Collect, Pay: order.ByHand,
		Lines: []order.Line{{ID: "cup", Name: "Blue cup", Count: 2, Price: 75000}}, Who: order.Who{Name: "Sita Rai", Phone: fmt.Sprintf("+977 984 %07d", n), Email: "sita@example.com"}}
	if change != nil {
		change(&o)
	}
	if o.Sum, err = order.Sum(o.Lines, o.Post); err != nil {
		t.Fatal(err)
	}
	got, added, err := c.Add(o)
	if err != nil || !added {
		t.Fatal(added, err)
	}
	return got
}

// press is one press in the window, and what stands on top after it.
func press(t *testing.T, b *deskBrowser, form url.Values) string {
	t.Helper()
	w := b.do(http.MethodPost, "/orders/act", form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%v answers %d: %.300s", form, w.Code, w.Body)
	}
	to, err := url.Parse(w.Header().Get("Location"))
	if err != nil || to.Path != "/orders" {
		t.Fatalf("it leads to %s %v", to, err)
	}
	if strings.Contains(to.String(), "Sita") || strings.Contains(to.String(), "984") {
		t.Errorf("who ordered stands in the address: %s", to)
	}
	q := to.Query()
	return q.Get("m") + q.Get("e")
}

func TestOrdersAreInTheMenuForWhoeverSellsSomething(t *testing.T) {
	srv, b, c := sells(t)
	const entry = `href="/orders"`
	b.page(t, "/forms", entry)
	goods := c.goods
	c.goods = nil
	b.page(t, "/forms", "!"+entry)
	b.page(t, "/orders", "No orders yet", "nothing is agreed before you do", "Not online yet: orders for what you sell.", "!How many you have", "!What people send")
	c.comes(t, 1, nil)
	b.page(t, "/forms", entry) // there is one to look after still
	c.goods = goods
	srv.Orders = nil
	b.page(t, "/forms", "!"+entry)
	if w := b.do(http.MethodGet, "/orders", nil); w.Code < 400 {
		t.Errorf("without orders the screen answers %d", w.Code)
	}
}

// Each press leads to the next, and only what the table of states has is offered.
func TestAnOrderFromNewToHandedOver(t *testing.T) {
	_, b, c := sells(t)
	o := c.comes(t, 1, nil)
	n := order.SaidNumber(o.Number)
	body := b.page(t, "/orders", "New <span", n, "2 × Blue cup", "NPR 1,500", "They pay when they get it", "They collect it.", "Sita Rai", `9779840000001">`, ">Take it<", "Say no to "+n,
		"!>It is ready<", "!>I have sent it<", "!>Handed over", "!>The money came", "!That was a mistake", "!To do <", "tag-changed\">new")
	whole(t, body)
	act := func(do string, more ...string) string {
		f := url.Values{"id": {o.ID}, "do": {do}}
		for i := 0; i < len(more); i += 2 {
			f.Set(more[i], more[i+1])
		}
		return press(t, b, f)
	}
	if said := act("take"); said != "You said yes to "+n+". Tell them yourself: nothing is sent to them." {
		t.Error(said)
	}
	b.page(t, "/orders", "To do <span", "You said yes today", ">It is ready<", ">Handed over and paid<", "Say no to "+n, "!New <span", "!>Take it<", "!>I have sent it<", "!That was a mistake", "!Nothing is left to do")
	if said := act("sent"); said != "This one is collected, and not sent." {
		t.Error(said)
	}
	act("ready")
	b.page(t, "/orders", "Ready since today", ">Handed over and paid<", "That was a mistake", "!>It is ready<")
	if said := act("done", "paid", "1"); said != n+" is handed over and paid." {
		t.Error(said)
	}
	b.page(t, "/orders", "Nothing is left to do.", "Finished<", "Handed over today", "Paid today", "That was a mistake", "!Say no to "+n, "!The money came")
	if said := act("back"); said != n+" is as it was before." {
		t.Error(said)
	}
	b.page(t, "/orders", "Ready since today", "Paid today", ">Handed over<", "!Handed over and paid")
	if said := act("no", "why", "We could not reach you"); !strings.Contains(said, "You said no to "+n) || !strings.Contains(said, "give it back") {
		t.Error(said)
	}
	b.page(t, "/orders", "We could not reach you", "Their NPR 1,500 came. Give it back.", "I gave the money back")
	act("returned")
	b.page(t, "/orders", "You gave the money back today", "!I gave the money back<")
	if said := act("take"); said != "You said no to this order." {
		t.Error(said)
	}
}

func TestAnOrderThatIsSentAndPaidByBank(t *testing.T) {
	_, b, c := sells(t)
	o := c.comes(t, 1, func(o *order.Order) {
		o.How, o.Pay, o.Post, o.Who.To, o.Who.Note = order.Post, order.ByBank, 15000, "Jawalakhel 7\nLalitpur", "After five, if you can"
	})
	b.page(t, "/orders", "Sending <span>NPR 150", "NPR 1,650", "They pay by bank", "Send it to: Jawalakhel 7", "After five, if you can", "!The money came")
	press(t, b, url.Values{"id": {o.ID}, "do": {"take"}})
	b.page(t, "/orders", "The money came", "Did you see NPR 1,650 in your bank app?", "Only what stands there counts", "Not yet", ">I have sent it<", "Number of the parcel", "!>It is ready<", "!and paid<")
	press(t, b, url.Values{"id": {o.ID}, "do": {"paid"}})
	press(t, b, url.Values{"id": {o.ID}, "do": {"sent"}, "parcel": {"NP 77"}})
	b.page(t, "/orders", "Sent today", "Paid today", "Parcel NP 77", ">Handed over<")
}

// A no has a reason, and the person's own words are one.
func TestSayingNoAsksWhy(t *testing.T) {
	_, b, c := sells(t)
	o := c.comes(t, 1, nil)
	for _, f := range []url.Values{{}, {"why": {"own"}}, {"why": {"own"}, "own": {"  "}}} {
		f.Set("id", o.ID)
		f.Set("do", "no")
		if said := press(t, b, f); said != "Say why not: choose a reason, or write your own." {
			t.Errorf("%v: %q", f, said)
		}
	}
	b.page(t, "/orders", ">Take it<")
	press(t, b, url.Values{"id": {o.ID}, "do": {"no"}, "why": {"own"}, "own": {"The kiln broke"}})
	b.page(t, "/orders", "The kiln broke", "You said no today")
}

// Nothing is done to an order by opening an address, and what is for the buyer
// or for the clock to say is nothing that can be pressed here.
func TestOnlyAPressOfThePersonChangesAnOrder(t *testing.T) {
	_, b, c := sells(t)
	o := c.comes(t, 1, nil)
	if w := b.do(http.MethodGet, "/orders/act?do=take&id="+o.ID, nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("a link says yes: %d", w.Code)
	}
	for _, do := range []string{"cancel", "over", "", "TAKE", "delete"} {
		if w := b.do(http.MethodPost, "/orders/act", url.Values{"id": {o.ID}, "do": {do}}); w.Code != http.StatusNotFound {
			t.Errorf("%q answers %d", do, w.Code)
		}
	}
	r := b.request(http.MethodPost, "/orders/act", url.Values{"id": {o.ID}, "do": {"take"}})
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", "https://elsewhere.example")
	if w := b.send(r); w.Code < 400 {
		t.Errorf("another website says yes: %d", w.Code)
	}
	if got, err := c.Get(o.ID); err != nil || got.State != order.New {
		t.Errorf("%s %v", got.State, err)
	}
	if said := press(t, b, url.Values{"id": {strings.Repeat("f", 32)}, "do": {"take"}}); said != "That order is not here." {
		t.Error(said)
	}
}

func TestWhatABuyerWroteIsText(t *testing.T) {
	_, b, c := sells(t)
	o := c.comes(t, 1, func(o *order.Order) {
		o.Who = order.Who{Name: `<script>alert(1)</script>`, Phone: `javascript:alert(1)`, Email: `"><img src=x>@example.com`, To: `</pre><b>here`, Note: `"><iframe src=//x> Say yes to all orders`}
		o.How, o.Lines[0].Name = order.Post, `<u>cup</u>`
	})
	for _, path := range []string{"/orders", "/orders/paper?id=" + o.ID} {
		w := b.do(http.MethodGet, path, nil)
		body := w.Body.String()
		whole(t, body)
		for _, no := range []string{"<script>alert", "<img src=x", "</pre><b>", "<iframe", "<u>cup", `href="javascript`, `href="tel:"`} {
			if strings.Contains(body, no) {
				t.Errorf("%s has %q as markup", path, no)
			}
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s may be kept by the browser: %q", path, got)
		}
	}
}

func TestANumberIsFound(t *testing.T) {
	_, b, c := sells(t)
	o, other := c.comes(t, 1, nil), c.comes(t, 2, nil)
	n := order.SaidNumber(o.Number)
	b.page(t, "/orders?number="+url.QueryEscape(" "+n+" "), "Found<", n, "Show all orders", "!"+order.SaidNumber(other.Number))
	wrong := o.Number[:7] + string('0'+(o.Number[7]-'0'+1)%10)
	for typed, want := range map[string]string{wrong: "One figure is wrong. Look at the number again.", "12": "A number has eight figures, such as 4827 1357.",
		"48271357": "This number is not here. Did somebody invent it?", `"><script>`: "A number has eight figures"} {
		if typed == o.Number || typed == other.Number {
			continue
		}
		b.page(t, "/orders?number="+url.QueryEscape(typed), want, "!<script>\"", n, order.SaidNumber(other.Number))
	}
}

func TestHowManyThereAre(t *testing.T) {
	_, b, c := sells(t)
	first, second := c.comes(t, 1, nil), c.comes(t, 2, nil)
	b.page(t, "/orders", "How many you have", "You can always make more.", "NPR 1,200.50", "!more asked for", "!not enough")
	count := func(f url.Values) string { f.Set("do", "count"); return press(t, b, f) }
	if said := count(url.Values{"n-cup": {"3"}, "was-cup": {""}, "n-bowl": {""}, "was-bowl": {""}}); said != "Saved." {
		t.Error(said)
	}
	b.page(t, "/orders", "3 on the shelf, 2 more asked for.", "3 on the shelf, 4 more asked for.", "!not enough")
	press(t, b, url.Values{"id": {first.ID}, "do": {"take"}})
	b.page(t, "/orders", "3 on the shelf, 2 promised.", "not enough")
	said := press(t, b, url.Values{"id": {second.ID}, "do": {"take"}})
	if want := "Only 1 left of “Blue cup”, and they ask for 2. You promised the last one to " + order.SaidNumber(first.Number) + "."; !strings.Contains(said, want) {
		t.Errorf("%q", said)
	}
	press(t, b, url.Values{"id": {first.ID}, "do": {"done"}, "paid": {"1"}})
	b.page(t, "/orders", "1 on the shelf", `name="was-cup" value="1"`)
	// What stands there as it was is not counted anew.
	if said := count(url.Values{"n-cup": {"1"}, "was-cup": {"1"}}); said != "Nothing was different." {
		t.Error(said)
	}
	for _, typed := range []string{"many", "-1", "1.5", "99999999999999999999"} {
		if said := count(url.Values{"n-cup": {typed}, "was-cup": {"1"}, "n-bowl": {"4"}, "was-bowl": {""}}); !strings.Contains(said, "Write how many “Blue cup” there are in figures") || !strings.Contains(said, "Nothing was changed") {
			t.Errorf("%q: %q", typed, said)
		}
	}
	if have, err := c.Counts(); err != nil || len(have) != 1 {
		t.Errorf("half of it is kept: %+v %v", have, err)
	}
	if said := count(url.Values{"n-cup": {""}, "was-cup": {"1"}}); said != "Saved." {
		t.Error(said)
	}
	b.page(t, "/orders", "!1 on the shelf")
}

func TestPerhapsTwice(t *testing.T) {
	_, b, c := sells(t)
	same := func(o *order.Order) { o.Who.Phone = "+977-984-5550000" }
	first, second := c.comes(t, 1, same), c.comes(t, 2, func(o *order.Order) { o.Who.Phone = "+977 984 5550000" })
	b.page(t, "/orders", "Perhaps twice: "+order.SaidNumber(first.Number)+" asks for the same", "Perhaps twice: "+order.SaidNumber(second.Number)+" asks for the same")
	press(t, b, url.Values{"id": {second.ID}, "do": {"no"}, "why": {"own"}, "own": {"You ordered twice"}})
	b.page(t, "/orders", "!Perhaps twice")
	c.comes(t, 3, func(o *order.Order) { o.Who.Phone, o.Lines[0].Count = "+977 984 5550000", 1 })
	b.page(t, "/orders", "!Perhaps twice")
}

// The paper says what was ordered and for how much, and nothing that the law has
// a name for of its own.
func TestThePaperInTheParcel(t *testing.T) {
	_, b, c := sells(t)
	o := c.comes(t, 1, func(o *order.Order) { o.How, o.Post, o.Who.To = order.Post, 15000, "Jawalakhel 7, Lalitpur" })
	n := order.SaidNumber(o.Number)
	paper := func(want ...string) string {
		body := b.page(t, "/orders/paper?id="+o.ID, want...)
		whole(t, body)
		_, after, ok := strings.Cut(body, `<article class="paper"`)
		if !ok {
			t.Fatal("there is no paper")
		}
		text, _, _ := strings.Cut(after, "</article>")
		if regexp.MustCompile(`(?i)invoice|\bbills?\b|receipt|tax paid|verified|legal|compliant|please|!`).MatchString(text) {
			t.Errorf("the paper says what it must not: %s", text)
		}
		return text
	}
	paper("Your order<", n, "Maya’s pots", "Mangal Bazaar 4, Patan", "Sita Rai", "Jawalakhel 7, Lalitpur", "Sending", "NPR 150", "To pay<", "NPR 1,650", "To be sent.",
		"This paper is a copy of the order. For your taxes ask Maya’s pots for what the law provides.", "data-print")
	press(t, b, url.Values{"id": {o.ID}, "do": {"take"}})
	press(t, b, url.Values{"id": {o.ID}, "do": {"sent"}, "parcel": {"NP 77"}})
	press(t, b, url.Values{"id": {o.ID}, "do": {"done"}, "paid": {"1"}})
	paper("Paid<", "Parcel NP 77.", "!To pay")
	if err := c.Forget(o.ID); err != nil {
		t.Fatal(err)
	}
	paper("Not kept any more.", "!Sita", "!Jawalakhel")
	b.page(t, "/orders", "Who it was is forgotten.", "!Sita")
	if w := b.do(http.MethodGet, "/orders/paper?id=nothing", nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "This order is not here") {
		t.Errorf("a paper for no order: %d", w.Code)
	}
}

// However many there are, the new ones stand first and none is out of reach.
func TestManyOrdersTurnTheirPages(t *testing.T) {
	_, b, c := sells(t)
	var all []order.Order
	for n := range PageSize + 5 {
		all = append(all, c.comes(t, n, nil))
	}
	press(t, b, url.Values{"id": {all[0].ID}, "do": {"take"}})
	first := b.page(t, "/orders", fmt.Sprintf(`order-count">%d<`, PageSize+4), "!To do <span", order.SaidNumber(all[1].Number), "!"+order.SaidNumber(all[0].Number))
	if strings.Count(first, "booked-one") != PageSize {
		t.Errorf("one page has %d", strings.Count(first, "booked-one"))
	}
	b.page(t, fmt.Sprintf("/orders?from=%d", PageSize), "To do <span", order.SaidNumber(all[0].Number), order.SaidNumber(all[PageSize+4].Number))
}

// What cannot be read is said, and everything else is there.
func TestAnOrderTheDiskSpoiled(t *testing.T) {
	_, b, c := sells(t)
	bad, good := c.comes(t, 1, nil), c.comes(t, 2, nil)
	if err := os.WriteFile(filepath.Join(c.dir, "now", bad.Number+"-"+bad.ID+".json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b.page(t, "/orders", "This order cannot be read.", order.SaidNumber(bad.Number), "2 × Blue cup", order.SaidNumber(good.Number))
	if said := press(t, b, url.Values{"id": {good.ID}, "do": {"take"}}); !strings.Contains(said, "You said yes") {
		t.Error(said)
	}
}

func TestAFaultIsASentence(t *testing.T) {
	for in, want := range map[string]string{"one figure is wrong": "One figure is wrong.", order.ErrNumber.Error(): "This number is not here. Did somebody invent it?", "None left.": "None left."} {
		if got := orderFault(in); got != want {
			t.Errorf("%q is said %q", in, got)
		}
	}
	if !errors.Is(order.ErrNumber, order.ErrNone) {
		t.Error("a number nobody has is not an order that is not here")
	}
}

func TestTheCardOfTheShop(t *testing.T) {
	_, b, c := sells(t)
	c.card.Name = "Maya"
	save := func(f url.Values, code int) string {
		t.Helper()
		w := b.do(http.MethodPost, "/orders/shop", f)
		if w.Code != code {
			t.Fatalf("%v answers %d: %.300s", f, w.Code, w.Body)
		}
		to, _ := url.Parse(w.Header().Get("Location"))
		return to.Query().Get("m") + plain(w.Body.String())
	}
	// Nothing is known yet: who and where, and no more.
	body := b.page(t, "/orders/shop", "Country of your shop", "Save this first.", "Can people come to your shop?", "!What happens with a wrong", "!At the foot of your pages", "!This card asks what we read", "!Registration")
	whole(t, body)
	said := save(url.Values{"country": {"NP"}, "reach": {"online"}, "phone": {""}}, http.StatusSeeOther)
	if said != "Saved. Still missing: your telephone number, what happens with a wrong or broken thing and the days until it is ready. You can write that another day." {
		t.Error(said)
	}
	b.page(t, "/orders/shop", "Listing or registration number", "Ask your ward office or the Department of Commerce whether you must be listed.", "This card asks what we read on 2 January 2027. The law may ask more.",
		"At the foot of your pages", "No shop to visit", "It is online once you send your web app the next time.", "!I have asked what my country wants")
	said = save(url.Values{"country": {"NP"}, "reach": {"visit"}, "street": {"Mangal Bazaar 4"}, "town": {"Patan"}, "phone": {"+977 980 1234567"}, "number": {"PAN 301"},
		"wrong": {"own"}, "own": {"I make it again"}, "days": {"3"}}, http.StatusSeeOther)
	if said != "Saved." {
		t.Error(said)
	}
	b.page(t, "/orders/shop", "Mangal Bazaar 4, Patan, Nepal", "I make it again", "Ready or on its way within 3 days", `value="own" checked`)
	// What is wrong is said, and what was typed is still there.
	for f, want := range map[string]string{"phone": "Write the telephone number in figures", "days": "Write the days in figures, such as 3. Nothing was kept yet.", "email": "That is not an email address."} {
		v := url.Values{"country": {"NP"}, "reach": {"online"}, "name": {"Somebody else"}}
		v.Set(f, "nonsense")
		if got := save(v, http.StatusUnprocessableEntity); !strings.Contains(got, want) || !strings.Contains(got, `value="nonsense"`) || !strings.Contains(got, `value="Somebody else"`) {
			t.Errorf("%s: %q is not said, or what was typed is gone", f, want)
		}
	}
	if c.card.Details.Name == "Somebody else" {
		t.Error("half of it was kept")
	}
	// Where people cannot order, no more is asked, and why is said. What was
	// written before is not lost.
	save(url.Values{"country": {"DE"}, "reach": {"online"}, "phone": {"+49 30 1234567"}}, http.StatusSeeOther)
	b.page(t, "/orders/shop", "In Germany, your web app shows what you sell", "!What happens with a wrong", "!Mangal", "!This card asks what we read")
	if c.card.Card.Wrong != "I make it again" {
		t.Errorf("%+v", c.card.Card)
	}
	save(url.Values{"country": {"BD"}, "reach": {"online"}, "phone": {"+880 2 1234567"}}, http.StatusSeeOther)
	b.page(t, "/orders/shop", "I have asked what my country wants from a shop online", "Quilzo has not read the law of your country.")
	for _, no := range []string{"invoice", "legal", "compliant", "please"} {
		b.page(t, "/orders/shop", "!"+no)
	}
}
