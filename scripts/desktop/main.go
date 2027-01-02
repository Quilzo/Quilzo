// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command desktop writes what a Windows program carries beside its code.
//
//	go run ./scripts/desktop resource VERSION
//	go run ./scripts/desktop zip PROGRAMS QUILZO.ZIP
//	go run ./scripts/desktop names
//	go run ./scripts/desktop store VERSION ARCH PROGRAMS FOLDER
//
// resource writes rsrc_windows_ARCH.syso into cmd/quilzo and cmd/quilzo-pc,
// which `go build` links in: the icon, the name, publisher and version
// Windows shows for each file, and a manifest that asks for no more than the
// person has. Without them a program is a nameless file, to the person and to
// whoever scans it.
//
// zip packs the folder PROGRAMS, which holds the two programs, as what
// somebody downloads: the same bytes for the same programs, whenever it is
// done.
//
// store lays out FOLDER as the package the Microsoft Store takes, for
// store.ps1 to pack, and prints the package's version, which is not the
// program's. The Store signs what it hands out, so Windows opens it without a
// warning. Who it is from is Partner Center's to say, in STORE_NAME,
// STORE_PUBLISHER and STORE_PUBLISHER_NAME; names says which of them is
// missing.
package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"unicode/utf16"
)

//go:embed icon.png
var iconPNG []byte

//go:embed AppxManifest.xml
var storeManifest string

const (
	product = "Quilzo"
	owner   = "Rashik Adhikari and the Quilzo contributors"
	does    = "Say what you want, and it is made on your own computer"
)

// program is one of the two and what Windows says of its file: in
// Properties, in the Task Manager, and where the firewall or a scanner asks
// about it. Two files that say the same would look like one of them is a
// copy that somebody changed.
type program struct{ dir, file, name, does string }

// programs are the window somebody opens, and the studio it opens beside it.
var programs = []program{
	{"quilzo-pc", "Quilzo.exe", product, does},
	{"quilzo", "quilzo-studio.exe", product + " studio", "Makes a web app on your own computer, in a window of Quilzo"},
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "desktop:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "resource":
		for arch := range machines {
			for _, p := range programs {
				b, err := resource(p, args[1], arch)
				if err != nil {
					return err
				}
				if err := os.WriteFile(filepath.Join("cmd", p.dir, "rsrc_windows_"+arch+".syso"), b, 0o644); err != nil {
					return err
				}
			}
		}
		return nil
	case len(args) == 3 && args[0] == "zip":
		return pack(args[1], args[2])
	case len(args) == 1 && args[0] == "names":
		_, err := given(os.Getenv)
		return err
	case len(args) == 5 && args[0] == "store":
		v, err := storePackage(args[1], args[2], args[3], args[4], os.Getenv)
		if err == nil {
			fmt.Println(v)
		}
		return err
	}
	return errors.New("usage: resource VERSION, zip PROGRAMS QUILZO.ZIP, names, or store VERSION ARCH PROGRAMS FOLDER")
}

var reVersion = regexp.MustCompile(`^v?(\d{1,4})\.(\d{1,5})\.(\d{1,5})(?:[-+].*)?$`)

// numbers are a version's three, and noughts for a build that has none.
func numbers(version string) [3]uint16 {
	var out [3]uint16
	m := reVersion.FindStringSubmatch(version)
	if m == nil {
		return out
	}
	for i := range out {
		n, err := strconv.ParseUint(m[i+1], 10, 16)
		if err != nil {
			return [3]uint16{}
		}
		out[i] = uint16(n)
	}
	return out
}

var mark = sync.OnceValues(func() (image.Image, error) { return png.Decode(bytes.NewReader(iconPNG)) })

// picture is the mark at a size, each pixel the mean of what it covers. Its
// blue is hard to see on a dark taskbar, so there it has the light colours
// that docs/brand has for dark.
func picture(size int, dark bool) ([]byte, error) {
	src, err := mark()
	if err != nil {
		return nil, err
	}
	in, out := src.Bounds(), image.NewNRGBA(image.Rect(0, 0, size, size))
	side := in.Dx()
	if size > side || side != in.Dy() {
		return nil, fmt.Errorf("the icon is %dx%d, and is wanted at %d", side, in.Dy(), size)
	}
	// Lengths are counted in pixels of the mark times size, so that where a
	// pixel covers a part of one that part is a whole number.
	part := func(i, u int) uint64 { return uint64(min((i+1)*side, (u+1)*size) - max(i*side, u*size)) }
	all := uint64(side) * uint64(side)
	for y := range size {
		for x := range size {
			var r, g, b, a uint64
			for v := y * side / size; v*size < (y+1)*side; v++ {
				for u := x * side / size; u*size < (x+1)*side; u++ {
					n := part(x, u) * part(y, v)
					pr, pg, pb, pa := src.At(in.Min.X+u, in.Min.Y+v).RGBA()
					r, g, b, a = r+n*uint64(pr), g+n*uint64(pg), b+n*uint64(pb), a+n*uint64(pa)
				}
			}
			c := color.NRGBAModel.Convert(color.RGBA64{uint16(r / all), uint16(g / all), uint16(b / all), uint16(a / all)}).(color.NRGBA)
			if dark {
				c = light(c)
			}
			out.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, out)
	return buf.Bytes(), err
}

// light gives a colour of the mark as it is on dark: the mark goes from blue
// to violet, and so does this, as far.
func light(c color.NRGBA) color.NRGBA {
	const blue, violet = 0x0b, 0x7b // how red they are, which nothing else of the mark is
	far := min(max(int(c.R), blue), violet) - blue
	mix := func(a, b int) uint8 { return uint8(a + (b-a)*far/(violet-blue)) }
	return color.NRGBA{mix(0xa8, 0xc8), mix(0xc7, 0xb6), mix(0xfa, 0xff), c.A}
}

// machines are an architecture's number in an object file, and the kind of
// relocation that is an address from the start of the program.
var machines = map[string]struct{ machine, rva uint16 }{"amd64": {0x8664, 3}, "arm64": {0xaa64, 2}}

// The kinds of resource written, by Windows' numbers for them.
const (
	kindIcon     = 3
	kindIcons    = 14
	kindVersion  = 16
	kindManifest = 24
)

type entry struct {
	kind, id uint32
	data     []byte
}

// resource is an object file of one section, .rsrc: the resources in a tree
// of kind, id and language, and then what they hold.
func resource(p program, version, arch string) ([]byte, error) {
	m, ok := machines[arch]
	if !ok {
		return nil, fmt.Errorf("no Windows on %s", arch)
	}
	var all []entry
	var group bytes.Buffer
	sizes := []int{16, 24, 32, 48, 64, 256}
	put(&group, uint16(0), uint16(1), uint16(len(sizes)))
	for i, size := range sizes {
		b, err := picture(size, false)
		if err != nil {
			return nil, err
		}
		all = append(all, entry{kindIcon, uint32(i + 1), b})
		// 256 is written as nought.
		put(&group, uint8(size), uint8(size), uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(b)), uint16(i+1))
	}
	all = append(all, entry{kindIcons, 1, group.Bytes()}, entry{kindVersion, 1, versionInfo(p, version)},
		entry{kindManifest, 1, []byte(programManifest)})

	const language = 0x0409
	kinds := [][]entry{}
	for _, e := range all {
		if n := len(kinds); n == 0 || kinds[n-1][0].kind != e.kind {
			kinds = append(kinds, nil)
		}
		kinds[len(kinds)-1] = append(kinds[len(kinds)-1], e)
	}
	table := func(entries int) uint32 { return uint32(16 + 8*entries) }
	// Where each table begins: the kinds, then the ids of each kind, then
	// the language of each id, then the 16 bytes that say where its data is.
	ids := table(len(kinds))
	langs := ids
	for _, k := range kinds {
		langs += table(len(k))
	}
	leaves := langs + uint32(len(all))*table(1)
	data := leaves + 16*uint32(len(all))

	const below = 1 << 31
	var tree, held bytes.Buffer
	head := func(entries int) { put(&tree, uint32(0), uint32(0), uint32(0), uint16(0), uint16(entries)) }
	head(len(kinds))
	at := ids
	for _, k := range kinds {
		put(&tree, k[0].kind, at|below)
		at += table(len(k))
	}
	n := uint32(0)
	for _, k := range kinds {
		head(len(k))
		for _, e := range k {
			put(&tree, e.id, (langs+n*table(1))|below)
			n++
		}
	}
	for i := range all {
		head(1)
		put(&tree, uint32(language), leaves+16*uint32(i))
	}
	var moved bytes.Buffer
	for i, e := range all {
		put(&moved, leaves+16*uint32(i), uint32(0), m.rva)
		put(&tree, data+uint32(held.Len()), uint32(len(e.data)), uint32(0), uint32(0))
		held.Write(e.data)
		held.Write(make([]byte, -held.Len()&7))
	}
	tree.Write(held.Bytes())

	const header, section = 20, 40
	var out bytes.Buffer
	symbols := uint32(header + section + tree.Len() + moved.Len())
	put(&out, m.machine, uint16(1), uint32(0), symbols, uint32(1), uint16(0), uint16(0))
	put(&out, [8]byte{'.', 'r', 's', 'r', 'c'}, uint32(0), uint32(0), uint32(tree.Len()), uint32(header+section),
		uint32(header+section+tree.Len()), uint32(0), uint16(len(all)), uint16(0), uint32(0x40000040)) // data that is read
	out.Write(tree.Bytes())
	out.Write(moved.Bytes())
	put(&out, [8]byte{'.', 'r', 's', 'r', 'c'}, uint32(0), uint16(1), uint16(0), uint8(3), uint8(0), uint32(4))
	return out.Bytes(), nil
}

func put(b *bytes.Buffer, vals ...any) {
	for _, v := range vals {
		_ = binary.Write(b, binary.LittleEndian, v) // a buffer takes what it is given
	}
}

// versionInfo is what Properties, Details shows for the file.
func versionInfo(p program, version string) []byte {
	v := numbers(version)
	var fixed bytes.Buffer
	hi, lo := uint32(v[0])<<16|uint32(v[1]), uint32(v[2])<<16
	put(&fixed, uint32(0xfeef04bd), uint32(0x10000), hi, lo, hi, lo, uint32(0x3f), uint32(0),
		uint32(0x40004), uint32(1), uint32(0), uint32(0), uint32(0)) // an application, for Windows NT
	var words [][]byte
	for _, s := range [][2]string{{"CompanyName", owner}, {"FileDescription", p.name}, {"FileVersion", version}, {"InternalName", strings.TrimSuffix(p.file, ".exe")},
		{"LegalCopyright", "Copyright 2026 " + owner + ". Apache License 2.0"}, {"OriginalFilename", p.file},
		{"ProductName", product}, {"ProductVersion", version}, {"Comments", p.does}} {
		words = append(words, block(s[0], 1, wide(s[1])))
	}
	var language bytes.Buffer
	put(&language, uint16(0x0409), uint16(1200))
	return block("VS_VERSION_INFO", 0, fixed.Bytes(),
		block("StringFileInfo", 1, nil, block("040904B0", 1, nil, words...)),
		block("VarFileInfo", 1, nil, block("Translation", 0, language.Bytes())))
}

// block is one of version information's nested blocks: its length, its
// value's, whether that is text, its name, the value and the blocks in it,
// each begun on a boundary of four bytes.
func block(name string, text uint16, value []byte, inside ...[]byte) []byte {
	var b bytes.Buffer
	size := len(value)
	if text == 1 {
		size /= 2
	}
	pad := func() { b.Write(make([]byte, -b.Len()&3)) }
	put(&b, uint16(0), uint16(size), text)
	b.Write(wide(name))
	pad()
	b.Write(value)
	for _, in := range inside {
		pad()
		b.Write(in)
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out, uint16(len(out)))
	return out
}

func wide(s string) []byte {
	var b bytes.Buffer
	put(&b, utf16.Encode([]rune(s)), uint16(0))
	return b.Bytes()
}

// programManifest asks for the rights of whoever opens the program and no
// more, and says it knows the Windows it is on, paths past 260 letters and
// screens of any sharpness, and that its boxes look as today's do.
const programManifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges>
    <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
  </requestedPrivileges></security></trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application>
    <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
  </application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
    <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
  </windowsSettings></application>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
</assembly>
`

// carried is what goes wherever the programs go: themselves, and the terms
// they are given under. The names end in .txt where Windows would ask what to
// open them with.
func carried(in, ends string) (map[string][]byte, error) {
	files := map[string][]byte{}
	var err error
	for _, p := range programs {
		if files[p.file], err = os.ReadFile(filepath.Join(in, p.file)); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"LICENSE", "NOTICE"} {
		if files[name+ends], err = os.ReadFile(name); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// pack writes the zip.
func pack(in, out string) error {
	files, err := carried(in, ".txt")
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestCompression) })
	for _, name := range slices.Sorted(maps.Keys(files)) {
		// No time in it: Windows shows the oldest a zip can say.
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err == nil {
			_, err = w.Write(files[name])
		}
		if err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return os.WriteFile(out, b.Bytes(), 0o644)
}

// who is what Partner Center says of the program and of who gives it out.
type who struct{ Name, Publisher, PublisherName string }

// told are the three it says, by the names they are kept under here and by
// those it has for them, with what one looks like.
var told = []struct {
	key, there, like string
	is               *regexp.Regexp
}{
	{"STORE_NAME", "Package/Identity/Name", "letters, figures, dots and dashes, as in 12345Somebody.Quilzo", regexp.MustCompile(`^[A-Za-z0-9.-]{3,50}$`)},
	{"STORE_PUBLISHER", "Package/Identity/Publisher", "what begins with CN=", regexp.MustCompile(`^CN=\S`)},
	{"STORE_PUBLISHER_NAME", "Package/Properties/PublisherDisplayName", "the name people see", regexp.MustCompile(`^\S`)},
}

// given reads them, and says of all of them at once what is missing: whoever
// has to look for one looks for the others on the same page.
func given(env func(string) string) (who, error) {
	var wrong []string
	for _, t := range told {
		switch v := env(t.key); {
		case v == "":
			wrong = append(wrong, fmt.Sprintf("  %s is not set. Partner Center calls it %s", t.key, t.there))
		case !t.is.MatchString(v) || strings.TrimSpace(v) != v:
			wrong = append(wrong, fmt.Sprintf("  %s is %q, and should be %s. Partner Center calls it %s", t.key, v, t.like, t.there))
		}
	}
	if len(wrong) > 0 {
		return who{}, errors.New("the Microsoft Store's package cannot be made yet:\n" + strings.Join(wrong, "\n") + "\n" +
			"Partner Center shows all three under Product management, Product identity. None is secret.\n" +
			"At GitHub they go under Settings, Secrets and variables, Actions, Variables.")
	}
	return who{env(told[0].key), env(told[1].key), env(told[2].key)}, nil
}

// pictures are what Windows shows for the program, each with the sizes it is
// asked for on a sharper screen (from 100 to 400 percent) and in the places
// that have a size of their own, as the taskbar and the lists. Windows finds
// the right one by its name, through the index that store.ps1 has made.
//
// Without its plate, "unplated", a picture stands on the taskbar itself, and
// Windows has one name for a dark taskbar and another for a light one.
func pictures() (map[string][]byte, error) {
	out := map[string][]byte{}
	add := func(name string, size int, dark bool) error {
		b, err := picture(size, dark)
		out["Assets/"+name+".png"] = b
		return err
	}
	var err error
	for name, size := range map[string]int{"StoreLogo": 50, "Square44x44Logo": 44, "Square150x150Logo": 150} {
		for _, scale := range []int{100, 125, 150, 200, 400} {
			if n := (size*scale + 50) / 100; n <= 512 { // the mark is no larger
				err = errors.Join(err, add(fmt.Sprintf("%s.scale-%d", name, scale), n, false))
			}
		}
	}
	for _, size := range []int{16, 20, 24, 30, 32, 36, 40, 48, 60, 64, 72, 80, 96, 256} {
		name := fmt.Sprintf("Square44x44Logo.targetsize-%d", size)
		err = errors.Join(err, add(name, size, false), add(name+"_altform-lightunplated", size, false), add(name+"_altform-unplated", size, true))
	}
	return out, err
}

// storePackage lays out what makeappx packs, and gives the version the
// package has.
func storePackage(version, arch, from, dir string, env func(string) string) (string, error) {
	v := numbers(version)
	if v == [3]uint16{} {
		return "", fmt.Errorf("%q is not a version the Store takes: it is three numbers, such as 1.2.3", version)
	}
	as := map[string]string{"amd64": "x64", "arm64": "arm64"}[arch]
	if as == "" {
		return "", fmt.Errorf("no Windows on %s", arch)
	}
	by, err := given(env)
	if err != nil {
		return "", err
	}
	// The Store takes no version that begins with nought and keeps the
	// fourth number for itself, so 0.5.0 is its 1.5.0.0. The program goes on
	// saying 0.5.0.
	in := struct {
		who
		Version, Arch, Product, Does string
	}{by, fmt.Sprintf("%d.%d.%d.0", v[0]+1, v[1], v[2]), as, product, does}
	t, err := template.New("manifest").Funcs(template.FuncMap{"xml": template.HTMLEscapeString}).Parse(storeManifest)
	if err != nil {
		return "", err
	}
	var manifest bytes.Buffer
	if err := t.Execute(&manifest, in); err != nil {
		return "", err
	}
	files, err := carried(from, "")
	if err != nil {
		return "", err
	}
	files["AppxManifest.xml"] = manifest.Bytes()
	shown, err := pictures()
	if err != nil {
		return "", err
	}
	maps.Copy(files, shown)
	for name, b := range files {
		to := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(to, b, 0o644); err != nil {
			return "", err
		}
	}
	return in.Version, nil
}
