// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package beside

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var standin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "standin")
	if err != nil {
		panic(err)
	}
	standin = filepath.Join(dir, "standin")
	if runtime.GOOS == "windows" {
		standin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", standin, "./testdata/standin").CombinedOutput(); err != nil {
		fmt.Printf("the stand-in is not built: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func studio(t *testing.T) Studio {
	dir := filepath.Join(t.TempDir(), "Quilzo")
	return Studio{Exe: standin, Args: []string{"--root", filepath.Join(dir, ".quilzo"), "studio", "--templates", filepath.Join(dir, "templates")},
		Dir: dir, Log: filepath.Join(t.TempDir(), "said.txt"), Ready: 20 * time.Second}
}

func begin(t *testing.T, s Studio) *Running {
	t.Helper()
	r, err := s.Start(context.Background())
	if err != nil {
		b, _ := os.ReadFile(s.Log)
		t.Fatalf("%v\n%s", err, b)
	}
	t.Cleanup(r.Stop)
	return r
}

func get(t *testing.T, c *http.Client, u string) (int, string, string) {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		return 0, "", err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.RequestURI(), string(b)
}

func someone() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func TestTheStudioRunsBesideThisProgram(t *testing.T) {
	s := studio(t)
	start := time.Now()
	r := begin(t, s)
	t.Logf("it answered after %v", time.Since(start).Round(time.Millisecond))

	me := someone()
	if code, _, _ := get(t, me, r.Studio+"/"); code != http.StatusForbidden {
		t.Errorf("without the address it answers %d", code)
	}
	if code, at, body := get(t, me, r.First); code != 200 || at != "/build" || !strings.Contains(body, "The stand-in studio") {
		t.Fatalf("the first address: %d %s %s", code, at, body)
	}
	if code, _, _ := get(t, someone(), r.First); code != http.StatusForbidden {
		t.Errorf("the first address works a second time: %d", code)
	}
	wish := "/build?say=" + url.QueryEscape("make a website for मेरो पसल & “Asha's”\nplease")
	u, err := r.Open(wish)
	if err != nil {
		t.Fatal(err)
	}
	if code, at, _ := get(t, someone(), u); code != 200 || at != wish {
		t.Errorf("%d %s, want %s", code, at, wish)
	}
	for _, bad := range []string{"", "build", "//example.com/", `/\example.com`, "http://localhost:1/", "/a\n{}", "/" + strings.Repeat("a", maxPath)} {
		if _, err := r.Open(bad); err == nil {
			t.Errorf("%.40q is taken for a page of the studio", bad)
		}
	}

	// Many at once each get an address of their own.
	got := make(chan string, 20)
	for i := range 20 {
		go func() {
			u, err := r.Open(fmt.Sprintf("/build?n=%d", i))
			if err != nil {
				u = err.Error()
			}
			got <- u
		}()
	}
	seen := map[string]bool{}
	for range 20 {
		seen[<-got] = true
	}
	if len(seen) != 20 {
		t.Errorf("20 questions had %d answers: %v", len(seen), seen)
	}

	start = time.Now()
	r.Stop()
	t.Logf("it stopped after %v", time.Since(start).Round(time.Millisecond))
	if _, err := os.Stat(filepath.Join(s.Dir, ".quilzo", "saved.txt")); err != nil {
		t.Error("it did not get to save:", err)
	}
	if _, err := r.Open("/"); err == nil {
		t.Error("a studio that has ended still answers")
	}
	if code, _, _ := get(t, me, r.Site+"/"); code != 0 {
		t.Error("the site stayed")
	}

	// The next time it is where it was, so what a browser keeps is found.
	again := begin(t, s)
	if again.Studio != r.Studio || again.Site != r.Site || again.First == r.First {
		t.Errorf("%s, %s and then %s, %s", r.Studio, r.Site, again.Studio, again.Site)
	}
}

func TestAStudioThatDoesNotStart(t *testing.T) {
	for how, want := range map[string]string{
		"error":  "Your web work is open in another Quilzo. Close that one first.",
		"silent": "the studio did not answer in time",
		"dies":   "the studio stopped before it was ready",
		"wrong":  "the studio said something else than where it is",
	} {
		t.Run(how, func(t *testing.T) {
			t.Setenv("STANDIN", how)
			s := studio(t)
			if how == "silent" {
				s.Ready = 300 * time.Millisecond
			}
			r, err := s.Start(context.Background())
			if err == nil {
				r.Stop()
				t.Fatal("it started")
			}
			if err.Error() != want {
				t.Errorf("%q, want %q", err, want)
			}
			var said Said
			if errors.As(err, &said) != (how == "error") {
				t.Errorf("%T", err)
			}
			if b, _ := os.ReadFile(s.Log); how == "dies" && !strings.Contains(string(b), "it falls at once") {
				t.Errorf("what it said of its fault is not kept: %q", b)
			}
		})
	}
	s := studio(t)
	s.Exe += "-not-there"
	if _, err := s.Start(context.Background()); !errors.Is(err, ErrMissing) {
		t.Error(err)
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Error("a folder was made for a studio that is not there")
	}
	b, err := os.ReadFile(standin)
	if err != nil {
		t.Fatal(err)
	}
	s = studio(t)
	s.Sum = fmt.Sprintf("%X", sha256.Sum256(append(b, 0)))
	if _, err := s.Start(context.Background()); !errors.Is(err, ErrOther) {
		t.Errorf("another program in its place: %v", err)
	}
	s.Sum = fmt.Sprintf("%x", sha256.Sum256(b))
	begin(t, s).Stop()
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	t.Setenv("STANDIN", "silent")
	if _, err := studio(t).Start(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

func TestWhatElseItSaysIsPassedOver(t *testing.T) {
	t.Setenv("STANDIN", "chatty")
	begin(t, studio(t))
}

func TestTheEndOfTheStudioIsNoticed(t *testing.T) {
	r := begin(t, studio(t))
	me := someone()
	get(t, me, r.First)
	get(t, me, r.Studio+"/fall")
	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("nobody noticed that it fell")
	}
	if _, err := r.Open("/"); err == nil {
		t.Error("it still answers")
	}
	r.Stop() // nothing to do, and no wait
}

func TestAStudioThatDoesNotListenIsEnded(t *testing.T) {
	t.Setenv("STANDIN", "deaf")
	r := begin(t, studio(t))
	var pids []int
	_, _, body := get(t, http.DefaultClient, r.Studio+"/pids")
	if err := json.Unmarshal([]byte(body), &pids); err != nil || len(pids) != 2 || pids[0] != r.PID() {
		t.Fatalf("%v %s", err, body)
	}
	start := time.Now()
	r.Stop()
	if took := time.Since(start); took < usualStop || took > usualStop+3*time.Second {
		t.Errorf("it was given %v", took)
	}
	if runtime.GOOS == "windows" { // elsewhere there is no fence, and nothing of this is used
		if code, _, _ := get(t, someone(), r.Site+"/"); code != 0 {
			t.Error("what it started stayed")
		}
	}
}

func TestOnlyAnAddressOfTheStudioIsOpened(t *testing.T) {
	r := &Running{Studio: "http://localhost:4100"}
	secret := strings.Repeat("a1-_", 11)
	for u, want := range map[string]bool{
		"http://localhost:4100/desk/" + secret: true, "http://localhost:4101/desk/" + secret: false,
		"http://localhost:4100/desk/": false, "http://localhost:4100/desk/short": false, "http://localhost:4100/desk/" + secret + "/x": false,
		"http://localhost:4100/desk/" + secret + "?to=x": false, "http://localhost:4100/other/" + secret: false, "": false,
		"http://localhost:4100/desk/" + strings.Repeat("a", 600): false,
	} {
		if r.opens(u) != want {
			t.Errorf("%q: %v", u, !want)
		}
	}
}

// The studio may have one kind of page opened in the browser, and what it
// says of that is no answer to a question.
func TestTheStudioMayHaveCloudflareOpenedAndNothingElse(t *testing.T) {
	for u, want := range map[string]bool{
		"https://dash.cloudflare.com/oauth2/auth?client_id=x": true,
		"http://dash.cloudflare.com/oauth2/auth":              false,
		"https://dash.cloudflare.com.evil.example/":           false,
		"https://dash.cloudflare.com@evil.example/":           false,
		"https://me@dash.cloudflare.com/":                     false,
		"https://dash.cloudflare.com:444/":                    false,
		"file:///C:/Windows/System32/calc.exe":                false,
		"calc.exe":                                            false,
	} {
		if mayBrowse(u) != want {
			t.Errorf("%s: %v", u, !want)
		}
	}
	opened := make(chan string, 4)
	r := &Running{lines: make(chan answer, 4), browse: func(u string) { opened <- u }}
	r.listen(strings.NewReader(`{"browse":"calc.exe"}` + "\n" + `{"browse":"https://dash.cloudflare.com/a"}` + "\n" + `{"open":"x"}` + "\n"))
	if got := <-opened; got != "https://dash.cloudflare.com/a" {
		t.Errorf("opened %q", got)
	}
	if a := <-r.lines; a.Open != "x" || len(r.lines) != 0 || len(opened) != 0 {
		t.Errorf("%+v, and %d more lines", a, len(r.lines))
	}
}
