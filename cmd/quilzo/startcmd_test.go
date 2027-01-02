// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
)

// begun is `quilzo start`, running, and what it said.
type begun struct {
	cmd         *exec.Cmd
	said        string
	admin, site string
	err         *lockedBuffer
	ended       chan error
}

// startCommand is `quilzo start` in dir, for somebody whose home is home.
func startCommand(dir, home string, before []string, args ...string) *exec.Cmd {
	line := append(append([]string{"quilzo-main"}, before...), "start")
	cmd := exec.Command(os.Args[0], append(line, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "NO_COLOR=1", "QUILZO_TOKEN=", "DISPLAY=", "WAYLAND_DISPLAY=")
	return cmd
}

// startIn starts it on free ports, and comes back once it says it is
// running and the site answers.
func startIn(t *testing.T, dir, home string, before ...string) *begun {
	t.Helper()
	b := &begun{admin: "127.0.0.1:" + freePort(t), site: "127.0.0.1:" + freePort(t),
		err: &lockedBuffer{}, ended: make(chan error, 1)}
	b.cmd = startCommand(dir, home, before, "--addr", b.admin, "--site-addr", b.site)
	out, err := b.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	b.cmd.Stderr = b.err
	if err := b.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.kill(t) })
	up := make(chan string, 1)
	go func() {
		var said strings.Builder
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			said.WriteString(lines.Text() + "\n")
			if strings.Contains(lines.Text(), "Ctrl-C stops it") {
				up <- said.String()
			}
		}
		b.ended <- b.cmd.Wait()
	}()
	select {
	case b.said = <-up:
	case err := <-b.ended:
		b.ended <- err
		t.Fatalf("start ended (%v): %s", err, b.err)
	case <-time.After(time.Minute):
		t.Fatalf("start did not say it was running: %s", b.err)
	}
	for _, addr := range []string{b.admin, b.site} {
		if !answers(addr, true) {
			t.Fatalf("nothing answers at %s: %s", addr, b.err)
		}
	}
	return b
}

// answers waits for something to listen at an address, or for nothing to.
func answers(addr string, want bool) bool {
	for range 200 {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
		}
		if (err == nil) == want {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// kill ends it with no chance to tidy up.
func (b *begun) kill(t *testing.T) {
	t.Helper()
	_ = b.cmd.Process.Kill()
	select {
	case err := <-b.ended:
		b.ended <- err
	case <-time.After(20 * time.Second):
		t.Error("start did not end")
	}
}

// link is the address it said to open to begin, empty for none.
func (b *begun) link() string { return enrolLink.FindString(b.said) }

// One command makes a store, gives the link that signs its person in, and
// serves the admin and the site. The next makes nothing, and gives a link
// only until somebody is in.
func TestStartIsEverythingInOneCommand(t *testing.T) {
	home := t.TempDir()
	elsewhere := t.TempDir()
	b := startIn(t, elsewhere, home)
	root := filepath.Join(home, startFolder, defaultRoot)
	if !isStore(root) {
		t.Fatalf("no store at %s: %s", root, b.said)
	}
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Errorf("it left %d things in the folder it was started in", len(left))
	}
	if !strings.Contains(b.said, root) || b.link() == "" {
		t.Fatalf("it does not say where it keeps things, or how to begin:\n%s", b.said)
	}
	if strings.Contains(b.err.String(), "warning") || strings.Contains(b.err.String(), "stopped") {
		t.Errorf("a first start complains: %s", b.err)
	}
	c, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(b.site)
	if got := c.Raw("site.base_url"); got != "http://localhost:"+port {
		t.Errorf("the site is said to be at %q", got)
	}
	// Nothing is published, which a visitor is told, and is not a fault.
	res, err := http.Get("http://" + b.site + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable || !bytes.Contains(body, []byte("Not open yet")) {
		t.Errorf("a site with nothing in it answers %d: %.200s", res.StatusCode, body)
	} // By which an update online knows it from nobody answering (cloudput's serves).
	if res.Header.Get(public.NotOpen) != public.NotOpenYet {
		t.Error("the page does not say so in its header")
	}

	pol, err := loadPolicy(root)
	if err != nil || len(pol.Bindings) != 1 || pol.Bindings[0].Role != auth.RoleAdmin {
		t.Fatalf("who may do what: %+v %v", pol.Bindings, err)
	}
	// However it ends, the site ends with it, and nothing holds the port.
	b.kill(t)
	if !answers(b.site, false) {
		t.Fatal("the site outlived the command that ran it")
	}

	// Nobody has signed in, so a second start gives a new link, and the
	// first is no longer one. It names nobody else.
	again := startIn(t, elsewhere, home)
	if again.link() == "" || again.link() == b.link() {
		t.Fatalf("a second start before anybody signed in gives %q", again.link())
	}
	old := newTab(t, "http://localhost:"+port1(again.admin))
	if code, _, _ := old.get("/enrol/" + filepath.Base(b.link())); code == http.StatusOK {
		t.Error("the first link still works")
	}
	f := &walk{t: t}
	f.enrolAndSignIn(again.link())
	pol, _ = loadPolicy(root)
	if len(pol.Bindings) != 1 {
		t.Errorf("a second start granted something: %+v", pol.Bindings)
	}
	c, _ = loadConfig(root)
	if got := c.Raw("site.base_url"); got != "http://localhost:"+port {
		t.Errorf("a second start moved the site to %q", got)
	}
	again.kill(t)

	last := startIn(t, elsewhere, home)
	if last.link() != "" || !strings.Contains(last.said, "Open     http://localhost:"+port1(last.admin)) {
		t.Errorf("somebody is in, and it says:\n%s", last.said)
	}
}

func port1(addr string) string {
	_, port, _ := net.SplitHostPort(addr)
	return port
}

// A store here, or one named, is the one it uses: ~/Quilzo is for when
// there is neither.
func TestStartUsesTheStoreThatIsThere(t *testing.T) {
	home, here := t.TempDir(), t.TempDir()
	mine := filepath.Join(here, "mine")
	b := startIn(t, here, home, "--root", mine)
	if !isStore(mine) || !strings.Contains(b.said, mine) {
		t.Errorf("--root was not used:\n%s", b.said)
	}
	b.kill(t)
	other := t.TempDir()
	if err := makeStoreQuietly(filepath.Join(other, defaultRoot)); err != nil {
		t.Fatal(err)
	}
	if b := startIn(t, other, home); !strings.Contains(b.said, filepath.Join(other, defaultRoot)) {
		t.Errorf("the store in the folder was not used:\n%s", b.said)
	}
	if left, _ := os.ReadDir(home); len(left) != 0 {
		t.Errorf("%d things were made in the home folder", len(left))
	}
}

func makeStoreQuietly(root string) error {
	_, err := makeStore(root)
	return err
}

// Beside one already running, it says which address is taken and how to
// choose another, before it has made anything.
func TestStartBesideAnotherChangesNothing(t *testing.T) {
	for _, taken := range []string{"--addr", "--site-addr"} {
		t.Run(taken, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			free := "--site-addr"
			if taken == free {
				free = "--addr"
			}
			home := t.TempDir()
			cmd := startCommand(t.TempDir(), home, nil, taken, l.Addr().String(), free, "127.0.0.1:"+freePort(t))
			said, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() == 0 {
				t.Fatalf("%v: %s", err, said)
			}
			if !strings.Contains(string(said), "another with "+taken) {
				t.Errorf("it does not say what to do: %s", said)
			}
			if isStore(filepath.Join(home, startFolder, defaultRoot)) {
				t.Error("it made a store and did not start")
			}
		})
	}
}

// The site is another program, and one that stops is started again.
func TestStartKeepsTheSiteRunning(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("finding the site's process reads /proc")
	}
	b := startIn(t, t.TempDir(), t.TempDir())
	site := childOf(t, b.cmd.Process.Pid)
	if err := site.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(b.err.String(), "starting it again") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(b.err.String(), "starting it again") {
		t.Fatalf("nothing is said of it: %s", b.err)
	}
	if !answers(b.site, true) {
		t.Error("the site stopped and stayed stopped")
	}
	if !answers(b.admin, true) {
		t.Error("the admin went with it")
	}
}

// childOf is the one program pid started.
func childOf(t *testing.T, pid int) *os.Process {
	t.Helper()
	found, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		// PID (NAME) STATE PARENT …, and a name may hold spaces.
		_, rest, _ := strings.Cut(string(raw), ") ")
		fields := strings.Fields(rest)
		if len(fields) > 1 && fields[1] == strconv.Itoa(pid) {
			child, err := strconv.Atoi(filepath.Base(filepath.Dir(f)))
			if err != nil {
				t.Fatal(err)
			}
			p, err := os.FindProcess(child)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
	t.Fatal("start runs no site")
	return nil
}

// A public instance has no admin, so there is nothing for it to start.
func TestStartIsNotForAPublicInstance(t *testing.T) {
	internal, _ := internalStore(t)
	root, _, _ := publicHost(t, internal)
	if err := cmdStart(root, []string{"--open=false"}); err == nil || !strings.Contains(err.Error(), "--profile public") {
		t.Errorf("%v", err)
	}
	if err := cmdStart(filepath.Join(t.TempDir(), "s"), []string{"--name", "not a name\n"}); err == nil {
		t.Error("somebody with no name was made an administrator")
	}
}

// The design a store starts with is one nobody chose, and a site put on it
// brings its own. One line of somebody's own, and it is theirs.
func TestTheStandardDesignGivesWayToASitesOwn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "templates")
	layout := filepath.Join(dir, render.DefaultLayout+".html")
	if put, err := putStandardDesign(dir); err != nil || !put || !standardDesignAlone(dir) {
		t.Fatalf("put %v, alone %v: %v", put, standardDesignAlone(dir), err)
	}
	if put, err := putStandardDesign(dir); err != nil || put {
		t.Errorf("it was put twice: %v", err)
	}
	was, err := os.ReadFile(layout)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout, append(was, "<!-- ours -->\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if standardDesignAlone(dir) {
		t.Error("a layout somebody has edited is taken for nobody's")
	}
	if put, _ := putStandardDesign(dir); put {
		t.Error("an edited layout was put back")
	}
	if err := os.WriteFile(layout, was, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if standardDesignAlone(dir) {
		t.Error("somebody's colours are taken for nobody's")
	}
}

// The site an app brings arrives in its own colours on a store nobody has
// designed, and in nobody else's on one somebody has.
func TestASitePutOnTheStandardDesignBringsItsOwn(t *testing.T) {
	// Beside each store, whatever a test before this one was given.
	old := featureDesignDir
	featureDesignDir = "templates"
	t.Cleanup(func() { featureDesignDir = old })
	for name, designed := range map[string]bool{"nobody has designed it": false, "somebody has": true} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "store")
			if err := makeStoreQuietly(root); err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Dir(root))
			if _, err := putStandardDesign(featureDesignDir); err != nil {
				t.Fatal(err)
			}
			layout := filepath.Join(featureDesignDir, render.DefaultLayout+".html")
			if designed {
				was, _ := os.ReadFile(layout)
				if err := os.WriteFile(layout, append(was, "<!-- ours -->\n"...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			pkg, err := feature.BuildSite(feature.SiteBrief{Kind: "business", Name: "Hollow Bakery"}, "dana", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := applySite(root, pkg, feature.Add, resolveCaller(root, "")); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(layout)
			if err != nil {
				t.Fatal(err)
			}
			if kept := strings.Contains(string(after), "<!-- ours -->"); kept != designed {
				t.Errorf("somebody's own layout is there: %v", kept)
			}
			look, err := loadThemeFile(featureDesignDir)
			if err != nil || len(look) == 0 {
				t.Errorf("it has no colours: %v", err)
			}
		})
	}
}

// Who the first administrator is, from what the machine calls them.
func TestTheFirstNameIsOneThatWorks(t *testing.T) {
	if name := firstName(); auth.ValidPrincipal(name) != nil || name != strings.ToLower(name) {
		t.Errorf("%q", name)
	}
}
