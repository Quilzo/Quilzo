// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/store"
)

// seeWait is the longest one picture may take, waiting for a browser
// included.
const seeWait = 90 * time.Second

// canSee says whether a page can be drawn here: with a browser, and a box
// to keep it in.
func canSee(root string) bool {
	if _, _, err := browserPath(root); err != nil {
		return false
	}
	if browserTestLaunch != nil {
		return true
	}
	backend, err := programBackend(root, "native", "")
	return err == nil && backend.Check().OK
}

// seePage takes a picture of a page of a site with these pages, which is
// served nowhere: the browser runs in a box with no way out, not even the
// proxy an agent's browser has, and is answered by the site in here.
func seePage(ctx context.Context, root string, s *store.Store, tplDir string, pages map[string]any, page string, phone bool, part int) (admin.Picture, error) {
	none := admin.Picture{}
	commit, err := asCommit(s, pages)
	if err != nil {
		return none, err
	}
	design, err := loadDesign(tplDir)
	if err != nil {
		return none, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, siteOpts{Commit: commit})
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, seeWait)
	defer cancel()
	release, err := takeBrowserSlot(ctx, root, "see-"+commit, browserSessions(root), func() {})
	if err != nil {
		return none, err
	}
	defer release()
	b, end, err := sealedBrowser(ctx, root)
	if err != nil {
		return none, err
	}
	defer end()
	shot, err := browser.Shoot(ctx, b, tryDoor(st.Handler()), ownAddress(st), addressOf(page), phone, part)
	if err != nil {
		return none, err
	}
	return admin.Picture{Image: shot.JPEG, Part: shot.Part, Parts: shot.Parts}, nil
}

// sealedBrowser starts a browser in a box of its own that nothing leaves,
// and the function that ends it and removes what it wrote.
func sealedBrowser(ctx context.Context, root string) (*cdp.Browser, func(), error) {
	if browserTestLaunch != nil {
		b, err := browserTestLaunch(ctx)
		if err != nil {
			return nil, nil, err
		}
		return b, func() { b.Close() }, nil
	}
	path, _, err := browserPath(root)
	if err != nil {
		return nil, nil, err
	}
	backend, err := programBackend(root, "native", "")
	if err != nil {
		return nil, nil, err
	}
	work, err := os.MkdirTemp("", "qzsee-")
	if err != nil {
		return nil, nil, err
	}
	gone := func() { _ = os.RemoveAll(work) }
	tmp := filepath.Join(work, "tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		gone()
		return nil, nil, err
	}
	stderr := &capped{max: 16 << 10}
	bx := browser.Box{Backend: backend, Run: "see", Agent: "assistant", Workdir: work, Wall: seeWait}
	b, err := cdp.Launch(ctx, cdp.Options{Path: path, Profile: filepath.Join(work, "profile"), Boxed: true,
		Env:    []string{"HOME=" + work, "TMPDIR=" + tmp, "LANG=C.UTF-8"},
		Stderr: stderr, Start: bx.Start(stderr)})
	if err != nil {
		gone()
		if said := stderr.String(); said != "" {
			err = errors.New(err.Error() + " (the browser said: " + clip(onOneLine(said), 300) + ")")
		}
		return nil, nil, err
	}
	return b, func() { b.Close(); gone() }, nil
}
