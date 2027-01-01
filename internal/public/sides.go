// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// sidesPart is pages that differ: a trial of two, and what is shown to some
// visitors and not to others.
type sidesPart struct{}

func (sidesPart) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (sidesPart) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (sidesPart) Tells(st *Site, a *privacy.App) {}
