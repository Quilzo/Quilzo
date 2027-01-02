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

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/trade"
)

// What a shop says of itself at the foot of its pages: who it is, where, and
// what happens when a thing is wrong. It is asked a little at a time. Whatever
// is filled in is kept, and what is missing is said and stops nobody from
// putting the card away.

const shopPath = "/orders/shop"

// ShopKept is what is known of the shop.
type ShopKept struct {
	Details business.Details
	Card    trade.Card
	// Set is that the card was saved once: before that nothing of it is on a
	// page.
	Set bool
	// Name is that of the web app.
	Name string
}

// wrongs are what most shops do with a thing that is wrong or broken.
var wrongs = []string{"You get another one, or your money back.", "You get your money back."}

// shopCard is the card as it stands in the form.
type shopCard struct {
	Name, Reach, Street, Town, Region, Postcode, Country, Phone, Email string
	Number, Wrong, Own, Days                                           string
	Asked                                                              bool
}

func (s *Server) handleShopCard(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ordersHere(w, r)
	if !ok {
		return
	}
	kept, err := s.Orders.Card()
	data := map[string]any{"Message": r.URL.Query().Get("m")}
	if err != nil {
		data["Error"] = orderFault(err.Error())
	}
	d, c := kept.Details, kept.Card
	f := shopCard{Name: d.Name, Reach: d.Reach, Street: d.Street, Town: d.Town, Region: d.Region, Postcode: d.Postcode, Country: d.Country, Phone: d.Phone,
		Email: d.Email, Number: c.Number, Wrong: c.Wrong, Asked: c.Asked}
	if c.Days > 0 {
		f.Days = strconv.Itoa(c.Days)
	}
	if c.Wrong != "" && !slices.Contains(wrongs, c.Wrong) {
		f.Wrong, f.Own = "own", c.Wrong
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		f = readShopCard(r.PostForm)
		if err = s.keepShopCard(p, f, r.PostForm.Has("days"), d, c); err == nil {
			said := "Saved."
			if kept, err := s.Orders.Card(); err == nil {
				if miss := trade.Missing(kept.Details, kept.Card, kept.Name); len(miss) > 0 {
					said += " Still missing: " + listed(miss) + ". You can write that another day."
				}
			}
			http.Redirect(w, r, shopPath+"?"+url.Values{"m": {said}}.Encode(), http.StatusSeeOther)
			return
		}
		data["Error"], data["Status"] = orderFault(err.Error())+" Nothing was kept yet.", http.StatusUnprocessableEntity
	}
	in := trade.In(d.Country)
	data["Title"], data["Nav"], data["Principal"] = "About this shop", "shop", p
	data["F"], data["In"], data["Countries"], data["Wrongs"], data["SiteName"] = f, in, business.Countries(), wrongs, kept.Name
	data["CountryName"] = business.CountryName(d.Country)
	if in.Sells {
		data["Read"], data["Old"] = in.Read.Format("2 January 2006"), in.Old(time.Now())
	}
	if kept.Set {
		data["Rows"] = trade.Rows(d, c, kept.Name)
	}
	s.render(w, r, "shopcard.html", data)
}

func readShopCard(v url.Values) shopCard {
	t := func(k string) string { return strings.TrimSpace(v.Get(k)) }
	return shopCard{Name: t("name"), Reach: t("reach"), Street: t("street"), Town: t("town"), Region: t("region"), Postcode: t("postcode"), Country: t("country"),
		Phone: t("phone"), Email: t("email"), Number: t("number"), Wrong: t("wrong"), Own: t("own"), Days: t("days"), Asked: t("asked") == "1"}
}

// keepShopCard keeps what was filled in. Asked is that the form had what only some
// countries ask for: what was not on it stays as it was.
func (s *Server) keepShopCard(p principal, f shopCard, asked bool, was business.Details, had trade.Card) error {
	if f.Reach != business.Visit {
		// Somebody who goes to their customers goes on doing so. Neither has
		// a street that anybody is told.
		if f.Reach = business.Online; was.Reach == business.Come {
			f.Reach = business.Come
		}
	}
	pieces := map[string]string{"name": f.Name, "reach": f.Reach, "phone": f.Phone, "email": f.Email, "country": f.Country}
	if f.Reach == business.Visit {
		pieces["street"], pieces["town"], pieces["region"], pieces["postcode"] = f.Street, f.Town, f.Region, f.Postcode
	}
	c := had
	if in := trade.In(was.Country); in.Sells && asked {
		if in.Number != "" {
			c.Number = f.Number
		}
		if in.Ask != "" {
			c.Asked = f.Asked
		}
		if c.Wrong = f.Wrong; f.Wrong == "own" {
			c.Wrong = f.Own
		}
		c.Days = 0
		if f.Days != "" {
			n, err := strconv.Atoi(f.Days)
			if err != nil || n < 1 {
				return errors.New("write the days in figures, such as 3")
			}
			c.Days = n
		}
	}
	return s.Orders.SaveCard(pieces, c, p.actor())
}
