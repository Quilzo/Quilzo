// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/order"
	"github.com/quilzo/quilzo/internal/spend"
	"github.com/quilzo/quilzo/internal/trade"
)

// Orders, for one person at their own computer: what people want to buy from
// them, and how far each is. It is in the menu once somebody sells something.
//
// Everything here is a press of that person. No order is said yes or no to by
// the program, by an assistant or from another one's program: nothing but this
// screen asks for it, and the screen asks nobody else.

// OrderHooks is what the screen does with orders.
type OrderHooks struct {
	// Sells is whether something here has a price, or somebody ordered once.
	Sells func() bool
	// Living are those that somebody still has to do something for, Finished
	// the last that came to an end, and Find the ones with a number.
	Living   func() ([]order.Order, error)
	Finished func(most int) (all []order.Order, more bool, err error)
	Find     func(typed string) ([]order.Order, error)
	Get      func(id string) (order.Order, error)
	Step     func(id string, do order.Step, tell order.Telling, by Actor) (order.Order, error)
	// Goods is what is sold, each with how many there are, and Count writes
	// down how many of one somebody counted; below nothing is that it can
	// always be made.
	Goods func() ([]order.Good, error)
	Count func(id string, n int, by Actor) error
	// Shop is who sells, for the paper, and Years how long who bought is kept.
	Shop func() order.Shop
	// Keeps is when who bought something is forgotten by itself, and Forget does
	// it before that.
	Keeps  func() (order.Keeps, error)
	Forget func(id string, by Actor) error
	// Locked is that the orders open only for the person who is signed in to
	// this computer, and Anew begins an empty list where they do not open.
	Locked bool
	Anew   func(by Actor) error
	// Card is what the shop says of itself, and SaveCard keeps it: pieces of
	// the business's details, and what only a shop is asked for.
	Card     func() (ShopKept, error)
	SaveCard func(pieces map[string]string, c trade.Card, by Actor) error
	// Clock is the shop's own.
	Clock func() *time.Location
}

const (
	ordersPath  = "/orders"
	finishedNow = 20
)

// orderStep is one thing that somebody can press for an order.
type orderStep struct {
	Do, Label string
	// Main is the one that comes next.
	Main bool
	// Paid is that the money changes hands with it.
	Paid bool
	// Ask is a question before it, with the word for yes.
	Ask string
}

// orderRow is an order as the screen shows it.
type orderRow struct {
	order.Order
	Number, When, Sum, Post string
	Lines                   []orderLine
	// New is that it came since somebody looked, and Twice the number of
	// another that asks for the same.
	New   bool
	Twice string
	// Gone is that nothing came of it.
	Gone bool
	// State is how far it is, in words, and Money how it is with the money.
	State, Money string
	Steps        []orderStep
	SayNo        bool
	// Parcel asks for the number of one.
	Parcel string
	Dial   string
	Write  string
	// Copy is all of it as text.
	Copy string
	// Give is what the shop has to give with it, Until the day on which who it
	// was is forgotten by itself, and Keep why not before that.
	Give, Until, Keep string
}

type orderLine struct {
	Count     int
	Name, Sum string
	// Pieces is how many there are: "3 on the shelf, 1 promised, 4 more asked for."
	Pieces string
	Few    bool
}

// orderNo are the reasons for a no that are said most.
var orderNo = []string{"It is sold out", "We do not go there", "We cannot do it by then", "We could not reach you"}

func (s *Server) ordersHere(w http.ResponseWriter, r *http.Request) (principal, bool) {
	if s.Desk == nil {
		http.NotFound(w, r)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActEditDraft, "/") {
		return p, false
	}
	if s.Orders == nil {
		s.unwired(w, r, p, "Orders", "orders")
		return p, false
	}
	// Names, telephone numbers and where people live: never kept by a browser.
	w.Header().Set("Cache-Control", "no-store")
	return p, true
}

func (s *Server) handleOrders(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ordersHere(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	s.ordersPage(w, r, p, map[string]any{"Message": q.Get("m"), "Error": q.Get("e")})
}

func (s *Server) ordersPage(w http.ResponseWriter, r *http.Request, p principal, data map[string]any) {
	data["Waits"] = waitsAt("orders")
	data["Title"], data["Nav"], data["Principal"] = "Orders", "orders", p
	now := time.Now().In(s.Orders.Clock())
	since := s.newSince(r, p, "orders", true)
	var faults []error
	goods, err := s.Orders.Goods()
	faults = append(faults, err)
	living, err := s.Orders.Living()
	faults = append(faults, err)
	done, more, err := s.Orders.Finished(finishedNow)
	faults = append(faults, err)
	data["Shut"] = errors.Is(err, order.ErrLocked)
	shop := s.Orders.Shop()
	keeps, err := s.Orders.Keeps()
	faults = append(faults, err)

	rows := func(all []order.Order) []orderRow {
		out := make([]orderRow, 0, len(all))
		for _, o := range all {
			row := s.orderRow(o, goods, now)
			row.New = o.State == order.New && o.Came.After(since)
			row.Twice = sameAgain(o, living)
			if o.State == order.Taken || o.State == order.Ready || o.State == order.Sent {
				row.Give = shop.Give
			}
			if end, ok := keeps.Until(o); ok && !o.Forgotten {
				row.Until = end.In(now.Location()).Format("2 January 2006")
				if o.State == order.Done || o.Paid != nil && o.Returned == nil {
					row.Keep = shop.Keep
				}
			}
			out = append(out, row)
		}
		return out
	}
	if typed := strings.TrimSpace(r.URL.Query().Get("number")); typed != "" {
		data["Typed"] = clip(typed, 40)
		found, err := s.Orders.Find(typed)
		if err != nil {
			data["NotFound"] = orderFault(err.Error())
		}
		data["Found"] = rows(found)
	}
	// One list with the new ones first, each group in the order they came, and
	// one way through it, however many there are.
	slices.SortStableFunc(living, func(a, b order.Order) int {
		return map[bool]int{true: 0, false: 1}[a.State == order.New] - map[bool]int{true: 0, false: 1}[b.State == order.New]
	})
	fresh := 0
	for _, o := range living {
		if o.State == order.New {
			fresh++
		}
	}
	page := paginate(r, len(living), PageSize)
	from, to := page.slice(len(living))
	shown := rows(living[from:to])
	cut := slices.IndexFunc(shown, func(o orderRow) bool { return o.Order.State != order.New })
	if cut < 0 {
		cut = len(shown)
	}
	data["New"], data["ToDo"], data["NewAll"], data["ToDoAll"] = shown[:cut], shown[cut:], fresh, len(living)-fresh
	data["Paging"], data["PagePath"] = page, ordersPath
	data["Finished"], data["More"] = rows(done), more
	data["None"] = len(living)+len(done) == 0 && data["Typed"] == nil
	data["Goods"], data["Years"], data["Keep"], data["Locked"] = s.goodRows(goods), shop.Years, shop.Keep, s.Orders.Locked
	data["No"] = orderNo
	var says []string
	for _, err := range faults {
		if err != nil {
			says = append(says, strings.Split(err.Error(), "\n")...)
		}
	}
	for i := range says {
		says[i] = orderFault(says[i])
	}
	slices.Sort(says)
	says = slices.Compact(says) // each list says it of its own
	data["Faults"] = says
	s.render(w, r, "orders.html", data)
}

// orderFault is what is in the way, as a sentence.
func orderFault(s string) string {
	if strings.HasSuffix(s, "?") {
		return sentenceCase(s)
	}
	return asNotice(s)
}

// drawnOrder is one of them for the template: At is where on the page it is
// drawn, which is part of every name in it.
type drawnOrder struct {
	O  orderRow
	No []string
	At string
}

// orderRow is how an order is said.
func (s *Server) orderRow(o order.Order, goods []order.Good, now time.Time) orderRow {
	said := func(n int64) string { return spend.Said(n, o.Currency) }
	row := orderRow{Order: o, Number: order.SaidNumber(o.Number), When: saidWhen(o.At, now), Sum: said(o.Sum), Dial: dial(o.Who.Phone),
		Write: writeTo(o.Who.Email, "your order "+order.SaidNumber(o.Number)), Parcel: o.Parcel}
	row.Gone = !o.State.Living() && o.State != order.Done
	if o.Post > 0 {
		row.Post = said(o.Post)
	}
	for _, l := range o.Lines {
		line := orderLine{Count: l.Count, Name: l.Name, Sum: said(l.Price * int64(l.Count))}
		if i := slices.IndexFunc(goods, func(g order.Good) bool { return g.ID == l.ID }); i >= 0 && o.State == order.New && goods[i].Have != nil {
			line.Pieces, line.Few = pieces(*goods[i].Have, l.Count), goods[i].Have.Free() < l.Count
		}
		row.Lines = append(row.Lines, line)
	}
	day := func(t time.Time) string { return strings.TrimSpace(saidDay(t.In(now.Location()), now)) }
	on := func(t time.Time) string {
		if d := day(t); d != "" {
			return d
		}
		return "today"
	}
	switch o.State {
	case order.Taken:
		if row.State = "You said yes " + on(o.Changed); o.Day != "" {
			t, _ := time.ParseInLocation(time.DateOnly, o.Day, now.Location())
			row.State += ", for " + t.Format("Monday 2 January")
		}
	case order.Ready:
		row.State = "Ready since " + strings.TrimPrefix(on(o.Changed), "on ")
	case order.Sent:
		row.State = "Sent " + on(o.Changed)
	case order.Done:
		row.State = "Handed over " + on(o.Changed)
	case order.No:
		row.State = "You said no " + on(o.Changed)
	case order.Cancelled:
		row.State = "They took it back " + on(o.Changed)
	case order.Over:
		row.State = "Nobody answered for 7 days"
	}
	switch {
	case o.Returned != nil:
		row.Money = "You gave the money back " + on(*o.Returned)
	case o.Paid != nil && !o.State.Living() && o.State != order.Done:
		row.Money = "Their " + row.Sum + " came. Give it back."
	case o.Paid != nil:
		row.Money = "Paid " + on(*o.Paid)
	case row.Gone: // and nobody pays for it
	case o.State == order.Done:
		row.Money = "Not paid yet"
	case o.Pay == order.ByBank:
		row.Money = "They pay by bank"
	default:
		row.Money = "They pay when they get it"
	}
	row.Steps, row.SayNo = orderSteps(o, row.Sum, now), o.Can(order.SayNo, now)
	row.Copy = orderText(row)
	return row
}

// orderSteps are the presses that are left for an order, the one that comes next
// first. Each is asked of the table of states, so none is shown that would be
// refused.
func orderSteps(o order.Order, sum string, now time.Time) []orderStep {
	var out []orderStep
	add := func(do order.Step, label string, change func(*orderStep)) {
		if !o.Can(do, now) {
			return
		}
		st := orderStep{Do: string(do), Label: label}
		if change != nil {
			change(&st)
		}
		out = append(out, st)
	}
	main := func(st *orderStep) { st.Main = true }
	add(order.Take, "Take it", main)
	add(order.MakeDone, "It is ready", main)
	add(order.Send, "I have sent it", main)
	byHand := o.Pay == order.ByHand && o.Paid == nil
	if byHand {
		add(order.HandOver, "Handed over and paid", func(st *orderStep) { st.Main, st.Paid = o.State != order.Taken, true })
	} else {
		add(order.HandOver, "Handed over", func(st *orderStep) { st.Main = o.State != order.Taken })
	}
	switch {
	case o.Pay == order.ByBank:
		add(order.MoneyIn, "The money came", func(st *orderStep) { st.Ask = "Did you see " + sum + " in your bank app?" })
	case o.State == order.Done:
		add(order.MoneyIn, "They paid", nil)
	}
	if o.Paid != nil {
		add(order.MoneyOut, "I gave the money back", nil)
		add(order.NoMoney, "The money did not come", nil)
	}
	add(order.GoBack, "That was a mistake", nil)
	return out
}

// pieces is how many there are of something, as an order for it says it.
func pieces(f order.Free, mine int) string {
	says := []string{strconv.Itoa(f.Counted) + " on the shelf"}
	if f.Promised > 0 {
		says = append(says, strconv.Itoa(f.Promised)+" promised")
	}
	if more := f.Asked - mine; more > 0 {
		says = append(says, strconv.Itoa(more)+" more asked for")
	}
	return strings.Join(says, ", ") + "."
}

// sameAgain is the number of another living order that asks for the same things
// for the same telephone within a day: the button was pressed twice, or a page
// was opened twice. It is for the shop to see, and nothing is done about it.
func sameAgain(o order.Order, living []order.Order) string {
	if !o.State.Living() || o.Who.Phone == "" {
		return ""
	}
	for _, other := range living {
		if other.ID == o.ID || dial(other.Who.Phone) != dial(o.Who.Phone) || other.At.Sub(o.At).Abs() > 24*time.Hour || len(other.Lines) != len(o.Lines) {
			continue
		}
		if slices.EqualFunc(other.Lines, o.Lines, func(a, b order.Line) bool { return a.ID == b.ID && a.Count == b.Count }) {
			return order.SaidNumber(other.Number)
		}
	}
	return ""
}

// orderText is an order as text, to put into a note or a message.
func orderText(o orderRow) string {
	var b strings.Builder
	line := func(s ...string) { b.WriteString(strings.TrimSpace(strings.Join(s, " ")) + "\n") }
	line("Order", o.Number)
	for _, l := range o.Lines {
		line(strconv.Itoa(l.Count), "×", l.Name+",", l.Sum)
	}
	if o.Post != "" {
		line("Sending,", o.Post)
	}
	line("Together", o.Sum)
	for _, s := range []string{o.Who.Name, o.Who.Phone, o.Who.Email, o.Who.To, o.Who.Note} {
		if s != "" {
			line(s)
		}
	}
	return strings.TrimSpace(b.String())
}

// goodRow is one thing in the list of how many there are.
type goodRow struct {
	ID, Name, Price, Says, N string
}

func (s *Server) goodRows(goods []order.Good) []goodRow {
	out := make([]goodRow, 0, len(goods))
	for _, g := range goods {
		row := goodRow{ID: g.ID, Name: g.Name, Price: spend.Said(g.Price, g.Currency), Says: "You can always make more."}
		if g.Have != nil {
			row.N, row.Says = strconv.Itoa(g.Have.Counted), pieces(*g.Have, 0)
			if g.Have.Free() == 0 {
				row.Says += " None left to promise."
			}
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) handleOrdersAct(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ordersHere(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := func(msg, at string, err error) {
		v := url.Values{}
		if err != nil {
			v.Set("e", orderFault(err.Error()))
		} else {
			v.Set("m", msg)
		}
		to := ordersPath + "?" + v.Encode()
		if at != "" {
			to += "#o-" + at
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
	do, id := r.FormValue("do"), r.FormValue("id")
	switch do {
	case "count":
		said, err := s.countGoods(r, p)
		back(said, "", err)
		return
	case "anew":
		back("Your list is empty now. The old orders lie beside it, locked. Count once more how many you have.", "", s.Orders.Anew(p.actor()))
		return
	case "forget":
		back("Who it was is forgotten.", id, s.Orders.Forget(id, p.actor()))
		return
	}
	tell := order.Telling{Why: r.FormValue("why"), Day: r.FormValue("day"), Parcel: r.FormValue("parcel"), Paid: r.FormValue("paid") == "1"}
	if order.Step(do) == order.SayNo {
		if own := strings.TrimSpace(r.FormValue("own")); tell.Why == "" || tell.Why == "own" {
			tell.Why = own
		}
		if tell.Why == "" {
			back("", id, errors.New("say why not: choose a reason, or write your own"))
			return
		}
	}
	if !slices.Contains(ownSteps, order.Step(do)) {
		http.NotFound(w, r)
		return
	}
	o, err := s.Orders.Step(id, order.Step(do), tell, p.actor())
	if err != nil {
		back("", id, err)
		return
	}
	back(orderSaid(o, order.Step(do)), id, nil)
}

// ownSteps are the steps that the person here takes. That a buyer took an order
// back is for the buyer to say, and that one is over for the clock.
var ownSteps = []order.Step{order.Take, order.MakeDone, order.Send, order.HandOver, order.SayNo, order.GoBack, order.MoneyIn, order.NoMoney, order.MoneyOut}

// orderSaid is what stands on top after a press.
func orderSaid(o order.Order, do order.Step) string {
	// The number and never the name: this goes through the address, which the
	// window remembers.
	n, tell := order.SaidNumber(o.Number), " Tell them yourself: nothing is sent to them."
	switch do {
	case order.Take:
		return "You said yes to " + n + "." + tell
	case order.MakeDone:
		return n + " is ready." + tell
	case order.Send:
		return n + " is on its way." + tell
	case order.HandOver:
		if o.Paid != nil {
			return n + " is handed over and paid."
		}
		return n + " is handed over. The money has not come yet."
	case order.SayNo:
		said := "You said no to " + n + "." + tell
		if o.Paid != nil && o.Returned == nil {
			said += " Their money came: give it back."
		}
		return said
	case order.MoneyIn:
		return "The money for " + n + " came."
	case order.NoMoney:
		return "Written down: the money for " + n + " has not come."
	case order.MoneyOut:
		return "Written down: you gave the money for " + n + " back."
	}
	return n + " is as it was before."
}

// countGoods writes down what was changed in the boxes, and nothing of what
// stands there as it was: a count is from the moment somebody counted.
func (s *Server) countGoods(r *http.Request, p principal) (string, error) {
	goods, err := s.Orders.Goods()
	if err != nil {
		return "", err
	}
	type count struct {
		id string
		n  int
	}
	var all []count
	for _, g := range goods {
		typed, was := strings.TrimSpace(r.PostFormValue("n-"+g.ID)), r.PostFormValue("was-"+g.ID)
		if _, asked := r.PostForm["n-"+g.ID]; !asked || typed == was {
			continue
		}
		n := -1
		if typed != "" {
			if n, err = strconv.Atoi(typed); err != nil || n < 0 {
				return "", errors.New("write how many “" + g.Name + "” there are in figures, such as 12, or leave it empty. Nothing was changed")
			}
		}
		all = append(all, count{g.ID, n})
	}
	for _, c := range all {
		if err := s.Orders.Count(c.id, c.n, p.actor()); err != nil {
			return "", err
		}
	}
	if len(all) == 0 {
		return "Nothing was different.", nil
	}
	return "Saved.", nil
}

// handleOrderPaper is the paper that goes into the parcel, alone on its page so
// that it is all that is printed.
func (s *Server) handleOrderPaper(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ordersHere(w, r)
	if !ok {
		return
	}
	o, err := s.Orders.Get(r.URL.Query().Get("id"))
	if err != nil {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusNotFound, "Title": "Orders", "Nav": "orders", "Principal": p,
			"Heading": "This order is not here", "Body": orderFault(err.Error())})
		return
	}
	now := time.Now().In(s.Orders.Clock())
	row := s.orderRow(o, nil, now)
	s.render(w, r, "orderpaper.html", map[string]any{"Title": "Your order " + row.Number, "Nav": "orders", "Principal": p, "O": row, "Shop": s.Orders.Shop(),
		"Day": o.At.In(now.Location()).Format("2 January 2006"), "Paid": o.Paid != nil && o.Returned == nil, "Collect": o.How == order.Collect})
}
