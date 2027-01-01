// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/site"
)

// aStudio is `quilzo studio` as the window starts it: a program of its own,
// with a pipe each way.
type aStudio struct {
	t     *testing.T
	in    io.WriteCloser
	lines *bufio.Scanner
	ended chan error
}

func startStudio(t *testing.T, root, templates string) *aStudio {
	t.Helper()
	cmd := exec.Command(os.Args[0], "quilzo-main", "--root", root, "studio", "--templates", templates)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "QUILZO_TOKEN=", "NO_COLOR=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &aStudio{t: t, in: in, lines: bufio.NewScanner(out), ended: make(chan error, 1)}
	go func() { s.ended <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return s
}

// says is its next line.
func (s *aStudio) says() map[string]any {
	s.t.Helper()
	got := make(chan map[string]any, 1)
	go func() {
		m := map[string]any{}
		if s.lines.Scan() {
			_ = json.Unmarshal(s.lines.Bytes(), &m)
		}
		got <- m
	}()
	select {
	case m := <-got:
		return m
	case <-time.After(60 * time.Second):
		s.t.Fatal("it says nothing")
		return nil
	}
}

func (s *aStudio) asks(line string) map[string]any {
	s.t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
	return s.says()
}

// end closes the pipe, as a window that is gone does, and waits.
func (s *aStudio) end() {
	s.t.Helper()
	_ = s.in.Close()
	select {
	case err := <-s.ended:
		if err != nil {
			s.t.Errorf("it ended with %v", err)
		}
	case <-time.After(deskEnds + 10*time.Second):
		s.t.Fatal("the window is gone, and the studio goes on")
	}
}

// opened gets an address with the cookies it was given, and follows nothing.
func opened(t *testing.T, at string, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	r, err := http.NewRequest(http.MethodGet, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	c := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

// The studio as the window has it: ready with a link that lets one person in,
// another link for the asking, a line for whatever it is asked, and gone when
// the window is.
func TestTheStudioOpensByItsLinkAndEndsWithItsWindow(t *testing.T) {
	at := t.TempDir()
	root, templates := filepath.Join(at, ".quilzo"), filepath.Join(at, "templates")
	s := startStudio(t, root, templates)
	ready := s.says()
	link, _ := ready["open"].(string)
	studio, _ := ready["studio"].(string)
	if ready["ready"] != true || !strings.HasPrefix(link, studio+"/desk/") || !strings.HasPrefix(studio, "http://localhost:") {
		t.Fatalf("it is ready with %v", ready)
	}
	if resp, body := opened(t, studio+"/build"); resp.StatusCode != http.StatusUnauthorized || strings.Contains(body, "/desk/") {
		t.Errorf("without the link: %d", resp.StatusCode)
	}
	resp, _ := opened(t, link)
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) != 1 {
		t.Fatalf("the link: %d", resp.StatusCode)
	}
	if again, _ := opened(t, link); again.StatusCode != http.StatusGone {
		t.Errorf("the link a second time: %d", again.StatusCode)
	}
	if resp, body := opened(t, studio+"/build", resp.Cookies()...); resp.StatusCode != http.StatusOK || !strings.Contains(body, "What would you like to make?") {
		t.Errorf("inside: %d", resp.StatusCode)
	}
	if other, _ := s.asks(`{"open":"/online"}`)["open"].(string); !strings.HasPrefix(other, studio+"/desk/") || other == link {
		t.Errorf("another link: %q", other)
	}
	for _, odd := range []string{`{"open":""}`, "open it", `{"shell":"calc.exe"}`, `[1,2]`} {
		if why, _ := s.asks(odd)["error"].(string); why == "" {
			t.Errorf("asked %s, it says nothing of it", odd)
		}
	}
	// What is written down of it is no way in.
	secret := link[strings.LastIndex(link, "/")+1:]
	_ = filepath.WalkDir(at, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte(resp.Cookies()[0].Value)) {
				t.Errorf("%s holds the way in", p)
			}
		}
		return nil
	})
	s.end()

	// Opened again it is at the same address, and who was inside is not.
	s = startStudio(t, root, templates)
	if ready := s.says(); ready["studio"] != studio {
		t.Errorf("it was at %s, and is at %v", studio, ready["studio"])
	}
	if resp, _ := opened(t, studio+"/build", resp.Cookies()...); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("yesterday's session: %d", resp.StatusCode)
	}
	s.end()
}

// A copy is opened in the place of what is here, which is kept beside it, and
// a file that is no copy changes nothing.
func TestOnePersonOpensACopyAgain(t *testing.T) {
	at := t.TempDir()
	root, templates := filepath.Join(at, ".quilzo"), filepath.Join(at, "templates")
	if _, err := deskStore(root, templates); err != nil {
		t.Fatal(err)
	}
	says := func() string {
		s, err := open(root)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := site.PagesAt(s, s.GetRef(site.RefLive))
		if err != nil {
			t.Fatal(err)
		}
		home, _ := pages["index"].(map[string]any)
		title, _ := home["title"].(string)
		return title
	}
	homeIs(t, root, "The first")
	by := admin.Actor{Name: "me", Role: "admin"}
	c := deskCopyHooks(root, copyHooks(root, templates), nil)
	key, err := c.Key()
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := c.Write(&file, key, by); err != nil {
		t.Fatal(err)
	}
	homeIs(t, root, "The second")

	other, err := c.Key()
	if err != nil {
		t.Fatal(err)
	}
	for what, bad := range map[string]error{
		"another key":      c.Restore(bytes.NewReader(file.Bytes()), other, by),
		"no key":           c.Restore(bytes.NewReader(file.Bytes()), "my password", by),
		"half of the file": c.Restore(bytes.NewReader(file.Bytes()[:file.Len()/2]), key, by),
		"a picture":        c.Restore(strings.NewReader("\x89PNG\r\n\x1a\n"), key, by),
	} {
		if bad == nil {
			t.Errorf("%s opened it", what)
		}
		if why, err := openWaitingCopy(root, templates); err != nil || why != "" || says() != "The second" {
			t.Errorf("after %s it says %q, %q, %v", what, says(), why, err)
		}
	}
	if err := c.Restore(bytes.NewReader(file.Bytes()), key, by); err != nil {
		t.Fatal(err)
	}
	if says() != "The second" {
		t.Error("it changed while it was in use")
	}
	if why, err := openWaitingCopy(root, templates); err != nil || why != "" {
		t.Fatal(why, err)
	}
	if says() != "The first" {
		t.Errorf("the copy is opened, and it says %q", says())
	}
	aside, err := filepath.Glob(filepath.Join(at, "before-*", ".quilzo"))
	if err != nil || len(aside) != 1 {
		t.Errorf("what was here is kept %v, %v", aside, err)
	}
	if _, err := deskStore(root, templates); err != nil {
		t.Errorf("it does not open: %v", err)
	}
	if why, err := openWaitingCopy(root, templates); err != nil || why != "" || says() != "The first" {
		t.Errorf("opened once more: %q, %q, %v", says(), why, err)
	}
}
