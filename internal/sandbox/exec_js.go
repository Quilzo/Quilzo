// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package sandbox

import "errors"

// execSelf is refused: the platform starts no programs, and keeps this one
// apart itself.
func execSelf(string, []string, []string) error { return errors.ErrUnsupported }
