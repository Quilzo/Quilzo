// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/pay"
)

const (
	keyForTrying = "rk_test_0123456789abcdef"
	keyRolled    = "rk_test_fedcba9876543210"
	keyForReal   = "rk_live_0123456789abcdef"
)

// keyedShop is the demonstration shop with no key, and one Stripe account
// behind the keys: two for trying, which see one another's links, and one
// that takes real money.
func keyedShop(t *testing.T) (root string, trying, real *shopProvider) {
	t.Helper()
	root, trying = shopStore(t)
	real = &shopProvider{live: true}
	payProviderSeam = nil
	was := stripeWith
	stripeWith = func(key string) pay.Provider {
		if key == keyForReal {
			return real
		}
		return trying
	}
	t.Cleanup(func() { stripeWith = was })
	return root, trying, real
}

// An owner with no command line gives the key on the screen: it is tried,
// kept sealed, and payments can be turned on with it by them alone. The next
// key of the same account takes its place at once, one for real money makes
// the links again, and taking it away turns payments off.
func TestTheStripeKeyIsGivenOnTheScreen(t *testing.T) {
	root, trying, real := keyedShop(t)
	seedPolicy(t, root, [2]string{"dana", "admin"})
	dana := admin.Actor{Name: "dana"}
	hooks := payHooks(root, func(admin.Actor) *Caller { return asAdmin("dana") })
	status := func() admin.PayStatus {
		t.Helper()
		st, err := hooks.Status()
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := status(); st.Key || st.KeyProblem != "" {
		t.Fatalf("with no key the screen is told %+v", st)
	}
	kept, err := hooks.KeepKey(context.Background(), " "+keyForTrying+"\n", dana)
	if err != nil || kept.Live || kept.On || !status().Key || status().LiveKey {
		t.Fatalf("keeping a key for trying: %+v %v", kept, err)
	}
	if on, err := hooks.Enable([]string{"GB"}, "Thank you.", dana); err != nil || !on || len(trying.made) == 0 {
		t.Fatalf("payments with the key that was pasted: %v %v", on, err)
	}
	sold := len(trying.made)

	if kept, err = hooks.KeepKey(context.Background(), keyRolled, dana); err != nil || !kept.On || len(trying.retired) != 0 || len(trying.made) != sold {
		t.Fatalf("a new key of the same account: %+v %v, retired %v", kept, err, trying.retired)
	}
	if k, _ := readSecret(root, paySecret); k != keyRolled {
		t.Fatal("the new key is not the one that is kept")
	}

	if kept, err = hooks.KeepKey(context.Background(), keyForReal, dana); err != nil || !kept.On || !kept.Live {
		t.Fatalf("the key for real money: %+v %v", kept, err)
	}
	if len(trying.retired) != sold || len(real.made) != sold {
		t.Errorf("%d of %d test links retired, %d made for real money", len(trying.retired), sold, len(real.made))
	}
	st := status()
	if !st.LiveKey || st.Provider == "" || strings.Join(st.Options.ShipTo, "") != "GB" || st.Options.Done != "Thank you." {
		t.Errorf("payments were not kept as they were set: %+v", st)
	}

	if problem, err := hooks.DropKey(dana); err != nil || problem != "" {
		t.Fatalf("removing it: %q %v", problem, err)
	}
	if st := status(); st.Key || st.Provider != "" || len(real.retired) != sold {
		t.Errorf("with the key gone: %+v, %d retired", st, len(real.retired))
	}

	log := auditText(t, root)
	if !strings.Contains(log, "secret.set") || !strings.Contains(log, "secret.remove") {
		t.Error("the log does not say the key was kept and removed")
	}
	kepts, _ := os.ReadFile(agentSecretsPath(root))
	for _, k := range []string{keyForTrying, keyRolled, keyForReal} {
		if strings.Contains(log, k) || strings.Contains(string(kepts), k) {
			t.Error("a key is readable in the log or in the store")
		}
	}
}

// A key Stripe does not take replaces nothing, and one that is set where
// Quilzo is started is not changed by a screen that would have no effect.
func TestAKeyThatDoesNotWorkReplacesNothing(t *testing.T) {
	root, trying, _ := keyedShop(t)
	seedPolicy(t, root, [2]string{"dana", "admin"})
	if _, err := keepPayKey(context.Background(), root, keyForTrying, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	trying.fail = pay.ErrUnreachable
	if _, err := keepPayKey(context.Background(), root, keyRolled, asAdmin("dana")); err == nil {
		t.Fatal("a key that was never tried is kept")
	}
	trying.fail = nil
	if _, err := keepPayKey(context.Background(), root, "pk_test_0123456789abcdef", asAdmin("dana")); err == nil {
		t.Fatal("a publishable key is kept")
	}
	if k, _ := readSecret(root, paySecret); k != keyForTrying {
		t.Fatal("the key that worked was replaced")
	}
	if _, err := keepPayKey(context.Background(), root, keyRolled, &Caller{Name: "rae", Kind: "human", Role: "author"}); err == nil {
		t.Error("somebody who may not grant changed who is paid")
	}

	t.Setenv("QUILZO_SECRET_STRIPE", keyRolled)
	if _, err := keepPayKey(context.Background(), root, keyForReal, asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "QUILZO_SECRET_STRIPE") {
		t.Errorf("a key that would not be used was taken: %v", err)
	}
	var st admin.PayStatus
	if payKeyState(root, &st); !st.Key || !st.KeyOutside {
		t.Errorf("the screen is not told where the key comes from: %+v", st)
	}
	t.Setenv("QUILZO_SECRET_STRIPE", "nonsense")
	st = admin.PayStatus{}
	if payKeyState(root, &st); st.Key || st.KeyProblem == "" {
		t.Errorf("a key of no use is not said to be one: %+v", st)
	}
}

// Whose key it is decides who is paid, so with two administrators neither
// moves a running shop to another account alone, nor changes the key under a
// request that waits.
func TestAnotherAccountsKeyNeedsASecondAdministrator(t *testing.T) {
	root, trying, real := keyedShop(t)
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"sam", "admin"})
	if _, err := keepPayKey(context.Background(), root, keyForTrying, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe}, "", asAdmin("dana")); err != nil || on {
		t.Fatal(on, err)
	}
	if _, err := keepPayKey(context.Background(), root, keyForReal, asAdmin("dana")); err == nil {
		t.Error("the key was changed under a request that waits")
	}
	if _, err := dropPayKey(root, asAdmin("dana")); err == nil {
		t.Error("the key was removed under a request that waits")
	}
	if err := applyPay(root, dual.PayChange{Provider: pay.ProviderStripe}, []string{"dana", "sam"}, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dualStore(root).Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := syncPay(root, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	if _, err := keepPayKey(context.Background(), root, keyForReal, asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "second administrator") {
		t.Errorf("one of two administrators moved the money: %v", err)
	}
	if k, _ := readSecret(root, paySecret); k != keyForTrying || len(real.made) != 0 || len(trying.retired) != 0 {
		t.Error("the refusal changed something")
	}
	if kept, err := keepPayKey(context.Background(), root, keyRolled, asAdmin("dana")); err != nil || !kept.On {
		t.Errorf("a new key of the same account was refused: %v", err)
	}
}

// slowProvider is a provider during whose answer something else happens.
type slowProvider struct {
	*shopProvider
	during func()
}

func (p slowProvider) Selling(ctx context.Context) (map[string]bool, error) {
	p.during()
	return p.shopProvider.Selling(ctx)
}

// A request made while another key is being tried is for the key that was
// there when it was made.
func TestAKeyDoesNotSlipUnderARequestMadeMeanwhile(t *testing.T) {
	root, trying, real := keyedShop(t)
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"sam", "admin"})
	if _, err := keepPayKey(context.Background(), root, keyForTrying, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	stripeWith = func(key string) pay.Provider {
		if key != keyForReal {
			return trying
		}
		return slowProvider{real, func() {
			if on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe}, "", asAdmin("dana")); err != nil || on {
				t.Error(on, err)
			}
		}}
	}
	if _, err := keepPayKey(context.Background(), root, keyForReal, asAdmin("sam")); err == nil {
		t.Error("the key was changed under a request that waits")
	}
	if k, _ := readSecret(root, paySecret); k != keyForTrying {
		t.Error("the request is for another key now")
	}
}
