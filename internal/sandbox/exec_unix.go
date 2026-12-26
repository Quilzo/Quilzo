// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !js

package sandbox

import "syscall"

func execSelf(argv0 string, argv, env []string) error { return syscall.Exec(argv0, argv, env) }
