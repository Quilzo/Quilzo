// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package main

// Where Quilzo itself runs online there is no letterbox beside it, and nobody
// to hear of what is changed here.

func noteErased(string, ...string) error               { return nil }
func noteBlocked(string, string, bool) error           { return nil }
func sharesOnline(string) bool                         { return false }
func wroteMeanwhile(string, string) (meanwhile, error) { return meanwhile{}, nil }
