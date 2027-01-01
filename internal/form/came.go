// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"errors"
	"time"
)

var errNotYet = errors.New("not made yet")

// Version names a form as it is now: another question, or another word in
// one, makes another version.
func (f *Form) Version() string { return "" }

// Others are the names of forms that are gone and have messages still.
func (st *Store) Others(forms *Set) ([]string, error) { return nil, errNotYet }

// ExpireOthers deletes what those have that is due, by the form as it was
// when it was sent.
func (st *Store) ExpireOthers(forms *Set, sent func(ver string) *Form, now time.Time) (int, error) {
	return 0, errNotYet
}
