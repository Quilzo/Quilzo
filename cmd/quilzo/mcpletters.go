// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/mcp"
)

// registerLetterOps are what an agent, and the assistant, may do about the
// letters customers get: read what they say, and change it where a person
// says yes. Neither shows who was written to.
func registerLetterOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "letters_read", NeedsRole: "author",
		Summary: "what customers are sent by themselves after they book or buy: which letters go, what each says, how many went",
		Detail: "The letters are booked, before (the day before), cancelled, paid and thanks. missing says why none could go. " +
			"Nothing here says who was written to.",
		Keywords: []string{"letter", "letters", "email", "mail", "reminder", "remind", "confirmation", "thank", "customer", "no-show", "missed", "appointment", "booked"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		now, err := lettersNow(root)
		if err != nil {
			return nil, err
		}
		var each []map[string]any
		for _, l := range now.Letters {
			each = append(each, map[string]any{"letter": l.Key, "goes": l.When, "sent": !l.Off, "subject": l.Subject, "words": l.Words,
				"went_30_days": now.Went[l.Key], "could_not_be_sent": now.Failed[l.Key]})
		}
		marks := map[string]string{}
		for _, m := range letters.Marks {
			marks[m.Mark] = m.Means
		}
		b, err := mcpJSON(map[string]any{"on": now.On, "missing": now.Missing, "takes_bookings": now.Bookings, "takes_payments": now.Shop, "letters": each, "marks": marks})
		return string(b), err
	})
	srv.Register(mcp.Operation{
		Name: "letters_set", NeedsRole: "publisher", Writes: true,
		Summary: "turn the letters customers get on or off, or change one: its subject, its words, whether it goes",
		Detail: "Give turn, or letter with what changes about it. Keep the marks in braces that letters_read lists: they become the service, the day and the place. " +
			"Promise nothing in one that the person did not say, and never offer anything for a good review.",
		Args: map[string]string{"turn": "on or off, for all of them", "letter": "booked, before, cancelled, paid or thanks",
			"subject": "its subject", "words": "what it says, between the greeting and the name", "send": "yes or no, for this one"},
		Keywords: []string{"letter", "letters", "email", "mail", "reminder", "remind", "confirmation", "thank", "customer", "turn", "on", "off", "change", "write"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := noBlanks(a); err != nil {
			return nil, err
		}
		text := func(k string) string { s, _ := a[k].(string); return s }
		turn, kind, send := text("turn"), text("letter"), text("send")
		var err error
		switch {
		case turn != "" && kind != "" || turn == "" && kind == "":
			return nil, &mcp.Refusal{Reason: "give turn, or letter with what changes about it"}
		case turn == "on" || turn == "off":
			err = turnLetters(root, turn == "on", caller)
		case turn != "" || send != "" && send != "yes" && send != "no":
			return nil, &mcp.Refusal{Reason: "turn is on or off, and send is yes or no"}
		default:
			s, lerr := loadLetters(root)
			if lerr != nil {
				return nil, lerr
			}
			o := s.Own[kind]
			if v := text("subject"); v != "" {
				o.Subject = v
			}
			if v := text("words"); v != "" {
				o.Words = v
			}
			if send != "" {
				o.Off = send == "no"
			}
			err = setLetter(root, kind, o, caller)
		}
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		return "Kept. The Letters screen shows each as it arrives, and sends a test.", nil
	})
}
