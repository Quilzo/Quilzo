// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Batchable says whether actions of a commit class may be approved
// together: only those that read or merely act. Anything that writes,
// sends, pays, deletes or publishes is decided one at a time, and so is
// every question.
func Batchable(class string) bool { return class == "reads" || class == "acts" }

var (
	rePays    = lazyre.New(`(?i)\b(pay|payment|purchase|buy|order|checkout|check out|donate|transfer|withdraw|subscribe|book|reserve|renew|upgrade)\b`)
	reDeletes = lazyre.New(`(?i)\b(delete|remove|erase|cancel|deactivate|destroys|unsubscribe)\b`)
	reSends   = lazyre.New(`(?i)\b(send|submit|post|publish|share|invite|sign in|reaches the network|network)\b`)
)

// CommitOf says what letting an action go ahead commits to, from the
// action and the reason it waits: reads, acts, writes, sends, pays,
// deletes, publishes, or answers for a question. writes says a tool is
// declared as one that changes something.
func CommitOf(a Action, why, kind string, writes bool) string {
	if kind == WaitQuestion {
		return "answers"
	}
	if a.Delegate != "" {
		return "acts"
	}
	if a.Tool != "" {
		// A tool call that pays says so in why (internal/spend): paying is
		// what it commits to, whatever else it changes, and paying is never
		// earned away.
		if strings.HasPrefix(why, PaysPrefix) {
			return "pays"
		}
		// A triggered run's write to another system waits because it goes
		// out, so it is a send: decided one at a time, by somebody other
		// than the starter where there is one, and never earned away. As a
		// write it was earnable, so a kind of call approved often enough by
		// hand in runs a person started would have gone out unasked from
		// one nobody started.
		if strings.HasPrefix(why, UnattendedPrefix) {
			return "sends"
		}
		// So is a write that says what the brand rules refuse: it carries a
		// claim to another system's readers, and a person reads what the
		// rules found each time. As a write it was earnable, so a kind of
		// call approved often enough for any other reason would have
		// carried the claim out with nobody shown it.
		if strings.HasPrefix(why, ClaimsPrefix) {
			return "sends"
		}
		if writes {
			return "writes"
		}
		return "reads"
	}
	op := a.Op
	switch {
	case strings.HasPrefix(op, "publish"):
		return "publishes"
	case op == "browser_open" || op == "browser_type" || op == "desktop_type" || op == "browser_sign_in" ||
		op == "web_fetch" || op == "web_search" || ResearchSends[op]:
		// What waits of these carries the model's words to a host: an
		// address, typing, a query. A search of the research indexes, and
		// a citation looked up there, with the web's: left to the words
		// they wait for, one the breaker held was shown as a payment when
		// the run held the draft of an order form, and one asked about
		// first was merely acting, and so earned away as no send is.
		return "sends"
	case op == "file_delete":
		// Into the bin is a write a person can take back; out of the bin
		// is not.
		if strings.Contains(why, "nothing brings back") {
			return "deletes"
		}
		return "writes"
	case op == "shell_run" || op == "code_run":
		// A command that would reach the network from a run nobody
		// started waits because it goes out, as a tool's write from such a
		// run does, and so is a send unless it deletes as well: as a write
		// it was earnable, so a kind of command approved often enough by
		// hand in runs a person started would have reached out unasked
		// from one nobody started. Whether it deletes is read from what
		// follows that hold's words, which name the agent and the hosts and
		// say nothing of the command: a curl to api.remove.bg was shown to
		// the person deciding it as a deletion.
		//
		// A command that destroys says so in those words (internal/shell),
		// and is deleting whatever else it does, even when it also reaches
		// the network.
		said := why
		if strings.HasPrefix(why, UnattendedPrefix) {
			_, said, _ = strings.Cut(why, "; and ")
		}
		switch {
		case strings.Contains(said, RewritesHistory), reDeletes.MatchString(said):
			return "deletes"
		case reSends.MatchString(why) || strings.HasPrefix(why, UnattendedPrefix):
			return "sends"
		}
		return "writes"
	case op == "write_page" || op == "file_write" || op == "file_edit" || op == "file_move" || op == "browser_save" ||
		op == "remember" || op == "forget" ||
		strings.HasPrefix(op, "write_") || strings.HasPrefix(op, "create_") || strings.HasPrefix(op, "update_") ||
		strings.HasPrefix(op, "delete_"):
		if strings.HasPrefix(op, "delete_") || op == "forget" {
			return "deletes"
		}
		return "writes"
	case strings.HasPrefix(op, "read_") || strings.HasPrefix(op, "list_") || strings.HasPrefix(op, "search") ||
		op == "recall" || op == "browser_read" || op == "browser_look" || op == "desktop_read" ||
		op == "browser_scroll" || op == "browser_wait" || op == "browser_hover" || op == "browser_console" ||
		op == "browser_check" || op == "browser_emulate" || op == "browser_navigate" ||
		op == "desktop_look" || op == "file_read" || op == "file_list" || op == "file_search" || op == "decide":
		return "reads"
	}
	switch {
	case strings.HasPrefix(why, UnattendedPrefix):
		// What a hand carries out of a run nobody started is a send
		// whatever else its reason says: a file put into a page, for one.
		// Read before the words, which name the agent and where the hand
		// reaches, so an agent called order-desk had its search shown to
		// the person deciding it as a payment.
		return "sends"
	case rePays.MatchString(why):
		return "pays"
	case reDeletes.MatchString(why):
		return "deletes"
	case reSends.MatchString(why):
		return "sends"
	}
	return "acts"
}

// PaysPrefix begins the reason a paying tool call waits for a person.
const PaysPrefix = "it pays "

// RewritesHistory is the reason a command that deletes or rewrites history
// waits for a person (internal/shell). The command is classed by these
// exact words, not by reDeletes, so that the driver's wording and the class
// cannot drift apart: a command that destroys is deleting, whatever else it
// does, and deleting is never earned away.
const RewritesHistory = "it deletes or rewrites history, which nothing brings back"

// UnattendedPrefix begins the reason a triggered run's write to another
// system, or its hands' reach out to one, waits for a person: what goes
// out from a run nobody started is a person's decision, unless
// administrators granted the agent that tool's or that hand's unattended
// sends (cmd/quilzo agentsends.go).
const UnattendedPrefix = "it goes out from a run nobody started"

// ClaimsPrefix begins the reason a tool's write waits for a person when
// what it would say breaks the brand rules the site is published under, or
// those rules could not be read (cmd/quilzo brandcmd.go).
const ClaimsPrefix = "the brand rules hold it"
