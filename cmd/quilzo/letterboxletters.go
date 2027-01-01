// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// lettersPart is this: letters beside those of forms: comments, reviews,
// questions for the shop, and the files and the answers to any of them. It also
// tells the letterbox the words of the pages, for the search and the model.
type lettersPart struct{}

func (lettersPart) Offer(root string, k *pagesKept, o *letterbox.Offer) error { return nil }

func (lettersPart) Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error) {
	return nil, nil
}

func (lettersPart) Took(root string, in tookIn) error { return nil }

func (lettersPart) Did(root string, st *boxState, did []letterbox.Did) error { return nil }

func (lettersPart) Screen(root string, o *admin.OnlineParts) {}
