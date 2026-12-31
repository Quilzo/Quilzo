// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// What people paste is the right key with a space, or one of the two beside
// it, and what was pasted is never said back.
func TestAPastedKeyIsReadOrRefusedInWords(t *testing.T) {
	if k, err := ReadKey("  " + testKey + "\r\n"); err != nil || k != testKey {
		t.Fatalf("%q %v", k, err)
	}
	for bad, says := range map[string]string{
		"":                         "paste the key",
		"   ":                      "paste the key",
		"pk_live_0123456789abcdef": "publishable",
		"whsec_0123456789abcdef":   "needs none",
		"rk_live_…cdef0123456789":  "not a whole",
		"rk_live_••••••••••••1234":             "not a whole",
		"my password is hunter2":               "not a whole",
		testKey + " " + testKey:                "not a whole",
		"sk_live_" + strings.Repeat("a", 9000): "not a whole",
	} {
		_, err := ReadKey(bad)
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%.30q: %v", bad, err)
		}
		if err != nil && len(bad) > 8 && strings.Contains(err.Error(), bad) {
			t.Errorf("the refusal repeats what was pasted: %v", err)
		}
	}
}

// Trying a key asks and changes nothing, and each way it can fail is said in
// words somebody can act on.
func TestAKeyIsTriedWithoutChangingAnything(t *testing.T) {
	s, f := stripeAt(t)
	book := &Book{}
	if _, _, err := Sync(context.Background(), s, book, []Offer{sourdough}, Options{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.asked = nil
	selling, err := Try(context.Background(), s)
	if err != nil || !book.SellsAny(selling, ModeTest) {
		t.Fatalf("the key that made the links is not known by them: %v %v", selling, err)
	}
	if book.SellsAny(selling, ModeLive) {
		t.Error("a test link is taken for one of real money")
	}
	for _, r := range f.asked {
		if r.Method != http.MethodGet {
			t.Errorf("trying a key sent a %s to %s", r.Method, r.URL.Path)
		}
	}
	if selling, err := Try(context.Background(), &Stripe{Key: liveKey, Base: s.Base}); err != nil || book.SellsAny(selling, ModeLive) {
		t.Errorf("another key is taken for the same one: %v %v", selling, err)
	}

	code, from := 0, ""
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, from) {
			w.WriteHeader(code)
			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(broken.Close)
	for _, c := range []struct {
		code int
		from string
		says string
	}{
		{401, "/", "did not take that key"},
		{403, "/v1/payment_links", "set Payment Links to Write"},
		{403, "/v1/checkout", "set Checkout Sessions to Read"},
		{503, "/", "Try again"},
	} {
		code, from = c.code, c.from
		_, err := Try(context.Background(), &Stripe{Key: testKey, Base: broken.URL})
		if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), testKey) {
			t.Errorf("%d from %s: %v", c.code, c.from, err)
		}
	}
	broken.Close()
	if _, err := Try(context.Background(), &Stripe{Key: testKey, Base: broken.URL}); err == nil || !strings.Contains(err.Error(), "could not be reached") {
		t.Errorf("a Stripe that is not there: %v", err)
	}
}
