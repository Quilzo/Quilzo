// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"

	finishing "github.com/quilzo/quilzo/internal/finished"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// finishedSite is what goes online: the published pages as files, with what
// they show and nothing else, looked at (internal/finished). at is the address
// it will have, and left what does not come along.
type finishedSite struct {
	finishing.Set
	Headers, Redirects string
	Left               []public.Left
	// Commit is what was published when it was made.
	Commit string
}

var errNothingPublished = errors.New("nothing is published yet. Press Publish first: only what is published goes online")

func finishSite(root, templates, at string) (*finishedSite, error) {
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
	return &finishedSite{Set: set, Headers: files.Headers, Redirects: files.Redirects, Left: left, Commit: commit}, nil
}
