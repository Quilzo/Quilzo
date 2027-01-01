// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// lettersPages is what comes beside a form and a booking: files that are sent
// with them, the answer at its link, comments under a page and reviews.
type lettersPages struct{}

func (lettersPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (lettersPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (lettersPages) Tells(st *Site, a *privacy.App) {}
