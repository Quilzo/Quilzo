// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package starter

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// Every layout as it is now is among those a site may hold a copy of, so a
// site made today is brought along when one changes tomorrow.
func TestEveryShippedLayoutIsKnown(t *testing.T) {
	now, err := Layouts()
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range now {
		sum := sha256.Sum256([]byte(src))
		if key := hex.EncodeToString(sum[:8]); shipped[key] != name+".html" {
			t.Errorf("%s.html changed: add %q: %q to the shipped layouts, and keep the ones there", name, key, name+".html")
		}
	}
	for key, name := range shipped {
		if _, err := assets.ReadFile("assets/" + name); err != nil {
			t.Errorf("%s is a copy of %s, which does not ship", key, name)
		}
	}
}

// A copy nobody changed is drawn as the layout is now, and one somebody did
// change is theirs.
func TestOnlyALayoutNobodyChangedIsRefreshed(t *testing.T) {
	now, _ := Layouts()
	if got := Refreshed(now["page"]); got != now["page"] {
		t.Error("the layout as it is now is not drawn as it is")
	}
	if own := now["page"] + "\n<!-- mine -->"; Refreshed(own) != own {
		t.Error("a layout somebody changed was replaced")
	}
	was := `<!doctype html><title>old</title>`
	sum := sha256.Sum256([]byte(was))
	key := hex.EncodeToString(sum[:8])
	shipped[key] = "docs.html"
	defer delete(shipped, key)
	if Refreshed(was) != now["docs"] {
		t.Error("a layout as an earlier release wrote it is drawn as it was")
	}
}
