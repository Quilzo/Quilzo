// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/pay"
)

// The key payments are taken with, given on the Payments screen.
//
// It could only be given to a command, or in the environment, so nobody
// without a command line could sell anything, and an online Quilzo has
// neither. It is tried once and then kept as a model's key is, sealed.
//
// Whose key it is decides who is paid. So while payments are on, a key of
// the same Stripe account takes the place of the last one at once, and any
// other is what turning payments on is: a second administrator's to agree
// to, where there is one.

// stripeWith is Stripe through a key. Replaced in tests.
var stripeWith = func(key string) pay.Provider { return &pay.Stripe{Key: key} }

// payKeyTry bounds trying a key, for a browser that waits.
const payKeyTry = 45 * time.Second

// payKeyFree says why the key is not to be changed here just now.
func payKeyFree(root string) error {
	if env := secretEnvName(paySecret); os.Getenv(env) != "" {
		return fmt.Errorf("the key is given where Quilzo is started, in %s, and that one is used. Change it there", env)
	}
	if payPending(root) {
		return errors.New("somebody asked for payments with the key that is kept now, and that waits for a second administrator. Take the request back in Approvals first")
	}
	return nil
}

// keepPayKey tries a key and keeps it.
func keepPayKey(ctx context.Context, root, pasted string, caller *Caller) (admin.PayKeyKept, error) {
	var out admin.PayKeyKept
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return out, err
	}
	if err := payKeyFree(root); err != nil {
		return out, err
	}
	key, err := pay.ReadKey(pasted)
	if err != nil {
		return out, err
	}
	prov := stripeWith(key)
	ctx, stop := context.WithTimeout(ctx, payKeyTry)
	defer stop()
	selling, err := pay.Try(ctx, prov)
	if err != nil {
		return out, err
	}
	// Asked again: while it was tried, somebody may have asked for payments
	// with the key that was there then.
	if err := payKeyFree(root); err != nil {
		return out, err
	}
	out.Live = prov.Mode() == pay.ModeLive
	keep := func() error {
		if err := setAgentSecret(root, paySecret, key, caller.Name, time.Now()); err != nil {
			return err
		}
		return recordE(root, caller.auditRecord("secret.set", "/", audit.Success, map[string]string{"name": paySecret, "mode": prov.Mode()}))
	}
	st, err := loadPayState(root)
	if err != nil {
		return out, err
	}
	if st.Provider == "" {
		return out, keep()
	}
	book, err := loadPayBook(root)
	if err != nil {
		return out, err
	}
	out.On = true
	if book.SellsAny(selling, prov.Mode()) {
		if err := keep(); err != nil {
			return out, err
		}
		_, _, err = syncPay(root, caller)
		return out, err
	}
	if !onlyAdministrator(root, caller.Name) {
		return out, errors.New("this key is of another Stripe account, or of real money where the last one was for trying. " +
			"Payments are on, so a second administrator has to agree to it: turn payments off below, paste the key again, and ask for payments")
	}
	// The last links are retired with the key that made them, which is the
	// only one that can.
	_, out.Problem, err = turnPayOff(root, caller)
	if err != nil {
		return out, err
	}
	if err := keep(); err != nil {
		return out, err
	}
	on, err := requestPay(root, dual.PayChange{Provider: st.Provider, ShipTo: st.Options.ShipTo, Done: st.Options.Done}, "another Stripe key", caller)
	if err != nil {
		return out, fmt.Errorf("the key is kept, and payments are off: %w", err)
	}
	if out.On = on; on {
		_, _, err = syncPay(root, caller)
	}
	return out, err
}

// dropPayKey forgets the key, turning payments off first: without it a price
// that changes could be neither sold nor withdrawn. It answers with what
// Stripe did not take back.
func dropPayKey(root string, caller *Caller) (problem string, err error) {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return "", err
	}
	if err := payKeyFree(root); err != nil {
		return "", err
	}
	if _, problem, err = turnPayOff(root, caller); err != nil {
		return "", err
	}
	if err := removeAgentSecret(root, paySecret); err != nil {
		return problem, err
	}
	return problem, recordE(root, caller.auditRecord("secret.remove", "/", audit.Success, map[string]string{"name": paySecret}))
}

// payKeyState is the key as the Payments screen shows it.
func payKeyState(root string, st *admin.PayStatus) {
	st.KeyOutside = os.Getenv(secretEnvName(paySecret)) != ""
	key, err := readSecret(root, paySecret)
	if err == nil && pay.ValidStripeKey(key) {
		st.Key, st.LiveKey = true, stripeWith(key).Mode() == pay.ModeLive
		return
	}
	if f, ferr := loadAgentSecrets(root); st.KeyOutside || ferr != nil || f.Sealed[paySecret] != nil {
		st.KeyProblem = "The Stripe key that is set cannot be used any more. Paste it again."
		if st.KeyOutside {
			st.KeyProblem = "What is set in " + secretEnvName(paySecret) + " is not a Stripe key."
		}
	}
}
