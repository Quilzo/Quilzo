// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/skill"
	"github.com/quilzo/quilzo/internal/store"
)

const priceSkill = "---\nname: price-list\ndescription: Update the price list.\n---\n\nChange the table, then the date under it.\n"

// A skill brought at the command line is off until it is turned on with the
// fingerprint of what was read.
func TestASkillIsBroughtReadAndTurnedOn(t *testing.T) {
	isolateToken(t)
	root := t.TempDir()
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "price-list")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(src string) {
		if err := os.WriteFile(filepath.Join(dir, skill.File), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(priceSkill)
	if err := cmdSkill(root, []string{"add", dir}); err != nil {
		t.Fatal(err)
	}
	st := skillStore(root)
	h, err := st.Get("price-list")
	if err != nil || h.When != skill.Off {
		t.Fatalf("%+v %v", h, err)
	}
	if err := cmdSkill(root, []string{"on", "price-list"}); err == nil || !strings.Contains(err.Error(), "--read "+seckit.Short(h.Digest)) {
		t.Errorf("turned on without reading it: %v", err)
	}
	write(strings.Replace(priceSkill, "then", "and never", 1))
	if err := cmdSkill(root, []string{"add", dir}); err != nil {
		t.Fatal(err)
	}
	if err := cmdSkill(root, []string{"on", "price-list", "--read", seckit.Short(h.Digest)}); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("turned on as something else than was read: %v", err)
	}
	h, _ = st.Get("price-list")
	if err := cmdSkill(root, []string{"asked", "price-list", "--read", seckit.Short(h.Digest)}); err != nil {
		t.Fatal(err)
	}
	// In use by name, so letting it be picked needs no second reading.
	if err := cmdSkill(root, []string{"on", "price-list"}); err != nil {
		t.Fatal(err)
	}
	if h, _ = st.Get("price-list"); h.When != skill.On {
		t.Errorf("%+v", h)
	}
	for _, args := range [][]string{{"off", "translate-pages"}, {"list"}, {"show", "price-list"}, {"remove", "price-list"}} {
		if err := cmdSkill(root, args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{{"show", "price-list"}, {"on", "price-list"}, {"remove", "write-a-page"}, {"add", filepath.Join(dir, "nothing")}, {"sing"}, {"on"}} {
		if err := cmdSkill(root, args); err == nil {
			t.Errorf("%v worked", args)
		}
	}
}

// A zip of several keeps each one that can be read and says why not of the
// rest.
func TestAZipOfSkillsIsKeptOneByOne(t *testing.T) {
	isolateToken(t)
	root := t.TempDir()
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, src := range map[string]string{"s/price-list/SKILL.md": priceSkill, "s/other/SKILL.md": strings.Replace(priceSkill, "price-list", "other", 1),
		"s/broken/SKILL.md": "no head at all"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(src))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "skills.zip")
	if err := os.WriteFile(file, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdSkill(root, []string{"add", file}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"price-list", "other"} {
		if h, err := skillStore(root).Get(name); err != nil || h.When != skill.Off {
			t.Errorf("%s: %+v %v", name, h, err)
		}
	}
}

// An agent reads the skills in use and brings, turns on and takes away none.
func TestAnAgentReadsSkillsAndTeachesNone(t *testing.T) {
	isolateToken(t)
	root := t.TempDir()
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, skill.File), []byte(priceSkill), 0o644); err != nil {
		t.Fatal(err)
	}
	st := skillStore(root)
	robot := &Caller{Name: "robot", Kind: audit.KindAI, Verified: true}
	for what, args := range map[string][]string{"add": {dir}, "asked": {"write-a-page"}, "off": {"write-a-page"}, "remove": {"write-a-page"}} {
		if err := teach(root, st, robot, what, args); err == nil || !strings.Contains(err.Error(), "a person decides") {
			t.Errorf("an agent did %s: %v", what, err)
		}
	}
	if h, err := st.Get("write-a-page"); err != nil || h.When != skill.On {
		t.Errorf("%+v %v", h, err)
	}
	if err := cmdSkill(root, []string{"off", "sort-messages"}); err != nil {
		t.Fatal(err)
	}

	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, &Caller{Name: "test"}, "templates")
	call := func(op string, args map[string]any) string {
		params, _ := json.Marshal(map[string]any{"name": "quilzo_read", "arguments": map[string]any{"operation": op, "arguments": args}})
		b, _ := json.Marshal(srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}))
		return string(b)
	}
	if got := call("list_skills", nil); !strings.Contains(got, "write-a-page") || strings.Contains(got, "sort-messages") {
		t.Errorf("%s", got)
	}
	if got := call("read_skill", map[string]any{"name": "write-a-page"}); !strings.Contains(got, "how") || strings.Contains(got, "isError\":true") {
		t.Errorf("%s", got)
	}
	for _, name := range []string{"sort-messages", "none"} {
		if got := call("read_skill", map[string]any{"name": name}); !strings.Contains(got, "off here") && !strings.Contains(got, "there is no skill") {
			t.Errorf("%s: %s", name, got)
		}
	}
}
