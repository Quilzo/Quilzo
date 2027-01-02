// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
)

// atHome is a person's computer with one web app that the window opened, and
// nothing that lets a command in.
func atHome(t *testing.T) (home, root string, by admin.Actor) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("QUILZO_TOKEN", "")
	dir := filepath.Join(home, startFolder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(dir, defaultRoot)
	return home, root, windowOpens(t, root, filepath.Join(dir, "templates"))
}

// windowOpens has the window open a store, and says whose it is.
func windowOpens(t *testing.T, root, templates string) admin.Actor {
	t.Helper()
	owner, err := deskStore(root, templates)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(deskFile(root), deskPorts{Studio: 1, Site: 2}); err != nil {
		t.Fatal(err)
	}
	return admin.Actor{Name: owner, Role: auth.RoleAdmin}
}

// prompt is the program as somebody types it, in a folder that is not its
// own.
func prompt(t *testing.T, home string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"quilzo-main"}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "QUILZO_TOKEN=", "NO_COLOR=1")
	return cmd
}

func atPrompt(t *testing.T, home string, args ...string) (o, e string, code int) {
	t.Helper()
	return ran(t, prompt(t, home, args...))
}

func ran(t *testing.T, cmd *exec.Cmd) (o, e string, code int) {
	t.Helper()
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), errs.String(), cmd.ProcessState.ExitCode()
}

// Somebody who types a command, or whose assistant does, is told the one
// thing to press. They were told of an access policy and of tokens, and the
// first to ask could make itself a key that does everything.
func TestWithoutTheKeyACommandSaysWhatToPress(t *testing.T) {
	home, root, by := atHome(t)
	for _, line := range [][]string{{"log"}, {"online", "status"}, {"online", "put"}, {"online", "look"}, {"mcp", "--list"}, {"booking", "list"},
		{"publish"}, {"token", "issue", "x", "--principal", by.Name, "--role", "admin"}, {"token", "issue", "x", "--principal", by.Name, "--role", "author", "--save"}} {
		_, e, code := atPrompt(t, home, line...)
		if code != 3 || !strings.Contains(e, "Open Quilzo, Settings, and press “Let commands and Claude work here”.") || strings.Contains(e, "token") {
			t.Errorf("quilzo %s: %d, %q", strings.Join(line, " "), code, e)
		}
	}
	_, e, code := atPrompt(t, home, "--json", "online", "status")
	var said struct{ Error string }
	if err := json.Unmarshal([]byte(e), &said); err != nil || code != 3 || said.Error != pressLet {
		t.Errorf("as JSON: %d, %q, %v", code, e, err)
	}
	if ts, err := loadTokens(root); err != nil || len(ts.Tokens) != 0 {
		t.Errorf("a key was made: %v, %v", ts.Tokens, err)
	}
	if _, err := os.Stat(tokenFile()); !os.IsNotExist(err) {
		t.Errorf("a key is kept: %v", err)
	}
}

func TestOnePressLetsCommandsInAndOneStopsThem(t *testing.T) {
	home, root, by := atHome(t)
	if err := letCommands(root, true, admin.Actor{Name: by.Name, Role: auth.RoleAuthor}); err == nil || commandsLet(root) {
		t.Fatal("the key for commands let commands in")
	}
	for range 2 { // pressed twice, it is one key
		if err := letCommands(root, true, by); err != nil {
			t.Fatal(err)
		}
	}
	ts, _ := loadTokens(root)
	if keys := letKeys(ts); len(keys) != 1 || keys[0].Role != auth.RoleAuthor || keys[0].Kind != auth.KindProgram || len(ts.Tokens) != 1 || !commandsLet(root) {
		t.Fatalf("%+v", ts.Tokens)
	}
	if mode, open := openToOthers(tokenFile()); open {
		t.Errorf("others can read the key: %o", mode)
	}
	o, e, code := atPrompt(t, home, "online", "status", "--json")
	var st onlineStatus
	if err := json.Unmarshal([]byte(o), &st); err != nil || code != 0 || st.Online {
		t.Errorf("with the key: %d, %q, %q", code, o, e)
	}
	for _, line := range [][]string{{"publish"}, {"rollback"}, {"auth", "grant", "x", "admin"}, {"token", "issue", "y", "--principal", by.Name}, {"config", "set", "site.name", "x"}} {
		_, e, code := atPrompt(t, home, line...)
		if code != 3 || !strings.Contains(e, "is more than commands and Claude may do here") || strings.Contains(e, "needs") || strings.Contains(e, "role") {
			t.Errorf("quilzo %s: %d, %q", strings.Join(line, " "), code, e)
		}
	}
	if err := letCommands(root, false, by); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tokenFile()); !os.IsNotExist(err) || commandsLet(root) {
		t.Errorf("the key stays: %v", err)
	}
	if _, e, code := atPrompt(t, home, "log"); code != 3 || !strings.Contains(e, pressLet) {
		t.Errorf("after it was taken away: %d, %q", code, e)
	}
}

// Somebody else's key in that place is theirs.
func TestAnotherKeyIsPutAsideAndLeft(t *testing.T) {
	_, root, by := atHome(t)
	file := tokenFile()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("quilzo_of_a_server\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := letCommands(root, false, by); err != nil {
		t.Fatal(err)
	}
	if keptToken() != "quilzo_of_a_server" {
		t.Fatal("it was taken away")
	}
	if err := letCommands(root, true, by); err != nil || !commandsLet(root) {
		t.Fatal(err)
	}
	aside, _ := filepath.Glob(file + ".before-*")
	if len(aside) != 1 {
		t.Fatalf("put aside: %v", aside)
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != "quilzo_of_a_server\n" {
		t.Errorf("put aside: %q", b)
	}
}

// The key lasts as long as Quilzo is opened now and then, and what was taken
// away does not come back by itself.
func TestTheKeyIsMadeAgainBeforeItEnds(t *testing.T) {
	_, root, by := atHome(t)
	keepLetting(root)
	if commandsLet(root) {
		t.Fatal("opening Quilzo let commands in")
	}
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	first := keptToken()
	keepLetting(root)
	if keptToken() != first {
		t.Error("a new key was made anew")
	}
	for _, left := range []time.Duration{24 * time.Hour, -24 * time.Hour} {
		was := keptToken()
		ts, err := loadTokens(root)
		if err != nil {
			t.Fatal(err)
		}
		for i := range ts.Tokens {
			ts.Tokens[i].CreatedAt = time.Now().Add(-80 * 24 * time.Hour).Unix()
			ts.Tokens[i].ExpiresAt = time.Now().Add(left).Unix()
		}
		if err := saveJSON(tokensPath(root), ts); err != nil {
			t.Fatal(err)
		}
		keepLetting(root)
		ts, _ = loadTokens(root)
		if keptToken() == was || !commandsLet(root) || len(letKeys(ts)) != 1 {
			t.Fatalf("with %s left it is not made again", left)
		}
	}
	if err := letCommands(root, false, by); err != nil {
		t.Fatal(err)
	}
	keepLetting(root)
	if commandsLet(root) {
		t.Error("it came back")
	}
}

// A command typed in any folder is about the web app of the window, and the
// files it names are those of the folder it was typed in.
func TestACommandFindsTheWebAppFromAnyFolder(t *testing.T) {
	home, root, by := atHome(t)
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	cmd := prompt(t, home, "add", "index=page.json", "-m", "from here")
	if err := os.WriteFile(filepath.Join(cmd.Dir, "page.json"), []byte(`{"title":"From here"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := ran(t, cmd); code != 0 {
		t.Fatalf("%d, %q", code, e)
	}
	if o, e, code := atPrompt(t, home, "log", "--ref", "draft"); code != 0 || !strings.Contains(o, "from here") {
		t.Errorf("%d, %q, %q", code, o, e)
	}
	if o, e, code := atPrompt(t, home, "a11y", "--ref", "draft"); code != 0 {
		t.Errorf("with the design of that one: %d, %q, %q", code, o, e)
	}
	// Its log and its design are found as well, by commands that run without a
	// store where they are told what to read.
	if o, e, code := atPrompt(t, home, "auditlog", "verify"); code != 0 {
		t.Errorf("its log: %d, %q, %q", code, o, e)
	}
	if o, e, code := atPrompt(t, home, "--json", "audit"); code != 0 || !strings.Contains(o, filepath.Base(home)) {
		t.Errorf("its design: %d, %q, %q", code, o, e)
	}
	// Another store where it was typed is the one that is meant.
	cmd = prompt(t, home, "log")
	if err := cmdInit(filepath.Join(cmd.Dir, defaultRoot)); err != nil {
		t.Fatal(err)
	}
	if o, e, code := ran(t, cmd); code != 4 || strings.Contains(o, "from here") { // which has nothing in it
		t.Errorf("%d, %q, %q", code, o, e)
	}
}

// Every command there is, without the key and with it. One person was never
// told of a policy, a role or a token, so no refusal speaks of them.
func TestNoRefusalSpeaksOfWhatOnePersonNeverHeardOf(t *testing.T) {
	_, root, by := atHome(t)
	plain := []string{pressLet, "is more than commands and Claude may do here", theirWords, windowsPress, windowIsServer}
	for _, with := range []bool{false, true} {
		if err := letCommands(root, with, by); err != nil {
			t.Fatal(err)
		}
		refused := 0
		for name := range commandNeeds {
			words := strings.Fields(name)
			if strings.HasPrefix(name, "-") || strings.HasSuffix(name, " help") { // which is answered whoever asks
				continue
			}
			err := authoriseCommand(root, words[0], words[1:])
			if err == nil {
				continue
			}
			refused++
			if exitCode(err) != 3 || !slices.ContainsFunc(plain, func(s string) bool { return strings.Contains(err.Error(), s) }) || strings.Contains(err.Error(), "\n") {
				t.Errorf("quilzo %s, with the key %v: %d, %q", name, with, exitCode(err), err)
			}
			if !with && !strings.Contains(err.Error(), pressLet) && !strings.Contains(err.Error(), windowIsServer) {
				t.Errorf("quilzo %s without the key does not say what to press: %q", name, err)
			}
		}
		t.Logf("with the key %v, %d of %d are refused", with, refused, len(commandNeeds))
	}
}

// Whoever has the key can make another from it, and that one ends with it.
func TestAKeyMadeFromTheKeyEndsWithIt(t *testing.T) {
	home, root, by := atHome(t)
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	o, e, code := atPrompt(t, home, "--json", "token", "exchange")
	var made struct{ Token string }
	if err := json.Unmarshal([]byte(o), &made); err != nil || code != 0 || made.Token == "" {
		t.Fatalf("%d, %q, %q, %v", code, o, e, err)
	}
	if _, e, code := atPrompt(t, home, "--token", made.Token, "online", "status"); code != 0 {
		t.Fatalf("it does not work: %d, %q", code, e)
	}
	if _, _, code := atPrompt(t, home, "--token", made.Token, "publish"); code != 3 {
		t.Errorf("it does more than the key: %d", code)
	}
	if err := letCommands(root, false, by); err != nil {
		t.Fatal(err)
	}
	if _, e, code := atPrompt(t, home, "--token", made.Token, "online", "status"); code != 3 || !strings.Contains(e, pressLet) {
		t.Errorf("it goes on: %d, %q", code, e)
	}
}

// What people wrote is for the person. The key has the role that reads it on
// a server, where whoever holds one is a person of the team.
func TestNoCommandShowsWhatPeopleWrote(t *testing.T) {
	home, root, by := atHome(t)
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"booking", "booking list", "booking --days 9 list", "inbox", "inbox list", "inbox show 1", "assistant gaps x", "board held",
		"board recent", "reviews", "reviews list", "newsletter list", "newsletter export"} {
		if _, e, code := atPrompt(t, home, strings.Fields(line)...); code != 3 || !strings.Contains(e, "read in the Quilzo window") && !strings.Contains(e, "more than commands") {
			t.Errorf("quilzo %s: %d, %q", line, code, e)
		}
	}
	for _, line := range []string{"booking cancel x --yes", "form erase a@example.com --yes", "forms erase a@example.com --yes", "newsletter remove x --yes", "board delete x", "media remove x",
		"booking add visit 2027-02-01 10:00 --name x --email a@example.com", "booking --days 9 add", "booking block 2027-02-01 all-day", "booking pause",
		"memberdata let notes x", "memberdata hide notes x", "memberdata decide notes x done=yes"} {
		if _, e, code := atPrompt(t, home, strings.Fields(line)...); code != 3 || !strings.Contains(e, "press in the Quilzo window") && !strings.Contains(e, "more than commands") {
			t.Errorf("quilzo %s: %d, %q", line, code, e)
		}
	}
}

// The hours are what visitors can book online from the next look on, so a file
// with others in it is not taken from the key.
func TestTheHoursAreNotChangedByTheKey(t *testing.T) {
	home, root, by := atHome(t)
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	set := bookingExample()
	if err := saveBookingSetup(root, set, sessionCaller(by), "setup"); err != nil {
		t.Fatal(err)
	}
	set.Paused, set.Week = true, nil
	cmd := prompt(t, home, "booking", "setup", "bookings.json")
	if err := saveJSON(filepath.Join(cmd.Dir, "bookings.json"), set); err != nil {
		t.Fatal(err)
	}
	if _, e, code := ran(t, cmd); code != 3 || !strings.Contains(e, "more than commands and Claude may do here") {
		t.Errorf("%d, %q", code, e)
	}
	if now, err := loadBookingSetup(root); err != nil || now.Paused || len(now.Week) == 0 {
		t.Errorf("they were changed: %+v, %v", now, err)
	}
}

// Another server on the web app of the window would hand whoever starts it
// an administrator's way in.
func TestNobodyIsGivenTheWayInAtAPrompt(t *testing.T) {
	home, root, by := atHome(t)
	for range 2 {
		for _, line := range [][]string{{"--root", root, "start", "--open=false"}, {"start"}, {"serve"}, {"logd"},
			{"--root", root, "init"}, {"--root", root, "init", "--admin", "x"}, {"--root", root, "logd"},
			{"auth", "recover", "--principal", "x", "--reason", "y", "--i-have-filesystem-access"}} {
			if o, e, code := atPrompt(t, home, line...); code != 3 || !strings.Contains(e, windowIsServer) || strings.Contains(o+e, "http") {
				t.Errorf("quilzo %s: %d, %q, %q", strings.Join(line, " "), code, o, e)
			}
		}
		if o, _, code := atPrompt(t, home, "auth", "recover", "--help"); code != 0 || !strings.Contains(o, "recover") {
			t.Errorf("its help: %d, %q", code, o)
		}
		if err := letCommands(root, true, by); err != nil { // and the same with the key
			t.Fatal(err)
		}
	}
	// A command that finds out in the middle that the key does not reach says
	// so in the same words.
	cmd := prompt(t, home, "add", "index=page.json", "-m", "something to approve")
	if err := os.WriteFile(filepath.Join(cmd.Dir, "page.json"), []byte(`{"title":"New"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := ran(t, cmd); code != 0 {
		t.Fatalf("%d, %q", code, e)
	}
	if _, e, code := atPrompt(t, home, "review", "approve"); code != 3 || !strings.Contains(e, "more than commands and Claude may do here") {
		t.Errorf("an approval: %d, %q", code, e)
	}
}

// Where nothing was made yet, a command on a computer with the window says
// where that is done, and elsewhere how a store is made.
func TestACommandBeforeThereIsAWebApp(t *testing.T) {
	none, one := t.TempDir(), t.TempDir()
	if err := cmdInit(one); err != nil {
		t.Fatal(err)
	}
	if err := noneYet(false, true, none); err == nil || exitCode(err) != 4 || !strings.Contains(err.Error(), "Open Quilzo and make one.") {
		t.Errorf("%v", err)
	}
	for what, err := range map[string]error{"another store was named": noneYet(true, true, none), "there is no window": noneYet(false, false, none),
		"there is one": noneYet(false, true, one)} {
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// A store on a server, which no window opens, is as it was.
func TestAStoreOfAServerAsksForItsTokenAsItDid(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "srv")
	templates := filepath.Join(home, "templates")
	by := windowOpens(t, root, templates)
	if err := os.Remove(deskFile(root)); err != nil {
		t.Fatal(err)
	}
	if _, e, code := atPrompt(t, home, "--root", root, "log"); code != 3 || !strings.Contains(e, "needs a verified identity") {
		t.Errorf("%d, %q", code, e)
	}
	if _, e, code := atPrompt(t, home, "--root", root, "token", "issue", "first", "--principal", by.Name, "--save"); code != 0 {
		t.Errorf("its first token: %d, %q", code, e)
	}
	if _, e, code := atPrompt(t, home, "--root", root, "online", "put"); code != 3 || !strings.Contains(e, "not a web app of that window") {
		t.Errorf("a wish nobody would see: %d, %q", code, e)
	}
}

// aTalk is `quilzo mcp` as Claude keeps it running.
type aTalk struct {
	t    *testing.T
	in   io.Writer
	out  *bufio.Scanner
	next int
}

func talking(t *testing.T, home string, global ...string) *aTalk {
	t.Helper()
	cmd := prompt(t, home, append(global, "mcp")...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	sc := bufio.NewScanner(out)
	sc.Buffer(nil, 8<<20)
	return &aTalk{t: t, in: in, out: sc}
}

// calls one operation and gives the whole answer, a refusal as well.
func (c *aTalk) calls(tool, op string, args map[string]any) string {
	c.t.Helper()
	c.next++
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.next, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": map[string]any{"operation": op, "arguments": args}}})
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
	if !c.out.Scan() {
		c.t.Fatalf("it ended: %v", c.out.Err())
	}
	return c.out.Text()
}

// A client keeps the program running for days. A key that was taken away
// went on working in it until it was started anew.
func TestTakingTheKeyAwayStopsTheAssistantThatRuns(t *testing.T) {
	home, root, by := atHome(t)
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	c := talking(t, home)
	if got := c.calls("quilzo_read", "online_status", nil); !strings.Contains(got, `\"online\":false`) {
		t.Fatalf("with the key: %s", got)
	}
	if err := letCommands(root, false, by); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"online_status", "list_pages"} {
		if got := c.calls("quilzo_read", op, nil); !strings.Contains(got, "Let commands and Claude work here") {
			t.Errorf("%s after it was taken away: %s", op, got)
		}
	}
	if err := letCommands(root, true, by); err != nil {
		t.Fatal(err)
	}
	if got := c.calls("quilzo_read", "online_status", nil); !strings.Contains(got, `\"online\":false`) {
		t.Errorf("let in again: %s", got)
	}
}

func TestEveryOneOfTheWindowsOwnCommandsIsACommand(t *testing.T) {
	for name := range windowsOwn {
		cmd, sub, _ := strings.Cut(name, " ")
		if _, ok := helpAliases[cmd]; ok {
			t.Errorf("%q is another spelling, and is asked about by the first", name)
		}
		if sub != "" && !strings.Contains(fullHelp(), "quilzo "+name) && !strings.Contains(fullHelp(), sub) {
			t.Errorf("%q is in no help", name)
		}
	}
	if runtime.GOOS != "windows" && !startedByWindow() {
		t.Error("only Windows has a window that starts this")
	}
}
