// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// The commands the ways things go wrong: with words that are not meant, while
// the window is open, twice at once, and ended half way.

// raced is that this program was built to look for races (raced_test.go).
var raced bool

// notRaced leaves a test out of a build that looks for races. Each command is a
// program of its own, and takes ten times as long there: that every one runs
// once (TestEveryCommandDoesWhatItSays) is what there is to find.
func notRaced(t *testing.T) {
	t.Helper()
	if raced || testing.Short() {
		t.Skip("every command was looked at for races once")
	}
}

// besides is what a command writes down for the program itself, on the way to
// what it was asked: it does that without it, it is written the next time, and
// the window writes it too.
var besides = []string{"register", "self", "events"}

// whatWrites is the rows that change something: one of each command, which are
// the ones that can leave half of it behind.
func whatWrites(t *testing.T) []aRow {
	t.Helper()
	var rows []aRow
	has := map[string]bool{}
	for _, r := range everyRow(t) {
		words := strings.Fields(r.line)
		c := strings.Join(words[:min(2, len(words))], " ")
		if r.changes == "" || r.exit != 0 || has[c] {
			continue
		}
		has[c] = true
		rows = append(rows, r)
	}
	return rows
}

// doneAlready is whether a line that is typed again is refused because the time
// before did it: what it takes away is gone, and what it makes is there.
func doneAlready(got lineSaid) bool {
	return got.code > 0 && got.code <= 4 && strings.TrimSpace(got.err) != ""
}

// reOnlyForPrograms is what the system and the libraries say, which tells
// nobody what to do.
var reOnlyForPrograms = regexp.MustCompile(`no such file or directory|cannot find the (?:file|path)|unexpected end of JSON input|invalid character|\bEOF\b|: is a directory|Incorrect function` +
	`|flag provided but not|flag needs an argument|parse error|invalid (?:boolean )?value|connection refused|actively refused it|no such host`)

// A command typed with no words, or with words nobody meant, says what it wants
// and breaks nothing.
func TestEveryCommandTakesWrongWords(t *testing.T) {
	notRaced(t)
	var rows []aRow
	for _, c := range commandsToTry(t) {
		if first, _, _ := strings.Cut(c[0], " "); !serves[first] {
			rows = append(rows, aRow{line: c[0]})
		}
	}
	odd := []string{
		``,
		`"it's a \"blue\" cup"`,
		`"नेपाल को पसल"`,
		`no/such/file.txt`,
		`empty.txt`,
		`--zzflag`,
		`../../elsewhere`,
		`photo.png`,
		`.`,
		`""`,
	}
	tries(t, rows, func(t *testing.T, s *ownShop, r aRow) {
		if err := os.WriteFile(filepath.Join(s.files(), "empty.txt"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, o := range odd {
			line := strings.TrimSpace(r.line + " " + o)
			got := s.types(t, s.owner, line)
			surveyed("%s", surveyOf("odd", aRow{line: line}, got, ""))
			well(t, line, got)
			if got.code == goesOn {
				t.Errorf("%q goes on and on", line)
			}
			if m := reOnlyForPrograms.FindString(got.err); m != "" {
				t.Errorf("%q answers in the system's words, %q: %s", line, m, firstLines(got.err, 3))
			}
			s.whole(t, line)
		}
	})
}

// asOne has what a program starts end with it, and endAll ends them: the window's
// program runs the site as another one, which would go on for a while and keep
// its files open (everycommandfull_linux_test.go, everycommandprompt_windows_test.go).
var (
	asOne  = func(*exec.Cmd) {}
	endAll = func(c *exec.Cmd) { c.Process.Kill() }
)

// opened is the window's program, running over this shop as it does when the
// window is open, until the test is over.
func (s *ownShop) opened(t *testing.T) (stop func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "quilzo-main", "--token", s.owner, "start", "--open=false", "--addr", "127.0.0.1:0", "--site-addr", "127.0.0.1:0")
	cmd.Dir = s.files()
	cmd.Env = append(append(os.Environ(), homeEnv(s.home)...), "QUILZO_TOKEN=", "NO_COLOR=1")
	var said saidSoFar
	cmd.Stdout, cmd.Stderr = &said, &said
	cmd.WaitDelay = time.Second
	asOne(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	go func() { defer close(over); cmd.Wait() }()
	stop = sync.OnceFunc(func() {
		endAll(cmd)
		<-over
	})
	t.Cleanup(stop)
	for end := time.Now().Add(30 * time.Second); !strings.Contains(said.String(), "Kept in"); {
		select {
		case <-over:
			t.Fatalf("the window does not open: %s", said.String())
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(end) {
			t.Fatalf("the window does not open in time: %s", said.String())
		}
	}
	return stop
}

// saidSoFar is what a program that is still running wrote.
type saidSoFar struct {
	sync.Mutex
	bytes.Buffer
}

func (s *saidSoFar) Write(b []byte) (int, error) {
	s.Lock()
	defer s.Unlock()
	return s.Buffer.Write(b)
}

func (s *saidSoFar) String() string {
	s.Lock()
	defer s.Unlock()
	return s.Buffer.String()
}

// While the window is open a command does what it does without it.
func TestEveryCommandWhileTheWindowIsOpen(t *testing.T) {
	notRaced(t)
	// A web app under a key opens with it, which is in the line and not here.
	rows := slices.DeleteFunc(whatWrites(t), func(r aRow) bool { return strings.HasPrefix(r.line, "QUILZO_KEY_FILE=") })
	tries(t, rows, func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		stop := s.opened(t)
		before := s.seen(t)
		got := s.types(t, s.owner, s.put(r.line))
		did := changedIn(before, s.seen(t))
		well(t, r.line, got)
		if got.code != r.exit {
			t.Errorf("%s:%d: with the window open it ends with %d, and not with %d: %s", theRows, r.at, got.code, r.exit, firstLines(got.err+got.out, 4))
		}
		for _, want := range strings.Fields(r.changes) {
			if !slices.Contains(did, want) && !slices.Contains(besides, want) {
				t.Errorf("%s:%d: with the window open it does not change %s: %v", theRows, r.at, want, did)
			}
		}
		stop()
		s.whole(t, r.line)
	})
}

// Two of the same at once each end as one does, or say why not, and leave the
// web app whole.
func TestEveryCommandTwiceAtOnce(t *testing.T) {
	notRaced(t)
	tries(t, whatWrites(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		var got [2]lineSaid
		var both sync.WaitGroup
		for i := range got {
			both.Go(func() { got[i] = s.types(t, s.owner, s.put(r.line)) })
		}
		both.Wait()
		well(t, r.line, got[0])
		well(t, r.line, got[1])
		if got[0].code != r.exit && got[1].code != r.exit {
			t.Errorf("%s:%d: neither of two ends with %d: %s%s", theRows, r.at, r.exit, firstLines(got[0].err, 4), firstLines(got[1].err, 4))
		}
		s.whole(t, r.line)
	})
}

// A command that is ended half way, as by a computer that is switched off,
// leaves the web app whole, and typed again it does what it is for.
func TestEveryCommandEndedHalfWay(t *testing.T) {
	notRaced(t)
	tries(t, whatWrites(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		once := s.another(t, filepath.Join(t.TempDir(), "h"))
		begin := time.Now()
		once.types(t, once.owner, once.put(r.line))
		takes := time.Since(begin)
		for _, part := range []float64{0.5, 0.75, 0.9} {
			s.wait = max(time.Duration(float64(takes)*part), time.Millisecond)
			s.types(t, s.owner, s.put(r.line))
			s.whole(t, fmt.Sprintf("%s:%d: %s, ended after %v of %v", theRows, r.at, r.line, s.wait, takes))
		}
		s.wait = 0
		got := s.types(t, s.owner, s.put(r.line))
		well(t, r.line, got)
		if got.code != r.exit && !doneAlready(got) {
			t.Errorf("%s:%d: typed again it ends with %d: %s", theRows, r.at, got.code, firstLines(got.err, 4))
		}
		s.whole(t, r.line)
	})
}

// A file written by a program on Windows is read like any other: with the line
// ends it has there, with the mark some of them put in front, and in the two
// bytes a letter that the older prompt writes with ">".
func TestFilesAsWindowsWritesThem(t *testing.T) {
	notRaced(t)
	files, err := filepath.Glob(filepath.Join("testdata", "everycommand", "*.*"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		// A picture and a face are no text, and a program is read by its own.
		if n := filepath.Base(f); !slices.Contains([]string{".png", ".woff2", ".sh", ".py"}, filepath.Ext(n)) {
			names = append(names, n)
		}
	}
	var rows []aRow
	for _, r := range everyRow(t) {
		if r.exit == 0 && slices.ContainsFunc(names, func(n string) bool { return strings.Contains(r.line, n) }) {
			rows = append(rows, r)
		}
	}
	if len(rows) < 10 {
		t.Fatalf("only %d lines read a file", len(rows))
	}
	tries(t, rows, func(t *testing.T, s *ownShop, r aRow) {
		for how, as := range map[string]func([]byte) []byte{"CRLF": asCRLF, "a mark in front": func(b []byte) []byte { return append([]byte("\xef\xbb\xbf"), asCRLF(b)...) }, "two bytes a letter": asUTF16} {
			o := s.another(t, filepath.Join(t.TempDir(), "h"))
			for _, n := range names {
				b, err := os.ReadFile(filepath.Join("testdata", "everycommand", n))
				if err == nil {
					err = os.WriteFile(filepath.Join(o.files(), n), as(b), 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range r.first {
				if got := o.types(t, o.owner, o.put(f.line)); f.name != "" {
					if m := regexp.MustCompile(f.find).FindStringSubmatch(got.out); m != nil {
						o.words[f.name] = m[1]
					}
				}
			}
			got := o.types(t, o.owner, o.put(r.line))
			well(t, r.line, got)
			if got.code != r.exit && (how != "two bytes a letter" || !strings.Contains(got.err, "UTF-8")) {
				t.Errorf("%s:%d: with %s %q ends with %d: %s", theRows, r.at, how, r.line, got.code, firstLines(got.err+got.out, 4))
			}
		}
	})
}

func asCRLF(b []byte) []byte {
	return bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
}

func asUTF16(b []byte) []byte {
	out := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(string(asCRLF(b)))) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// What is wrong with a file somebody named is said in words, whichever system
// it is, and a script can tell a file that is not there from one that is wrong.
func TestWhatIsWrongWithAFileIsSaidInWords(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, holds := range map[string]string{"empty.json": "", "photo.png": "\x89PNG\r\n", "wrong.json": `{"a": ]`, "sub/x": "x"} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(holds), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reads := func(name string) error {
		b, err := atomicfile.Read(name)
		if err != nil {
			return err
		}
		var v any
		return json.Unmarshal(b, &v)
	}
	stat := func(name string) error { _, err := os.Stat(name); return err }
	full := fmt.Errorf("writing a.json: write .a.json.123: %w", errors.New("no space left on device"))
	for _, c := range []struct {
		err   error
		typed string
		says  string
		exit  int
	}{
		{reads("nope.json"), "nope.json", `there is no file "nope.json" in this folder`, 4},
		{reads("nowhere/x.json"), "nowhere/x.json", `there is no folder "nowhere" in this folder`, 4},
		{reads(""), "", `the name of a file is wanted here, and "" is empty`, 2},
		{stat(""), "", `the name of a file is wanted here, and "" is empty`, 2},
		{reads("empty.json"), "page=empty.json", `there is nothing in the file "empty.json"`, 1},
		{reads("photo.png"), "photo.png", "it is not JSON, and that is wanted here", 1},
		{reads("wrong.json"), "wrong.json", "invalid character ']'", 1},
		{reads("sub"), "sub", `"sub" is a folder, and a file is wanted here`, 2},
		{inGerman{syscall.ENOSPC}, "a.json", "there is no room left on this disk", 1},
		{full, "a.json", "there is no room left on this disk, so it was not done. Make some room, and type it again", 1},
	} {
		typed := []string{"add", c.typed}
		got := noRoomLeft(fileHasNothing(fileNotThere(c.err, typed), typed))
		if got == nil || !strings.Contains(got.Error(), c.says) || exitCode(got) != c.exit {
			t.Errorf("%q: %q ends with %d", c.typed, got, exitCode(got))
		}
	}
}

// A backup whose computer went off half way leaves a part behind, which goes
// with the next one a day later, and no other file does.
func TestTheLeftOverPartOfABackupGoes(t *testing.T) {
	s := theShop(t).another(t, filepath.Join(t.TempDir(), "h"))
	old := time.Now().Add(-25 * time.Hour)
	for name, goes := range map[string]bool{"copy.qzb.1.qzb.part": true, "other.qzb.1.qzb.part": false, "copy.qzb.notes": false} {
		at := filepath.Join(s.files(), name)
		if err := os.WriteFile(at, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(at, old, old); err != nil {
			t.Fatal(err)
		}
		if got := s.types(t, s.owner, "QUILZO_BACKUP_KEY="+strings.Repeat("A", 43)+"= backup create copy.qzb"); got.code != 0 {
			t.Fatalf("%d %s", got.code, got.err)
		}
		if fileExists(at) == goes {
			t.Errorf("%s is there: %v", name, !goes)
		}
	}
}

// A flag that is wrong is said in the words of the help: "flag provided but not
// defined: -note" and "invalid value "soon" for flag -limit: parse error" are
// for who writes a program.
func TestAWrongFlagIsSaidInWords(t *testing.T) {
	root, token := accessStore(t)
	for _, c := range []struct {
		line []string
		says string
	}{
		{[]string{"register", "list", "control", "--note", "x"}, "usage: quilzo register list does not take --note"},
		{[]string{"register", "list", "control", "--limit", "soon"}, `usage: --limit takes a whole number, and not "soon"`},
		{[]string{"register", "list", "control", "--limit"}, "usage: --limit needs something after it"},
		{[]string{"person", "erase", "ann@example.com", "--yes=perhaps"}, `usage: --yes is on when it is typed, and "perhaps" cannot follow it`},
		{[]string{"shield", "block", "203.0.113.0/24", "--where", "site", "--for", "soon", "--reason", "x"}, "--for"},
	} {
		_, e, code := cliRun(t, root, token, c.line...)
		if code != 2 || !strings.Contains(e, c.says) || reOnlyForPrograms.MatchString(e) {
			t.Errorf("quilzo %s: %d, %q is not in\n%s", strings.Join(c.line, " "), code, c.says, firstLines(e, 3))
		}
	}
}

// A server that is not there is said with what to look at, whatever the system
// calls it.
func TestAServerThatIsNotThereIsSaidInWords(t *testing.T) {
	nobody, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := nobody.Addr().String()
	nobody.Close()
	_, err = net.DialTimeout("tcp", at, 10*time.Second)
	if err == nil {
		t.Skip("something answers there")
	}
	said := nobodyAnswers(fmt.Errorf("the letter did not go: %w", err)).Error()
	if !strings.HasPrefix(said, "the letter did not go: ") || !strings.Contains(said, at+" does not answer: look whether") || reOnlyForPrograms.MatchString(said) {
		t.Errorf("it says %q", said)
	}
	said = nobodyAnswers(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "shop.example"}}).Error()
	if !strings.Contains(said, "shop.example is not found: look whether") || reOnlyForPrograms.MatchString(said) {
		t.Errorf("a name nobody has: %q", said)
	}
	if other := errors.New("no"); nobodyAnswers(other) != other || nobodyAnswers(nil) != nil {
		t.Error("another error is changed")
	}
}

// inGerman is what a system says in another language.
type inGerman struct{ error }

func (inGerman) Error() string {
	return "Es steht nicht genug Speicherplatz auf dem Datenträger zur Verfügung."
}
func (g inGerman) Unwrap() error { return g.error }
