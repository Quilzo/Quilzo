// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cloudput"
)

func moved(t *testing.T, root string) {
	t.Helper()
	if err := saveOnline(root, onlineKept{Place: cloudput.Place{Name: "x", Admin: "https://x-office.example.workers.dev"},
		There: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// What was moved is worked on where it went: a copy that went on answering
// chatbots would do everything a visitor asked for twice.
func TestAMovedStoreStartsNothing(t *testing.T) {
	root := t.TempDir()
	if movedAway(root) {
		t.Fatal("a store that never moved is taken for one that did")
	}
	moved(t, root)
	if !movedAway(root) {
		t.Fatal("a store that moved is not")
	}
	q := chatActQueue(root)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	runChatActions(ctx, root, func(string) {})
	if q.Taking(time.Now()) {
		t.Error("the site is told somebody takes its chatbots' requests here")
	}
	if err := os.WriteFile(onlinePath(root), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !movedAway(root) {
		t.Error("a record that cannot be read lets both of them work")
	}
}

// What moves is the store as a backup has it and the key of the sealed
// credentials; what only this address can use, and a browser that was
// downloaded, stay.
func TestWhatMovesAndWhatStays(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{"config.json": `{"site.base_url":"http://localhost:8080","site.name":"Vale"}`,
		"passkeys.json": "{}", "tokens.json": "{}", "roles.json": "{}", "browser/chrome/big": "x", "browser/grants.json": "{}",
		credentialKeyFile: "k", onlineFile: "{}"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, _, err := movingFiles(root, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, strings.TrimPrefix(f.Path, cloudput.Store))
	}
	slices.Sort(got)
	want := []string{"config.json", credentialKeyFile, "roles.json"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%v moves, not %v", got, want)
	}
	srcs, err := backupSources(root, "")
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, s := range srcs {
		kept = append(kept, s.Path)
	}
	if slices.Contains(kept, "store/browser/chrome/big") || !slices.Contains(kept, "store/browser/grants.json") {
		t.Errorf("a backup holds %v", kept)
	}
}

// A site that gets a domain of its own stops saying the platform's address,
// and one somebody chose is left alone.
func TestTheGivenAddressGivesWay(t *testing.T) {
	for from, to := range map[string]string{"https://x.y.workers.dev": "https://example.com", "https://mine.example": "https://mine.example"} {
		root := t.TempDir()
		c, err := loadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Set("site.base_url", from, "x", "x"); err != nil {
			t.Fatal(err)
		}
		if err := saveConfig(root, c); err != nil {
			t.Fatal(err)
		}
		if err := hostedSettings(root, hostedAt{Site: "https://example.com", Admin: "https://x-office.y.workers.dev"}, resolveCaller(root, "")); err != nil {
			t.Fatal(err)
		}
		if c, _ := loadConfig(root); c.Raw("site.base_url") != to {
			t.Errorf("%s became %s", from, c.Raw("site.base_url"))
		}
	}
}
