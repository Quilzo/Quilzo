// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Every pattern in the program compiles. One is compiled when it is first
// used, so without this a mistake in one would be found by whoever needed it.
func TestEveryPatternInTheProgramCompiles(t *testing.T) {
	n, err := lazyre.Check()
	if err != nil {
		t.Fatal(err)
	}
	if n < 300 {
		t.Fatalf("only %d patterns were looked at; the list is not the program's", n)
	}
}
