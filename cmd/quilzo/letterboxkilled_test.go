// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/letterbox"
)

// A look in a program of its own, which a test ends whenever it likes, with
// the letterbox in the test.

const (
	lookRootEnv = "QUILZO_TEST_LOOK"
	lookKeysEnv = "QUILZO_TEST_LOOK_KEYS"
	lookSkyEnv  = "QUILZO_TEST_LOOK_SKY"
)

// toTheTest sends what is asked to the letterbox of the test.
type toTheTest struct{ at string }

func (e toTheTest) RoundTrip(r *http.Request) (*http.Response, error) {
	to, err := http.NewRequestWithContext(r.Context(), r.Method, e.at+r.URL.Path, r.Body)
	if err != nil {
		return nil, err
	}
	to.Header = r.Header.Clone()
	to.Header.Set("X-For", r.URL.Host)
	return http.DefaultTransport.RoundTrip(to)
}

// asServer is the address at which another program finds what this test has in
// the place of Cloudflare (toTheTest).
func asServer(t *testing.T, sky http.RoundTripper) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Scheme, r.URL.Host = "https", r.Header.Get("X-For")
		resp, err := sky.RoundTrip(r)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		defer resp.Body.Close()
		maps.Copy(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// looksHere is the other program: it looks, and says what came.
func looksHere(t *testing.T) bool {
	root := os.Getenv(lookRootEnv)
	if root == "" {
		return false
	}
	cloudKeyFile = func() (string, error) { return filepath.Join(os.Getenv(lookKeysEnv), "cloudflare.key"), nil }
	boxHTTP = &http.Client{Transport: toTheTest{os.Getenv(lookSkyEnv)}}
	letterbox.Waits.Open = 0
	held := mostHeld()
	got, err := fetchLetters(t.Context(), root)
	fmt.Printf("came %d %d %d %v\n", got.Messages, got.Bookings, held()>>20, err)
	if err != nil {
		os.Exit(1)
	}
	return true
}

// mostHeld watches how much memory this program has, as Go counts it against
// the limit of the studio, and answers with the most it was.
func mostHeld() func() uint64 {
	now := func() uint64 {
		s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		metrics.Read(s)
		return s[0].Value.Uint64() - s[1].Value.Uint64()
	}
	stop, most := make(chan struct{}), make(chan uint64)
	go func() {
		peak := now()
		for {
			select {
			case <-stop:
				most <- peak
				return
			case <-time.After(5 * time.Millisecond):
				peak = max(peak, now())
			}
		}
	}()
	return func() uint64 { close(stop); return <-most }
}

// another is that program, ready to start, with the test that began it.
func (s *boxShop) another(t *testing.T) *exec.Cmd {
	t.Helper()
	sky := asServer(t, s)
	at, err := cloudKeyFile()
	s.is(err)
	c := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	c.Env = append(os.Environ(), lookRootEnv+"="+s.root, lookKeysEnv+"="+filepath.Dir(at), lookSkyEnv+"="+sky)
	return c
}

// A program that is ended in the middle of a look, at any moment of it, loses
// nothing, has nothing twice, and leaves no lock behind.
func TestALookWhoseProgramIsEndedLosesNothing(t *testing.T) {
	if looksHere(t) {
		return
	}
	s := openBoxShop(t)
	s.look()
	want := 0
	begun := s.another(t)
	start := time.Now()
	if out, err := begun.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	whole := time.Since(start) // of a program that starts, looks and ends
	for i := range 24 {
		for range 6 {
			s.writes(fmt.Sprint("number ", want))
			want++
		}
		s.books(tenIn(3+i), "Ben")
		c := s.another(t)
		s.is(c.Start())
		time.Sleep(whole/3 + time.Duration(i)*whole/36)
		_ = c.Process.Kill()
		_ = c.Wait()
		s.hasAllUpTo(s.state().Since)
	}
	s.look()
	said := map[string]int{}
	for _, x := range s.messages() {
		said[x.Values["message"]]++
	}
	for i := range want {
		if said[fmt.Sprint("number ", i)] != 1 {
			t.Errorf("number %d is here %d times", i, said[fmt.Sprint("number ", i)])
		}
	}
	list, err := s.book().List(time.Now(), time.Now().AddDate(0, 0, 60))
	if err != nil || len(list) != 24 {
		t.Errorf("%d bookings of 24: %v", len(list), err)
	}
}

// Two programs at once: one waits for the other.
func TestTwoProgramsThatLookTakeTurns(t *testing.T) {
	if looksHere(t) {
		return
	}
	s := openBoxShop(t)
	s.look()
	for i := range 30 {
		s.writes(fmt.Sprint("number ", i))
	}
	var two []*exec.Cmd
	var said []*strings.Builder
	for range 2 {
		c, out := s.another(t), &strings.Builder{}
		c.Stdout, c.Stderr = out, out
		s.is(c.Start())
		two, said = append(two, c), append(said, out)
	}
	sum := 0
	for i, c := range two {
		if err := c.Wait(); err != nil {
			t.Errorf("%v\n%s", err, said[i])
		}
		n := 0
		_, _ = fmt.Sscanf(said[i].String(), "came %d", &n)
		sum += n
	}
	if sum != 30 || len(s.messages()) != 30 {
		t.Errorf("%d came, and %d are here", sum, len(s.messages()))
	}
}

// Seven thousand messages, as many as may come while a computer is off for
// months, come with the memory the studio has.
func TestSevenThousandMessagesTakeLittleMemory(t *testing.T) {
	if looksHere(t) {
		return
	}
	s := openBoxShop(t)
	s.look()
	const many, limit = 7000, 96
	values := map[string]string{"name": "Maya", "message": strings.Repeat("a word or two ", 60)}
	day := time.Now()
	for i := range many {
		if i%900 == 0 { // as many as are taken in a day
			day = day.Add(-24 * time.Hour)
			s.sky.Now = func() time.Time { return day }
		}
		if _, said := s.who.Write("contact", s.ver, values); !said.OK {
			t.Fatalf("number %d: %+v", i, said)
		}
	}
	s.sky.Now = nil
	c := s.another(t)
	c.Env = append(c.Env, fmt.Sprintf("GOMEMLIMIT=%dMiB", limit))
	out, err := c.CombinedOutput()
	came, booked, held := 0, 0, 0
	if _, serr := fmt.Sscanf(string(out), "came %d %d %d", &came, &booked, &held); err != nil || serr != nil || came != many {
		t.Fatalf("%v %v\n%s", err, serr, out)
	}
	t.Logf("%d messages with %d MB at most", came, held)
	if held >= limit {
		t.Errorf("that is over the %d MB of the studio", limit)
	}
}
