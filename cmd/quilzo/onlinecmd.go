// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/egress"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/untrusted"
	"github.com/quilzo/quilzo/internal/winkeep"
)

// `quilzo online …`: a web app that somebody put online from the Quilzo
// window, for a command and for Claude (mcponline.go).
//
// They see where it is, what would go and how many people wrote. What changes
// what is online is a wish: it is written down, the person reads it in the
// window and presses Yes or No, and it is gone after a day. There is no flag
// that answers for them and no question to answer at a prompt, since whoever
// runs a command may be a program.

// box is what these ask of the letterbox. A variable, so that a test can be
// one.
var box = struct {
	fetch func(ctx context.Context, root string) (admin.Looked, error)
	hooks func(root string, o *pagesOnline) *admin.Answers
	ask   func(root string, a admin.Wish) error
}{lookWhileClosed, letterboxHooks, ask}

// wishLasts is how long a wish waits for its press.
const wishLasts = 24 * time.Hour

// onlineStatus is where a web app is and what came of it there.
type onlineStatus struct {
	Online bool       `json:"online"`
	Site   string     `json:"site,omitempty"`
	Sent   *time.Time `json:"sent,omitempty"`
	Build  string     `json:"build,omitempty"`
	Pages  int        `json:"pages,omitempty"`
	// Auto is that what is published goes by itself.
	Auto bool `json:"auto"`
	// Unsure is that something was begun there and its end is not known.
	Unsure  bool            `json:"unsure"`
	Earlier []onlineEarlier `json:"earlier"`
	Answers *onlineAnswers  `json:"answers,omitempty"`
	Waiting []onlineWish    `json:"waiting"`
}

// onlineEarlier is one that was there before. N is what `online back` calls
// it.
type onlineEarlier struct {
	N     int       `json:"n"`
	Build string    `json:"build"`
	Sent  time.Time `json:"sent"`
	Pages int       `json:"pages"`
}

// onlineAnswers is the letterbox: how many, and never what anybody wrote.
type onlineAnswers struct {
	Ready       bool        `json:"ready"`
	Full        bool        `json:"full"`
	Counting    bool        `json:"counting"`
	Problem     string      `json:"problem,omitempty"`
	WhileClosed bool        `json:"while_closed"`
	Last        onlineCount `json:"last"`
	New         onlineCount `json:"new"`
}

// onlineCount is what a look brought.
type onlineCount struct {
	Messages   int        `json:"messages"`
	Bookings   int        `json:"bookings"`
	Cancelled  int        `json:"cancelled"`
	Unreadable int        `json:"unreadable"`
	Late       int        `json:"late"`
	At         *time.Time `json:"at,omitempty"`
}

func countOf(l admin.Looked) onlineCount {
	return onlineCount{Messages: l.Messages, Bookings: l.Bookings, Cancelled: l.Cancelled,
		Unreadable: l.Unreadable, Late: l.Late, At: when(l.At)}
}

// when is a time for a machine, or nothing where there was none.
func when(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC().Truncate(time.Second)
	return &t
}

// onlineWish is one that waits for its press.
type onlineWish struct {
	Do    string    `json:"do"`
	Build string    `json:"build,omitempty"`
	Why   string    `json:"why,omitempty"`
	By    string    `json:"by"`
	Until time.Time `json:"until"`
}

// errNotOnline is asked about a web app that is on this computer only.
var errNotOnline = errors.New("this web app is not online. It is on this computer only")

// statusOnline is how it stands, read from what is kept here: it asks nothing
// of the internet.
func statusOnline(root, templates string) (*onlineStatus, error) {
	k, err := loadPages(root)
	if err != nil {
		return nil, err
	}
	st := &onlineStatus{Online: k.Site != "", Site: k.Site, Auto: k.Auto, Unsure: k.Unsure,
		Earlier: earlierOnline(k), Waiting: []onlineWish{}}
	if live := k.live(); live != nil {
		st.Sent, st.Build, st.Pages = when(live.When), live.Build, live.Pages
	}
	o, err := newPagesOnline(root, templates)
	if err != nil {
		return nil, err
	}
	hooks := box.hooks(root, o)
	if hooks == nil {
		return st, nil
	}
	now, err := hooks.Now()
	if err != nil {
		return nil, err
	}
	if now.On {
		st.Answers = &onlineAnswers{Ready: now.Ready, Full: now.Full, Counting: now.Counting, WhileClosed: now.WhileClosed,
			Problem: now.Problem, Last: countOf(now.Last), New: countOf(now.New)}
		if now.Other != "" {
			st.Answers.Problem = now.Other
		}
	}
	wishes, err := hooks.Asks()
	if err != nil {
		return nil, err
	}
	for _, a := range wishes {
		st.Waiting = append(st.Waiting, onlineWish{Do: a.Do, Build: a.Build, Why: a.Why, By: a.By, Until: a.At.Add(wishLasts).UTC()})
	}
	return st, nil
}

// earlierOnline is what was there before, the newest first and numbered from
// the one that answered last.
func earlierOnline(k *pagesKept) []onlineEarlier {
	out := []onlineEarlier{}
	if k.Site == "" {
		return out
	}
	for _, s := range slices.Backward(k.Sets) {
		if s.Build != k.Live {
			out = append(out, onlineEarlier{N: len(out) + 1, Build: s.Build, Sent: s.When.UTC(), Pages: s.Pages})
		}
	}
	return out
}

func cmdOnline(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["online"]}
	}
	switch do := args[0]; do {
	case "status":
		return onlineStatusCmd(root, args[1:])
	case "look":
		return onlineLookCmd(root, args[1:])
	case "fetch":
		return onlineFetchCmd(root, args[1:])
	case "test":
		return onlineTestCmd(root, args[1:])
	case "put", "back", "down", "auto", "pause", "resume", "backup":
		return onlineWishCmd(root, do, args[1:])
	}
	return errMisused{fmt.Errorf("unknown online command %q; try status, look, fetch, test, put, back, down, auto, pause, resume or backup", args[0])}
}

func onlineStatusCmd(root string, args []string) error {
	fs := flag.NewFlagSet("online status", flag.ContinueOnError)
	templates := fs.String("templates", "templates", "where the site's design is kept")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	st, err := statusOnline(root, *templates)
	if err != nil {
		return err
	}
	if w.JSON(st) {
		return nil
	}
	switch {
	case st.Online:
		w.Human("online at %s%s%s\n", bold, st.Site, reset)
	case st.Unsure:
		w.Human("Something was begun online and its end is not known. Open Quilzo to see.\n")
	default:
		w.Human("This web app is not online. It is on this computer only.\n")
	}
	if st.Sent != nil {
		w.Human("  sent        %s, %d page(s)\n", sayTime(*st.Sent), st.Pages)
	}
	if st.Online {
		how := "shows you the change first"
		if st.Auto {
			how = "sends the change at once"
		}
		w.Human("  the button  %s\n", how)
	}
	if a := st.Answers; a != nil {
		switch {
		case a.Problem != "":
			w.Human("  letterbox   %s%s%s\n", yellow, a.Problem, reset)
		case a.Full:
			w.Human("  letterbox   takes nothing more today\n")
		case !a.Ready:
			w.Human("  letterbox   getting ready\n")
		default:
			w.Human("  letterbox   answers\n")
		}
		if a.Last.At != nil {
			w.Human("  last looked %s\n", sayTime(*a.Last.At))
		}
		w.Human("  new         %s\n", sayLooked(a.New))
	}
	for _, e := range st.Earlier {
		w.Human("  earlier %-3d %s, %d page(s)  %s%s%s\n", e.N, sayTime(e.Sent), e.Pages, dim, e.Build, reset)
	}
	for _, a := range st.Waiting {
		w.Human("  waits       %s, asked by %s, until %s\n", sayWish(a.Do), a.By, sayTime(a.Until))
	}
	return nil
}

// sayTime is a time as the person's own clock has it.
func sayTime(t time.Time) string { return t.Local().Format("2 January 2006, 15:04") }

// sayLooked is what came, in words, as the notice says it too.
func sayLooked(c onlineCount) string {
	var out []string
	for _, n := range []struct {
		n         int
		one, many string
	}{{c.Messages, "message", "messages"}, {c.Bookings, "booking", "bookings"}, {c.Cancelled, "booking cancelled", "bookings cancelled"},
		{c.Unreadable, "that could not be read", "that could not be read"}} {
		if n.n == 1 {
			out = append(out, "1 "+n.one)
		} else if n.n > 1 {
			out = append(out, strconv.Itoa(n.n)+" "+n.many)
		}
	}
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, ", ")
}

// onlineLook is what would go now.
type onlineLook struct {
	// Ready is that nothing stops it.
	Ready bool       `json:"ready"`
	Pages []lookPage `json:"pages"`
	Files int        `json:"files"`
	Bytes int64      `json:"bytes"`
	// Stops has to be mended first, Look is worth a look, and Stays is what
	// does not come along.
	Stops []lookSays `json:"stops"`
	Look  []lookSays `json:"look"`
	Stays []lookSays `json:"stays"`
}

type lookPage struct {
	At    string `json:"at"`
	Title string `json:"title"`
}

type lookSays struct {
	At   string `json:"at"`
	What string `json:"what"`
}

func lookOnline(root, templates string) (*onlineLook, error) {
	o, err := newPagesOnline(root, templates)
	if err != nil {
		return nil, err
	}
	l, err := o.look()
	if err != nil {
		return nil, err
	}
	say := func(in []admin.PagesSay) []lookSays {
		out := []lookSays{}
		for _, s := range in {
			out = append(out, lookSays(s))
		}
		return out
	}
	out := &onlineLook{Ready: len(l.Stops) == 0, Pages: []lookPage{}, Files: l.Files, Bytes: l.Bytes,
		Stops: say(l.Stops), Look: say(l.Looks), Stays: say(l.Left)}
	for _, p := range l.Pages {
		out.Pages = append(out.Pages, lookPage(p))
	}
	return out, nil
}

func onlineLookCmd(root string, args []string) error {
	fs := flag.NewFlagSet("online look", flag.ContinueOnError)
	templates := fs.String("templates", "templates", "where the site's design is kept")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	l, err := lookOnline(root, *templates)
	if errors.Is(err, errNothingPublished) {
		return errNotFound{errNothingPublished}
	}
	if err != nil {
		return err
	}
	if !w.JSON(l) {
		w.Human("%d page(s) would go, in %d file(s), %s\n", len(l.Pages), l.Files, admin.PagesLook{Bytes: l.Bytes}.Size())
		for _, p := range l.Pages {
			w.Human("  %-20s %s\n", p.At, p.Title)
		}
		for _, part := range []struct {
			head string
			says []lookSays
		}{{"this stops it", l.Stops}, {"look at this first", l.Look}, {"this stays on your computer", l.Stays}} {
			if len(part.says) == 0 {
				continue
			}
			w.Human("\n%s\n", part.head)
			for _, s := range part.says {
				w.Human("  %-20s %s\n", s.At, s.What)
			}
		}
	}
	if !l.Ready {
		return errBlocked{errors.New("it cannot go online until what stops it is mended")}
	}
	return nil
}

// onlineFetchCmd brings what waits. The window's program starts it while the
// window is closed, and reads the numbers.
func onlineFetchCmd(root string, args []string) error {
	if err := noArguments(args); err != nil {
		return err
	}
	l, err := box.fetch(context.Background(), root)
	if errors.Is(err, letterbox.ErrOther) {
		// What this computer asks is not answered any more, so Windows need
		// not start it for that again.
		_ = letterboxGone(root)
	}
	if errors.Is(err, errNoLetterbox) {
		err = errNotFound{err}
	}
	// What came before the line was cut is here, and the next look does not
	// bring it again: it is told now or never.
	if c := countOf(l); (err == nil || c.Messages+c.Bookings+c.Cancelled > 0) && !w.JSON(c) {
		w.Human("%s\n", sayLooked(c))
	}
	return err
}

// boxClient asks the letterbox as anybody's browser does.
var boxClient = func() *http.Client { return egress.Client("cloud", 30*time.Second) }

// boxAddress is where the letterbox of a web app answers, by where its pages
// do: https://NAME.ACCOUNT.workers.dev.
func boxAddress(k *pagesKept) (string, error) {
	u, err := url.Parse(k.Site)
	if err != nil || u.Host == "" {
		return "", errNotFound{errNotOnline}
	}
	name, rest, ok := strings.Cut(u.Host, ".")
	if !ok || name != k.Name {
		return "", errNotFound{letterbox.ErrNotThere}
	}
	return "https://" + cloudput.BoxName(name) + "." + rest, nil
}

func onlineTestCmd(root string, args []string) error {
	if err := noArguments(args); err != nil {
		return err
	}
	k, err := loadPages(root)
	if err != nil {
		return err
	}
	at, err := boxAddress(k)
	if err != nil {
		return err
	}
	file, err := cloudKeyFile()
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	keys, err := letterbox.LoadKeys(filepath.Join(dir, "letterbox-"+k.App+".keys"), winkeep.New(dir))
	if errors.Is(err, os.ErrNotExist) {
		return errNotFound{errors.New("there is no letterbox online for this web app")}
	}
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
	defer stop()
	began := time.Now()
	if err := (&letterbox.Client{At: at, Keys: keys, HTTP: boxClient(), Now: time.Now}).Test(ctx, k.Site); err != nil {
		return fmt.Errorf("the test message did not come back: %w", err)
	}
	took := time.Since(began).Round(time.Millisecond)
	if !w.JSON(map[string]any{"arrived": true, "milliseconds": took.Milliseconds()}) {
		w.Human("A test message went the way a visitor's does and was fetched here, in %s. It is deleted again.\n", took)
	}
	return nil
}

// wishes are what can be asked for, and what the person is asked.
var wishes = map[string]string{
	"put": "put this online", "back": "show people an earlier one", "down": "take it down",
	"auto-on": "send your changes at once when you press", "auto-off": "show you each change before it is sent",
	"pause": "take no bookings for now", "resume": "take bookings again", "backup": "make a copy of everything",
}

func sayWish(do string) string {
	if say, ok := wishes[do]; ok {
		return say
	}
	return do
}

func onlineWishCmd(root, do string, args []string) error {
	fs := flag.NewFlagSet("online "+do, flag.ContinueOnError)
	why := fs.String("why", "", "one sentence for whoever presses Yes")
	var pos []string
	names := 0
	if do == "back" || do == "auto" {
		names = 1
	}
	if err := parseFlags(fs, args, &pos, names); err != nil {
		return err
	}
	build := ""
	switch {
	case do == "auto" && len(pos) == 1 && (pos[0] == "on" || pos[0] == "off"):
		do += "-" + pos[0]
	case do == "auto":
		return errMisused{errors.New("usage: quilzo online auto on|off")}
	case len(pos) == 1:
		build = pos[0]
	}
	until, err := wishFor(root, do, build, *why, "a command")
	if err != nil {
		return err
	}
	if !w.JSON(map[string]any{"waiting": true, "do": do, "until": until}) {
		w.Human("Nothing was changed yet. Open Quilzo and press Yes. It waits until %s.\n", sayTime(until))
	}
	return nil
}

// wishFor writes down one wish for the person to press, and says until when
// it waits. It refuses what cannot be had, so that nobody is asked for it.
func wishFor(root, do, build, why, by string) (until time.Time, err error) {
	if !openedInWindow(root) {
		return until, errBlocked{errors.New("a wish waits for a press in the Quilzo window, and this is not a web app of that window")}
	}
	if _, ok := wishes[do]; !ok {
		return until, errMisused{fmt.Errorf("%q cannot be asked for. It is one of put, back, down, pause and resume", clip(do, 40))}
	}
	k, err := loadPages(root)
	if err != nil {
		return until, err
	}
	switch do {
	case "put":
		s, err := open(root)
		if err != nil {
			return until, err
		}
		if s.GetRef(site.RefLive) == "" {
			return until, errNotFound{errNothingPublished}
		}
	case "down":
		if k.Site == "" && !k.Unsure {
			return until, errNotFound{errNotOnline}
		}
	case "back":
		if k.Site == "" {
			return until, errNotFound{errNotOnline}
		}
		if build, err = earlierCalled(k, build); err != nil {
			return until, err
		}
	case "pause", "resume":
		set, err := loadBookingSetup(root)
		if err != nil {
			return until, err
		}
		if set == nil {
			return until, errNotFound{errors.New("this web app takes no bookings")}
		}
	}
	if do != "back" {
		build = ""
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := box.ask(root, admin.Wish{Do: do, Build: build, Why: untrusted.Tame(why, 300), By: by, At: at}); err != nil {
		return until, err
	}
	return at.Add(wishLasts), nil
}

// earlierCalled is the one that was online before that somebody names by its
// number in the list or by its own name; the one before this one where they
// name none.
func earlierCalled(k *pagesKept, name string) (string, error) {
	list := earlierOnline(k)
	if name == "" {
		name = "1"
	}
	for _, e := range list {
		if name == strconv.Itoa(e.N) || name == e.Build {
			return e.Build, nil
		}
	}
	return "", errNotFound{errors.New("there is no such earlier one. quilzo online status lists them")}
}

// closedLook is whether Windows starts a look while Quilzo is closed. The
// window's program reads it and keeps the entry of Windows' planner as it
// says (cmd/quilzo-pc), so the file's name and its words are the same there.
type closedLook struct {
	// Online is that a letterbox of this web app is online and this computer
	// looks after it, and Quiet that the person does not want it.
	Online bool `json:"online"`
	Quiet  bool `json:"quiet"`
}

// closedLookFile is where that is kept, in the store.
const closedLookFile = "look-closed.json"

func closedLookNow(root string) closedLook {
	var c closedLook
	_ = loadJSON(filepath.Join(root, closedLookFile), &c)
	return c
}

func changeClosedLook(root string, change func(c *closedLook)) error {
	c := closedLookNow(root)
	was := c
	change(&c)
	if c == was {
		return nil
	}
	return saveJSON(filepath.Join(root, closedLookFile), c)
}

// letterboxUp is called when a letterbox of this web app went online, and
// each time it is there still: from the first on, Quilzo looks while it is
// closed, unless the person said not to.
func letterboxUp(root string) error {
	return changeClosedLook(root, func(c *closedLook) { c.Online = true })
}

// letterboxGone is called when it was taken down, or when another computer
// looks after it.
func letterboxGone(root string) error {
	return changeClosedLook(root, func(c *closedLook) { c.Online = false })
}

// quietWhileClosed is admin.Answers.Quiet: not to look while Quilzo is closed.
func quietWhileClosed(root string, off bool, by admin.Actor) error {
	if err := changeClosedLook(root, func(c *closedLook) { c.Quiet = off }); err != nil {
		return err
	}
	record(root, sessionCaller(by).auditRecord("online.look_closed", "/", "success", map[string]string{"on": strconv.FormatBool(!off)}))
	return nil
}

// looksWhileClosed is admin.AnswersNow.WhileClosed.
func looksWhileClosed(root string) bool {
	c := closedLookNow(root)
	return c.Online && !c.Quiet
}
