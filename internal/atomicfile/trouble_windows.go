// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import "syscall"

// noRoom is a full disk, which Windows says in two ways, and inTheWay a file
// another program has open or has locked a part of.
var noRoom, inTheWay = []syscall.Errno{112, 39}, []syscall.Errno{errorSharingViolation, 33}
