// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// moneyPages is the deposit that holds a booked time.
type moneyPages struct{}

func (moneyPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (moneyPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (moneyPages) Tells(st *Site, a *privacy.App) {}
