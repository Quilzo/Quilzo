// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package js

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
)

var (
	// Lock is the file that locks a letter. It stands beside the pages, and a
	// page fetches it when somebody begins to write (bring.js).
	//go:embed kem.js
	Lock string
	// Sign is the letterbox's check of who asks it, uploaded beside Box.
	//go:embed sign2.js
	Sign string
	// Bring fetches Lock, and stands in the page before its script.
	//go:embed bring.js
	Bring string

	// LockSum is how a page knows that file, "sha256-…". In quotes it is what
	// the page's policy lets run.
	LockSum = func() string {
		sum := sha256.Sum256([]byte(Lock))
		return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	}()
)
