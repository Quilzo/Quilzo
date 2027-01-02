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
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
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
	// Pressed is the version somebody pressed Put the change online for, and
	// the only one that goes there by itself where that was cut off. A command,
	// or Claude, keeps a newer version on this computer, and sends nothing.
	Pressed string `json:"pressed,omitempty"`
	// Sets are the ones put there, newest last, and Live the one that answers.
	Sets []pagesSet `json:"sets,omitempty"`
	Live string     `json:"live,omitempty"`
	// Unsure is that something was begun there and its end is not known: the
	// line was cut, or the program ended. It is written down before anybody
	// can see a change, so there is never a page online that nobody here
	// knows of.
	Unsure bool `json:"unsure,omitempty"`

	// Box is the letterbox beside the pages (letterboxput.go), nil where there
	// never was one. Going is a set on its way, which may be there where that
	// is Unsure, and Before the forms of pages before these, by version.
	Box    *pagesBox              `json:"box,omitempty"`
	Going  *pagesSet              `json:"going,omitempty"`
	Before map[string]pagesBefore `json:"before,omitempty"`
	// Moved is when what people see changed last, and Sent how many sets ever
	// went, for Cloudflare keeps only so many.
	Moved time.Time `json:"moved,omitzero"`
	Sent  int       `json:"sent,omitempty"`
	// Copied is that this came out of a copy, and what is online may be newer
	// than what it says here. Strange is that what answers there is not what
	// was sent from here (stillours.go).
	Copied  bool `json:"copied,omitempty"`
	Strange bool `json:"strange,omitempty"`
	// Closing is that it is being taken down: the letterbox takes nothing more
	// from then on, also where that was cut off. Emptied is that all it ever
	// took has come since.
	Closing bool `json:"closing,omitempty"`
	Emptied bool `json:"emptied,omitempty"`
}

type pagesSet struct {
	cloudput.Online
	When  time.Time `json:"when"`
	Pages int       `json:"pages"`
	// Seen names what was looked at when it went, and Agreed what was said
	// about it then.
	Seen   string `json:"seen"`
	Agreed string `json:"agreed"`
	// Commit is what was published then.
	Commit string `json:"commit,omitempty"`
	// Box is what of it writes to the letterbox, nil for one from before there
	// was any. Proof are the marks of its first page and of those that take
	// something, by address, and Buys the links to buy that it shows.
	Box   *boxSet           `json:"box,omitempty"`
	Proof map[string]string `json:"proof,omitempty"`
	Buys  []string          `json:"buys"`
	// Made is the moment it was made as at, and Turns when it has to be made
	// again because of the date (pagesagain.go). Again is that it was.
	Made  time.Time `json:"made,omitzero"`
	Turns time.Time `json:"turns,omitzero"`
	Again bool      `json:"again,omitempty"`
	// Nth is how many had gone when it went.
	Nth int `json:"nth,omitempty"`
}

// halfDown is that taking it down stopped before its letterbox went. All of it
// is there still, and the letterbox may take nothing.
func (k *pagesKept) halfDown() bool { return k.Closing && k.Box != nil && k.Site != "" && !k.Unsure }

// books is whether somebody can book on it, and see and cancel what they
// booked.
func (s *pagesSet) books() bool { return s.Box != nil && len(s.Box.Services) > 0 }

const (
	// setsKept is how many earlier ones are offered.
	setsKept = 20
	// stillThere is how many that went after it one may have: Cloudflare keeps
	// a hundred, and some of them are of tries that were cut off.
	stillThere = 90
)

// keep puts a set with the others, and lets go of those nobody can go back to.
func (k *pagesKept) keep(set pagesSet) {
	k.Sent++
	set.Nth = k.Sent
	k.Sets = append(slices.DeleteFunc(k.Sets, func(s pagesSet) bool { return s.Build == set.Build || k.Sent-s.Nth > stillThere }), set)
	if n := len(k.Sets); n > setsKept {
		k.Sets = slices.Clone(k.Sets[n-setsKept:])
	}
}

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

// changePages writes down one thing about it, and leaves what else was
// written meanwhile. k is what the caller holds, brought up to date.
func changePages(root string, k *pagesKept, change func(k *pagesKept)) error {
	unlock, err := atomicfile.Lock(pagesPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	now, err := loadPages(root)
	if err != nil {
		return err
	}
	change(now)
	if err := saveJSON(pagesPath(root), now); err != nil {
		return err
	}
	if k != nil {
		*k = *now
	}
	return nil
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
	// moved is when run said something last.
	moved time.Time
	// runs is for whoever waits until nothing is going.
	runs sync.WaitGroup
	// in is a sign-in whose answer is waited for.
	in      *cloudput.SignIn
	several []admin.OnlineAccount
	why     string
	// busy tells the window that something is being sent, so that it lets it
	// arrive. Nil where there is no window.
	busy func(on bool)
	// next is who published something while the one before was still going.
	next *admin.Actor
	// unread is that it was not taken down because what waits in the letterbox
	// could not be fetched (boxDown).
	unread bool
	// pasted is that several stands for a key somebody pasted.
	pasted bool
	// other is the mark of a web app of the name that was asked for, which
	// may be this one from before (mine).
	other, otherName string
}

// cloudHTTP carries what is asked of Cloudflare, nil for the guarded way out
// of this program. A test has it meet one that is not theirs.
var cloudHTTP *http.Client

func newPagesOnline(root, templates string) (*pagesOnline, error) {
	file, err := cloudKeyFile()
	if err != nil {
		return nil, err
	}
	keep := cloudput.OpenKeeper(file, winkeep.New(filepath.Dir(file)))
	if cloudHTTP != nil {
		keep.HTTP = cloudHTTP
	}
	return &pagesOnline{root: root, templates: templates, keep: keep}, nil
}

// pagesHooks is that for the screens of a program one person runs:
// what goes there and what comes from there, until ctx ends.
func pagesHooks(ctx context.Context, root, templates string, desk *deskRun) (*admin.PagesOnline, *admin.Answers, error) {
	o, err := newPagesOnline(root, templates)
	if err != nil {
		return nil, nil, err
	}
	o.busy = desk.busy
	owner := admin.Actor{Name: desk.owner, Role: auth.RoleAdmin}
	time.AfterFunc(pagesGoOn, func() { o.goOnAfter(owner) })
	h := o.hooks()
	h.Browse = desk.browse
	b := &boxKeeper{root: root, o: o, owner: owner}
	go b.run(ctx)
	return h, b.screens(), nil
}

// pagesGoOn is how long after a start something that was cut off is sent, and
// slowAfter how long nothing may move before the screen says that it is slow.
// A test makes them short.
var pagesGoOn, slowAfter = 5 * time.Second, 40 * time.Second

// keptLast is the version that was kept last to be put online.
func (o *pagesOnline) keptLast() (string, error) {
	s, err := open(o.root)
	if err != nil {
		return "", err
	}
	return s.GetRef(site.RefLive), nil
}

// goOnAfter sends what somebody pressed for and did not get there, because
// there was no line then, or the program was ended: the press was said to send
// it. What a command or Claude kept since waits for a press of its own. What a
// newer Quilzo draws differently is not a reason, and neither is a copy
// somebody opened, which knows what was online when it was made.
func (o *pagesOnline) goOnAfter(by admin.Actor) {
	k, err := loadPages(o.root)
	if err != nil || !k.Auto || k.Unsure || k.Copied || o.working() {
		return
	}
	kept, err := o.keptLast()
	if err != nil {
		return
	}
	if live := k.live(); live == nil || live.Commit == "" || live.Commit == kept || k.Pressed != kept {
		return
	}
	if _, err := o.published(by); err != nil {
		o.note("pages.online", audit.Failure, map[string]string{"reason": clip(err.Error(), 300)}, by)
	}
}

func (o *pagesOnline) hooks() *admin.PagesOnline {
	return &admin.PagesOnline{Now: o.now, Brief: o.brief, Look: o.look, Connect: o.connect, Token: o.token, Choose: o.choose, Cancel: o.cancel,
		Disconnect: o.disconnect, Put: o.put, Mine: o.mine, Back: o.back, Down: o.down, DownUnread: o.downUnread, Stay: o.stay, Auto: o.auto, Published: o.published, Stop: o.halt, Seen: o.seen}
}

func (o *pagesOnline) now() (admin.PagesNow, error) { return o.stands(true) }

// brief is now for a screen that only says where it is. Whether something
// changed here since is told by the version alone: to know it to the last
// byte, the whole web app is made.
func (o *pagesOnline) brief() (admin.PagesNow, error) { return o.stands(false) }

func (o *pagesOnline) stands(changed bool) (admin.PagesNow, error) {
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
		n.Connected, n.Account, n.Pasted = true, at.Name, at.How == cloudput.ByToken
	}
	o.mu.Lock()
	n.Several, n.Again = o.several, o.why
	if o.in != nil {
		n.Waiting = o.in.Address
	}
	if o.run != nil {
		run := *o.run
		run.Slow = !run.Over && time.Since(o.moved) > slowAfter
		n.Run = &run
	}
	n.Other = o.otherName
	n.Pasted = n.Pasted || n.Several != nil && o.pasted
	still := n.Run == nil || n.Run.Over
	n.Unread = o.unread && still
	o.mu.Unlock()
	n.Unsure, n.NotMine, n.HalfDown = k.Unsure && still, k.Strange, k.halfDown() && still
	if live := k.live(); live != nil {
		n.Since = live.When.Local()
		if !changed && live.Commit != "" {
			kept, err := o.keptLast()
			n.Changed = err != nil || kept != live.Commit
		}
		if changed && still && n.Connected {
			// What cannot be made ready is not what is online either.
			switch fin, err := o.finish(); {
			case err != nil:
				n.Changed = true
			case fin.LookWaits && fin.Commit == live.Commit:
				n.LookWaits = true // and what is published is what is online
			default:
				n.Changed = k.Copied || fin.seen != live.Seen && !o.onlyDate(live, fin)
			}
		}
		for _, s := range slices.Backward(k.Sets) {
			e := admin.PagesSet{Build: s.Build, When: s.When.Local(), Pages: s.Pages, Live: s.Build == k.Live, NoBooking: live.books() && !s.books()}
			if i := len(n.Earlier) - 1; i >= 0 && n.Earlier[i].When.Truncate(time.Minute).Equal(e.When.Truncate(time.Minute)) {
				n.Earlier[i].Close, e.Close = true, true
			}
			n.Earlier = append(n.Earlier, e)
		}
		n.Back = len(n.Earlier) > 0 && !n.Earlier[0].Live
	}
	return n, nil
}

// looked is a finished copy and the names of what it is and of what was
// found in it.
type looked struct {
	*finishedSite
	seen, agreed string
	// again is the set that it takes the place of, where only the date changed
	// (pagesagain.go). Nil is what somebody wants there.
	again *pagesSet
}

// beforeAddress stands in the copy that is looked at before there is an
// address, so that the same pages are the same whatever theirs will be.
const beforeAddress = "https://before-it-is-online.workers.dev"

// finish makes the copy that is looked at before its address is known.
func (o *pagesOnline) finish() (*looked, error) { return o.finishAs(making{}) }

// finishAs makes the one that m says. Without an address it is as that one.
func (o *pagesOnline) finishAs(m making) (*looked, error) {
	if m.At == "" {
		k, err := loadPages(o.root)
		if err != nil {
			return nil, err
		}
		m.At, m.Box = beforeAddress, boxStandIn(k)
	}
	fin, err := finishSiteAs(o.root, o.templates, m)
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
	l, err := o.finish()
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
		o.pasted = in == nil
		for _, a := range several.Accounts {
			o.several = append(o.several, admin.OnlineAccount{ID: a.ID, Name: a.Name})
		}
	case err != nil:
		o.why = plainly(err)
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

// note puts it in the log. Nobody's name is what Quilzo did by itself.
func (o *pagesOnline) note(action string, out audit.Outcome, detail map[string]string, by admin.Actor) {
	who := sessionCaller(by)
	if by.Name == "" {
		who = &Caller{Name: "quilzo", Kind: audit.KindService, Verified: true}
	}
	record(o.root, who.auditRecord(action, "/", out, detail))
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
	o.run, o.stop, o.moved, o.other, o.otherName, o.unread = run, stop, time.Now(), "", "", false
	if o.busy != nil {
		o.busy(true)
	}
	o.runs.Go(func() {
		defer stop()
		defer func() {
			if o.busy != nil && !o.working() {
				o.busy(false)
			}
		}()
		defer o.goOn()
		var k *pagesKept
		try := func() (done string, err error) {
			unlock, err := takeTurns(ctx, o.root, "online.lock")
			if err != nil {
				return "", err
			}
			defer unlock()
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
		if errors.As(err, &problem) && problem.KeyEnded() {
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
			if errors.As(err, &problem) {
				detail["reason"] = clip(err.Error()+" ("+problem.Exactly()+")", 500)
			}
		}
		o.note(action, out, detail, by)
		o.mu.Lock()
		defer o.mu.Unlock()
		o.stop, run.Over, run.Done = nil, true, done
		switch {
		case err == nil:
		case errors.Is(err, cloudput.ErrAgain):
			o.why = plainly(err)
			o.run = nil
		case errors.Is(err, context.Canceled) && k.Unsure:
			run.Problem = "You stopped it halfway, so people may see the new one or the one before."
		case errors.Is(err, context.Canceled):
			run.Problem = "You stopped it. What was online before is online still."
		case errors.As(err, &problem) && problem.KeyEnded():
			run.Problem = "Cloudflare does not know this connection any more. Disconnect Cloudflare below, and connect it again."
		case errors.As(err, &problem) && problem.Status == http.StatusForbidden:
			run.Problem = "Your account at Cloudflare does not allow this. It may belong to somebody else, who has to let you " +
				"make and take down Workers there. Or disconnect Cloudflare below, and connect an account of your own."
		default:
			run.Problem = plainly(err)
		}
	})
	return nil
}

// goOn sends what was published while the last one was going.
func (o *pagesOnline) goOn() {
	o.mu.Lock()
	by := o.next
	o.next = nil
	o.mu.Unlock()
	if by == nil {
		return
	}
	if _, err := o.published(*by); err != nil {
		o.note("pages.online", audit.Failure, map[string]string{"reason": clip(err.Error(), 300)}, *by)
	}
}

// also says something beside what was done.
func (o *pagesOnline) also(note string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run != nil {
		o.run.Note = note
	}
}

func (o *pagesOnline) say(what string, done, of int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.run == nil {
		return
	}
	o.run.Doing, o.run.Percent, o.moved = what, -1, time.Now()
	if of > 0 {
		o.run.Percent = int(min(done, of) * 100 / of)
	}
}

var (
	errMended  = errors.New("something has to be mended first. The page says what")
	errChanged = errors.New("something changed while you were looking. Look once more, and press again")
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
	l, err := o.finish()
	switch {
	case err != nil:
		return err
	case len(l.Stops) > 0:
		return errMended
	case l.seen != seen:
		return errChanged
	}
	if k.Site != "" && k.Pressed != l.Commit {
		if err := changePages(o.root, k, func(k *pagesKept) { k.Pressed = l.Commit }); err != nil {
			return err
		}
	}
	return o.send(name, l, by)
}

// mine takes a web app that was put there with Quilzo before for this one,
// which the person says it is, and has what is published here take its place.
func (o *pagesOnline) mine(seen string, by admin.Actor) error {
	o.mu.Lock()
	app, name := o.other, o.otherName
	o.mu.Unlock()
	if app == "" {
		return errors.New("that is not asked any more. Put it online again")
	}
	k, err := loadPages(o.root)
	if err != nil {
		return err
	}
	if k.Site != "" {
		return errors.New("this one is online already")
	}
	was := k.App
	if err := changePages(o.root, nil, func(k *pagesKept) { k.App = app }); err != nil {
		return err
	}
	if was != "" && was != app {
		// Made for the try before, and nothing was ever locked with them.
		if err := forgetBoxKeys(was); err != nil {
			return err
		}
	}
	return o.put(name, seen, by)
}

func (o *pagesOnline) send(name string, l *looked, by admin.Actor) error {
	return o.begin("pages.online", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		if k.Site != "" && k.Account != at.Account {
			return "", errors.New("it is online at another Cloudflare account. Connect that one to change it")
		}
		if l.again != nil && !k.mayAgain(l.again) {
			return "", nil // somebody sent another meanwhile
		}
		first := k.live() == nil
		// Written down before anything is there, so a try that is cut off is
		// known as this one's and not as somebody else's.
		if err := changePages(o.root, k, func(k *pagesKept) {
			if k.App == "" {
				var b [12]byte
				_, _ = rand.Read(b[:])
				k.App = hex.EncodeToString(b[:])
			}
			k.Account, k.Name, k.Closing, k.Emptied = at.Account, name, false, false
		}); err != nil {
			return "", err
		}
		was := *k
		box, boxErr := o.boxUp(ctx, c, k)
		if box == nil {
			o.others(boxErr, name, was)
			return "", boxErr
		}
		o.say("Making your pages ready", 0, 0)
		to, err := c.AddressOf(ctx, at.Account, name, "")
		if err != nil {
			return "", err
		}
		// A new price has its link before a page shows it. Why there is none is
		// said when the pages are there.
		of := ""
		if l.again != nil {
			of = l.Commit
		} else if made, _, _ := syncPay(o.root, sessionCaller(by)); len(made) > 0 {
			if l, err = o.finish(); err != nil {
				return "", err
			}
		}
		fin, err := o.finishAs(making{At: to.Site, Box: box, Commit: of, When: l.When})
		if err != nil {
			return "", err
		}
		if len(fin.Stops) > 0 {
			return "", errMended
		}
		if fin.Commit != l.Commit {
			return "", errChanged
		}
		if err := keepForms(o.root, fin.Box.Forms); err != nil {
			return "", err
		}
		set := pagesSet{Online: cloudput.Online{Account: at.Account, Name: name, Site: to.Site}, When: time.Now().UTC(), Pages: len(fin.Pages),
			Seen: l.seen, Agreed: l.agreed, Commit: fin.Commit, Box: &fin.Box, Proof: proofOf(fin.Files), Made: fin.When, Turns: fin.Turns, Again: l.again != nil}
		if set.Buys, err = buysIn(o.root, fin.Files); err != nil {
			return "", err
		}
		if err := o.going(k, set); err != nil {
			return "", err
		}
		if boxErr == nil {
			boxErr = o.tellBox(ctx, k, boxReadySoon)
		}
		// It is there, whether it was seen or not.
		there := func(on cloudput.Online) error {
			err := changePages(o.root, k, func(k *pagesKept) {
				now := time.Now()
				set.Online, set.When = on, now.UTC()
				k.isLive(on.Build, now)
				k.Site = on.Site
				if l.again != nil {
					// It is the one somebody sent, with the date of today, and
					// no other to go back to.
					set.When = l.again.When
					k.Sets = slices.DeleteFunc(k.Sets, func(s pagesSet) bool { return s.Build == l.again.Build })
				}
				k.keep(set)
			})
			if err != nil {
				return fmt.Errorf("it is online at %s, and that could not be written down here: %w", on.Site, err)
			}
			return nil
		}
		_, err = c.PutPages(ctx, cloudput.Pages{Account: at.Account, Name: name, App: k.App, At: to,
			Files: fin.Files, Headers: fin.Headers, Redirects: fin.Redirects,
			Going: func(on cloudput.Online) error {
				return changePages(o.root, k, func(k *pagesKept) { k.Site, k.Unsure = on.Site, true })
			}, There: there}, o.say)
		slow, shut := errors.Is(err, cloudput.ErrSlow), errors.Is(err, cloudput.ErrShut)
		if err != nil && !slow && !shut {
			o.others(err, name, was)
			return "", errors.Join(err, o.sure(err, k, was))
		}
		if ctx.Err() == nil {
			o.settle(ctx, k, boxErr, by)
		}
		switch {
		case slow && ctx.Err() != nil:
			o.also("To undo it, show people an earlier one or take it down.")
		case slow:
			o.also("The address can take a few minutes to open the first time.")
		case shut:
			return "", err
		}
		switch {
		case first:
			return "It is online", nil
		case l.again != nil:
			return "It is online, with the date of today", nil
		}
		return "The changes are online", nil
	})
}

// others keeps whose a name is, where it is taken by a web app that was put
// there with Quilzo before, which may be this one (mine).
func (o *pagesOnline) others(err error, name string, was pagesKept) {
	var other *cloudput.Marked
	if errors.As(err, &other) && was.Site == "" {
		o.mu.Lock()
		o.other, o.otherName = other.App, name
		o.mu.Unlock()
	}
}

// sure takes back that something may have changed there, where Cloudflare
// answered that it did not do it, or was not asked yet.
func (o *pagesOnline) sure(err error, k *pagesKept, was pagesKept) error {
	problem := (*cloudput.Problem)(nil)
	if k.Unsure && (!errors.As(err, &problem) || problem.Status >= http.StatusInternalServerError) {
		return nil
	}
	return changePages(o.root, k, func(k *pagesKept) { k.Site, k.Unsure, k.Going = was.Site, was.Unsure, nil })
}

func (o *pagesOnline) back(build string, by admin.Actor) error {
	return o.begin("pages.back", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		i := slices.IndexFunc(k.Sets, func(s pagesSet) bool { return s.Build == build })
		if i < 0 || k.Site == "" {
			return "", errors.New("that one is not known here any more")
		}
		if k.Account != at.Account {
			return "", errors.New("it is online at another Cloudflare account. Connect that one to change it")
		}
		was, to := *k, k.Sets[i]
		if to.Box != nil && k.Box != nil && to.Box.Key < k.Box.Safe {
			return "", errOldLock
		}
		boxErr := error(nil)
		if k.Box != nil {
			var box *public.Letterbox
			if box, boxErr = o.boxUp(ctx, c, k); box == nil {
				return "", boxErr
			}
		}
		o.say("Putting the earlier one back", 0, 0)
		if err := o.going(k, to); err != nil {
			return "", err
		}
		if boxErr == nil && k.Box != nil {
			boxErr = o.tellBox(ctx, k, boxReadySoon)
		}
		if err := changePages(o.root, k, func(k *pagesKept) { k.Unsure = true }); err != nil {
			return "", err
		}
		if err := c.BackTo(ctx, to.Online, k.App); err != nil && !errors.Is(err, cloudput.ErrSlow) {
			return "", errors.Join(err, o.sure(err, k, was))
		}
		if err := changePages(o.root, k, func(k *pagesKept) {
			k.isLive(build, time.Now())
			// What is published here is newer, and would go again with the
			// next publishing.
			k.Auto = false
		}); err != nil {
			return "", err
		}
		o.settle(ctx, k, boxErr, by)
		if closed, err := buysClosed(o.root, to.Buys); err == nil && closed {
			o.also("It shows a price you no longer ask, and that button to buy is closed.")
		}
		return "The earlier one is online again", nil
	})
}

// errOldLock is an earlier set that locks what people write with a key
// somebody else may have.
var errOldLock = errors.New("that one is from before you changed the lock, and would lock what people write with the old key. " +
	"Go back to those pages here instead, and put them online with the new one")

func (o *pagesOnline) down(by admin.Actor) error { return o.takeDown(by, false) }

// downUnread is down where what waits in the letterbox could not be fetched,
// and the person says that it may be deleted as it is.
func (o *pagesOnline) downUnread(by admin.Actor) error { return o.takeDown(by, true) }

// stay is that what stopped half way down is kept online after all: the
// letterbox is there, answers and takes what people send again.
func (o *pagesOnline) stay(by admin.Actor) error {
	return o.begin("pages.stay", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		if !k.halfDown() {
			return "", nil
		}
		if k.Account != at.Account {
			return "", errors.New("it is online at another Cloudflare account. Connect that one to keep it there")
		}
		if err := changePages(o.root, k, func(k *pagesKept) { k.Closing, k.Emptied = false, false }); err != nil {
			return "", err
		}
		box, boxErr := o.boxUp(ctx, c, k)
		if box == nil {
			return "", boxErr
		}
		o.settle(ctx, k, boxErr, by)
		return "It stays online", nil
	})
}

func (o *pagesOnline) takeDown(by admin.Actor, unread bool) error {
	return o.begin("pages.down", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		if k.Site == "" && k.Box == nil {
			return "It is not online", nil
		}
		if k.Account != at.Account {
			return "", errors.New("it is online at another Cloudflare account. Connect that one to take it down")
		}
		if k.Box != nil {
			if err := o.boxDown(ctx, c, k, unread); err != nil {
				return "", err
			}
		}
		if k.Site != "" {
			o.say("Taking it down", 0, 0)
			was := *k
			if err := changePages(o.root, k, func(k *pagesKept) { k.Unsure = true }); err != nil {
				return "", err
			}
			if err := c.TakeDown(ctx, cloudput.Online{Account: k.Account, Name: k.Name}, k.App); err != nil {
				return "", errors.Join(err, o.sure(err, k, was))
			}
		}
		app := k.App
		// The mark goes too: a program of that name there is somebody else's
		// from now on, or a new one of ours.
		if err := changePages(o.root, k, func(k *pagesKept) { *k = pagesKept{Name: k.Name, Auto: k.Auto} }); err != nil {
			return "", err
		}
		// Nothing shows a link to buy there any more.
		if _, _, err := syncPay(o.root, sessionCaller(by)); err != nil {
			o.also("The links to buy were not closed: " + plainly(err))
		}
		return "It is off the internet", forgetBox(o.root, app)
	})
}

// auto can be changed while one is going: what is begun ends as it began, and
// nothing goes after it.
func (o *pagesOnline) auto(on bool, by admin.Actor) error {
	if err := changePages(o.root, nil, func(k *pagesKept) { k.Auto = on }); err != nil {
		return err
	}
	o.note("pages.auto", audit.Success, map[string]string{"on": fmt.Sprint(on)}, by)
	return nil
}

// published sends what was just published, where that was asked for and
// nothing is said about it that was not said of the last one.
func (o *pagesOnline) published(by admin.Actor) (admin.AfterPublish, error) {
	k, err := loadPages(o.root)
	if err != nil || k.Site == "" && !o.working() {
		return admin.NotOnline, err
	}
	if !k.Auto {
		return admin.ItWaits, nil
	}
	if kept, err := o.keptLast(); err != nil {
		return admin.ItWaits, err
	} else if kept != k.Pressed {
		if err := changePages(o.root, k, func(k *pagesKept) { k.Pressed = kept }); err != nil {
			return admin.ItWaits, err
		}
	}
	if _, ok := o.keep.Now(); !ok {
		return admin.ItWaits, nil
	}
	o.mu.Lock()
	busy := o.run != nil && !o.run.Over
	if busy {
		o.next = &by
	} else {
		o.run = nil // what came of the one before is not said of this one
	}
	o.mu.Unlock()
	if busy {
		return admin.ItGoes, nil
	}
	// What is online may be newer than a copy that was opened here, or come from
	// another computer by now, and is not taken away by a press that only
	// publishes.
	if k.Unsure || k.Copied || k.live() == nil || anothers(o.root, k.App) {
		return admin.ItWaits, nil
	}
	l, err := o.finish()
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
