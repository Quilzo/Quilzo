// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Enquiries: what somebody sent through a form and can be answered, in the
// inbox (internal/admin/enquiry.go) and in `quilzo inbox`.

// enquiryDays is how long one waits in the list. Forms keep answers far
// longer, and an inbox that opened on last spring's would be closed again.
const enquiryDays = 30

func asEnquiry(f *form.Form, s form.Submission) admin.Enquiry {
	e := admin.Enquiry{Submission: s, About: f.Label, From: f.From(s), Who: onOneLine(f.Who(s)), Said: f.Said(s)}
	if e.About == "" {
		e.About = f.Name
	}
	for _, fl := range f.Fields {
		v := s.Values[fl.Name]
		label := fl.Label
		if label == "" {
			label = fl.Name
		}
		switch {
		case fl.Sensitive:
			v = "held, not shown"
		case v == "":
			continue
		}
		e.Lines = append(e.Lines, admin.EnquiryLine{Label: label, Value: v})
	}
	return e
}

func listEnquiries(root string, now time.Time) ([]admin.Enquiry, error) {
	set, err := loadForms(root)
	if err != nil {
		return nil, err
	}
	st, err := openSubmissions(root)
	if err != nil {
		return nil, err
	}
	var all []admin.Enquiry
	var bad error
	for i := range set.Forms {
		f := &set.Forms[i]
		subs, err := st.List(f.Name)
		if err != nil {
			bad = errors.Join(bad, err)
		}
		for _, s := range subs {
			if now.Sub(time.Unix(s.At, 0)) <= enquiryDays*24*time.Hour && f.From(s) != "" {
				all = append(all, asEnquiry(f, s))
			}
		}
	}
	// Those nobody has answered first, the longest wait on top.
	sort.SliceStable(all, func(i, j int) bool {
		if a, b := all[i].Waiting(), all[j].Waiting(); a != b {
			return a
		} else if a {
			return all[i].At < all[j].At
		}
		return all[i].At > all[j].At
	})
	return all, bad
}

// noAddress is how many messages the forms hold that left no address to answer
// them at, which are not enquiries: the inbox said that nobody had written to
// somebody whose form had ten.
func noAddress(root string) int {
	set, err := loadForms(root)
	if err != nil {
		return 0
	}
	st, err := openSubmissions(root)
	if err != nil {
		return 0
	}
	n := 0
	for i := range set.Forms {
		subs, err := st.List(set.Forms[i].Name)
		if err != nil {
			continue // said where the messages themselves are listed
		}
		for _, s := range subs {
			if set.Forms[i].From(s) == "" {
				n++
			}
		}
	}
	return n
}

func getEnquiry(root, name, id string) (admin.Enquiry, *form.Form, error) {
	set, err := loadForms(root)
	if err != nil {
		return admin.Enquiry{}, nil, err
	}
	f, ok := set.Get(name)
	if !ok {
		return admin.Enquiry{}, nil, fmt.Errorf("there is no form called %q", name)
	}
	st, err := openSubmissions(root)
	if err != nil {
		return admin.Enquiry{}, nil, err
	}
	s, err := st.Get(name, id)
	if err != nil {
		return admin.Enquiry{}, nil, err
	}
	if f.From(s) == "" {
		return admin.Enquiry{}, nil, errors.New("they gave no address to answer")
	}
	return asEnquiry(f, s), f, nil
}

// draftEnquiry is an answer from the site's own pages, with a greeting and
// the business's name around it. Where the pages do not answer, the middle is
// left for the person: a made-up price is worse than none.
func draftEnquiry(root string, e admin.Enquiry, caller *Caller) (string, []string, error) {
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return "", nil, err
	}
	_, f, err := getEnquiry(root, e.Form, e.ID)
	if err != nil {
		return "", nil, err
	}
	name := ""
	if d, berr := loadBusiness(root); berr == nil && d != nil {
		name = d.Name
	}
	if name == "" {
		name = strings.TrimSpace(siteName(root))
	}
	text, sources := "", []string(nil)
	if strings.TrimSpace(e.Said) != "" {
		// A model reads what somebody sent only where the form tells them
		// one does (form.Form.Told). Otherwise their question is looked up
		// on the pages here, and goes nowhere.
		a := assistant.Assistant{Name: "enquiries", Title: name, UseModel: len(f.ReadBy) > 0}
		// The start of a long one says what it is about.
		text, sources, err = answerFrom(root, a, plaintext.Clip(e.Said, assistant.MaxQuestion-3, "…"), caller.Name)
		if err != nil && !errors.Is(err, errSiteSilent) {
			return "", nil, err
		}
	}
	if text == "" {
		sources = nil
	}
	return letters.Greeting(e.Who) + "\n\nThank you for writing to us.\n\n" + text + "\n\n" + name + "\n", sources, nil
}

// replyEnquiry sends an answer by mail and keeps it beside what they sent.
func replyEnquiry(root string, e admin.Enquiry, text string, caller *Caller) error {
	if caller.Kind == audit.KindAI || caller.aJob() {
		return errBlocked{errors.New("a person answers a customer. A job's draft is beside what they sent, for a person to send")}
	}
	for _, where := range []string{"/", auth.AreaInbox} {
		if err := authorise(root, caller, auth.ActEditDraft, where); err != nil {
			return err
		}
	}
	seen, known := len(e.Replies), e.At != 0
	e, _, err := getEnquiry(root, e.Form, e.ID)
	if err != nil {
		return err
	}
	if !known {
		// Named from the command line, and read just now.
		seen = len(e.Replies)
	}
	st, err := openSubmissions(root)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if n := len([]rune(text)); n > form.MaxNoteText {
		return fmt.Errorf("an answer is at most %d characters, and this is %d", form.MaxNoteText, n)
	}
	if len(e.Replies) >= form.MaxReplies {
		return errors.New("this one has been answered as often as is kept: write from your own mail from here on")
	}
	action, reply := "enquiry.answered", form.Reply{By: caller.Name, At: time.Now().Unix(), Text: text}
	if text == "" {
		if err := st.Answered(e.Form, e.ID, seen, reply); err != nil {
			return err
		}
	} else {
		p, err := writing(root)
		if err != nil {
			return err
		}
		mailer, err := loadMailer(root)
		if err != nil {
			return err
		}
		if mailer == nil {
			return errNoMail
		}
		m := mail.Message{To: e.From, FromName: onOneLine(p.from.Name), Subject: "Re: " + onOneLine(e.About), Body: text + "\n"}
		if p.from.Business != nil {
			m.ReplyTo = p.from.Business.Email
		}
		// Kept first, so that nobody else sends one in the same moment.
		if err := st.Answered(e.Form, e.ID, seen, reply); err != nil {
			return err
		}
		if err := deliverMail(mailer, m); err != nil {
			return errors.Join(fmt.Errorf("it was not sent: %w", err), st.Unanswered(e.Form, e.ID, reply))
		}
		action = "enquiry.sent"
	}
	return recordE(root, caller.auditRecord(action, "/forms/"+e.Form, audit.Success, map[string]string{"submission": e.ID}))
}

func enquiryHooks(root string, signedIn func(admin.Actor) *Caller) *admin.Enquiries {
	return &admin.Enquiries{
		List: func() ([]admin.Enquiry, error) { return listEnquiries(root, time.Now()) },
		Get: func(name, id string) (admin.Enquiry, error) {
			e, _, err := getEnquiry(root, name, id)
			return e, err
		},
		Draft: func(e admin.Enquiry, by admin.Actor) (string, []string, error) {
			return draftEnquiry(root, e, signedIn(by))
		},
		Reply: func(e admin.Enquiry, text string, by admin.Actor) error {
			return replyEnquiry(root, e, text, signedIn(by))
		},
		Mail: func() (bool, string) {
			m, err := loadMailer(root)
			answers := ""
			if d, berr := loadBusiness(root); berr == nil && d != nil {
				answers = d.Email
			}
			return err == nil && m != nil, answers
		},
	}
}

// enquiryRef is the FORM and ID of enquiry/FORM/ID, as the list names them.
func enquiryRef(ref string) (name, id string, ok bool) {
	rest, ok := strings.CutPrefix(ref, "enquiry/")
	if !ok {
		return "", "", false
	}
	return strings.Cut(rest, "/")
}

func showEnquiry(root, name, id string) error {
	e, _, err := getEnquiry(root, name, id)
	if err != nil {
		return err
	}
	if w.JSON(e) {
		return nil
	}
	w.Human("%senquiry/%s/%s%s  sent %s, to answer at %s\n", bold, name, id, reset, time.Unix(e.At, 0).UTC().Format("2 Jan 2006 15:04 UTC"), printable(e.From))
	for _, l := range e.Lines {
		w.Human("  %s%s%s\n    %s\n", dim, printable(l.Label), reset, indentedForTerminal(l.Value, "    "))
	}
	for _, n := range e.Notes {
		w.Human("  %s%s, by %s%s\n    %s\n", dim, printable(n.Label), printable(n.By), reset, indentedForTerminal(n.Text, "    "))
	}
	for _, r := range e.Replies {
		text := r.Text
		if text == "" {
			text = "Answered another way."
		}
		w.Human("  %s%s, %s%s\n    %s\n", dim, printable(r.By), time.Unix(r.At, 0).UTC().Format("2 Jan 15:04"), reset, indentedForTerminal(text, "    "))
	}
	return nil
}

// answerFrom asks the pages a question for an assistant, without its actions.
func answerFrom(root string, a assistant.Assistant, question, by string) (string, []string, error) {
	idx, _, err := assistantKnowledge(root, a, &Caller{Name: by})
	if err != nil {
		return "", nil, err
	}
	var m assistant.Model
	if a.UseModel {
		m, _ = assistantModelAs(root, a, &Caller{Name: by})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// Asked without its actions: a draft is words for a person to send, and
	// an offer has no place in one. With them, a message no page covers
	// would come back as an offer and no words (assistant.RespondTo), and
	// the draft would be empty where it used to say the site does not
	// answer that.
	a.Actions = nil
	ans, err := assistant.RespondTo(ctx, a, idx, m, question, "")
	if err != nil {
		return "", nil, err
	}
	if ans.Refused {
		return "", nil, errSiteSilent
	}
	// The sentences without their [n] markers. In the chatbot those point
	// at a list of sources under the answer; in a reply the visitor reads
	// they point at nothing. The sources are named to the person instead,
	// and only the ones the answer actually cites.
	var text []string
	var sources []string
	seen := map[string]bool{}
	for _, sen := range ans.Kept {
		text = append(text, sen.Text)
		for _, n := range sen.Cites {
			if n < 1 || n > len(ans.Sources) {
				continue
			}
			h := ans.Sources[n-1]
			title := h.Header()
			if title == "" {
				title = h.Page
			}
			if title != "" && !seen[title] {
				seen[title] = true
				sources = append(sources, title)
			}
		}
	}
	return strings.Join(text, " "), sources, nil
}

// errSiteSilent is said where no page answers.
var errSiteSilent = errors.New("the site does not answer that; it needs a person, which is why they asked for one")
