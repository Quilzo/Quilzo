// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/url"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/lazyre"
)

var mediaAddress = lazyre.New(`/media/([0-9a-f]{64})`)

// mendAt is where somebody goes to mend what the accessibility check found:
// the video that has no captions, the design, or the page itself, open to be
// changed. The finding named a command to type and led nowhere.
func mendAt(f a11y.Finding) string {
	if f.OfMedia() {
		if m := mediaAddress.FindStringSubmatch(f.Excerpt); m != nil {
			return "/media?show=" + m[1] + "#captions-" + m[1]
		}
		return "/media"
	}
	if f.OfTheLook() {
		return "/design"
	}
	if f.Page == "" {
		return ""
	}
	return "/change?page=" + url.QueryEscape(f.Page)
}
