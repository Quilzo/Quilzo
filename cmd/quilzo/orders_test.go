// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/order"
	"github.com/quilzo/quilzo/internal/trade"
)

// ordered is an order for the first thing the shop sells, as it would come.
func ordered(t *testing.T, root string, n int) order.Order {
	t.Helper()
	goods, err := goodsOnShelf(root)
	if err != nil || len(goods) == 0 {
		t.Fatalf("%d things are sold: %v", len(goods), err)
	}
	number, err := order.NewNumber(func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	g := goods[0]
	o := order.Order{ID: fmt.Sprintf("%032x", n), Number: number, At: time.Now(), Currency: g.Currency, How: order.Collect, Pay: order.ByHand, Sum: g.Price,
		Lines: []order.Line{{ID: g.ID, Name: g.Name, Count: 1, Price: g.Price}}, Who: order.Who{Name: "Sita Rai", Phone: "+977 984 1112223", Email: "sita@example.com"}}
	got, added, err := openOrders(root).Add(o)
	if err != nil || !added {
		t.Fatal(added, err)
	}
	return got
}

func asDana(admin.Actor) *Caller { return asAdmin("dana") }

// The program knows what is sold, counts it, takes each step on the record
// without a word of who ordered, and forgets and copies orders with all else.
func TestOrdersInTheProgram(t *testing.T) {
	root, _ := shopStore(t)
	h := orderHooks(root, asDana)
	if !h.Sells() {
		t.Fatal("a shop sells nothing")
	}
	if _, err := os.Stat(ordersDir(root)); err == nil {
		t.Error("a shop nobody ordered from has a folder for orders")
	}
	job := ordersJob(root)
	if n, err := job.Do(time.Now()); n != 0 || err != nil {
		t.Error(n, err)
	}
	o, other := ordered(t, root, 1), ordered(t, root, 2)
	thing := o.Lines[0].ID
	if err := h.Count(thing, 1, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Step(o.ID, order.Take, order.Telling{}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Step(other.ID, order.Take, order.Telling{}, admin.Actor{}); err == nil || !strings.Contains(err.Error(), order.SaidNumber(o.Number)) {
		t.Errorf("the last piece is promised twice: %v", err)
	}
	goods, err := h.Goods()
	if err != nil || goods[0].Have == nil || goods[0].Have.Free() != 0 || goods[0].Have.Asked != 1 {
		t.Errorf("%+v %v", goods[0], err)
	}
	log, err := os.ReadFile(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"order.taken", "order.counted", "/orders/" + o.Number} {
		if !strings.Contains(string(log), want) {
			t.Errorf("the record does not say %q", want)
		}
	}
	for _, no := range []string{"Sita", "sita@", "1112223"} {
		if strings.Contains(string(log), no) {
			t.Errorf("the record says who ordered: %q", no)
		}
	}

	// Somebody asks what is kept of them, and for it to go.
	kept, err := personGather(root, "sita@example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(kept, func(k personKept) bool { return k.store == "orders" })
	if i < 0 || len(kept[i].held) != 2 || kept[i].held[0].Values["number"] == "" {
		t.Fatalf("%+v", kept)
	}
	if _, err := kept[i].erase(asAdmin("dana"), ""); err == nil {
		t.Error("who waits for their order is forgotten")
	}
	for _, x := range []order.Order{o, other} {
		if _, err := h.Step(x.ID, order.SayNo, order.Telling{Why: "It is sold out"}, admin.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := kept[i].erase(asAdmin("dana"), ""); err != nil || got.Erased != 2 {
		t.Errorf("%+v %v", got, err)
	}
	if again, err := personGather(root, "sita@example.com", false); err != nil || len(again[i].held) != 0 {
		t.Errorf("it is still kept: %+v %v", again[i], err)
	}

	// And a month after an order that came to nothing it goes by itself.
	third := ordered(t, root, 3)
	if _, err := job.Do(time.Now().Add(order.AnswerWithin + 31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Get(third.ID); err != nil || got.State != order.Over || got.Who.Name != "" || got.Sum != third.Sum {
		t.Errorf("%+v %v", got, err)
	}
}

// How long is kept what was sold is the country's to say.
func TestHowLongWhoBoughtIsKept(t *testing.T) {
	root, _ := shopStore(t)
	h := orderHooks(root, asDana)
	for country, want := range map[string]int{"": 5, "NP": 5, "US": 3, "DE": 8, "GB": 6, "BD": 5} {
		if err := runBusiness(t, root, "set", "reach=online", "country="+country); err != nil {
			t.Fatal(err)
		}
		if got := h.Shop().Years; got != want {
			t.Errorf("%q: %d years", country, got)
		}
	}
}

// A copy on another computer has every order, and what is left of each thing.
func TestACopyHoldsTheOrders(t *testing.T) {
	root, _ := shopStore(t)
	h := orderHooks(root, asDana)
	o, fresh := ordered(t, root, 1), ordered(t, root, 2)
	if err := h.Count(o.Lines[0].ID, 4, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Step(o.ID, order.Take, order.Telling{}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Step(o.ID, order.HandOver, order.Telling{Paid: true}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	key, _ := backup.NewKey()
	t.Setenv(backupKeyEnv, backup.EncodeKey(key))
	file, into := filepath.Join(t.TempDir(), "store.qzb"), filepath.Join(t.TempDir(), "restored")
	if err := cmdBackup(root, []string{"create", file, "--templates", filepath.Join(root, "templates")}); err != nil {
		t.Fatal(err)
	}
	if err := cmdBackup(root, []string{"restore", file, "--into", into}); err != nil {
		t.Fatal(err)
	}
	there := orderHooks(filepath.Join(into, "store"), asDana)
	got, err := there.Get(o.ID)
	if err != nil || got.State != order.Done || got.Paid == nil || got.Who.Name != "Sita Rai" {
		t.Errorf("%+v %v", got, err)
	}
	if all, err := there.Living(); err != nil || len(all) != 1 || all[0].ID != fresh.ID {
		t.Errorf("%+v %v", all, err)
	}
	goods, err := there.Goods()
	if err != nil || goods[0].Have == nil || goods[0].Have.Free() != 3 {
		t.Errorf("%+v %v", goods[0], err)
	}
}

// What a shop says of itself stands at the foot of every page from the day it
// was written down, and where somebody lives never does.
func TestAboutThisShopAtTheFootOfEveryPage(t *testing.T) {
	root, _ := shopStore(t)
	h := orderHooks(root, asDana)
	const title = "About this shop"
	foot := func(path string) string {
		t.Helper()
		_, after, ok := strings.Cut(servedPage(t, root, path), `<footer class="site-footer">`)
		if !ok {
			t.Fatalf("%s has no foot", path)
		}
		return after
	}
	if err := runBusiness(t, root, "set", "reach=visit", "street=4 Mill Lane", "town=Patan", "country=NP", "phone=+977 980 1234567", "email=maya@example.com"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(foot("/"), title) {
		t.Error("it stands there before anybody wrote it down")
	}
	pieces := map[string]string{"name": "Maya’s <b>pots</b>", "reach": "visit"}
	if err := h.SaveCard(pieces, trade.Card{Number: "PAN 301", Wrong: "You get your money back.", Days: 3}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/shop"} {
		got := foot(path)
		for _, want := range []string{title, "Maya’s &lt;b&gt;pots", "4 Mill Lane", "Patan", "tel:+9779801234567", "mailto:maya@example.com", "PAN 301", "within 3 days", "You get your money back."} {
			if !strings.Contains(got, want) {
				t.Errorf("%s does not say %q: %s", path, want, got)
			}
		}
	}
	paper := h.Shop()
	if paper.Name != "Maya’s <b>pots</b>" || paper.Address == "" || paper.Number != "PAN 301" || paper.Wrong != "You get your money back." {
		t.Errorf("the paper has %+v", paper)
	}
	// From home.
	if err := h.SaveCard(map[string]string{"reach": "online"}, trade.Card{Days: 3}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/shop"} {
		if got := servedPage(t, root, path); strings.Contains(got, "Mill Lane") || !strings.Contains(got, "No shop to visit") {
			t.Errorf("%s says where somebody lives", path)
		}
	}
	if h.Shop().Address != "" {
		t.Error("the paper says where somebody lives")
	}
	// What cannot be kept changes nothing.
	if err := h.SaveCard(map[string]string{"phone": "call me"}, trade.Card{Days: 3}, admin.Actor{}); err == nil {
		t.Error("that is no telephone number")
	}
	if err := h.SaveCard(map[string]string{"phone": "+977 1 5550000"}, trade.Card{Days: 300}, admin.Actor{}); err == nil {
		t.Error("nobody waits for 300 days")
	}
	if kept, err := h.Card(); err != nil || kept.Details.Phone != "+977 980 1234567" || kept.Card.Days != 3 || !kept.Set {
		t.Errorf("%+v %v", kept, err)
	}
	// One that cannot be read takes no page down.
	if err := os.WriteFile(shopCardPath(root), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(foot("/"), title) {
		t.Error("something is said that nobody can read")
	}
	if _, err := h.Card(); err == nil {
		t.Error("the card does not say that it cannot be read")
	}
}
