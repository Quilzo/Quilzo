// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package store

// flushesLater is whether an object can be flushed after it is written, by
// opening it again. Windows flushes only a file open for writing, and an
// object is read-only from the moment it has its name, so here each is
// flushed as it is written. The name itself is NTFS's to keep, in its own
// journal: a directory cannot be flushed there at all.
const flushesLater = false
