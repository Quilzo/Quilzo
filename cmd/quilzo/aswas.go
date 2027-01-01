// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/theme"
)

// A web app as it was, to go back to whole.
//
// A version in the store is its pages. The name, the menus, the look and who
// wrote which page are kept beside them, once and for all versions, because on
// a server they are changed by others and for reasons of their own. One person
// who goes back from a portfolio to the restaurant they had before means all
// of it: they had the restaurant's pages under the portfolio's name, in its
// colours, with its menu. So each web app is written down whole when it is
// published, and before another takes its place.

// asItWas is one of them. Beside is where the rest of it is in the store.
type asItWas struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Commit string    `json:"commit"`
	Beside string    `json:"beside"`
	Name   string    `json:"name,omitempty"`
	// Public is that people could open it like this.
	Public bool `json:"public,omitempty"`
}

// maxAsItWas is how many are remembered: a year of publishing ten times a day.
const maxAsItWas = 4000

func asItWasPath(root string) string { return filepath.Join(root, "as-it-was.json") }

// besidePages is what makes a web app what it is, besides its pages. A file
// that is not there is nil.
type besidePages struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Menus       []byte `json:"menus"`
	Theme       []byte `json:"theme"`
	Layer       []byte `json:"layer"`
	// Feature is the record of the package that made it, and Prior what was
	// there before the first one: by these the next one knows what to replace.
	Feature []byte `json:"feature"`
	Prior   []byte `json:"prior"`
	// Forms and Wrote do not make it another web app: the forms, of which one
	// it shows may be gone by then, and who wrote each page.
	Forms []byte                       `json:"forms"`
	Wrote map[string]provenance.Record `json:"wrote"`
}

// besideNow reads it as it is now, for the pages of a commit.
func besideNow(root, dir string, s *store.Store, commit string) (besidePages, error) {
	var b besidePages
	cfg, err := loadConfig(root)
	if err != nil {
		return b, err
	}
	b.Name, b.Description = cfg.Raw("site.name"), cfg.Raw("site.description")
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return b, err
	}
	files := map[string]*[]byte{menuPath(root): &b.Menus, filepath.Join(dir, themeFile): &b.Theme, filepath.Join(dir, theme.LayerFile): &b.Layer,
		sitePriorPath(root): &b.Prior, formsPath(root): &b.Forms}
	if name := siteOwner(installed); name != "" {
		files[featureInstalledPath(root, name)] = &b.Feature
	}
	for path, into := range files {
		if *into, err = atomicfile.Read(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return b, err
		}
	}
	idx, err := loadProvenance(root)
	if err != nil {
		return b, err
	}
	ids, err := site.PageIDsAt(s, commit)
	if err != nil {
		return b, err
	}
	b.Wrote = map[string]provenance.Record{}
	for page, id := range ids {
		if r, ok := idx.Get(page); ok && r.ContentHash == id {
			b.Wrote[page] = r
		}
	}
	return b, nil
}

// siteOwner is the package that made the web app, "" when none did.
func siteOwner(installed map[string]*feature.Installed) string {
	for name, in := range installed {
		if slices.Contains(in.Owns, feature.SiteRef) {
			return name
		}
	}
	return ""
}

// is names a web app by what it is: the same pages with the same things beside
// them are the same one.
func (b besidePages) is(commit string) (string, error) {
	b.Forms, b.Wrote = nil, nil
	all, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte(commit+"\n"), all...))
	return hex.EncodeToString(sum[:])[:24], nil
}

// webAppNow is the web app as it is now, not yet written down. Its commit is
// empty when there is none.
func webAppNow(root, dir string, s *store.Store) (asItWas, besidePages, error) {
	now := asItWas{At: time.Now().UTC(), Commit: s.GetRef(site.RefDraft)}
	live := s.GetRef(site.RefLive)
	if now.Commit == "" {
		now.Commit = live
	}
	if now.Commit == "" {
		return now, besidePages{}, nil
	}
	b, err := besideNow(root, dir, s, now.Commit)
	if err != nil {
		return now, b, err
	}
	if now.ID, err = b.is(now.Commit); err != nil {
		return now, b, err
	}
	was := publishedDesign(root)
	now.Name, now.Public = b.Name, now.Commit == live && (was == "" || was == designNow(dir))
	return now, b, nil
}

// keepAsItWas writes down the web app as it is now, and answers which it is.
func keepAsItWas(root, dir string, s *store.Store) (asItWas, error) {
	now, b, err := webAppNow(root, dir, s)
	if err != nil || now.Commit == "" {
		return now, err
	}
	if now.Beside, err = s.PutBlob(b); err != nil {
		return now, err
	}
	defer keepGood(root)
	return now, atomicfile.Update(asItWasPath(root), func(list *[]asItWas) error {
		if i := slices.IndexFunc(*list, func(w asItWas) bool { return w.ID == now.ID }); i >= 0 {
			was := (*list)[i]
			was.Beside = now.Beside
			if was.Public || !now.Public {
				(*list)[i], now = was, was
				return nil
			}
			// It was kept before it was public. It is now, since now.
			*list = slices.Delete(*list, i, i+1)
		}
		*list = append(*list, now)
		if n := len(*list) - maxAsItWas; n > 0 {
			*list = slices.Delete(*list, 0, n)
		}
		return nil
	})
}

func loadAsItWas(root string) ([]asItWas, error) {
	var list []asItWas
	return list, loadJSON(asItWasPath(root), &list)
}

// goBackTo makes the web app the one it was. It is written down as it is now
// first, unless what is there is half of something, and is that again when
// this stops halfway.
func goBackTo(root, dir string, s *store.Store, id string, half bool, caller *Caller) (went asItWas, err error) {
	list, err := loadAsItWas(root)
	if err != nil {
		return went, err
	}
	i := slices.IndexFunc(list, func(w asItWas) bool { return w.ID == id })
	if i < 0 {
		return went, admin.ErrNoSuchWas
	}
	went = list[i]
	var to besidePages
	if err := s.GetBlob(went.Beside, &to); err != nil {
		return went, err
	}
	now, from, err := webAppNow(root, dir, s)
	if err == nil && !half {
		_, err = keepAsItWas(root, dir, s)
	}
	if err != nil {
		return went, err
	}
	// The pages first, and only over those that were written down: nothing
	// else is changed when somebody saved meanwhile.
	draft := s.GetRef(site.RefDraft)
	if draft != "" && draft != now.Commit {
		return went, admin.ErrWasMoved
	}
	if s.CompareAndSwapRef(site.RefDraft, draft, went.Commit) != nil {
		return went, admin.ErrWasMoved
	}
	undo := func() {
		_ = from.putBack(root, dir, s, now.Commit, caller)
		_ = s.CompareAndSwapRef(site.RefDraft, went.Commit, now.Commit)
	}
	if err := to.putBack(root, dir, s, went.Commit, caller); err != nil {
		undo()
		return went, err
	}
	if !went.Public || half && s.GetRef(site.RefLive) == went.Commit {
		return went, nil
	}
	_, undoDesign, err := markDesignPublished(root, dir, "")
	if err == nil {
		_, err = site.Publish(s, went.Commit)
	}
	if err != nil {
		undoDesign()
		undo()
		return went, err
	}
	return went, nil
}

// putBack puts what is beside the pages of a commit in its place again.
func (b besidePages) putBack(root, dir string, s *store.Store, commit string, caller *Caller) error {
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	for key, was := range map[string]string{"site.name": b.Name, "site.description": b.Description} {
		if was == "" {
			err = cfg.Unset(key)
		} else {
			err = cfg.Set(key, was, "as it was in the web app gone back to", caller.Name)
		}
		if err != nil {
			return err
		}
	}
	if err := saveConfig(root, cfg); err != nil {
		return err
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return err
	}
	files := map[string][]byte{menuPath(root): b.Menus, filepath.Join(dir, themeFile): b.Theme, filepath.Join(dir, theme.LayerFile): b.Layer,
		sitePriorPath(root): b.Prior}
	if name := siteOwner(installed); name != "" {
		files[featureInstalledPath(root, name)] = nil
	}
	if b.Feature != nil {
		var in feature.Installed
		if err := json.Unmarshal(b.Feature, &in); err != nil {
			return err
		}
		files[featureInstalledPath(root, in.Name)] = b.Feature
	}
	for path, body := range files {
		if body == nil {
			err = os.Remove(path)
		} else {
			err = atomicfile.Write(path, body, 0o600)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := b.formsAgain(root, s, commit); err != nil {
		return err
	}
	ids, err := site.PageIDsAt(s, commit)
	if err != nil {
		return err
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		for page, r := range b.Wrote {
			if now, ok := idx.Get(page); ok && now.ContentHash == ids[page] || r.ContentHash != ids[page] {
				continue
			}
			if err := idx.Set(page, r); err != nil {
				return err
			}
		}
		return nil
	})
}

// formsAgain puts back the forms its pages show that are gone. The others stay
// as they are: what people sent is under them.
func (b besidePages) formsAgain(root string, s *store.Store, commit string) error {
	var had form.Set
	if b.Forms == nil {
		return nil
	}
	if err := json.Unmarshal(b.Forms, &had); err != nil {
		return err
	}
	pages, err := site.PagesAt(s, commit)
	if err != nil {
		return err
	}
	shown := map[string]bool{}
	var look func(v any)
	look = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if name, ok := t["form"].(string); ok {
				shown[name] = true
			}
			for _, e := range t {
				look(e)
			}
		case []any:
			for _, e := range t {
				look(e)
			}
		}
	}
	look(pages)
	set, err := loadForms(root)
	if err != nil {
		return err
	}
	changed := false
	for _, f := range had.Forms {
		if shown[f.Name] && !slices.ContainsFunc(set.Forms, func(g form.Form) bool { return g.Name == f.Name }) {
			set.Forms, changed = append(set.Forms, f), true
		}
	}
	if !changed {
		return nil
	}
	return saveForms(root, set)
}

// asItWasHooks let one person go back to a whole web app.
func asItWasHooks(root, dir string, s *store.Store) *admin.AsItWas {
	said := func(w asItWas, now string) admin.Was {
		return admin.Was{ID: w.ID, Commit: w.Commit, At: w.At, Name: w.Name, Public: w.Public, Now: w.ID == now}
	}
	return &admin.AsItWas{
		Keep: func() (admin.Was, error) {
			w, err := keepAsItWas(root, dir, s)
			return said(w, w.ID), err
		},
		List: func() ([]admin.Was, error) {
			list, err := loadAsItWas(root)
			if err != nil {
				return nil, err
			}
			now, _, err := webAppNow(root, dir, s)
			if err != nil {
				return nil, err
			}
			out := make([]admin.Was, 0, len(list))
			for _, w := range slices.Backward(list) {
				out = append(out, said(w, now.ID))
			}
			return out, nil
		},
		Return: func(id string, by admin.Actor) (admin.Was, error) {
			w, err := goBackTo(root, dir, s, id, false, sessionCaller(by))
			return said(w, w.ID), err
		},
		Undo: func(id string, by admin.Actor) error {
			_, err := goBackTo(root, dir, s, id, true, sessionCaller(by))
			return err
		},
	}
}
