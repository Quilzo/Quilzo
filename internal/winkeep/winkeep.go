// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package winkeep locks a secret so that only the person using this computer
// can open it again.
//
// Windows does it with a key it makes from the person's own sign-in (DPAPI),
// so there is none for Quilzo to look after. A sealed file that is copied to
// another computer, or read by somebody else on this one, does not open. A
// program that runs as the same person can open it, as it can all that is
// theirs.
//
// Elsewhere, where Quilzo is only built and tested, the key lies in a file
// beside the sealed one. That keeps a copy of the one from being read without
// the other, and no more.
package winkeep

import "errors"

// Keep seals and opens.
type Keep struct{ dir string }

// New is for what is kept in the folder dir. Off Windows the key goes there as
// well, and the folder is made when it is missing. Windows does not look at it.
func New(dir string) *Keep { return &Keep{dir} }

// purpose goes into every seal, so that nothing another program sealed for the
// same person opens here by mistake, or the other way round. Changing it
// closes all that was sealed before.
const purpose = "Quilzo: the connection to Cloudflare, 1"

var errEmpty = errors.New("there is nothing to seal or open")
