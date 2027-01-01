// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// laterPages are the pages that come, go or change at a minute, while the
// owner's computer may be off.
type laterPages struct{}

func (laterPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (laterPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (laterPages) Tells(st *Site, a *privacy.App) {}
