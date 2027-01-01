// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/tidy"
)

func TestMain(m *testing.M) {
	openFolder = tidy.OpenMade
	os.Exit(m.Run())
}

// TestMadeIsForTests holds that nothing but a test opens a folder without
// the look at whose it is.
func TestMadeIsForTests(t *testing.T) {
	_ = filepath.WalkDir("../..", func(p string, e os.DirEntry, err error) error {
		if err == nil && e.IsDir() && (e.Name() == "themes" || e.Name() == ".git" || e.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if err != nil || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasSuffix(filepath.ToSlash(p), "internal/tidy/tidy.go") {
			return nil
		}
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "OpenMade") {
			t.Errorf("%s opens a folder without asking whose it is", p)
		}
		return nil
	})
}

var now = time.Date(2026, 12, 31, 19, 30, 0, 0, time.Local)

// shelf is a folder as people have it.
func shelf(t testing.TB) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Downloads")
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10\x00\x00\x00\x10" + strings.Repeat("x", 64)
	for name, s := range map[string]string{
		"Invoice 2041.txt":           "Invoice number 2041. Amount due 40. Bill to: Asha.",
		"electricity bill march.txt": "a bill",
		"statement_jan.csv":          "Account number, Opening balance, Closing balance",
		"boarding pass KTM.txt":      "Passenger, departure, gate",
		"IMG_0001.png":               png + "1",
		"IMG_0001 (1).png":           png + "1",
		"IMG_0002.jpg":               "2",
		"holiday.mp4":                "film",
		"setup.exe":                  "MZ",
		"photos.zip":                 "PK",
		"scan0007.txt":               "Dear Asha, thank you for coming on Sunday.",
		"notes &lt;b&gt; old.txt":    "a note",
		"what.xyz":                   "?",
	} {
		put(t, dir, name, s, now.Add(-90*24*time.Hour))
	}
	put(t, dir, "new today.png", png+"3", now.Add(-time.Hour))
	return dir
}

func put(t testing.TB, dir, name, s string, at time.Time) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	born(t, p, at)
}

// person is somebody at the screen, who can do what the page offers.
type person struct {
	t      *testing.T
	d      *Desk
	h      http.Handler
	page   string
	at     string
	asks   []string // what the computer was told to open or show
	was    map[string]string
	cleans bool
}

func (p *person) Open(path string) error { p.asks = append(p.asks, "open "+path); return nil }
func (p *person) Show(path string) error { p.asks = append(p.asks, "show "+path); return nil }

func (p *person) Cleans() bool        { return p.cleans }
func (p *person) CleanSetting() error { p.asks = append(p.asks, "setting"); return nil }

func sit(t *testing.T, dir, state string) *person {
	t.Helper()
	p := &person{t: t, at: "/"}
	d, err := New(Options{State: state, Folder: dir, Shell: p, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	p.d, p.h = d, d.Handler()
	p.go_("/")
	return p
}

func (p *person) go_(at string) *person {
	p.t.Helper()
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, httptest.NewRequest("GET", at, nil))
	if w.Code != 200 {
		p.t.Fatalf("%s: %d %s", at, w.Code, w.Body)
	}
	p.page, p.at = w.Body.String(), at
	// Whatever a test does, no page speaks as programs do among themselves.
	if s := ofPrograms.FindString(p.text()); s != "" {
		p.t.Errorf("%s says %q:\n…%s", at, s, end(p.text()))
	}
	return p
}

var ofPrograms = regexp.MustCompile(`(?i)%!|<nil>|\bnil\b|context (canceled|deadline)|no such file|file does not exist|invalid argument|permission denied|access is denied|the system cannot|errno|0x[0-9a-f]+|\.go:|goroutine|\{(year|month)\}|unexpected end of JSON`)

// press finds a button by what it says, or is called, and presses it with
// all its form holds. It waits for the work that begins.
func (p *person) press(says string) *person {
	p.t.Helper()
	for _, f := range regexp.MustCompile(`(?s)<form[^>]*action="([^"]+)"[^>]*>(.*?)</form>`).FindAllStringSubmatch(p.page, -1) {
		b := regexp.MustCompile(`(?s)<button([^>]*)>(.*?)</button>`).FindStringSubmatch(f[2])
		if b == nil {
			continue
		}
		text := strings.TrimSpace(html.UnescapeString(regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(b[2], "")))
		if l := attr(b[1], "aria-label"); l != "" {
			text = l // what it is called is what a reader hears
		}
		if text != says {
			continue
		}
		v := url.Values{}
		for _, i := range regexp.MustCompile(`<input([^>]*)>`).FindAllStringSubmatch(f[2], -1) {
			v.Set(attr(i[1], "name"), attr(i[1], "value"))
		}
		if n := attr(b[1], "name"); n != "" {
			v.Set(n, attr(b[1], "value"))
		}
		return p.send(f[1], v)
	}
	p.t.Fatalf("no button says %q on\n%s", says, p.text())
	return p
}

func attr(tag, name string) string {
	if m := regexp.MustCompile(` ` + name + `="([^"]*)"`).FindStringSubmatch(" " + tag); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

func (p *person) send(to string, v url.Values) *person {
	p.t.Helper()
	r := httptest.NewRequest("POST", to, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		p.t.Fatalf("%s: %d %s", to, w.Code, w.Body)
	}
	p.d.idle.Wait()
	p.go_(w.Header().Get("Location"))
	p.at = strings.TrimSuffix(p.at, "?told")
	return p
}

func (p *person) say(s string) *person {
	p.t.Helper()
	return p.send("/say", url.Values{"key": {p.d.key}, "at": {"/"}, "text": {s}})
}

// text is what the page says, without how.
func (p *person) text() string { return inWords(p.page) }

func inWords(page string) string {
	s := regexp.MustCompile(`(?s)<svg.*?</svg>|<(style|script).*?</(style|script)>`).ReplaceAllString(page, " ")
	s = regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

func (p *person) sees(want ...string) *person {
	p.t.Helper()
	for _, w := range want {
		if !strings.Contains(p.text(), w) {
			p.t.Fatalf("the page does not say %q:\n…%s", w, end(p.text()))
		}
	}
	return p
}

func (p *person) misses(not ...string) *person {
	p.t.Helper()
	for _, w := range not {
		if strings.Contains(p.text(), w) {
			p.t.Fatalf("the page says %q:\n…%s", w, end(p.text()))
		}
	}
	return p
}

func end(s string) string { return s[max(0, len(s)-700):] }

func tree(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			rel, _ := filepath.Rel(dir, p)
			out[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	})
	return out
}

func same(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestSortingByPressing(t *testing.T) {
	dir := shelf(t)
	before := tree(t, dir)
	p := sit(t, dir, t.TempDir())
	p.sees("Good evening.", "There are 14 files in your Downloads.", "nothing moves until you say yes", "Your files stay on this PC.")

	p.press("Show me").sees("I would put away 10 files. Nothing has moved yet.", "Bills and receipts", "Second copies",
		"I could not tell what 3 files are, so they stay.", "4 files stay where they are", "it is new")
	if !same(before, tree(t, dir)) {
		t.Fatal("looking moved something")
	}
	if strings.Contains(p.page, "notes &lt;b&gt; old") {
		t.Fatal("a file's name was put in the page as it is")
	}

	p.press("Put Programs away").sees("I would put away 9 files.", "these stay")
	p.press("Leave holiday.mp4 here").sees("I would put away 8 files.", "stays where it is")
	p.press("Put away 8 files").sees("Done. 8 files are put away. None is missing.")
	got := tree(t, dir)
	if len(got) != len(before) || got["setup.exe"] == "" || got["holiday.mp4"] == "" || got["Bills and receipts/2026/Invoice 2041.txt"] == "" {
		t.Fatal(got)
	}

	p.press("Put Invoice 2041.txt back").sees("“Invoice 2041.txt” is back where it was.")
	if tree(t, dir)["Invoice 2041.txt"] == "" {
		t.Fatal("it is not back")
	}
	p.go_("/did").sees("What I did", "today at 19:30", "back where it was")
	p.press("Put these 7 back")
	if p.at != "/did" {
		t.Fatalf("it went to %s", p.at)
	}
	p.sees("all back")
	if !same(before, tree(t, dir)) {
		t.Fatal("not everything is where it was")
	}
}

func TestSortingBySaying(t *testing.T) {
	dir := shelf(t)
	before := tree(t, dir)
	p := sit(t, dir, t.TempDir())
	p.say("please sort my donwloads").sees("I would put away 10 files.")
	p.say("yes").sees("Done. 10 files are put away.", "shall I do this without asking first?")
	p.say("where is my boarding pass?").sees("I found this for “boarding pass”.", "Tickets and travel")
	p.press("Open boarding pass KTM.txt")
	if len(p.asks) != 1 || !strings.HasPrefix(p.asks[0], "open ") || !strings.HasSuffix(p.asks[0], filepath.Join("Tickets and travel", "boarding pass KTM.txt")) {
		t.Fatal(p.asks)
	}
	p.say("find setup").sees("setup.exe")
	if strings.Contains(p.page, `aria-label="Open setup.exe"`) {
		t.Fatal("a program can be opened from the talk")
	}
	p.say("put them back").sees("All 10 are back where they were.", "What I found for “boarding pass” is somewhere else now.")
	if !same(before, tree(t, dir)) {
		t.Fatal("not everything is where it was")
	}
	p.say("sort").say("not now").sees("All right, not now. Nothing has moved.")
	p.say("write me a poem about rain").sees("I do not understand that yet.", "These I can do now:")
	p.say("sunday").sees("I do not understand that yet.")
	p.say("find sunday").sees("No file in your Downloads is called “sunday”.")
	p.press("Look inside the papers too").sees("I found this for “sunday”.", "scan0007.txt")
	p.say("<script>alert(1)</script>")
	if strings.Contains(p.page, "<script>alert") {
		t.Fatal("what was said is in the page as it is")
	}
}

func TestTheOnesItCouldNotTell(t *testing.T) {
	dir := shelf(t)
	state := t.TempDir()
	p := sit(t, dir, state)
	p.press("Show me").press("Go through them with me").sees("Where does this one belong?", "1 of 3", "notes &lt;b&gt; old.txt", "It begins: “a note”")
	p.press("Leave it here").sees("2 of 3", "scan0007.txt", "Dear Asha")
	v := url.Values{"key": {p.d.key}, "at": {"/"}, "name": {"scan0007.txt"}}
	for _, bad := range []string{"../outside", "", "a/b/c/d/e", "CON", "x:y"} {
		v.Set("folder", bad)
		p.send("/put", v).sees("That did not work", "2 of 3")
	}
	v.Set("folder", "Letters")
	p.send("/put", v).sees("“scan0007.txt” goes to Letters", "Next time too, when the name says:", "3 of 3", "I would put away 11 files.")
	p.press("scan").sees("Next time too, when the name says “scan”.")
	p.press("Leave it here").sees("That was the last one.")
	p.press("Put away 11 files").sees("Done. 11 files are put away.")
	if tree(t, dir)["Letters/scan0007.txt"] == "" {
		t.Fatal(tree(t, dir))
	}
	p.go_("/sorter").sees("Letters", "you taught me this")

	// It is known the next time, and after Quilzo was closed.
	put(t, dir, "scan0008.txt", "Dear Asha, again", now.Add(-48*time.Hour))
	q := sit(t, dir, state)
	q.say("sort").sees("I would put away 1 file.", "Letters")
	q.press("Put away 1 file").sees("Done. 1 file is put away.")
	q.go_("/sorter").press("Forget the rule Letters").misses("you taught me this")
}

func TestWithoutAsking(t *testing.T) {
	dir := shelf(t)
	state := t.TempDir()
	p := sit(t, dir, state)
	p.say("sort").say("ok").press("Yes, from now on")
	p.press("Put these 10 back").sees("All 10 are back")

	q := sit(t, dir, state)
	q.sees("I can put them in order now.")
	q.press("Put them in order").misses("I would put away")
	// What was put back stays, since somebody wanted it there: not here,
	// where all of it was put back, which only says "not now".
	q.sees("Done. 10 files are put away.")
	q.press("Put these 10 back").sees("All 10 are back")

	q.go_("/sorter").sees("It puts files away at once.").press("Ask me before files are moved").sees("moves nothing until you say yes")
	q.press("This agent is on").sees("On hold")
	q.go_("/").say("sort my downloads").sees("The sorter is on hold")
	q.press("Let it work again").say("sort my downloads").sees("I would put away 10 files.")
}

func TestARuleSwitchedOff(t *testing.T) {
	p := sit(t, shelf(t), t.TempDir())
	p.go_("/sorter").press("Use the rule Pictures")
	p.go_("/").say("sort").misses("IMG_0002.jpg goes")
	if !strings.Contains(p.text(), "I would put away 7 files.") && !strings.Contains(p.text(), "I would put away 8 files.") {
		t.Fatal(p.text())
	}
	p.go_("/sorter").press("Use the rule Pictures")
	p.go_("/").say("sort").sees("I would put away 10 files.")
}

func TestWindowsOwnCleaningIsToldOf(t *testing.T) {
	p := sit(t, shelf(t), t.TempDir())
	p.misses("Windows deletes")
	p.cleans = true
	p.go_("/").sees("Windows deletes from your Downloads by itself").press("Show me the setting")
	p.go_("/sorter").sees("Windows deletes from your Downloads by itself")
	if len(p.asks) != 1 || p.asks[0] != "setting" {
		t.Fatal(p.asks)
	}
}

func TestATalkIsKept(t *testing.T) {
	dir, state := shelf(t), t.TempDir()
	p := sit(t, dir, state)
	p.say("sort my downloads").say("yes")
	p.press("New talk").sees("Good evening.", "sort my downloads").misses("Done.")
	q := sit(t, dir, state)
	b := regexp.MustCompile(`name="id" value="([^"]+)"`).FindStringSubmatch(q.page)
	if b == nil {
		t.Fatal("no earlier talk")
	}
	q.send("/talk", url.Values{"key": {q.d.key}, "id": {b[1]}}).sees("Done. 10 files are put away.")
	q.press("Put these 10 back").sees("All 10 are back")
	for _, bad := range []string{"../settings", "20260101-000000.000", ""} {
		q.send("/talk", url.Values{"key": {q.d.key}, "id": {bad}}).sees("That did not work")
	}
}

func TestOnlyThisPageCanAsk(t *testing.T) {
	dir := shelf(t)
	p := sit(t, dir, t.TempDir())
	before := tree(t, dir)
	for name := range p.d.acts() {
		for _, key := range []string{"", "wrong", p.d.key + "x"} {
			r := httptest.NewRequest("POST", "/"+name, strings.NewReader(url.Values{"key": {key}, "text": {"sort"}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			p.h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s with the key %q: %d", name, key, w.Code)
			}
		}
	}
	for _, bad := range []string{"/peek?name=../x", "/peek?name=scan0007.txt", "/peek?name=/etc/passwd", "/peek", "/nothing", "/peek?name=setup.exe"} {
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, httptest.NewRequest("GET", bad, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, httptest.NewRequest("GET", "/peek?name=IMG_0001.png", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("a picture: %d %v", w.Code, w.Header())
	}
	for _, bad := range []string{"../../etc/passwd", "setup.exe", "none.txt", "IMG_0001.png:x.pdf", `..\x.pdf`, "/etc/hosts"} {
		p.send("/open", url.Values{"key": {p.d.key}, "name": {bad}})
	}
	if len(p.asks) != 0 {
		t.Errorf("it opened %v", p.asks)
	}
	if !same(before, tree(t, dir)) {
		t.Error("something moved")
	}
}

func TestStoppingAndWaiting(t *testing.T) {
	dir := shelf(t)
	for i := range 400 {
		put(t, dir, fmt.Sprintf("paper %d.txt", i), strings.Repeat("words and words. ", 200), now.Add(-72*time.Hour))
	}
	p := sit(t, dir, t.TempDir())
	s := httptest.NewServer(p.h)
	defer s.Close()
	post := func(to string) string {
		r, err := http.NewRequest("POST", s.URL+to, strings.NewReader(url.Values{"key": {p.d.key}}.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Part", "1")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if b := post("/look"); !strings.Contains(b, "I am looking at your Downloads.") || !strings.Contains(b, "data-busy") {
		t.Fatal("it does not say that it is looking")
	}
	post("/stop")
	p.d.idle.Wait()
	if b := p.go_("/").text(); !strings.Contains(b, "I stopped. Nothing was left half done.") && !strings.Contains(b, "I would put away") {
		t.Fatal(b)
	}
	// Whoever waits is told as soon as something is different.
	p.d.mu.Lock()
	v := p.d.version
	p.d.mu.Unlock()
	done := make(chan string, 1)
	go func() {
		res, err := http.Get(fmt.Sprintf("%s/wait?v=%d", s.URL, v))
		if err != nil {
			done <- err.Error()
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		done <- string(b)
	}()
	time.Sleep(50 * time.Millisecond)
	post("/look")
	select {
	case b := <-done:
		if !strings.Contains(b, `data-at="/"`) {
			t.Fatal(b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nobody told it")
	}
}

func TestUnderstanding(t *testing.T) {
	for s, want := range map[string]string{
		"sort my downloads": "sort", "Sort my Downloads!": "sort", "clean up my downloads please": "sort", "can you organize these files": "sort",
		"tidy": "sort", "soort my downloads": "sort", "downloads": "sort",
		"where is my ticket?": "find", "where's the invoice from march": "find", "find cv": "find", "fnid cv": "find", "i am looking for my passport": "find",
		"open my cv": "find", "show me pictures of asha": "find",
		"undo": "back", "put them back": "back", "please put everything back": "back", "undo that": "back",
		"what did you do?": "did", "what can you do": "help", "hello": "help", "help": "help", "where": "help",
		"stop": "stop", "no": "no", "not now": "no", "yes": "nothing", "the weather": "", "": "", "?": "help",
	} {
		if got, _ := understand(s, false); got != want {
			t.Errorf("%q is %q, not %q", s, got, want)
		}
	}
	for _, s := range []string{"yes", "Yes!", "ok", "do it", "go ahead"} {
		if got, _ := understand(s, true); got != "yes" {
			t.Errorf("%q is %q", s, got)
		}
	}
	if _, rest := understand("Where is my ticket to Pokhara?", false); rest != "ticket pokhara" {
		t.Errorf("it looks for %q", rest)
	}
}

func FuzzSaying(f *testing.F) {
	for _, s := range []string{"sort", "where is x", "put back", "का", "\x00", "''", "find '"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		understand(s, true)
		understand(s, false)
		words(s)
	})
}

// TestServe lets a browser look at the pages on this machine, with made-up
// files. It runs only when asked for by an address.
func TestServe(t *testing.T) {
	at := os.Getenv("DESK_AT")
	if at == "" {
		t.Skip("no DESK_AT")
	}
	dir := shelf(t)
	names := []string{"Resume_Final_v3", "Report on water", "holiday song", "Bank statement", "Passport copy", "User manual heater", "IMG_2", "Screenshot 2026", "hotel booking", "lecture", "grandma", "receipt shoes"}
	ext := []string{".txt", ".txt", ".mp3", ".csv", ".jpg", ".txt", ".jpg", ".png", ".txt", ".mp4", ".jpg", ".txt"}
	for i := range 160 {
		n := i % len(names)
		put(t, dir, fmt.Sprintf("%s %d%s", names[n], i, ext[n]), fmt.Sprint("made up ", i), now.Add(-time.Duration(i+2)*24*time.Hour))
	}
	d, err := New(Options{State: t.TempDir(), Folder: dir, Now: time.Now, Shell: &person{t: t}, Home: &house{}, Studio: &maker{}})
	if err != nil {
		t.Fatal(err)
	}
	h := d.Handler()
	stop := make(chan struct{})
	s := &http.Server{Addr: at, ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/end" {
			close(stop)
			return
		}
		h.ServeHTTP(w, r)
	})}
	go func() { _ = s.ListenAndServe() }()
	select {
	case <-stop:
	case <-time.After(10 * time.Minute):
	}
	_ = s.Close()
}

func TestNumbersAreWhole(t *testing.T) {
	for _, c := range []struct {
		name, n string
		want    bool
	}{
		{"ticket 42.pdf", "42", true}, {"ticket 042.pdf", "42", true}, {"ticket 142.pdf", "42", false},
		{"ticket 1042.pdf", "42", false}, {"ticket 423.pdf", "42", false}, {"142 of 42", "42", true}, {"42", "42", true},
	} {
		if got := whole(c.name, c.n); got != c.want {
			t.Errorf("%q in %q: %v", c.n, c.name, got)
		}
	}
}
