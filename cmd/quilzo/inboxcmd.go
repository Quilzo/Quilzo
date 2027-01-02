// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/handoff"
	"github.com/quilzo/quilzo/internal/out"
)

// The inbox: conversations a site's chatbots handed to a person.
//
// The public site writes them, because that is where a visitor is; the admin
// and this command read and answer them. Both processes append to the same
// files, which internal/handoff arranges so that neither needs a lock.

func handoffDir(root string) string { return filepath.Join(root, "handoff") }

func handoffStore(root string) *handoff.Store {
	return &handoff.Store{Dir: handoffDir(root)}
}

// handoffKeep is how long each assistant keeps its conversations.
func handoffKeep(root string) func(string) time.Duration {
	set, err := assistant.Load(assistantsPath(root))
	return func(name string) time.Duration {
		if err != nil || set == nil {
			return 0
		}
		a, ok := set.Get(name)
		if !ok {
			return 0
		}
		return time.Duration(a.Keep()) * 24 * time.Hour
	}
}

// recordHandoff writes that something happened in a conversation, and never
// what was said. The visitor is recorded by where they came from, as every
// other visitor action is.
func recordHandoff(root, action, name, id, who string, kind audit.Kind) {
	record(root, audit.Record{Action: action, Resource: "/ask/" + name,
		Outcome: audit.Success, Principal: who, Kind: kind,
		Detail: map[string]string{"conversation": id}})
}

// suggestReply asks an assistant the visitor's last message, from the same
// knowledge it answers visitors with, and returns its answer as a draft.
// It is by's asking, charged to them and not to the chatbot's visitors'
// budget (chatbotConsumers).
func suggestReply(root, name, question, by string) (string, []string, error) {
	if strings.TrimSpace(question) == "" {
		return "", nil, fmt.Errorf("the visitor has not asked anything yet")
	}
	set, err := assistant.Load(assistantsPath(root))
	if err != nil {
		return "", nil, err
	}
	a, ok := set.Get(name)
	if !ok {
		return "", nil, fmt.Errorf("the chatbot %s no longer exists", name)
	}
	return answerFrom(root, a, question, by)
}

// inboxHooks is the admin's inbox, over the store.
func inboxHooks(root string, signedIn func(admin.Actor) *Caller) *admin.Inbox {
	st := handoffStore(root)
	return &admin.Inbox{
		List: st.List,
		Get:  st.Get,
		Reply: func(name, id, by, text string) error {
			if err := visitorCanRead(root, name); err != nil {
				return err
			}
			_, err := st.Say(name, id, handoff.Person, by, text, time.Now())
			return err
		},
		Close: func(name, id, by string) error {
			return st.Close(name, id, by, time.Now())
		},
		Suggest: func(name, question, by string) (string, []string, error) {
			return suggestReply(root, name, question, by)
		},
		Enquiries: enquiryHooks(root, signedIn),
		Titles: func() map[string]string {
			out := map[string]string{}
			if set, err := assistant.Load(assistantsPath(root)); err == nil && set != nil {
				for _, a := range set.Assistants {
					out[a.Name] = a.Title
				}
			}
			return out
		},
	}
}

func inboxUsage() error {
	return errMisused{fmt.Errorf(`usage: quilzo inbox <command>

  list                        everybody who wrote, the ones waiting for a reply first
  show WHICH                  one of them: ASSISTANT/ID, or enquiry/FORM/ID
  reply WHICH "text"          answer it; an enquiry is answered by mail, and
                              one answered already only with --again
  close WHICH                 end it; for an enquiry, it was answered another way`)}
}

func splitConversation(arg string) (string, string, error) {
	name, id, ok := strings.Cut(arg, "/")
	if !ok || !handoff.ValidID(id) {
		return "", "", errMisused{fmt.Errorf("%q is not a conversation; they are named "+
			"ASSISTANT/ID or enquiry/FORM/ID, as `quilzo inbox list` shows them", arg)}
	}
	return name, id, nil
}

// sayNoAddress says where the messages are that nobody can answer.
func sayNoAddress(root string, n int) {
	if n > 0 {
		w.Human("  %s without an address to answer: under %s\n", count(n, "message"), screenNamed(root, "/forms", "Forms"))
	}
}

func cmdInbox(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	st := handoffStore(root)
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		all, err := st.List()
		if err != nil {
			return err
		}
		var enquiries []admin.Enquiry
		may := mayReadEnquiries(root)
		if may == nil {
			if enquiries, err = listEnquiries(root, time.Now()); err != nil {
				return err
			}
		} else {
			w.Notes().Human("  What came through the forms is left out: %v\n", may)
		}
		// Who may read the messages is told how many there are, and nobody else.
		silent := 0
		if may == nil {
			silent = noAddress(root)
		}
		if w.Mode == out.JSON {
			rows := make([]map[string]any, 0, len(all))
			for _, c := range all {
				state := "answered"
				switch {
				case c.Waiting():
					state = "waiting"
				case c.Closed:
					state = "ended"
				}
				rows = append(rows, map[string]any{"assistant": c.Assistant, "id": c.ID,
					"state": state, "messages": len(c.Messages)})
			}
			sent := make([]map[string]any, 0, len(enquiries))
			for _, e := range enquiries {
				state := "answered"
				if e.Waiting() {
					state = "waiting"
				}
				sent = append(sent, map[string]any{"form": e.Form, "id": e.ID, "state": state, "at": e.At})
			}
			w.JSON(map[string]any{"conversations": rows, "enquiries": sent, "without_address": silent})
			return nil
		}
		if len(all) == 0 && len(enquiries) == 0 {
			if silent == 0 {
				fmt.Println("  nobody has written")
			}
			sayNoAddress(root, silent)
			return nil
		}
		// Whoever has waited longest first, however they wrote.
		type line struct {
			waiting bool
			at      time.Time
			text    string
		}
		var lines []line
		for _, e := range enquiries {
			state := "answered"
			if e.Waiting() {
				state = "waiting"
			}
			lines = append(lines, line{e.Waiting(), time.Unix(e.At, 0),
				fmt.Sprintf("  enquiry/%s/%s  %-8s %s", e.Form, e.ID, state, onOneLine(truncate(e.Said, 70)))})
		}
		for _, c := range all {
			state := "answered"
			switch {
			case c.Waiting():
				state = "waiting"
			case c.Closed:
				state = "ended"
			}
			last, at := "", c.Last
			if n := len(c.Messages); n > 0 {
				last = c.Messages[n-1].Text
			}
			if c.Waiting() {
				at = c.Since()
			}
			lines = append(lines, line{c.Waiting(), at,
				fmt.Sprintf("  %s/%s  %-8s %s", c.Assistant, c.ID, state, onOneLine(truncate(last, 70)))})
		}
		slices.SortStableFunc(lines, func(a, b line) int {
			switch {
			case a.waiting != b.waiting:
				if a.waiting {
					return -1
				}
				return 1
			case a.waiting:
				return a.at.Compare(b.at)
			}
			return b.at.Compare(a.at)
		})
		for _, l := range lines {
			fmt.Println(l.text)
		}
		sayNoAddress(root, silent)
		return nil
	case "show":
		if len(args) != 2 {
			return inboxUsage()
		}
		if name, id, ok := enquiryRef(args[1]); ok {
			if err := mayReadEnquiries(root); err != nil {
				return err
			}
			return showEnquiry(root, name, id)
		}
		name, id, err := splitConversation(args[1])
		if err != nil {
			return err
		}
		c, err := st.Get(name, id)
		if err != nil {
			return err
		}
		// The conversation itself under --json. This printed its prose
		// whatever was asked for, so a script reading a handoff got the
		// terminal's rendering of it to parse.
		if w.JSON(c) {
			return nil
		}
		fmt.Printf("%s%s/%s%s  opened %s\n", bold, name, id, reset,
			c.Opened.Format("2 Jan 2006 15:04 UTC"))
		if c.Question != "" {
			fmt.Printf("  %sthey had asked: %s%s\n", dim, onOneLine(c.Question), reset)
		}
		for _, m := range c.Messages {
			who := "visitor"
			if m.From == handoff.Person {
				who = m.By
			}
			// Every line of the message at the message's depth. Its later
			// lines were printed flush, so a visitor who copied this
			// layout into a handoff printed a line reading as a member of
			// staff's reply, approving whatever the visitor liked.
			fmt.Printf("  %s%s, %s%s\n    %s\n", dim, onOneLine(who),
				m.At.Format("2 Jan 15:04"), reset, indentedForTerminal(m.Text, "    "))
		}
		if c.Closed {
			fmt.Printf("  %sended%s\n", dim, reset)
		}
		return nil
	case "reply", "close":
		fs := flag.NewFlagSet("inbox "+args[0], flag.ContinueOnError)
		again := new(bool)
		if args[0] == "reply" {
			again = fs.Bool("again", false, "write to somebody whose enquiry was answered already")
		}
		if err := parseOnce(fs, args[1:]); err != nil {
			return err
		}
		rest := fs.Args()
		// Where the refusal below says to add it, which is past the words.
		// Those may begin with a dash of their own, so nothing else is read
		// as a flag there.
		if n := len(rest); args[0] == "reply" && n == 3 && (rest[2] == "--again" || rest[2] == "-again") {
			*again, rest = true, rest[:2]
		}
		if (args[0] == "reply" && len(rest) != 2) || (args[0] == "close" && len(rest) != 1) {
			return inboxUsage()
		}
		text := ""
		if args[0] == "reply" {
			text = rest[1]
		}
		if name, id, ok := enquiryRef(rest[0]); ok && args[0] == "reply" && !*again && mayReadEnquiries(root) == nil {
			// The screen shows what was answered above the box. Nothing is
			// shown here.
			if e, _, err := getEnquiry(root, name, id); err == nil && !e.Waiting() {
				return errBlocked{errors.New("somebody answered it already: read it with quilzo inbox show " + rest[0] + ", and add --again to write once more")}
			}
		}
		if err := inboxAnswer(root, args[0], rest[0], text,
			resolveCaller(root, "")); err != nil {
			return err
		}
		if args[0] == "reply" {
			w.Human("  sent\n")
		} else {
			w.Human("  ended\n")
		}
		return nil
	}
	return inboxUsage()
}

// mayReadEnquiries says whether whoever asks may read what was sent through a
// form, as the screens ask.
func mayReadEnquiries(root string) error {
	return authorise(root, resolveCaller(root, ""), auth.ActEditDraft, "/")
}

// visitorCanRead refuses a reply the visitor has no way to read. A
// conversation is read at its chatbot's public address, which answers 404
// once the chatbot is no longer public or no longer declared; a reply was
// still reported sent, and staff went on answering into a conversation
// nobody could read. Ending it is still allowed.
func visitorCanRead(root, name string) error {
	set, err := assistant.Load(assistantsPath(root))
	if err != nil {
		return err
	}
	a, ok := set.Get(name)
	if !ok {
		return fmt.Errorf("the visitor cannot read a reply: chatbot %s is no longer declared, "+
			"so its conversations' addresses answer nothing. Declare it again, public, "+
			"for them to see one, or end the conversation", name)
	}
	if !a.Public {
		return fmt.Errorf("the visitor cannot read a reply: chatbot %s is not public, "+
			"so its conversations' addresses answer nothing. Make it public again "+
			"for them to see one, or end the conversation", name)
	}
	return nil
}

// inboxAnswer replies to or ends a conversation, as caller, and records it.
func inboxAnswer(root, act, ref, text string, caller *Caller) error {
	if name, id, ok := enquiryRef(ref); ok {
		if act == "reply" && strings.TrimSpace(text) == "" {
			return errMisused{errors.New("the answer is empty")}
		}
		return replyEnquiry(root, admin.Enquiry{Submission: form.Submission{Form: name, ID: id}}, text, caller)
	}
	name, id, err := splitConversation(ref)
	if err != nil {
		return err
	}
	if caller.Kind == audit.KindAI {
		return fmt.Errorf("a person answers a visitor who asked for one. A " +
			"model's draft is a suggestion on the inbox screen, for a person " +
			"to send")
	}
	st := handoffStore(root)
	switch act {
	case "reply":
		if err := visitorCanRead(root, name); err != nil {
			return err
		}
		_, err = st.Say(name, id, handoff.Person, caller.Name, text, time.Now())
	case "close":
		err = st.Close(name, id, caller.Name, time.Now())
	default:
		return inboxUsage()
	}
	if err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("handoff."+act, "/ask/"+name,
		audit.Success, map[string]string{"conversation": id}))
}
