// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

import "errors"

// hangup has nothing to send where there is no SIGHUP, as on Windows: the test that
// would send it reloads the site directly there instead.
func hangup() error { return errors.New("there is no SIGHUP here") }
