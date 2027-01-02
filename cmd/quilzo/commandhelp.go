// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Asking a command for help, as `quilzo CMD --help` or `quilzo CMD SUB -h`.
//
// The flag was left to each command, and most did not read it. A command
// that does not parse its arguments, or reads the first one as a name, ran:
// `quilzo init --help` in an empty directory created a store there, `quilzo
// fediverse init --help` wrote a signing key, `quilzo browser install --help`
// started a 118 MB download, `quilzo fediverse block --help` refused an
// instance called "--help", and `quilzo token keygen --help` wrote a key to a
// file of that name. Others answered with an error about the word: `quilzo
// oidc --help` was "unknown oidc command", `quilzo saml add --help` one usage
// line and exit 1. A command whose flag set did read it listed its flags and
// then failed, "flag: help requested", exit 1, so a script asking whether a
// command exists was told it does not.
//
// So the question is answered here, before any command runs and before
// anything is moved or opened: the lines of the help about the command, and
// exit 0. A command that answers it itself (helpGoesToTheCommand) is let
// through after those lines so that its flag set lists its flags, and main
// treats the flag.ErrHelp that comes back as the answer it is. A test asks
// every command and subcommand, in an empty directory and in a fresh store,
// and fails on anything written.

// helpAsked reports whether the arguments ask for help. Everything after
// "--" belongs to a program the command runs, whose own -h is not ours.
func helpAsked(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isHelpFlag(a) {
			return true
		}
	}
	return false
}

// isHelpFlag reports whether a is a spelling a flag set answers as help: -h
// or -help, with one dash or two, with or without a value after "=". Only
// three of the eight were taken, and a flag set answered the rest itself,
// after the command had acted: `quilzo init --h` created a store and then
// failed, and `quilzo token keygen --help=true` wrote a key to a file of that
// name.
func isHelpFlag(a string) bool {
	name, ok := strings.CutPrefix(a, "-")
	if !ok {
		return false
	}
	name, _, _ = strings.Cut(strings.TrimPrefix(name, "-"), "=")
	return name == "h" || name == "help"
}

// helpGoesToTheCommand reports whether the command answers the help itself:
// it parses its flags before anything else, and the help flag is the first
// thing after its name. A flag set stops at the first argument that is not a
// flag, so `quilzo booking list x -h` never reached the -h and listed the
// bookings; with anything before the flag, the help's lines are the answer.
func helpGoesToTheCommand(cmd string, args []string) bool {
	key := helpKey(cmd, args)
	// One a word further down, with what it is about before it or not: agent
	// credential issue --help, agent trigger NAME add --help.
	if at := slices.IndexFunc(args, func(a string) bool { return strings.HasPrefix(a, "-") }); at > 1 && answersOwnHelp[key+" "+args[at-1]] {
		return isHelpFlag(args[at])
	}
	if !answersOwnHelp[key] {
		return false
	}
	if strings.Contains(key, " ") {
		args = args[1:]
	}
	return len(args) > 0 && isHelpFlag(args[0])
}

// helpAfter reports whether `quilzo CMD help` asks for CMD's help, as
// `quilzo help CMD` does: CMD takes a subcommand, so "help" where one goes
// is a question and not a page's or an assistant's name. `quilzo decide
// help` answered "unknown decide command "help"", which tells somebody
// typing the natural thing that the command does not exist, and other
// commands took the word as one more argument and ran.
//
// Read from the help, which a test holds to the code's own switches. Left
// to the command where its help names a subcommand called help (`quilzo geo
// help` is its own answer), and where a page or a name may go in the same
// place (`quilzo lock PAGE`), since there "help" is somebody's page.
//
// And where CMD takes nothing but flags, since there "help" can be nothing
// else. Such a command ran with the word left over: `quilzo rollback help`
// put the live site back a version, `quilzo init help` made a store, and
// `quilzo serve help` started the admin.
func helpAfter(cmd string, args []string) bool {
	if len(args) == 0 || args[0] != "help" {
		return false
	}
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	subs, lines, onlyFlags := false, 0, true
	for _, line := range strings.Split(fullHelp(), "\n") {
		rest, ok := strings.CutPrefix(line, "  quilzo "+cmd)
		if !ok || rest == "" || rest[0] != ' ' {
			continue
		}
		lines++
		// What comes before the description. A line whose description
		// follows the command's name has none, and its first word is not
		// a subcommand.
		synopsis := rest[1:]
		if i := helpDescription.FindStringIndex(synopsis); i != nil {
			synopsis = synopsis[:i[0]]
		}
		for _, b := range helpBracketed.FindAllString(synopsis, -1) {
			onlyFlags = onlyFlags && strings.HasPrefix(b, "[-")
		}
		synopsis = helpBracketed.ReplaceAllString(synopsis, " ")
		for _, f := range strings.Fields(synopsis) {
			onlyFlags = onlyFlags && strings.HasPrefix(f, "-")
		}
		for i, alt := range strings.Split(synopsis, " | ") {
			fields := strings.Fields(alt)
			if len(fields) == 0 {
				continue
			}
			for _, w := range strings.Split(fields[0], "|") {
				switch {
				case w == "help":
					return false
				case helpSubcommand.MatchString(w):
					subs = true
				case i == 0 && helpName.MatchString(w):
					// Read in the first alternative only: after a spaced
					// pipe a value may stand alone, as "tool:T" does.
					return false
				}
			}
		}
	}
	return subs || lines > 0 && onlyFlags
}

// helpAfterSub reports whether `quilzo CMD SUB help` asks for the help of
// CMD SUB: everywhere the help names SUB, it takes nothing after it but
// flags and their values, so "help" there can be nothing but a question.
// Such a subcommand ran with the word left over, as `quilzo rollback help`
// did a level up: `quilzo vault enable help` sealed the store and printed
// its key, `quilzo memory forget help` made every agent forget the
// operator, `quilzo fediverse init help` wrote a signing key, and `quilzo
// review approve help` approved the draft for anybody but its author.
//
// Or where SUB takes a file or an id first (helpNeverNamed), since no id is
// called help and a file called help is reached as ./help: `quilzo backup
// create help` wrote a backup called help, and `token revoke help` said "no
// token help". And a level further down, where SUB has subcommands of its
// own: `quilzo shield decoy add help` was a usage error.
//
// Where SUB takes a name, "help" is left to be one: `quilzo decide ask
// help` asks the decider called help.
func helpAfterSub(cmd string, args []string) bool {
	last := len(args) - 1
	if last < 1 || args[last] != "help" {
		return false
	}
	subs := args[:last]
	for _, sub := range subs {
		if !helpSubcommand.MatchString(sub) {
			return false
		}
	}
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	named := false
	for _, line := range strings.Split(fullHelp(), "\n") {
		rest, ok := strings.CutPrefix(line, "  quilzo "+cmd)
		if !ok || rest == "" || rest[0] != ' ' {
			continue
		}
		synopsis := rest[1:]
		if i := helpDescription.FindStringIndex(synopsis); i != nil {
			synopsis = synopsis[:i[0]]
		}
		// A quoted value is one word, however many it holds: the "CI
		// variable" of `shield decoy add --where "CI variable"`.
		synopsis = helpQuoted.ReplaceAllString(synopsis, `"…"`)
		for _, alt := range strings.Split(synopsis, " | ") {
			fields := strings.Fields(alt)
			if !helpLeads(fields, subs) {
				continue
			}
			named = true
			fields = fields[len(subs):]
			if len(fields) > 0 && helpNeverNamed(fields[0]) {
				continue
			}
			after := strings.Join(fields, " ")
			for _, b := range helpBracketed.FindAllString(after, -1) {
				if !strings.HasPrefix(b, "[-") {
					return false
				}
			}
			// A flag's value follows it, written as a name: the FILE of
			// `auditlog export -o FILE`.
			prev := ""
			for _, f := range strings.Fields(helpBracketed.ReplaceAllString(after, " ")) {
				if !strings.HasPrefix(f, "-") && !(strings.HasPrefix(prev, "-") && helpName.MatchString(f)) {
					return false
				}
				prev = f
			}
		}
	}
	return named
}

// helpLeads reports whether a synopsis's words begin with the subcommands
// given, each where the help offers it ("confirm|delete ID" offers both).
func helpLeads(fields, subs []string) bool {
	if len(fields) < len(subs) {
		return false
	}
	for i, sub := range subs {
		if !slices.Contains(strings.Split(fields[i], "|"), sub) {
			return false
		}
	}
	return true
}

// helpNeverNamed reports whether the help's word for what a command takes
// is one "help" cannot be meant as: a file or a directory, which a person
// who does mean one called help writes ./help, or an identifier the program
// made, which is never a word. A name, a page or a person may be called
// help, and is left to be.
//
// The same where it may be left out, written [FILE] or [ID]: read only
// bare, `compliance sbom [FILE]`, `compliance aibom [FILE]` and `newsletter
// export [FILE]` each wrote a file called help when asked for their help.
func helpNeverNamed(w string) bool {
	if inner, ok := strings.CutPrefix(w, "["); ok {
		w, ok = strings.CutSuffix(inner, "]")
		if !ok {
			return false
		}
	}
	for _, alt := range strings.Split(w, "|") {
		alt, _, _ = strings.Cut(alt, ".")
		switch alt {
		case "FILE", "DIR", "ID", "RUN", "RUN-ID", "SEQ", "CID", "N":
			return true
		}
	}
	return false
}

// helpSubcommandsOf is the subcommands the help offers after path, a
// command and the subcommands under it: "list", "issue", "revoke" and the
// rest after "token".
func helpSubcommandsOf(path []string) []string {
	if len(path) == 0 {
		return nil
	}
	cmd, subs := path[0], path[1:]
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	seen := map[string]bool{}
	var words []string
	for _, line := range strings.Split(fullHelp(), "\n") {
		rest, ok := strings.CutPrefix(line, "  quilzo "+cmd)
		if !ok || rest == "" || rest[0] != ' ' {
			continue
		}
		synopsis := rest[1:]
		if i := helpDescription.FindStringIndex(synopsis); i != nil {
			synopsis = synopsis[:i[0]]
		}
		synopsis = helpQuoted.ReplaceAllString(synopsis, `"…"`)
		for _, alt := range strings.Split(synopsis, " | ") {
			fields := strings.Fields(alt)
			if len(fields) <= len(subs) || !helpLeads(fields, subs) {
				continue
			}
			offered := strings.Split(fields[len(subs)], "|")
			// Offered in brackets, each with what it takes: the "[list|save
			// FILE|remove KIND]" of `agent template`.
			if after := strings.Join(fields[len(subs):], " "); strings.HasPrefix(after, "[") {
				inner, _, _ := strings.Cut(after[1:], "]")
				offered = nil
				for _, piece := range strings.Split(inner, "|") {
					if f := strings.Fields(piece); len(f) > 0 {
						offered = append(offered, f[0])
					}
				}
			}
			for _, w := range offered {
				if helpSubcommand.MatchString(w) && !seen[w] {
					seen[w] = true
					words = append(words, w)
				}
			}
		}
	}
	return words
}

// unknownSubcommand is how every command's switch refuses a word it has no
// case for: "unknown token command "lsit"", in eighty-odd places.
var unknownSubcommand = lazyre.New(`^unknown [a-z][a-z -]* command "([^"]*)"`)

// nearestSubcommand adds to a refusal of a subcommand the one most likely
// meant, from the help, as unknownCommand does for a command. `quilzo token
// lsit` was "unknown token command "lsit"" and nothing else, and `records
// lsit` a list of seven to pick from; a person who typed one transposition
// had to find it. Where the refusal named no subcommands, those the help
// offers are named too.
//
// Read from the refusal the command made, in one place, rather than in each
// command's switch: there are eighty of them, each with its own list, and a
// suggestion added to each would be eighty to keep right. The word is found
// on the command line to know whose subcommand it was meant to be, so
// `agent template lsit`, refused as "unknown template command", is offered
// `agent template list`. A refusal of a misused command line is one still,
// exit 2.
func nearestSubcommand(err error) error {
	m := unknownSubcommand.FindStringSubmatch(err.Error())
	if m == nil {
		return nearestInUsage(err)
	}
	if invoked.cmd == "" {
		return err
	}
	at := slices.Index(invoked.args, m[1])
	if at < 0 {
		return err
	}
	path := append([]string{invoked.cmd}, invoked.args[:at]...)
	subs := helpSubcommandsOf(path)
	if len(subs) == 0 {
		return err
	}
	msg := err.Error()
	if near := nearestWords(m[1], subs); len(near) > 0 {
		for i := range near {
			near[i] = "quilzo " + strings.Join(append(path[:len(path):len(path)], near[i]), " ")
		}
		msg += "\n  did you mean " + strings.Join(near, ", or ") + "?"
	}
	if !strings.Contains(err.Error(), "try ") && !strings.Contains(err.Error(), "\n") {
		msg += "\n  quilzo " + strings.Join(path, " ") + " takes " + strings.Join(subs, ", ")
	}
	return errMisused{errors.New(msg)}
}

// nearestInUsage is nearestSubcommand for a command that refuses a word
// it has no subcommand for with its usage, not as "unknown X command":
// `member idsable`, `agent naswer`, `inbox ilst`, `board ehld` and `demo
// ermove` were each their usage and nothing nearer, while `token lsit` was
// offered list. Only for the word after the command, and only where it is
// no subcommand the help offers: `member show` given no id is not offered
// another. A usage that names some other word as the one it does not take
// is about that word.
//
// The refusal is the command's still, under the nearest: its exit is the
// one the command gave it.
func nearestInUsage(err error) error {
	if invoked.cmd == "" || len(invoked.args) == 0 ||
		!strings.HasPrefix(err.Error(), "usage: quilzo "+invoked.cmd+" ") {
		return err
	}
	word := invoked.args[0]
	if strings.HasPrefix(word, "-") {
		return err
	}
	if _, stray, ok := strings.Cut(err.Error(), " does not take "); ok &&
		!strings.HasPrefix(stray, strconv.Quote(word)) {
		return err
	}
	subs := helpSubcommandsOf([]string{invoked.cmd})
	if slices.Contains(subs, word) {
		return err
	}
	near := nearestWords(word, subs)
	if len(near) == 0 {
		return err
	}
	for i := range near {
		near[i] = "quilzo " + invoked.cmd + " " + near[i]
	}
	return withNearest{err, err.Error() + "\n  did you mean " + strings.Join(near, ", or ") + "?"}
}

// withNearest is a refusal with the nearest word added to what it says,
// and otherwise the refusal it was.
type withNearest struct {
	error
	said string
}

func (e withNearest) Error() string { return e.said }

func (e withNearest) Unwrap() error { return e.error }

// helpSubcommand is how a subcommand is written in the help, a lowercase
// word, and helpName how a name a command takes is: in capitals, or quoted.
var (
	helpSubcommand = lazyre.New(`^[a-z][a-z0-9-]*$`)
	helpName       = lazyre.New(`^["A-Z]`)
)

// helpOrVersion are the spellings that print the help or the version, which
// main answers itself.
var helpOrVersion = map[string]bool{"help": true, "-h": true, "--help": true,
	"version": true, "--version": true, "-V": true}

// helpAliases maps a second spelling of a command to the one the help uses,
// so that `quilzo forms --help` finds the lines about `quilzo form`.
var helpAliases = map[string]string{
	"environments": "env", "extensions": "ext", "forms": "form",
	"integration": "integrations", "listings": "listing", "locales": "lang",
	"locks": "lock", "menus": "menu", "notes": "note", "prov": "provenance",
	"record": "records", "sections": "section", "stamp": "timestamp",
	"taxonomy": "terms", "templates": "template", "types": "type",
	"webhooks": "webhook",
}

// helpKey is the command and subcommand help was asked of, under the
// spelling the help uses: "token issue" for `quilzo token issue --help`, and
// "serve" for `quilzo serve --help`.
func helpKey(cmd string, args []string) string {
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return cmd + " " + args[0]
	}
	return cmd
}

// answersOwnHelp is every command that parses its flags before it does
// anything else, so that --help reaches its flag set first and nothing runs.
// The flag set's list says what each flag is for, which the help's one line
// cannot, and it was the answer these commands gave before.
//
// Listed rather than assumed: a command left out answers with the help's
// lines alone, which is safe, and a command listed that starts doing
// something before it parses is caught by the test that asks them all.
var answersOwnHelp = map[string]bool{}

func declareCommandhelp() {
	for _, key := range []string{
		"a11y", "add", "agent cost", "agent could", "agent credential issue", "agent declare", "agent draft",
		"agent lessons adopt", "agent program", "agent prove", "agent receipt", "agent trigger add",
		"agent narrow", "agent probe", "agent run", "agent workspace",
		"analytics", "annotate follow", "apps could",
		"assist", "assistant action", "assistant add", "assurance record",
		"assurance report", "assurance show", "auditlog consistency", "auditlog head",
		"auditlog show", "auth deny", "auth explain", "auth grant", "auth recover", "auth revoke",
		"backup create", "backup restore", "booking add", "booking block", "booking cancel", "booking feed",
		"board add", "booking list", "brand check", "cell warm",
		"checked due", "checked list", "checked set", "compliance accessibility",
		"compliance ai-act", "compliance component", "compliance ksi",
		"compliance site", "compliance ssp", "connect provider add", "connect revoke", "csp", "demo",
		"engagement check", "engagement issue", "engagement open", "entity relies",
		"entity report", "env promote", "evidence push", "evolve run", "experiment add",
		"experiment report", "export", "feature approve", "feature capture",
		"feature check", "feature decline", "feature draft", "feature export",
		"feature from", "feature install", "feature proposals", "feature remove",
		"feature rollback", "find",
		"form erase", "framework adopt", "framework map", "framework status",
		"gateway budget", "gateway route add", "import", "inbox reply", "integrations call",
		"integrations gateway", "integrations import", "integrations template",
		"ipfs id", "ipfs verify", "ipfs write", "lang memory", "lang review", "lang reviewer", "lang translate", "lang translated", "links",
		"listing run", "lock", "log", "logd", "mcp", "media add", "media captions",
		"media edit", "media film", "media focus", "media generate", "media get",
		"media list", "media origin", "media remove", "media renditions",
		"media replace", "media speak", "media transcribe", "memory forget",
		"memory history", "memory list", "memory receipt", "menu add", "menu remove",
		"proof approval", "proof decision", "proof install", "proof publish", "proof script", "proof stamp", "proof verify",
		"move", "note add", "note list", "oidc check", "oidc configure", "pay enable",
		"pay orders", "personalise add", "personalise test", "policy export",
		"policy import", "policy propose", "posture frameworks", "posture scan",
		"posture suppress", "provenance backfill", "provenance check",
		"provenance set", "publish", "records add", "records export", "records import",
		"records list", "redirect add", "render", "research add", "research cite",
		"research claim", "research ideas", "research new", "research plan",
		"research report", "research run", "research search", "review approve",
		"review link", "review require", "rollback", "scan", "schedule add", "schedule run",
		"rights set", "saml add", "scim token", "screen cost", "section add", "section block",
		"section backdrop", "section blocks", "section fields", "section kinds", "section list",
		"section move", "section reuse", "serve",
		"share", "shield block", "shield dry-run", "shield hold", "shield lift",
		"shield list", "shield playbook propose", "shield release", "siem", "site", "site fill", "site import",
		"site new", "spend grant", "start", "studio", "template use",
		"theme apply", "theme check", "theme css", "theme export", "theme fonts",
		"theme generate", "theme import", "theme layer", "theme set", "theme show", "theme tokens",
		"theme unset", "timestamp export", "timestamp stamp", "token delegate", "token exchange",
		"token issue", "token proof", "token stale", "transfer record", "trust add",
		"type bind", "type bind-collection", "vault enable", "vault rewrap",
		"vault rotate", "webhook add",
	} {
		answersOwnHelp[key] = true
	}
}

// commandHelp prints the lines of the help about the command, and the
// subcommand when the help has lines for it. The whole help when it has none,
// which is a command it does not describe.
func commandHelp(cmd string, args []string) {
	text := helpFor(cmd, args)
	if text == "" {
		usage()
		return
	}
	fmt.Print(text)
	fmt.Printf("\n  %severy command, and the exit codes: quilzo help%s\n", dim, reset)
}

// helpFor is the entries of the help (fullHelp) about the command: each
// line that names it, with the lines indented under it that go on to
// describe it.
func helpFor(cmd string, args []string) string {
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
	}
	var all, ofSub []string
	lines := strings.Split(fullHelp(), "\n")
	for i := 0; i < len(lines); i++ {
		rest, ok := strings.CutPrefix(lines[i], "  quilzo "+cmd)
		if !ok || (rest != "" && rest[0] != ' ') {
			continue
		}
		entry := lines[i]
		for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "    ") {
			i++
			entry += "\n" + lines[i]
		}
		all = append(all, entry)
		if sub != "" && helpNames(rest, sub) {
			ofSub = append(ofSub, entry)
		}
	}
	if len(ofSub) > 0 {
		all = ofSub
	}
	if len(all) == 0 {
		return ""
	}
	return strings.Join(all, "\n") + "\n"
}

var (
	helpDescription = lazyre.New(`\s{2,}`)
	helpBracketed   = lazyre.New(`\[[^\]]*\]`)
	helpQuoted      = lazyre.New(`"[^"]*"`)
)

// helpNames reports whether an entry's synopsis offers sub where a
// subcommand goes: "list | show NAME | remove NAME" offers list, show and
// remove, and "ocsf|cef|jsonl --envelope F" each of the three. The same
// reading as the test that checks the help against the code.
func helpNames(synopsis, sub string) bool {
	synopsis = strings.TrimLeft(synopsis, " ")
	if i := helpDescription.FindStringIndex(synopsis); i != nil {
		synopsis = synopsis[:i[0]]
	}
	synopsis = helpBracketed.ReplaceAllString(synopsis, " ")
	for _, alt := range strings.Split(synopsis, " | ") {
		fields := strings.Fields(alt)
		if len(fields) == 0 {
			continue
		}
		for _, w := range strings.Split(fields[0], "|") {
			if w == sub {
				return true
			}
		}
	}
	return false
}
