// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/mail"
)

func TestAnEnquiryIsAnsweredFromTheInbox(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"contact": map[string]any{"title": "Contact", "description": "How to reach us.",
		"sections": []any{map[string]any{"business": map[string]any{"title": "Find us"}}}}})
	if err := runBusiness(t, root, "set", "name=Hart's", "reach=visit", "email=hello@harts.example", "street=1 High Street", "town=York", "country=GB", "hours=Mon-Fri 9:00-17:00; Sat 10:00-14:00"); err != nil {
		t.Fatal(err)
	}
	set := &form.Set{}
	if err := set.Add(form.Form{Name: "contact", Label: "Contact us", Notice: "We read this.", Fields: []form.Field{
		{Name: "name", Label: "Your name", Kind: form.Line}, {Name: "email", Label: "Email", Kind: form.Email},
		{Name: "message", Label: "Message", Kind: form.Para}, {Name: "health", Label: "Health", Kind: form.Line, Sensitive: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := set.Add(form.Form{Name: "survey", Label: "Survey", Notice: "We read this.", Fields: []form.Field{{Name: "said", Label: "Said", Kind: form.Para}}}); err != nil {
		t.Fatal(err)
	}
	if err := saveForms(root, set); err != nil {
		t.Fatal(err)
	}
	st, err := openSubmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	id := func(c string) string { return strings.Repeat(c, 32) }
	put := func(c, in string, ago time.Duration, v map[string]string) {
		t.Helper()
		if err := st.Put(form.Submission{ID: id(c), Form: in, At: time.Now().Add(-ago).Unix(), Values: v}); err != nil {
			t.Fatal(err)
		}
	}
	put("a", "contact", time.Hour, map[string]string{"name": "Ann", "email": "ann@example.com", "message": "What time do you open on Saturday?", "health": "asthma"})
	put("b", "contact", 48*time.Hour, map[string]string{"name": "win a prize at evil.example", "email": "ben@example.com", "message": "Zzyzx quux?"})
	put("c", "contact", 40*24*time.Hour, map[string]string{"email": "old@example.com", "message": "Last spring's"})
	put("d", "survey", time.Hour, map[string]string{"said": "No address"})

	all, err := listEnquiries(root, time.Now())
	if err != nil || len(all) != 2 || all[0].ID != id("b") || all[1].ID != id("a") {
		t.Fatalf("listed %+v %v", all, err)
	}
	for _, l := range all[1].Lines {
		if strings.Contains(l.Value, "asthma") {
			t.Error("what the form holds back is shown")
		}
	}

	dana := asAdmin("dana")
	text, from, err := draftEnquiry(root, all[1], dana)
	if err != nil || !strings.HasPrefix(text, "Hello Ann,\n") || !strings.Contains(text, "10:00") || !strings.HasSuffix(text, "Hart's\n") || len(from) == 0 {
		t.Errorf("the draft: %q %q %v", text, from, err)
	}
	// Where no page answers, nothing is made up, and a name that is no name
	// is not said back.
	text, from, err = draftEnquiry(root, all[0], dana)
	if err != nil || !strings.HasPrefix(text, "Hello,\n") || strings.Contains(text, "evil") || len(from) != 0 || strings.Contains(text, "York") {
		t.Errorf("the draft of what no page answers: %q %q %v", text, from, err)
	}

	if err := replyEnquiry(root, all[1], "From ten.", dana); !errors.Is(err, errNoMail) {
		t.Errorf("without mail: %v", err)
	}
	if err := setMail(root, goodMail, mailOwner); err != nil {
		t.Fatal(err)
	}
	var got []mail.Message
	down := false
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error {
		if down {
			return errors.New("away")
		}
		got = append(got, m)
		return nil
	}
	defer func() { deliverMail = old }()
	model, job := asAdmin("dana"), asAdmin("dana")
	model.Kind, job.Actor = audit.KindAI, "agent/helper"
	for _, c := range []*Caller{model, job} {
		if err := replyEnquiry(root, all[1], "From ten.", c); err == nil || len(got) != 0 {
			t.Errorf("answered by no person: %v", err)
		}
	}
	down = true
	if err := replyEnquiry(root, all[1], "From ten.", dana); err == nil {
		t.Error("a mail server that is away is not said")
	}
	if e, _, _ := getEnquiry(root, "contact", id("a")); !e.Waiting() {
		t.Error("one whose answer did not go is off the list")
	}
	down = false
	// Two at once: the second has not seen the first's.
	if err := inboxAnswer(root, "reply", "enquiry/contact/"+id("a"), "From ten.\nBcc: all@example.com", dana); err != nil {
		t.Fatal(err)
	}
	if err := replyEnquiry(root, all[1], "From nine.", dana); !errors.Is(err, form.ErrAnswered) || len(got) != 1 {
		t.Errorf("answered twice over: %v, %d sent", err, len(got))
	}
	if err := inboxAnswer(root, "close", "enquiry/contact/"+id("b"), "", dana); err != nil {
		t.Fatal(err)
	}
	asOnly(t, root, "dana")
	if err := cmdInbox(root, []string{"reply", "enquiry/contact/" + id("a"), "Once more."}); err == nil || !strings.Contains(err.Error(), "--again") || len(got) != 1 {
		t.Errorf("answered already, from the command line: %v", err)
	}
	// Written once more, with the flag where the refusal says to add it, and
	// words that begin with a dash.
	if err := cmdInbox(root, []string{"reply", "enquiry/contact/" + id("a"), "- yes, and on Sunday", "--again"}); err != nil || len(got) != 2 || !strings.HasPrefix(got[1].Body, "- yes, and on Sunday") {
		t.Errorf("once more: %v, %d sent", err, len(got))
	}
	got = got[:1]
	if len(got) != 1 || got[0].To != "ann@example.com" || got[0].ReplyTo != "hello@harts.example" || got[0].Subject != "Re: Contact us" || got[0].FromName != "Hart's" {
		t.Errorf("sent %+v", got)
	}
	all, _ = listEnquiries(root, time.Now())
	if len(all) != 2 || all[0].Waiting() || all[1].Waiting() || !strings.HasPrefix(all[0].Replies[0].Text, "From ten.") || all[1].Replies[0].Text != "" {
		t.Errorf("after: %+v", all)
	}
	raw, _ := os.ReadFile(auditPath(root))
	if log := string(raw); strings.Contains(log, "ann@example.com") || strings.Contains(log, "From ten") || !strings.Contains(log, "enquiry.sent") || !strings.Contains(log, "enquiry.answered") {
		t.Error("the record says who or what, or not that it happened")
	}
}

// A visitor who asks a chatbot when the business is open is told, though the
// page holds only that its details are shown there.
func TestAChatbotKnowsWhenItIsOpen(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	page := func(sec map[string]any) map[string]any {
		return map[string]any{"contact": map[string]any{"title": "Contact", "description": "How to reach us.", "sections": []any{sec}}}
	}
	liveWith(t, root, page(map[string]any{"business": map[string]any{"title": "Find us"}}))
	if err := runBusiness(t, root, "set", "name=Hart's", "reach=online", "hours=Mon-Fri 9:00-17:00; Sat 10:00-14:00"); err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		text, _, _ := answerFrom(root, assistant.Assistant{Name: "help", Title: "Help"}, "Are you open on Saturday?", "dana")
		return text
	}
	if got := ask(); !strings.Contains(got, "10:00") {
		t.Errorf("answered %q", got)
	}
	// Only what a page shows is anybody's to be told.
	liveWith(t, root, page(map[string]any{"text": map[string]any{"title": "Hello", "body": "We mend shoes."}}))
	if got := ask(); strings.Contains(got, "10:00") {
		t.Errorf("told of what no page shows: %q", got)
	}
}
