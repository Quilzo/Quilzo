// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/mailaddr"
)

// Which server mail goes out by: the Mail screen and `quilzo mail`.
//
// It was a file written by hand, and Quilzo on somebody's own Cloudflare
// account has no files anybody can write by hand.

// reMailHost is a mail server's name.
var reMailHost = lazyre.New(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// mailPorts are the ports the form offers, the usual one first. 25 is for one
// server speaking to another; a relay on an office's own network may still
// have only that, and Cloudflare lets nothing out by it (cloud/part.js).
func mailPorts() []int {
	if runtime.GOOS == "js" {
		return []int{587, 465, 2525, 2587}
	}
	return []int{587, 465, 2525, 2587, 25}
}

// readMail is what mail.json says, the zero value where there is none.
func readMail(root string) (mailConfig, error) {
	var c mailConfig
	b, err := atomicfile.Read(mailConfigPath(root))
	if errors.Is(err, os.ErrNotExist) {
		b, err = atomicfile.Read(legacyMailConfigPath(root))
	}
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// mailNow is how mail is set up, without the password.
func mailNow(root string) admin.MailNow {
	c, err := readMail(root)
	now := admin.MailNow{From: c.From, Username: c.Username, Password: c.Password != "", Ports: mailPorts()}
	if host, port, serr := net.SplitHostPort(c.Host); serr == nil {
		now.Host = host
		now.Port, _ = strconv.Atoi(port)
	}
	if now.Port != 0 && !slices.Contains(now.Ports, now.Port) {
		now.Ports = append(now.Ports, now.Port)
	}
	m, lerr := loadMailer(root)
	if now.On = m != nil; err == nil {
		err = lerr
	}
	if err != nil {
		now.Problem = err.Error()
	}
	return now
}

// checkedMail is ask as mail.json keeps it, was being what is there now.
func checkedMail(ask admin.MailAsk, was mailConfig) (mailConfig, error) {
	var none mailConfig
	host := strings.TrimSpace(ask.Host)
	if !reMailHost.MatchString(host) && net.ParseIP(host) == nil {
		return none, errors.New("give the mail server's name, such as smtp.example.org, with no address or port in it")
	}
	if ask.Port < 1 || ask.Port > 65535 {
		return none, errors.New("the port is a number your mail service gives, most often 587")
	}
	if runtime.GOOS == "js" && !slices.Contains(mailPorts(), ask.Port) {
		return none, errors.New("Cloudflare lets no mail out by that port; use 587, 465, 2525 or 2587, whichever your mail service has")
	}
	from, ok := mailaddr.Normal(ask.From)
	if !ok {
		return none, errors.New("give the address letters come from, such as hello@example.org")
	}
	c := mailConfig{Host: net.JoinHostPort(host, strconv.Itoa(ask.Port)), From: from,
		Username: strings.TrimSpace(ask.Username), Password: ask.Password}
	if len(c.Username) > 320 || len(c.Password) > 4096 || strings.ContainsFunc(c.Username+c.Password, unicode.IsControl) {
		return none, errors.New("the user name or the password is not one a mail service gives")
	}
	switch {
	case c.Username == "" && c.Password != "":
		return none, errors.New("give the user name that goes with the password")
	case c.Username != "" && c.Password == "":
		// Kept for the server it was given for and no other: whoever could
		// name another would be sent it.
		if was.Password == "" || !strings.EqualFold(was.Host, c.Host) || was.Username != c.Username {
			return none, errors.New("give the password that goes with the user name; one kept here is only ever sent to the server it was given for")
		}
		c.Password = was.Password
	}
	return c, nil
}

// setMail keeps where mail goes out, and tells the security contact by the way
// it went out before: every alert goes by this, so whoever changes it could
// silence them.
func setMail(root string, ask admin.MailAsk, caller *Caller) error {
	was, _ := readMail(root)
	c, err := checkedMail(ask, was)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	before, _ := loadMailer(root)
	if err := atomicfile.Write(mailConfigPath(root), append(b, '\n'), 0o600); err != nil {
		return err
	}
	if c != was {
		tellMailChanged(root, before, fmt.Sprintf("Mail now goes out through %s, as %s. %s changed it.", c.Host, c.From, caller.Name))
	}
	return recordE(root, caller.auditRecord("mail.set", "/mail", audit.Success, map[string]string{"server": c.Host, "from": c.From}))
}

// stopMail forgets the server, the password with it.
func stopMail(root string, caller *Caller) error {
	before, _ := loadMailer(root)
	for _, path := range []string{mailConfigPath(root), legacyMailConfigPath(root)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	tellMailChanged(root, before, caller.Name+" turned mail off. Quilzo sends no more letters, alerts among them, until a mail server is given again.")
	return recordE(root, caller.auditRecord("mail.stopped", "/mail", audit.Success, nil))
}

func tellMailChanged(root string, by *mail.Mailer, summary string) {
	to := securityAddress(root)
	if by == nil || to == "" {
		return
	}
	by.Patience = mailTestPatience
	inBackground(func() {
		outcome, detail := audit.Success, map[string]string{"about": "mail"}
		if err := deliverMail(by, mail.Message{To: to, Subject: "Quilzo: where mail goes out was changed",
			Body: summary + "\n\nIf that was not agreed, look at who may sign in.\n\nThis was sent by Quilzo, the way mail went out before."}); err != nil {
			outcome, detail["error"] = audit.Failure, err.Error()
		}
		record(root, audit.Record{Action: "mail.told", Resource: "/mail", Outcome: outcome,
			Principal: "mail", Kind: audit.KindService, Verified: true, Detail: detail})
	})
}

// mailTestPatience is how long somebody waits to hear how a test went.
const mailTestPatience = 40 * time.Second

// testMail sends one letter, and says what the server said if it would not.
func testMail(root, to string, caller *Caller) error {
	addr, ok := mailaddr.Normal(to)
	if !ok {
		return errors.New("say which address to send the test to")
	}
	m, err := loadMailer(root)
	if err != nil {
		return err
	}
	if m == nil {
		return errNoMail
	}
	m.Patience = mailTestPatience
	err = deliverMail(m, mail.Message{To: addr, Subject: "A test from Quilzo",
		Body: "Mail works: this came from your Quilzo, through " + m.Host + ".\n\nNothing else to do."})
	outcome := audit.Success
	if err != nil {
		outcome, err = audit.Failure, fmt.Errorf("%s did not take the letter: %w", m.Host, err)
	}
	record(root, caller.auditRecord("mail.tested", "/mail", outcome, nil))
	return err
}

// errNoMail is said wherever a letter would go and no server is given.
var errNoMail = errors.New("no mail is set up. Give your mail server under Settings, Mail, or with quilzo mail set")

func mailHooks(root string, signedIn func(admin.Actor) *Caller) *admin.MailHooks {
	return &admin.MailHooks{
		Now:  func() admin.MailNow { return mailNow(root) },
		Set:  func(ask admin.MailAsk, by admin.Actor) error { return setMail(root, ask, signedIn(by)) },
		Stop: func(by admin.Actor) error { return stopMail(root, signedIn(by)) },
		Test: func(to string, by admin.Actor) error { return testMail(root, to, signedIn(by)) },
	}
}

const mailUsage = "usage: quilzo mail [show]\n" +
	"       quilzo mail set HOST[:PORT] --from ADDRESS [--user NAME < password.txt]\n" +
	"       quilzo mail test ADDRESS\n" +
	"       quilzo mail off"

func cmdMail(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"show"}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "show":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		now := mailNow(root)
		if w.JSON(now) {
			return nil
		}
		switch {
		case now.Problem != "":
			return errors.New(now.Problem)
		case !now.On:
			w.Human("No mail is set up, so nothing is sent: no sign-up links, codes, newsletters or alerts.\n  quilzo mail set HOST --from ADDRESS --user NAME < password.txt\n")
		default:
			w.Human("Mail goes out through %s, port %d, as %s.\n", printable(now.Host), now.Port, printable(now.From))
			if now.Username != "" {
				w.Human("  signed in as %s\n", printable(now.Username))
			}
		}
		return nil
	case "set":
		return mailSetCmd(root, args[1:], caller)
	case "test":
		if len(args) != 2 {
			return errMisused{errors.New(mailUsage)}
		}
		if err := testMail(root, args[1], caller); err != nil {
			return err
		}
		w.Human("The mail server took a test for %s. If it does not arrive, look in the spam folder.\n", printable(args[1]))
		return nil
	case "off":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		if err := stopMail(root, caller); err != nil {
			return err
		}
		w.Human("Mail is off, and the server and its password are forgotten.\n")
		return nil
	}
	return errMisused{fmt.Errorf("unknown mail command %q\n%s", args[0], mailUsage)}
}

func mailSetCmd(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("mail set", flag.ContinueOnError)
	from := fs.String("from", "", "the address letters come from")
	user := fs.String("user", "", "the name to sign in to the mail server with; the password is read from standard input")
	var names []string
	err := parseFlags(fs, args, &names, 1)
	if err != nil {
		return err
	}
	if len(names) != 1 {
		return errMisused{errors.New(mailUsage)}
	}
	ask := admin.MailAsk{Host: names[0], Port: mailPorts()[0], From: *from, Username: *user}
	if host, port, err := net.SplitHostPort(names[0]); err == nil {
		ask.Host = host
		if ask.Port, err = strconv.Atoi(port); err != nil {
			return errMisused{errors.New("the port is a number, most often 587")}
		}
	}
	if *user != "" {
		if ask.Password, err = secretValue(); err != nil {
			return err
		}
	}
	if err := setMail(root, ask, caller); err != nil {
		return err
	}
	w.Human("Mail goes out through %s as %s. Try it: quilzo mail test ADDRESS\n", printable(names[0]), printable(*from))
	return nil
}
