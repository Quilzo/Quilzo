// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// mailPart is this: the newsletter, the web app's own address, and how many web
// apps share the account.
type mailPart struct{}

func (mailPart) Offer(root string, k *pagesKept, o *letterbox.Offer) error { return nil }

func (mailPart) Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error) {
	return nil, nil
}

func (mailPart) Took(root string, in tookIn) error { return nil }

func (mailPart) Did(root string, st *boxState, did []letterbox.Did) error { return nil }

func (mailPart) Screen(root string, o *admin.OnlineParts) {}
