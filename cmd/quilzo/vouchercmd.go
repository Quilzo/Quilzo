// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// Voucher codes (internal/pay/voucher.go): kept beside the payment links,
// made and stopped by whoever may turn payments on.
//
// The assistant can be asked what codes there are and write about one, and
// cannot make one: what a code takes off is money, and it is given away the
// moment the code is known.

func voucherPath(root string) string { return filepath.Join(payDir(root), "vouchers.json") }

func loadVouchers(root string) (*pay.Vouchers, error) {
	v := &pay.Vouchers{}
	if err := loadJSON(voucherPath(root), v); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return v, nil
}

// changeVouchers does something to the codes under the lock payments hold,
// and tells the checkouts.
func changeVouchers(root string, caller *Caller, do func(context.Context, pay.Provider, *pay.Vouchers) error) error {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	if err := func() error {
		unlock, err := holdPay(root)
		if err != nil {
			return err
		}
		defer unlock()
		st, err := loadPayState(root)
		if err != nil {
			return err
		}
		if st.Provider == "" {
			return errors.New("payments are off, so there is no checkout to type a code at")
		}
		prov, err := payProvider(root, st.Provider)
		if err != nil {
			return err
		}
		all, err := loadVouchers(root)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := do(ctx, prov, all); err != nil {
			return err
		}
		return saveJSON(voucherPath(root), all)
	}(); err != nil {
		return err
	}
	if _, _, err := syncPay(root, caller); err != nil {
		return fmt.Errorf("the code is changed, but not every checkout knows yet; that is tried again by itself: %w", err)
	}
	return nil
}

func addVoucher(root string, v pay.Voucher, caller *Caller) (made pay.Voucher, err error) {
	offers, err := liveOffers(root)
	if err != nil {
		return made, err
	}
	if what := v.TooMuch(offers); v.Amount > 0 && what != "" {
		return made, fmt.Errorf("that would leave nothing to pay for %s, or less than a card can be charged; take off less, or a part of the price", what)
	}
	err = changeVouchers(root, caller, func(ctx context.Context, p pay.Provider, all *pay.Vouchers) (err error) {
		made, err = all.Add(ctx, p, v, time.Now())
		return err
	})
	if made.Ref != "" {
		if rerr := recordE(root, caller.auditRecord("pay.voucher-added", "/pay", audit.Success, map[string]string{"code": made.Code, "off": made.Off(), "most": strconv.Itoa(made.Most)})); err == nil {
			err = rerr
		}
	}
	return made, err
}

func stopVoucher(root, code string, caller *Caller) error {
	stopped := false
	err := changeVouchers(root, caller, func(ctx context.Context, p pay.Provider, all *pay.Vouchers) error {
		err := all.Stop(ctx, p, code, time.Now())
		stopped = err == nil
		return err
	})
	if stopped {
		if rerr := recordE(root, caller.auditRecord("pay.voucher-stopped", "/pay", audit.Success, map[string]string{"code": pay.CleanCode(code)})); err == nil {
			err = rerr
		}
	}
	return err
}

// lastDay is the end of a day on the site's clock, written 2027-01-31.
func lastDay(root, day string) (time.Time, error) {
	d, err := time.ParseInLocation("2006-01-02", day, siteZone(root)())
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a day, such as 2027-01-31", day)
	}
	return d.AddDate(0, 0, 1), nil
}

// codesNow are the codes a buyer can type now, asking nobody.
func codesNow(root string) ([]pay.Voucher, error) {
	st, err := loadPayState(root)
	if err != nil || st.Provider == "" {
		return nil, err
	}
	all, err := loadVouchers(root)
	if err != nil {
		return nil, err
	}
	return all.Live(time.Now(), payKeyMode(root, st.Provider)), nil
}

// vouchersNow are they with how often each was used, asked of the payment
// company.
func vouchersNow(root string, caller *Caller) ([]admin.VoucherNow, error) {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return nil, err
	}
	codes, err := codesNow(root)
	if err != nil || len(codes) == 0 {
		return []admin.VoucherNow{}, err
	}
	st, err := loadPayState(root)
	if err != nil {
		return nil, err
	}
	prov, perr := payProvider(root, st.Provider)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// A catalogue that cannot be read hides no code: it can still be typed at
	// the checkout, and stopped here.
	offers, oerr := liveOffers(root)
	if errors.Is(oerr, errNoCatalogue) {
		oerr = nil
	}
	out := make([]admin.VoucherNow, 0, len(codes))
	for _, v := range codes {
		now := admin.VoucherNow{Code: v.Code, Off: v.Off(), Most: v.Most, Used: -1, NotOn: v.TooMuch(offers)}
		if !v.Until.IsZero() {
			// The day it can still be used on, and not the midnight after.
			now.Until = v.Until.Add(-time.Second).In(siteZone(root)()).Format("2 January 2006")
		}
		if perr == nil {
			if times, active, err := prov.Used(ctx, v); err == nil {
				now.Used, now.Ended = times, !active
			} else if perr = err; !errors.Is(err, pay.ErrUnreachable) {
				perr = nil
			}
		}
		out = append(out, now)
	}
	return out, errors.Join(perr, oerr)
}

func payVoucherCmd(root string, args []string, caller *Caller) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		all, err := vouchersNow(root, caller)
		if err != nil && len(all) == 0 {
			return err
		}
		if w.JSON(map[string]any{"vouchers": all}) {
			return nil
		}
		if len(all) == 0 {
			w.Human("no voucher codes; quilzo pay voucher add WELCOME10 --off 10%%\n")
		}
		for _, v := range all {
			used, until := "used "+count(v.Used, "time"), ""
			if v.Most > 0 {
				used += fmt.Sprintf(" of %d", v.Most)
			}
			if v.Used < 0 {
				used = "how often it was used is not known"
			}
			if v.Until != "" {
				until = ", until " + v.Until
			}
			w.Human("%s  %s%s, %s\n", v.Code, v.Off, until, used)
			if v.NotOn != "" {
				w.Human("    %sit would leave too little to pay for %s, whose checkout takes no code while this one can be used%s\n", yellow, v.NotOn, reset)
			}
		}
		return err
	case "add":
		pos, flags := leadingArgs(args[1:], 1)
		fs := flag.NewFlagSet("pay voucher add", flag.ContinueOnError)
		off := fs.String("off", "", "what comes off: 10%, or an amount such as 5.00 with --in")
		in := fs.String("in", "", "the currency of an amount, such as GBP")
		until := fs.String("until", "", "its last day, such as 2027-01-31")
		most := fs.Int("most", 0, "how many times it can be used; any number when left out")
		if err := parseFlags(fs, flags, &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{errors.New("usage: quilzo pay voucher add CODE --off 10% [--until 2027-01-31] [--most N]")}
		}
		v := pay.Voucher{Code: pos[0], Most: *most}
		var err error
		if v.Percent, v.Amount, v.Currency, err = pay.ReadOff(*off, *in); err != nil {
			return errMisused{err}
		}
		if *until != "" {
			if v.Until, err = lastDay(root, *until); err != nil {
				return errMisused{err}
			}
		}
		if v, err = addVoucher(root, v, caller); err != nil {
			return err
		}
		if w.JSON(v) {
			return nil
		}
		w.Human("%s takes %s at the checkout from now; tell people about it, as nothing on the site does by itself\n", v.Code, v.Off())
		return nil
	case "stop":
		args, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errMisused{errors.New("usage: quilzo pay voucher stop CODE")}
		}
		if err := stopVoucher(root, args[0], caller); err != nil {
			return err
		}
		w.Human("stopped; nobody can use %s any more\n", pay.CleanCode(args[0]))
		return nil
	}
	return errMisused{fmt.Errorf("unknown voucher command %q; try list, add or stop", args[0])}
}

// spentEvery is how often it is asked whether a code that can be used so many
// times has been.
const spentEvery = time.Hour

// vouchersJob brings the checkouts into line when a code has ended by itself,
// or when they could not all be told of one.
func vouchersJob(root string) upkeep.Job {
	var asked time.Time
	return upkeep.Job{Name: "vouchers", Do: func(now time.Time) (int, error) {
		st, err := loadPayState(root)
		if err != nil || st.Provider == "" || movedAway(root) {
			return 0, err
		}
		all, err := loadVouchers(root)
		if err != nil {
			return 0, err
		}
		book, err := loadPayBook(root)
		if err != nil {
			return 0, err
		}
		mode := payKeyMode(root, st.Provider)
		if now.Sub(asked) >= spentEvery {
			asked = now
			if all, err = endSpent(root, now); err != nil {
				return 0, err
			}
		}
		if !book.CodesDue(mode, all.Live(now, mode)) {
			return 0, nil
		}
		_, _, err = syncPay(root, &Caller{Name: "quilzo", Kind: audit.KindService, Verified: true})
		return 1, err
	}}
}

// endSpent writes down which codes have been used as often as they could be,
// so that no letter offers one and no checkout asks for one. It answers the
// codes as they then are.
func endSpent(root string, now time.Time) (*pay.Vouchers, error) {
	unlock, err := holdPay(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	all, err := loadVouchers(root)
	if err != nil {
		return nil, err
	}
	st, err := loadPayState(root)
	if err != nil || st.Provider == "" {
		return all, err
	}
	prov, err := payProvider(root, st.Provider)
	if err != nil {
		return all, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ended, err := all.Spent(ctx, prov, now)
	if len(ended) > 0 {
		if serr := saveJSON(voucherPath(root), all); serr != nil {
			return all, serr
		}
		for _, code := range ended {
			record(root, audit.Record{Action: "pay.voucher-spent", Resource: "/pay", Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true,
				Detail: map[string]string{"code": code}})
		}
	}
	return all, err
}
