// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/fetch"
)

// Putting this store online, from the screen of that name: the program of this
// release goes to the owner's own Cloudflare account, and the store moves into
// it (internal/cloudput). From then on it is there, and what is here is a copy
// that starts nothing by itself: two of them would send every letter twice.

// cloudDigest is the SHA-256 of this release's quilzo-cloudflare.tar.gz, given
// when the release is built (Makefile).
var cloudDigest string

// cloudEnv names a folder made by `go run ./cloud/build`, for a Quilzo built
// by hand.
const cloudEnv = "QUILZO_CLOUD"

// onlineKept is where this store's Quilzo is, kept beside it.
type onlineKept struct {
	cloudput.Place
	Version string `json:"version"`
	By      string `json:"by"`
	// There is when the store was there whole; zero while no try has got to
	// its end.
	There time.Time `json:"there,omitzero"`
}

const onlineFile = "online.json"

func onlinePath(root string) string { return filepath.Join(root, onlineFile) }

func loadOnline(root string) (*onlineKept, error) {
	k := &onlineKept{}
	err := loadJSON(onlinePath(root), k)
	return k, err
}

// movedAway reports a store that has moved, so nothing is to start by itself
// here. One that cannot be read is taken for moved: better nothing here than
// everything twice.
func movedAway(root string) bool {
	k, err := loadOnline(root)
	return err != nil || !k.There.IsZero()
}

// cannotMove is why a store cannot be put online as it is, or "".
func cannotMove(root string) string {
	if _, err := os.Stat(keyringPath(root)); err == nil {
		return "What you have here is encrypted with a key of your own, which would have to be there as well. " +
			"That is not possible yet: `quilzo vault` says how to take the encryption off first."
	}
	if cloudDigest == "" && os.Getenv(cloudEnv) == "" {
		return "This Quilzo did not come from a release, so it does not know which program to put there. " +
			"Make it with `go run ./cloud/build`, and start Quilzo with " + cloudEnv + " naming the folder."
	}
	return ""
}

// stays are the files that do not move: what only this computer has a use
// for, or only its address.
func stays(rel string) bool {
	switch rel {
	case onlineFile, "passkeys.json", "tokens.json", "enrolments.json", "lockout.json", "auditlog.dir":
		return true
	}
	return rel == "browser" || strings.HasPrefix(rel, "browser/")
}

// movingFiles is the store as it goes there, and how much that is. A passkey
// and a session belong to an address, so nobody's come along; neither do the
// addresses set for here.
func movingFiles(root, templates string) ([]cloudput.Kept, int64, error) {
	srcs, err := backupSources(root, templates)
	if err != nil {
		return nil, 0, err
	}
	c, err := loadConfig(root)
	if err != nil {
		return nil, 0, err
	}
	for _, key := range []string{"admin.base_url", "site.base_url", "backup.dir"} {
		if err := c.Unset(key); err != nil {
			return nil, 0, err
		}
	}
	conf, err := c.Bytes()
	if err != nil {
		return nil, 0, err
	}
	var out []cloudput.Kept
	size := int64(len(conf))
	given := func(path string, b []byte) {
		out = append(out, cloudput.Kept{Path: path, Open: func() (io.ReadCloser, int64, error) {
			return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
		}})
	}
	file := func(path, from string) error {
		fi, err := os.Stat(from)
		if err != nil {
			return err
		}
		size += fi.Size()
		out = append(out, cloudput.Kept{Path: path, Open: func() (io.ReadCloser, int64, error) {
			f, err := atomicfile.Open(from)
			if err != nil {
				return nil, 0, err
			}
			fi, err := f.Stat()
			if err != nil {
				f.Close()
				return nil, 0, err
			}
			return f, fi.Size(), nil
		}})
		return nil
	}
	given(cloudput.Store+"config.json", conf)
	// The key of the sealed credentials, which no backup holds: this goes to
	// the owner's own account and nowhere else.
	if err := file(cloudput.Store+credentialKeyFile, credentialKeyPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, err
	}
	for _, s := range srcs {
		to, from, base := "", "", ""
		if rel, ok := strings.CutPrefix(s.Path, "store/"); ok {
			if rel == "config.json" || stays(rel) {
				continue
			}
			to, from, base = cloudput.Store, rel, root
		} else if rel, ok := strings.CutPrefix(s.Path, "templates/"); ok {
			to, from, base = cloudput.Templates, rel, templates
		}
		err := file(to+from, filepath.Join(base, filepath.FromSlash(from)))
		if errors.Is(err, os.ErrNotExist) {
			continue // Gone since they were listed.
		}
		if err != nil {
			return nil, 0, err
		}
	}
	return out, size, nil
}

// cloudProgram is this release's program for Cloudflare, and how to put away
// what was needed to read it.
func cloudProgram(ctx context.Context) (cloudput.Program, func(), error) {
	if dir := os.Getenv(cloudEnv); dir != "" {
		p, err := cloudput.Read(dir)
		return p, func() {}, err
	}
	c := fetch.For("cloud")
	c.Limits = fetch.Limits{MaxBytes: 64 << 20, Timeout: 15 * time.Minute}
	r, err := c.Get(ctx, "https://github.com/quilzo/quilzo/releases/download/"+version+"/quilzo-cloudflare.tar.gz")
	if err != nil {
		return cloudput.Program{}, nil, fmt.Errorf("the program for Cloudflare could not be fetched: %w", err)
	}
	dir, err := os.MkdirTemp("", "quilzo-cloud-")
	if err != nil {
		return cloudput.Program{}, nil, err
	}
	done := func() { _ = os.RemoveAll(dir) }
	if err := cloudput.Unpack(r.Body, cloudDigest, dir); err != nil {
		done()
		return cloudput.Program{}, nil, err
	}
	p, err := cloudput.Read(dir)
	if err != nil {
		done()
	}
	return p, done, err
}

// online is the one putting online that may go on in this process.
type online struct {
	root, templates string
	at              func(token string) (*cloudput.Cloudflare, error)

	mu  sync.Mutex
	run *admin.OnlineRun
}

// cloudAt is Cloudflare for a token; a test has one of its own.
var cloudAt = cloudput.With

func onlineHooks(root, templates string) *admin.Online {
	o := &online{root: root, templates: templates, at: cloudAt}
	return o.hooks()
}

func (o *online) hooks() *admin.Online {
	return &admin.Online{Now: o.now, Accounts: o.accounts, Put: o.put, Renew: o.renew, Stay: o.stay, Seen: o.seen, Moved: o.moved}
}

func (o *online) now() (admin.OnlineNow, error) {
	k, err := loadOnline(o.root)
	if err != nil {
		return admin.OnlineNow{}, err
	}
	n := admin.OnlineNow{Site: k.Site, Admin: k.Admin, Version: k.Version, By: k.By, There: k.There,
		Begun: k.Name != "", Name: k.Name, This: version, Blocked: cannotMove(o.root), TokenLink: cloudput.TokenLink}
	if n.Name == "" {
		n.Name = cloudput.NameFrom(siteName(o.root))
	}
	if n.Name == "" {
		n.Name = "quilzo"
	}
	if k.There.IsZero() && n.Blocked == "" {
		// The daily allowance of the free plan is in rows written, and a
		// file is several.
		const most = 15000
		if files, _, err := movingFiles(o.root, o.templates); err == nil && len(files) > most {
			n.Many = len(files)
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil {
		run := *o.run
		n.Run = &run
	}
	return n, nil
}

// moved is where the store is worked on now, "" while that is here.
func (o *online) moved() string {
	if k, err := loadOnline(o.root); err == nil && !k.There.IsZero() {
		return k.Admin
	}
	return ""
}

// seen lets go of a run that has ended, once it was read.
func (o *online) seen() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil && o.run.Over {
		o.run = nil
	}
}

func (o *online) accounts(ctx context.Context, token string) ([]admin.OnlineAccount, error) {
	c, err := o.at(token)
	if err != nil {
		return nil, err
	}
	got, err := c.Accounts(ctx)
	var out []admin.OnlineAccount
	for _, a := range got {
		out = append(out, admin.OnlineAccount{ID: a.ID, Name: a.Name})
	}
	return out, err
}

var onlineSteps = map[cloudput.Step]string{
	cloudput.Asking:   "Asking Cloudflare",
	cloudput.Sending:  "Sending Quilzo",
	cloudput.Starting: "Waiting for it to start",
	cloudput.Moving:   "Moving what you have",
	cloudput.Opening:  "Opening it",
}

// begin runs work for one person and keeps how far it is. One goes on at a
// time.
func (o *online) begin(by admin.Actor, action string, work func(ctx context.Context, say func(cloudput.Step, int64, int64)) (link string, err error)) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil && !o.run.Over {
		return errors.New("it is being put online already, by " + o.run.By)
	}
	run := &admin.OnlineRun{By: by.Name, Doing: "Fetching the program", Step: 1, Steps: int(cloudput.Done) + 1}
	o.run = run
	say := func(s cloudput.Step, done, of int64) {
		o.mu.Lock()
		defer o.mu.Unlock()
		run.Doing, run.Step, run.Percent = onlineSteps[s], int(s)+2, -1
		if of > 0 {
			run.Percent = int(min(done, of) * 100 / of)
		}
	}
	run.Percent = -1
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		link, err := work(ctx, say)
		out, detail := audit.Success, map[string]string{}
		if k, kerr := loadOnline(o.root); kerr == nil {
			detail["site"], detail["admin"] = k.Site, k.Admin
		}
		if err != nil {
			out, detail["reason"] = audit.Failure, clip(err.Error(), 300)
		}
		record(o.root, sessionCaller(by).auditRecord(action, "/", out, detail))
		o.mu.Lock()
		defer o.mu.Unlock()
		run.Over, run.Link = true, link
		if err != nil {
			run.Problem = err.Error()
		}
	}()
	return nil
}

func (o *online) put(ask admin.OnlineAsk, by admin.Actor) error {
	c, err := o.at(ask.Token)
	if err != nil {
		return err
	}
	if why := cannotMove(o.root); why != "" {
		return errors.New(why)
	}
	host, err := cloudput.Host(ask.Domain)
	if err != nil {
		return err
	}
	if !cloudput.IsName(ask.Name) || !cloudput.IsName(cloudput.Office(ask.Name)) {
		return errors.New("the address is small letters, digits and dashes, like my-shop")
	}
	kept, err := loadOnline(o.root)
	if err != nil {
		return err
	}
	if !kept.There.IsZero() {
		return errors.New("it is online already, at " + kept.Site)
	}
	return o.begin(by, "online.moved", func(ctx context.Context, say func(cloudput.Step, int64, int64)) (string, error) {
		program, done, err := cloudProgram(ctx)
		if err != nil {
			return "", err
		}
		defer done()
		w := cloudput.Way{Program: program, Account: ask.Account, Name: ask.Name, Domain: host, Owner: by.Name, Say: say,
			Mine: kept.Account == ask.Account && kept.Name == ask.Name}
		w.Began = func(at cloudput.Place) ([]cloudput.Kept, error) {
			if err := saveOnline(o.root, onlineKept{Place: at, Version: version, By: by.Name}); err != nil {
				return nil, err
			}
			// On the record before anything is made, and in the copy that goes.
			if err := recordE(o.root, sessionCaller(by).auditRecord("online.put", "/", audit.Success,
				map[string]string{"site": at.Site, "admin": at.Admin})); err != nil {
				return nil, err
			}
			kept, _, err := movingFiles(o.root, o.templates)
			return kept, err
		}
		at, link, err := c.PutOnline(ctx, w)
		if err != nil {
			return "", err
		}
		return link, saveOnline(o.root, onlineKept{Place: at, Version: version, By: by.Name, There: time.Now().UTC()})
	})
}

func (o *online) renew(ask admin.OnlineAsk, by admin.Actor) error {
	c, err := o.at(ask.Token)
	if err != nil {
		return err
	}
	host, err := cloudput.Host(ask.Domain)
	if err != nil {
		return err
	}
	kept, err := loadOnline(o.root)
	if err != nil {
		return err
	}
	if kept.There.IsZero() {
		return errors.New("it is not online yet")
	}
	if cloudDigest == "" && os.Getenv(cloudEnv) == "" {
		return errors.New(cannotMove(o.root))
	}
	return o.begin(by, "online.renewed", func(ctx context.Context, say func(cloudput.Step, int64, int64)) (string, error) {
		program, done, err := cloudProgram(ctx)
		if err != nil {
			return "", err
		}
		defer done()
		k := *kept
		if host != "" {
			k.Site = "https://" + host
		}
		link, err := c.Renew(ctx, cloudput.Way{Program: program, Domain: host, Owner: k.By, Link: ask.Link, Say: say}, k.Place)
		if err != nil {
			return "", err
		}
		k.Version = version
		return link, saveOnline(o.root, k)
	})
}

// stay makes this copy the one that works again: what is online is not
// touched, and is forgotten here.
func (o *online) stay(by admin.Actor) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil && !o.run.Over {
		return errors.New("it is being put online just now")
	}
	kept, err := loadOnline(o.root)
	if err != nil {
		return err
	}
	if err := recordE(o.root, sessionCaller(by).auditRecord("online.forgotten", "/", audit.Success,
		map[string]string{"site": kept.Site, "admin": kept.Admin})); err != nil {
		return err
	}
	o.run = nil
	return saveOnline(o.root, onlineKept{})
}

func saveOnline(root string, k onlineKept) error {
	b, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(onlinePath(root), b, 0o600)
}
