// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/mailaddr"
)

// Telling staff what visitors are waiting on.
//
// A visitor who asked a chatbot for a person and was never answered is the
// commonest way a chatbot fails, and nothing told anybody: the Inbox
// waited to be opened, and a form sat under Forms. The dispatcher that
// starts agents (agenttriggers.go) reads the same events, and for the ones
// in notify.events it tells notify.staff: by mail, or through an incoming
// webhook into Slack, Teams or Discord, whose address is kept sealed.
//
// A notice says which chatbot, form or service and how many, and when a
// booking is, never who or what they wrote: it goes to a mailbox or a channel, which keeps it longer and
// shows it to more people than the admin would. Notices are gathered a pass
// at a time and at most noticesPerHour go in an hour; the rest are counted
// and said in the next one.

// noticesPerHour bounds how many notices go in an hour.
const noticesPerHour = 30

// noticeState is this hour's notices: how many went and how many were held.
type noticeState struct {
	Hour string `json:"hour"`
	Sent int    `json:"sent"`
	Held int    `json:"held"`
}

// tellOf is what each screen with the box "Tell me by mail" is about.
var tellOf = map[string][]event.Type{
	"bookings": {event.BookingMade, event.BookingCancelled},
	"inbox":    {event.FormSubmitted, event.HandoffRequested},
	"reviews":  {event.ReviewLeft},
}

// toldNow is who is told by mail of what a screen is about.
func toldNow(root, about string) admin.TellNow {
	mail := mailNow(root)
	out := admin.TellNow{Mail: mail.On && mail.Problem == ""}
	types := noticeTypes(root)
	if !slices.ContainsFunc(tellOf[about], func(t event.Type) bool { return !types[t] }) {
		for _, t := range staffTargets(root) {
			if scheme, to, _ := strings.Cut(t, ":"); strings.EqualFold(scheme, "mailto") {
				out.To = append(out.To, to)
			}
		}
	}
	if d, _ := loadBusiness(root); d != nil && len(out.To) == 0 {
		out.Suggest = d.Email
	}
	return out
}

// tellByMail adds an address to notify.staff, and what the screen is about to
// notify.events where somebody took it out. With stop the address is told of
// nothing more.
func tellByMail(root, about, address string, stop bool, c *Caller) error {
	if err := authorise(root, c, auth.ActGrant, "/"); err != nil {
		return err
	}
	address = strings.TrimSpace(address)
	if !stop && (!mailaddr.Valid(address) || strings.ContainsAny(address, ",;'")) {
		return errors.New("that is not an address mail can go to; write one such as you@example.com")
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	staff, ours := splitList(cfg.Raw("notify.staff")), ourMail(root)
	kept := slices.DeleteFunc(slices.Clone(staff), func(t string) bool {
		return strings.EqualFold(t, "mailto:"+address) || t == config.StaffBusiness && ours != "" && strings.EqualFold(ours, address)
	})
	if !stop {
		kept = append(kept, "mailto:"+address)
	}
	events, told := cfg.Strings("notify.events"), map[event.Type]bool{}
	for _, e := range events {
		t, _ := event.Parse(strings.TrimSpace(e))
		told[t] = true
	}
	added := 0
	for _, t := range tellOf[about] {
		if !stop && !told[t] {
			events, added = append(events, string(t)), added+1
		}
	}
	if err := cfg.Set("notify.staff", strings.Join(kept, ","), "", c.accepter()); err != nil {
		return err
	}
	if added > 0 {
		if err := cfg.Set("notify.events", strings.Join(events, ","), "", c.accepter()); err != nil {
			return err
		}
	}
	if err := saveConfig(root, cfg); err != nil {
		return err
	}
	// How many are told, and never which address.
	return recordE(root, c.auditRecord("config.set", "/", audit.Success, map[string]string{"setting": "notify.staff",
		"from": fmt.Sprintf("%d told", len(staff)), "to": fmt.Sprintf("%d told", len(kept)), "about": about}))
}

func tellHooks(root string, signedIn func(admin.Actor) *Caller) *admin.TellHooks {
	return &admin.TellHooks{
		Now: func(about string) admin.TellNow { return toldNow(root, about) },
		Set: func(about, address string, by admin.Actor) error {
			return tellByMail(root, about, address, false, signedIn(by))
		},
		Stop: func(about, address string, by admin.Actor) error {
			return tellByMail(root, about, address, true, signedIn(by))
		},
	}
}

// ourMail is the address the business gives as its own, "" while it has
// given none or no mail can go from here.
func ourMail(root string) string {
	d, _ := loadBusiness(root)
	if d == nil || d.Email == "" {
		return ""
	}
	if m, err := loadMailer(root); m == nil && err == nil {
		return ""
	}
	return d.Email
}

// staffTargets is who notify.staff says is told, each once.
func staffTargets(root string) []string {
	cfg, err := loadConfig(root)
	if err != nil || cfg == nil {
		return nil
	}
	var out []string
	for _, t := range splitList(cfg.Raw("notify.staff")) {
		if t == config.StaffBusiness {
			if t = ourMail(root); t == "" {
				continue
			}
			t = "mailto:" + t
		}
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, t) }) {
			out = append(out, t)
		}
	}
	return out
}

// noticeTypes is notify.events, unless nobody is to be told. It is asked every
// second, so whose address "business" is waits until there is something to say.
func noticeTypes(root string) map[event.Type]bool {
	if len(mustConfig(root).Strings("notify.staff")) == 0 {
		return nil
	}
	out := map[event.Type]bool{}
	for _, t := range mustConfig(root).Strings("notify.events") {
		// Read by either spelling, as the setting takes it: "published"
		// and page.published are one event.
		if e, ok := event.Parse(strings.TrimSpace(t)); ok {
			out[e] = true
		}
	}
	return out
}

// doneHere is a booking made or cancelled by somebody at the business.
func doneHere(e event.Event) bool {
	return (e.Type == event.BookingMade || e.Type == event.BookingCancelled) && e.Kind == string(audit.KindHuman)
}

// inWords is the events with what each is about by the name people know it by,
// and when each booking is, by its id.
func inWords(root string, events []event.Event) ([]event.Event, map[string]string) {
	out, when := slices.Clone(events), map[string]string{}
	setup, _ := loadBookingSetup(root)
	forms, _ := loadForms(root)
	for i, e := range out {
		switch e.Type {
		case event.FormSubmitted:
			if forms != nil {
				if f, ok := forms.Get(e.Subject); ok && f.Label != "" {
					out[i].Subject = f.Label
				}
			}
		case event.BookingMade, event.BookingCancelled, event.ReviewLeft:
			if setup == nil {
				continue
			}
			if svc, ok := setup.Service(e.Subject); ok && svc.Title != "" {
				out[i].Subject = svc.Title
			}
			loc, err := setup.Location()
			if e.Type == event.ReviewLeft || err != nil {
				continue
			}
			if book, err := openBookings(root); err == nil {
				if x, err := book.Find(e.Ref); err == nil {
					when[e.Ref] = x.Start.In(loc).Format("Monday 2 January at 15:04")
				}
			}
		}
	}
	return out, when
}

// noticeSubject is one kind of thing in few enough words for the list of a
// mail program. The first line of the letter stood there, cut off in the
// middle.
func noticeSubject(t event.Type, about string, n int) string {
	one, many := strings.ToUpper(event.Describe(t)[:1])+event.Describe(t)[1:], ""
	switch t {
	case event.HandoffRequested:
		one, many, about = "A visitor is waiting for you", "visitors are waiting for you", ""
	case event.FormSubmitted:
		one, many = "New message", "new messages"
	case event.BookingMade:
		one, many = "New booking", "new bookings"
	case event.BookingCancelled:
		one, many = "Booking cancelled", "bookings cancelled"
	case event.ReviewLeft:
		one, many = "New review", "new reviews"
	case event.ApprovalWaiting:
		one, about = "An agent is waiting for your answer", ""
	}
	s := one
	if n > 1 && many != "" {
		s = fmt.Sprintf("%d %s", n, many)
	}
	if about != "" {
		s += ": " + onOneLine(about)
	}
	return s
}

// timesOf is when some bookings are, after what is said of them.
func timesOf(at []string) string {
	const most = 5
	if len(at) == 0 {
		return ""
	}
	said := strings.Join(at[:min(len(at), most)], "; ")
	if len(at) > most {
		said += fmt.Sprintf("; and %d more", len(at)-most)
	}
	return ": " + said
}

// staffNotice is what a batch of events says, in a person's words; when is the
// time of each booking, by its id.
func staffNotice(events []event.Event, when map[string]string, held int, admin string) (subject, body string) {
	type key struct {
		t       event.Type
		subject string
	}
	count, times := map[key]int{}, map[key][]string{}
	var order []key
	for _, e := range events {
		k := key{e.Type, e.Subject}
		if count[k] == 0 {
			order = append(order, k)
		}
		count[k]++
		if at := when[e.Ref]; at != "" {
			times[k] = append(times[k], at)
		}
	}
	// Visitors waiting first: they are why this is sent.
	rank := func(t event.Type) int {
		switch t {
		case event.HandoffRequested:
			return 0
		case event.FormSubmitted:
			return 1
		}
		return 2
	}
	sort.SliceStable(order, func(i, j int) bool { return rank(order[i].t) < rank(order[j].t) })

	var lines []string
	for _, k := range order {
		n, about := count[k], strconvQuote(k.subject)
		switch k.t {
		case event.HandoffRequested:
			lines = append(lines, fmt.Sprintf("%s asked the chatbot %s for a person. They are waiting in the Inbox.",
				plural2(n, "A visitor", "visitors"), about))
		case event.FormSubmitted:
			lines = append(lines, fmt.Sprintf("%s sent through the form %s. They are in the Inbox when there is an address to answer, and under Forms.",
				plural2(n, "A form was", "forms were"), about))
		case event.MemberRecordAdded:
			lines = append(lines, fmt.Sprintf("%s to %s. They are under App data.",
				plural2(n, "A record was added", "records were added"), about))
		case event.MemberRecordChanged:
			lines = append(lines, fmt.Sprintf("%s in %s.", plural2(n, "A record was changed", "records were changed"), about))
		case event.ChatbotUnanswered:
			lines = append(lines, fmt.Sprintf("The chatbot %s could not answer %s.", about,
				plural2(n, "a question", "questions")))
		case event.BookingMade:
			lines = append(lines, fmt.Sprintf("%s for %s%s. Who it is for is under Bookings.", plural2(n, "A booking was made", "bookings were made"), about, timesOf(times[k])))
		case event.BookingCancelled:
			lines = append(lines, fmt.Sprintf("%s for %s%s. The time can be booked again.", plural2(n, "A booking was cancelled", "bookings were cancelled"), about, timesOf(times[k])))
		case event.ReviewLeft:
			lines = append(lines, fmt.Sprintf("%s about %s. Read and answer it under Reviews.",
				plural2(n, "A customer said how it was", "customers said how it was"), about))
		case event.ApprovalWaiting:
			// Which agent, never what it would do: a notice goes to a
			// channel, and deciding is done signed in, under Approvals.
			lines = append(lines, fmt.Sprintf("The agent %s is waiting for a person (%s). Decide under Approvals.",
				about, plural2(n, "once", "times")))
		default:
			line := fmt.Sprintf("%s: %s", strings.ToUpper(event.Describe(k.t)[:1])+event.Describe(k.t)[1:],
				plural2(n, "once", "times"))
			if k.subject != "" {
				line += " (" + about + ")"
			}
			lines = append(lines, line)
		}
	}
	if held > 0 {
		lines = append(lines, fmt.Sprintf("And %s earlier this hour, not sent one by one so as not to flood "+
			"you; they are in the admin.", plural2(held, "one more", "more")))
	}
	if admin != "" {
		lines = append(lines, "", "Open the admin: "+admin)
	}
	lines = append(lines, "", "Sent by Quilzo. It says what for, never who or what they wrote.")
	subject = "More happened on your site"
	if len(order) > 0 {
		subject = noticeSubject(order[0].t, order[0].subject, count[order[0]])
	}
	if letters := []rune(subject); len(letters) > 60 {
		subject = strings.TrimSpace(string(letters[:57])) + "..."
	}
	if len(order) > 1 {
		subject += ", and more"
	}
	return subject, strings.Join(lines, "\n")
}

// plural2 is "a visitor" for one and "3 visitors" for more.
func plural2(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// strconvQuote is a name in quotation marks, or "a chatbot" for none.
func strconvQuote(s string) string {
	if s == "" {
		return "(unnamed)"
	}
	return "“" + s + "”"
}

// sendStaffNotice tells everybody in notify.staff, and records that it did
// and how, never to which address.
func sendStaffNotice(root string, events []event.Event, held int) error {
	targets := staffTargets(root)
	if len(targets) == 0 || (len(events) == 0 && held == 0) {
		return nil
	}
	named, when := inWords(root, events)
	subject, body := staffNotice(named, when, held, strings.TrimRight(mustConfig(root).Raw("admin.base_url"), "/"))
	var sent, failed []string
	for _, t := range targets {
		scheme, rest, _ := strings.Cut(strings.TrimSpace(t), ":")
		switch strings.ToLower(scheme) {
		case "mailto":
			if err := mailNotice(root, rest, subject, body); err != nil {
				failed = append(failed, "mail: "+redact(err.Error(), rest))
				continue
			}
			sent = append(sent, "mail")
		case "secret":
			if err := hookNotice(root, rest, body); err != nil {
				failed = append(failed, "secret:"+rest+": "+err.Error())
				continue
			}
			sent = append(sent, "secret:"+rest)
		default:
			failed = append(failed, "an entry that is neither mailto: nor secret:")
		}
	}
	counts := map[string]int{}
	for _, e := range events {
		counts[string(e.Type)]++
	}
	var said []string
	for t, n := range counts {
		said = append(said, fmt.Sprintf("%s %d", t, n))
	}
	sort.Strings(said)
	detail := map[string]string{"events": strings.Join(said, ", "), "sent": strings.Join(sent, ", ")}
	if held > 0 {
		detail["held"] = fmt.Sprint(held)
	}
	outcome := audit.Success
	if len(failed) > 0 {
		outcome, detail["failed"] = audit.Failure, clip(strings.Join(failed, "; "), 500)
	}
	recordE(root, audit.Record{Action: "notify.staff", Resource: "/", Outcome: outcome,
		Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}
	return nil
}

func mailNotice(root, to, subject, body string) error {
	m, err := loadMailer(root)
	if err != nil {
		return err
	}
	if m == nil {
		return errNoMail
	}
	return deliverMail(m, mail.Message{To: to, Subject: subject, Body: body})
}

// hookNotice posts a notice to the incoming webhook a sealed credential
// holds: https only, through the same client and address rules as the
// site's webhooks, so it cannot be pointed at this machine or its network.
// Errors never carry the address: it is the credential.
func hookNotice(root, name, body string) error {
	addr, err := readSecret(root, name)
	if err != nil {
		return errors.New("the credential is not kept here (quilzo secret set " + name + ")")
	}
	addr = strings.TrimSpace(addr)
	if !strings.HasPrefix(addr, "https://") {
		return errors.New("the credential is not an https address")
	}
	// "text" is Slack's and Teams' field, "content" Discord's; each ignores
	// the other's.
	payload, _ := json.Marshal(map[string]string{"text": body, "content": body})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, err := postNotice(ctx, addr, payload)
	if err != nil {
		return errors.New(redact(err.Error(), addr))
	}
	if status < 200 || status > 299 {
		return fmt.Errorf("the webhook answered %d", status)
	}
	return nil
}

// postNotice sends a notice's JSON: through the site's webhook client,
// which refuses this machine and its network and does not follow
// redirects. A variable so a test can stand in for a channel.
var postNotice = func(ctx context.Context, addr string, payload []byte) (int, error) {
	res, err := fetch.For("webhook").Post(ctx, addr, payload, "application/json")
	if err != nil {
		return 0, err
	}
	return res.Status, nil
}

// redact takes a secret out of a message that might repeat it.
func redact(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[the address]")
}

// sayNoticeError is how the server's log hears a notice failed.
func sayNoticeError(err error) {
	fmt.Fprintf(os.Stderr, "  %snotifying staff: %v%s\n", noteDim, err, noteReset)
}
