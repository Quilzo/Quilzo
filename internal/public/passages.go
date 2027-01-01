// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// askPages is the chatbot that a model answers, and the passages it picks from.
type askPages struct{}

func (askPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (askPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (askPages) Tells(st *Site, a *privacy.App) {}
