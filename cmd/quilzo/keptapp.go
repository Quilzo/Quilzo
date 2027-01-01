// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/starter"
	"github.com/quilzo/quilzo/internal/store"
)

// What belongs to one person's web app beside its pages, as it was with each
// that was published (admin.Whole): a small file for each, named by the
// commit its pages are.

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
	keptSettings = []string{"site.name", "site.description", "site.events", "site.blog", "site.feed", "site.catalogue",
		"site.icon", "site.icon_maskable", "site.icon_initial", "site.screenshots"}
	keptFiles = []string{"menus.json", "types.json", "listings.json", "forms.json", "assistants.json", "provenance.json", "features/site-prior.json"}
)

// goingBack names the web app that is being put back, for as long as that
// takes: a computer that is switched off in the middle of it finishes at the
// next start, and nobody has the pages of one with the menu of another.
func goingBack(root string) string { return filepath.Join(root, "published-apps", "going-back") }

// keptInstalled is the folder of the store that says what was added.
const keptInstalled = "features/installed"

// keptLookMost bounds what a design may take of the disk with each publish.
const keptLookMost = 16 << 20

func keptAppPath(root, at string) string {
	return filepath.Join(root, "published-apps", at+".json")
}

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

// keptAppHooks are how one person's admin writes it down and puts it back.
func keptAppHooks(root, templates string) *admin.Whole {
	return &admin.Whole{
		Keep: func(at string) error {
			k, err := readKeptApp(root, templates)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(keptAppPath(root, at)), 0o700); err != nil {
				return err
			}
			return saveJSON(keptAppPath(root, at), k)
		},
		Back: func(at string, by admin.Actor) (bool, func(bool), error) {
			if !fileExists(keptAppPath(root, at)) {
				return false, func(bool) {}, nil
			}
			var k keptApp
			if err := loadJSON(keptAppPath(root, at), &k); err != nil {
				return false, nil, err
			}
			was, err := readKeptApp(root, templates)
			if err != nil {
				return false, nil, err
			}
			caller := sessionCaller(by)
			if err := atomicfile.Write(goingBack(root), []byte(at), 0o600); err != nil {
				return false, nil, err
			}
			undo := func() {
				if err := was.put(root, templates, caller); err != nil {
					fmt.Fprintf(os.Stderr, "  %v\n", err)
				}
				_ = atomicfile.Remove(goingBack(root))
			}
			if err := k.put(root, templates, caller); err != nil {
				undo()
				return false, nil, err
			}
			_, unmark, err := markDesignPublished(root, templates, "")
			if err != nil {
				undo()
				return false, nil, err
			}
			record(root, caller.auditRecord("site.back", "/", audit.Success, map[string]string{"commit": at, "name": k.Settings["site.name"]}))
			return true, func(live bool) {
				if live {
					_ = atomicfile.Remove(goingBack(root))
					return
				}
				unmark()
				undo()
			}, nil
		},
		Called: func(at string) string { return keptName(keptAppPath(root, at)) },
	}
}

// keptName reads what one was called, which is the first thing in its file,
// and not the pictures and the letters of its design after that: the list of
// them asks it of a hundred.
func keptName(path string) string {
	f, err := atomicfile.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	in := json.NewDecoder(f)
	for _, want := range []json.Token{json.Delim('{'), "settings"} {
		if t, err := in.Token(); err != nil || t != want {
			return ""
		}
	}
	var settings map[string]string
	if in.Decode(&settings) != nil {
		return ""
	}
	return settings["site.name"]
}

// finishGoingBack finishes what a start finds begun.
func finishGoingBack(root, templates string) error {
	b, err := atomicfile.Read(goingBack(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	at := strings.TrimSpace(string(b))
	s, err := store.Open(root)
	if err != nil {
		return err
	}
	// Only one that was published: the file may have come with a copy.
	if site.WasLive(s, at) && fileExists(keptAppPath(root, at)) {
		var k keptApp
		if err := loadJSON(keptAppPath(root, at), &k); err != nil {
			return err
		}
		if err := k.put(root, templates, resolveCaller(root, "")); err != nil {
			return err
		}
		if _, _, err := markDesignPublished(root, templates, ""); err != nil {
			return err
		}
		if err := s.SetRef(site.RefDraft, at); err != nil {
			return err
		}
		if _, err := site.Publish(s, at); err != nil {
			return err
		}
	}
	return atomicfile.Remove(goingBack(root))
}
