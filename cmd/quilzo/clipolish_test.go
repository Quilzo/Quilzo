// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/memory"
	"github.com/quilzo/quilzo/internal/out"
)

// count added a bare s to every noun, and two of its callers handed it a
// word that does not take one: moving a page two menus link to said "2 menu
// entrys would be retargeted", and `memory forget` said "0 memorys removed".
func TestCountSpellsThePluralOfEveryWordItIsGiven(t *testing.T) {
	for _, c := range []struct {
		n    int
		noun string
		want string
	}{
		{1, "menu entry", "1 menu entry"},
		{2, "menu entry", "2 menu entries"},
		{0, "memory", "0 memories"},
		{1, "memory", "1 memory"},
		{3, "memory", "3 memories"},
		{2, "submission", "2 submissions"},
		{2, "day", "2 days"},
		{2, "key", "2 keys"},
		{2, "address", "2 addresses"},
		{2, "box", "2 boxes"},
		{2, "match", "2 matches"},
		{2, "time", "2 times"},
	} {
		if got := count(c.n, c.noun); got != c.want {
			t.Errorf("count(%d, %q) = %q, want %q", c.n, c.noun, got, c.want)
		}
	}
}

// The help said `quilzo webhook list | remove ID | test`, but an endpoint has
// no id: neither the list nor its JSON shows one, and `webhook remove` takes
// the address it was added with. An administrator following the help looked
// for an id that is not there.
func TestWebhookRemoveIsHelpedByTheAddressItTakes(t *testing.T) {
	help := helpFor("webhook", []string{"remove"})
	if !strings.Contains(help, "remove URL") || strings.Contains(help, "remove ID") {
		t.Errorf("the help for webhook remove does not name the address it takes:\n%s", help)
	}
	err := hookRemove(t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "webhook remove URL") {
		t.Errorf("webhook remove's own usage does not agree with the help: %v", err)
	}
}

// `records list` showed each record by the first twelve characters of its
// id, which `records get` and `records delete` then refused as "not a
// record id: 32 hexadecimal characters". The help's own journey (list,
// then get or delete what it showed) could not be followed without --json.
func TestARecordIsListedByAnIDItsSiblingsTake(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	if _, e, code := cliRun(t, root, "", "records", "add", "products", "name=pen"); code != 0 {
		t.Fatalf("records add: %s", e)
	}
	o, e, code := cliRun(t, root, "", "records", "list", "products")
	if code != 0 {
		t.Fatalf("records list: %s", e)
	}
	shown := strings.Fields(o)[0]
	for _, verb := range []string{"get", "delete"} {
		if _, e, code := cliRun(t, root, "", "records", verb, "products", shown); code != 0 {
			t.Errorf("`records %s products %s`, the id the list showed, exited %d: %s", verb, shown, code, e)
		}
	}
}

// A token issued for an hour said "expires 2026-11-12", and `token list`
// showed the same day alone, so it could not be told from one that lasts
// the month. Under a day, the hour and the zone are shown as well.
//
// Said on stderr, with the rest of what is said of the token: stdout holds
// the token alone (TestASecretShownOnceIsAloneOnStdout).
func TestAShortTokenSaysTheHourItEnds(t *testing.T) {
	root, token := accessStore(t)
	_, e, code := cliRun(t, root, token, "token", "issue", "ci-hour", "--principal", "owner", "--role", "reader", "--ttl", "1h")
	if code != 0 {
		t.Fatalf("token issue: %s", e)
	}
	ends := time.Now().UTC().Add(time.Hour)
	at := regexp.MustCompile(`expires (\S+ \d\d:\d\d UTC)`).FindStringSubmatch(e)
	if at == nil || !strings.HasPrefix(at[1], ends.Format("2006-01-02")) {
		t.Errorf("an hour's token does not say the hour it ends:\n%s", e)
	}
	o, e, code := cliRun(t, root, token, "token", "list")
	if code != 0 {
		t.Fatalf("token list: %s", e)
	}
	for _, line := range strings.Split(o, "\n") {
		switch {
		case strings.Contains(line, "ci-hour") && !regexp.MustCompile(`\d\d:\d\d UTC`).MatchString(line):
			t.Errorf("token list shows an hour's token by its day alone:\n%s", line)
		case strings.Contains(line, " boot ") && strings.Contains(line, "UTC"):
			t.Errorf("token list shows a week's token by the hour:\n%s", line)
		}
	}
}

// `auth grant --for 30d`, as the help writes it, was taken, and every other
// length of time on the command line refused a day: `token issue --ttl 1d`
// was "invalid value "1d" for flag -ttl: parse error", `agent sponsor --for
// 90d` the same, and `schedule add 2d` "neither a time nor a duration". One
// syntax now reads them all: Go's, and a whole number of days or weeks.
func TestEveryLengthOfTimeTakesDays(t *testing.T) {
	root, token := accessStore(t)
	if _, e, code := cliRun(t, root, token, "add", "about="+fileOf(t, "about.json", `{"title":"About"}`), "-m", "a draft to schedule"); code != 0 {
		t.Fatalf("add: %s", e)
	}
	refused := regexp.MustCompile(`invalid value|parse error|takes a length of time|neither a time|not a number of days|is a length of time|not a length of time`)
	for _, line := range [][]string{
		{"token", "issue", "y", "--principal", "owner", "--ttl", "1d"},
		{"token", "stale", "--idle", "4w"},
		{"auth", "enrol", "ann", "--for", "1d"},
		{"auth", "grant", "ann", "author", "--for", "2w"},
		{"agent", "sponsor", "x", "owner", "--for", "90d"},
		{"agent", "renew", "x", "--for", "90d"},
		{"agent", "cost", "--since", "7d"},
		{"agent", "credential", "issue", "x", "--for", "1d"},
		{"shield", "pause", "x", "--for", "1d", "--reason", "r"},
		{"trust", "add", "x", "--for", "1d"},
		{"schedule", "add", "2d"},
		{"checked", "set", "about", "--every", "1w"},
	} {
		o, e, _ := cliRun(t, root, token, line...)
		if m := refused.FindString(o + e); m != "" {
			t.Errorf("`quilzo %s` refused its length of time (%s):\n%s", strings.Join(line, " "), m, firstLines(o+e, 4))
		}
	}
}

// The top level disagreed with its own help. `-V`, "the same, shorter",
// printed the same four lines as --version; `help zzz` printed every
// command and exited 0, as though zzz were one; `-help` was "no such
// command" though `quilzo log -help` is help; `--root` with no directory
// after it was "there is no "--root" command"; and the global section
// named --root but none of the three places a token is read from.
func TestTheTopLevelDoesWhatItsHelpSays(t *testing.T) {
	o, _, code := cliRun(t, "", "", "-V")
	if code != 0 || strings.TrimSpace(o) != "quilzo "+version {
		t.Errorf("-V, the same as --version but shorter, exited %d with:\n%s", code, o)
	}
	if o, _, _ := cliRun(t, "", "", "--version"); !strings.Contains(o, "Copyright") {
		t.Errorf("--version no longer says the copyright:\n%s", o)
	}
	o, e, code := cliRun(t, "", "", "help", "zzz")
	if code != 2 || !strings.Contains(e, `there is no "zzz" command`) || strings.Contains(o, "global") {
		t.Errorf("`help zzz` exited %d:\n%s%s", code, firstLines(o, 3), firstLines(e, 3))
	}
	if o, e, code := cliRun(t, "", "", "help", "token"); code != 0 || !strings.Contains(o, "quilzo token issue") {
		t.Errorf("`help token` exited %d:\n%s%s", code, firstLines(o, 3), e)
	}
	for _, spelling := range []string{"-help", "--h"} {
		if o, e, code := cliRun(t, "", "", spelling); code != 0 || !strings.Contains(o, "\nglobal\n") {
			t.Errorf("`quilzo %s` exited %d, not the help:\n%s", spelling, code, firstLines(e, 3))
		}
	}
	for _, line := range [][]string{{"--root"}, {"log", "--root"}, {"--root="}, {"--token"}} {
		_, e, code := cliRun(t, "", "", line...)
		if code != 2 || !strings.Contains(e, strings.TrimSuffix(line[len(line)-1], "=")+" needs") || strings.Contains(e, "there is no") {
			t.Errorf("`quilzo %s` exited %d: %s", strings.Join(line, " "), code, firstLines(e, 2))
		}
	}
	o, _, _ = cliRun(t, "", "", "help")
	_, global, _ := strings.Cut(o, "\nglobal\n")
	global, _, _ = strings.Cut(global, "\n\n")
	for _, want := range []string{"--token", "~/.quilzo/token", "QUILZO_TOKEN"} {
		if !strings.Contains(global, want) {
			t.Errorf("the global section does not name %s:\n%s", want, global)
		}
	}
}

// A token file any account can read was used without a word, though the
// file is preferred to QUILZO_TOKEN for being 0600 (tokenFile). It is still
// used, and the command says, once, that it can be read by others and how
// to close it, as ssh does of a key.
func TestATokenFileOthersCanReadIsSaidToBe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows file's mode does not say who may read it")
	}
	root, token := accessStore(t)
	run := func(mode os.FileMode) (string, int) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".quilzo"), 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(home, ".quilzo", "token")
		if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "quilzo-main", "--root", root, "token", "list")
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "HOME="+home, "QUILZO_TOKEN=", "NO_COLOR=1")
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		err := cmd.Run()
		if err != nil {
			t.Errorf("token list with the file at %o: %v\n%s", mode, err, firstLines(e.String(), 3))
		}
		return e.String(), strings.Count(e.String(), file+" can be read")
	}
	if said, n := run(0o644); n != 1 || !strings.Contains(said, "chmod 600") {
		t.Errorf("a token file others can read was used without a word, or said more than once:\n%s", said)
	}
	if said, n := run(0o600); n != 0 {
		t.Errorf("a token file only its owner can read was warned about:\n%s", said)
	}
}

// A mistyped command is offered the nearest one, at every level. Only the
// top level did it, and it offered rows of the privilege table as commands:
// `schedul` was "Did you mean schedule, schedule list?". `token lsit` was
// "unknown token command" and nothing else, `auth grnat` the whole usage
// and no nearer word, a mistyped flag Go's own list of every flag, written
// with one dash, and `config set site.nmae` a pointer to all 129 settings.
func TestAMistypedWordIsOfferedTheNearestOne(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	if _, e, code := cliRun(t, root, "", "add", "about="+fileOf(t, "about.json", `{"title":"About"}`), "-m", "a page to move"); code != 0 {
		t.Fatalf("add: %s", e)
	}
	for _, c := range []struct {
		line []string
		want string
	}{
		{[]string{"token", "lsit"}, "did you mean quilzo token list?"},
		{[]string{"token", "isue", "x"}, "did you mean quilzo token issue?"},
		{[]string{"auth", "grnat", "a", "b"}, "did you mean quilzo auth grant?"},
		{[]string{"records", "lsit"}, "did you mean quilzo records list?"},
		{[]string{"agent", "template", "lsit"}, "did you mean quilzo agent template list?"},
		{[]string{"publish", "--no-a11y-chek"}, "did you mean --no-a11y-check?"},
		{[]string{"move", "about", "x", "--dryrun"}, "did you mean --dry-run?"},
		{[]string{"token", "issue", "z", "--principl", "owner"}, "did you mean --principal?"},
		{[]string{"config", "set", "site.nmae", "Hello"}, "did you mean site.name?"},
	} {
		o, e, code := cliRun(t, root, "", c.line...)
		line := strings.Join(c.line, " ")
		if code == 0 || !strings.Contains(e, c.want) {
			t.Errorf("`quilzo %s` exited %d without %q:\n%s", line, code, c.want, firstLines(o+e, 4))
		}
		// Go's own list of the flags, under a heading nobody wrote, with a
		// dash the help does not use.
		if strings.Contains(o+e, "Usage of ") {
			t.Errorf("`quilzo %s` answered with the flag package's list:\n%s", line, firstLines(o+e, 4))
		}
	}
	_, e, _ := cliRun(t, root, "", "schedul")
	if !strings.Contains(e, "Did you mean schedule?") {
		t.Errorf("`quilzo schedul` was not offered schedule, or was offered a row of the privilege table:\n%s", e)
	}
}

// "-" is standard input where a command reads a file and standard output
// where it writes one, as on every other command line. It was a file name:
// `add fromstdin=-` was "open -: no such file", and `records export -o -`,
// `auditlog export -o -`, `siem jsonl --envelope -` and `compliance sbom -`
// each wrote a file called "-", nothing on standard output, while `export
// json --to -` made a directory of that name. Where a directory goes, "-"
// is refused.
func TestADashIsStandardInputOrOutput(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	run := func(stdin string, args ...string) (string, string, int, string) {
		t.Helper()
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], append([]string{"quilzo-main", "--root", root}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "QUILZO_TOKEN=", "NO_COLOR=1")
		cmd.Stdin = strings.NewReader(stdin)
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		code := 0
		if err := cmd.Run(); err != nil {
			code = -1
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, "-")); err == nil {
			t.Errorf("`quilzo %s` made a file or directory called -", strings.Join(args, " "))
		}
		return o.String(), e.String(), code, dir
	}
	if _, e, code, _ := run(`{"title":"From stdin","blocks":[]}`, "add", "fromstdin=-", "-m", "piped in"); code != 0 {
		t.Fatalf("`add fromstdin=-` exited %d: %s", code, firstLines(e, 3))
	}
	if o, e, code, _ := run("name,price\npen,2\n", "records", "import", "products", "-"); code != 0 {
		t.Errorf("`records import products -` exited %d: %s%s", code, firstLines(o, 3), firstLines(e, 3))
	}
	for _, c := range []struct {
		line []string
		want string
	}{
		{[]string{"records", "export", "products", "-o", "-"}, "name"},
		{[]string{"auditlog", "export", "-o", "-"}, `"seq":`},
		{[]string{"siem", "jsonl", "-o", filepath.Join(t.TempDir(), "log.jsonl"), "--envelope", "-"}, `"first_seq"`},
		{[]string{"compliance", "sbom", "-"}, "CycloneDX"},
		{[]string{"compliance", "aibom", "-"}, "CycloneDX"},
		{[]string{"newsletter", "export", "-"}, "email"},
		// Printed without --out, and written to a file called - with it.
		{[]string{"theme", "export", "--out", "-"}, `"$description"`},
	} {
		o, e, code, _ := run("", c.line...)
		if code != 0 || !strings.Contains(o, c.want) {
			t.Errorf("`quilzo %s` exited %d without %s on standard output:\n%s%s", strings.Join(c.line, " "), code, c.want, firstLines(o, 3), firstLines(e, 3))
		}
	}
	// The help says where - is read from, and does not say it is read
	// wherever a file is: `agent declare -`, `type add -` and `import -`
	// open a file called -, and the global section said "standard input
	// where one is read".
	o, _, _ := cliRun(t, "", "", "help")
	_, global, _ := strings.Cut(o, "\nglobal\n")
	global, _, _ = strings.Cut(global, "\nexit codes\n")
	for _, want := range []string{"add NAME=-", "records import", "records add --from", "newsletter import"} {
		if !strings.Contains(strings.Join(strings.Fields(global), " "), want) {
			t.Errorf("the global section does not say %s reads - as standard input:\n%s", want, global)
		}
	}
	if strings.Contains(global, "where one is read") {
		t.Errorf("the global section says - is standard input wherever a file is read:\n%s", global)
	}
	for _, line := range [][]string{
		{"export", "json", "--to", "-"},
		// The export and its envelope cannot both be the one stream.
		{"siem", "jsonl", "--envelope", "-"},
	} {
		if o, e, code, _ := run("", line...); code == 0 {
			t.Errorf("`quilzo %s` was not refused:\n%s%s", strings.Join(line, " "), firstLines(o, 3), firstLines(e, 3))
		}
	}
}

// A write that has to wait for a lock another process holds says so, and
// gives up after a while rather than waiting for ever without a word.
// `quilzo add` and `auth grant` behind a quilzo stopped with Ctrl-Z, or
// stuck on a hung disk, printed nothing at all until they were killed, so a
// cron job queued up invisibly and a person could not tell a hang from a
// slow command. QUILZO_LOCK_WAIT is how long to wait.
func TestAWriteWaitingOnALockSaysSoAndGivesUp(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	page := fileOf(t, "p.json", `{"title":"Locked"}`)
	for _, c := range []struct {
		lock string
		line []string
	}{
		{"refs.lock", []string{"add", "newp=" + page, "-m", "locked"}},
		{"policy.json.lock", []string{"auth", "grant", "lk", "author"}},
	} {
		unlock, err := atomicfile.Lock(filepath.Join(root, c.lock))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"quilzo-main", "--root", root}, c.line...)...)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "QUILZO_TOKEN=", "NO_COLOR=1", "QUILZO_LOCK_WAIT=3s")
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		err = cmd.Run()
		hung := ctx.Err() != nil
		cancel()
		unlock()
		line := strings.Join(c.line, " ")
		switch {
		case hung:
			t.Errorf("`quilzo %s` behind a held %s was still waiting after 20s, and said:\n%s", line, c.lock, firstLines(e.String(), 4))
		case err == nil:
			t.Errorf("`quilzo %s` behind a held %s succeeded", line, c.lock)
		case !strings.Contains(e.String(), "waiting") || !strings.Contains(e.String(), c.lock):
			t.Errorf("`quilzo %s` did not say what it waited for, or why it stopped:\n%s", line, firstLines(e.String(), 4))
		}
	}
}

// An erasure that cannot be undone, asked at a terminal without --yes, says
// what it would erase and erases nothing, as `demo remove` does. `memory
// forget` run bare to see what it does made every agent forget the
// operator at once, and `fediverse block` dropped the instance's follows.
// A script, whose standard input is not a terminal, goes ahead as it always
// has, as the help says; --yes goes ahead anywhere.
func TestAnErasureAtATerminalWaitsForYes(t *testing.T) {
	root := t.TempDir()
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	me := resolveCaller(root, "").Name
	if _, err := memoryStore(root).Remember(memory.Entry{Agent: "helper", About: me, Kind: memory.Semantic,
		Text: "prefers mornings", Run: "r", By: me}, time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	remembered := func() int {
		t.Helper()
		got, err := memoryStore(root).List(memory.Filter{About: me})
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	blocked := func() int {
		t.Helper()
		list, err := loadBlocklist(root)
		if err != nil {
			t.Fatal(err)
		}
		return len(list.Hosts)
	}
	was := stdinIsTerminal
	t.Cleanup(func() { stdinIsTerminal = was })
	stdinIsTerminal = func() bool { return true }

	if err := cmdMemory(root, []string{"forget"}); err != nil || remembered() != 1 {
		t.Errorf("`memory forget` at a terminal without --yes: %v, %d left of 1", err, remembered())
	}
	if err := cmdFediverse(root, []string{"block", "bad.example"}); err != nil || blocked() != 0 {
		t.Errorf("`fediverse block` at a terminal without --yes: %v, %d blocked", err, blocked())
	}
	if err := cmdMemory(root, []string{"forget", "--yes"}); err != nil || remembered() != 0 {
		t.Errorf("`memory forget --yes`: %v, %d left", err, remembered())
	}
	if err := cmdFediverse(root, []string{"block", "bad.example", "--yes"}); err != nil || blocked() != 1 {
		t.Errorf("`fediverse block --yes`: %v, %d blocked", err, blocked())
	}
	// The others are held the same way, before they look for what they
	// would erase: asked of nothing, each says so and erases nothing, and
	// was before refused for the nothing it found. Only the help named
	// --yes for these, so a command that went on erasing at a terminal
	// would have passed.
	wasW := w
	t.Cleanup(func() { w = wasW })
	for _, c := range []struct {
		name string
		run  func() error
	}{
		{"member remove", func() error { return cmdMember(root, []string{"remove", "nobody"}) }},
		{"newsletter remove", func() error { return cmdNewsletter(root, []string{"remove", "ann@example.com"}) }},
		{"booking cancel --erase", func() error { return cmdBooking(root, []string{"cancel", "b1", "--erase"}) }},
	} {
		var buf bytes.Buffer
		w = out.New(false)
		w.Out = &buf
		if err := c.run(); err != nil || !strings.Contains(buf.String(), "nothing has been erased") {
			t.Errorf("`%s` at a terminal without --yes was not held: %v\n%s", c.name, err, buf.String())
		}
	}
	w = wasW
	// Each erasure the help names takes --yes, and says it waits for one.
	for _, line := range []string{"memory forget", "member disable | enable | remove", "form list | expire | erase",
		"newsletter remove", "booking cancel", "fediverse block", "agent workspace"} {
		help := helpFor(strings.Fields(line)[0], strings.Fields(line)[1:2])
		if !strings.Contains(help, "quilzo "+line) || !strings.Contains(help, "--yes") {
			t.Errorf("the help for `quilzo %s` does not name --yes:\n%s", line, help)
		}
	}
	stdinIsTerminal = func() bool { return false }
	if err := cmdFediverse(root, []string{"block", "worse.example"}); err != nil || blocked() != 2 {
		t.Errorf("a script's `fediverse block` did not go ahead: %v, %d blocked", err, blocked())
	}
}

// The way on that a held erasure prints is the command as it was typed,
// against the store it was typed against. It left --root out, so `quilzo
// --root /srv/site memory forget` said to run `quilzo memory forget --yes`,
// which made the agents of whatever store was in the working directory
// forget. And a word with a space in it was printed bare, so the line
// was refused when it was pasted back.
func TestAHeldErasureSaysHowToGoOnAgainstTheSameStore(t *testing.T) {
	wasTerminal, wasW, wasInvoked := stdinIsTerminal, w, invoked
	t.Cleanup(func() { stdinIsTerminal, w, invoked = wasTerminal, wasW, wasInvoked })
	stdinIsTerminal = func() bool { return true }
	var buf bytes.Buffer
	w = out.New(false)
	w.Out = &buf
	invoked.cmd, invoked.args, invoked.root = "form", []string{"erase", "Ann Lee"}, "/srv/my site"
	if !erasureHeld(false, "1 submission would be erased") {
		t.Fatal("an erasure at a terminal without --yes went ahead")
	}
	if want := `quilzo --root '/srv/my site' form erase 'Ann Lee' --yes`; !strings.Contains(buf.String(), want) {
		t.Errorf("a held erasure does not say %s:\n%s", want, buf.String())
	}
	buf.Reset()
	invoked.cmd, invoked.args, invoked.root = "memory", []string{"forget"}, defaultRoot
	erasureHeld(false, "every agent would forget")
	if want := "quilzo memory forget --yes"; !strings.Contains(buf.String(), want) {
		t.Errorf("a held erasure on the default store does not say %s:\n%s", want, buf.String())
	}
}

// Whether a person is at the keyboard is asked of the terminal itself, as
// whether stdout and stderr are read at one is (out.IsTerminal).
//
// The erasure hold asked a question of its own: whether standard input
// was a character device other than the null device's file. A terminal is
// not the only other character device, so a script reading from one that
// is not a terminal, /dev/zero here, was held for a --yes nobody was there
// to type. And on Windows, where a console and NUL read as the same file,
// an erasure typed at the console was never held at all.
func TestOnlyATerminalIsAPersonAtTheKeyboard(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	run := func(stdin *os.File, line ...string) (string, string, error) {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"quilzo-main", "--root", root}, line...)...)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "QUILZO_TOKEN=", "NO_COLOR=1")
		cmd.Stdin = stdin
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		err := cmd.Run()
		return o.String(), e.String(), err
	}
	zero, err := os.Open("/dev/zero")
	if err != nil {
		t.Skipf("no character device that is not a terminal here: %v", err)
	}
	defer zero.Close()
	for _, line := range [][]string{{"memory", "forget"}, {"fediverse", "block", "bad.example"}} {
		o, e, err := run(zero, line...)
		if err != nil || strings.Contains(o, "nothing has been erased") {
			t.Errorf("`quilzo %s` from /dev/zero, which is no terminal, was held or failed (%v):\n%s%s",
				strings.Join(line, " "), err, firstLines(o, 4), firstLines(e, 3))
		}
	}
	if list, err := loadBlocklist(root); err != nil || len(list.Hosts) != 1 {
		t.Errorf("the block from /dev/zero did not go ahead: %v, %v", err, list)
	}
	// And a terminal is one: the controlling side of a new pseudo-terminal,
	// as the test of out.IsTerminal has it, where the system has them.
	if runtime.GOOS != "linux" {
		return
	}
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer pty.Close()
	o, e, err := run(pty, "fediverse", "block", "worse.example")
	if err != nil || !strings.Contains(o, "nothing has been erased") {
		t.Errorf("`quilzo fediverse block` at a terminal was not held (%v):\n%s%s", err, firstLines(o, 4), firstLines(e, 3))
	}
	if list, err := loadBlocklist(root); err != nil || len(list.Hosts) != 1 {
		t.Errorf("the block at a terminal without --yes went ahead: %v, %v", err, list)
	}
}

// The nearest subcommand was offered only where a command refused the word
// as "unknown X command". Others answer a word they have no case for with
// their usage, and offered nothing: `member idsable`, `agent naswer`,
// `inbox ilst`, `board ehld` and `demo ermove` were each the usage alone.
// And a setting longer than twenty-four letters was near nothing, so
// `config set review.requird_approvals 2` was pointed at all of them.
func TestAMistypedWordAnsweredWithAUsageIsOfferedTheNearestToo(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	for _, c := range []struct {
		line []string
		want string
	}{
		{[]string{"member", "idsable", "m1"}, "did you mean quilzo member disable?"},
		{[]string{"agent", "naswer"}, "did you mean quilzo agent answer?"},
		{[]string{"inbox", "ilst"}, "did you mean quilzo inbox list?"},
		{[]string{"board", "ehld"}, "did you mean quilzo board held?"},
		{[]string{"demo", "ermove"}, "did you mean quilzo demo remove?"},
		{[]string{"config", "set", "review.requird_approvals", "2"}, "did you mean review.required_approvals?"},
	} {
		o, e, code := cliRun(t, root, "", c.line...)
		if code == 0 || !strings.Contains(e, c.want) {
			t.Errorf("`quilzo %s` exited %d without %q:\n%s", strings.Join(c.line, " "), code, c.want, firstLines(o+e, 4))
		}
	}
	// A subcommand that is one, given too little, is not offered another.
	if _, e, code := cliRun(t, root, "", "member", "show"); code == 0 || strings.Contains(e, "did you mean") {
		t.Errorf("`quilzo member show` exited %d, offering another:\n%s", code, firstLines(e, 4))
	}
}
