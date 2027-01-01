// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// peoplePages are the pages of people who have an account in a web app that is
// online: joining, their account, the lists and boards they share.
type peoplePages struct{}

func (peoplePages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (peoplePages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (peoplePages) Tells(st *Site, a *privacy.App) {}
