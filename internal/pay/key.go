// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ReadKey is a key as somebody pasted it, or what is wrong with it. The
// wrong ones people paste are the other two Stripe shows beside it. What was
// pasted is in no answer.
func ReadKey(pasted string) (string, error) {
	key := strings.TrimSpace(pasted)
	switch {
	case key == "":
		return "", errors.New("paste the key first")
	case strings.HasPrefix(key, "pk_"):
		return "", errors.New("that is Stripe's publishable key. Quilzo needs the one that begins with rk_ or sk_")
	case strings.HasPrefix(key, "whsec_"):
		return "", errors.New("that is for messages from Stripe, and Quilzo needs none. Paste the key that begins with rk_ or sk_")
	case !ValidStripeKey(key):
		return "", errors.New("that is not a whole Stripe key. It begins with rk_ or sk_ and is one long word: copy it with Stripe's own copy button")
	}
	return key, nil
}

// Try asks the provider the two things a sync and the orders ask it, and
// changes nothing there: whether a key works before it is kept. It answers
// with the links that sell for the key, which say whose account it is.
//
// Whether the key may also make a link is not asked: only making one would
// tell, and the first sync says it.
func Try(ctx context.Context, p Provider) (map[string]bool, error) {
	selling, err := p.Selling(ctx)
	if err != nil {
		return nil, keyRefused("Payment Links", "Write", err)
	}
	if _, err := p.Orders(ctx, 1); err != nil {
		return nil, keyRefused("Checkout Sessions", "Read", err)
	}
	return selling, nil
}

// keyRefused is why a key does not work, in a person's words. Stripe's own
// are left out where they repeat a part of the key.
func keyRefused(part, as string, err error) error {
	var r *refusal
	if errors.Is(err, ErrUnreachable) {
		return errors.New("Stripe could not be reached, so the key was not tried and is not kept. Try again in a minute")
	}
	if !errors.As(err, &r) {
		return err
	}
	switch {
	case r.status == http.StatusUnauthorized:
		return errors.New("Stripe did not take that key. Check that it was copied whole, and that it still exists there")
	case r.status == http.StatusForbidden:
		return fmt.Errorf("Stripe knows that key, but it may not use %s. Edit the key at Stripe, set %s to %s, and paste it again", part, part, as)
	case r.status == http.StatusTooManyRequests, r.status >= 500:
		return fmt.Errorf("Stripe is busy or in trouble (%d). Try again in a minute", r.status)
	}
	return err
}
