// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Forms as they were when a page with them went online. What somebody writes
// on such a page comes weeks later perhaps, when the form asks something else
// or is gone, and it is read, and kept for as long as it said, by the form
// they wrote it on.

var reFormVer = lazyre.New(`^[0-9a-f]{16}$`)

func formsSentPath(root, ver string) string { return filepath.Join(root, "forms-sent", ver+".json") }

// formSent is a form in a version, nil where nobody here knows it.
func formSent(root, ver string) *form.Form {
	if !reFormVer.MatchString(ver) {
		return nil
	}
	b, err := atomicfile.Read(formsSentPath(root, ver))
	if err != nil {
		return nil
	}
	f := &form.Form{}
	if json.Unmarshal(b, f) != nil || f.Version() != ver {
		return nil
	}
	return f
}

// keepForms keeps the forms of pages that are about to go online, by name and
// version.
func keepForms(root string, those map[string]string) error {
	if len(those) == 0 {
		return nil
	}
	set, err := loadForms(root)
	if err != nil {
		return err
	}
	for name, ver := range those {
		if formSent(root, ver) != nil {
			continue
		}
		f, ok := (*form.Form)(nil), false
		if set != nil {
			f, ok = set.Get(name)
		}
		if !ok || f.Version() != ver {
			return errors.New("a form was changed while your pages were made ready. Look once more, and press again")
		}
		b, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(formsSentPath(root, ver)), 0o700); err != nil {
			return err
		}
		if err := atomicfile.Write(formsSentPath(root, ver), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}
