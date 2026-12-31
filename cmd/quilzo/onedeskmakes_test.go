// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/site"
)

// oneDeskRun is `quilzo studio --templates DIR`, running, as the window that
// started it has it: its two pipes, and a browser.
type oneDeskRun struct {
	*tab
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   *bufio.Scanner
	err   *lockedBuffer
	dir   string
	ready struct {
		Ready                     bool
		Studio, Site, Open, Error string
	}
	ended chan error
}

func deskCommand(dir string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "quilzo-main", "--root", filepath.Join(dir, ".quilzo"), "studio", "--templates", filepath.Join(dir, "templates"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir, "USERPROFILE="+dir, "NO_COLOR=1", "QUILZO_TOKEN=")
	return cmd
}

// runDesk starts it and reads the line it says first.
func runDesk(t *testing.T, dir string) *oneDeskRun {
	t.Helper()
	r := &oneDeskRun{cmd: deskCommand(dir), err: &lockedBuffer{}, dir: dir, ended: make(chan error, 1)}
	var err error
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.cmd.Stdout, r.cmd.Stderr = w, r.err
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	r.out = bufio.NewScanner(out)
	go func() { r.ended <- r.cmd.Wait() }()
	t.Cleanup(func() {
		_ = r.cmd.Process.Kill()
		_ = out.Close()
	})
	if err := json.Unmarshal([]byte(r.line(t)), &r.ready); err != nil {
		t.Fatal(err)
	}
	return r
}

// line is the next it says.
func (r *oneDeskRun) line(t *testing.T) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		if r.out.Scan() {
			got <- r.out.Text()
		} else {
			got <- ""
		}
	}()
	select {
	case l := <-got:
		if l == "" {
			t.Fatalf("it said nothing: %s", r.err)
		}
		return l
	case <-time.After(time.Minute):
		t.Fatalf("it says nothing: %s", r.err)
		return ""
	}
}

func (r *oneDeskRun) ask(t *testing.T, line string) (said struct{ Open, Error string }) {
	t.Helper()
	if _, err := io.WriteString(r.in, line+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(r.line(t)), &said); err != nil {
		t.Fatal(err)
	}
	return said
}

// inside is it with a browser that opened its link.
func inside(t *testing.T, dir string) *oneDeskRun {
	t.Helper()
	r := runDesk(t, dir)
	if !r.ready.Ready {
		t.Fatalf("it is not ready: %+v %s", r.ready, r.err)
	}
	r.tab = newTab(t, r.ready.Studio)
	if code, at, _ := r.get(strings.TrimPrefix(r.ready.Open, r.ready.Studio)); code != http.StatusOK || at != "/build" {
		t.Fatalf("the link leads to %s and %d", at, code)
	}
	return r
}

// press sends a form as the window does, and answers with where it led.
func (r *oneDeskRun) press(path string, form url.Values) (int, string, string) {
	r.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, r.origin+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err := r.client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.RequestURI(), string(body)
}

var (
	shownNow = regexp.MustCompile(`name="shown" value="([^"]*)"`)
	leftOpen = regexp.MustCompile(`name="what" value="([^"]*)"`)
	mainPart = regexp.MustCompile(`(?s)<main.*</main>`)
	notWords = regexp.MustCompile(`(?s)<(script|style|svg)\b.*?</(?:script|style|svg)>|<[^>]*>`)
	leadsTo  = regexp.MustCompile(`\s(?:href|src|action|formaction)="(/[^"#]*)`)
	spaces   = regexp.MustCompile(`\s+`)
)

func wordsIn(page string) string {
	return strings.TrimSpace(html.UnescapeString(spaces.ReplaceAllString(notWords.ReplaceAllString(mainPart.FindString(page), " "), " ")))
}

// publish presses Publish on what the screen shows, with every blank left
// empty but those given.
func (r *oneDeskRun) publish(given url.Values) (int, string) {
	r.t.Helper()
	_, _, page := r.get("/review")
	m := shownNow.FindStringSubmatch(page)
	if m == nil {
		r.t.Fatalf("there is nothing to publish: %.400s", wordsIn(page))
	}
	form := url.Values{"shown": {m[1]}}
	for _, w := range leftOpen.FindAllStringSubmatch(page, -1) {
		form.Add("what", html.UnescapeString(w[1]))
	}
	for k, v := range given {
		form[k] = v
	}
	code, _, page := r.press("/publish", form)
	return code, wordsIn(page)
}

// end closes the pipe, as a window that is closed does.
func (r *oneDeskRun) end(t *testing.T) time.Duration {
	t.Helper()
	at := time.Now()
	_ = r.in.Close()
	select {
	case err := <-r.ended:
		if err != nil {
			t.Errorf("it ended with %v: %s", err, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it did not end with its window")
	}
	return time.Since(at)
}

// The whole of what the window and this say to each other (onedesk.go).
func TestTheStudioSpeaksWithItsWindow(t *testing.T) {
	dir := t.TempDir()
	r := inside(t, dir)
	studio, _ := url.Parse(r.ready.Studio)
	made, _ := url.Parse(r.ready.Site)
	if studio.Hostname() != "localhost" || made.Hostname() != "localhost" || studio.Port() == made.Port() ||
		!strings.HasPrefix(r.ready.Open, r.ready.Studio+"/desk/") {
		t.Fatalf("%+v", r.ready)
	}
	// This computer alone, on both.
	if out := outwardAddress(); out != "" {
		for _, port := range []string{studio.Port(), made.Port()} {
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(out, port), 2*time.Second); err == nil {
				c.Close()
				t.Errorf("port %s answers at %s", port, out)
			}
		}
	}
	// A line for a line, whatever it was.
	said := r.ask(t, `{"open":"/change?page=index"}`)
	fresh := newTab(t, r.ready.Studio)
	if code, at, _ := fresh.get(strings.TrimPrefix(said.Open, r.ready.Studio)); code != http.StatusOK || at != "/change" {
		t.Errorf("a link that was asked for leads to %s and %d", at, code)
	}
	for _, line := range []string{"nonsense", `{}`, `{"close":true}`} {
		if said := r.ask(t, line); said.Error == "" || said.Open != "" {
			t.Errorf("%q is answered with %+v", line, said)
		}
	}
	if said := r.ask(t, `{"open":"https://example.com/"}`); !strings.HasPrefix(said.Open, r.ready.Studio+"/desk/") {
		t.Errorf("%+v", said)
	}

	// The first person is there with nothing asked of them.
	root := filepath.Join(dir, ".quilzo")
	pol, err := loadPolicy(root)
	if err != nil || len(pol.Bindings) != 1 || pol.Bindings[0].Role != auth.RoleAdmin {
		t.Fatalf("who may do what: %+v %v", pol, err)
	}

	// No link is written down anywhere, nor said to the command line.
	secrets := []string{strings.TrimPrefix(r.ready.Open, r.ready.Studio+"/desk/"), strings.TrimPrefix(said.Open, r.ready.Studio+"/desk/")}
	for _, c := range r.client.Jar.Cookies(studio) {
		secrets = append(secrets, c.Value)
	}
	if len(secrets) != 3 || len(secrets[2]) != 43 {
		t.Fatalf("%d secrets", len(secrets))
	}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		raw, _ := os.ReadFile(path)
		for _, s := range secrets {
			if bytes.Contains(raw, []byte(s)) {
				t.Errorf("%s holds the way in", path)
			}
		}
		return nil
	})
	for _, s := range secrets {
		if strings.Contains(r.err.String(), s) || strings.Contains(strings.Join(r.cmd.Args, " "), s) {
			t.Error("the way in is said aloud")
		}
	}

	// It ends with the window, and is at the same address the next time.
	first := r.ready
	if took := r.end(t); took > 5*time.Second {
		t.Errorf("it took %s to end", took)
	}
	again := inside(t, dir)
	if again.ready.Studio != first.Studio || again.ready.Site != first.Site {
		t.Errorf("it moved from %s to %s, and its site from %s to %s", first.Studio, again.ready.Studio, first.Site, again.ready.Site)
	}
	// Somebody who was in before is not in now.
	was, _ := http.NewRequest(http.MethodGet, again.ready.Studio+"/change", nil)
	was.AddCookie(&http.Cookie{Name: "quilzo_desk_" + studio.Port(), Value: secrets[2]})
	if res, err := http.DefaultClient.Do(was); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a session outlived its program: %v %v", res, err)
	}
	again.end(t)

	// Somebody else has the address by now: it goes elsewhere, and says so.
	taken, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", studio.Port()))
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	moved := inside(t, dir)
	if moved.ready.Studio == first.Studio || moved.ready.Site != first.Site {
		t.Errorf("%+v", moved.ready)
	}
	moved.end(t)
}

// outwardAddress is an address of this computer that others reach it at.
func outwardAddress() string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}

// What cannot be opened says why in one plain sentence, on the line the window
// reads.
func TestTheStudioSaysWhyItDoesNotOpen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "templates"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runDesk(t, dir)
	if r.ready.Ready || r.ready.Error == "" || strings.Contains(r.ready.Error, "\n") || !strings.HasSuffix(r.ready.Error, ".") {
		t.Errorf("%+v", r.ready)
	}
	if err := <-r.ended; err == nil {
		t.Error("and it says that it went well")
	}
}

// A store people sign in to is not opened without signing in.
func TestAStoreOfSeveralPeopleIsNotOpenedForOne(t *testing.T) {
	several := func(t *testing.T, change func(root string)) string {
		root := filepath.Join(t.TempDir(), ".quilzo")
		if err := makeStoreQuietly(root); err != nil {
			t.Fatal(err)
		}
		pol, err := loadPolicy(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := firstAdministrator(root, pol, "ana", "a test"); err != nil {
			t.Fatal(err)
		}
		change(root)
		return root
	}
	grant := func(name string, role auth.Role) func(string) {
		return func(root string) {
			if _, err := updatePolicy(root, func(p *auth.Policy) error {
				return p.Grant(auth.Binding{Principal: name, Role: role, Resource: "/"})
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := onePersons(several(t, func(string) {})); err != nil {
		t.Errorf("one person's own: %v", err)
	}
	for name, change := range map[string]func(string){"another administrator": grant("bo", auth.RoleAdmin), "a writer": grant("bo", auth.RoleAuthor)} {
		root := several(t, change)
		if err := onePersons(root); err == nil {
			t.Errorf("%s works there too, and it is opened for one", name)
		}
		// And it stays so for a store that was one person's first.
		if err := saveJSON(deskFile(root), deskPorts{Studio: 20001, Site: 20002}); err != nil {
			t.Fatal(err)
		}
		if _, err := deskStore(root, filepath.Join(filepath.Dir(root), "templates")); err == nil {
			t.Errorf("%s was let in later, and it is opened for one", name)
		}
	}
	internal, _ := internalStore(t)
	public, _, _ := publicHost(t, internal)
	if _, err := deskStore(public, t.TempDir()); err == nil {
		t.Error("a public instance is given an admin")
	}
}

// From the first screen to a web app that answers, in the presses a person
// makes, for each beginning; and every screen on the way, and every one the
// menu leads to, is there and says nothing one person has no use for.
func TestOnePersonMakesEachBeginningAndEveryScreenIsThere(t *testing.T) {
	if testing.Short() {
		t.Skip("it opens every screen")
	}
	for _, k := range feature.SiteKinds() {
		t.Run(k.Name, func(t *testing.T) {
			r := inside(t, t.TempDir())
			if _, _, page := r.get("/build?say=A+shop+for+tea"); !strings.Contains(page, ">A shop for tea</textarea>") {
				t.Error("what they said is not in the box")
			}
			code, at, page := r.press("/build", url.Values{"kind": {k.Name}, "name": {"Momo House"}, "say": {""}})
			if code != http.StatusOK || !strings.HasPrefix(at, "/build") || !strings.Contains(page, "Momo House is made.") {
				t.Fatalf("it is not made: %d %s %.500s", code, at, wordsIn(page))
			}
			if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
				t.Fatalf("it is not published: %d %.500s", code, said)
			}
			seen := r.everyScreen(t)
			if len(seen) < 40 {
				t.Errorf("only %d addresses were found from the menu", len(seen))
			}
			visitor := newTab(t, r.ready.Site)
			code, _, front := visitor.get("/")
			if code != http.StatusOK && k.Name != "app" || strings.Contains(front, "[[") {
				t.Fatalf("the web app answers %d: %.300s", code, front)
			}
			for _, m := range leadsTo.FindAllStringSubmatch(front, -1) {
				if code, _, _ := visitor.get(html.UnescapeString(m[1])); code != http.StatusOK && code != http.StatusForbidden {
					t.Errorf("the web app leads to %s, which answers %d", m[1], code)
				}
			}
			r.end(t)
		})
	}
}

// notOnesWords are words for somebody who runs a server, or a team.
var notOnesWords = regexp.MustCompile(`(?i)\b(admin\w*|passkeys?|sign(ed)? in as|sign out|colleagues?|second person|commit|provenance|command line|console|audit\w*|drafts?|operator|deploy\w*|endpoint|schema|webhooks?|JSON|YAML|repository|WCAG|EU AI Act|CSP|slug|locale|API|MCP|regex|HTTP|SMTP|DNS|metadata|taxonomy|canonical|quilzo (?:serve|start|site|page|config|user|token)\b)\b`)

// everyScreen opens everything the screens lead to, from the first, and
// answers with what it found.
func (r *oneDeskRun) everyScreen(t *testing.T) map[string]bool {
	t.Helper()
	seen, todo := map[string]bool{}, []string{"/build", "/assist"}
	from := map[string]string{}
	for len(todo) > 0 && len(seen) < 400 {
		at := todo[0]
		todo = todo[1:]
		if seen[at] {
			continue
		}
		seen[at] = true
		req, _ := http.NewRequest(http.MethodGet, r.origin+at, nil)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := r.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		body := string(raw)
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s, from %s, answers %d", at, from[at], res.StatusCode)
			continue
		}
		if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || strings.HasPrefix(at, "/preview/") {
			continue
		}
		if strings.Contains(body, "render error") || strings.Contains(body, "&lt;no value&gt;") || strings.Contains(body, "%!") {
			t.Errorf("%s did not draw: %.200s", at, wordsIn(body))
		}
		said := wordsIn(body)
		for _, w := range notOnesWords.FindAllStringIndex(said, -1) {
			t.Errorf("%s says %q", at, said[max(0, w[0]-40):min(len(said), w[1]+30)])
		}
		for _, m := range leadsTo.FindAllStringSubmatch(body, -1) {
			to := html.UnescapeString(m[1])
			if strings.HasPrefix(to, "/theme") || strings.HasPrefix(to, "/sidebar") || strings.HasPrefix(to, "/desk/") {
				continue
			}
			if !seen[to] {
				from[to] = at
				todo = append(todo, to)
			}
		}
	}
	return seen
}

// What they do after: words, a page, the look, forms, a member of the public,
// going back, and a copy; each once rightly and once wrongly.
func TestOnePersonKeepsAWebApp(t *testing.T) {
	dir := t.TempDir()
	r := inside(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	visitor := newTab(t, r.ready.Site)

	// A row nobody filled in is not shown empty, and a page with nothing in it
	// says that it is coming.
	if _, _, menu := visitor.get("/menu"); strings.Contains(menu, "<td></td>") || !strings.Contains(menu, "Coming soon.") {
		t.Errorf("a page with nothing on it: %.500s", wordsIn(menu))
	}

	// A new page, by its title alone.
	code, at, page := r.press("/pages/new", url.Values{"title": {"Our story"}, "menu": {"1"}})
	if code != http.StatusOK || !strings.HasPrefix(at, "/change?") {
		t.Fatalf("no page was made: %d %s %.300s", code, at, wordsIn(page))
	}
	if _, _, page = r.press("/pages/new", url.Values{"title": {""}}); !strings.Contains(wordsIn(page), "name") && !strings.Contains(wordsIn(page), "title") {
		t.Errorf("a page with no title: %.300s", wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
		t.Fatalf("%d %.400s", code, said)
	}
	if code, _, _ := visitor.get("/our-story"); code != http.StatusOK {
		t.Errorf("the new page answers %d", code)
	}

	// The look: what is new is said, and one press makes it so for visitors.
	_, _, was := visitor.get("/")
	if code, _, page := r.press("/design/save", url.Values{"scheme": {"dark"}}); code != http.StatusOK {
		t.Fatalf("the look was not changed: %d %.300s", code, wordsIn(page))
	}
	if _, _, page := r.get("/review"); !strings.Contains(wordsIn(page), "How it looks") {
		t.Errorf("a changed look is not said to be new: %.400s", wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("the look was not published: %d %.400s", code, said)
	}
	if _, _, page := r.get("/review"); !strings.Contains(wordsIn(page), "There is nothing new") {
		t.Errorf("and it is still said to be new: %.400s", wordsIn(page))
	}
	if _, _, is := visitor.get("/"); is == was {
		t.Error("visitors see no difference")
	}

	// A setting that is not theirs, and one that is, wrongly and rightly.
	for key, value := range map[string]string{"site.base_url": "http://example.com", "auth.mfa": "off", "site.timezone": "Nowhere/Here"} {
		if code, _, _ := r.press("/settings/save", url.Values{"key": {key}, "value": {value}}); code < 400 {
			t.Errorf("%s is set to %q: %d", key, value, code)
		}
	}
	if code, _, page := r.press("/settings/save", url.Values{"key": {"site.timezone"}, "value": {"Asia/Kathmandu"}}); code != http.StatusOK {
		t.Errorf("the clock was not set: %d %.300s", code, wordsIn(page))
	}

	// Going back to the first one.
	root := filepath.Join(dir, ".quilzo")
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	live := s.GetRef(site.RefLive)
	_, _, page = r.get("/history")
	ids := regexp.MustCompile(`name="commit" value="([^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(ids) == 0 {
		t.Fatalf("there is nothing to go back to: %.500s", wordsIn(page))
	}
	oldest := html.UnescapeString(ids[len(ids)-1][1])
	if code, _, page := r.press("/rollback", url.Values{"commit": {oldest}}); code != http.StatusOK {
		t.Fatalf("it did not go back: %d %.300s", code, wordsIn(page))
	}
	if s.GetRef(site.RefLive) == live {
		t.Error("the same is live")
	}
	if code, _, _ := visitor.get("/our-story"); code != http.StatusNotFound {
		t.Errorf("a page made since then answers %d", code)
	}
	r.end(t)
}

// The site beside the studio runs while somebody looks at it, and goes when
// nobody has for a while, or with the studio.
func TestTheSiteRunsWhileSomebodyLooksAtIt(t *testing.T) {
	r := inside(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"product"}, "name": {"Tea"}})
	r.publish(nil)
	r.end(t)

	root, templates := filepath.Join(r.dir, ".quilzo"), filepath.Join(r.dir, "templates")
	was := siteArgs
	siteArgs = func() []string { return []string{"quilzo-main"} }
	defer func() { siteArgs = was }()
	ln, err := deskListen(0)
	if err != nil {
		t.Fatal(err)
	}
	l := newLazySite(ln, deskSiteRun(root, templates))
	l.mu.Lock()
	l.quiet = 300 * time.Millisecond
	l.mu.Unlock()
	running := func() *siteRunning {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.run
	}
	if running() != nil {
		t.Error("it runs before anybody looks")
	}
	look := func() {
		t.Helper()
		c := &http.Client{Transport: &http.Transport{}, Timeout: 30 * time.Second}
		res, err := c.Get("http://localhost:" + strconv.Itoa(portIn(ln)) + "/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		c.CloseIdleConnections()
		if res.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("Tea")) {
			t.Fatalf("%d %.200s", res.StatusCode, body)
		}
	}
	look()
	first := running()
	if first == nil {
		t.Fatal("nothing runs")
	}
	select {
	case <-first.gone:
	case <-time.After(20 * time.Second):
		t.Fatal("it runs on with nobody looking")
	}
	look()
	second := running()
	if second == nil || second == first {
		t.Fatal("it did not start again")
	}
	// A browser that keeps its connection open does not hold it up.
	hold, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	at := time.Now()
	l.stop()
	if took := time.Since(at); took > 4*time.Second {
		t.Errorf("it took %s to stop", took)
	}
	select {
	case <-second.gone:
	default:
		t.Error("the site outlived it")
	}
	if _, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		t.Error("something answers there still")
	}
}

// A copy opened on another store takes its place at the next start, and what
// was there is kept beside it.
func TestACopyTakesThePlaceOfWhatIsThere(t *testing.T) {
	here := t.TempDir()
	root, templates := filepath.Join(here, ".quilzo"), filepath.Join(here, "templates")
	write := func(path, words string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(words), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		raw, _ := os.ReadFile(path)
		return string(raw)
	}
	write(filepath.Join(root, "x"), "old")
	write(filepath.Join(templates, "x"), "old design")
	next := nextFolder(root)
	write(filepath.Join(next, "store", "x"), "new")
	write(filepath.Join(next, "templates", "x"), "new design")
	// One that was not read to its end is not opened.
	if err := openWaitingCopy(root, templates); err != nil || read(filepath.Join(root, "x")) != "old" {
		t.Fatalf("a copy nobody checked is opened: %v", err)
	}
	write(filepath.Join(next, copyReady), "checked\n")
	if err := openWaitingCopy(root, templates); err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(root, "x")) != "new" || read(filepath.Join(templates, "x")) != "new design" {
		t.Error("the copy did not take the place of what was there")
	}
	kept, _ := filepath.Glob(filepath.Join(here, "before-*"))
	if len(kept) != 1 || read(filepath.Join(kept[0], ".quilzo", "x")) != "old" || read(filepath.Join(kept[0], "templates", "x")) != "old design" {
		t.Errorf("what was there is not kept: %v", kept)
	}
	if fileExists(next) {
		t.Error("and it would be opened again")
	}
}

// The clock of the computer is the clock of a web app made on it.
func TestTheClockIsTheComputers(t *testing.T) {
	for zone, want := range map[string]string{"Asia/Kathmandu": "Asia/Kathmandu", "Nepal Standard Time": "Asia/Kathmandu", "Nowhere": ""} {
		root := filepath.Join(t.TempDir(), ".quilzo")
		if err := makeStoreQuietly(root); err != nil {
			t.Fatal(err)
		}
		deskClock(root, zone)
		c, err := loadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Raw("site.timezone"); got != want {
			t.Errorf("a computer set to %q gives %q", zone, got)
		}
	}
}

// The recorder keeps its command, and neither `start` nor `serve` has the
// one person's way in.
func TestOnlyTheStudioIsOpenedWithoutSigningIn(t *testing.T) {
	for args, want := range map[string]bool{"--templates x": true, "-templates=x": true, "--root r --templates=x": true,
		"": false, "record": false, "record templates": false, "--addr 127.0.0.1:0": false} {
		if got := forOneDesk(strings.Fields(args)); got != want {
			t.Errorf("studio %s: %v", args, got)
		}
	}
	b := startIn(t, t.TempDir(), t.TempDir())
	browser := newTab(t, "http://localhost:"+port1(b.admin))
	for _, path := range []string{"/build", "/desk/" + strings.Repeat("a", 43)} {
		code, at, page := browser.get(path)
		if at != "/signin" && code < 400 || strings.Contains(page, "What would you like to make?") {
			t.Errorf("quilzo start answers %s with %d at %s", path, code, at)
		}
	}
	if fileExists(deskFile(filepath.Join(b.cmd.Dir, defaultRoot))) || slices.Contains(b.cmd.Args, "studio") {
		t.Error("start made one person's store")
	}
}
