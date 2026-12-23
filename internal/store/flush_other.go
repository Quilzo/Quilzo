// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package store

// flushesLater is whether an object can be flushed after it is written, by
// opening it again: what lets a commit flush once for everything it wrote.
const flushesLater = true
