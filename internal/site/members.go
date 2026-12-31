// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import "strings"

// MembersOnlyField marks a page as for signed-in members (internal/public).
const MembersOnlyField = "members_only"

// MembersOnly reports whether a page is for signed-in members. Every reader
// of the field asks here.
//
// Anything but a clear no closes the page. Each reader counted only a real
// true, so a page whose field somebody had typed as "True" or "yes" was
// public, in the sitemap and in search, with no word about it. A mistake that
// closes a page is seen by its owner; one that opens it is seen by everybody
// else.
func MembersOnly(body any) bool {
	m, _ := body.(map[string]any)
	v, there := m[MembersOnlyField]
	return there && !clearNo(v)
}

// clearNo is a value that can only mean no: false, nothing, zero, or one of
// the words for it in English, which is what every form and command here
// writes.
func clearNo(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case bool:
		return !t
	case float64:
		return t == 0
	case int:
		return t == 0
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "", "false", "no", "n", "off", "0":
			return true
		}
	}
	return false
}
