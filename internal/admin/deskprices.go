// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/site"
)

// Every price of what one person sells, in one table: the one it has beside a
// box for the new one, and one press for all of them. A box that is left empty
// changes nothing. It is a page of its own, because a shop that raises its
// prices reads down a list, and on the card each line has much more on it.

// pricesAt is where it is.
const pricesAt = cardAt + "?prices=1"

// priceRow is one of them.
type priceRow struct {
	ID, Name, Image, Now string
	// Typed is what was written and could not be kept, and Wrong why.
	Typed, Wrong string
}

// showPrices draws the table, with what was typed when it could not be kept.
func (s *Server) showPrices(w http.ResponseWriter, r *http.Request, p principal, typed map[string]string, wrong error) {
	kept, all, err := s.shopNow()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(all) == 0 {
		http.Redirect(w, r, cardAt+"#h-goods", http.StatusSeeOther)
		return
	}
	var box wrongBox
	errors.As(wrong, &box)
	rows := make([]priceRow, 0, len(all))
	for _, g := range all {
		row := priceRow{ID: g.ID, Name: g.Name, Image: g.Image, Now: g.Shown(), Typed: typed[g.ID]}
		if box.field == priceBox(g.ID) {
			row.Wrong = asSentence(wrong)
		}
		rows = append(rows, row)
	}
	data := map[string]any{"Title": "Your prices", "Nav": "found", "Principal": p, "Rows": rows, "Sign": signOf(cmp.Or(goods.Money(all), kept.Home)), "Script": "/card.js"}
	if wrong != nil {
		data["Error"], data["Status"] = "Nothing is changed yet. One of the prices cannot be read: it says below which.", http.StatusUnprocessableEntity
		if box.field == "" || box.field == "shop-country" {
			data["Error"] = asSentence(wrong)
		}
	}
	s.render(w, r, "deskprices.html", data)
}

// asSentence is a refusal as the screen says it.
func asSentence(err error) string { return strings.TrimSuffix(sentenceCase(err.Error()), ".") + "." }

// priceBox is what the box for a price is called where the card keeps it.
func priceBox(id string) string { return "g-" + id + "-price" }

// amounts is that each is an amount of money. On the card a price may be words,
// such as "from 80"; here nobody wants the price of a thing to go for a slip.
func amounts(all []goods.Product, typed map[string]string, money string) error {
	for _, g := range all {
		price := strings.TrimSpace(typed[g.ID])
		if price == "" {
			continue
		}
		var is goods.Product
		if err := is.SetPrice(price, money); err != nil {
			if errors.Is(err, goods.ErrWhichMoney) {
				return errors.New("choose your country on your card first. Then your prices are in its money")
			}
			return boxed(priceBox(g.ID), err)
		}
		if !is.Priced {
			return boxed(priceBox(g.ID), fmt.Errorf("%s is no amount. Write one, such as 4.50", inQuotes(price)))
		}
	}
	return nil
}

// pricesDo changes those that were written, as one thing that can be taken
// back as one.
func (s *Server) pricesDo(w http.ResponseWriter, r *http.Request, p principal) {
	form, typed := url.Values{}, map[string]string{}
	for i, id := range r.PostForm["thing"] {
		if at := r.PostForm["price"]; i < len(at) && strings.TrimSpace(at[i]) != "" {
			typed[id] = at[i]
			form.Add("g", id)
			form.Set("g-"+id+"-id", id)
			form.Set(priceBox(id), at[i])
		}
	}
	say := "You wrote no new price, so every price is as it was."
	if len(typed) > 0 {
		kept, before, err := s.shopNow()
		if err == nil {
			err = amounts(before, typed, cmp.Or(goods.Money(before), kept.Home))
		}
		if err == nil {
			_, err = s.cardSave(p, form)
		}
		if err != nil {
			s.showPrices(w, r, p, typed, err)
			return
		}
		after, err := s.goodsAt(s.Store.GetRef(site.RefDraft), kept.Collection)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		was, n := map[string]string{}, 0
		for _, g := range before {
			was[g.ID] = g.Shown()
		}
		for _, g := range after {
			if g.Shown() != was[g.ID] {
				n++
			}
		}
		switch n {
		case 0:
			say = "Those are the prices you have already."
		case 1:
			say = "One price is changed."
		default:
			say = fmt.Sprintf("%d prices are changed.", n)
		}
	}
	http.Redirect(w, r, cardAt+"?"+url.Values{"m": {say}}.Encode()+"#h-goods", http.StatusSeeOther)
}
