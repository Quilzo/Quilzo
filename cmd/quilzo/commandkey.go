// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// The one key that lets commands and Claude work in a web app somebody opens
// in the Quilzo window.
//
// The window needs no key, and everything else was refused for the want of
// one nobody had been shown how to make. A press in Settings makes it now and
// puts it where every command looks (tokenFile), and another press takes it
// away. It carries the role author, whoever's it is: with it a command looks,
// changes the draft and asks. What goes online, comes down, is cancelled or
// is deleted stays a press in the window.

// letName is what that key is called in the list of them.
const letName = "commands and Claude"

// pressLet is what a command says without it.
const pressLet = "Open Quilzo, Settings, and press “Let commands and Claude work here”."

// openedInWindow is whether a store is one the Quilzo window opens. A copy of
// it on a server is not: the file this asks about does not travel (stays).
func openedInWindow(root string) bool { return fileExists(deskFile(root)) }

// screenNamed is a screen as the person who types here knows it: called what
// it is on a server, or by its name in their window, and "" when the window has
// no such screen, for the caller to say what to do instead.
func screenNamed(root, path, server string) string {
	if !openedInWindow(root) {
		return server
	}
	if name := admin.DeskName(path); name != "" {
		return name + " in the window"
	}
	return ""
}

// letKeys are the keys for commands that stand.
func letKeys(ts *auth.TokenStore) []auth.Token {
	var keys []auth.Token
	for _, t := range ts.Snapshot() {
		if t.Name == letName && t.Parent == "" && !t.Revoked {
			keys = append(keys, t)
		}
	}
	return keys
}

// keptToken is the key every command looks at first, "" where there is none.
func keptToken() string {
	b, err := atomicfile.Read(tokenFile())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// commandsLet is admin.AnswersNow.Let: whether commands and Claude may work
// here now.
func commandsLet(root string) bool {
	ts, err := loadTokens(root)
	if err != nil {
		return false
	}
	t, err := ts.Authenticate(keptToken(), time.Now())
	return err == nil && t.Name == letName
}

// letCommands is admin.Answers.Let: the press that lets commands and Claude
// work here, and the one that stops them.
func letCommands(root string, on bool, by admin.Actor) error {
	caller := sessionCaller(by)
	if err := authorise(root, caller, auth.ActToken, "/"); err != nil {
		return err
	}
	if on && commandsLet(root) {
		return nil
	}
	return changeLet(root, on, caller)
}

// keepLetting makes a key that is half used up anew, so that what was pressed
// once stays so for as long as Quilzo is opened now and then. One nobody uses
// for three months ends by itself, and opening Quilzo begins it again.
func keepLetting(root string) {
	pol, err := loadPolicy(root)
	if err != nil {
		return
	}
	ts, err := loadTokens(root)
	if err != nil {
		return
	}
	keys := letKeys(ts)
	if len(keys) == 0 {
		return
	}
	last := keys[len(keys)-1]
	if time.Until(time.Unix(last.ExpiresAt, 0)) > time.Duration(last.ExpiresAt-last.CreatedAt)*time.Second/2 {
		return
	}
	owner := sessionCaller(admin.Actor{Name: administrator(pol, ""), Role: auth.RoleAdmin})
	if err := changeLet(root, true, owner); err != nil {
		fmt.Fprintf(os.Stderr, "  the key for commands was not made again: %v\n", err)
	}
}

// changeLet ends the keys there are and, where commands are let in, makes
// one.
func changeLet(root string, on bool, caller *Caller) error {
	file := tokenFile()
	if file == "" {
		return errors.New("this computer does not say where your own files are, so there is nowhere to keep the key")
	}
	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	held := keptToken()
	ours := held == "" || letToken(ts, held)
	var records []audit.Record
	for _, t := range letKeys(ts) {
		if _, err := ts.Revoke(t.ID); err != nil {
			return err
		}
		records = append(records, caller.auditRecord("token.revoke", "/", audit.Success,
			map[string]string{"revoked_id": t.ID, "for": letName}))
	}
	secret := ""
	if on {
		pol, err := loadPolicy(root)
		if err != nil {
			return err
		}
		cfg, err := loadConfig(root)
		if err != nil {
			return err
		}
		var t auth.Token
		secret, t, err = ts.IssueScoped(letName, administrator(pol, caller.Name), auth.RoleAuthor, "/",
			cfg.Dur("token.ttl.max"), auth.RoleAdmin, auth.Scope{})
		if err != nil {
			return err
		}
		if err := ts.RecordKind(t.ID, auth.KindProgram); err != nil {
			return err
		}
		records = append(records, caller.auditRecord("token.issue", "/", audit.Success, map[string]string{
			"issued_id": t.ID, "for": letName, "role": string(t.Role), "kind": auth.KindProgram,
			"expires": time.Unix(t.ExpiresAt, 0).UTC().Format(time.RFC3339)}))
	}
	if err := saveTokens(root, ts); err != nil {
		return err
	}
	for _, r := range records {
		record(root, r)
	}
	if !on {
		if held == "" || !ours {
			return nil
		}
		return os.Remove(file)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if !ours {
		// Somebody's key to another Quilzo. It is theirs, so it is put aside.
		if err := atomicfile.Replace(file, file+".before-"+time.Now().Format("2006-01-02-150405")); err != nil {
			return err
		}
	}
	return atomicfile.Write(file, []byte(secret+"\n"), 0o600)
}

// letToken is whether a key was one of these, still good or not.
func letToken(ts *auth.TokenStore, secret string) bool {
	sum := sha256.Sum256([]byte(secret))
	return slices.ContainsFunc(ts.Snapshot(), func(t auth.Token) bool {
		return t.Name == letName && t.Hash == hex.EncodeToString(sum[:])
	})
}

// errAsksWindow is something a command may not do in a web app that is opened
// in the window.
type errAsksWindow struct{ say string }

func (e errAsksWindow) Error() string { return e.say }

// windowsOwn are the commands the key's role would allow and its owner never
// meant: what people wrote, which is for the person and for no model that
// reads a terminal, and what cannot be taken back, goes to somebody else or
// is seen by visitors at once. A time that is written in the calendar is one
// nobody can book online any more, and whoever it is for is sent a letter.
var windowsOwn = map[string]string{
	"booking list": theirWords, "inbox": theirWords, "assistant gaps": theirWords,
	"board held": theirWords, "board recent": theirWords, "reviews list": theirWords,
	"newsletter list": theirWords, "newsletter export": theirWords,
	"memberdata records": theirWords, "memberdata show": theirWords,

	"booking add": windowsPress, "booking block": windowsPress,
	"booking cancel": windowsPress, "booking missed": windowsPress, "form expire": windowsPress,
	"form erase":    windowsPress,
	"board approve": windowsPress, "board delete": windowsPress,
	"newsletter add": windowsPress, "newsletter remove": windowsPress, "newsletter test": windowsPress,
	"memberdata decide": windowsPress, "memberdata hide": windowsPress, "memberdata let": windowsPress,
	"media remove": windowsPress, "memberdata expire": windowsPress, "register expire": windowsPress,
}

const (
	theirWords   = "What people wrote is read in the Quilzo window, and not from here."
	windowsPress = "That is a press in the Quilzo window, and not a command."
	// windowIsServer is said of the program's own servers.
	windowIsServer = "This web app opens in the Quilzo window: open Quilzo."
)

// windowsTools are the same of the tools.
var windowsTools = map[string]string{"reviews_read": theirWords, "list_chatbot_gaps": theirWords, opFormAnswers: theirWords, opMemberRecords: theirWords,
	opMemberRecordSet: windowsPress}

// byKey is whether somebody came with a key to a web app that opens in the
// window, and not with the press there or as an administrator.
func byKey(root string, c *Caller) bool {
	return c.Credential != "" && !c.Role.AtLeast(auth.RoleAdmin) && openedInWindow(root)
}

// asTheWindow is a refusal for somebody whose web app opens in the window, in
// their words: they were never told of a policy, a role or a token.
func asTheWindow(root, command string, c *Caller, err error) error {
	if err == nil || !openedInWindow(root) {
		return err
	}
	var u *errUnverified
	if errors.As(err, &u) {
		return errBlocked{errAsksWindow{pressLet}}
	}
	var blocked errBlocked
	if !c.Verified || c.Role.AtLeast(auth.RoleAdmin) || !errors.As(err, &blocked) {
		return err
	}
	return errOver(command)
}

func errOver(command string) error {
	what := "That"
	if command != "" {
		what = "quilzo " + command
	}
	return errBlocked{errAsksWindow{what + " is more than commands and Claude may do here. They look, change the pages you work on, and ask you."}}
}

// noneYet is the answer to a command on a computer that has the window, where
// nothing was made yet: that is where one is made.
func noneYet(rootSaid, beside bool, root string) error {
	if rootSaid || !beside || isStore(root) {
		return nil
	}
	return errNotFound{errAsksWindow{"There is no web app yet. Open Quilzo and make one."}}
}

// errOverKey is that a key does not reach as far as what was asked.
type errOverKey struct{ error }

func (e errOverKey) Unwrap() error { return e.error }

// overInTheirWords is asTheWindow for a command that finds out by itself, in
// the middle, that its key does not reach.
func overInTheirWords(root, command string, err error) error {
	var over errOverKey
	if errors.As(err, &over) && openedInWindow(root) {
		return errOver(command)
	}
	// The window has no screen that takes a mail server, and it was named.
	if errors.Is(err, errNoMail) && openedInWindow(root) {
		return errSaid{err, noMailHere}
	}
	return err
}

// noMailHere is said of mail where one person keeps a web app.
const noMailHere = "no mail goes out yet from a web app you keep on your own computer"

// windowNeedsNone are ways in and servers for whoever runs Quilzo for others,
// and need no key anywhere. Beside the window there is nothing to get into,
// and what they give would reach further than the key for commands.
var windowNeedsNone = map[string]bool{"init": true, "logd": true, "auth recover": true}

func windowHasThat(root, cmd string, args []string) error {
	if len(args) > 0 && windowNeedsNone[cmd+" "+args[0]] {
		cmd += " " + args[0]
	}
	if !windowNeedsNone[cmd] || helpAsked(args) || helpAfter(cmd, args) || !openedInWindow(root) {
		return nil
	}
	return errBlocked{errAsksWindow{windowIsServer}}
}

// windowKeeps refuses a command that is the window's own (windowsOwn) to
// anybody but an administrator's key.
func windowKeeps(root, cmd string, args []string, c *Caller) error {
	if !openedInWindow(root) || c.Verified && c.Role.AtLeast(auth.RoleAdmin) {
		return nil
	}
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	if len(args) == 0 {
		args = []string{bareRuns[cmd]}
	}
	// With a flag in front, the word that says what is done may be any of
	// those after it.
	words := args[:1]
	if strings.HasPrefix(args[0], "-") {
		words = args
	}
	say := windowsOwn[cmd]
	for _, word := range words {
		if say == "" {
			say = windowsOwn[cmd+" "+word]
		}
	}
	if say == "" {
		return nil
	}
	return errBlocked{errAsksWindow{say}}
}

// personsStore is the web app the window opens, where somebody's command says
// no other and there is none in their folder: a command typed anywhere is
// about that one.
func personsStore() (root string, ok bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	root = filepath.Join(home, startFolder, defaultRoot)
	return root, isStore(root) && openedInWindow(root)
}

// designBeside has commands take the design of the window's web app from
// beside it, where it is, whatever folder they are run in.
func designBeside(root string) {
	if at := filepath.Join(filepath.Dir(root), "templates"); openedInWindow(root) {
		templatesAt, featureDesignDir, newsletterDesignDir = at, at, at
	}
}

// aboutAStore is whether a command is about a web app that is there already,
// so that the one in the window is meant where no other is said.
func aboutAStore(cmd string, args []string) bool {
	if cmd == "auditlog" || cmd == "audit" { // which run without one where they are given what to read
		return true
	}
	return !storelessWhole[cmd] && !helpOrVersion[cmd] && !strings.HasPrefix(cmd, "__") && !(cmd == "studio" && forOneDesk(args))
}
