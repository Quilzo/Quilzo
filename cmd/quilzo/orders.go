// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/order"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/trade"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// What people order from one person's shop (internal/order), and what the rest
// of the program has to know of it. No command and no tool of a model is here:
// an order is answered by a press in the window and by nothing else.

func ordersDir(root string) string { return filepath.Join(root, "orders") }

func openOrders(root string) *order.Book { return order.Open(ordersDir(root), orderKeys(root)) }

// goodsOnShelf is what is sold, as it stands on the card now and not yet online
// perhaps. This is the one place where orders ask what a product is.
func goodsOnShelf(root string) ([]order.Good, error) {
	goods, err := goodsFor(root)
	if err != nil {
		return nil, err
	}
	have, err := openOrders(root).Counts()
	goods = slices.Clone(goods)
	for i := range goods {
		if f, ok := have[goods[i].ID]; ok {
			goods[i].Have = &f
		}
	}
	return goods, err
}

// lastGoods are the goods of the version they were read from last: the menu asks
// for them with every screen.
var lastGoods struct {
	sync.Mutex
	of    string
	goods []order.Good
}

func goodsFor(root string) ([]order.Good, error) {
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(cfg.Raw("site.catalogue"))
	if name == "" {
		return nil, nil
	}
	set, err := loadListings(root)
	if err != nil {
		return nil, err
	}
	l, ok := set.Get(name)
	if !ok {
		return nil, nil
	}
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	tree, err := draftTree(s)
	if err != nil || tree == "" {
		return nil, err
	}
	of := strings.Join([]string{root, tree, l.Name, l.Collection, strings.Join(l.Fields, ",")}, "\x00")
	lastGoods.Lock()
	defer lastGoods.Unlock()
	if lastGoods.of == of {
		return lastGoods.goods, nil
	}
	idx, err := collection.Build(s, tree, l.Collection, nil)
	if err != nil || idx == nil {
		return nil, err
	}
	rows, _, err := listing.Every(l, idx, nil, prodlist.Most)
	if err != nil {
		return nil, err
	}
	var goods []order.Good
	for _, row := range rows {
		// What is paid again every month is not a thing in a parcel.
		if o, ok := pay.OfferOf(row); ok && o.Interval == "" {
			goods = append(goods, order.Good{ID: o.ID, Name: o.Title, Price: o.Amount, Currency: o.Currency})
		}
	}
	lastGoods.of, lastGoods.goods = of, goods
	return goods, nil
}

// orderYears is how long who bought something is kept, by the country of the
// shop: as long as it has to be able to show what it sold.
func orderYears(d *business.Details) int {
	if d != nil {
		if n := map[string]int{"NP": 5, "DE": 8, "GB": 6, "US": 3}[d.Country]; n > 0 {
			return n
		}
	}
	return 5
}

func orderKeeps(root string) (order.Keeps, error) {
	d, err := loadBusiness(root)
	return order.Keeps{Years: orderYears(d)}, err
}

// orderShop is who sells, as it stands on the web app too.
func orderShop(root string) order.Shop {
	d, err := loadBusiness(root)
	out := order.Shop{Name: siteName(root), Years: orderYears(d)}
	if err != nil || d == nil {
		return out
	}
	if d.Name != "" {
		out.Name = d.Name
	}
	out.Phone, out.Email = d.Phone, d.Email
	if d.Reach == business.Visit {
		out.Address = d.Where()
	}
	in := trade.In(d.Country)
	out.Give, out.Keep = in.Give, in.Keep
	if c, err := loadShopCard(root); err == nil && c != nil && in.Sells {
		out.Wrong = c.Wrong
		if in.Number != "" {
			out.Number = c.Number
		}
	}
	return out
}

// orderDone is what a step is called in the record of what was done.
var orderDone = map[order.Step]string{order.Take: "order.taken", order.MakeDone: "order.ready", order.Send: "order.sent", order.HandOver: "order.handed",
	order.SayNo: "order.refused", order.GoBack: "order.undone", order.MoneyIn: "order.paid",
	order.NoMoney: "order.unpaid", order.MoneyOut: "order.returned"}

// orderHooks is the screen's way to them.
func orderHooks(root string, signedIn func(admin.Actor) *Caller) *admin.OrderHooks {
	write := func(by admin.Actor, action, what string, err error, more map[string]string) {
		out := audit.Success
		if err != nil {
			out = audit.Failure
		}
		record(root, signedIn(by).auditRecord(action, what, out, more))
	}
	return &admin.OrderHooks{
		Sells: func() bool {
			goods, err := goodsFor(root)
			return err == nil && len(goods) > 0 || openOrders(root).Any()
		},
		Living:   openOrders(root).Living,
		Finished: openOrders(root).Finished,
		Find:     openOrders(root).Find,
		Get:      openOrders(root).Get,
		Step: func(id string, do order.Step, tell order.Telling, by admin.Actor) (order.Order, error) {
			o, err := openOrders(root).Change(id, do, tell)
			// The number says which, and nothing of who.
			write(by, orderDone[do], "/orders/"+o.Number, err, nil)
			return o, err
		},
		Goods: func() ([]order.Good, error) { return goodsOnShelf(root) },
		Count: func(id string, n int, by admin.Actor) error {
			err := openOrders(root).Count(id, n)
			write(by, "order.counted", "/orders", err, map[string]string{"thing": clip(id, 60), "count": strconv.Itoa(n)})
			return err
		},
		Shop: func() order.Shop { return orderShop(root) },
		Card: func() (admin.ShopKept, error) { return shopKept(root) },
		SaveCard: func(pieces map[string]string, c trade.Card, by admin.Actor) error {
			return saveShopCard(root, pieces, c, signedIn(by))
		},
		Clock: shopZone(root),
		Forget: func(id string, by admin.Actor) error {
			err := openOrders(root).Forget(id)
			write(by, "order.forgotten", "/orders", err, map[string]string{"orders": "1"})
			return err
		},
		Keeps: func() (order.Keeps, error) { return orderKeeps(root) },
		Anew: func(by admin.Actor) error {
			err := openOrders(root).Anew()
			write(by, "order.anew", "/orders", err, nil)
			return err
		},
		Locked: keyLock() != nil,
	}
}

// personOrders is every order that names the address.
func personOrders(q *personQuery) (personKept, error) {
	var k personKept
	all, err := openOrders(q.root).All()
	if err != nil {
		return k, err
	}
	keeps, err := orderKeeps(q.root)
	if err != nil {
		return k, err
	}
	var ids []string
	for _, o := range all {
		if !slices.ContainsFunc([]string{o.Who.Email, o.Who.Name, o.Who.To, o.Who.Note}, func(s string) bool { return mailaddr.In(s, q.addr) }) {
			continue
		}
		ids = append(ids, o.ID)
		h := personHeld{What: "an order, " + order.SaidNumber(o.Number), Ref: o.ID, At: o.At, Kept: "until it is finished, and then as the shop has to be able to show it",
			Why: "to hand over what they ordered, and to show what was sold"}
		if end, ok := keeps.Until(o); ok {
			h.Until = keptUntil(end)
		}
		if q.values {
			h.Values = map[string]any{"number": o.Number, "ordered": o.At, "things": o.Lines, "sum": o.Sum, "currency": o.Currency, "state": o.State,
				"name": o.Who.Name, "email": o.Who.Email, "phone": o.Who.Phone, "to": o.Who.To, "note": o.Who.Note}
		}
		k.held = append(k.held, h)
	}
	if len(ids) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n := 0
			for _, id := range ids {
				err := openOrders(q.root).Forget(id)
				if err != nil && !errors.Is(err, order.ErrNone) {
					return personErased{Erased: n}, err
				}
				n++
			}
			record(q.root, c.auditRecord("order.forgotten", "/orders", audit.Success, map[string]string{"orders": strconv.Itoa(n)}))
			return personErased{Erased: n}, nil
		}
	}
	return k, nil
}

// ordersJob is what a day brings to them (order.Sweep). It is a job of its own:
// one order that cannot be read must not keep everything else from being
// forgotten in time. A store without orders is given no folder for them.
func ordersJob(root string) upkeep.Job {
	var swept time.Time
	return upkeep.Job{Name: "orders", Do: func(now time.Time) (int, error) {
		if _, err := os.Stat(ordersDir(root)); err != nil || now.Sub(swept).Abs() < 24*time.Hour {
			return 0, nil
		}
		keeps, err := orderKeeps(root)
		if err != nil {
			return 0, err
		}
		book := openOrders(root)
		book.Now = func() time.Time { return now }
		n, err := book.Sweep(keeps)
		if err == nil {
			swept = now
		}
		return n, err
	}}
}
