// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"encoding/xml"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTheResourceIsAnObjectFileTheLinkerTakes(t *testing.T) {
	for arch, m := range machines {
		b, err := resource(programs[0], "v0.4.1", arch)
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
		again, _ := resource(programs[0], "v0.4.1", arch)
		if !bytes.Equal(b, again) {
			t.Error("two builds of one version differ")
		}
	}
	if _, err := resource(programs[0], "v1.0.0", "386"); err == nil {
		t.Error("made one for a Windows nothing is built for")
	}
}

// Each of the two says what it is and what its file is called, and nothing of
// the other.
func TestTheTwoProgramsSayWhichTheyAre(t *testing.T) {
	said := func(p program) string {
		var one []string
		for _, u := range bytes.Split(versionInfo(p, "v0.5.0"), []byte{0, 0, 0}) {
			one = append(one, strings.ReplaceAll(string(u), "\x00", ""))
		}
		return strings.Join(one, "|")
	}
	a, b := said(programs[0]), said(programs[1])
	for _, want := range []string{"Quilzo.exe", "InternalName|Quilzo|"} {
		if !strings.Contains(a, want) || strings.Contains(b, want) {
			t.Errorf("%s is for the window alone:\n%q\n%q", want, a, b)
		}
	}
	for _, want := range []string{"quilzo-studio.exe", "InternalName|quilzo-studio|", "Quilzo studio", "Makes a web app"} {
		if !strings.Contains(b, want) || strings.Contains(a, want) {
			t.Errorf("%s is for the studio alone:\n%q\n%q", want, a, b)
		}
	}
	for _, p := range programs {
		if fi, err := os.Stat(filepath.Join("..", "..", "cmd", p.dir)); err != nil || !fi.IsDir() {
			t.Errorf("%s is made from cmd/%s: %v", p.file, p.dir, err)
		}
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
	for _, p := range programs {
		if err := os.WriteFile(filepath.Join(dir, p.file), []byte("MZ "+p.file), 0o600); err != nil {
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
	names := map[string]string{"STORE_NAME": "1234Some.Quilzo", "STORE_PUBLISHER": "CN=0A-1B", "STORE_PUBLISHER_NAME": `Some & "Sons"`}
	to := filepath.Join(dir, "out")
	if v, err := storePackage("v0.4.1", "amd64", exe, to, func(k string) string { return names[k] }); err != nil || v != "1.4.1.0" {
		t.Fatal(v, err)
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
		Properties   struct{ PublisherDisplayName, Logo string }
		Applications struct {
			Application []struct {
				Executable string `xml:",attr"`
				Extensions struct {
					Extension []struct {
						Category string `xml:",attr"`
						Protocol struct {
							Name       string `xml:",attr"`
							Parameters string `xml:",attr"`
						}
					}
				}
			}
		}
		Capabilities struct {
			All []struct {
				Name string `xml:",attr"`
			} `xml:",any"`
		}
	}
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Identity.Version != "1.4.1.0" || m.Identity.ProcessorArchitecture != "x64" || m.Identity.Name != "1234Some.Quilzo" ||
		m.Identity.Publisher != "CN=0A-1B" || m.Properties.PublisherDisplayName != `Some & "Sons"` {
		t.Errorf("%+v", m)
	}
	// One entry in the Start menu, the right to be a program of Windows and no
	// other, and a link that comes as the program's one argument.
	if a := m.Applications.Application; len(a) != 1 || a[0].Executable != "Quilzo.exe" || len(a[0].Extensions.Extension) != 2 ||
		a[0].Extensions.Extension[0].Protocol.Name != "quilzo" || a[0].Extensions.Extension[0].Protocol.Parameters != `"%1"` {
		t.Errorf("the entries: %+v", a)
	}
	if c := m.Capabilities.All; len(c) != 1 || c[0].Name != "runFullTrust" {
		t.Errorf("it may do: %+v", c)
	}
	for _, p := range programs {
		if _, err := os.Stat(filepath.Join(to, p.file)); err != nil {
			t.Error(err)
		}
	}
	// Every picture the manifest names is there for every sharpness of screen,
	// and in the sizes of the taskbar's own, at the size its name says.
	all, _ := filepath.Glob(filepath.Join(to, "Assets", "*.png"))
	for _, at := range all {
		f, err := os.Open(at)
		if err != nil {
			t.Fatal(err)
		}
		c, err := png.DecodeConfig(f)
		f.Close()
		name, qualifier, _ := strings.Cut(strings.TrimSuffix(filepath.Base(at), ".png"), ".")
		if !strings.Contains(string(b), `Assets\`+name+`.png`) {
			t.Errorf("nothing shows %s", name)
		}
		var want, scale int
		if n, _ := fmt.Sscanf(qualifier, "scale-%d", &scale); n == 1 {
			want = (map[string]int{"StoreLogo": 50, "Square150x150Logo": 150, "Square44x44Logo": 44}[name]*scale + 50) / 100
		} else if n, _ := fmt.Sscanf(qualifier, "targetsize-%d", &want); n != 1 {
			t.Errorf("Windows cannot tell what %s is for", filepath.Base(at))
		}
		if err != nil || c.Width != want || c.Height != want {
			t.Errorf("%s is %dx%d: %v", filepath.Base(at), c.Width, c.Height, err)
		}
	}
	for _, name := range []string{"StoreLogo.scale-100", "StoreLogo.scale-200", "Square150x150Logo.scale-100", "Square150x150Logo.scale-200",
		"Square44x44Logo.scale-100", "Square44x44Logo.scale-125", "Square44x44Logo.scale-150", "Square44x44Logo.scale-200",
		"Square44x44Logo.targetsize-24", "Square44x44Logo.targetsize-24_altform-unplated", "Square44x44Logo.targetsize-24_altform-lightunplated",
		"Square44x44Logo.targetsize-30_altform-unplated", "Square44x44Logo.targetsize-36_altform-unplated", "Square44x44Logo.targetsize-48_altform-unplated",
		"Square44x44Logo.targetsize-256_altform-unplated"} {
		if !slices.Contains(all, filepath.Join(to, "Assets", name+".png")) {
			t.Errorf("there is no %s", name)
		}
	}
	if _, err := storePackage("dev", "amd64", exe, filepath.Join(dir, "no"), func(k string) string { return names[k] }); err == nil || !strings.Contains(err.Error(), "three numbers") {
		t.Error(err)
	}
	if _, err := storePackage("v0.4.1", "amd64", exe, filepath.Join(dir, "no"), func(string) string { return "" }); err == nil {
		t.Error("made a package that is nobody's")
	}
	if _, err := os.Stat(filepath.Join(dir, "no")); err == nil {
		t.Error("what was refused left files")
	}
}

// Whoever has not set the names yet reads which, where they are found and
// where they go, and all of it at once.
func TestWhatIsMissingForTheStoreIsSaid(t *testing.T) {
	has := map[string]string{"STORE_NAME": "1234Some.Quilzo", "STORE_PUBLISHER": "CN=0A-1B", "STORE_PUBLISHER_NAME": "Some Body"}
	with := func(k, v string) func(string) string {
		return func(name string) string {
			if name == k {
				return v
			}
			return has[name]
		}
	}
	if by, err := given(with("", "")); err != nil || by != (who{"1234Some.Quilzo", "CN=0A-1B", "Some Body"}) {
		t.Fatal(by, err)
	}
	for _, c := range []struct{ key, v, says string }{
		{"STORE_NAME", "", "STORE_NAME is not set. Partner Center calls it Package/Identity/Name"},
		{"STORE_NAME", "My Quilzo", `STORE_NAME is "My Quilzo", and should be letters`},
		{"STORE_PUBLISHER", "0A-1B", `STORE_PUBLISHER is "0A-1B", and should be what begins with CN=. Partner Center calls it Package/Identity/Publisher`},
		{"STORE_PUBLISHER", "CN=0A-1B\n", "STORE_PUBLISHER is"},
		{"STORE_PUBLISHER_NAME", "", "STORE_PUBLISHER_NAME is not set. Partner Center calls it Package/Properties/PublisherDisplayName"},
	} {
		_, err := given(with(c.key, c.v))
		if err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "Product identity") || strings.Count(err.Error(), "STORE_NAME")+
			strings.Count(err.Error(), "STORE_PUBLISHER ")+strings.Count(err.Error(), "STORE_PUBLISHER_NAME") != 1 {
			t.Errorf("%s=%q: %v", c.key, c.v, err)
		}
	}
	if _, err := given(func(string) string { return "" }); err == nil || strings.Count(err.Error(), "is not set") != 3 {
		t.Error(err)
	}
}

// On a dark taskbar the mark has the colours docs/brand has for dark, and
// elsewhere its own.
func TestThePictureIsLightOnDark(t *testing.T) {
	colours := func(dark bool) (blue, violet color.NRGBA) {
		b, err := picture(48, dark)
		if err != nil {
			t.Fatal(err)
		}
		p, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(p.At(x*48/512, y*48/512)).(color.NRGBA) }
		if c := at(500, 20); c.A != 0 {
			t.Errorf("there is a plate behind it: %v", c)
		}
		return at(75, 230), at(420, 420)
	}
	for file, dark := range map[string]bool{"quilzo.svg": false, "quilzo-dark.svg": true} {
		svg, err := os.ReadFile(filepath.Join("..", "..", "docs", "brand", file))
		if err != nil {
			t.Fatal(err)
		}
		a, b := colours(dark)
		for _, c := range []color.NRGBA{a, b} {
			if want := fmt.Sprintf(`fill="#%02x%02x%02x"`, c.R, c.G, c.B); !bytes.Contains(svg, []byte(want)) || c.A != 255 {
				t.Errorf("dark %v: the mark has %v, which %s has not", dark, c, file)
			}
		}
	}
}

// The PowerShell of Windows itself reads a file without a mark as its old
// alphabet, where a curved quotation mark is something else, or an end.
func TestTheScriptsAreInLettersEveryPowerShellReads(t *testing.T) {
	all, _ := filepath.Glob("*.ps1")
	for _, at := range append(all, filepath.Join("..", "install.ps1")) {
		b, err := os.ReadFile(at)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if strings.ContainsFunc(line, func(r rune) bool { return r > '~' || r < ' ' && r != '\t' && r != '\r' }) {
				t.Errorf("%s, line %d: %s", at, i+1, line)
			}
		}
	}
	if len(all) < 4 {
		t.Errorf("only %v were read", all)
	}
}
