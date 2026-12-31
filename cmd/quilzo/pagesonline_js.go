// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import "github.com/quilzo/quilzo/internal/admin"

// pagesHooks is nothing in the part that is online itself: nobody puts pages
// there from their own computer.
func pagesHooks(string, string, func(url string)) (*admin.PagesOnline, error) { return nil, nil }
