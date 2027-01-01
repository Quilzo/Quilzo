// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/booking"
)

// boxSet is what a set of finished pages has that writes to the letterbox:
// the forms and their versions, the services, the pages and printed codes
// that are counted, and the number of the key they lock to.
type boxSet struct {
	Forms    map[string]string `json:"forms,omitempty"`
	Services []booking.Service `json:"services,omitempty"`
	Pages    []string          `json:"pages,omitempty"`
	Codes    []string          `json:"codes,omitempty"`
	Key      uint32            `json:"key,omitempty"`
}

var errNoLetterbox = errors.New("not made yet")

// fetchLetters looks once into the letterbox and keeps what is there.
func fetchLetters(ctx context.Context, root string) (admin.Looked, error) {
	return admin.Looked{}, errNoLetterbox
}

// letterboxHooks is the letterbox for the screens.
func letterboxHooks(root string, o *pagesOnline) *admin.Answers { return nil }

// ask writes down what a command or Claude wishes, for the person to press.
func ask(root string, a admin.Wish) error { return errNoLetterbox }
