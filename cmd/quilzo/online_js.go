// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package main

import "github.com/quilzo/quilzo/internal/admin"

// onlineHooks is nothing where it is online already.
func onlineHooks(string, string) *admin.Online { return nil }

func movedAway(string) bool { return false }
