// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/enrol"
	"github.com/quilzo/quilzo/internal/out"
)

// `quilzo start`: everything, in one command.
//
// Beginning took six: make a store, answer what it is for, name an
// administrator, issue a token before signing in made one impossible, serve
// the admin, and serve the site in another terminal. Taken in the wrong
// order two of them were refused. This makes the store when there is none,
// names the first administrator, serves the admin and the site, and says one
// address to open. Run again it does the same, and makes nothing.
//
// The site is a process of its own and not a part of this one, because it is
// the one the internet reaches: it runs confined, able to write only its own
// state (siteconfine.go), which this process cannot be.

// startFolder is the folder `quilzo start` keeps a store in when it is run
// somewhere that has none and is not told where: one a person can find, in
// their home. Without it, starting from two folders made two stores, and
// the second looked like the work had gone.
const startFolder = "Quilzo"

// goToStart moves to where `quilzo start` keeps its store, unless there is
// one here or --root said where. The templates directory and everything else
// a command finds beside the store are then beside it.
func goToStart(said bool) error {
	if said || isStore(defaultRoot) {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		// No home, as in a container: here, as every command does.
		return nil
	}
	dir := filepath.Join(home, startFolder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("making %s to keep your work in: %w (or say where with --root)", dir, err)
	}
	return os.Chdir(dir)
}

// startsFromCopy is whether start is given a copy to begin with, which it
// opens in the folder it is run in.
func startsFromCopy(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		return name == "from" && strings.HasPrefix(a, "-")
	})
}

// firstName is what the first administrator is called when nobody said: the
// account that starts Quilzo, and "owner" where that is a service's or
// nobody's, as in a container.
func firstName() string {
	u, err := user.Current()
	if err != nil {
		return "owner"
	}
	name := u.Username
	// Windows says DOMAIN\name.
	if i := strings.LastIndexByte(name, '\\'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(strings.Join(strings.Fields(name), "."))
	switch name {
	case "", "root", "nonroot", "nobody", "administrator", "system":
		return "owner"
	}
	if auth.ValidPrincipal(name) != nil {
		return "owner"
	}
	return name
}

// cmdStart serves the admin and the site, making what is not there yet.
func cmdStart(root string, args []string) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "where the admin listens")
	siteAddr := fs.String("site-addr", "127.0.0.1:8081", "where the site listens")
	name := fs.String("name", "", "who the first administrator is; the account starting this when not given")
	templates := fs.String("templates", "templates", "where the site's design is kept")
	from := fs.String("from", "", "a copy of everything to begin with, in an empty folder")
	open := fs.Bool("open", true, "open it in a browser, where there is one")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if isPublicInstance(root) {
		return errPublicInstance(root, "has no admin; serve it with `quilzo serve --profile public`")
	}
	if *name != "" {
		if err := auth.ValidPrincipal(*name); err != nil {
			return errMisused{err}
		}
	}
	// Before anything is made, so a second start beside a running one is
	// told that and has changed nothing.
	for _, a := range []struct{ flag, addr string }{{"--addr", *addr}, {"--site-addr", *siteAddr}} {
		if err := canListen(a.addr); err != nil {
			return fmt.Errorf("%s is taken: another program, or another Quilzo, is using it. "+
				"Stop that one, or choose another with %s (%w)", a.addr, a.flag, err)
		}
	}

	if *from != "" {
		if err := openCopy(root, *templates, *from); err != nil {
			return err
		}
	}
	made := !isStore(root)
	if _, err := makeStore(root); err != nil {
		return err
	}
	if put, err := putStandardDesign(*templates); err != nil {
		return err
	} else if put {
		record(root, resolveCaller(root, "").auditRecord("template.use", "/",
			audit.Success, map[string]string{"starter": "sections", "dir": *templates, "by": "quilzo start"}))
	}
	first := made || nobodyHasBeenHere(root)
	if first {
		if err := twoFactorsFromNow(root); err != nil {
			return err
		}
	}
	who, link, err := startingPerson(root, *name, *addr, enrol.NewSecret())
	if err != nil {
		return err
	}
	if first || *from != "" {
		if err := addressForPeople(root, *siteAddr); err != nil {
			return err
		}
	}

	side, err := startSite(root, *siteAddr, *templates)
	if err != nil {
		return err
	}
	defer side.stop()

	return serveAdmin(root, adminRun{addr: *addr, templates: *templates, publicAddr: *siteAddr,
		open: *open && opensBrowsers(link != ""),
		said: func(browse string) string {
			sayStarted(root, browse, *siteAddr, who, link)
			if link != "" {
				return link
			}
			return browse
		}})
}

// canListen says whether an address is free to listen at.
func canListen(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return l.Close()
}

// startingPerson makes the first administrator, and answers with the link
// that adds their passkey: until somebody has signed in, each start gives a
// new one, so a link that was lost or ran out is one more start away. Once
// somebody has, there is none, and the sign-in page is what opens.
//
// secret is the link's: a new one, or the one whoever put Quilzo here holds.
func startingPerson(root, name, addr, secret string) (who, link string, err error) {
	if enteredBefore(root) {
		return "", "", nil
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return "", "", err
	}
	switch people := pol.Principals(); {
	case name != "":
	case len(people) > 0:
		// The one an earlier start or `init --admin` named.
		if name = administrator(pol, ""); name == "" {
			return "", "", nil
		}
	default:
		name = firstName()
	}
	if err := firstAdministrator(root, pol, name, "quilzo start"); err != nil {
		return "", "", err
	}
	if _, _, err := enrolmentWith(root, secret, name, "quilzo start", "", enrol.MaxLife, resolveCaller(root, "")); err != nil {
		return "", "", err
	}
	base, _ := adminAddress(addr)
	if c, err := loadConfig(root); err == nil && c.Raw("admin.base_url") != "" {
		base = strings.TrimSuffix(c.Raw("admin.base_url"), "/")
	}
	return name, base + "/enrol/" + secret, nil
}

// administrator is somebody who may let others in: name, when they may, and
// otherwise the first who may.
func administrator(pol *auth.Policy, name string) string {
	for _, p := range append([]string{name}, pol.Principals()...) {
		if p != "" && pol.Evaluate(p, auth.ActGrant, "/").Allowed {
			return p
		}
	}
	return ""
}

// addressForPeople says where the site is, in a store that has just been
// made and says nothing of it, so the people of an app can sign in to it on
// this machine from the start: their passkeys belong to a name, and the
// setting was one more thing to find first. A site that moves to an address
// of its own says so there, as it always did.
func addressForPeople(root, siteAddr string) error {
	at, _ := adminAddress(siteAddr)
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	if c.Raw("site.base_url") != "" {
		return nil
	}
	if _, err := memberParty(at); err != nil {
		return nil
	}
	caller := resolveCaller(root, "")
	if err := c.Set("site.base_url", at, "", caller.accepter()); err != nil {
		return err
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}
	record(root, caller.auditRecord("config.set", "/", audit.Success,
		map[string]string{"setting": "site.base_url", "from": "", "to": at, "by": "quilzo start"}))
	return nil
}

// sayStarted says where everything is, and what to do first.
func sayStarted(root, browse, siteAddr, who, link string) {
	siteAt, _ := adminAddress(siteAddr)
	// The address set for the site, but for one on this computer that another
	// start had: this one is where it answers now.
	if c, err := loadConfig(root); err == nil && c.Raw("site.base_url") != "" {
		if u, err := url.Parse(c.Raw("site.base_url")); err != nil || !connect.Loopback(u.Hostname()) {
			siteAt = c.Raw("site.base_url")
		}
	}
	kept, err := filepath.Abs(root)
	if err != nil {
		kept = root
	}
	if w.JSON(map[string]any{"open": browse, "begin": link, "site": siteAt, "kept": kept}) {
		return
	}
	fmt.Printf("\n%sQuilzo is running.%s\n\n", bold, reset)
	if link != "" {
		fmt.Printf("  Open this to begin. It makes your passkey, once, and signs you in as %s:\n\n  %s\n\n", who, link)
	} else {
		fmt.Printf("  Open     %s\n", browse)
	}
	fmt.Printf("  Site     %s\n", siteAt)
	fmt.Printf("  Kept in  %s\n", kept)
	fmt.Printf("  %sCtrl-C stops it; quilzo start starts it again%s\n\n", dim, reset)
}

// sideSite is the site, run beside the admin.
type sideSite struct {
	mu   sync.Mutex
	pipe io.Closer
	quit chan struct{}
	done chan struct{}
}

// stopWithParentEnv marks a server that is to stop when its input ends.
//
// The input is a pipe `quilzo start` holds open. It closes when start ends,
// however it ends, on every system, so a site is never left holding its port
// with nothing to stop it.
const stopWithParentEnv = "QUILZO_STOP_WITH_INPUT"

// besideAdmin reports whether this process is the site `quilzo start` runs.
func besideAdmin() bool { return os.Getenv(stopWithParentEnv) != "" }

// startSite runs the site and keeps it running until stop.
func startSite(root, addr, templates string) (*sideSite, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	s := &sideSite{quit: make(chan struct{}), done: make(chan struct{})}
	run := func() error {
		cmd := exec.Command(exe, append(siteArgs(), "--root", root, "site", "--addr", addr, "--templates", templates)...)
		cmd.Env = append(os.Environ(), stopWithParentEnv+"=1")
		// Its warnings, and none of what it says of starting well.
		cmd.Stderr = os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		s.mu.Lock()
		select {
		case <-s.quit:
			s.mu.Unlock()
			return nil
		default:
		}
		s.pipe = in
		err = cmd.Start()
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return cmd.Wait()
	}
	go func() {
		defer close(s.done)
		wait := time.Second
		for {
			began := time.Now()
			err := run()
			select {
			case <-s.quit:
				return
			default:
			}
			// Up for a while and then gone is a fault to start again from at
			// once; gone at once, over and over, is one to slow down for.
			if time.Since(began) > time.Minute {
				wait = time.Second
			}
			fmt.Fprintf(os.Stderr, "  %sthe site stopped (%v); starting it again%s\n", noteYellow, err, noteReset)
			select {
			case <-s.quit:
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, time.Minute)
		}
	}()
	return s, nil
}

// siteArgs is what comes before the site's own arguments: nothing, but in a
// test, whose program is the test's.
var siteArgs = func() []string { return nil }

// stop ends the site and waits for it to finish what it is answering.
func (s *sideSite) stop() {
	close(s.quit)
	s.mu.Lock()
	if s.pipe != nil {
		_ = s.pipe.Close()
	}
	s.mu.Unlock()
	select {
	case <-s.done:
	case <-time.After(15 * time.Second):
	}
}

// stopsWithInput is closed when a server marked to stop with its input has
// none left, and nil for every other server.
func stopsWithInput() <-chan struct{} {
	if !besideAdmin() {
		return nil
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		_, _ = io.Copy(io.Discard, os.Stdin)
	}()
	return gone
}

// opensBrowsers says whether a browser is opened: where a person is at a
// screen. The address that adds a passkey is a secret until it is used, and
// a program's arguments can be read by everybody signed in to a machine, so
// where others are, it is only printed.
func opensBrowsers(secret bool) bool {
	return w.Mode != out.JSON && screenHere() && !(secret && othersHere())
}
