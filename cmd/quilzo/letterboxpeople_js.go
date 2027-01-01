// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package main

import (
	"context"
	"errors"
)

// Where Quilzo itself runs online there is no letterbox beside it, and nobody
// to hear of what is changed here.

func noteErased(string, ...string) error               { return nil }
func noteBlocked(string, string, bool) error           { return nil }
func sharesOnline(string) bool                         { return false }
func wroteMeanwhile(string, string) (meanwhile, error) { return meanwhile{}, nil }

func letInAgain(context.Context, string, string, *Caller) (string, error) {
	return "", errors.New("here an account is opened again with one of its recovery codes. Whoever has none left needs a new invitation")
}
