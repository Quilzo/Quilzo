// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"encoding/xml"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheResourceIsAnObjectFileTheLinkerTakes(t *testing.T) {
	for arch, m := range machines {
		b, err := resource("v0.4.1", arch)
		if err != nil {
			t.Fatal(err)
		}
		f, err := pe.NewFile(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if f.Machine != m.machine || len(f.Sections) != 1 || f.Sections[0].Name != ".rsrc" || len(f.Symbols) != 1 {
			t.Fatalf("%s: %+v", arch, f)
		}
		s := f.Sections[0]
		data, err := s.Data()
		if err != nil || len(s.Relocs) != 9 {
			t.Fatalf("%s: %d addresses to move, %v", arch, len(s.Relocs), err)
		}
		for _, r := range s.Relocs {
			if r.Type != m.rva || int(r.VirtualAddress) >= len(data) {
				t.Errorf("%s: %+v", arch, r)
			}
		}
		for _, want := range []string{"Quilzo", "v0.4.1", "ProductName"} {
			if !bytes.Contains(data, wide(want)) {
				t.Errorf("%s says no %s", arch, want)
			}
		}
		again, _ := resource("v0.4.1", arch)
		if !bytes.Equal(b, again) {
			t.Error("two builds of one version differ")
		}
	}
	if _, err := resource("v1.0.0", "386"); err == nil {
		t.Error("made one for a Windows nothing is built for")
	}
}

func TestAVersionIsThreeNumbers(t *testing.T) {
	for in, want := range map[string][3]uint16{"v0.4.1": {0, 4, 1}, "12.0.3": {12, 0, 3}, "v1.2.3-rc.1": {1, 2, 3}, "dev": {}, "v1.2": {}, "v1.2.99999": {}} {
		if got := numbers(in); got != want {
			t.Errorf("%s is %v, want %v", in, got, want)
		}
	}
}

func twoPrograms(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range programs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("MZ "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTheZipHoldsBothProgramsAndIsTheSameEachTime(t *testing.T) {
	t.Chdir("../..")
	in, out := twoPrograms(t), t.TempDir()
	a, b := filepath.Join(out, "a.zip"), filepath.Join(out, "b.zip")
	if err := errors.Join(run([]string{"zip", in, a}), run([]string{"zip", in, b})); err != nil {
		t.Fatal(err)
	}
	one, _ := os.ReadFile(a)
	two, _ := os.ReadFile(b)
	if !bytes.Equal(one, two) {
		t.Error("two zips of the same programs differ")
	}
	z, err := zip.OpenReader(a)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "LICENSE.txt NOTICE.txt Quilzo.exe quilzo-studio.exe" {
		t.Errorf("it holds %s", got)
	}
	if err := os.Remove(filepath.Join(in, "quilzo-studio.exe")); err != nil {
		t.Fatal(err)
	}
	if run([]string{"zip", in, a}) == nil {
		t.Error("a zip was made with half of Quilzo in it")
	}
}

func TestTheStorePackageIsLaidOut(t *testing.T) {
	t.Chdir("../..") // where it is run from
	dir := t.TempDir()
	exe := twoPrograms(t)
	who := map[string]string{"STORE_NAME": "1234Some.Quilzo", "STORE_PUBLISHER": "CN=0A-1B", "STORE_PUBLISHER_NAME": `Some & "Sons"`}
	to := filepath.Join(dir, "out")
	if err := storePackage("v0.4.1", "amd64", exe, to, func(k string) string { return who[k] }); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(to, "AppxManifest.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Identity struct {
			Name                  string `xml:",attr"`
			Publisher             string `xml:",attr"`
			Version               string `xml:",attr"`
			ProcessorArchitecture string `xml:",attr"`
		}
		Properties struct{ PublisherDisplayName, Logo string }
	}
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Identity.Version != "1.4.1.0" || m.Identity.ProcessorArchitecture != "x64" || m.Identity.Name != "1234Some.Quilzo" ||
		m.Identity.Publisher != "CN=0A-1B" || m.Properties.PublisherDisplayName != `Some & "Sons"` {
		t.Errorf("%+v", m)
	}
	for _, name := range programs {
		if _, err := os.Stat(filepath.Join(to, name)); err != nil {
			t.Error(err)
		}
	}
	// Every picture the manifest names is there, at the size its name says.
	for name, size := range map[string]int{"StoreLogo": 50, "Square150x150Logo": 150, "Square44x44Logo": 44} {
		if !strings.Contains(string(b), `Assets\`+name+`.png`) {
			t.Errorf("nothing shows %s", name)
		}
		f, err := os.Open(filepath.Join(to, "Assets", name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		c, err := png.DecodeConfig(f)
		f.Close()
		if err != nil || c.Width != size || c.Height != size {
			t.Errorf("%s is %dx%d: %v", name, c.Width, c.Height, err)
		}
	}
	for name, in := range map[string]string{"three numbers": "dev", "Partner Center": "v0.4.1"} {
		if err := storePackage(in, "amd64", exe, filepath.Join(dir, "no"), func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", in, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "no")); err == nil {
		t.Error("what was refused left files")
	}
}
