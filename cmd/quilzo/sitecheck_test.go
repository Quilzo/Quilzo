// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/store"
)

// addIcon puts a square PNG of size pixels in the library, and returns its id.
func addIcon(t *testing.T, root string, size int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	pic := filepath.Join(t.TempDir(), "icon.png")
	if err := os.WriteFile(pic, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdMedia(root, []string{"add", pic, "--alt", "The icon"}); err != nil {
		t.Fatal(err)
	}
	lib, err := medialib.Open(filepath.Join(root, "media"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := lib.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name == "icon.png" && f.Width == size {
			return f.ID
		}
	}
	t.Fatal("the icon is not in the library")
	return ""
}

// A built site is checked as a browser asked to install it would read it:
// what stops it first, each with its setting, then what each platform
// gives; and once the icon and the address are set, it installs.
func TestASiteIsCheckedAsABrowserWouldInstallIt(t *testing.T) {
	root, design := builtSite(t)
	c, err := checkSite(root, design)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Installable {
		t.Fatalf("with the icon drawn for it, a new site does not install: %+v", c)
	}
	if err := cmdConfig(root, []string{"set", "site.icon", addIcon(t, root, 100)}); err != nil {
		t.Fatal(err)
	}
	if c, err = checkSite(root, design); err != nil {
		t.Fatal(err)
	}
	if c.Installable || c.Manifest.Name != "Leeds Plumbing" || c.Manifest.Display != "standalone" ||
		len(c.Platforms) != 5 || len(c.Findings) == 0 || !c.Findings[0].Stops || c.Findings[0].Setting != "site.icon" {
		t.Fatalf("%+v", c)
	}

	if err := cmdConfig(root, []string{"set", "site.icon", addIcon(t, root, 600)}); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig(root, []string{"set", "site.base_url", "https://leeds.example"}); err != nil {
		t.Fatal(err)
	}
	c, err = checkSite(root, design)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Installable || len(c.Manifest.Icons) != 5 || c.BaseURL != "https://leeds.example" {
		t.Fatalf("%+v", c)
	}
	for _, f := range c.Findings {
		if f.Stops || f.Setting == "" {
			t.Errorf("%+v", f)
		}
	}

	// The command says the same, in words and as JSON.
	saved := w
	defer func() { w = saved }()
	var b bytes.Buffer
	w = out.New(false)
	w.Out = &b
	if err := siteCheckCmd(root, []string{"--templates", design}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"installs as an app", "Leeds Plumbing", "600x600 any, 192x192 any, 512x512 any, 192x192 maskable, 512x512 maskable",
		"to change", "(site.screenshots)", "what a visitor gets", "iPhone and iPad"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the check lacks %q:\n%s", want, b.String())
		}
	}
	if err := siteCheckCmd(root, []string{"extra"}); err == nil {
		t.Error("an argument was taken")
	}
	b.Reset()
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: &bytes.Buffer{}}
	if err := siteCheckCmd(root, []string{"--templates", design}); err != nil {
		t.Fatal(err)
	}
	var j map[string]any
	if err := json.Unmarshal(b.Bytes(), &j); err != nil || j["installable"] != true || j["findings"] == nil {
		t.Fatalf("%s %v", b.String(), err)
	}
}

// What the check reads is what anybody may read, so a reader is given it
// over MCP.
func TestAReaderIsToldWhetherTheSiteInstalls(t *testing.T) {
	root, design := builtSite(t)
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		return p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"})
	}); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	rae := human("rae")
	rae.Role = auth.RoleReader
	srv := buildMCP(root, s, rae, design)
	params, _ := json.Marshal(map[string]any{"name": "quilzo_read",
		"arguments": map[string]any{"operation": "site_check", "arguments": map[string]any{}}})
	resp := srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
	b, _ := json.Marshal(resp.Result)
	if resp.Error != nil || !strings.Contains(string(b), `\"installable\":true`) ||
		!strings.Contains(string(b), "site.icon") {
		t.Fatalf("%s %v", b, resp.Error)
	}
}
