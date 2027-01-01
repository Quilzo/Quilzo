// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import "github.com/quilzo/quilzo/internal/privacy"

// bellPages is ringing somebody's device when something happens, and the
// owner's own telephone among them.
type bellPages struct{}

func (bellPages) Into(st *Site, page, lang string) (string, error) { return page, nil }

func (bellPages) Files(st *Site) (map[string][]byte, error) { return nil, nil }

func (bellPages) Tells(st *Site, a *privacy.App) {}
