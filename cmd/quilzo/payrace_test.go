// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/pay"
)

// gatedProvider holds its first Make until it is let go, so a sync can be
// caught in the middle of making links.
type gatedProvider struct {
	*shopProvider
	mu      sync.Mutex
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (g *gatedProvider) Make(ctx context.Context, o pay.Offer, opt pay.Options) (pay.Link, error) {
	g.once.Do(func() { close(g.started); <-g.release })
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shopProvider.Make(ctx, o, opt)
}

func (g *gatedProvider) Retire(ctx context.Context, l pay.Link) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shopProvider.Retire(ctx, l)
}

func (g *gatedProvider) Selling(ctx context.Context) (map[string]bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shopProvider.Selling(ctx)
}

// Payments turned off while a sync is making links leave nothing selling.
// The sync held a lock of its own process only, and turning off read the
// book before the sync wrote it: the links the sync made were never
// retired, and sold with payments off.
func TestPaymentsTurnedOffDuringASyncLeaveNothingSelling(t *testing.T) {
	root, prov := shopStore(t)
	g := &gatedProvider{shopProvider: prov, started: make(chan struct{}), release: make(chan struct{})}
	payProviderSeam = func(string) (pay.Provider, error) { return g, nil }
	on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe, ShipTo: []string{"GB"}}, "", asAdmin("dana"))
	if err != nil || !on {
		t.Fatalf("turning payments on: %v %v", on, err)
	}

	synced := make(chan error, 1)
	go func() {
		_, _, err := syncPay(root, asAdmin("dana"))
		synced <- err
	}()
	<-g.started
	disabled := make(chan error, 1)
	go func() { disabled <- payDisable(root, asAdmin("dana")) }()
	select {
	case err := <-disabled:
		close(g.release)
		<-synced
		t.Fatalf("payments were turned off in the middle of a sync: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(g.release)
	if err := <-synced; err != nil {
		t.Fatal(err)
	}
	if err := <-disabled; err != nil {
		t.Fatal(err)
	}

	selling, err := g.Selling(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(selling) != 0 {
		t.Fatalf("%d links still sell at the provider with payments off", len(selling))
	}
	book, err := loadPayBook(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range book.Links {
		if l.Live() {
			t.Fatalf("%s is still selling in the book with payments off", l.ID)
		}
	}
}
