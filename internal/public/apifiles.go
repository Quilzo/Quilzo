// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// doorPages are the files that other programs read, where the owner lets them.
type doorPages struct{}

func (doorPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (doorPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (doorPages) Tells(st *Site, a *privacy.App) {}
