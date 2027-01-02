// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package logo

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The word is drawn in two places, and is one word.
func TestTheWordIsTheSameEverywhere(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../admin/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	layout := read("assets/layout.html")
	mark := read("mark.go")
	line := func(name string) string {
		m := regexp.MustCompile(name + `\s*= "([^"]+)"`).FindStringSubmatch(mark)
		if m == nil {
			t.Fatalf("%s is not in mark.go", name)
		}
		return m[1]
	}
	want := regexp.MustCompile(`(?s)\{\{define "wordparts"\}\}(.*?)\{\{end\}\}`).FindStringSubmatch(layout)[1]
	want = strings.NewReplacer(`{{markline "loop"}}`, line("markLoopLine"), `{{markline "tail"}}`, line("markTailLine")).Replace(want)
	if parts != want {
		t.Errorf("the word is drawn as\n%s\nand on the site's screens as\n%s", parts, want)
	}
	style := read("assets/style.css")
	for _, k := range regexp.MustCompile(`@keyframes word-[a-z-]+\{(?:[^{}]*\{[^{}]*\})+\}`).FindAllString(CSS, -1) {
		if !strings.Contains(style, k) {
			t.Errorf("the site's screens move otherwise than %.60s", k)
		}
	}
}
