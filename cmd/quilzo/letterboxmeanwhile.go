// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import "time"

// meanwhile is what was written here in some fields of a record that somebody
// changed there first. What they wrote stands, and this is kept beside it.
type meanwhile struct {
	Shelf string            `json:"shelf"`
	By    string            `json:"by,omitempty"`
	At    time.Time         `json:"at"`
	Mine  map[string]string `json:"mine"`
}

// changedMeanwhile is what somebody reads whose words gave way.
func changedMeanwhile(by string) string {
	if by == "" {
		by = "Somebody"
	}
	return by + " changed this meanwhile. Here is how it is now. What you wrote is still here."
}
