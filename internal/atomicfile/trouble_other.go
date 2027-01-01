// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package atomicfile

import "syscall"

// noRoom is a full disk, or a person's full share of one. Nothing is in the
// way of a file here: one that is open can be replaced.
var noRoom, inTheWay = []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT}, []syscall.Errno(nil)
