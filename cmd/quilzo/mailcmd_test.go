// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/mail"
)

// lettersSent catches what would have gone to a mail server, as "through|to|subject|body".
func lettersSent(t *testing.T, refuse error) func() []string {
	t.Helper()
	var mu sync.Mutex
	var sent []string
	old := deliverMail
	deliverMail = func(m *mail.Mailer, l mail.Message) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, strings.Join([]string{m.Host, l.To, l.Subject, l.Body}, "|"))
		return refuse
	}
	t.Cleanup(func() { finishBackground(10 * time.Second); deliverMail = old })
	return func() []string {
		finishBackground(10 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), sent...)
	}
}

func mailStore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if _, err := makeStore(root); err != nil {
		t.Fatal(err)
	}
	return root
}

var mailOwner = sessionCaller(jobOwner)

var goodMail = admin.MailAsk{Host: "smtp.example.org", Port: 587, From: "Hello@Example.org", Username: "shop", Password: "one two  three "}

func TestAMailServerIsGivenTriedAndForgotten(t *testing.T) {
	root, by := mailStore(t), mailOwner
	sent := lettersSent(t, nil)
	if now := mailNow(root); now.On || now.Problem != "" || now.Ports[0] != 587 {
		t.Fatalf("before any: %+v", now)
	}
	if err := testMail(root, "ann@example.org", by); !errors.Is(err, errNoMail) {
		t.Errorf("a test with no server: %v", err)
	}
	if err := setMail(root, goodMail, by); err != nil {
		t.Fatal(err)
	}
	m, err := loadMailer(root)
	if err != nil || m.Host != "smtp.example.org:587" || m.From != "hello@example.org" || m.Password != goodMail.Password {
		t.Fatalf("kept as %+v, %v", m, err)
	}
	// Windows keeps a folder to its owner another way, and says nothing here.
	if fi, err := os.Stat(mailConfigPath(root)); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("others on this machine may read the password: %v %v", fi.Mode(), err)
	}
	now := mailNow(root)
	if b, _ := json.Marshal(now); !now.On || !now.Password || strings.Contains(string(b), "three") {
		t.Errorf("what is shown: %s", b)
	}
	if err := testMail(root, " Ann@Example.org ", by); err != nil {
		t.Fatal(err)
	}
	if got := sent(); len(got) != 1 || !strings.HasPrefix(got[0], "smtp.example.org:587|ann@example.org|A test") {
		t.Errorf("sent %q", got)
	}
	if err := stopMail(root, by); err != nil {
		t.Fatal(err)
	}
	if now := mailNow(root); now.On || now.Host != "" || now.Password {
		t.Errorf("after turning it off: %+v", now)
	}
}

// The password is only ever sent to the server it was given for: one who may
// change the server and never saw the password cannot have it sent to them.
func TestAKeptPasswordStaysWithItsServer(t *testing.T) {
	root, by := mailStore(t), mailOwner
	if err := setMail(root, goodMail, by); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*admin.MailAsk){
		"another server": func(a *admin.MailAsk) { a.Host = "smtp.elsewhere.example" },
		"another port":   func(a *admin.MailAsk) { a.Port = 2525 },
		"another name":   func(a *admin.MailAsk) { a.Username = "other" },
	} {
		ask := goodMail
		ask.Password = ""
		change(&ask)
		if err := setMail(root, ask, by); err == nil || !strings.Contains(err.Error(), "give the password") {
			t.Errorf("%s: %v", name, err)
		}
	}
	ask := goodMail
	ask.Password, ask.From = "", "orders@example.org"
	if err := setMail(root, ask, by); err != nil {
		t.Fatal(err)
	}
	if m, _ := loadMailer(root); m.Password != goodMail.Password || m.From != "orders@example.org" {
		t.Errorf("another sender lost the password: %+v", m)
	}
}

func TestAMailServerThatIsNotOneIsRefused(t *testing.T) {
	root, by := mailStore(t), mailOwner
	for name, change := range map[string]func(*admin.MailAsk){
		"no server":           func(a *admin.MailAsk) { a.Host = "" },
		"an address":          func(a *admin.MailAsk) { a.Host = "https://smtp.example.org/" },
		"a port in the name":  func(a *admin.MailAsk) { a.Host = "smtp.example.org:25" },
		"a line break":        func(a *admin.MailAsk) { a.Host = "smtp.example.org\nQUIT" },
		"no port":             func(a *admin.MailAsk) { a.Port = 0 },
		"a port past the end": func(a *admin.MailAsk) { a.Port = 65536 },
		"no sender":           func(a *admin.MailAsk) { a.From = "" },
		"two senders":         func(a *admin.MailAsk) { a.From = "a@example.org, b@example.org" },
		"a break in the name": func(a *admin.MailAsk) { a.Username = "a\r\nb" },
		"a password alone":    func(a *admin.MailAsk) { a.Username = "" },
	} {
		ask := goodMail
		change(&ask)
		if err := setMail(root, ask, by); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := os.Stat(mailConfigPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something was kept: %v", err)
	}
}

// Every alert goes out by it, so the security contact hears that it changed,
// and by the way it went out before.
func TestTheSecurityContactHearsThatMailChanged(t *testing.T) {
	root, by := mailStore(t), mailOwner
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("security.contact", "mailto:watch@example.org", "", "test"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	sent := lettersSent(t, nil)
	if err := setMail(root, goodMail, by); err != nil {
		t.Fatal(err)
	}
	if err := setMail(root, goodMail, by); err != nil {
		t.Fatal(err)
	}
	if got := sent(); len(got) != 0 {
		t.Fatalf("nothing had changed, or nothing went out before, and it was said: %q", got)
	}
	other := goodMail
	other.Host = "smtp.elsewhere.example"
	if err := setMail(root, other, by); err != nil {
		t.Fatal(err)
	}
	if err := stopMail(root, by); err != nil {
		t.Fatal(err)
	}
	got := sent()
	if len(got) != 2 {
		t.Fatalf("told %d times: %q", len(got), got)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"smtp.example.org:587|watch@example.org|", "smtp.elsewhere.example:587|watch@example.org|", "owner turned mail off"} {
		if !strings.Contains(all, want) {
			t.Errorf("not told %q in %s", want, all)
		}
	}
}

func TestATestThatFailsSaysWhatTheServerSaid(t *testing.T) {
	root, by := mailStore(t), mailOwner
	if err := setMail(root, goodMail, by); err != nil {
		t.Fatal(err)
	}
	lettersSent(t, errors.New("535 the password is wrong"))
	err := testMail(root, "ann@example.org", by)
	if err == nil || !strings.Contains(err.Error(), "smtp.example.org:587") || !strings.Contains(err.Error(), "535 the password is wrong") {
		t.Errorf("said %v", err)
	}
	if err := testMail(root, "not an address", by); err == nil || !strings.Contains(err.Error(), "which address") {
		t.Errorf("said %v", err)
	}
}
