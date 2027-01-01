// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// moneyPart is this: deposits, what rings a telephone, and pages that open at a
// minute.
type moneyPart struct{}

func (moneyPart) Offer(root string, k *pagesKept, o *letterbox.Offer) error { return nil }

func (moneyPart) Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error) {
	return nil, nil
}

func (moneyPart) Took(root string, in tookIn) error { return nil }

func (moneyPart) Did(root string, st *boxState, did []letterbox.Did) error { return nil }

func (moneyPart) Screen(root string, o *admin.OnlineParts) {}
