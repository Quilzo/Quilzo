// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThePublicPartHoldsNothingOfTheOwners(t *testing.T) {
	const site = "\x00github.com/quilzo/quilzo/internal/public.(*Site).page\x00"
	for in, want := range map[string]string{
		site: "",
		site + "github.com/quilzo/quilzo/internal/admin.init.func1\x00github.com/quilzo/quilzo/internal/admin.readPath\x00" +
			"github.com/quilzo/quilzo/internal/admin/server.go": "",
		site + "github.com/quilzo/quilzo/internal/admin.(*Server).handleLogin": "admin.(*Server).handleLogin",
		site + "github.com/quilzo/quilzo/internal/scim.Sync":                   "scim.Sync",
		"nothing with a name": "not named as this expects",
	} {
		err := apart([]byte(in))
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, and want %q", in, err, want)
		}
	}
}

// A package that moves or is renamed is still looked for.
func TestTheOwnersPackagesAreThere(t *testing.T) {
	for _, p := range owners {
		if _, err := os.Stat(filepath.Join("..", "..", "internal", p)); err != nil {
			t.Error(err)
		}
	}
}
