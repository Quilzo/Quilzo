// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/enrol"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// A copy of everything opens in an empty folder with its key, as it was, but
// for who had signed in where it came from and the addresses it had there.
func TestACopyOfEverythingOpensElsewhere(t *testing.T) {
	root := demoStore(t)
	for k, v := range map[string]string{"admin.base_url": "https://office.example", "site.base_url": "https://vale.example"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"passkeys.json", "tokens.json", credentialKeyFile} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	templates := filepath.Join(filepath.Dir(root), "templates")
	if _, err := putStandardDesign(templates); err != nil {
		t.Fatal(err)
	}
	hooks := copyHooks(root, templates)
	key, err := hooks.Key()
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := hooks.Write(&got, "a word of my own", admin.Actor{Name: "dana"}); err == nil || got.Len() != 0 {
		t.Errorf("made with a key anybody guesses: %v", err)
	}
	if err := hooks.Write(&got, key, admin.Actor{Name: "dana"}); err != nil {
		t.Fatal(err)
	}
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if last := evs[len(evs)-1]; last.Action != "backup.download" || last.Outcome != audit.Success || strings.Contains(last.Detail["note"], key) {
		t.Errorf("the log: %+v", last)
	}

	dir := t.TempDir()
	file := filepath.Join(dir, hooks.Name(time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC)))
	if err := os.WriteFile(file, got.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	there, design := filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")
	typed := ""
	old := askLine
	askLine = func(string) (string, error) {
		if typed == "" {
			return "", errors.New("nobody")
		}
		return typed + "\n", nil
	}
	t.Cleanup(func() { askLine = old })
	t.Setenv(backupKeyEnv, "")
	other, _ := hooks.Key()
	for _, typed = range []string{"", "nonsense", other} {
		if err := openCopy(there, design, file); err == nil {
			t.Fatalf("it opens with %q", typed)
		}
		if ents, _ := os.ReadDir(dir); len(ents) != 1 {
			t.Errorf("a try that failed left %d things behind", len(ents)-1)
		}
	}
	typed = " " + key
	if err := openCopy(there, design, file); err != nil {
		t.Fatal(err)
	}
	a, _ := store.Open(root)
	b, err := store.Open(there)
	if err != nil {
		t.Fatal(err)
	}
	was, _ := site.PagesAt(a, site.RefDraft)
	is, _ := site.PagesAt(b, site.RefDraft)
	if len(was) == 0 || len(was) != len(is) {
		t.Errorf("%d pages became %d", len(was), len(is))
	}
	for _, f := range []string{"passkeys.json", "tokens.json", credentialKeyFile} {
		if _, err := os.Stat(filepath.Join(there, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s came along: %v", f, err)
		}
	}
	if _, err := os.Stat(design); err != nil {
		t.Errorf("the design did not come along: %v", err)
	}
	cfg, err := loadConfig(there)
	if err != nil || cfg.Raw("admin.base_url") != "" || cfg.Raw("site.base_url") != "" {
		t.Errorf("the addresses came along: %v", err)
	}
	if who, link, err := startingPerson(there, "", "127.0.0.1:8080", enrol.NewSecret()); err != nil || who == "" || !strings.Contains(link, "/enrol/") {
		t.Errorf("nobody is let in: %q %v", who, err)
	}
	if err := openCopy(there, design, file); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("a copy goes over what is there: %v", err)
	}
}

// It is opened where it is run, however that is typed; start goes to a folder
// of its own otherwise, where the file named is not.
func TestACopyIsOpenedWhereItIs(t *testing.T) {
	for line, want := range map[string]bool{"--from a.qzb": true, "-from=a.qzb": true, "--open=false --from a.qzb": true, "--name from": false, "": false} {
		if got := startsFromCopy(strings.Fields(line)); got != want {
			t.Errorf("%q: %v", line, got)
		}
	}
}
