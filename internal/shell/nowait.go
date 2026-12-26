// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package shell

import "syscall"

// openNoWait opens a named pipe without waiting for somebody at its other
// end, so that one left in a workspace holds nobody up.
const openNoWait = syscall.O_NONBLOCK
