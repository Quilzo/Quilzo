// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/enrol"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/schedule"
)

func TestTheOwnersPartMakesItselfReadyOnceAndChangesNothingAfter(t *testing.T) {
	w = out.New(false)
	dir := t.TempDir()
	root, templates := filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")
	at := hostedAt{Admin: "https://admin.example.com", Site: "https://example.com", Begin: enrol.NewSecret()}
	link, err := prepareHosted(root, templates, at)
	if err != nil {
		t.Fatal(err)
	}
	if link != "" {
		t.Error("a link whoever set it up already holds was said again")
	}
	l, err := enrolStore(root).Peek(at.Begin, time.Now())
	if err != nil || l.Principal == "" {
		t.Fatalf("the link does not open: %+v %v", l, err)
	}
	c, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"admin.base_url": at.Admin, "site.base_url": at.Site,
		"admin.behind_tls_proxy": "true", "site.trusted_proxy": "false", "admin.trusted_proxy": "false"} {
		if c.Raw(k) != want {
			t.Errorf("%s is %q, not %q", k, c.Raw(k), want)
		}
	}
	// The public part cannot make these.
	for _, f := range []string{newsletterKeyPath(root), formStampKeyPath(root), provenanceKeyPath(root), auditKeyPath(root)} {
		if !fileExists(f) {
			t.Errorf("%s was not made", f)
		}
	}

	// The owner moves the site to a name of their own, and it starts again.
	if err := c.Set("site.base_url", "https://their.example", "", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	before := len(whatWasLogged(t, root))
	if _, err := prepareHosted(root, templates, at); err != nil {
		t.Fatal(err)
	}
	if c, _ = loadConfig(root); c.Raw("site.base_url") != "https://their.example" {
		t.Errorf("a start put the address back to %q", c.Raw("site.base_url"))
	}
	if again := whatWasLogged(t, root)[before:]; strings.Join(again, " ") != "enrol.issued" {
		t.Errorf("a second start did: %v", again)
	}
}

// An owner whose passkey is lost sets a new secret where Quilzo runs, and gets
// one link by it. The old one never opens again, however often it starts.
func TestALostPasskeyIsReplacedByWhoeverHoldsTheAccount(t *testing.T) {
	w = out.New(false)
	dir := t.TempDir()
	root, templates := filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")
	at := hostedAt{Admin: "https://a.example", Begin: enrol.NewSecret()}
	if _, err := prepareHosted(root, templates, at); err != nil {
		t.Fatal(err)
	}
	l, err := enrolStore(root).Take(at.Begin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(passkeysPath(root), map[string]any{"credentials": []map[string]any{{"principal": l.Principal, "id": "AAAA"}}}); err != nil {
		t.Fatal(err)
	}
	if !enteredBefore(root) {
		t.Fatal("the test did not sign anybody in")
	}
	opens := func(secret string) bool { _, err := enrolStore(root).Peek(secret, time.Now()); return err == nil }
	for range 2 {
		if _, err := prepareHosted(root, templates, at); err != nil || opens(at.Begin) {
			t.Fatalf("a used link opens again after a start: %v", err)
		}
	}
	first := at.Begin
	at.Begin = enrol.NewSecret()
	if _, err := prepareHosted(root, templates, at); err != nil || !opens(at.Begin) {
		t.Fatalf("a new secret gave no link: %v", err)
	}
	if got, err := enrolStore(root).Take(at.Begin, time.Now()); err != nil || got.Principal != l.Principal {
		t.Errorf("it is for %q, not %q: %v", got.Principal, l.Principal, err)
	}
	if _, err := prepareHosted(root, templates, at); err != nil || opens(at.Begin) {
		t.Errorf("it opened twice: %v", err)
	}
	// A release that is put back comes with the secret of its day, and none that
	// was ever used is a way in again.
	last := at.Begin
	for _, old := range []string{first, last} {
		at.Begin = old
		if _, err := prepareHosted(root, templates, at); err != nil || opens(old) {
			t.Errorf("one that was used opens again: %v", err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, begunFile)); string(b) != fmt.Sprintf("%x", sha256.Sum256([]byte(first))) {
		t.Error("the release before would not know its own secret")
	}
	at.Begin = "guess-me"
	if _, err := prepareHosted(root, templates, at); err == nil {
		t.Error("a secret anybody could guess was taken")
	}
}

func TestWithoutASecretTheFirstLinkIsSaid(t *testing.T) {
	w = out.New(false)
	dir := t.TempDir()
	root := filepath.Join(dir, ".quilzo")
	link, err := prepareHosted(root, filepath.Join(dir, "templates"), hostedAt{Admin: "https://a.example"})
	if err != nil || !strings.HasPrefix(link, "https://a.example/enrol/"+enrol.Prefix) {
		t.Errorf("%q %v", link, err)
	}
	if _, err := prepareHosted(root, filepath.Join(dir, "templates"), hostedAt{Begin: "guess-me"}); err == nil {
		t.Error("a secret anybody could guess was taken")
	}
}

func TestWhatIsDueNextIsTheSoonestAndNeverWhatHasPassed(t *testing.T) {
	w = out.New(false)
	root := t.TempDir()
	if _, err := makeStore(root); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	if _, ok, err := nextDue(root, now); ok || err != nil {
		t.Fatalf("nothing is due: %v %v", ok, err)
	}
	if err := os.MkdirAll(agentsDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	fired := func(at ...time.Duration) {
		st := triggerState{Fired: map[string]*triggerFired{}}
		for i, d := range at {
			st.Fired[string(rune('a'+i))] = &triggerFired{Next: now.Add(d)}
		}
		if err := saveJSON(triggerStatePath(root), st); err != nil {
			t.Fatal(err)
		}
	}
	fired(-time.Hour, 3*time.Hour)
	if at, ok, err := nextDue(root, now); !ok || err != nil || !at.Equal(now.Add(3*time.Hour)) {
		t.Fatalf("%v %v %v", at, ok, err)
	}
	if err := saveJSON(schedulePath(root), &schedule.Schedule{Entries: []schedule.Entry{
		{Commit: "a", At: now.Add(2 * time.Hour).Unix()}, {Commit: "b", At: now.Add(time.Minute).Unix(), Done: true}}}); err != nil {
		t.Fatal(err)
	}
	if at, ok, _ := nextDue(root, now); !ok || !at.Equal(now.Add(2*time.Hour)) {
		t.Errorf("%v %v", at, ok)
	}
}

// The office starts beside a public part that is still the release before, and
// is refused a folder that one does not know: everything else is made, and the
// owner gets in.
func TestTheOfficeStartsBeforeTheSiteIsUpdated(t *testing.T) {
	if os.Geteuid() == 0 || !modesSayWho {
		t.Skip("a folder's mode does not bind this account")
	}
	dir := t.TempDir()
	root, templates := filepath.Join(dir, "store"), filepath.Join(dir, "templates")
	at := hostedAt{Admin: "https://a.example", Site: "https://s.example", Begin: enrol.NewSecret()}
	if _, err := prepareHosted(root, templates, at); err != nil {
		t.Fatal(err)
	}
	// Of two that are gone, the first is where nothing may be made.
	shut, free := siteEvents(root).Dir, chatActDir(root)
	if dirs, _ := siteWritable(root); slices.Index(dirs, shut) > slices.Index(dirs, free) {
		t.Fatal("the one that may be made comes first, and this tells nothing")
	}
	for _, d := range []string{shut, free} {
		if err := os.RemoveAll(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Dir(shut), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(shut), 0o700) })
	if _, err := prepareSite(root, true); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("whoever runs --prepare is not told: %v", err)
	}
	if _, err := prepareHosted(root, templates, at); err != nil {
		t.Errorf("the office does not start: %v", err)
	}
	if _, err := os.Stat(free); err != nil {
		t.Errorf("one refused keeps the others from being made: %v", err)
	}
}
