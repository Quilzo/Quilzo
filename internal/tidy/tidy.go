// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package tidy keeps a folder in order: it looks at the files lying in it,
// says where each would go and why, moves them when somebody says yes, and
// puts any of them back.
//
// # What it promises
//
// A file is only ever moved, inside its own folder, to a name nothing has.
// Nothing is deleted, nothing is replaced, and no file is written to. Each
// move is written down before it is made, so after a power cut the log and
// the disk together still say where every file is.
//
// Every file seen is accounted for: it is moved, or left with the reason.
// A plan that cannot say where each one went is refused, because a sorter
// that skips ninety files quietly looks exactly like one with little to do.
//
// # What decides
//
// Rules, which are data: words a name has, words that stand inside, a kind
// of file. A file's text is only compared with words. It is never followed,
// whatever it says, and no model is asked.
package tidy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Folder is a folder being kept in order, and where its log is.
type Folder struct {
	dir  string
	log  string
	root *os.Root

	// step is called before each thing done to the disk. A test stops the
	// program there, as a power cut would.
	step func(what string) error

	looks atomic.Int64 // counts on from the day of the first look, so each file has its turn
}

// Open opens a folder to keep in order. The log goes into a folder of its
// own, outside it.
func Open(dir, log string) (*Folder, error) { return open(dir, log, keptBySystem()) }

// OpenMade is Open for a folder the caller has made itself, wherever that
// is: a test's own folder lies among the system's. Nothing else asks it.
func OpenMade(dir, log string) (*Folder, error) { return open(dir, log, nil) }

func open(dir, log string, kept []string) (*Folder, error) {
	full, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if full, err = filepath.EvalSymlinks(full); err != nil {
		return nil, fmt.Errorf("this folder cannot be opened: %w", err)
	}
	if why := refuse(full, kept); why != "" {
		return nil, errors.New(why)
	}
	logs, err := real(log)
	if err != nil {
		return nil, err
	}
	if within(logs, full) {
		return nil, errors.New("the log cannot be kept in the folder it is about")
	}
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(full)
	if err != nil {
		return nil, err
	}
	return &Folder{dir: full, log: logs, root: root}, nil
}

// Close lets the folder go.
func (f *Folder) Close() error { return f.root.Close() }

// Dir is the folder's full name.
func (f *Folder) Dir() string { return f.dir }

// Still reports whether the folder is there, and is the one that was opened:
// its disk may have been taken out and put in again.
func (f *Folder) Still() bool {
	is, err := f.root.Lstat(".")
	if err != nil {
		return false
	}
	at, err := os.Lstat(f.dir)
	return err == nil && os.SameFile(is, at)
}

// Lstat looks at something in the folder, by its name with "/" between. A
// file that a cloud keeps as well, such as OneDrive, is a file: Windows marks
// it as it marks a link, also when all of it is here.
func (f *Folder) Lstat(name string) (fs.FileInfo, error) {
	fi, err := f.root.Lstat(name)
	if err == nil && fi.Mode()&fs.ModeIrregular != 0 && ofCloud(f.full(name)) {
		fi = plainFile{fi}
	}
	return fi, err
}

// plainFile is a file of a cloud, without the mark.
type plainFile struct{ fs.FileInfo }

func (p plainFile) Mode() fs.FileMode { return p.FileInfo.Mode() &^ fs.ModeIrregular }

// Read opens a file of the folder to be read, one that is a file and whose
// contents are on this computer: no link is followed, and nothing is fetched
// from a cloud.
func (f *Folder) Read(name string) (*os.File, fs.FileInfo, error) {
	fi, err := f.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() || !Here(fi) {
		return nil, nil, fs.ErrNotExist
	}
	r, err := f.root.Open(name)
	return r, fi, err
}

// All gives every file of the folder and of the folders in it, deep down, to
// fn, until that says it is enough. What nobody sees, and what is a link, is
// left out.
func (f *Folder) All(deep int, fn func(name string, fi fs.FileInfo) bool) error {
	return fs.WalkDir(f.root.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			return fs.SkipDir // one folder that cannot be opened hides no other
		}
		if p == "." {
			return nil
		}
		fi, err := e.Info()
		if err != nil {
			return nil
		}
		if fi.Mode()&fs.ModeIrregular != 0 && !fi.IsDir() {
			if fi, err = f.Lstat(p); err != nil {
				return nil
			}
		}
		switch {
		case Hidden(e.Name(), fi) || e.IsDir() && strings.Count(p, "/") >= deep:
			if e.IsDir() {
				return fs.SkipDir
			}
		case fi.Mode().IsRegular() && !fn(p, fi):
			return fs.SkipAll
		}
		return nil
	})
}

// Loose counts the files that lie in the folder itself and that a person
// sees there.
func (f *Folder) Loose() (int, error) {
	d, err := f.root.Open(".")
	if err != nil {
		return 0, err
	}
	defer d.Close()
	all, err := d.ReadDir(-1)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range all {
		if e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil && !Hidden(e.Name(), fi) {
			n++
		}
	}
	return n, nil
}

func (f *Folder) at(what string) error {
	if f.step == nil {
		return nil
	}
	return f.step(what)
}

// real is a full name with every link and short name in it followed, also
// for a folder that is not made yet. "C:\Users\ANNABE~1" and
// "C:\Users\Annabelle" are one folder, and only one of the two names is
// seen to hold the other's Downloads.
func real(p string) (string, error) {
	full, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	there, rest := full, ""
	for {
		if r, err := filepath.EvalSymlinks(there); err == nil {
			return filepath.Join(r, rest), nil
		} else if up := filepath.Dir(there); up == there {
			return "", err
		} else {
			rest = filepath.Join(filepath.Base(there), rest)
			there = up
		}
	}
}

// within reports whether p is dir or inside it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// keptBySystem names the folders that belong to Windows and to programs. A
// test, whose own folder lies in one, says there are none.
var keptBySystem = systemFolders

// refuse says why a folder is not one to put in order: files there are
// where a program needs them.
func refuse(dir string, kept []string) string {
	if filepath.Dir(dir) == dir {
		return "this is a whole disk, not a folder to put in order"
	}
	if home, err := os.UserHomeDir(); err == nil {
		if h, err := filepath.EvalSymlinks(home); err == nil && within(h, dir) {
			return "this folder holds everything of yours; choose one inside it, such as Downloads"
		}
	}
	for _, name := range kept {
		if name != "" && within(dir, name) {
			return "Windows or a program keeps its own files here"
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return "this folder is a project, and its files belong where they are"
	}
	return ""
}

// Kinds of file, told by how the name ends.
const (
	Picture  = "picture"
	Film     = "film"
	Sound    = "sound"
	Document = "document"
	Table    = "table"
	Slides   = "slides"
	Packed   = "packed"
	Program  = "program"
	Code     = "code"
	Other    = "other"
)

var ends = map[string]string{}

func init() {
	for kind, list := range map[string]string{
		Picture:  "jpg jpeg jpe jfif jxl png gif webp heic heif avif bmp tif tiff svg ico raw cr2 cr3 nef arw dng psd",
		Film:     "mp4 mov mkv avi webm m4v wmv mpg mpeg 3gp flv ogv vob mts m2ts srt vtt",
		Sound:    "mp3 wav m4a m4b flac aac ogg oga opus wma aif aiff amr 3ga mid midi",
		Document: "pdf doc docx docm dotx odt rtf txt md pages wps epub mobi azw3 fb2 xps djvu tex",
		Table:    "xls xlsx xlsm xlsb ods csv tsv numbers",
		Slides:   "ppt pptx pptm pps ppsx odp key",
		Packed:   "zip 7z rar tar gz tgz bz2 xz zst iso img",
		Program:  "exe msi msix msixbundle appx appxbundle bat cmd ps1 apk dmg pkg deb rpm appimage jar",
		Code:     "html htm css js ts json xml yaml yml toml py go rs java c cpp h cs php rb sh sql ipynb log",
	} {
		for _, e := range strings.Fields(list) {
			ends[e] = kind
		}
	}
}

// Kind is what kind of file a name says it is.
func Kind(name string) string {
	end := ending(name)
	if k, ok := ends[end]; ok {
		return k
	}
	// The parts of one large packed file: .z01, .r00, .001. None can be
	// opened without the others, so they go where those go.
	if len(end) == 3 && strings.Trim(end[1:], "0123456789") == "" && (strings.ContainsRune("zr", rune(end[0])) || end[0] == '0' && end != "000") {
		return Packed
	}
	return Other
}

// needed are the endings of files a program may need beside it: somebody
// unpacked one right here, and it does not start without them.
var needed = map[string]bool{"dll": true, "cab": true}

func ending(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
}

// coming are the endings a browser or another program gives a file that is
// still arriving.
var coming = map[string]bool{
	"crdownload": true, "part": true, "partial": true, "download": true, "opdownload": true,
	"tmp": true, "temp": true, "!ut": true, "aria2": true, "filepart": true, "!qb": true,
}

// split takes a name into what comes before its ending and the ending with
// its point. "report.tar.gz" ends in ".tar.gz".
func split(name string) (stem, end string) {
	end = path.Ext(name)
	stem = strings.TrimSuffix(name, end)
	if stem == "" {
		return name, ""
	}
	if strings.EqualFold(path.Ext(stem), ".tar") {
		end = stem[len(stem)-4:] + end
		stem = stem[:len(stem)-4]
	}
	return stem, end
}

// numbered is a name with a number after it, as Windows writes one. The
// longest names lose letters for it, for no disk takes a longer one.
func numbered(p string, n int) string {
	dir, name := path.Split(p)
	stem, end := split(name)
	tail := fmt.Sprintf(" (%d)%s", n, end)
	for stem != "" && nameTooLong(stem+tail) {
		_, last := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-last]
	}
	return dir + stem + tail
}

// fold is a name as Windows compares it, near enough to keep two moves of
// one plan from wanting the same name. The disk has the last word: a move
// onto a name something has is refused by it.
func fold(p string) string { return strings.ToLower(p) }

// Folder names a rule may give.
const (
	maxDeep = 3
	maxPart = 80
)

// place checks a folder a rule names and writes it with "/" between.
func place(to string) (string, error) {
	to = strings.ReplaceAll(strings.TrimSpace(to), `\`, "/")
	parts := strings.Split(to, "/")
	if to == "" {
		return "", errors.New("say which folder it goes to")
	}
	if len(parts) > maxDeep {
		return "", fmt.Errorf("a folder in a folder in a folder is deep enough; %q goes deeper", to)
	}
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if why := badName(p); why != "" {
			return "", fmt.Errorf("%q cannot be a folder's name: %s", p, why)
		}
		parts[i] = p
	}
	return strings.Join(parts, "/"), nil
}

// badName says why Windows would not take, or would quietly change, a name.
func badName(p string) string {
	switch {
	case p == "":
		return "it is empty"
	case !utf8.ValidString(p):
		return "it is not text"
	case utf8.RuneCountInString(p) > maxPart:
		return fmt.Sprintf("it is longer than %d letters", maxPart)
	case strings.HasPrefix(p, "."):
		return "it starts with a point"
	case strings.HasSuffix(p, ".") || strings.HasSuffix(p, " "):
		return "Windows drops a point or a space at the end"
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r) {
			return fmt.Sprintf("%q is not allowed in it", r)
		}
	}
	stem, _, _ := strings.Cut(strings.ToUpper(p), ".")
	stem = strings.TrimSpace(stem)
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return "Windows keeps that name for itself"
	}
	if r := []rune(stem); len(r) == 4 && (stem[:3] == "COM" || stem[:3] == "LPT") && strings.ContainsRune("0123456789¹²³", r[3]) {
		return "Windows keeps that name for itself"
	}
	return ""
}

// same reports whether a file is still the one that was looked at.
func same(fi fs.FileInfo, size int64, mod time.Time) bool {
	return fi.Mode().IsRegular() && fi.Size() == size && fi.ModTime().Equal(mod)
}
