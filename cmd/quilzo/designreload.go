// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/theme"
)

// The design and the settings, read again without a restart.
//
// Both servers read templates/ and the configuration once, when they
// started, and kept what they read. So a typeface added to templates/fonts/
// was refused by the admin's Design screen — "this site does not serve a font
// by that name" — until `quilzo serve` restarted, and `site.events` set by
// `quilzo events setup` did nothing on the public site until `quilzo site`
// restarted. The advice was to restart both after any change, which is advice
// nobody remembers until the second time.
//
// # When each server reads them again
//
// The admin reads the design again when templates/ or templates/fonts/
// changes, looked at no more than once a second as requests arrive, and on
// SIGHUP. Its settings were already read when they are used.
//
// The public site reads its settings again when the configuration, the
// listings or the languages change, and reads both the design and the
// settings when a publish moves the pages it serves or passes a new design
// (publishedDesign), looked at once a second whether or not anybody is
// visiting (siteReloader.Watch), and on SIGHUP.
//
// The site does not take a design change the moment the file changes, and
// that is deliberate. The publish gate is what holds the design to the
// standard: it computes every contrast pair the theme makes, and renders
// every page through the layouts to check them. `quilzo theme set --force`
// saves a palette that fails and says the gate will refuse it. A site that
// served whatever templates/ held a second after it was written would put
// that palette in front of readers without the gate ever running. So the
// design reaches readers with the publish the gate passed, or when somebody
// running the site says so with SIGHUP — the same say-so a restart was.
//
// # What a reload keeps
//
// What a visitor is in the middle of. A rebuilt site keeps the previous
// one's rate limits and their counts, the signals it is counting, its
// sign-in ceremonies, its chatbots' rating keys, the newsletter's hourly
// count and the fediverse delivery queue (carrySiteState). Rebuilding those
// would hand every visitor a fresh allowance whenever somebody published,
// which is a limit that resets on a schedule an attacker can watch. The
// settings behind them therefore take effect at the next restart, and the
// documentation says which.
//
// # A reload that fails
//
// Changes nothing. A setting the site refuses at start, a configuration file
// caught empty while it is being written (configSays): the site goes on
// serving what it served, says why on its error output and in the audit log,
// and does not try again until something changes again. A design that does
// not read — a theme file that is not JSON, a template directory with no
// page layout — is kept as it was while the rest is taken, and recorded as a
// failure with the reason. A server that went down because somebody saved a
// file half-edited would make every save a risk. A publish whose build was
// refused for any of those but its own design brings that design with the
// next build that succeeds.
//
// A layout is not parsed here: it is parsed when a page is rendered through
// it, and the publish gate that comes before the design renders every page.
// `quilzo template layouts` names one that does not parse.

// lookEvery is the most often a server looks at the files on disk. A stat
// of a handful of files is microseconds; doing it once a second rather than
// on every request is so a busy site is not a busy disk.
const lookEvery = time.Second

// waitForPublish is the longest a request waits for the site to be built for
// a publish somebody else noticed first. It takes milliseconds; a site so
// large that it takes longer goes on answering as it is.
const waitForPublish = 3 * time.Second

// The reasons a site is built again, as the audit log records them.
const (
	reloadPublish  = "publish"
	reloadSettings = "settings"
	reloadSignal   = "signal"
)

// dirState is how the files in some directories stand, without reading
// them: each regular file's name, size and modification time. A missing
// directory is a state of its own, so making one is a change.
func dirState(dirs ...string) string {
	var b strings.Builder
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			fmt.Fprintf(&b, "%s -\n", dir)
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			fmt.Fprintf(&b, "%s/%s %d %d\n", dir, e.Name(), fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return b.String()
}

// # A publish that changes only the design
//
// A publish moved the live ref, and the site took the design when it saw the
// ref move. A change to the design alone moves no ref: `theme set` and the
// Design screen say the site serves the change from its next publish, and
// that publish answered "already live" and left readers on the old design
// until somebody edited a page, restarted the site or sent it SIGHUP, none
// of which any design command mentions. So each publish records the digest
// of the design it passed beside the store (publishedDesignPath), before the
// ref moves, and says when that is all it changed; the site serving live
// takes the design when the record moves, as it does when the ref moves.
//
// And takes only that design. A site that read templates/ whenever it saw a
// publish took whatever was there by then: one reload for the ref and one
// for the record were a second chance for a palette forced past the gate
// after the publish to ride in with it. So a publish's reload takes the
// design on disk only when its digest is the one recorded, and otherwise
// keeps the design it has, which is the one the last publish passed. A site
// started with a template directory other than the one publishing checks
// therefore takes a new design when started again or sent SIGHUP.

// publishedDesignPath is the digest of the design the last publish passed.
func publishedDesignPath(root string) string { return filepath.Join(root, "design-published") }

// publishedDesign is the digest the last publish recorded, "" before any.
func publishedDesign(root string) string {
	b, err := atomicfile.Read(publishedDesignPath(root))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// markDesignPublished records the design in dir as the one a publish has
// passed, and says whether it differs from the one the last publish
// recorded. undo puts the record back as it was, for a publish whose pages
// then fail to go live. A design that does not read is not recorded: it is
// not one the site could take either.
//
// checked, when a gate judged the design, is the digest of the design it
// judged ("" when none did). The record was of templates/ read again once
// every gate had run, so a palette forced past the gate in between was
// recorded as the one it passed and went to readers with the publish, the
// window the record exists to close. A design in dir that is no longer the
// one checked is refused (errDesignMoved), and nothing is recorded.
func markDesignPublished(root, dir, checked string) (changed bool, undo func(), err error) {
	undo = func() {}
	d, lerr := loadDesign(dir)
	if checked != "" && (lerr != nil || designDigest(d) != checked) {
		return false, undo, errDesignMoved{dir}
	}
	if lerr != nil {
		return false, undo, nil
	}
	prev, sum := publishedDesign(root), designDigest(d)
	if sum == prev {
		return false, undo, nil
	}
	path := publishedDesignPath(root)
	if err := atomicfile.Write(path, []byte(sum+"\n"), 0o600); err != nil {
		return false, undo, fmt.Errorf("the design was checked and could not be recorded as published, "+
			"so the site has not been told to take it: %w", err)
	}
	return true, func() {
		if prev == "" {
			_ = os.Remove(path)
			return
		}
		_ = atomicfile.Write(path, []byte(prev+"\n"), 0o600)
	}, nil
}

// designNow is the digest of the design in dir as it stands, "" when it does
// not read: what the browser's publish takes before its checks run, to hand
// to markDesignPublished once they have passed.
func designNow(dir string) string {
	d, err := loadDesign(dir)
	if err != nil {
		return ""
	}
	return designDigest(d)
}

// designPublishHooks are how a publish from the browser records the design
// its checks judged, as the command line's does.
func designPublishHooks(root, dir string, d *admin.Design) {
	d.Digest = func() string { return designNow(dir) }
	d.Waits = func() bool {
		was, now := publishedDesign(root), designNow(dir)
		return was != "" && now != "" && was != now
	}
	d.Published = func(checked string) (bool, func(), error) {
		return markDesignPublished(root, dir, checked)
	}
}

// errDesignMoved is a design that changed after a publish's gate judged it.
type errDesignMoved struct{ dir string }

func (e errDesignMoved) Error() string {
	return fmt.Sprintf("the design in %s changed after the accessibility check judged it, so "+
		"what would go live is not what was checked; nothing was published. Publish again "+
		"to check the design as it is now", e.dir)
}

// filesState is dirState for named files.
//
// Size as well as time, for the reason tokenReloader gives: a same-second
// rewrite of a nearly same-size file is the case modification time alone
// misses.
func filesState(paths ...string) string {
	var b strings.Builder
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(&b, "%s -\n", p)
			continue
		}
		fmt.Fprintf(&b, "%s %d %d\n", p, fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

// designDigest is a design as readers receive it, as one hash: every layout,
// the stylesheet and every face. Two readings that hash the same are the same
// design, so a reload that changed nothing is not reported as a change.
func designDigest(d *Design) string {
	if d == nil {
		return ""
	}
	h := sha256.New()
	for _, name := range d.Layouts.Names() {
		src, _ := d.Layouts.Source(name)
		fmt.Fprintf(h, "layout %s %d\n%s", name, len(src), src)
	}
	fmt.Fprintf(h, "stylesheet %d\n%s", len(d.Stylesheet), d.Stylesheet)
	for _, f := range d.Fonts.Faces() {
		fmt.Fprintf(h, "face %s %d\n", f.File, len(f.Bytes))
		h.Write(f.Bytes)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// siteSettingsFiles are the files the public site's settings are read from
// when it is built: the configuration, the declared listings (which name the
// events, the blog and the catalogue), the languages and what its apps keep
// for the people who use them. Everything else it
// serves from the store is read per request already.
func siteSettingsFiles(root string) []string {
	return []string{configPath(root), listingPath(root), localesPath(root), filepath.Join(root, collection.MembersFile)}
}

// settingsDigest is those files' contents, as one hash.
func settingsDigest(root string) string {
	h := sha256.New()
	for _, p := range siteSettingsFiles(root) {
		b, err := atomicfile.Read(p)
		fmt.Fprintf(h, "%s %d %v\n", filepath.Base(p), len(b), err == nil)
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// designWatch is the admin's design, read again when its directory changes.
type designWatch struct {
	dir   string
	every time.Duration
	now   func() time.Time
	// apply is told each design read, so the server renders with it.
	apply func(*Design)
	// say is where a reload that failed, and the notes of one that did not,
	// are written: the admin's error output.
	say func(format string, a ...any)

	cur atomic.Pointer[Design]

	mu     sync.Mutex
	seen   string
	looked time.Time
}

func newDesignWatch(dir string, d *Design, apply func(*Design)) *designWatch {
	dw := &designWatch{dir: dir, every: lookEvery, now: time.Now, apply: apply,
		say: func(format string, a ...any) { fmt.Fprintf(os.Stderr, format, a...) }}
	if d == nil {
		d = &Design{}
	}
	dw.cur.Store(d)
	dw.seen = dw.state()
	return dw
}

func (dw *designWatch) state() string { return designState(dw.dir) }

// designState is how a template directory and its fonts stand, as dirState
// says it.
func designState(dir string) string {
	return dirState(dir, filepath.Join(dir, "fonts"))
}

// Current is the design as last read.
func (dw *designWatch) Current() *Design { return dw.cur.Load() }

// Check reads the design again if its directory has changed since it was
// last looked at, at most once every dw.every. A request that arrives while
// another is reading it carries on with the design there is.
func (dw *designWatch) Check() {
	if !dw.mu.TryLock() {
		return
	}
	defer dw.mu.Unlock()
	now := dw.now()
	if now.Sub(dw.looked) < dw.every {
		return
	}
	dw.looked = now
	if st := dw.state(); st != dw.seen {
		dw.seen = st
		_ = dw.load()
	}
}

// Reload reads the design again whatever the directory says: SIGHUP.
func (dw *designWatch) Reload() error {
	dw.mu.Lock()
	defer dw.mu.Unlock()
	dw.seen = dw.state()
	return dw.load()
}

func (dw *designWatch) load() error {
	d, err := loadDesign(dw.dir)
	if err != nil {
		dw.say("  %sthe design in %s was not read again: %v. The one read before "+
			"is still in use%s\n", yellow, dw.dir, err, reset)
		return err
	}
	for _, note := range d.Notes {
		dw.say("  %s%s%s\n", dim, note, reset)
	}
	dw.cur.Store(d)
	if dw.apply != nil {
		dw.apply(d)
	}
	return nil
}

// Changed looks again whenever it last did: something has just been asked for
// that may have changed the design.
func (dw *designWatch) Changed() {
	dw.mu.Lock()
	dw.looked = time.Time{}
	dw.mu.Unlock()
	dw.Check()
}

// Wrap checks the design before each request is served, and after one that
// changes something, so that a site put in from the assistant is seen in its
// own look at once and not in the one before.
func (dw *designWatch) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dw.Check()
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			dw.Changed()
		}
	})
}

// adminDesignHooks is how the Design screen reads and changes the design in
// dir, answering from the design as dw last read it.
func adminDesignHooks(dir string, dw *designWatch) *admin.Design {
	return &admin.Design{
		Dir:    dir,
		Tokens: func() (map[string]string, error) { return loadThemeFile(dir) },
		// Read again straight after, as SaveLayer is and for its reason: the
		// preview is drawn again as soon as this answers.
		Save: func(values map[string]string) error {
			if err := writeThemeFile(dir, values); err != nil {
				return err
			}
			_ = dw.Reload()
			return nil
		},
		In: func(tokens map[string]string) (string, *theme.Theme, error) {
			d, err := loadDesignIn(dir, tokens)
			if err != nil {
				return "", nil, err
			}
			return d.Stylesheet, d.Theme, nil
		},
		Layouts: func() []string { return dw.Current().Layouts.Names() },
		Fonts:   func() []string { return dw.Current().Fonts.Names() },
		FontNotes: func() []string {
			if f := dw.Current().Fonts; f != nil {
				return f.Warnings
			}
			return nil
		},
		FontFile: func(name string) ([]byte, bool) {
			d := dw.Current()
			if d.Fonts == nil {
				return nil, false
			}
			return d.Fonts.File(name)
		},
		OwnStylesheet: func() bool {
			return fileExists(filepath.Join(dir, "site.css"))
		},
		InstallLayout: func(name string) ([]string, error) {
			wrote, err := installStarter(dir, name)
			if err == nil {
				_ = dw.Reload()
			}
			return wrote, err
		},
		// The style layer as the file holds it, which is what the screen
		// edits and gives back, as Tokens reads theme.json.
		Layer: func() (string, error) { return readLayer(dir) },
		// Written atomically, as `quilzo theme layer set` and a site package
		// write it, so a server reading the design while this writes reads
		// the old layer or the new one. Read again straight after, so the
		// preview and the admin's /site.css have it at once rather than with
		// the next look at templates/; readers get it with the next publish
		// (siteReloader), as every other change to the design.
		SaveLayer: func(css string) error {
			path := filepath.Join(dir, theme.LayerFile)
			if css == "" {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return err
				}
			} else if err := siteDesignAt(dir); err != nil {
				// With no site, what `theme set` says, not "no such file".
				return err
			} else if err := atomicfile.Write(path, []byte(css), 0o600); err != nil {
				return err
			}
			_ = dw.Reload()
			return nil
		},
		// The same operation as `quilzo theme font add` (themefont.go). Read
		// again straight after, so the screen it returns to lists the face.
		AddFont: func(filename string, body []byte, name string, replace bool) (admin.FontAdded, error) {
			added, err := addFont(dir, filename, body, name, replace, fontFromScreen)
			if err != nil {
				return admin.FontAdded{}, err
			}
			_ = dw.Reload()
			return added.FontAdded, nil
		},
	}
}

// siteGen is one build of what the public site serves.
type siteGen struct {
	st      *public.Site
	handler http.Handler
	design  *Design
	// designSum and settingsSum are what it was built from, so the next
	// build can say whether anything a reader gets changed.
	designSum, settingsSum string
	// configSaid is that it was built from a configuration file that said
	// something (configSays).
	configSaid bool
}

// siteReloader serves the public site and builds it again when its
// settings change, when a publish moves what it serves, and on SIGHUP.
type siteReloader struct {
	root string
	// dir is the template directory the site was started with.
	dir   string
	store *store.Store
	// ref is the ref this server serves: live, or an environment's.
	ref string
	// build makes a site from a design, keeping what the previous one holds
	// that must outlive it (carrySiteState).
	build func(d *Design, prev *public.Site) (*public.Site, error)
	every time.Duration
	now   func() time.Time
	say   func(format string, a ...any)

	gen atomic.Pointer[siteGen]
	// taken is the publish that gen was made for, or that a build was last
	// tried for.
	taken atomic.Pointer[publishSeen]

	mu     sync.Mutex
	live   string
	files  string
	looked time.Time
	// published is the digest of the design the last publish passed, as
	// the site last read it: a publish that changed only the design moves
	// it and not the ref (publishedDesign).
	published string
	// designDue is a publish whose design has not reached readers yet,
	// because the build it came with was refused for a reason that was not
	// the design: the next build that succeeds takes it, if templates/ is
	// still as it stood then (dueState). One saved since is not the design
	// that publish was checked with.
	designDue bool
	dueState  string
}

// publishSeen is a publish as the site sees it: where the ref it serves
// points, and the design that was passed with it.
type publishSeen struct{ live, design string }

func newSiteReloader(root, dir string, s *store.Store, ref string, d *Design, st *public.Site,
	build func(*Design, *public.Site) (*public.Site, error)) *siteReloader {

	rl := &siteReloader{root: root, dir: dir, store: s, ref: ref, build: build,
		every: lookEvery, now: time.Now,
		say: func(format string, a ...any) { fmt.Fprintf(os.Stderr, format, a...) }}
	rl.gen.Store(&siteGen{st: st, handler: st.Handler(), design: d,
		designSum: designDigest(d), settingsSum: settingsDigest(root), configSaid: configSays(root)})
	rl.live = s.GetRef(ref)
	rl.published = rl.publishedDesign()
	rl.taken.Store(&publishSeen{rl.live, rl.published})
	rl.files = filesState(siteSettingsFiles(root)...)
	return rl
}

// publishedDesign is the design a publish to live last passed, for the site
// serving live. An environment's site takes its design when its own ref
// moves, as it did.
func (rl *siteReloader) publishedDesign() string {
	if rl.ref != site.RefLive {
		return ""
	}
	return publishedDesign(rl.root)
}

// Site is the site being served now.
func (rl *siteReloader) Site() *public.Site { return rl.gen.Load().st }

// ServeHTTP serves a request from the site as it is now, after looking
// whether it should be built again.
func (rl *siteReloader) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rl.Check()
	rl.gen.Load().handler.ServeHTTP(w, r)
}

// Check builds the site again when a publish has moved what it serves, or,
// at most once every rl.every, when its settings files have changed.
//
// The request that notices does the building and is served by the result.
// Requests arriving meanwhile are served by the site there is when only its
// settings changed, and wait for the new one when a publish did: the pages are
// read from the ref as it is now, so the site there is showed the new words
// under the old name, and a web app somebody had just gone back to was called
// what the other one was. They wait no longer than waitForPublish.
func (rl *siteReloader) Check() {
	// The ref is a small file the site reads several times a request already;
	// a publish is noticed by the first request after it.
	for end := time.Now().Add(waitForPublish); !rl.mu.TryLock(); time.Sleep(2 * time.Millisecond) {
		if *rl.taken.Load() == rl.seen() || time.Now().After(end) {
			return
		}
	}
	defer rl.mu.Unlock()
	now := rl.now()
	if seen := rl.seen(); seen != (publishSeen{rl.live, rl.published}) {
		rl.live, rl.published, rl.looked = seen.live, seen.design, now
		rl.files = filesState(siteSettingsFiles(rl.root)...)
		_ = rl.reload(reloadPublish)
		rl.taken.Store(&seen)
		return
	}
	if now.Sub(rl.looked) < rl.every {
		return
	}
	rl.looked = now
	if st := filesState(siteSettingsFiles(rl.root)...); st != rl.files {
		rl.files = st
		_ = rl.reload(reloadSettings)
	}
}

// seen is the publish there is now.
func (rl *siteReloader) seen() publishSeen {
	return publishSeen{rl.store.GetRef(rl.ref), rl.publishedDesign()}
}

// Watch looks, every rl.every until ctx is done, for what Check looks for as
// requests arrive: a publish, and settings that changed.
//
// Requests alone were not enough. The design is read from disk when a publish
// is noticed, and a site nobody visited noticed it with its next visitor,
// perhaps an hour after the publish gate had checked the design; by then
// templates/ held whatever had been saved since, and a palette forced past
// the gate after the publish went to readers with it. Looking every second, a
// publish is taken within a second of the check it passed, busy site or not.
func (rl *siteReloader) Watch(ctx context.Context) {
	every := rl.every
	if every <= 0 {
		every = lookEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rl.Check()
		}
	}
}

// Reload builds the site again from the design and settings on disk, whatever
// has or has not changed: SIGHUP, which is how a service manager says reload.
func (rl *siteReloader) Reload() error {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.live = rl.store.GetRef(rl.ref)
	rl.published = rl.publishedDesign()
	rl.files = filesState(siteSettingsFiles(rl.root)...)
	rl.looked = rl.now()
	defer rl.taken.Store(&publishSeen{rl.live, rl.published})
	return rl.reload(reloadSignal)
}

// reload builds one generation. Called with rl.mu held.
func (rl *siteReloader) reload(trigger string) error {
	cur := rl.gen.Load()
	design := cur.design
	var designErr error
	// The design only with a publish, which the gate has passed, or when
	// told: see the comment at the top of this file.
	withDesign := trigger != reloadSettings
	if trigger == reloadSettings && rl.designDue {
		if designState(rl.dir) == rl.dueState {
			withDesign = true
		} else {
			// Changed since the publish it came with: that design waits for
			// the next publish, or SIGHUP, as any other change does.
			rl.designDue = false
			rl.say("  %sthe design in %s changed after the publish it came with was "+
				"checked; it reaches readers with the next publish%s\n", yellow, rl.dir, reset)
		}
	}
	refused := func(err error) error {
		rl.say("  %sthe site was not rebuilt (%s): %v. It is serving what it served "+
			"before%s\n", yellow, trigger, err, reset)
		rl.record(trigger, audit.Failure, map[string]string{"why": err.Error()})
		// The publish's design waits for the next build that succeeds,
		// rather than for the next publish, as it stands now.
		if withDesign && trigger != reloadSettings {
			rl.dueState = designState(rl.dir)
		}
		rl.designDue = rl.designDue || withDesign
		return err
	}
	says := configSays(rl.root)
	if cur.configSaid && !says && fileExists(configPath(rl.root)) {
		return refused(fmt.Errorf("%s is empty, which is how a file looks while it is being "+
			"written, so the site keeps the settings it has. Write {} to it, or remove it, "+
			"to put every setting back to its default", configPath(rl.root)))
	}
	if withDesign {
		if d, err := loadDesign(rl.dir); err != nil {
			designErr = err
		} else if want := rl.publishedDesign(); want != "" && trigger != reloadSignal && designDigest(d) != want {
			// Not the design the last publish passed: one saved since, which
			// waits for the next publish, or SIGHUP. The design kept is the
			// one that publish passed.
		} else {
			design = d
		}
	}
	st, err := rl.build(design, cur.st)
	if err != nil {
		return refused(err)
	}
	next := &siteGen{st: st, handler: st.Handler(), design: design,
		designSum: designDigest(design), settingsSum: settingsDigest(rl.root), configSaid: says}
	rl.gen.Store(next)
	// Taken, or tried and not readable: a design that does not read waits
	// for the next publish or SIGHUP, as it did.
	rl.designDue = false

	detail := map[string]string{
		"design":   changedOrSame(cur.designSum, next.designSum),
		"settings": changedOrSame(cur.settingsSum, next.settingsSum),
	}
	if designErr != nil {
		detail["design"] = "kept"
		detail["why"] = designErr.Error()
		rl.say("  %sthe design in %s was not read again: %v. The site keeps the one "+
			"it had%s\n", yellow, rl.dir, designErr, reset)
		rl.record(trigger, audit.Failure, detail)
		return designErr
	}
	if detail["design"] == "changed" {
		for _, note := range design.Notes {
			rl.say("  %s%s%s\n", dim, note, reset)
		}
	}
	// A reload that changed nothing a reader gets is not news, unless
	// somebody asked for it.
	if detail["design"] == "changed" || detail["settings"] == "changed" || trigger == reloadSignal {
		rl.say("  %ssite rebuilt (%s): design %s, settings %s%s\n", dim, trigger,
			detail["design"], detail["settings"], reset)
		rl.record(trigger, audit.Success, detail)
	}
	return nil
}

// configSays reports whether the configuration file says anything: it is
// there and it is not blank.
//
// config.Parse reads a blank file as every setting at its default, which is
// right for a file somebody emptied on purpose and wrong for one caught
// between being truncated and being written, which is what `>`, `cp` and an
// editor that writes in place all leave for a moment. A running site that
// read its settings in that moment lost its classification banner, its
// Strict-Transport-Security and its security.txt, and recorded the change as
// a success. So a site built from a configuration that said something does
// not take a blank one as the next (siteReloader.reload); `{}` or no file at
// all is how to ask for the defaults.
func configSays(root string) bool {
	b, err := atomicfile.Read(configPath(root))
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

func changedOrSame(before, after string) string {
	if before == after {
		return "same"
	}
	return "changed"
}

// record writes a reload to the audit log: the moment a change to the design
// or the settings reached readers, which is the moment an incident review
// asks about.
func (rl *siteReloader) record(trigger string, outcome audit.Outcome, detail map[string]string) {
	d := map[string]string{"trigger": trigger}
	for k, v := range detail {
		d[k] = v
	}
	if live := rl.live; live != "" {
		d["commit"] = live
	}
	record(rl.root, audit.Record{Action: "site.reload", Resource: "/", Outcome: outcome,
		Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: d})
}

// carrySiteState moves what a running site holds for its visitors from the
// site it was to the site it is becoming.
//
// What is carried is state, not settings: rate limits and their counts (the
// share target's among them), the signals being counted, sign-in ceremonies
// in progress, the chatbots' keys for the ratings they handed out and the
// ones already used, and which pages are new to them, the newsletter's count
// of mail sent this hour, and the fediverse queue with the loop that empties
// it. A part turned off by the
// new settings stays off (nil): turning something off takes effect at once.
// A part turned on is new.
//
// The fediverse is the exception, and the documentation says so: it is the
// one started with the process, whatever the settings say now, until a
// restart. Its loop was started for that queue (cmdSite), and remote servers
// hold its actor; a site that dropped it would strand the queue mid-delivery,
// and one that took up a new one would fill a queue nothing empties.
//
// The accounts are carried whole only while their mode and their relying
// party are what they were, because those decide who may sign in; when
// either changes, the new ones are used with the old store, limits and
// lockouts, so a change of mode cannot clear a lockout.
func carrySiteState(prev, next *public.Site) {
	if prev == nil || next == nil {
		return
	}
	// Started once with the process (cmdSite), so the site that holds the
	// queue the loop empties is the one every later site uses.
	next.Federation = prev.Federation
	// The redirects as the running site has followed them, and the last
	// map that held together when a file since does not.
	if next.RedirectsAt != nil && prev.RedirectsAt != nil {
		next.RedirectsAt = prev.RedirectsAt
	}
	if next.Signals != nil && prev.Signals != nil {
		next.Signals = prev.Signals
	}
	if next.Forms != nil && prev.Forms != nil {
		next.Forms = prev.Forms
	}
	if next.Boards != nil && prev.Boards != nil {
		next.Boards = prev.Boards
	}
	if next.Bookings != nil && prev.Bookings != nil {
		next.Bookings = prev.Bookings
	}
	if next.Newsletter != nil && prev.Newsletter != nil {
		next.Newsletter = prev.Newsletter
	}
	// The chatbots are the new ones, so a guardrail set since screens what
	// they answer from, carrying on from the previous ones' ratings and new
	// pages (public.Assistants.Keep) and with their count of questions. They
	// were kept whole, and with them the guardrail they were built with.
	if next.Assistants != nil && prev.Assistants != nil {
		next.Assistants.Keep(prev.Assistants)
		if next.Assistants.Questions != nil && prev.Assistants.Questions != nil {
			next.Assistants.Questions = prev.Assistants.Questions
		}
	}
	// The share target is the new one, so share.title_field and the others
	// take effect with the settings they were read with, and keeps the
	// limiter it counted with. It was kept whole while share.form was
	// unchanged, which kept the field names it was started with too: a
	// share mapped onto a renamed field arrived empty until a restart.
	if next.Share != nil && prev.Share != nil && prev.Share.Limit != nil {
		next.Share.Limit = prev.Share.Limit
	}
	if next.Members != nil && prev.Members != nil {
		if next.Members.Mode == prev.Members.Mode && reflect.DeepEqual(next.Members.Party, prev.Members.Party) {
			next.Members = prev.Members
		} else {
			next.Members.Store = prev.Members.Store
			next.Members.Limit = prev.Members.Limit
			next.Members.Lockout = prev.Members.Lockout
		}
	}
	if next.MemberData != nil && prev.MemberData != nil {
		// The records as this process last read them, and who sent how many.
		next.MemberData.Store, next.MemberData.Limit = prev.MemberData.Store, prev.MemberData.Limit
	}
	if next.Listings != nil && prev.Listings != nil {
		// A cache of indexes by tree, which is right for any set of listings.
		next.Listings.Index = prev.Listings.Index
	}
}

// onHangup calls reload each time the process is sent SIGHUP, until ctx is
// done.
//
// SIGHUP is what a service manager sends for "reload" (`systemctl reload`,
// with the unit's ExecReload), and what an operator sends by hand. It used to
// end the process, because nothing asked for it, so a reload was a restart
// that dropped every connection. A platform with no SIGHUP never sends one,
// and the other ways in still work.
func onHangup(ctx context.Context, name string, reload func() error) {
	ch := make(chan os.Signal, 1)
	if hangupSignal == nil {
		return
	}
	signal.Notify(ch, hangupSignal)
	go func() {
		defer signal.Stop(ch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
				if err := reload(); err == nil {
					fmt.Fprintf(os.Stderr, "  %s%s: read again on SIGHUP%s\n", noteDim, name, noteReset)
				}
			}
		}
	}()
}
