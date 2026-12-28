// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package main

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall/js"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/allowance"
)

// onlineHooks is what there is to say where it is online already: how much of
// the day is used, as both parts count it (cloud/office.js), asked for once a
// minute at the most.
func onlineHooks(string, string) *admin.Online {
	var mu sync.Mutex
	var at time.Time
	var last allowance.Meter
	return &admin.Online{Site: os.Getenv("SITE_URL"), Admin: os.Getenv("ADMIN_URL"),
		Used: func(ctx context.Context) (allowance.Meter, error) {
			mu.Lock()
			defer mu.Unlock()
			if time.Since(at) < time.Minute {
				return last, nil
			}
			said, err := usedToday(ctx)
			if err != nil {
				return last, err
			}
			m, err := allowance.Measure([]byte(said), time.Now())
			if err == nil {
				last, at = m, time.Now()
			}
			return m, err
		}}
}

func usedToday(ctx context.Context) (string, error) {
	host := js.Global().Get("quilzo")
	if host.Type() != js.TypeObject || host.Get("used").Type() != js.TypeFunction {
		return "", errors.New("nothing here counts what is used")
	}
	type answer struct {
		text string
		err  error
	}
	got := make(chan answer, 1)
	yes := js.FuncOf(func(_ js.Value, a []js.Value) any { got <- answer{text: a[0].String()}; return nil })
	no := js.FuncOf(func(js.Value, []js.Value) any {
		got <- answer{err: errors.New("what is used today could not be asked for just now")}
		return nil
	})
	host.Call("used").Call("then", yes, no)
	select {
	case a := <-got:
		yes.Release()
		no.Release()
		return a.text, a.err
	case <-ctx.Done():
		// Both are left for the answer that may still come.
		return "", ctx.Err()
	}
}

func movedAway(string) bool { return false }
