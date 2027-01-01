// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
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
}

var errNothingPublished = errors.New("nothing is published yet. Press Publish first: only what is published goes online")

func finishSite(root, templates, at string) (*finishedSite, error) {
	return finishSiteWith(root, templates, at, nil)
}

// finishSiteWith makes them with forms and a calendar that write to box, or
// without where it is nil.
func finishSiteWith(root, templates, at string, box *public.Letterbox) (*finishedSite, error) {
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	commit := s.GetRef(site.RefLive)
	if commit == "" {
		return nil, errNothingPublished
	}
	design, err := loadDesign(templates)
	if err != nil {
		return nil, err
	}
	st, err := siteFor(root, design, siteOpts{BaseURL: at, Commit: commit, FilesOnly: true})
	if err != nil {
		return nil, err
	}
	st.Letterbox = box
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
	set, err := finishing.Make(files.Files, lib.Get, nil)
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
	return &finishedSite{Set: set, Headers: files.Headers, Redirects: files.Redirects, Left: left, Commit: commit, LookWaits: waits}, nil
}
