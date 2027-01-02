// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webpush"
)

// Notifications (app.push): `quilzo app push`, and the Notifications part
// of the Newsletter screen.
//
// The public site takes subscriptions (public.Push) and sends nothing; it
// holds the site's public key and not its private one. Sending is here,
// and only a person sends: an agent may draft a notification, which waits
// for a person, as a proposed newsletter issue does. A notification
// interrupts everybody who asked for them at once and cannot be taken
// back, so at most pushPerDay go in a day unless a person forces one with
// a reason, and every send is in the audit log with how many it went to,
// never where.
//
// Files:
//
//	push.key                the site's VAPID key, a JSON Web Key, 0600
//	members/push/HASH.json  one subscription, beside the members (webpush.Dir)
//	push.json               what was sent, and the drafts

// pushPerDay is how many notifications go in a day without --force.
const pushPerDay = 3

// The longest a notification's title and line are. Platforms cut them
// shorter; past these, what a person wrote is not what anybody reads.
const (
	pushTitleMax = 80
	pushBodyMax  = 240
)

func pushKeyPath(root string) string  { return filepath.Join(root, "push.key") }
func pushBookPath(root string) string { return filepath.Join(root, "push.json") }

// pushSubsDir is where the subscriptions are: beside the members, as
// private as they are, where the confined site may write.
func pushSubsDir(root string) string { return filepath.Join(membersDir(root), "push") }

func pushSubs(root string) webpush.Store { return webpush.Dir{Path: pushSubsDir(root)} }

// makePushKey makes the site's key, never over one that exists: browsers
// subscribed with its public half, and a new key strands every one.
func makePushKey(path string) error {
	k, err := webpush.NewKey()
	if err != nil {
		return err
	}
	b, err := k.Marshal()
	if err != nil {
		return err
	}
	// Linked into place whole: made with an exclusive create and written
	// after, a sender starting at the same moment read it empty.
	if err := atomicfile.CreateOnce(path, append(b, '\n'), 0o600); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// pushKey reads the site's key, making it the first time where the store
// can be written. The confined site cannot make it; it is made before the
// site is confined (prepareSite), as the newsletter's is.
func pushKey(root string) (*webpush.Key, error) {
	raw, err := atomicfile.Read(pushKeyPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		if merr := makePushKey(pushKeyPath(root)); merr != nil {
			return nil, merr
		}
		raw, err = atomicfile.Read(pushKeyPath(root))
	}
	if err != nil {
		return nil, err
	}
	k, err := webpush.ParseKey(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pushKeyPath(root), err)
	}
	return k, nil
}

// pushCheck is the rule for where a notification may go, a seam for the
// tests' push service on this machine.
var pushCheck = func(ctx context.Context, endpoint string, services []string) error {
	return webpush.CheckEndpoint(ctx, endpoint, services, nil, fetch.CheckIP)
}

// pushRule is pushCheck held to the browsers' push services and those
// the site adds (app.push.services).
func pushRule(cfg *config.Config) func(context.Context, string) error {
	services := append(slices.Clone(webpush.KnownServices), cfg.Strings("app.push.services")...)
	return func(ctx context.Context, endpoint string) error { return pushCheck(ctx, endpoint, services) }
}

// pushPost is how a notification is posted: the fetch package's client for
// the web-push purpose, held to its address rules and the network mode.
var pushPost webpush.Post = func(ctx context.Context, url string, body []byte, headers map[string]string) (int, error) {
	res, err := fetch.For("web-push").Do(ctx, http.MethodPost, url, body, headers)
	if err != nil {
		return 0, err
	}
	return res.Status, nil
}

// sitePush is the public site's part, or nil while app.push is off.
func sitePush(root string, cfg *config.Config, note func(string, ...any)) *public.Push {
	if !cfg.Bool("app.push") {
		return nil
	}
	k, err := pushKey(root)
	if err != nil {
		note("  %snotifications are off: the site's key cannot be had (%v); run quilzo site --prepare as "+
			"the store's owner%s\n", yellow, err, reset)
		return nil
	}
	return &public.Push{
		Subs: pushSubs(root), Key: k.Public(), Check: pushRule(cfg),
		Limit: throttle.New(throttlePolicy(cfg)),
		Audit: func(action, source string, ok bool) {
			outcome := audit.Success
			if !ok {
				outcome = audit.Denied
			}
			// That one was added or removed, and from where. Never the
			// address, which reaches one person's browser.
			record(root, audit.Record{Action: action, Resource: public.NotificationsPath,
				Outcome: outcome, Principal: source, Kind: audit.KindUnknown})
		},
	}
}

// pushBook is what was sent, and the drafts waiting.
type pushBook struct {
	Sent   []pushSent  `json:"sent,omitempty"`
	Drafts []pushDraft `json:"drafts,omitempty"`
}

// pushSent is one send, counted.
type pushSent struct {
	ID        string    `json:"id,omitempty"`
	At        time.Time `json:"at"`
	By        string    `json:"by"`
	Title     string    `json:"title"`
	To        int       `json:"to"`
	Delivered int       `json:"delivered"`
	Dropped   int       `json:"dropped"`
	Failed    int       `json:"failed"`
	Forced    string    `json:"forced,omitempty"`
	Draft     string    `json:"draft,omitempty"`
}

// pushDraft is a notification an agent, or anybody who may edit, wrote
// for a person to send.
type pushDraft struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Body  string    `json:"body,omitempty"`
	URL   string    `json:"url,omitempty"`
	Note  string    `json:"note,omitempty"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
	State string    `json:"state"`
}

func readPushBook(root string) (pushBook, error) {
	var b pushBook
	err := loadJSON(pushBookPath(root), &b)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return b, err
}

// sentToday is how many notifications went in the day before now.
func (b pushBook) sentToday(now time.Time) int {
	n := 0
	for _, s := range b.Sent {
		if now.Sub(s.At) < 24*time.Hour {
			n++
		}
	}
	return n
}

// pushMessage checks what a person wrote.
func pushMessage(title, body, page string) (webpush.Message, error) {
	title, body = plaintext.Clean(strings.TrimSpace(title)), plaintext.Clean(strings.TrimSpace(body))
	switch {
	case title == "":
		return webpush.Message{}, errors.New("a notification has a title")
	case utf8.RuneCountInString(title) > pushTitleMax:
		return webpush.Message{}, fmt.Errorf("the title is %d characters; phones show about %d", utf8.RuneCountInString(title), pushTitleMax)
	case utf8.RuneCountInString(body) > pushBodyMax:
		return webpush.Message{}, fmt.Errorf("the line is %d characters; phones show about %d", utf8.RuneCountInString(body), pushBodyMax)
	}
	u, err := webpush.PagePath(page)
	if err != nil {
		return webpush.Message{}, err
	}
	return webpush.Message{Title: title, Body: body, URL: u}, nil
}

// personSends refuses whoever is not a person: a model, or a program's
// token.
func personSends(caller *Caller) error {
	if caller.Kind == audit.KindAI || caller.Kind == audit.KindService {
		return errBlocked{errors.New("a notification is sent by a person: it reaches everybody who asked for them at once " +
			"and cannot be taken back. An agent drafts one (quilzo app push draft, or propose_notification), " +
			"and a person sends it")}
	}
	return nil
}

// pushSendOpts is one send as a person asked for it.
type pushSendOpts struct {
	Title, Body, URL string
	// Draft is the id of a draft to send; what else is given replaces
	// its words.
	Draft string
	// Force sends past the day's limit, for Reason.
	Force  bool
	Reason string
}

// sendPush sends a notification to everybody subscribed, as caller.
func sendPush(ctx context.Context, root string, caller *Caller, o pushSendOpts) (pushSent, error) {
	if err := personSends(caller); err != nil {
		return pushSent{}, err
	}
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return pushSent{}, err
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return pushSent{}, err
	}
	if !cfg.Bool("app.push") {
		return pushSent{}, errors.New("notifications are off: quilzo config set app.push true")
	}
	subject := strings.TrimRight(strings.TrimSpace(cfg.Raw("site.base_url")), "/")
	if !strings.HasPrefix(subject, "https://") {
		return pushSent{}, errors.New("set site.base_url to the site's https address: a push service is told " +
			"who sends, and a browser subscribes only on https")
	}
	book, err := readPushBook(root)
	if err != nil {
		return pushSent{}, err
	}
	if o.Draft != "" {
		var d *pushDraft
		for i := range book.Drafts {
			if book.Drafts[i].ID == o.Draft {
				d = &book.Drafts[i]
			}
		}
		if d == nil || d.State != "proposed" {
			return pushSent{}, errNotFound{fmt.Errorf("there is no draft %s waiting to be sent; quilzo app push lists them", o.Draft)}
		}
		if o.Title == "" {
			o.Title = d.Title
		}
		if o.Body == "" {
			o.Body = d.Body
		}
		if o.URL == "" {
			o.URL = d.URL
		}
	}
	m, err := pushMessage(o.Title, o.Body, o.URL)
	if err != nil {
		return pushSent{}, err
	}
	now := time.Now().UTC()
	o.Reason = strings.TrimSpace(o.Reason)
	if o.Force && o.Reason == "" {
		return pushSent{}, errMisused{errors.New("--force needs --reason: why this cannot wait for tomorrow")}
	}
	key, err := pushKey(root)
	if err != nil {
		return pushSent{}, err
	}
	store := pushSubs(root)
	subs, err := store.All()
	if err != nil {
		return pushSent{}, err
	}
	subs = webpush.ForAll(subs)
	sent := pushSent{ID: randomHex(8), At: now, By: caller.Name, Title: m.Title, To: len(subs), Draft: o.Draft}
	if o.Force {
		sent.Forced = clampString(o.Reason, 300)
	}
	// The day's count, the draft and this send's place among them are taken
	// in one locked step, before anything goes: read apart from the record,
	// two sends at once each counted two and both went, and one draft could
	// be sent twice.
	if err := atomicfile.Update(pushBookPath(root), func(b *pushBook) error {
		if n := b.sentToday(now); n >= pushPerDay && !o.Force {
			return fmt.Errorf("%d notifications went in the last day, and %d is the most: a site that "+
				"interrupts people more is one they turn off. --force --reason \"why\" sends this one anyway", n, pushPerDay)
		}
		if o.Draft != "" {
			claimed := false
			for i := range b.Drafts {
				if b.Drafts[i].ID == o.Draft && b.Drafts[i].State == "proposed" {
					b.Drafts[i].State, claimed = "sent", true
				}
			}
			if !claimed {
				return errNotFound{fmt.Errorf("there is no draft %s waiting to be sent; quilzo app push lists them", o.Draft)}
			}
		}
		b.Sent = append(b.Sent, sent)
		// A year of sends is plenty to count a day's by.
		if len(b.Sent) > 1000 {
			b.Sent = b.Sent[len(b.Sent)-1000:]
		}
		return nil
	}); err != nil {
		return pushSent{}, err
	}
	sender := &webpush.Sender{Key: key, Subject: subject, Post: pushPost, Check: pushRule(cfg)}
	for _, sub := range subs {
		out, _ := sender.Send(ctx, sub, m)
		switch out {
		case webpush.Delivered:
			sent.Delivered++
		case webpush.Gone:
			// The browser unsubscribed, or its push service forgot it:
			// what was kept of it goes.
			if was, rerr := store.Remove(sub.Endpoint); rerr == nil && was {
				sent.Dropped++
			}
		default:
			sent.Failed++
		}
	}
	// What became of it, on the place it took.
	if err := atomicfile.Update(pushBookPath(root), func(b *pushBook) error {
		for i := range b.Sent {
			if b.Sent[i].ID == sent.ID {
				b.Sent[i] = sent
			}
		}
		return nil
	}); err != nil {
		return sent, err
	}
	detail := map[string]string{"title": clampString(m.Title, 120), "subscribers": strconv.Itoa(sent.To),
		"delivered": strconv.Itoa(sent.Delivered), "dropped": strconv.Itoa(sent.Dropped), "failed": strconv.Itoa(sent.Failed)}
	if o.Force {
		detail["forced"] = sent.Forced
	}
	if o.Draft != "" {
		detail["draft"] = o.Draft
	}
	return sent, recordE(root, caller.auditRecord("app.push.send", public.NotificationsPath, audit.Success, detail))
}

// draftPush keeps a notification for a person to send. Anybody who may
// edit the draft may write one, an agent included.
func draftPush(root string, caller *Caller, title, body, page, note string) (pushDraft, error) {
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return pushDraft{}, err
	}
	m, err := pushMessage(title, body, page)
	if err != nil {
		return pushDraft{}, err
	}
	id := make([]byte, 6)
	_, _ = rand.Read(id)
	d := pushDraft{ID: hex.EncodeToString(id), Title: m.Title, Body: m.Body, URL: m.URL,
		Note: clampString(plaintext.Clean(strings.TrimSpace(note)), 300), By: caller.Name, At: time.Now().UTC(), State: "proposed"}
	if err := atomicfile.Update(pushBookPath(root), func(b *pushBook) error {
		b.Drafts = append(b.Drafts, d)
		return nil
	}); err != nil {
		return d, err
	}
	return d, recordE(root, caller.auditRecord("app.push.draft", public.NotificationsPath, audit.Success,
		map[string]string{"draft": d.ID, "title": clampString(d.Title, 120)}))
}

// dismissPush sets a draft aside, for whoever may send one.
func dismissPush(root string, caller *Caller, id string) error {
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return err
	}
	found := false
	if err := atomicfile.Update(pushBookPath(root), func(b *pushBook) error {
		for i := range b.Drafts {
			if b.Drafts[i].ID == id && b.Drafts[i].State == "proposed" {
				b.Drafts[i].State, found = "dismissed", true
			}
		}
		if !found {
			return errNotFound{fmt.Errorf("there is no draft %s waiting to be sent", id)}
		}
		return nil
	}); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("app.push.dismiss", public.NotificationsPath, audit.Success,
		map[string]string{"draft": id}))
}

// pushStatus is what `quilzo app push` and the screen show.
type pushStatus struct {
	On          bool        `json:"on"`
	Subscribers int         `json:"subscribers"`
	SentToday   int         `json:"sent_today"`
	PerDay      int         `json:"per_day"`
	Drafts      []pushDraft `json:"drafts"`
	Sent        []pushSent  `json:"sent"`
	Problem     string      `json:"problem,omitempty"`
}

func readPushStatus(root string) (pushStatus, error) {
	st := pushStatus{PerDay: pushPerDay, Drafts: []pushDraft{}, Sent: []pushSent{}}
	if cfg, err := loadConfig(root); err == nil {
		st.On = cfg.Bool("app.push")
		if st.On && !strings.HasPrefix(strings.TrimSpace(cfg.Raw("site.base_url")), "https://") {
			st.Problem = "site.base_url is not the site's https address, so nothing can be sent"
		}
	}
	subs, err := pushSubs(root).All()
	if err != nil {
		return st, err
	}
	st.Subscribers = len(webpush.ForAll(subs))
	book, err := readPushBook(root)
	if err != nil {
		return st, err
	}
	st.SentToday = book.sentToday(time.Now())
	for _, d := range book.Drafts {
		if d.State == "proposed" {
			st.Drafts = append(st.Drafts, d)
		}
	}
	for i := len(book.Sent) - 1; i >= 0 && len(st.Sent) < 20; i-- {
		st.Sent = append(st.Sent, book.Sent[i])
	}
	return st, nil
}

// cmdApp is `quilzo app`: what the installed app does beyond installing.
func cmdApp(root string, args []string) error {
	if len(args) == 0 {
		return errMisused{errors.New("usage: quilzo app push [send|draft|dismiss]")}
	}
	switch args[0] {
	case "push":
		return cmdAppPush(root, args[1:])
	}
	return errMisused{fmt.Errorf("quilzo app has no %q; it has push", args[0])}
}

// cmdAppPush is quilzo app push: how notifications stand, and sending,
// drafting and dismissing one.
func cmdAppPush(root string, args []string) error {
	caller := resolveCaller(root, flagToken)
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return err
		}
		st, err := readPushStatus(root)
		if err != nil {
			return err
		}
		if w.JSON(st) {
			return nil
		}
		if !st.On {
			w.Human("notifications are off (app.push)\n")
		} else {
			w.Human("notifications are on: %d subscribed, %d of %d sent in the last day\n", st.Subscribers, st.SentToday, st.PerDay)
		}
		if st.Problem != "" {
			w.Human("  %s%s%s\n", yellow, st.Problem, reset)
		}
		for _, d := range st.Drafts {
			w.Human("  %s  %q, drafted by %s; quilzo app push send --draft %s\n", d.ID, d.Title, d.By, d.ID)
		}
		return nil
	case "send":
		fs := flag.NewFlagSet("app push send", flag.ContinueOnError)
		title := fs.String("title", "", "the notification's title")
		body := fs.String("body", "", "its line")
		page := fs.String("url", "", "the page of this site it opens, like /opening-hours")
		draft := fs.String("draft", "", "send a draft, by its id")
		force := fs.Bool("force", false, "send past the day's limit")
		reason := fs.String("reason", "", "why, with --force")
		pos, err := parseAnywhere(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) > 0 || (*title == "" && *draft == "") {
			return errMisused{errors.New("usage: quilzo app push send --title T [--body B] [--url /page] [--draft ID] [--force --reason R]")}
		}
		sent, err := sendPush(context.Background(), root, caller, pushSendOpts{Title: *title, Body: *body, URL: *page,
			Draft: *draft, Force: *force, Reason: *reason})
		if err != nil {
			return err
		}
		if w.JSON(sent) {
			return nil
		}
		w.Human("sent %q to %d of %d", sent.Title, sent.Delivered, sent.To)
		if sent.Dropped > 0 {
			w.Human("; %d gone and dropped", sent.Dropped)
		}
		if sent.Failed > 0 {
			w.Human("; %d not taken this time", sent.Failed)
		}
		w.Human("\n")
		return nil
	case "draft":
		fs := flag.NewFlagSet("app push draft", flag.ContinueOnError)
		title := fs.String("title", "", "the notification's title")
		body := fs.String("body", "", "its line")
		page := fs.String("url", "", "the page of this site it opens")
		note := fs.String("note", "", "a line for the person deciding, such as why now")
		pos, err := parseAnywhere(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) > 0 || *title == "" {
			return errMisused{errors.New("usage: quilzo app push draft --title T [--body B] [--url /page] [--note N]")}
		}
		d, err := draftPush(root, caller, *title, *body, *page, *note)
		if err != nil {
			return err
		}
		if w.JSON(d) {
			return nil
		}
		w.Human("drafted %s; a person sends it with quilzo app push send --draft %s\n", d.ID, d.ID)
		return nil
	case "dismiss":
		if len(args) != 2 {
			return errMisused{errors.New("usage: quilzo app push dismiss ID")}
		}
		if err := dismissPush(root, caller, args[1]); err != nil {
			return err
		}
		w.Human("dismissed %s\n", args[1])
		return nil
	}
	return errMisused{fmt.Errorf("quilzo app push has no %q; it has send, draft and dismiss", args[0])}
}

// pushHooks are the admin's way to notifications.
func pushHooks(root string, signedIn func(admin.Actor) *Caller) *admin.PushHooks {
	return &admin.PushHooks{
		Status: func() (admin.PushView, error) {
			st, err := readPushStatus(root)
			v := admin.PushView{On: st.On, Subscribers: st.Subscribers, SentToday: st.SentToday, PerDay: st.PerDay,
				Problem: st.Problem}
			for _, d := range st.Drafts {
				v.Drafts = append(v.Drafts, admin.PushDraft{ID: d.ID, Title: d.Title, Body: d.Body, URL: d.URL,
					Note: d.Note, By: d.By})
			}
			for _, s := range st.Sent {
				v.Sent = append(v.Sent, admin.PushSent{When: s.At.Local().Format("2 January 2006, 15:04"), Title: s.Title,
					By: s.By, To: s.To, Delivered: s.Delivered, Dropped: s.Dropped, Failed: s.Failed, Forced: s.Forced})
			}
			return v, err
		},
		Send: func(title, body, page, draft, reason string, by admin.Actor) (int, int, error) {
			sent, err := sendPush(context.Background(), root, signedIn(by), pushSendOpts{Title: title, Body: body,
				URL: page, Draft: draft, Force: reason != "", Reason: reason})
			return sent.Delivered, sent.To, err
		},
		Dismiss: func(id string, by admin.Actor) error { return dismissPush(root, signedIn(by), id) },
	}
}
