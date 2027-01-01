// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/experiment"
	finishing "github.com/quilzo/quilzo/internal/finished"
	"github.com/quilzo/quilzo/internal/personalise"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
)

// finishedSite is what goes online: the published pages as files, with what
// they show and nothing else, looked at (internal/finished). at is the address
// it will have, and left what does not come along.
type finishedSite struct {
	finishing.Set
	Headers, Redirects string
	Left               []public.Left
	// Commit is what was published when it was made. LookWaits is that the
	// look was changed after that, and is not published yet.
	Commit    string
	LookWaits bool
	// Box is what of them writes to the letterbox.
	Box boxSet
	// When is the moment they were made as at, and Turns when they have to be
	// made again though nobody changed anything. Zero is never.
	When, Turns time.Time
}

// making is which pages are made.
type making struct {
	// At is the address they will have, and Box the letterbox they write to.
	At  string
	Box *public.Letterbox
	// Commit is what was published, "" for what is now, and When the moment
	// they are made as at, zero for now.
	Commit string
	When   time.Time
}

var errNothingPublished = errors.New("nothing is published yet. Press Publish first: only what is published goes online")

func finishSite(root, templates, at string) (*finishedSite, error) {
	return finishSiteWith(root, templates, at, nil)
}

// finishSiteWith makes them with forms and a calendar that write to box, or
// without where it is nil.
func finishSiteWith(root, templates, at string, box *public.Letterbox) (*finishedSite, error) {
	return finishSiteAs(root, templates, making{At: at, Box: box})
}

func finishSiteAs(root, templates string, m making) (*finishedSite, error) {
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	commit, when := cmp.Or(m.Commit, s.GetRef(site.RefLive)), cmp.Or(m.When, time.Now())
	if commit == "" {
		return nil, errNothingPublished
	}
	design, err := loadDesign(templates)
	if err != nil {
		return nil, err
	}
	st, err := siteFor(root, design, siteOpts{BaseURL: m.At, Commit: commit, FilesOnly: true, Box: m.Box, At: when})
	if err != nil {
		return nil, err
	}
	// What the running site has besides: where moved pages went, when each one
	// was last changed, and which pages are other versions of a page.
	if st.Redirects, err = servedRedirects(root, ""); err != nil {
		return nil, err
	}
	st.LastChanged = func(head string) (map[string]time.Time, error) { return seo.LastChanged(s, head, 5000) }
	st.Experiments = func() (*experiment.Set, error) { return experiment.Load(experimentsPath(root)) }
	st.Personalise = func() (*personalise.Set, error) { return personalise.Load(personalisePath(root)) }
	left, err := st.LeftOut()
	if err != nil {
		return nil, err
	}
	files, err := st.ForFiles()
	if err != nil {
		return nil, err
	}
	for _, face := range design.Fonts.Faces() {
		files.Files["fonts/"+face.File] = face.Bytes
	}
	lib, err := openMedia(root)
	if err != nil {
		return nil, err
	}
	set, err := finishing.Make(files.Files, lib.Get, nil, files.Leads...)
	if err != nil {
		return nil, err
	}
	var has boxSet
	if m.Box != nil {
		if has, err = boxOf(root, st, files, &set); err != nil {
			return nil, err
		}
		has.Key = m.Box.Key
	}
	turns, err := st.Turns()
	if err != nil {
		return nil, err
	}
	// Only what was published goes online, and that is the look as well. The
	// folder holds it as it is now, and the store which one was published.
	was := publishedDesign(root)
	waits := was != "" && was != designDigest(design)
	if waits {
		set.Stops = append(set.Stops, finishing.Say{What: "You changed the look and have not published it yet. Press Publish first, and it goes online with your pages."})
	}
	return &finishedSite{Set: set, Headers: files.Headers, Redirects: files.Redirects, Left: left, Commit: commit, LookWaits: waits, Box: has,
		When: when, Turns: turns}, nil
}

// boxOf is what of the pages writes to the letterbox, and puts into the set
// what its owner has to know of it: what may not go online so, and what to
// look at first.
func boxOf(root string, st *public.Site, files public.Files, set *finishing.Set) (boxSet, error) {
	has := boxSet{Forms: map[string]string{}, Codes: files.Codes}
	forms, err := loadForms(root)
	if err != nil {
		return has, err
	}
	first := ""
	for _, b := range append(slices.Clone(files.Forms), files.Services...) {
		if first == "" || b.At == "/" {
			first = b.At
		}
	}
	for _, b := range files.Forms {
		f, ok := forms.Get(b.Name)
		if !ok {
			continue
		}
		has.Forms[b.Name] = b.Ver
		set.Stops = append(set.Stops, finishing.Asked(b.At, f, public.WorksOnline("file"))...)
	}
	if len(files.Services) > 0 {
		setup, err := st.Bookings.Setup()
		if err != nil {
			return has, err
		}
		for _, b := range files.Services {
			svc, ok := setup.Service(b.Name)
			if !ok {
				continue
			}
			has.Services = append(has.Services, svc)
			if svc.Deposit > 0 && !public.WorksOnline("deposit") {
				set.Stops = append(set.Stops, finishing.Deposit(b.At, svc))
			}
		}
	}
	if files.Unreachable {
		set.Looks = append(set.Looks, finishing.Unreachable(first))
	}
	if len(files.Untold) > 0 {
		set.Looks = append(set.Looks, finishing.Untold(files.Untold))
	}
	dated, err := st.Dated()
	if err != nil {
		return has, err
	}
	for _, at := range dated {
		set.Looks = append(set.Looks, finishing.Dated(at))
	}
	for _, p := range set.Pages {
		// A chatbot's page sends nothing, and counting it would say so wrongly.
		if !strings.HasPrefix(p.At, "/ask/") {
			has.Pages = append(has.Pages, p.At)
		}
	}
	return has, nil
}
