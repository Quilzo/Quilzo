// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/clientip"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/ical"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// `quilzo studio --templates DIR`: the admin and the made site for one person
// at their own computer, run by the window they see it in.
//
// The window starts this with no console and reads one line from it when it
// is ready, with a link that opens the admin with no passkey and no password
// (internal/admin/desk.go says why that is safe, and what guards it). It asks
// for another link by writing a line, and ends all of it by closing the pipe,
// which also happens by itself when the window is gone, however it went.

// deskPorts is what the store remembers of being opened this way: the ports,
// so an address somebody kept still opens, and that it was, which is what lets
// it be opened so again.
type deskPorts struct {
	Studio int `json:"studio"`
	Site   int `json:"site"`
}

// deskFileName is where it is kept.
const deskFileName = "desk.json"

func deskFile(root string) string { return filepath.Join(root, deskFileName) }

// forOneDesk is whether `quilzo studio` was asked for a store's admin rather
// than for the screen recorder, which had the name first.
func forOneDesk(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		return strings.HasPrefix(a, "-") && name == "templates"
	})
}

// deskPipe is the two ends the window talks through.
type deskPipe struct {
	in io.Reader
	mu sync.Mutex
	w  io.Writer
}

func (p *deskPipe) say(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = p.w.Write(append(b, '\n'))
}

// cmdOneDesk runs it, and says in a line for the window what went wrong.
func cmdOneDesk(root string, args []string) error {
	pipe := &deskPipe{in: os.Stdin, w: os.Stdout}
	// Standard output is the window's, a line for a line. What the program
	// says of its work anywhere else goes with its warnings.
	os.Stdout = os.Stderr
	err := oneDesk(root, args, pipe)
	if err != nil {
		pipe.say(map[string]string{"error": plainly(err)})
	}
	return err
}

// plainly is an error as one sentence, or as the few that help when it is the
// disk's.
func plainly(err error) string {
	if s := atomicfile.Trouble(err.Error()); s != "" {
		return s
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if s == "" {
		s = "something went wrong"
	}
	first, size := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(first)) + s[size:]
	if !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

func oneDesk(root string, args []string, pipe *deskPipe) error {
	fs := flag.NewFlagSet("studio", flag.ContinueOnError)
	templates := fs.String("templates", "templates", "where the site's design is kept")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	// One person looks at one page at a time, on a computer that has other
	// things to do: collected sooner than a server would, and given back.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(96 << 20)

	why, err := openWaitingCopy(root, *templates)
	if err != nil {
		return err
	}
	owner, err := deskStore(root, *templates)
	if err != nil {
		return err
	}
	var had deskPorts
	if err := loadJSON(deskFile(root), &had); err != nil {
		// A note of two ports, and nothing else is lost with it.
		had = deskPorts{}
	}
	ln, err := deskListen(had.Studio)
	if err != nil {
		return err
	}
	defer ln.Close()
	siteLn, err := deskListen(had.Site)
	if err != nil {
		return err
	}
	defer siteLn.Close()
	now := deskPorts{Studio: portIn(ln), Site: portIn(siteLn)}
	siteAt := "http://localhost:" + strconv.Itoa(now.Site)
	desk, err := admin.NewDesk(ln, owner)
	if err != nil {
		return err
	}
	// Neither is needed to open it. On a full disk a person still sees what
	// they made, and is told there why nothing more is saved.
	if now != had {
		err = saveJSON(deskFile(root), now)
	}
	if err = errors.Join(err, deskSiteAddress(root, siteAt)); err != nil {
		fmt.Fprintf(os.Stderr, "  %v\n", err)
		if why == "" {
			why = plainly(err)
		}
	}
	desk.Tell(why)
	side := newLazySite(siteLn, deskSiteRun(root, *templates), (&hereKeeper{root: root, templates: *templates}).refresh)
	defer side.stop()

	stop := make(chan struct{})
	go func() {
		defer close(stop)
		deskAsks(pipe, desk)
	}()
	err = serveAdmin(root, adminRun{addr: ln.Addr().String(), templates: *templates, publicAddr: siteLn.Addr().String(),
		desk: &deskRun{Desk: desk, owner: owner, ln: ln, stop: stop, site: siteAt, browse: func(u string) { pipe.say(map[string]string{"browse": u}) },
			busy: func(on bool) { pipe.say(map[string]bool{"busy": on}) }, again: func() { pipe.say(map[string]bool{"again": true}) }, ending: func() { go side.stop() }, ready: func() error {
				open, err := desk.Open("/build")
				if err != nil {
					return err
				}
				pipe.say(map[string]any{"ready": true, "studio": desk.Address(), "site": siteAt, "open": open})
				return nil
			}}})
	select {
	case <-stop:
		// Asked to end: what was cut off by ending is not a failure.
		return nil
	default:
		return err
	}
}

// deskRun is serveAdmin for one person.
type deskRun struct {
	*admin.Desk
	owner string
	ln    net.Listener
	stop  <-chan struct{}
	// site is where the made site answers, once anybody asks it.
	site string
	// browse has the window open a page in the person's browser.
	browse func(url string)
	// busy tells the window that something is being sent, and again has it
	// start this once more.
	busy  func(on bool)
	again func()
	// ready is told when the admin answers, and ending when it is to end.
	ready  func() error
	ending func()
}

// deskAsks answers the window until its end of the pipe closes.
func deskAsks(pipe *deskPipe, desk *admin.Desk) {
	lines := bufio.NewScanner(pipe.in)
	// Room for the longest path the window asks for, written with an escape for
	// each letter: a line that does not fit ends this as the window's end does.
	lines.Buffer(make([]byte, 0, 4096), 256<<10)
	for lines.Scan() {
		if strings.TrimSpace(lines.Text()) == "" {
			continue
		}
		var ask struct {
			Open string `json:"open"`
		}
		// A line for a line, whatever it was, so whoever waits for the
		// answer has one.
		if err := json.Unmarshal(lines.Bytes(), &ask); err != nil || ask.Open == "" {
			pipe.say(map[string]string{"error": "That was not a question Quilzo knows."})
			continue
		}
		link, err := desk.Open(ask.Open)
		if err != nil {
			pipe.say(map[string]string{"error": plainly(err)})
			continue
		}
		pipe.say(map[string]string{"open": link})
	}
}

// deskStore makes the store when there is none, and says who its one person
// is. It refuses a store that is not one person's.
func deskStore(root, templates string) (owner string, err error) {
	if isPublicInstance(root) {
		return "", errPublicInstance(root, "has no admin")
	}
	if err := onePersons(root); err != nil {
		return "", err
	}
	made := !isStore(root)
	if _, err := makeStore(root); err != nil {
		return "", err
	}
	if made {
		deskClock(root, localZone())
	}
	// A web app that opens is better than one that is whole: said, and begun
	// again at the next start.
	if err := finishGoingBack(root, templates); err != nil {
		fmt.Fprintf(os.Stderr, "  going back was not finished: %v\n", err)
	}
	if put, err := putStandardDesign(templates); err != nil {
		return "", err
	} else if put {
		record(root, resolveCaller(root, "").auditRecord("template.use", "/",
			audit.Success, map[string]string{"starter": "sections", "dir": templates, "by": "quilzo studio"}))
	}
	if made || nobodyHasBeenHere(root) {
		// Opened as a server one day, it asks for two factors from the start.
		if err := twoFactorsFromNow(root); err != nil {
			return "", err
		}
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return "", err
	}
	if owner = administrator(pol, ""); owner != "" {
		return owner, nil
	}
	owner = firstName()
	return owner, firstAdministrator(root, pol, owner, "quilzo studio")
}

// errOthersHere is a store other people work in.
var errOthersHere = errors.New("more than one person works on this web app, so it is opened by signing in: run quilzo start")

// onePersons refuses a store that is not one person's own. In a store people
// sign in to, a passkey says who somebody is and a second administrator looks
// at what the first one does, and whoever may start a program on that computer
// is not thereby any of them: opened this way it would ask them for neither.
func onePersons(root string) error {
	if !isStore(root) {
		return nil
	}
	if !fileExists(deskFile(root)) && enteredBefore(root) {
		return errors.New("somebody signs in to this web app, so it is opened by signing in: run quilzo start")
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	people := map[string]bool{}
	for _, name := range pol.Principals() {
		if principalKind(root, name) == "human" {
			people[auth.PersonKey(name)] = true
		}
	}
	if len(people) > 1 {
		return errOthersHere
	}
	if name := administrator(pol, ""); name != "" && !onlyAdministrator(root, name) {
		return errOthersHere
	}
	return nil
}

func portIn(ln net.Listener) int { return ln.Addr().(*net.TCPAddr).Port }

// deskListen listens on this computer alone: at had, where the store was
// opened before, or at a port that is free.
func deskListen(had int) (net.Listener, error) {
	try := []int{}
	if had > 0 && had < 1<<16 {
		try = append(try, had)
	}
	// Below the ports a system gives out for connections of its own, or one
	// remembered here is another program's the next morning.
	for range 40 {
		try = append(try, 20000+rand.IntN(12000)) // #nosec G404 -- which port is free is no secret
	}
	// localhost is two addresses, and a browser asks ::1 first. Somebody else
	// on this computer who answered there, at once or an hour later, would be
	// given the way in, and what a browser shows to prove who it is. So both
	// are taken, and kept.
	six := false
	if ln, err := net.Listen("tcp", "[::1]:0"); err == nil {
		_ = ln.Close()
		six = true
	}
	var last error
	for _, port := range try {
		at := strconv.Itoa(port)
		four, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", at))
		if err != nil {
			last = err
			continue
		}
		if !six {
			return four, nil
		}
		other, err := net.Listen("tcp", net.JoinHostPort("::1", at))
		if err != nil {
			_ = four.Close()
			last = err
			continue
		}
		return bothWays(four, other), nil
	}
	return nil, fmt.Errorf("no way was found to open a page on this computer (%w)", last)
}

// pair is a listener at both of the addresses localhost has. The address it
// says is its own is the first one's.
type pair struct {
	net.Listener
	other net.Listener
	came  chan net.Conn
	gone  chan struct{}
	once  sync.Once
}

func bothWays(four, six net.Listener) *pair {
	p := &pair{Listener: four, other: six, came: make(chan net.Conn), gone: make(chan struct{})}
	for _, ln := range []net.Listener{four, six} {
		go p.take(ln)
	}
	return p
}

func (p *pair) take(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-p.gone:
				return
			case <-time.After(50 * time.Millisecond):
				// One that was not to be had says nothing of the next.
				continue
			}
		}
		select {
		case p.came <- c:
		case <-p.gone:
			_ = c.Close()
			return
		}
	}
}

func (p *pair) Accept() (net.Conn, error) {
	select {
	case c := <-p.came:
		return c, nil
	case <-p.gone:
		return nil, net.ErrClosed
	}
}

func (p *pair) Close() error {
	err := net.ErrClosed
	p.once.Do(func() {
		close(p.gone)
		err = errors.Join(p.Listener.Close(), p.other.Close())
	})
	return err
}

// deskClock takes zone, the clock of this computer, for the times of bookings and
// events: somebody in Pokhara was shown London's, and a box asking for the
// name of another. It is left to them where the computer does not say.
func deskClock(root, zone string) {
	loc := ical.Zone(zone)
	c, err := loadConfig(root)
	if loc == nil || err != nil || c.Raw("site.timezone") != "" {
		return
	}
	if c.Set("site.timezone", loc.String(), "", resolveCaller(root, "").accepter()) == nil {
		_ = saveConfig(root, c)
	}
}

// deskSiteAddress says where the made site is, while it is on this computer:
// the address follows the port, and one of its own that somebody gave it is
// left as it is.
func deskSiteAddress(root, at string) error {
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	was := c.Raw("site.base_url")
	if was == at {
		return nil
	}
	if u, err := url.Parse(was); was != "" && (err != nil || !connect.Loopback(u.Hostname())) {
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
		map[string]string{"setting": "site.base_url", "from": was, "to": at, "by": "quilzo studio"}))
	return nil
}

// serveDesk answers the window's admin until the window goes, and then ends
// within the five seconds it waits: what is being saved is let finish, a
// conversation being answered is written down as stopped, and the site goes
// at the same time.
func serveDesk(desk *deskRun, httpSrv *http.Server, srv *admin.Server) error {
	if err := desk.ready(); err != nil {
		return err
	}
	// The parts read to start are not needed again.
	debug.FreeOSMemory()
	go func() {
		<-desk.stop
		time.AfterFunc(deskEnds, func() { os.Exit(0) })
		desk.ending()
		srv.Assist.StopAll(2 * time.Second)
	}()
	lim := listen.Uploads()
	lim.Files, lim.Shared = admin.FileBody, clientip.ThisMachine
	lim.Listener, lim.Stop, lim.Drain = desk.ln, desk.stop, 3*time.Second
	err := lim.Serve(httpSrv)
	srv.Assist.StopAll(time.Second)
	return err
}

// deskEnds is when it is gone, whatever is not.
const deskEnds = 4500 * time.Millisecond

// deskWork is what is done by the clock at one person's computer.
func deskWork(ctx context.Context, root, templates string) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(deskJobsAfter):
	}
	upkeep.Run(ctx, time.Hour, func(j upkeep.Job, _ int, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "  %s%s: %v%s\n", noteDim, j.Name, err, noteReset)
		}
	}, deskJobs(root, templates)...)
}

// deskJobs is what still has to be done by the clock at one person's computer:
// what visitors sent goes when its form says it goes, and a copy is made where
// somebody asked for one. The rest of upkeepJobs is a server's, on the
// internet, for a team.
func deskJobs(root, templates string) []upkeep.Job {
	jobs := []upkeep.Job{backupJob(root, templates), membersJob(root)}
	if job, ok := retentionJob(root); ok {
		jobs = append(jobs, job)
	}
	return jobs
}

// deskJobsAfter is how long those wait after a start, which is when a person
// is waiting too.
const deskJobsAfter = 3 * time.Minute

// nextFolder is where a copy waits to be opened, beside the store, and
// asideFolder is where what was here goes when it is.
func nextFolder(root string) string {
	return filepath.Join(filepath.Dir(absPath(root)), "copy-to-open")
}

func asideFolder(root string, now time.Time) string {
	return filepath.Join(filepath.Dir(absPath(root)), "before-"+now.Format("2006-01-02-150405"))
}

// deskCopyHooks lets one person open a copy from their screen. The store is in
// use while they do, so the copy is read and checked now, and takes the
// store's place when the studio starts next, before anything has opened it.
func deskCopyHooks(root string, c *admin.Copy, again func()) *admin.Copy {
	c.Restored = again
	c.Restore = func(file io.Reader, key string, by admin.Actor) error {
		k, err := backup.DecodeKey(key)
		if err != nil {
			return errors.New("that is not the key of a copy. It is the long line of letters and numbers you were shown when the copy was made")
		}
		next := nextFolder(root)
		// An earlier one that was never opened gives way to this.
		if err := os.RemoveAll(next); err != nil {
			return err
		}
		if err := os.MkdirAll(next, 0o700); err != nil {
			return err
		}
		m, err := unpackCopy(file, k, filepath.Join(next, "store"), filepath.Join(next, "templates"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "  the copy was not opened: %v\n", err)
			if errors.Is(err, backup.ErrNewer) {
				err = errors.New("that copy was made by a newer Quilzo than this one. Get the newest Quilzo first, and open the copy then. Nothing here was changed")
			} else if atomicfile.Trouble(err.Error()) == "" {
				err = errors.New("that file did not open. Either it is not a copy, or not all of it is there, or the key is that of another copy. Nothing here was changed")
			}
		} else if err = onePersons(filepath.Join(next, "store")); err == nil {
			// A copy with no design of its own takes the place of one all the
			// same, and is given the usual one (deskStore).
			err = os.MkdirAll(filepath.Join(next, "templates"), 0o700)
		}
		if err != nil {
			_ = os.RemoveAll(next)
			return err
		}
		record(root, sessionCaller(by).auditRecord("backup.open", "/", audit.Success, map[string]string{
			"files": strconv.Itoa(len(m.Files)), "made": m.Created.UTC().Format(time.RFC3339)}))
		return atomicfile.Write(filepath.Join(next, copyReady), []byte("checked\n"), 0o600)
	}
	return c
}

// copyReady marks a waiting copy that was read to its end and checked.
const copyReady = "ready"

// errHalfOpen is a copy that could be put in neither the new place nor back.
var errHalfOpen = errors.New("a copy is being opened, and another program has some of its files open. Wait a minute, and open Quilzo again")

// openWaitingCopy puts a copy that was asked for in the place of the store,
// and what was there beside it. Why it could not is for the person to read:
// what was here is as it was, and is opened.
func openWaitingCopy(root, templates string) (why string, err error) {
	next := nextFolder(root)
	mark := filepath.Join(next, copyReady)
	if !fileExists(mark) {
		return "", nil
	}
	aside := asideFolder(root, time.Now())
	// Each is moved, and moved back when the one after it could not be. A part
	// that is not waiting any more was moved by a start that was cut off, and
	// what stands in its place is the copy.
	type move struct{ from, to string }
	var done []move
	shift := func(from, to string) error {
		if err := atomicfile.Move(from, to); err != nil {
			return err
		}
		done = append(done, move{from, to})
		return nil
	}
	whole, bad := true, error(nil)
	for _, m := range []struct{ from, to, aside string }{
		{filepath.Join(next, "store"), root, filepath.Join(aside, filepath.Base(absPath(root)))},
		{filepath.Join(next, "templates"), templates, filepath.Join(aside, "templates")}} {
		if _, err := os.Stat(m.from); errors.Is(err, os.ErrNotExist) {
			whole = false
			continue
		}
		if _, err := os.Stat(m.to); err == nil {
			if bad = os.MkdirAll(aside, 0o700); bad == nil {
				bad = shift(m.to, m.aside)
			}
		}
		if bad == nil {
			bad = shift(m.from, m.to)
		}
		if bad != nil {
			break
		}
	}
	if bad != nil {
		fmt.Fprintf(os.Stderr, "  the copy was not opened: %v\n", bad)
		for i := len(done) - 1; i >= 0; i-- {
			whole = atomicfile.Move(done[i].to, done[i].from) == nil && whole
		}
		if !whole {
			// The next start goes on from here.
			return "", errHalfOpen
		}
		_ = os.Remove(aside)
		why = "The copy could not take the place of what is here, because another program has some of its files open. What was here is as it was. Open the copy again under Backup."
	}
	// The mark first: without it the rest is only taking up room, and the next
	// copy clears it away.
	if err := os.Remove(mark); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "  %v\n", err)
	}
	_ = os.RemoveAll(next)
	return why, nil
}
