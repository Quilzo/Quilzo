// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"context"
	"crypto/ed25519"
	"errors"
)

// The letterbox is the small program beside the pages that takes what people
// send (internal/letterbox).

// Box is the letterbox of a web app.
type Box struct {
	// Name is the letterbox's own, BoxName of the pages'.
	Account, Name, App string
	// Place is where it keeps things: "eu", or empty for wherever is near. It
	// is chosen once.
	Place string
	// Sign is the public half of the key this computer signs with.
	Sign ed25519.PublicKey
	// Main and Times are the program.
	Main, Times string
}

var errNoBoxYet = errors.New("not made yet")

// BoxName is what the letterbox of the pages called name is called.
func BoxName(name string) string { return name + "-letterbox" }

// PutBox puts it there, or a newer one in its place, and answers with its
// address.
func (c *Cloudflare) PutBox(ctx context.Context, b Box, say func(what string, done, of int64)) (at string, err error) {
	return "", errNoBoxYet
}

// BoxThere says whether the app has one. ErrTaken is one of another app.
func (c *Cloudflare) BoxThere(ctx context.Context, account, name, app string) (bool, error) {
	return false, errNoBoxYet
}

// TakeBoxDown deletes it, and all it keeps.
func (c *Cloudflare) TakeBoxDown(ctx context.Context, account, name, app string) error {
	return errNoBoxYet
}
