// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/spend"
)

// Voucher codes: a word a buyer types at the checkout for something off.
//
// The code lives at the provider, which counts it, stops it on its day and
// takes it off the price; what is kept here is what was asked for, so that
// it can be shown, said on a page and stopped. Checkouts show the box for a
// code only while there is one to type: an empty box at a checkout sends
// people off to look for a code, and some do not come back.

// Voucher is one code.
type Voucher struct {
	Code string `json:"code"`
	// Percent or Amount is what comes off, once: a hundredth part of the
	// price, or so much of Currency in its smallest unit.
	Percent  int    `json:"percent,omitempty"`
	Amount   int64  `json:"amount,omitempty"`
	Currency string `json:"currency,omitempty"`
	// Until is when it stops, zero for not until somebody stops it, and Most
	// how many times it can be used, 0 for any number.
	Until time.Time `json:"until,omitempty"`
	Most  int       `json:"most,omitempty"`
	// Ref is the provider's id for it, Mode the mode of the key that made
	// it, and Stopped when somebody stopped it.
	Ref     string    `json:"ref"`
	Mode    string    `json:"mode,omitempty"`
	Made    time.Time `json:"made"`
	Stopped time.Time `json:"stopped,omitempty"`
}

// Bounds.
const (
	// MaxVouchers is how many can be live at once: each is asked about when
	// the screen opens, and nobody follows more than that.
	MaxVouchers = 20
	// MaxPercent keeps a code from giving things away.
	MaxPercent = 90
	maxTimes   = 1_000_000
)

var reCode = lazyre.New(`^[A-Z0-9][A-Z0-9-]{2,29}$`)

// CleanCode is a code as it is kept: people type it in either case.
func CleanCode(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// ReadOff reads what somebody typed to come off: 10% or 10 %, or an amount as
// they write a price, £5 or 5.00, where currency says what no sign does.
func ReadOff(off, currency string) (percent int, amount int64, in string, err error) {
	if n, ok := strings.CutSuffix(strings.TrimSpace(off), "%"); ok {
		if percent, err = strconv.Atoi(strings.TrimSpace(n)); err != nil {
			return 0, 0, "", fmt.Errorf("%q is not a part of the price, such as 10%%", off)
		}
		return percent, 0, "", nil
	}
	if strings.TrimSpace(off) == "" {
		return 0, 0, "", errors.New("say what comes off: a part of the price, such as 10%, or an amount, such as £5")
	}
	amount, in, err = spend.Written(off, currency, false)
	return 0, amount, in, err
}

// Validate says what is wrong with a voucher, in the owner's words.
func (v Voucher) Validate(now time.Time) error {
	switch {
	case !reCode.MatchString(v.Code):
		return errors.New("a code is 3 to 30 letters, digits and dashes, such as WELCOME10")
	case (v.Percent != 0) == (v.Amount != 0):
		return errors.New("say what comes off: a part of the price, such as 10%, or an amount, such as 5.00")
	case v.Percent < 0 || v.Percent > MaxPercent:
		return fmt.Errorf("from 1%% to %d%% comes off", MaxPercent)
	case v.Amount < 0:
		return errors.New("an amount off is more than nothing")
	case v.Amount > 0 && !spend.ValidCurrency(v.Currency):
		return spend.CheckCurrency(v.Currency)
	case v.Most < 0 || v.Most > maxTimes:
		return errors.New("how many times it can be used is a number up to a million")
	case !v.Until.IsZero() && !v.Until.After(now):
		return errors.New("its last day is over already")
	case !v.Until.IsZero() && v.Until.After(now.AddDate(5, 0, 0)):
		return errors.New("its last day is within five years, or left out")
	}
	return nil
}

// Live says that a buyer can use it now, as far as is known here: the
// provider counts how often it was.
func (v Voucher) Live(now time.Time) bool {
	return v.Stopped.IsZero() && (v.Until.IsZero() || now.Before(v.Until))
}

// Off is what comes off, as a buyer reads it: 10% off, or £5.00 off.
func (v Voucher) Off() string {
	if v.Percent > 0 {
		return strconv.Itoa(v.Percent) + "% off"
	}
	return spend.Display(v.Amount, v.Currency, "") + " off"
}

// TooMuch names something for sale that a voucher would leave nothing to pay
// for, or less than can be charged; "" when there is none. Its checkout takes
// no code while there is such a one.
func (v Voucher) TooMuch(offers []Offer) string {
	for _, o := range offers {
		if !o.OnBooking() && v.spoils(o) {
			return o.Title + " at " + o.Display()
		}
	}
	return ""
}

// Vouchers are the codes of a site, those that ended too.
type Vouchers struct {
	All []Voucher `json:"vouchers"`
}

// Live are those a buyer can use, in the mode of a key.
func (b *Vouchers) Live(now time.Time, mode string) []Voucher {
	var out []Voucher
	for _, v := range b.All {
		if v.Live(now) && v.Mode == mode {
			out = append(out, v)
		}
	}
	return out
}

// Named is the live voucher with a code.
func (b *Vouchers) Named(code, mode string, now time.Time) (Voucher, bool) {
	for _, v := range b.Live(now, mode) {
		if v.Code == CleanCode(code) {
			return v, true
		}
	}
	return Voucher{}, false
}

// Next is when the first of the live ones ends by itself.
func (b *Vouchers) Next(now time.Time) (at time.Time, ok bool) {
	for _, v := range b.All {
		if v.Live(now) && !v.Until.IsZero() && (!ok || v.Until.Before(at)) {
			at, ok = v.Until, true
		}
	}
	return at, ok
}

// Add makes a voucher at the provider and keeps it.
func (b *Vouchers) Add(ctx context.Context, p Provider, v Voucher, now time.Time) (Voucher, error) {
	v.Code = CleanCode(v.Code)
	if err := v.Validate(now); err != nil {
		return Voucher{}, err
	}
	if _, ok := b.Named(v.Code, p.Mode(), now); ok {
		return Voucher{}, fmt.Errorf("%s is a code already; stop it first, or choose another word", v.Code)
	}
	if len(b.Live(now, p.Mode())) >= MaxVouchers {
		return Voucher{}, fmt.Errorf("%d codes can be used at once; stop one first", MaxVouchers)
	}
	had := 0
	for _, x := range b.All {
		if x.Code == v.Code {
			had++
		}
	}
	made, err := p.MakeVoucher(ctx, v, had)
	if err != nil {
		return Voucher{}, err
	}
	made.Mode, made.Made = p.Mode(), now.UTC()
	b.All = append(b.All, made)
	// Those long over are history nobody reads.
	if n := len(b.All); n > 200 {
		b.All = slices.DeleteFunc(b.All, func(x Voucher) bool {
			drop := n > 200 && !x.Live(now)
			if drop {
				n--
			}
			return drop
		})
	}
	return made, nil
}

// Stop ends a voucher at the provider and here.
func (b *Vouchers) Stop(ctx context.Context, p Provider, code string, now time.Time) error {
	v, ok := b.Named(code, p.Mode(), now)
	if !ok {
		return fmt.Errorf("%s is not a code anybody can use", CleanCode(code))
	}
	if err := p.StopVoucher(ctx, v); err != nil {
		return err
	}
	for i := range b.All {
		if b.All[i].Ref == v.Ref {
			b.All[i].Stopped = now.UTC()
		}
	}
	return nil
}

// Spent marks as over the live codes that have been used as often as they
// could be, as the provider counts it, and answers which.
func (b *Vouchers) Spent(ctx context.Context, p Provider, now time.Time) ([]string, error) {
	var ended []string
	for i := range b.All {
		v := &b.All[i]
		if v.Most == 0 || v.Mode != p.Mode() || !v.Live(now) {
			continue
		}
		times, active, err := p.Used(ctx, *v)
		if err != nil {
			return ended, err
		}
		if !active || times >= v.Most {
			v.Stopped = now.UTC()
			ended = append(ended, v.Code)
		}
	}
	return ended, nil
}

// WithCodes gives the links made or kept with these options the codes there
// are to type.
func (o Options) WithCodes(codes []Voucher) Options { o.codes = codes; return o }

// takesCode says whether an offer's checkout has a box for a code. A deposit
// has none: it is a promise to come, and not a price. Nor has something a code
// would give away, which was dearer, or not for sale, when the code was made.
func (o Options) takesCode(of Offer) bool {
	return len(o.codes) > 0 && !of.OnBooking() && !slices.ContainsFunc(o.codes, func(v Voucher) bool { return v.spoils(of) })
}

// takeCodes brings the links into line with the codes there are to type, and
// answers what could not be.
func (b *Book) takeCodes(ctx context.Context, p Provider, opts Options) []string {
	var failed []string
	for i := range b.Links {
		l := &b.Links[i]
		on := opts.takesCode(l.Offer)
		if !l.Live() || l.InMode() != p.Mode() || l.Codes == on {
			continue
		}
		err := p.TakeCodes(ctx, *l, on)
		if errors.Is(err, ErrUnreachable) {
			return append(failed, "the checkouts do not all know of the voucher codes yet: "+err.Error())
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("voucher codes for %s: %v", l.ID, err))
			continue
		}
		l.Codes = on
	}
	return failed
}

// CodesDue says that a link does not yet take codes as it should.
func (b *Book) CodesDue(mode string, codes []Voucher) bool {
	opts := Options{codes: codes}
	return slices.ContainsFunc(b.Links, func(l Link) bool {
		return l.Live() && l.InMode() == mode && l.Codes != opts.takesCode(l.Offer)
	})
}

// MakeVoucher makes the coupon and the code that a buyer types for it. had is
// how many vouchers have had the code before, so that one made again the
// same day is not answered with the one that was stopped.
func (s *Stripe) MakeVoucher(ctx context.Context, v Voucher, had int) (Voucher, error) {
	terms := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s|%d|%d|%d", v.Code, v.Percent, v.Amount, v.Currency, v.Until.Unix(), v.Most, had)))
	idem := hex.EncodeToString(terms[:12])
	coupon := url.Values{"duration": {"once"}, "name": {v.Code}, "metadata[quilzo_voucher]": {v.Code}}
	if v.Percent > 0 {
		coupon.Set("percent_off", strconv.Itoa(v.Percent))
	} else {
		off, err := charged(v.Amount, v.Currency)
		if err != nil {
			return Voucher{}, err
		}
		coupon.Set("amount_off", strconv.FormatInt(off, 10))
		coupon.Set("currency", strings.ToLower(v.Currency))
	}
	var c, code struct {
		ID string `json:"id"`
	}
	if err := s.call(ctx, http.MethodPost, "/v1/coupons", coupon, "quilzo-coupon-"+idem, &c); err != nil {
		return Voucher{}, codeKey(err)
	}
	// By this version of the provider's interface a code names its coupon
	// in coupon; from 2025-09-30 it does in promotion[coupon].
	form := url.Values{"coupon": {c.ID}, "code": {v.Code}, "metadata[quilzo_voucher]": {v.Code}}
	if !v.Until.IsZero() {
		form.Set("expires_at", strconv.FormatInt(v.Until.Unix(), 10))
	}
	if v.Most > 0 {
		form.Set("max_redemptions", strconv.Itoa(v.Most))
	}
	if err := s.call(ctx, http.MethodPost, "/v1/promotion_codes", form, "quilzo-code-"+idem, &code); err != nil {
		return Voucher{}, codeKey(err)
	}
	if !strings.HasPrefix(code.ID, "promo_") {
		return Voucher{}, errors.New("Stripe made a code and did not say which")
	}
	v.Ref = code.ID
	return v, nil
}

// codeKey adds what to do to a refusal for want of permission.
func codeKey(err error) error {
	var r *refusal
	if errors.As(err, &r) && r.status == http.StatusForbidden {
		return fmt.Errorf("%w. A restricted key needs to be allowed to write Coupons and Promotion Codes, which you set at Stripe", err)
	}
	return err
}

func (s *Stripe) StopVoucher(ctx context.Context, v Voucher) error {
	if !strings.HasPrefix(v.Ref, "promo_") || strings.ContainsAny(v.Ref, "/?#") {
		return fmt.Errorf("%q is not a Stripe promotion code", v.Ref)
	}
	err := s.call(ctx, http.MethodPost, "/v1/promotion_codes/"+v.Ref, url.Values{"active": {"false"}}, "", nil)
	if missing(err) {
		return nil
	}
	return codeKey(err)
}

// Used is how often a voucher was used, and whether it still can be.
func (s *Stripe) Used(ctx context.Context, v Voucher) (times int, active bool, err error) {
	if !strings.HasPrefix(v.Ref, "promo_") || strings.ContainsAny(v.Ref, "/?#") {
		return 0, false, fmt.Errorf("%q is not a Stripe promotion code", v.Ref)
	}
	var out struct {
		Active bool `json:"active"`
		Times  int  `json:"times_redeemed"`
	}
	err = s.call(ctx, http.MethodGet, "/v1/promotion_codes/"+v.Ref, nil, "", &out)
	return out.Times, out.Active, codeKey(err)
}

// TakeCodes shows or hides the box for a code at a link's checkout.
func (s *Stripe) TakeCodes(ctx context.Context, l Link, on bool) error {
	if !strings.HasPrefix(l.Ref, "plink_") || strings.ContainsAny(l.Ref, "/?#") {
		return fmt.Errorf("%q is not a Stripe payment link", l.Ref)
	}
	return s.call(ctx, http.MethodPost, "/v1/payment_links/"+l.Ref, url.Values{"allow_promotion_codes": {strconv.FormatBool(on)}}, "", nil)
}
