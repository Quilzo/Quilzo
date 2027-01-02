// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/store"
)

// Every command of the program, run as somebody types it, in the home folder of
// one person with a shop that is online.
//
// testdata/everycommand.txt has a line for each, and what is to come of it: how
// it ends, what it says and what it changes, and whether the key that lets
// commands in is enough for it. The commands are taken from the program itself
// (commandsToTry), so one that is added without a line here fails. Each line is
// then tried the ways people meet it: with --json, with words that are wrong,
// while the studio is open, twice at once, ended half way, and with a full disk.

// aRow is one line of the table.
type aRow struct {
	// at is the line of the file, for who has to change it.
	at   int
	line string
	// first is what is done before, by the owner: a name for what the
	// expression finds in the answer, or none.
	first []struct{ name, find, line string }
	exit  int
	// key is who may: "key" is the key that lets commands in, and the others are
	// how somebody who has only that is refused.
	key string
	// changes is what is not as it was afterwards, and says what is said.
	changes string
	says    []string
	// asJSON is how it ends with --json, where that is another way, and raw
	// that what it writes is a document of another kind: a style sheet, a page.
	asJSON int
	raw    bool
}

// The ways a key is refused, by the words: over what it may do, in the window,
// people's own words, a server of its own, and what only a person decides,
// whatever they let in.
var keyRefusals = map[string]string{
	"over":   "is more than commands and",
	"press":  windowsPress,
	"words":  theirWords,
	"window": windowIsServer,
	"person": "person",
}

const theRows = "testdata/everycommand.txt"

// everyRow reads the table:
//
//	$ the line that is typed
//	+ a line before it        or   +name expression < a line before it
//	> how it ends, who may, what changes
//	~ an expression for what it says
//	- json N, where it ends with N when --json is added, or json raw, where what
//	  it writes is a document of another kind
//	- windows N, where it ends with N there
func everyRow(t *testing.T) []aRow {
	t.Helper()
	b, err := os.ReadFile(theRows)
	if err != nil {
		t.Fatal(err)
	}
	before := regexp.MustCompile(`^\+(\w*) (?:(.*?) < )?(.*)$`)
	var rows []aRow
	for i, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		switch {
		case l == "" || strings.HasPrefix(l, "#"):
			continue
		case strings.HasPrefix(l, "$ "):
			rows = append(rows, aRow{at: i + 1, line: l[2:], exit: -1, asJSON: -1})
			continue
		case len(rows) == 0:
			t.Fatalf("%s:%d: nothing is typed yet", theRows, i+1)
		}
		r := &rows[len(rows)-1]
		switch {
		case before.MatchString(l):
			m := before.FindStringSubmatch(l)
			r.first = append(r.first, struct{ name, find, line string }{m[1], m[2], m[3]})
		case strings.HasPrefix(l, "> "):
			var who string
			if _, err := fmt.Sscan(l[2:], &r.exit, &who); err != nil {
				t.Fatalf("%s:%d: %v", theRows, i+1, err)
			}
			r.key = who
			if f := strings.Fields(l[2:]); len(f) > 2 {
				r.changes = strings.Join(f[2:], " ")
			}
		case l == "- json raw":
			r.raw = true
		case strings.HasPrefix(l, "- windows "):
			var there int
			if _, err := fmt.Sscan(l[10:], &there); err != nil {
				t.Fatalf("%s:%d: %v", theRows, i+1, err)
			}
			if runtime.GOOS == "windows" {
				r.exit = there
			}
		case strings.HasPrefix(l, "- json "):
			if _, err := fmt.Sscan(l[7:], &r.asJSON); err != nil {
				t.Fatalf("%s:%d: %v", theRows, i+1, err)
			}
		case strings.HasPrefix(l, "~ "):
			r.says = append(r.says, l[2:])
		default:
			t.Fatalf("%s:%d: %q is not understood", theRows, i+1, l)
		}
	}
	return rows
}

// otherWords are second spellings of a word of a command, and the first. Those of
// a whole command are helpAliases.
var otherWords = map[string]string{"agent triggers": "agent trigger", "auth enroll": "auth enrol", "browser grants": "browser grant",
	"env status": "env list", "gateway provider": "gateway providers", "menu set": "menu add", "provenance status": "provenance check",
	"shield playbooks": "shield playbook"}

// firstWord is the spelling that has a line in the table.
func firstWord(c string) string {
	if first := otherWords[c]; first != "" {
		return first
	}
	for short, long := range map[string]string{" rm": " remove", " mv": " move"} {
		if before, ok := strings.CutSuffix(c, short); ok {
			return before + long
		}
	}
	return c
}

// commandsToTry is every command, with every word its code switches on, each
// with the other spellings it has after the one the table has.
func commandsToTry(t *testing.T) [][]string {
	t.Helper()
	sets := map[string][]string{"version": nil}
	add := func(c string) {
		first := firstWord(c)
		if sets[first] = sets[first]; c != first && !slices.Contains(sets[first], c) {
			sets[first] = append(sets[first], c)
		}
	}
	real := realSubcommands(t)
	for _, c := range dispatchedCommands(t) {
		if strings.HasPrefix(c, "__") || c == "help" || strings.HasPrefix(c, "-") || helpAliases[c] != "" {
			continue
		}
		add(c)
		for _, group := range real[c] {
			for _, word := range group {
				if !strings.HasPrefix(word, "-") && word != "" {
					add(c + " " + word)
				}
			}
		}
	}
	for _, c := range everyCommandLine(t) {
		// What the help says of one of them, read as if it were typed.
		if line := strings.Join(append([]string{cmp.Or(helpAliases[c[0]], c[0])}, c[1:]...), " "); line != "browser find the browser agents" {
			add(line)
		}
	}
	var out [][]string
	for _, first := range slices.Sorted(maps.Keys(sets)) {
		out = append(out, append([]string{first}, sets[first]...))
	}
	return out
}

// A command that is added has a line in the table, so that it is run the ways
// the tests below run it.
func TestEveryCommandHasALine(t *testing.T) {
	has := map[string]bool{}
	for _, r := range everyRow(t) {
		words, _ := splitLine(t, r.line)
		for reSetBefore.MatchString(words[0]) {
			words = words[1:]
		}
		for i := range words {
			has[strings.Join(words[:i+1], " ")] = true
		}
		if r.exit < 0 || r.key == "" {
			t.Errorf("%s:%d: %q says nothing of how it ends", theRows, r.at, r.line)
		}
	}
	for _, spelled := range commandsToTry(t) {
		if !has[spelled[0]] {
			t.Errorf("%q is a command and has no line in %s", spelled[0], theRows)
		}
	}
}

// Another word for a command is that command: it ends the same and changes the
// same, for everybody who wrote it in a script when it was the only one.
func TestAnotherWordForACommandIsTheSame(t *testing.T) {
	notRaced(t)
	others := map[string][]string{}
	for alias, c := range helpAliases {
		others[c] = append(others[c], alias)
	}
	for _, spelled := range commandsToTry(t) {
		if len(spelled) > 1 {
			others[spelled[0]] = append(others[spelled[0]], spelled[1:]...)
		}
	}
	// One line of each is enough, the longest way it is written in the table.
	var rows []aRow
	with := map[string]int{}
	for _, r := range everyRow(t) {
		words := strings.Fields(r.line)
		for n := range 2 {
			if c := strings.Join(words[:min(n+1, len(words))], " "); others[c] != nil && with[c] < 2 {
				with[c]++
				r.changes = c // what of it is written otherwise
				rows = append(rows, r)
			}
		}
	}
	tries(t, rows, func(t *testing.T, s *ownShop, r aRow) {
		c := r.changes
		s.ready(t, r)
		start := s.another(t, filepath.Join(t.TempDir(), "h"))
		start.words = s.words
		before := s.seen(t)
		got := s.types(t, s.owner, s.put(r.line))
		did := changedIn(before, s.seen(t))
		for _, other := range others[c] {
			o := start.another(t, filepath.Join(t.TempDir(), "h"))
			was := o.seen(t)
			line := other + strings.TrimPrefix(o.put(r.line), c)
			said := o.types(t, o.owner, line)
			if now := changedIn(was, o.seen(t)); said.code != got.code || !slices.Equal(now, did) {
				t.Errorf("%q ends with %d and changes %v; %q ends with %d and changes %v: %s", r.line, got.code, did, line, said.code, now, firstLines(said.err+said.out, 4))
			}
		}
	})
}

// shopOnce is the shop all of these are copied from.
var shopOnce struct {
	sync.Once
	*ownShop
}

func theShop(t *testing.T) *ownShop {
	t.Helper()
	shopOnce.Do(func() {
		s := openOwnShop(t)
		at, err := os.MkdirTemp("", "quilzo-shop")
		if err != nil {
			t.Fatal(err)
		}
		shopsToRemove = append(shopsToRemove, at)
		copyHome(t, at, s.home)
		s.home = at
		shopOnce.ownShop = s
	})
	if shopOnce.ownShop == nil {
		t.Fatal("there is no shop to try the commands in")
	}
	return shopOnce.ownShop
}

// copyHome is a copy of a home folder whose files are as private as they were:
// CopyFS leaves who may read each of them to the system, and a key that others
// can read is said to be so at every command.
func copyHome(t *testing.T, to, from string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(from, func(at string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, at)
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chmod(filepath.Join(to, rel), fi.Mode().Perm())
	}); err != nil {
		t.Fatal(err)
	}
}

// another is a copy of it in a folder of its own.
func (s *ownShop) another(t *testing.T, at string) *ownShop {
	t.Helper()
	copyHome(t, at, s.home)
	c := *s
	c.home, c.words = at, map[string]string{}
	for k, v := range s.words {
		c.words[k] = v
	}
	c.words["root"], c.words["files"] = c.root(), c.files()
	return &c
}

// seen is every file in the home folder, to see what changed.
func (s *ownShop) seen(t *testing.T) map[string][32]byte {
	t.Helper()
	all := map[string][32]byte{}
	if err := filepath.WalkDir(s.home, func(at string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(s.home, at)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(at)
		if err != nil {
			b = []byte(err.Error())
		}
		all[filepath.ToSlash(rel)] = sha256.Sum256(b)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

// changedIn is the names of what is not as it was. What only says that somebody
// was there is left out: the log of what was done, the last use of a token, the
// register's own notes of what it holds, and the locks.
func changedIn(before, after map[string][32]byte) []string {
	names := map[string]bool{}
	for _, all := range []map[string][32]byte{before, after} {
		for at := range all {
			if before[at] == after[at] || strings.HasSuffix(at, ".lock") {
				continue
			}
			in, isStore := strings.CutPrefix(at, startFolder+"/"+defaultRoot+"/")
			first, _, _ := strings.Cut(in, "/")
			switch {
			case isStore && (first == "side" || strings.HasPrefix(in, "audit") || in == "tokens.json" || first == "objects" || first == "reflogs" || in == "head.key" || in == "head.pub.json" || in == "register/index"):
			case isStore && first == "refs":
				names[strings.TrimPrefix(in, "refs/")] = true
			case isStore:
				names[first] = true
			case strings.HasPrefix(at, "files/"):
				p := strings.Split(at, "/")
				names["files/"+reStamped.ReplaceAllString(p[1], "{when}")] = true
			case strings.HasPrefix(at, startFolder+"/templates/"):
				names["design"] = true
			default:
				names["~/"+at] = true
			}
		}
	}
	var out []string
	for n := range names {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// reStamped is a name a command gives by the clock.
var reStamped = regexp.MustCompile(`\d{8}T\d{6}Z`)

// visitors are the changes people who visit the shop see at once, or that
// decide what they can do there.
var visitors = []string{"live", "pages-online.json", "bookings", "bookings.json", "forms.json", "business.json", "pay.json", "links.json", "letters.json", "mail.json"}

var (
	reNoWords   = regexp.MustCompile(`(?m)goroutine \d+ \[|^panic:|runtime error:|\.go:\d+|%!\w?\(|<nil>|\b0x[0-9a-f]{6,}\b|nil pointer`)
	rePutIn     = regexp.MustCompile(`\{(\w+)\}`)
	heldSecrets = sync.OnceValues(func() ([]string, error) { return shopOnce.ownShop.private() })
)

// private are the words that are in what a command must never say: the keys in
// the home folder, each string in them that is long enough to be one.
func (s *ownShop) private() ([]string, error) {
	out := []string{s.key, s.owner, strings.Repeat("k3y", 14)}
	long := regexp.MustCompile(`[A-Za-z0-9+/_=-]{24,}`)
	err := filepath.WalkDir(s.home, func(at string, d os.DirEntry, err error) error {
		name := d.Name()
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".keys") && name != "cloudflare.key" && name != "audit.key" && name != "token" {
			return err
		}
		b, err := os.ReadFile(at)
		out = append(out, long.FindAllString(string(b), -1)...)
		return err
	})
	return out, err
}

// put is a line with the names in it filled in.
func (s *ownShop) put(line string) string {
	return rePutIn.ReplaceAllStringFunc(line, func(m string) string {
		if v, ok := s.words[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

// ready does what a line wants done before it.
func (s *ownShop) ready(t *testing.T, r aRow) {
	t.Helper()
	for _, f := range r.first {
		got := s.types(t, s.owner, s.put(f.line))
		if got.code != 0 {
			t.Fatalf("%s:%d: before it, %q ends with %d: %s%s", theRows, r.at, f.line, got.code, got.out, got.err)
		}
		if f.name == "" {
			continue
		}
		m := regexp.MustCompile(f.find).FindStringSubmatch(got.out + got.err)
		if m == nil {
			t.Fatalf("%s:%d: %q says no %s: %s%s", theRows, r.at, f.line, f.name, got.out, got.err)
		}
		s.words[f.name] = m[1]
	}
}

// well holds what was said to what everything here says: words, and no more
// than somebody may know.
func well(t *testing.T, what string, got lineSaid) {
	t.Helper()
	all := got.out + got.err
	if m := reNoWords.FindString(all); m != "" {
		t.Errorf("%s: that is not for people: %q in\n%s", what, m, firstLines(all, 12))
	}
	secrets, err := heldSecrets()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if strings.Contains(all, secret) {
			t.Errorf("%s: it says a secret", what)
		}
	}
	if got.code != goesOn && (got.code < 0 || got.code > 5) {
		t.Errorf("%s: it ends with %d, which the help does not know", what, got.code)
	}
	if got.code == 0 && strings.TrimSpace(all) == "" {
		t.Errorf("%s: it goes well and says nothing", what)
	}
	if got.code != 0 && got.code != goesOn && strings.TrimSpace(got.err) == "" {
		t.Errorf("%s: it ends with %d and does not say why: %s", what, got.code, firstLines(got.out, 3))
	}
}

// whole is that nothing in the web app is broken: every record is there as it
// was filed, and every file of the program's own can be read.
func (s *ownShop) whole(t *testing.T, what string) {
	t.Helper()
	st, err := store.Open(s.root())
	if err != nil {
		t.Errorf("%s: the web app does not open: %v", what, err)
		return
	}
	if _, err := st.Verify(); err != nil {
		t.Errorf("%s: the web app is broken: %v", what, err)
	}
	files, err := filepath.Glob(filepath.Join(s.root(), "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if b, err := os.ReadFile(f); err != nil || !json.Valid(b) {
			t.Errorf("%s: %s is broken: %v", what, filepath.Base(f), err)
		}
	}
}

// tries runs do for every row, as many at once as there are processors, each in
// a copy of the shop.
func tries(t *testing.T, rows []aRow, do func(t *testing.T, s *ownShop, r aRow)) {
	t.Helper()
	shop := theShop(t)
	if _, err := heldSecrets(); err != nil {
		t.Fatal(err)
	}
	shop.words["ai"] = anAI(t)
	if only := os.Getenv("QUILZO_LINES"); only != "" {
		rows = slices.DeleteFunc(slices.Clone(rows), func(r aRow) bool { return !regexp.MustCompile(only).MatchString(r.line) })
	}
	var wg sync.WaitGroup
	room := make(chan struct{}, runtime.GOMAXPROCS(0))
	for _, r := range rows {
		room <- struct{}{}
		wg.Go(func() {
			defer func() { <-room }()
			t.Run(fmt.Sprintf("%d %s", r.at, r.line), func(t *testing.T) {
				at, err := os.MkdirTemp("", "q")
				if err != nil {
					t.Fatal(err)
				}
				defer os.RemoveAll(at)
				s := shop.another(t, filepath.Join(at, "h"))
				if r.exit == goesOn {
					s.wait = serverSays
				}
				do(t, s, r)
			})
		})
	}
	wg.Wait()
}

// anAI is the address of one that does what it is asked, in the fewest words: it
// translates, draws, speaks and writes down, and an agent that is to remember
// something, or to take minutes, does so once. To anything else it says the
// same, which for some is no answer.
func anAI(t *testing.T) string {
	t.Helper()
	picture := base64.StdEncoding.EncodeToString(smallPNG(t))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "transcriptions":
			fmt.Fprint(w, "WEBVTT\n\n00:00.000 --> 00:02.000\nA blue cup.\n")
			return
		case "speech":
			w.Write(append([]byte{0xFF, 0xFB, 0x90, 0x64}, make([]byte, 400)...))
			return
		case "generations":
			fmt.Fprintf(w, `{"data":[{"b64_json":%q}]}`, picture)
			return
		}
		var asked struct {
			Messages []struct{ Content string }
		}
		json.NewDecoder(r.Body).Decode(&asked)
		var told, wish string
		if n := len(asked.Messages); n > 0 {
			told, wish = asked.Messages[0].Content, asked.Messages[n-1].Content
		}
		say := `{"op":"done","say":"We are closed on Sunday."}`
		begins := strings.Contains(wish, "Nothing has been done yet")
		switch {
		case strings.HasPrefix(told, "You translate"):
			var words []string
			json.Unmarshal([]byte(wish), &words)
			for i := range words {
				words[i] = "FR " + words[i]
			}
			b, _ := json.Marshal(words)
			say = string(b)
		case strings.Contains(wish, "closed on Monday"):
			say = `{"pages":{"about":{"title":"About us","body":"We are closed on Monday."}}}`
		case begins && strings.Contains(wish, "remember that"):
			say = `{"op":"remember","input":{"text":"The owner likes tea"}}`
		case begins && strings.Contains(told, "propose_minute"):
			say = fmt.Sprintf(`{"op":"propose_minute","input":{"id":%q,"kind":"decision","text":"The blue cups come off the shelf.","anchors":[1]}}`,
				regexp.MustCompile(`\b[0-9a-f]{16}\b`).FindString(wish))
		}
		b, _ := json.Marshal(say)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%s}}]}`, b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

// said is a line of the survey: what was seen, for who writes the table.
var survey = struct {
	sync.Mutex
	io.Writer
}{}

func surveyed(format string, a ...any) {
	survey.Lock()
	defer survey.Unlock()
	if survey.Writer == nil {
		if at := os.Getenv("QUILZO_SURVEY"); at != "" {
			f, err := os.OpenFile(at, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				return
			}
			survey.Writer = f
		} else {
			survey.Writer = io.Discard
		}
	}
	fmt.Fprintf(survey.Writer, format, a...)
}

// onlyJSON is whether what is written for a program is nothing or one document.
func onlyJSON(out string) bool {
	if strings.TrimSpace(out) == "" {
		return true
	}
	dec := json.NewDecoder(strings.NewReader(out))
	var doc any
	if dec.Decode(&doc) != nil {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

// Every command does what its line says, for its owner.
func TestEveryCommandDoesWhatItSays(t *testing.T) {
	tries(t, everyRow(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		before := s.seen(t)
		got := s.types(t, s.owner, s.put(r.line))
		did := strings.Join(changedIn(before, s.seen(t)), " ")
		surveyed("%s", surveyOf("owner", r, got, did))
		if r.exit < 0 && os.Getenv("QUILZO_SURVEY") != "" {
			return
		}
		well(t, r.line, got)
		// Whoever types something is told that it was done.
		if got.code == 0 && strings.TrimSpace(got.out+got.err) == "" {
			t.Errorf("%s:%d: it ends well and says nothing", theRows, r.at)
		}
		if got.code != r.exit {
			t.Errorf("%s:%d: it ends with %d, and not with %d: %s", theRows, r.at, got.code, r.exit, firstLines(got.err+got.out, 6))
		}
		if did != r.changes {
			t.Errorf("%s:%d: it changed %q, and not %q", theRows, r.at, did, r.changes)
		}
		for _, want := range r.says {
			if !regexp.MustCompile("(?s)" + s.put(want)).MatchString(got.out + got.err) {
				t.Errorf("%s:%d: it does not say %q: %s", theRows, r.at, want, firstLines(got.err+got.out, 12))
			}
		}
		s.whole(t, r.line)
	})
}

func surveyOf(who string, r aRow, got lineSaid, did string) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%05d %s %s\n%05d %s > %d [%s]\n", r.at, who, r.line, r.at, who, got.code, did)
	for _, part := range []struct{ tag, text string }{{"", got.out}, {"E ", got.err}} {
		for i, l := range strings.Split(strings.TrimRight(part.text, "\n"), "\n") {
			if i == 30 {
				fmt.Fprintf(&b, "%05d %s   %s...\n", r.at, who, part.tag)
				break
			}
			if l != "" {
				fmt.Fprintf(&b, "%05d %s   %s%.260s\n", r.at, who, part.tag, l)
			}
		}
	}
	return b.String()
}

// With the key that lets commands in, a command does the same or is refused in
// one sentence that says where it is done, and what visitors see stays as it is.
func TestTheKeyReachesAsFarAsItSays(t *testing.T) {
	notRaced(t)
	tries(t, everyRow(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		before := s.seen(t)
		got := s.types(t, "", s.put(r.line))
		did := changedIn(before, s.seen(t))
		surveyed("%s", surveyOf("key", r, got, strings.Join(did, " ")))
		if r.exit < 0 && os.Getenv("QUILZO_SURVEY") != "" {
			return
		}
		well(t, r.line, got)
		if say, refused := keyRefusals[r.key]; refused {
			if got.code != 3 || !strings.Contains(got.err, say) || len(did) > 0 {
				t.Errorf("%s:%d: it is to be refused as %s: it ends with %d, changed %v: %s", theRows, r.at, r.key, got.code, did, firstLines(got.err+got.out, 4))
			}
			return
		}
		if got.code != r.exit {
			t.Errorf("%s:%d: it ends with %d, and not with %d: %s", theRows, r.at, got.code, r.exit, firstLines(got.err+got.out, 4))
		}
		for _, d := range did {
			if slices.Contains(visitors, d) {
				t.Errorf("%s:%d: visitors see that at once, and nobody pressed Yes: %s", theRows, r.at, d)
			}
		}
	})
}

// With --json a command writes one document or nothing where programs read.
func TestEveryCommandWritesForPrograms(t *testing.T) {
	notRaced(t)
	tries(t, everyRow(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		line, rest, piped := strings.Cut(s.put(r.line), " <<< ")
		if before, after, ok := strings.Cut(line, " -- "); ok {
			line = before + " --json -- " + after
		} else {
			line += " --json"
		}
		if piped {
			line += " <<< " + rest
		}
		got := s.types(t, s.owner, line)
		empty := ""
		if got.code == 0 && strings.TrimSpace(got.out) == "" {
			empty = " EMPTY"
		}
		surveyed("%s", surveyOf("json"+empty, r, got, ""))
		if r.exit < 0 && os.Getenv("QUILZO_SURVEY") != "" && onlyJSON(got.out) {
			return
		}
		well(t, line, got)
		want := r.exit
		if r.asJSON >= 0 {
			want = r.asJSON
		}
		raw := r.raw || r.exit == goesOn
		if got.code == 0 && !raw && strings.TrimSpace(got.out) == "" {
			t.Errorf("%s:%d: with --json it writes nothing where programs read", theRows, r.at)
		}
		if !raw && !onlyJSON(got.out) {
			t.Errorf("%s:%d: with --json it writes words: %s", theRows, r.at, firstLines(got.out, 4))
		}
		if got.code != want && r.exit >= 0 {
			t.Errorf("%s:%d: with --json it ends with %d, and not with %d: %s", theRows, r.at, got.code, want, firstLines(got.err, 4))
		}
	})
}

// What is said to be typed can be typed: the prompt most people have on Windows
// takes no "&&" between two commands, and no "\" where a line goes on.
func TestNoLineToTypeJoinsTwoCommands(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 50 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, at := range files {
		if strings.HasSuffix(at, "_test.go") {
			continue
		}
		b, err := os.ReadFile(at)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range strings.Split(string(b), "\n") {
			if strings.Contains(l, "&& quilzo") {
				t.Errorf("%s:%d: two commands on one line: %s", at, i+1, strings.TrimSpace(l))
			}
			if strings.Contains(l, `\\\n`) && !strings.HasPrefix(strings.TrimSpace(l), "//") {
				t.Errorf("%s:%d: a line that goes on after a \\: %s", at, i+1, strings.TrimSpace(l))
			}
		}
	}
}

// A command typed alone that says what one of its words says is asked what
// that word is asked. Somebody who may read the list was refused it bare.
func TestABareCommandIsItsList(t *testing.T) {
	notRaced(t)
	var rows []aRow
	for _, c := range dispatchedCommands(t) {
		if _, isNeed := commandNeeds[c]; isNeed && helpAliases[c] == "" && !strings.HasPrefix(c, "__") && !serves[c] {
			rows = append(rows, aRow{line: c})
		}
	}
	words := realSubcommands(t)
	// What changes from one second to the next is no difference.
	same := func(s lineSaid) string {
		return regexp.MustCompile(`[0-9a-f]{12,}|\d+`).ReplaceAllString(s.out, "#")
	}
	tries(t, rows, func(t *testing.T, s *ownShop, r aRow) {
		bare := s.types(t, s.owner, r.line)
		is := bareRuns[r.line]
		if bare.code != 0 && is == "" || strings.Contains(bare.out, "quilzo "+r.line+" — ") {
			return
		}
		for _, group := range words[r.line] {
			for _, word := range group {
				if word != is && !slices.Contains([]string{"list", "status", "show", "check", "scan", "summary", "kinds", "scopes", "starters", "posture", "tree", "report"}, word) {
					continue
				}
				got := s.types(t, s.owner, r.line+" "+word)
				if same(got) != same(bare) || got.code != bare.code {
					if word == is {
						t.Errorf("bareRuns has %s as its %s, and they do not say the same:\n%s\n%s", r.line, word, firstLines(bare.out+bare.err, 6), firstLines(got.out+got.err, 6))
					}
					continue
				}
				alone, _ := lookupNeed(r.line, nil)
				with, _ := lookupNeed(r.line, []string{word})
				if alone.action != with.action || !slices.Equal(alone.or, with.or) {
					t.Errorf("%q says what %q says and asks for %s, and not for %s", r.line, r.line+" "+word, alone.action, with.action)
				}
			}
		}
	})
}

// serves are the commands that go on until they are stopped.
var serves = map[string]bool{"serve": true, "start": true, "studio": true, "site": true, "mcp": true}

// lineTakes is how long a line may take, and goesOn is how one ends that is not
// over by then: a server, which goes on until it is stopped. It has only as
// long as it takes to say that it is there.
const (
	lineTakes  = 90 * time.Second
	serverSays = 6 * time.Second
	goesOn     = 99
)
