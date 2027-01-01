// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// pagesPart is this: pages that differ from visitor to visitor, which are
// trials of two, the ones that go by where somebody comes from, and other
// companies' code in them.
type pagesPart struct{}

func (pagesPart) Offer(root string, k *pagesKept, o *letterbox.Offer) error { return nil }

func (pagesPart) Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error) {
	return nil, nil
}

func (pagesPart) Took(root string, in tookIn) error { return nil }

func (pagesPart) Did(root string, st *boxState, did []letterbox.Did) error { return nil }

func (pagesPart) Screen(root string, o *admin.OnlineParts) {}
