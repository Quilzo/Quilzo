// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/starter"
)

// What belongs to one person's web app beside its pages, as it is written down
// to go back to (aswas.go).

// keptApp is one.
type keptApp struct {
	// Settings are those of keptSettings that were set.
	Settings map[string]string `json:"settings"`
	// Files are the files of the store that say what it is made of, by their
	// place in it, and Look those of its design. A layout that is the
	// program's own is named in Standard instead: it is the newest one that
	// is wanted again, and not the one of that day.
	Files    map[string][]byte `json:"files"`
	Look     map[string][]byte `json:"look"`
	Standard []string          `json:"standard,omitempty"`
}

// keptSettings are the settings that say what a web app is, and keptFiles the
// files. What is the person's or the computer's (the telephone number, the
// clock, the address, who may do what) is the same for all of them.
var (
	keptSettings = []string{"site.name", "site.description", "site.events", "site.blog", "site.feed", "site.catalogue", goodsKey,
		"site.icon", "site.icon_maskable", "site.icon_initial", "site.screenshots"}
	keptFiles = []string{"menus.json", "types.json", "listings.json", "assistants.json", "features/site-prior.json"}
)

// goingBack names the web app that is being put back, for as long as that
// takes: a computer that is switched off in the middle of it finishes at the
// next start, and nobody has the pages of one with the menu of another.
func goingBack(root string) string { return filepath.Join(root, "going-back") }

// keptInstalled is the folder of the store that says what was added.
const keptInstalled = "features/installed"

// keptLookMost bounds what a design may take of the disk with each publish.
const keptLookMost = 16 << 20

// keptPart is whether a file of the store is one of those, asked again of what
// is put back: a copy from somewhere else may say anything.
func keptPart(rel string) bool {
	return slices.Contains(keptFiles, rel) ||
		path.Dir(rel) == keptInstalled && strings.HasSuffix(rel, ".json") && filepath.IsLocal(filepath.FromSlash(rel))
}

// readKeptApp is the web app as it is now.
func readKeptApp(root, templates string) (*keptApp, error) {
	k := &keptApp{Settings: map[string]string{}, Files: map[string][]byte{}, Look: map[string][]byte{}}
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, err
	}
	for _, key := range keptSettings {
		if v := cfg.Raw(key); v != "" {
			k.Settings[key] = v
		}
	}
	names := slices.Clone(keptFiles)
	in, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(keptInstalled)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range in {
		if rel := keptInstalled + "/" + e.Name(); keptPart(rel) && !atomicfile.Temp(e.Name()) {
			names = append(names, rel)
		}
	}
	for _, rel := range names {
		b, err := atomicfile.Read(filepath.Join(root, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		k.Files[rel] = b
	}
	shipped, err := starter.Layouts()
	if err != nil {
		return nil, err
	}
	took := 0
	err = filepath.WalkDir(templates, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || atomicfile.Temp(d.Name()) {
			return err
		}
		rel, err := filepath.Rel(templates, p)
		if err != nil {
			return err
		}
		b, err := atomicfile.Read(p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if name, is := strings.CutSuffix(rel, ".html"); is && shipped[name] == string(b) {
			k.Standard = append(k.Standard, name)
			return nil
		}
		if took += len(b); took > keptLookMost {
			return fmt.Errorf("its design is over %d MB", keptLookMost>>20)
		}
		k.Look[rel] = b
		return nil
	})
	return k, err
}

// put has the web app be this one again.
func (k *keptApp) put(root, templates string, by *Caller) error {
	shipped, err := starter.Layouts()
	if err != nil {
		return err
	}
	now, err := readKeptApp(root, templates)
	if err != nil {
		return err
	}
	var put []atomicfile.One
	wanted := map[string]bool{}
	add := func(at string, b []byte) {
		wanted[at] = true
		put = append(put, atomicfile.One{Path: at, Data: b})
	}
	for _, rel := range slices.Sorted(maps.Keys(k.Files)) {
		if !keptPart(rel) {
			return fmt.Errorf("%s is no part of a web app", rel)
		}
		add(filepath.Join(root, filepath.FromSlash(rel)), k.Files[rel])
	}
	for _, rel := range slices.Sorted(maps.Keys(k.Look)) {
		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			return fmt.Errorf("%s is no part of a design", rel)
		}
		add(filepath.Join(templates, filepath.FromSlash(rel)), k.Look[rel])
	}
	for _, name := range append([]string{render.DefaultLayout}, k.Standard...) {
		at := filepath.Join(templates, name+".html")
		if layout, ok := shipped[name]; ok && !wanted[at] {
			add(at, []byte(layout))
		}
	}
	for _, one := range put {
		if err := os.MkdirAll(filepath.Dir(one.Path), 0o700); err != nil {
			return err
		}
	}
	// All of them are written before the first is in its place, so a full disk
	// is met while nothing has changed.
	if err := atomicfile.WriteMany(put, 0o600); err != nil {
		return err
	}
	var gone []string
	for rel := range now.Files {
		gone = append(gone, filepath.Join(root, filepath.FromSlash(rel)))
	}
	for rel := range now.Look {
		gone = append(gone, filepath.Join(templates, filepath.FromSlash(rel)))
	}
	for _, name := range now.Standard {
		gone = append(gone, filepath.Join(templates, name+".html"))
	}
	for _, at := range gone {
		if !wanted[at] {
			if err := atomicfile.Remove(at); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	for _, key := range keptSettings {
		if v := k.Settings[key]; v != "" {
			err = cfg.Set(key, v, "", by.accepter())
		} else {
			err = cfg.Unset(key)
		}
		if err != nil {
			return err
		}
	}
	return saveConfig(root, cfg)
}
