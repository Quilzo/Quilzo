// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

// Letterbox is where what people send goes from pages that are files, when
// they are online: a program beside them that takes it, and the key it is
// locked to in their browser (internal/letterbox).
type Letterbox struct {
	// At is its address and App whose it is.
	At, App string
	// Key is the number of the key and Pub the key, 65 bytes.
	Key uint32
	Pub []byte
	// Shop is who reads it, and Phone and Email how else to reach them:
	// what stands there without a script, or when nothing can be taken.
	Shop, Phone, Email string
}
