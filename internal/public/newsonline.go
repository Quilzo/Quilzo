// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// newsPages is asking for news, saying yes to it from the letter, and leaving.
type newsPages struct{}

func (newsPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (newsPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (newsPages) Tells(st *Site, a *privacy.App) {}
