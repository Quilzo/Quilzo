// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"strings"
	"syscall"
)

// Trouble is what somebody who is no administrator is told when an error came
// from the disk and not from what they did, and "" for any other. What the
// system says of it names a file they never heard of.
//
// It is known by the system's own words, because an error has been through
// many hands by the time it is shown and most of them kept only what it said.
func Trouble(said string) string {
	has := func(all []syscall.Errno) bool {
		for _, e := range all {
			if strings.Contains(said, e.Error()) {
				return true
			}
		}
		return false
	}
	switch {
	case said == "":
	case has(noRoom):
		return "There is no room left on the disk of this computer, so this was not saved. What you made before is safe. " +
			"Empty the recycle bin or move something large away, and try again."
	case has(inTheWay):
		return "Another program has a file of your web app open, so this was not saved. A virus scanner does that for a moment. " +
			"What you made before is safe. Wait a little, and try again."
	}
	return ""
}
