// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Payments: selling what the catalogue lists through the provider's own
// checkout (internal/pay). Two administrators turn it on; the links follow
// what is published; orders are read from the provider when somebody asks,
// shown, and not kept.

// PayStatus is what the screen says about payments.
type PayStatus struct {
	// Writes says that buyers are written to, for which their names and
	// addresses are read from the provider (Letters).
	Writes bool
	// Provider is who takes the money; empty is off.
	Provider string
	Options  pay.Options
	By       []string
	At       time.Time
	// Key says the provider's key is set, and LiveKey that it takes real
	// money rather than test payments. KeyOutside is one given where Quilzo
	// is started, which no screen changes, and KeyProblem why the one that is
	// kept is of no use.
	Key, LiveKey, KeyOutside bool
	KeyProblem               string
	// Catalogue is why nothing can be sold, when that is so.
	Catalogue string
	// Shelf is the listing of what the site sells, and Shelves those that
	// could be it while none is.
	Shelf   *PayShelf
	Shelves []PayShelf
	// LeftOut is what is in that listing and not for sale.
	LeftOut []PayLeftOut
	// Offers are the products for sale; Live the links selling them; ToMake
	// and ToRetire what a sync would do.
	// Products are the offers that are not a deposit on a booking, which
	// take no voucher code.
	Offers, Live, ToMake, ToRetire, Products int
	// Currency is what most of them are priced in.
	Currency string
	Synced   time.Time
	Problem  string
	// Waiting is a request to turn payments on that a second administrator
	// has not decided yet.
	Waiting bool
}

// PayShelf is a listing with prices: how many things in it can be sold as
// the site stands, and as it would once its draft is published.
type PayShelf struct {
	Name, Label  string
	Live, Drafts int
}

// PayLeftOut is one thing that is listed and not for sale, and why.
type PayLeftOut struct {
	Collection string `json:"collection"`
	Record     string `json:"record"`
	Name       string `json:"name"`
	Why        string `json:"why"`
}

// PayHooks are what the screen asks of the payments.
type PayHooks struct {
	Status func() (PayStatus, error)
	// Enable asks for payments through Stripe; it reports whether they are
	// on now, or wait for a second administrator.
	Enable  func(shipTo []string, done string, by Actor) (on bool, err error)
	Disable func(by Actor) error
	// Sell names the listing of what the site sells.
	Sell func(listing string, by Actor) error
	// KeepKey tries the provider's key and keeps it; DropKey forgets it,
	// with payments off, and says what was left at the provider.
	KeepKey func(ctx context.Context, key string, by Actor) (PayKeyKept, error)
	DropKey func(by Actor) (problem string, err error)
	Sync    func(by Actor) (made, retired int, err error)
	Orders  func(limit int, by Actor) ([]pay.Order, error)
	// Vouchers are the codes a buyer can type now; AddVoucher makes one and
	// StopVoucher ends one. LastDay is the end of a day on the site's clock.
	Vouchers    func(by Actor) ([]VoucherNow, error)
	AddVoucher  func(v pay.Voucher, by Actor) (pay.Voucher, error)
	StopVoucher func(code string, by Actor) error
	LastDay     func(day string) (time.Time, error)
}

// PayKeyKept is what came of a key: whether it takes real money, whether
// payments are on with it, and which links of the last one were left.
type PayKeyKept struct {
	Live, On bool
	Problem  string
}

// VoucherNow is a code as it stands: Used is how often it was, below zero
// when that could not be read, and Ended that the payment company says nobody
// can use it any more.
type VoucherNow struct {
	Code  string `json:"code"`
	Off   string `json:"off"`
	Until string `json:"until,omitempty"`
	Most  int    `json:"most,omitempty"`
	Used  int    `json:"used"`
	Ended bool   `json:"ended,omitempty"`
	// NotOn is something for sale that it would leave too little to pay for,
	// so that the checkout there takes no code.
	NotOn string `json:"not_on,omitempty"`
}

func (s *Server) handlePay(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	s.showPay(w, r, p, r.URL.Query().Get("m"), r.URL.Query().Get("e"), nil)
}

// showPay draws the screen; typed is a form that was refused, whose boxes
// keep what was in them.
func (s *Server) showPay(w http.ResponseWriter, r *http.Request, p principal, message, problem string, typed map[string]string) {
	// Orders name people and where they live: never kept by a browser.
	w.Header().Set("Cache-Control", "no-store")
	data := map[string]any{"Title": "Payments", "Nav": "pay", "Principal": p,
		"Message": message, "Error": problem, "Typed": typed}
	if s.Desk != nil {
		data["Card"] = s.answersFor(p, "pay", s.freshTo(r, p, "pay", nil))
	}
	if s.Pay == nil {
		data["Unavailable"] = "This build was started without payments wired in."
		s.render(w, r, "pay.html", data)
		return
	}
	st, err := s.Pay.Status()
	if err != nil {
		data["Error"] = err.Error()
	}
	data["Status"], data["CanKey"], data["Alone"] = st, s.Pay.KeepKey != nil && !st.KeyOutside, s.onlyAdministrator(p.Name)
	data["Here"] = s.Online == nil || s.Online.Used == nil
	var ships []string
	for _, c := range st.Options.ShipTo {
		ships = append(ships, cmp.Or(business.CountryName(c), c))
	}
	data["Ships"] = strings.Join(ships, ", ")
	if st.Provider != "" && s.Pay.Vouchers != nil {
		vs, verr := s.Pay.Vouchers(p.actor())
		data["Vouchers"], data["CanVoucher"], data["Currency"] = vs, st.Products > 0 || len(vs) > 0 || verr != nil, st.Currency
		if verr != nil {
			data["VouchersError"] = verr.Error()
		}
	}
	if st.Provider != "" && r.URL.Query().Get("orders") == "1" {
		orders, oerr := s.Pay.Orders(25, p.actor())
		if oerr != nil {
			data["OrdersError"] = oerr.Error()
		}
		data["Orders"], data["ShowOrders"] = orders, true
	}
	s.render(w, r, "pay.html", data)
}

func (s *Server) handlePayAct(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Pay == nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	back := func(msg string, err error) {
		v := "m=" + url.QueryEscape(msg)
		if err != nil {
			v = "e=" + url.QueryEscape(sentenceCase(err.Error()))
		}
		http.Redirect(w, r, "/pay?"+v, http.StatusSeeOther)
	}
	again := func(err error, names ...string) {
		typed := map[string]string{"do": r.FormValue("do")}
		for _, n := range names {
			typed[n] = plaintext.Clip(r.FormValue(n), 2000, "")
		}
		s.showPay(w, r, p, "", sentenceCase(err.Error()), typed)
	}
	switch r.FormValue("do") {
	case "enable":
		shipTo, err := business.ReadCountries(r.FormValue("ship_to"))
		if err != nil {
			again(err, "ship_to", "done")
			return
		}
		on, err := s.Pay.Enable(shipTo, strings.TrimSpace(r.FormValue("done")), p.actor())
		switch {
		case err != nil:
			again(err, "ship_to", "done")
		case on:
			back(s.says("Payments are on. Every published price now has a Buy button.", "Payments are on. Every price you put online has a Buy button now."), nil)
		default:
			back("Turning payments on waits for a second administrator, in Approvals.", nil)
		}
	case "key", "key-remove":
		if s.Pay.KeepKey == nil || s.Pay.DropKey == nil {
			http.NotFound(w, r)
			return
		}
		if r.FormValue("do") == "key-remove" {
			problem, err := s.Pay.DropKey(p.actor())
			if err == nil && problem != "" {
				err = fmt.Errorf("the key is gone and payments are off, but Stripe did not take back every link. Turn those off there: %s", problem)
			}
			back("The key is gone, and payments are off.", err)
			return
		}
		kept, err := s.Pay.KeepKey(r.Context(), r.FormValue("key"), p.actor())
		if err == nil && kept.Problem != "" {
			err = fmt.Errorf("the key is kept, but Stripe did not take back every link of the last one. Turn those off there: %s", kept.Problem)
		}
		said := "Stripe took the key, and it is kept. It is for trying: no real money is taken."
		if kept.Live {
			said = "Stripe took the key, and it is kept. It takes real money."
		}
		if kept.On {
			said += " Your Buy buttons use it from now."
		}
		back(said, err)
	case "sell":
		if s.Pay.Sell == nil {
			http.NotFound(w, r)
			return
		}
		back("These are what the site sells now.", s.Pay.Sell(r.FormValue("listing"), p.actor()))
	case "disable":
		if err := s.Pay.Disable(p.actor()); err != nil {
			back("", err)
			return
		}
		back("Payments are off, and the payment links are retired.", nil)
	case "sync":
		made, retired, err := s.Pay.Sync(p.actor())
		if err != nil {
			back("", err)
			return
		}
		back(fmt.Sprintf("The payment links match the live catalogue: %d new, %d retired.", made, retired), nil)
	case "voucher":
		if s.Pay.AddVoucher == nil {
			http.NotFound(w, r)
			return
		}
		v, err := voucherFromForm(r, s.Pay.LastDay)
		if err == nil {
			v, err = s.Pay.AddVoucher(v, p.actor())
		}
		if err != nil && v.Ref == "" {
			again(err, "code", "off", "currency", "until", "most")
			return
		}
		back(v.Code+" takes "+strings.TrimSuffix(v.Off(), " off")+" off at the checkout from now. Tell people about it: nothing on the site does by itself.", err)
	case "voucher-stop":
		if s.Pay.StopVoucher == nil {
			http.NotFound(w, r)
			return
		}
		back("Stopped. Nobody can use that code any more.", s.Pay.StopVoucher(r.FormValue("code"), p.actor()))
	default:
		back("", errors.New("say what to do"))
	}
}

// voucherFromForm reads the form for a new code.
func voucherFromForm(r *http.Request, lastDay func(string) (time.Time, error)) (pay.Voucher, error) {
	v := pay.Voucher{Code: r.FormValue("code")}
	off, currency := strings.TrimSpace(r.FormValue("off")), strings.ToUpper(strings.TrimSpace(r.FormValue("currency")))
	var err error
	if v.Percent, v.Amount, v.Currency, err = pay.ReadOff(off, currency); err != nil {
		return v, err
	}
	if day := strings.TrimSpace(r.FormValue("until")); day != "" && lastDay != nil {
		if v.Until, err = lastDay(day); err != nil {
			return v, err
		}
	}
	if n := strings.TrimSpace(r.FormValue("most")); n != "" {
		if v.Most, err = strconv.Atoi(n); err != nil {
			return v, errors.New("how many times it can be used is a number")
		}
	}
	return v, nil
}
