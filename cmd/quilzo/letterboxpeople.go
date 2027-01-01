// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// peoplePart is this: people and lists that they share: accounts, roles, what
// members keep, and boards.
type peoplePart struct{}

func (peoplePart) Offer(root string, k *pagesKept, o *letterbox.Offer) error { return nil }

func (peoplePart) Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error) {
	return nil, nil
}

func (peoplePart) Took(root string, in tookIn) error { return nil }

func (peoplePart) Did(root string, st *boxState, did []letterbox.Did) error { return nil }

func (peoplePart) Screen(root string, o *admin.OnlineParts) {}
