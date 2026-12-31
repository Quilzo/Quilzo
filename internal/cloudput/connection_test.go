// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func client(t *testing.T, k *Keeper) *Cloudflare {
	t.Helper()
	c, _, err := k.Client(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAKeyIsRenewedWhenItIsDue(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	clock.on(54 * time.Minute)
	if c := client(t, k); c.token != "access-key-1" {
		t.Fatal(c.token)
	}
	clock.on(2 * time.Minute) // four are left
	c := client(t, k)
	if h, err := k.read(); err != nil || c.token != "access-key-2" || h.Access != c.token || h.Refresh != "refresh-key-2" {
		t.Fatal(err)
	}
	client(t, k)
	clock.on(9 * time.Hour) // the lid was closed for the night
	if c := client(t, k); c.token != "access-key-3" {
		t.Fatal(c.token)
	}
	clock.on(-24 * time.Hour) // the clock was wrong, and is set right
	if c := client(t, k); c.token != "access-key-4" {
		t.Fatal(c.token)
	}
	if c := client(t, k); c.token != "access-key-4" {
		t.Fatal(c.token)
	}
	if _, renewals, _ := b.counts(); renewals != 3 {
		t.Fatal(renewals)
	}
	// One that is short, or whose end is not said, is not renewed for ever.
	b.lasts = "120"
	clock.on(2 * time.Hour)
	client(t, k)
	client(t, k)
	b.lasts = nil
	clock.on(2 * time.Hour)
	client(t, k)
	client(t, k)
	if _, renewals, _ := b.counts(); renewals != 5 {
		t.Fatal(renewals)
	}
}

func TestManyWhoAskMakeOneRenewal(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	clock.on(2 * time.Hour)
	// Two programs share the file.
	both := []*Keeper{k, b.keeper(k.file, clock)}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			c, _, err := both[i%2].Client(t.Context())
			if err != nil {
				t.Error(err)
				return
			}
			if c.token != "access-key-2" {
				t.Error(c.token)
			}
			if _, err := c.Accounts(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	// Beside signing in, only what each of them did with it.
	if _, renewals, asked := b.counts(); renewals != 1 || asked != 1+40 {
		t.Fatal(renewals, asked)
	}
}

func TestARenewalGoesOnWhenItsAskerLeaves(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	clock.on(2 * time.Hour)
	at, on := make(chan bool), make(chan bool)
	b.hook = func(*http.Request) { at <- true; <-on }
	ctx, stop := context.WithCancel(t.Context())
	left := make(chan error)
	go func() { _, _, err := k.Client(ctx); left <- err }()
	<-at
	stop()
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(on)
	go func() {
		for range at {
		}
	}()
	if c := client(t, k); c.token != "access-key-2" {
		t.Fatal(c.token)
	}
	if _, renewals, _ := b.counts(); renewals != 1 {
		t.Fatal(renewals)
	}
}

func TestTheNewKeyIsOnTheDiskBeforeItIsUsed(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	clock.on(2 * time.Hour)
	used := false
	b.hook = func(r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer access-key-2" {
			used = true
			if h, err := b.keeper(k.file, clock).read(); err != nil || h.Access != "access-key-2" || h.Refresh != "refresh-key-2" {
				t.Error("it is used, and is not on the disk", err)
			}
		}
	}
	if _, err := client(t, k).Accounts(t.Context()); err != nil || !used {
		t.Fatal(err, used)
	}
	// The program ended here. The next one goes on with what is on the disk.
	if c := client(t, b.keeper(k.file, clock)); c.token != "access-key-2" {
		t.Fatal(c.token)
	}
	if _, renewals, _ := b.counts(); renewals != 1 {
		t.Fatal(renewals)
	}
}

// full is a lock on a computer whose disk is full for a while.
type full struct {
	Locker
	times int
}

func (f *full) Seal(plain []byte) ([]byte, error) {
	if f.times--; f.times >= 0 {
		return nil, errors.New("no space left on device")
	}
	return f.Locker.Seal(plain)
}

func TestTheDiskDoesNotTakeTheNewKey(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	clock.on(2 * time.Hour)
	lock := k.lock
	k.lock = &full{lock, 2}
	for range 2 {
		if _, _, err := k.Client(t.Context()); err == nil || !strings.Contains(err.Error(), "disk is full") {
			t.Fatal(err)
		}
	}
	// It is not lost: it is written down as soon as there is room.
	if c := client(t, k); c.token != "access-key-2" {
		t.Fatal(c.token)
	}
	if _, renewals, _ := b.counts(); renewals != 1 {
		t.Fatal(renewals)
	}
	// Disconnected instead, Cloudflare is told of the one that counts.
	clock.on(2 * time.Hour)
	k.lock = &full{lock, 1}
	if _, _, err := k.Client(t.Context()); err == nil {
		t.Fatal("it was written")
	}
	if err := k.Disconnect(t.Context()); err != nil || !slices.Equal(b.revoked, []string{"refresh-key-3"}) {
		t.Fatal(err, b.revoked)
	}
}

func TestTheAnswerToARenewalIsLost(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	// Cloudflare takes the key before once more.
	b.kind, b.lost = true, 1
	clock.on(2 * time.Hour)
	if c := client(t, k); c.token != "access-key-3" {
		t.Fatal(c.token)
	}
	// It does not.
	b.kind, b.lost = false, 1
	clock.on(2 * time.Hour)
	if _, _, err := k.Client(t.Context()); err != ErrAgain {
		t.Fatal(err)
	}
	_, renewals, asked := b.counts()
	for _, k := range []*Keeper{k, b.keeper(k.file, clock)} {
		c, ok := k.Now()
		if ok || c.Account != acct || c.Name != "Asha's shop" {
			t.Fatal(c, ok)
		}
		if _, _, err := k.Client(t.Context()); err != ErrAgain {
			t.Fatal(err)
		}
	}
	if _, r, a := b.counts(); r != renewals || a != asked {
		t.Error("Cloudflare is asked with keys that are spent")
	}
	if err := k.Disconnect(t.Context()); err != nil || len(b.revoked) != 0 {
		t.Fatal(err, b.revoked)
	}
	if c, ok := k.Now(); ok || c != (Connection{}) {
		t.Fatal(c)
	}
	b.connected(k)
	client(t, k)
}

func TestNoLineIsNoReasonToForget(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	clock.on(2 * time.Hour)
	b.down = true
	_, _, err := k.Client(t.Context())
	if err == nil || errors.Is(err, ErrAgain) || err.Error() != "Cloudflare was not reached. Look whether this computer is online, and try again" {
		t.Fatal(err)
	}
	if _, ok := k.Now(); !ok {
		t.Fatal("forgotten")
	}
	b.down = false
	client(t, k)
}

func TestAKeyThatIsRefusedBeforeItsTime(t *testing.T) {
	b, k, _ := newBank(t)
	b.connected(k)
	c := client(t, k)
	b.mu.Lock()
	b.access = map[string]bool{}
	b.mu.Unlock()
	if _, err := c.Accounts(t.Context()); err == nil {
		t.Fatal("the bank is asleep")
	}
	if c := client(t, k); c.token != "access-key-2" {
		t.Fatal(c.token)
	}
}

func TestATokenIsPastedOnce(t *testing.T) {
	b, k, clock := newBank(t)
	for _, bad := range []string{"", "   ", "short", "Bearer " + pasted, pasted + "\n" + pasted, pasted + "ü", strings.Repeat("a", 257), `{"token":"` + pasted + `"}`} {
		if _, err := k.UseToken(t.Context(), bad); err == nil || strings.Contains(err.Error(), pasted) || strings.Contains(err.Error(), "short") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, _, asked := b.counts(); asked != 0 {
		t.Error("Cloudflare was asked about what is no token")
	}
	b.echo = true
	other := strings.Replace(pasted, "Abc", "Xyz", 1)
	if _, err := k.UseToken(t.Context(), other); err == nil || strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), other) ||
		!strings.Contains(err.Error(), "does not accept this token") {
		t.Fatalf("%v", err)
	}
	if _, ok := k.Now(); ok {
		t.Fatal("a token was kept that Cloudflare does not take")
	}
	c, err := k.UseToken(t.Context(), "\n  "+pasted+" \r\n")
	want := Connection{Account: acct, Name: "Asha's shop", How: ByToken, Since: clock.now()}
	if err != nil || c != want {
		t.Fatal(c, err)
	}
	_, _, before := b.counts()
	client(t, k)
	client(t, k)
	if _, _, asked := b.counts(); asked != before {
		t.Error("asked again at once")
	}
	clock.on(time.Hour)
	if c := client(t, k); c.token != pasted {
		t.Fatal(c.token)
	}
	// It ended at Cloudflare, and is made good again there.
	b.mu.Lock()
	b.tokens = nil
	b.mu.Unlock()
	clock.on(time.Hour)
	for range 2 {
		if _, _, err := k.Client(t.Context()); err != ErrAgain {
			t.Fatal(err)
		}
		if c, ok := k.Now(); ok || c != want {
			t.Fatal(c, ok)
		}
	}
	if _, _, err := b.keeper(k.file, clock).Client(t.Context()); err != ErrAgain {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.tokens = map[string]bool{pasted: true}
	b.mu.Unlock()
	client(t, k)
	if c, ok := k.Now(); !ok || c != want {
		t.Fatal(c, ok)
	}
	// Refused in the middle of something, it is asked about before the next.
	cf := client(t, k)
	b.mu.Lock()
	b.tokens = nil
	b.mu.Unlock()
	_, _ = cf.Accounts(t.Context())
	if _, _, err := k.Client(t.Context()); err != ErrAgain {
		t.Fatal(err)
	}
	// It is the person's, and stays theirs at Cloudflare.
	if err := k.Disconnect(t.Context()); err != nil || len(b.revoked) != 0 {
		t.Fatal(err, b.revoked)
	}
	if _, _, err := k.Client(t.Context()); err != ErrNone {
		t.Fatal(err)
	}
}

func TestDisconnecting(t *testing.T) {
	b, k, clock := newBank(t)
	if err := k.Disconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	gone := func(k *Keeper) {
		t.Helper()
		if _, err := os.Stat(k.file); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the file is still there", err)
		}
		if _, _, err := k.Client(t.Context()); err != ErrNone {
			t.Fatal(err)
		}
	}
	b.connected(k)
	if err := k.Disconnect(t.Context()); err != nil || !slices.Equal(b.revoked, []string{"refresh-key-1"}) {
		t.Fatal(err, b.revoked)
	}
	gone(k)

	b.connected(k)
	b.down = true
	if err := k.Disconnect(t.Context()); !errors.Is(err, ErrNotTold) || err.Error() != ErrNotTold.Error() {
		t.Fatal(err)
	}
	gone(k)
	b.down = false
	b.connected(k)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := k.Disconnect(ctx); !errors.Is(err, ErrNotTold) {
		t.Fatal(err)
	}
	gone(k)

	// In the middle of a renewal: what it is given is ended too, and it does
	// not bring the connection back.
	b.revoked = nil
	b.connected(k)
	clock.on(2 * time.Hour)
	at, on := make(chan bool), make(chan bool)
	var once sync.Once
	b.hook = func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			once.Do(func() { at <- true; <-on })
		}
	}
	back := make(chan error)
	go func() { _, _, err := k.Client(t.Context()); back <- err }()
	<-at
	short, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	_ = k.Disconnect(short)
	b.mu.Lock()
	b.refresh = "refresh-key-" + fmt.Sprint(b.n) // Cloudflare heard of the renewal first
	b.mu.Unlock()
	on <- true
	if err := <-back; err != ErrNone {
		t.Fatal(err)
	}
	gone(k)
	if last := "refresh-key-" + fmt.Sprint(b.n); !slices.Contains(b.revoked, last) {
		t.Error(b.revoked, "without", last)
	}
}

// foreign is the lock of another computer.
type foreign struct{ Locker }

func (foreign) Open([]byte) ([]byte, error) { return nil, errors.New("sealed elsewhere") }

func TestAFileThatDoesNotOpen(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	kept, err := os.ReadFile(k.file)
	if err != nil {
		t.Fatal(err)
	}
	sealed := func(s string) []byte {
		out, err := k.lock.Seal([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte(fileHead), out...)
	}
	flipped := bytes.Clone(kept)
	flipped[len(flipped)-1] ^= 1
	for name, c := range map[string]struct {
		file []byte
		says string
	}{
		"empty":        {nil, "damaged"},
		"head only":    {[]byte(fileHead), "another computer"},
		"cut short":    {kept[:len(kept)/2], "another computer"},
		"changed":      {flipped, "another computer"},
		"something":    {[]byte("hello"), "damaged"},
		"newer":        {[]byte("quilzo cloudflare 2\nwhatever"), "newer Quilzo"},
		"huge":         {append(bytes.Clone(kept), make([]byte, 1<<20)...), "damaged"},
		"no json":      {sealed("hello"), "damaged"},
		"no account":   {sealed(`{"how":"token","access":"` + pasted + `"}`), "damaged"},
		"bad key":      {sealed(`{"account":"` + acct + `","how":"signin","access":"a\nb","refresh":"r","client":"c"}`), "damaged"},
		"unknown kind": {sealed(`{"account":"` + acct + `","how":"magic","access":"a","refresh":"r","client":"c"}`), "damaged"},
	} {
		if err := os.WriteFile(k.file, c.file, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := k.Now(); ok {
			t.Error(name, "counts as connected")
		}
		_, _, err := k.Client(t.Context())
		if !errors.Is(err, ErrAgain) || !strings.Contains(err.Error(), c.says) || !strings.HasSuffix(err.Error(), ". Connect again") {
			t.Errorf("%s: %v", name, err)
		}
		if now, _ := os.ReadFile(k.file); !bytes.Equal(now, c.file) {
			t.Error(name, "was changed by looking at it")
		}
	}
	// Copied to another computer, whose key is another.
	if err := os.WriteFile(k.file, kept, 0o600); err != nil {
		t.Fatal(err)
	}
	away := b.keeper(k.file, clock)
	away.lock = foreign{k.lock}
	if _, _, err := away.Client(t.Context()); !errors.Is(err, ErrAgain) || !strings.Contains(err.Error(), "another computer") {
		t.Fatal(err)
	}
	if err := away.Disconnect(t.Context()); !errors.Is(err, ErrNotTold) {
		t.Fatal(err)
	}
	// Connecting puts a good one in its place.
	if err := os.WriteFile(k.file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.connected(k)
	client(t, k)
}

func TestAFileThatCannotBeWritten(t *testing.T) {
	b, k, _ := newBank(t)
	if err := os.WriteFile(filepath.Dir(k.file), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := k.UseToken(t.Context(), pasted); err == nil {
		t.Fatal("kept in a file")
	}
	s := begin(t, k)
	if p := b.yes(s); !strings.Contains(p, "Not connected.") {
		t.Error(p)
	}
	if _, err := s.Wait(t.Context()); err == nil {
		t.Fatal("kept in a file")
	}
}

// Nothing that holds a key shows it, however it is printed.
func TestNoKeyIsEverPrinted(t *testing.T) {
	b, k, clock := newBank(t)
	b.connected(k)
	s := begin(t, k)
	c := client(t, k)
	h, err := k.read()
	if err != nil {
		t.Fatal(err)
	}
	clock.on(2 * time.Hour)
	b.lost = 1
	_, _, lost := k.Client(t.Context())
	k.owe(&owed{it: h, from: h.Refresh})
	k.choice = &choice{it: h}
	k.mending = &mending{it: h}
	k.hear(h.Access, good)
	secrets := append(b.secrets, s.state, s.verifier)
	var log bytes.Buffer
	text, js := slog.New(slog.NewTextHandler(&log, nil)), slog.New(slog.NewJSONHandler(&log, nil))
	for _, it := range []any{k, s, c, *c, h, &h, grant{access: h.Access, refresh: h.Refresh}, *k.owed, *k.choice, k.heard, k.owed,
		c.Client, c.Client.Transport, lost, struct {
			K *Keeper
			S *SignIn
			C Cloudflare
		}{k, s, *c}} {
		var out strings.Builder
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d", "%T"} {
			fmt.Fprintf(&out, verb+"\n", it)
		}
		log.Reset()
		text.Info("it", "is", it)
		js.Info("it", "is", it)
		out.WriteString(log.String())
		switch it.(type) {
		case held, *held: // made to be written, sealed
		default:
			j, err := json.Marshal(it)
			fmt.Fprintf(&out, "%s %v", j, err)
		}
		for _, x := range secrets {
			for _, x := range []string{x, fmt.Sprintf("%x", x)} {
				if strings.Contains(out.String(), x) {
					t.Errorf("%T shows %s", it, x)
				}
			}
		}
	}
	k.mending = nil
	if len(secrets) < 4 || k.String() != k.GoString() || c.LogValue().String() != veil {
		t.Error("this test looks for nothing")
	}
}
