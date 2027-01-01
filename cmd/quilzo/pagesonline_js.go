// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"

	"github.com/quilzo/quilzo/internal/admin"
)

// pagesHooks is nothing in the part that is online itself: nobody puts pages
// there from their own computer.
func pagesHooks(context.Context, string, string, *deskRun) (*admin.PagesOnline, *admin.Answers, error) {
	return nil, nil, nil
}
