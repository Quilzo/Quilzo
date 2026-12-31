// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/winkeep"
)

// The finished pages of one person's web app, on their own Cloudflare
// account (internal/admin/pagesonline.go is the screen, finishedsite.go what
// goes). The program, the store and the key to the account stay here.

// pagesFile is where this web app is online, kept with it, so that a copy of
// it on a new computer still knows.
const pagesFile = "pages-online.json"

type pagesKept struct {
	// App marks what is there as this web app's. It is made before anything
	// is sent, so a try that was cut off is known again.
	App     string `json:"app"`
	Account string `json:"account,omitempty"`
	Name    string `json:"name,omitempty"`
	Site    string `json:"site,omitempty"`
	// Auto has each publishing go by itself.
	Auto bool `json:"auto"`
	// Sets are the ones put there, newest last, and Live the one that answers.
	Sets []pagesSet `json:"sets,omitempty"`
	Live string     `json:"live,omitempty"`
}

type pagesSet struct {
	cloudput.Online
	When  time.Time `json:"when"`
	Pages int       `json:"pages"`
	// Seen names what was looked at when it went, and Agreed what was said
	// about it then.
	Seen   string `json:"seen"`
	Agreed string `json:"agreed"`
}

// setsKept is how many earlier ones are offered. Cloudflare keeps a hundred.
const setsKept = 20

func (k *pagesKept) live() *pagesSet {
	if k.Site == "" {
		return nil
	}
	for i := range slices.Backward(k.Sets) {
		if k.Sets[i].Build == k.Live {
			return &k.Sets[i]
		}
	}
	return nil
}

func pagesPath(root string) string { return filepath.Join(root, pagesFile) }

func loadPages(root string) (*pagesKept, error) {
	k := &pagesKept{Auto: true}
	err := loadJSON(pagesPath(root), k)
	return k, err
}

// cloudKeyFile is where the key to the account is: one for all of this
// person's web apps, outside of them, so that no copy of one takes it along.
var cloudKeyFile = func() (string, error) {
	dir, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		// The one that stays on this computer when somebody's settings move
		// between several.
		dir, err = os.UserCacheDir()
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Quilzo", "cloudflare.key"), nil
}

type pagesOnline struct {
	root, templates string
	keep            *cloudput.Keeper

	mu   sync.Mutex
	run  *admin.PagesRun
	stop context.CancelFunc
	// in is a sign-in whose answer is waited for.
	in      *cloudput.SignIn
	several []admin.OnlineAccount
	why     string
}

func newPagesOnline(root, templates string) (*pagesOnline, error) {
	file, err := cloudKeyFile()
	if err != nil {
		return nil, err
	}
	return &pagesOnline{root: root, templates: templates, keep: cloudput.OpenKeeper(file, winkeep.New(filepath.Dir(file)))}, nil
}

// pagesHooks is that for the screen of a program one person runs. browse has a
// page opened in their own browser.
func pagesHooks(root, templates string, browse func(url string)) (*admin.PagesOnline, error) {
	o, err := newPagesOnline(root, templates)
	if err != nil {
		return nil, err
	}
	h := o.hooks()
	h.Browse = browse
	return h, nil
}

func (o *pagesOnline) hooks() *admin.PagesOnline {
	return &admin.PagesOnline{Now: o.now, Look: o.look, Connect: o.connect, Token: o.token, Choose: o.choose, Cancel: o.cancel,
		Disconnect: o.disconnect, Put: o.put, Back: o.back, Down: o.down, Auto: o.auto, Published: o.published, Stop: o.halt, Seen: o.seen}
}

func (o *pagesOnline) now() (admin.PagesNow, error) {
	k, err := loadPages(o.root)
	if err != nil {
		return admin.PagesNow{}, err
	}
	n := admin.PagesNow{CanSignIn: o.keep.CanSignIn(), TokenLink: cloudput.TokenLink, Site: k.Site, Name: k.Name, Auto: k.Auto}
	if n.Name == "" {
		n.Name = cloudput.NameFrom(siteName(o.root))
	}
	if n.Name == "" {
		n.Name = "my-web-app"
	}
	if at, ok := o.keep.Now(); ok {
		n.Connected, n.Account = true, at.Name
	}
	o.mu.Lock()
	n.Several, n.Again = o.several, o.why
	if o.in != nil {
		n.Waiting = o.in.Address
	}
	if o.run != nil {
		run := *o.run
		n.Run = &run
	}
	o.mu.Unlock()
	if live := k.live(); live != nil {
		n.Since = live.When.Local()
		if n.Run == nil && n.Connected {
			if fin, err := o.finish(""); err == nil {
				n.Changed = fin.seen != live.Seen
			}
		}
		for _, s := range slices.Backward(k.Sets) {
			n.Earlier = append(n.Earlier, admin.PagesSet{Build: s.Build, When: s.When.Local(), Pages: s.Pages, Live: s.Build == k.Live})
		}
	}
	return n, nil
}

// looked is a finished copy and the names of what it is and of what was
// found in it.
type looked struct {
	*finishedSite
	seen, agreed string
}

// beforeAddress stands in the copy that is looked at before there is an
// address, so that the same pages are the same whatever theirs will be.
const beforeAddress = "https://before-it-is-online.workers.dev"

func (o *pagesOnline) finish(at string) (*looked, error) {
	if at == "" {
		at = beforeAddress
	}
	fin, err := finishSite(o.root, o.templates, at)
	if err != nil {
		return nil, err
	}
	l := &looked{finishedSite: fin}
	if l.seen, err = (cloudput.Pages{Files: fin.Files, Headers: fin.Headers, Redirects: fin.Redirects}).Build(); err != nil {
		return nil, err
	}
	sum := sha256.New()
	fmt.Fprint(sum, fin.Looks, fin.Left)
	l.agreed = hex.EncodeToString(sum.Sum(nil))[:16]
	return l, nil
}

func (o *pagesOnline) look() (admin.PagesLook, error) {
	l, err := o.finish("")
	if err != nil {
		return admin.PagesLook{}, err
	}
	out := admin.PagesLook{Seen: l.seen, Files: len(l.Files), Bytes: l.Bytes()}
	for _, p := range l.Pages {
		out.Pages = append(out.Pages, admin.PagesPage{At: p.At, Title: p.Title})
	}
	for _, s := range l.Left {
		at := "/" + s.Page
		if s.Page == "index" {
			at = "/"
		}
		what := strings.ToUpper(s.What[:1]) + s.What[1:]
		out.Left = append(out.Left, admin.PagesSay{At: at, What: what})
	}
	for _, s := range l.Looks {
		out.Looks = append(out.Looks, admin.PagesSay{At: s.At, What: s.What})
	}
	for _, s := range l.Stops {
		out.Stops = append(out.Stops, admin.PagesSay{At: s.At, What: s.What})
	}
	return out, nil
}

// connect has Cloudflare ask the person, in their own browser. The answer
// comes to this computer and is waited for here.
func (o *pagesOnline) connect(by admin.Actor) (string, error) {
	in, err := o.keep.Start(context.Background())
	if err != nil {
		return "", err
	}
	o.mu.Lock()
	o.in, o.several, o.why = in, nil, ""
	o.mu.Unlock()
	go func() {
		at, err := in.Wait(context.Background())
		o.settled(in, at, err, by)
	}()
	return in.Address, nil
}

// settled is how a sign-in ended. One that somebody gave up, or began again,
// says nothing.
func (o *pagesOnline) settled(in *cloudput.SignIn, at cloudput.Connection, err error, by admin.Actor) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if in != nil && o.in != in {
		return
	}
	o.in = nil
	o.several, o.why = nil, ""
	several := (*cloudput.Several)(nil)
	switch {
	case errors.As(err, &several):
		for _, a := range several.Accounts {
			o.several = append(o.several, admin.OnlineAccount{ID: a.ID, Name: a.Name})
		}
	case err != nil:
		o.why = plainSentence(err)
	default:
		o.note("cloudflare.connected", audit.Success, map[string]string{"account": at.Account, "how": at.How}, by)
	}
}

func (o *pagesOnline) token(ctx context.Context, token string, by admin.Actor) error {
	at, err := o.keep.UseToken(ctx, token)
	if several := (*cloudput.Several)(nil); err == nil || errors.As(err, &several) {
		o.settled(nil, at, err, by)
		return nil
	}
	return err
}

func (o *pagesOnline) choose(ctx context.Context, account string, by admin.Actor) error {
	at, err := o.keep.Choose(ctx, account)
	if err != nil {
		return err
	}
	o.settled(nil, at, nil, by)
	return nil
}

func (o *pagesOnline) cancel() {
	o.mu.Lock()
	in := o.in
	o.in, o.several, o.why = nil, nil, ""
	o.mu.Unlock()
	if in != nil {
		in.Cancel()
	}
}

func (o *pagesOnline) disconnect(ctx context.Context, by admin.Actor) error {
	if o.working() {
		return errWorking
	}
	at, _ := o.keep.Now()
	err := o.keep.Disconnect(ctx)
	o.cancel()
	o.note("cloudflare.disconnected", audit.Success, map[string]string{"account": at.Account}, by)
	return err
}

var errWorking = errors.New("it is being worked on just now. Wait until that is done, or press Stop")

func (o *pagesOnline) working() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.run != nil && !o.run.Over
}

func (o *pagesOnline) halt() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stop != nil {
		o.stop()
	}
}

func (o *pagesOnline) seen() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil && o.run.Over {
		o.run = nil
	}
}

func (o *pagesOnline) note(action string, out audit.Outcome, detail map[string]string, by admin.Actor) {
	record(o.root, sessionCaller(by).auditRecord(action, "/", out, detail))
}

// begin does one piece of work with Cloudflare, and keeps how far it is. One
// goes on at a time: a second press finds the first at work.
func (o *pagesOnline) begin(action string, by admin.Actor, work func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error)) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil && !o.run.Over {
		return errWorking
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Hour)
	run := &admin.PagesRun{Doing: "Getting ready", Percent: -1}
	o.run, o.stop = run, stop
	go func() {
		defer stop()
		var k *pagesKept
		try := func() (done string, err error) {
			if k, err = loadPages(o.root); err != nil {
				return "", err
			}
			c, at, err := o.keep.Client(ctx)
			if err != nil {
				return "", err
			}
			return work(ctx, c, at, k)
		}
		detail, problem := map[string]string{}, (*cloudput.Problem)(nil)
		done, err := try()
		if errors.As(err, &problem) && problem.Status == http.StatusUnauthorized {
			// The key can end while much is being sent. The next one goes on
			// where this one was: what is there already is not sent again.
			done, err = try()
		}
		out := audit.Success
		if k != nil && k.Site != "" {
			detail["site"] = k.Site
		}
		if err != nil {
			out, detail["reason"] = audit.Failure, clip(err.Error(), 300)
		}
		o.note(action, out, detail, by)
		o.mu.Lock()
		defer o.mu.Unlock()
		o.stop, run.Over, run.Done = nil, true, done
		switch {
		case err == nil:
		case errors.Is(err, cloudput.ErrAgain):
			o.why = plainSentence(err)
			o.run = nil
		case errors.Is(err, context.Canceled):
			run.Problem = "You stopped it. What was online before is online still."
		case errors.As(err, &problem) && (problem.Status == http.StatusUnauthorized || problem.Status == http.StatusForbidden):
			run.Problem = "Cloudflare did not let Quilzo do this. Disconnect Cloudflare below, and connect it again."
		default:
			run.Problem = plainSentence(err)
		}
	}()
	return nil
}

func (o *pagesOnline) say(what string, done, of int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run == nil {
		return
	}
	o.run.Doing, o.run.Percent = what, -1
	if of > 0 {
		o.run.Percent = int(min(done, of) * 100 / of)
	}
}

func plainSentence(err error) string {
	s := strings.TrimSpace(err.Error())
	if s == "" {
		return "Something went wrong."
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

var (
	errMended  = errors.New("something has to be mended first. The page says what")
	errChanged = errors.New("what is published changed while you were looking. Look once more, and press again")
)

func (o *pagesOnline) put(name, seen string, by admin.Actor) error {
	k, err := loadPages(o.root)
	if err != nil {
		return err
	}
	if k.Site != "" {
		name = k.Name // its address stays what it is
	}
	if !cloudput.IsName(name) || len(name) > 40 {
		return errors.New("the name is small letters, digits and dashes, like my-bakery")
	}
	l, err := o.finish("")
	switch {
	case err != nil:
		return err
	case len(l.Stops) > 0:
		return errMended
	case l.seen != seen:
		return errChanged
	}
	return o.send(name, l, by)
}

func (o *pagesOnline) send(name string, l *looked, by admin.Actor) error {
	return o.begin("pages.online", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		if k.Site != "" && k.Account != at.Account {
			return "", errors.New("it is online at another Cloudflare account. Connect that one, or take it down first")
		}
		first := k.Site == ""
		if k.App == "" {
			var b [12]byte
			_, _ = rand.Read(b[:])
			k.App = hex.EncodeToString(b[:])
		}
		// Written down before anything is there, so a try that is cut off is
		// known as this one's and not as somebody else's.
		k.Account, k.Name = at.Account, name
		if err := saveJSON(pagesPath(o.root), k); err != nil {
			return "", err
		}
		o.say("Making your pages ready", 0, 0)
		to, err := c.AddressOf(ctx, at.Account, name, "")
		if err != nil {
			return "", err
		}
		fin, err := o.finish(to.Site)
		if err != nil {
			return "", err
		}
		if len(fin.Stops) > 0 {
			return "", errMended
		}
		if fin.Commit != l.Commit {
			return "", errChanged
		}
		on, err := c.PutPages(ctx, cloudput.Pages{Account: at.Account, Name: name, App: k.App, At: to,
			Files: fin.Files, Headers: fin.Headers, Redirects: fin.Redirects}, o.say)
		slow := errors.Is(err, cloudput.ErrSlow)
		if err != nil && !slow && on.Site == "" {
			return "", err
		}
		// It is there, whether it was seen or not.
		k.Site, k.Live = on.Site, on.Build
		k.Sets = slices.DeleteFunc(k.Sets, func(s pagesSet) bool { return s.Build == on.Build })
		k.Sets = append(k.Sets, pagesSet{Online: on, When: time.Now().UTC(), Pages: len(fin.Pages), Seen: l.seen, Agreed: l.agreed})
		if n := len(k.Sets); n > setsKept {
			k.Sets = slices.Clone(k.Sets[n-setsKept:])
		}
		if serr := saveJSON(pagesPath(o.root), k); serr != nil {
			return "", fmt.Errorf("it is online at %s, and that could not be written down here: %w", on.Site, serr)
		}
		switch {
		case slow:
			return "It is there. The address can take a few minutes to open the first time.", nil
		case err != nil:
			return "", err
		case first:
			return "It is online", nil
		}
		return "The changes are online", nil
	})
}

func (o *pagesOnline) back(build string, by admin.Actor) error {
	return o.begin("pages.back", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		i := slices.IndexFunc(k.Sets, func(s pagesSet) bool { return s.Build == build })
		if i < 0 || k.Site == "" {
			return "", errors.New("that one is not known here any more")
		}
		o.say("Putting the earlier one back", 0, 0)
		if err := c.BackTo(ctx, k.Sets[i].Online, k.App); err != nil && !errors.Is(err, cloudput.ErrSlow) {
			return "", err
		}
		k.Live = build
		// What is published here is newer, and would go again with the next
		// publishing.
		k.Auto = false
		return "The earlier one is online again", saveJSON(pagesPath(o.root), k)
	})
}

func (o *pagesOnline) down(by admin.Actor) error {
	return o.begin("pages.down", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		if k.Site == "" {
			return "It is not online", nil
		}
		o.say("Taking it down", 0, 0)
		if k.Account != at.Account {
			return "", errors.New("it is online at another Cloudflare account. Connect that one to take it down")
		}
		if err := c.TakeDown(ctx, cloudput.Online{Account: k.Account, Name: k.Name}, k.App); err != nil {
			return "", err
		}
		// The mark goes too: a program of that name there is somebody else's
		// from now on, or a new one of ours.
		*k = pagesKept{Name: k.Name, Auto: k.Auto}
		return "It is off the internet", saveJSON(pagesPath(o.root), k)
	})
}

func (o *pagesOnline) auto(on bool, by admin.Actor) error {
	if o.working() {
		return errWorking
	}
	k, err := loadPages(o.root)
	if err != nil {
		return err
	}
	k.Auto = on
	o.note("pages.auto", audit.Success, map[string]string{"on": fmt.Sprint(on)}, by)
	return saveJSON(pagesPath(o.root), k)
}

// published sends what was just published, where that was asked for and
// nothing is said about it that was not said of the last one.
func (o *pagesOnline) published(by admin.Actor) (admin.AfterPublish, error) {
	k, err := loadPages(o.root)
	if err != nil || k.live() == nil {
		return admin.NotOnline, err
	}
	if _, ok := o.keep.Now(); !ok || !k.Auto {
		return admin.ItWaits, nil
	}
	l, err := o.finish("")
	if err != nil {
		return admin.ItWaits, err
	}
	last := k.live()
	if l.seen == last.Seen {
		return admin.ItIsThere, nil
	}
	if len(l.Stops) > 0 || l.agreed != last.Agreed {
		return admin.ItWaits, nil // the screen says why
	}
	if err := o.send(k.Name, l, by); err != nil {
		return admin.ItWaits, err
	}
	return admin.ItGoes, nil
}
