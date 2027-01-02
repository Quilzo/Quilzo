// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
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
	"github.com/quilzo/quilzo/internal/winkeep"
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
	if err := h.Anew(admin.Actor{}); err == nil {
		t.Error("orders that open are put aside")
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

	// The shop forgets one before its time, and that is on the record.
	early := ordered(t, root, 4)
	if _, err := h.Step(early.ID, order.SayNo, order.Telling{Why: "It is sold out"}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := h.Forget(early.ID, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Get(early.ID); err != nil || !got.Forgotten || got.Who.Name != "" {
		t.Errorf("%+v %v", got, err)
	}
	if k, err := h.Keeps(); err != nil || k.Years != h.Shop().Years {
		t.Errorf("%+v %v", k, err)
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

// Each step that somebody can press has a name in the record of what was done.
func TestEveryPressIsOnTheRecord(t *testing.T) {
	seen := map[string]bool{}
	for _, do := range []order.Step{order.Take, order.MakeDone, order.Send, order.HandOver, order.SayNo, order.GoBack, order.MoneyIn, order.NoMoney, order.MoneyOut} {
		if orderDone[do] == "" || seen[orderDone[do]] {
			t.Errorf("%s is written down as %q", do, orderDone[do])
		}
		seen[orderDone[do]] = true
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

// Who ordered is in no file that opens without the person whose computer it is:
// not in the folder, not in the folder copied away. A copy with a password opens
// on another computer, and is locked there for whoever uses that one.
func TestTheOrdersAreLockedForWhoeverUsesTheComputer(t *testing.T) {
	root, _ := shopStore(t)
	locksWith(t, winkeep.New(t.TempDir()))
	h := orderHooks(root, asDana)
	if !h.Locked {
		t.Error("the screen does not say that they are locked")
	}
	o := ordered(t, root, 1)
	said := func(dir string) (out []string) {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			for _, s := range []string{"Sita", "1112223", "sita@"} {
				if strings.Contains(string(b), s) {
					out = append(out, path)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if in := said(root); len(in) != 0 {
		t.Errorf("who ordered can be read in %q", in)
	}
	locked := func(root string) []byte {
		b, err := os.ReadFile(orderKeyPath(root))
		if err != nil || !strings.HasPrefix(string(b), lockedMark) {
			t.Fatalf("the key is not locked: %v", err)
		}
		return b
	}
	here := locked(root)

	// A disk that fails leaves one small file empty, or takes it away. The other
	// one opens the orders, and both are whole again.
	for _, at := range []string{orderKeyPath(root), filepath.Join(ordersDir(root), order.KeyTwin)} {
		for _, spoil := range []func() error{func() error { return os.WriteFile(at, nil, 0o600) }, func() error { return os.WriteFile(at, []byte(lockedMark+"!!"), 0o600) }, func() error { return os.Remove(at) }} {
			if err := spoil(); err != nil {
				t.Fatal(err)
			}
			lastOrderKey.path = "" // the program is opened again
			if got, err := h.Get(o.ID); err != nil || got.Who.Name != "Sita Rai" {
				t.Errorf("without %s: %+v %v", filepath.Base(at), got, err)
			}
			if b, err := os.ReadFile(at); err != nil || string(b) != string(here) {
				t.Errorf("%s is not as it was: %v", filepath.Base(at), err)
			}
		}
	}

	// A copy, and the same computer and another one that open it.
	key, _ := backup.NewKey()
	t.Setenv(backupKeyEnv, backup.EncodeKey(key))
	file := filepath.Join(t.TempDir(), "store.qzb")
	if err := cmdBackup(root, []string{"create", file, "--templates", filepath.Join(root, "templates")}); err != nil {
		t.Fatal(err)
	}
	locksWith(t, winkeep.New(t.TempDir()))
	into := filepath.Join(t.TempDir(), "restored")
	if err := cmdBackup(root, []string{"restore", file, "--into", into}); err != nil {
		t.Fatal(err)
	}
	there := filepath.Join(into, "store")
	if string(locked(there)) == string(here) {
		t.Error("the key was copied as it lies here")
	}
	if got, err := orderHooks(there, asDana).Get(o.ID); err != nil || got.Who.Name != "Sita Rai" {
		t.Errorf("the copy has %+v %v", got, err)
	}

	// The folder alone, copied to another computer. One changed byte is the
	// same to the lock, and can be had on Windows too.
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(string(here)), lockedMark))
	if err != nil {
		t.Fatal(err)
	}
	sealed[len(sealed)-1] ^= 1
	elsewhere := []byte(lockedMark + base64.StdEncoding.EncodeToString(sealed) + "\n")
	twin := filepath.Join(ordersDir(root), order.KeyTwin)
	for _, at := range []string{orderKeyPath(root), twin} {
		if err := os.WriteFile(at, elsewhere, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := h.Get(o.ID); !errors.Is(err, order.ErrLocked) {
		t.Errorf("it opens: %+v %v", got, err)
	}
	// A copy can still be made of all the rest, and the key that opens nothing
	// is not in it as if it did.
	if srcs, err := backupSources(root, ""); err != nil || slices.ContainsFunc(srcs, func(s backup.Source) bool { return s.Path == "store/"+orderKeyFile }) {
		t.Errorf("a key that opens nothing is in the copy: %v", err)
	}
	if err := h.Anew(admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if got := ordered(t, root, 2); got.Who.Name != "Sita Rai" {
		t.Errorf("%+v", got)
	}
	locked(root)
}

// The pages lead to where people can write to the shop, which the card asks for
// in Nepal, and what has to be given with an order comes from there too.
func TestWhereToComplain(t *testing.T) {
	root, _ := shopStore(t)
	h := orderHooks(root, asDana)
	if err := runBusiness(t, root, "set", "reach=online", "town=Patan", "country=NP", "phone=+977 980 1234567"); err != nil {
		t.Fatal(err)
	}
	kept, err := h.Card()
	if err != nil {
		t.Fatal(err)
	}
	if kept.App.Write == "" || kept.App.Privacy != "" || !slices.Contains(trade.Missing(kept.Details, kept.Card, kept.App), "a page about privacy") {
		t.Fatalf("the shop has a form and no page about privacy: %+v", kept.App)
	}
	page := filepath.Join(t.TempDir(), "page.json")
	if err := os.WriteFile(page, []byte(`{"title":"Our privacy policy","body":"We keep little."}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdAdd(root, []string{"what-we-keep=" + page, "-m", "privacy"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdPublish(root, []string{"--no-a11y-check", "--force-unmarked", "--reason", "this page has no layout"}); err != nil {
		t.Fatal(err)
	}
	if kept, err = h.Card(); err != nil || kept.App.Privacy != "/what-we-keep" {
		t.Errorf("%+v %v", kept.App, err)
	}
	if err := h.SaveCard(nil, trade.Card{Number: "12/2083", Days: 3}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	home := servedPage(t, root, "/")
	if want := `<dt>Complaints</dt><dd><a href="` + kept.App.Write + `">`; !strings.Contains(home, want) {
		t.Errorf("%q is not there", want)
	}
	if !strings.Contains(servedPage(t, root, kept.App.Write), "<form") {
		t.Errorf("%s has no form", kept.App.Write)
	}
	if shop := h.Shop(); shop.Give != trade.In("NP").Give || shop.Give == "" || shop.Keep == "" {
		t.Errorf("%+v", shop)
	}
	// A form that takes nothing any more is nowhere to write to.
	if err := os.Remove(formsPath(root)); err != nil {
		t.Fatal(err)
	}
	if kept, err = h.Card(); err != nil || kept.App.Write != "" {
		t.Errorf("%+v %v", kept.App, err)
	}
	if strings.Contains(servedPage(t, root, "/"), "Complaints") {
		t.Error("it leads nowhere")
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
	// Who has nothing to sell any more is no shop.
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	// Programs that shop are offered the same list, and it goes first.
	if err := cmdConfig(root, []string{"set", "ucp.catalogue", "false"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig(root, []string{"unset", "site.catalogue"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(foot("/"), title) {
		t.Error("it stands there with nothing to sell")
	}
	if err := cmdConfig(root, []string{"set", "site.catalogue", cfg.Raw("site.catalogue")}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(foot("/"), title) {
		t.Error("it does not come back")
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
