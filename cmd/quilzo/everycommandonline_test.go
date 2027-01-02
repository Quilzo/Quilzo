// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
)

func init() {
	itsCloudflare = func() {
		if at := os.Getenv(lookSkyEnv); at != "" {
			boxHTTP = &http.Client{Transport: toTheTest{at}}
			boxClient = func() *http.Client { return boxHTTP }
		}
	}
}

// The commands of a web app that is online, with the internet there: they bring
// what people wrote, say that the letterbox answers, and change nothing that is
// online before its owner pressed Yes.
func TestTheCommandsOfAWebAppThatIsOnline(t *testing.T) {
	shop := theShop(t)
	s := shop.another(t, filepath.Join(t.TempDir(), "h"))
	s.env = []string{lookSkyEnv + "=" + asServer(t, s.sky)}
	online := func() string {
		var b strings.Builder
		for _, name := range slices.Sorted(maps.Keys(s.sky.Scripts)) {
			it := s.sky.Scripts[name]
			fmt.Fprintln(&b, name, it.Open, it.Live, len(it.Versions))
		}
		return fmt.Sprint(b.String(), len(s.sky.Files))
	}
	before := online()

	// Somebody writes, on the page as it is online.
	it := s.sky.Scripts["my-shop"]
	if it == nil || !it.Open {
		t.Fatal("the shop is not online")
	}
	form := reSentTo.FindStringSubmatch(string(s.sky.Files[it.Versions[it.Live]["/write/index.html"]]))
	if form == nil {
		t.Fatal("nobody can write there")
	}
	k, err := loadPages(s.root())
	if err != nil {
		t.Fatal(err)
	}
	// What counts visitors and makes links looks where people visit it, and not
	// on this computer.
	if at, counted := visitedAt(s.root()); !strings.HasPrefix(at, "https://my-shop.") || counted != analytics.Online(analyticsDir(s.root())) {
		t.Errorf("visitors come to %q and are counted in %q", at, counted)
	}
	was := cloudKeyFile
	t.Cleanup(func() { cloudKeyFile = was })
	for _, kv := range homeEnv(s.home) {
		name, v, _ := strings.Cut(kv, "=")
		t.Setenv(name, v)
	}
	keys, err := loadBoxKeys(s.root(), k.App)
	if err != nil {
		t.Fatal(err)
	}
	v := &pretend.Visitor{Sky: s.sky, At: "https://my-shop-letterbox." + s.sky.Home + ".workers.dev", Origin: "https://my-shop." + s.sky.Home + ".workers.dev", Keys: keys}
	if _, said := v.Write(form[1], form[2], map[string]string{"name": "Ram", "email": "ram@example.com", "message": "Is the red cup back?"}); !said.OK {
		t.Fatalf("it does not take a message: %+v", said)
	}

	for _, line := range []struct {
		typed, says string
		exit        int
	}{
		{"online", "online at https://my-shop", 0},
		{"online fetch", "1 message", 0},
		{"online fetch", "(?i)nothing", 0},
		{"online test", "It is deleted again", 0},
		{"online put --why \"new prices\"", "press Yes", 0},
		{"online back 1 --why \"the old one was better\"", "press Yes", 0},
		{"online down --why \"closing\"", "press Yes", 0},
		{"online auto off", "press Yes", 0},
		{"online pause", "press Yes", 0},
		{"online resume", "press Yes", 0},
		{"online backup", "press Yes", 0},
		{"online", "online at https://my-shop", 0},
	} {
		got := s.types(t, "", line.typed)
		well(t, line.typed, got)
		surveyed("online %s > %d\n%s%s\n", line.typed, got.code, got.out, got.err)
		if got.code != line.exit || !regexp.MustCompile(line.says).MatchString(got.out+got.err) {
			t.Errorf("%q ends with %d and does not say %q: %s%s", line.typed, got.code, line.says, got.out, got.err)
		}
	}
	if got := s.types(t, s.owner, "inbox list"); !strings.Contains(got.out, "red cup") {
		t.Errorf("what somebody wrote did not come: %s%s", got.out, got.err)
	}
	if after := online(); after != before {
		t.Errorf("something is changed online, and nobody pressed Yes:\n%s\n%s", before, after)
	}
	s.whole(t, "online")
}
