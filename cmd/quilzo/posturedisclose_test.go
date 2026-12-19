// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
)

// When a page a chatbot answers on does not say it is automated, the advice
// names that page and the variable its layout takes. It named the "ask"
// page and {{ ask.disclosure }} whichever page it was, so an owner whose
// search page said nothing was told to change a page that was fine.
func TestTheDisclosureAdviceNamesThePageThatSaysNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := newStoreWithDraft(t)
	tpl := t.TempDir()
	layout := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tpl, "page.html"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	page := t.TempDir() + "/p.json"
	if err := os.WriteFile(page, []byte(`{"title":"Search","body":"b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	publishAs := func(name string) {
		t.Helper()
		if err := runCmd(t, root, "add", name+"="+page, "-m", name); err != nil {
			t.Fatal(err)
		}
		s, err := open(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := site.Publish(s, ""); err != nil {
			t.Fatal(err)
		}
	}
	layout(`<!doctype html><html lang="en"><title>{{ page.title }}</title><main>{{ page.body }}</main></html>`)
	publishAs("search")

	ok, fix := askPageDiscloses(root, tpl)
	if ok || !strings.Contains(fix, "{{ answer.disclosure }}") || !strings.Contains(fix, `"search"`) ||
		strings.Contains(fix, "ask.disclosure") {
		t.Fatalf("a search page that says nothing: disclosed %v, advice %q", ok, fix)
	}
	layout(`<!doctype html><html lang="en"><title>{{ page.title }}</title><main>{{ page.body }}</main>{{ answer.disclosure }}</html>`)
	if ok, fix := askPageDiscloses(root, tpl); !ok {
		t.Fatalf("a search page that says so: %q", fix)
	}
	publishAs("ask")
	ok, fix = askPageDiscloses(root, tpl)
	if ok || !strings.Contains(fix, "{{ ask.disclosure }}") || strings.Contains(fix, "answer.disclosure") {
		t.Fatalf("an ask page that says nothing: disclosed %v, advice %q", ok, fix)
	}
}
