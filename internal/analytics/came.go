// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"errors"
	"path/filepath"
)

// Online is where the days counted by the letterbox of a web app that is
// online are kept, beside those of the site on this computer.
func Online(dir string) string { return filepath.Join(dir, "online") }

// Keep writes one such day down in the place of what was there for it.
func Keep(dir string, d Day) error { return errors.New("not made yet") }
