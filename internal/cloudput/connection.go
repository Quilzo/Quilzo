// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Connected once, and then never thought of again.
//
// Somebody signs in to Cloudflare in their own browser (signin.go), or pastes
// a token. What Cloudflare gives for it is kept in one file on this computer,
// sealed so that only they can open it here, and renewed when it is due.
//
// Cloudflare gives a new key for renewing with every renewal and takes the old
// one back. So a renewal is done by one at a time, of all the Quilzos that
// share the file, is not given up when whoever asked for it goes away, and is
// on the disk before anything is done with it.

// Locker keeps a secret so that only this person on this computer can open it.
type Locker interface {
	Seal(plain []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

// How somebody connected.
const (
	BySignIn = "signin"
	ByToken  = "token"
)

// Connection is the account that pages are put on. It holds no secret.
type Connection struct {
	Account string    `json:"account"`
	Name    string    `json:"name"`
	How     string    `json:"how"`
	Since   time.Time `json:"since"`
}

// Several is a connection that is good, and waits for Choose: there is more
// than one account it can be for.
type Several struct{ Accounts []Account }

func (*Several) Error() string {
	return "you have more than one Cloudflare account. Choose the one for your pages"
}

var (
	// ErrNone is given while nobody has connected.
	ErrNone = errors.New("Quilzo is not connected to Cloudflare yet")
	// ErrAgain is a connection that has ended: only its person can make it
	// anew. An error that says more about why is this one too (errors.Is).
	ErrAgain = errors.New("Cloudflare wants you to connect again. Your pages stay online meanwhile")
	// ErrNotTold is a connection that is forgotten here, and may still be on
	// Cloudflare's list.
	ErrNotTold = errors.New("Quilzo has forgotten the connection, but could not tell Cloudflare. " +
		"To end it there as well, open your profile at Cloudflare and remove Quilzo")
)

// plainly is an error as a person reads it, with what was behind it for
// errors.Is and errors.As.
type plainly struct {
	text   string
	behind error
}

func (p *plainly) Error() string { return p.text }
func (p *plainly) Unwrap() error { return p.behind }

func unreached(err error) error {
	return &plainly{"Cloudflare was not reached. Look whether this computer is online, and try again", err}
}

// veiled is part of everything here that holds a key, so that none is shown
// by whoever prints one.
type veiled struct{}

const veil = "(Cloudflare: its keys are not shown)"

func (veiled) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, veil) }
func (veiled) String() string             { return veil }
func (veiled) GoString() string           { return veil }
func (veiled) LogValue() slog.Value       { return slog.StringValue(veil) }

// Cloudflare holds one too.
func (Cloudflare) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, veil) }
func (Cloudflare) String() string             { return veil }
func (Cloudflare) GoString() string           { return veil }
func (Cloudflare) LogValue() slog.Value       { return slog.StringValue(veil) }

const (
	// early is how long before its end a key is renewed.
	early = 5 * time.Minute
	// each is how long one question to Cloudflare may take, and mendFor a
	// renewal with all its tries.
	each    = 30 * time.Second
	mendFor = 2 * time.Minute
	// sureFor is how long a pasted token is taken to be good after Cloudflare
	// said so. When it ends is known only there.
	sureFor = 10 * time.Minute
)

// Keeper has the connection of whoever uses this computer.
type Keeper struct {
	veiled
	// HTTP carries what is asked of Cloudflare. OpenKeeper sets the real one,
	// and a test one that is Cloudflare itself: the addresses asked for are
	// the same.
	HTTP *http.Client `json:"-"`

	file  string
	lock  Locker
	api   string
	most  time.Duration // how long a sign-in is waited for
	clock func() time.Time
	// returns are the addresses the browser may come back to.
	returns []string

	begin   sync.Mutex // one sign-in begins at a time
	mu      sync.Mutex // for all below, and held for no longer than it takes to read or set them
	signing *SignIn
	choice  *choice
	mending *mending
	heard   heard
	owed    *owed
}

// choice is a sign-in, or a token, that reaches several accounts.
type choice struct {
	veiled
	it held
	of []Account
}

// mending is a renewal that is going on, and what came of it.
type mending struct {
	veiled
	done chan struct{}
	it   held
	err  error
}

// owed is what Cloudflare gave and this computer's disk did not take. The one
// it was given for (from) is worth nothing any more.
type owed struct {
	veiled
	it   held
	from string
}

// heard is the last that Cloudflare let us know about a key.
type heard struct {
	veiled
	key  string
	word word
	at   time.Time
}

type word int

const (
	good    word = iota + 1
	doubted      // something was refused: it may be the key, and may be something else
	refused
)

// OpenKeeper is the connection kept in file, which need not be there yet.
func OpenKeeper(file string, lock Locker) *Keeper {
	real, _ := With("none") // for where Cloudflare is, and what carries there
	return &Keeper{file: file, lock: lock, HTTP: real.Client, api: real.API, returns: ReturnAddresses, most: signInFor,
		// Without the part of a time that stands still while a laptop sleeps.
		clock: func() time.Time { return time.Now().UTC().Round(0) }}
}

// held is what is kept, and what the file holds once it is opened.
type held struct {
	veiled
	Account string    `json:"account"`
	Name    string    `json:"name"`
	How     string    `json:"how"`
	Since   time.Time `json:"since"`
	// Client is the Quilzo that Cloudflare gave this to, which has to be the
	// one that renews it.
	Client  string    `json:"client,omitempty"`
	Access  string    `json:"access,omitempty"`
	Refresh string    `json:"refresh,omitempty"`
	Given   time.Time `json:"given,omitzero"`
	Until   time.Time `json:"until,omitzero"`
	// Over is a connection that has ended. Whose it was is all that is left,
	// so that the person can be told.
	Over bool `json:"over,omitempty"`
}

func (h held) connection() Connection {
	return Connection{Account: h.Account, Name: h.Name, How: h.How, Since: h.Since}
}

// fresh says whether the key is good for a while yet, going by the clock. A
// clock that shows a time before the key was given has been set back since,
// and says nothing about when it ends.
func (h held) fresh(now time.Time) bool {
	return !now.Before(h.Given.Add(-time.Minute)) && h.Until.Sub(now) >= min(early, h.Until.Sub(h.Given)/2)
}

// whole says whether it has all a connection needs.
func (h held) whole() bool {
	switch {
	case !isID(h.Account):
		return false
	case h.Over:
		return true
	case h.How == ByToken:
		return looksLikeToken(h.Access)
	}
	return h.How == BySignIn && isKey(h.Access) && isKey(h.Refresh) && h.Client != ""
}

// isKey is text that can be sent as one of Cloudflare's keys.
func isKey(s string) bool {
	return s != "" && len(s) <= 8<<10 && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
}

// The file begins with what it is and how it is written, which can be read
// without opening the rest.
const (
	fileIs   = "quilzo-cloudflare "
	fileHead = fileIs + "1\n"
	fileMost = 256 << 10
)

// read opens the file. One that has ended is given with ErrAgain.
func (k *Keeper) read() (held, error) {
	again := func(why string, behind error) (held, error) {
		return held{}, &plainly{why + ". Connect again", errors.Join(ErrAgain, behind)}
	}
	f, err := atomicfile.Open(k.file)
	if errors.Is(err, fs.ErrNotExist) {
		return held{}, ErrNone
	}
	var b []byte
	if err == nil {
		b, err = io.ReadAll(io.LimitReader(f, fileMost+1))
		_ = f.Close()
	}
	if err != nil {
		return held{}, &plainly{"what Quilzo keeps about Cloudflare could not be read just now. Try again", err}
	}
	sealed, ok := bytes.CutPrefix(b, []byte(fileHead))
	switch {
	case !ok && bytes.HasPrefix(b, []byte(fileIs)):
		return again("the connection to Cloudflare was kept by a newer Quilzo than this one", nil)
	case !ok, len(b) > fileMost:
		return again("the file with the connection to Cloudflare is damaged", nil)
	}
	plain, err := k.lock.Open(sealed)
	if err != nil {
		return again("the connection to Cloudflare was made on another computer, or by somebody else on this one", err)
	}
	defer clear(plain)
	var h held
	// What is wrong with it is not said: that could be a piece of it.
	if json.Unmarshal(plain, &h) != nil || !h.whole() {
		return again("the file with the connection to Cloudflare is damaged", nil)
	}
	if h.Over {
		return h, ErrAgain
	}
	return h, nil
}

func (k *Keeper) write(h held) error {
	plain, err := json.Marshal(h)
	if err != nil {
		return err
	}
	defer clear(plain)
	sealed, err := k.lock.Seal(plain)
	if err == nil {
		err = atomicfile.Write(k.file, append([]byte(fileHead), sealed...), 0o600)
	}
	if err != nil {
		return notKept(err)
	}
	return nil
}

func notKept(err error) error {
	return &plainly{"this computer could not keep the connection to Cloudflare. Look whether its disk is full, and try again", err}
}

// alone has the file to itself, among all the Quilzos that share it, until
// what it gives is called.
func (k *Keeper) alone(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(k.file), 0o700); err != nil {
		return nil, notKept(err)
	}
	f, err := os.OpenFile(k.file+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, notKept(err)
	}
	for pause := 2 * time.Millisecond; ; pause = min(2*pause, 200*time.Millisecond) {
		free, err := atomicfile.TryLockFile(f)
		if free {
			return func() { atomicfile.UnlockFile(f); _ = f.Close() }, nil
		}
		if err == nil {
			err = wait(ctx, pause)
		}
		if err != nil {
			_ = f.Close()
			return nil, &plainly{"another Quilzo on this computer is busy with Cloudflare. Try again in a minute", err}
		}
	}
}

// Now is the connection, and whether there is one. One that has ended is
// given with false, to say whose it was. Why there is none is what Client
// answers, which then asks nobody.
func (k *Keeper) Now() (Connection, bool) {
	h, err := k.read()
	return h.connection(), err == nil && k.said(h.Access) != refused
}

// Client is Cloudflare for whoever is connected, with a key that is good for
// some minutes at least. Ask for one each time something is to be done. A key
// that is due is renewed first, by one for all who ask.
func (k *Keeper) Client(ctx context.Context) (*Cloudflare, Connection, error) {
	h, err := k.read()
	if err == nil && !k.ready(h) {
		h, err = k.mended(ctx)
	}
	if err != nil {
		return nil, Connection{}, err
	}
	c := k.with(h.Access)
	// What it is refused is noted, and looked into the next time.
	line := *k.HTTP
	line.Transport = &listener{k: k, key: h.Access, to: line.Transport}
	c.Client = &line
	return c, h.connection(), nil
}

// with is Cloudflare for a key that need not be a token somebody pasted.
func (k *Keeper) with(key string) *Cloudflare {
	return &Cloudflare{API: k.api, Client: k.HTTP, token: key}
}

// listener notes when the key it goes with is refused something.
type listener struct {
	veiled
	k   *Keeper
	key string
	to  http.RoundTripper
}

func (l *listener) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := l.to.RoundTrip(r)
	// The files of a site go up with a mark of their own, whose end says
	// nothing about the key.
	if err == nil && isNo(resp.StatusCode) && r.Header.Get("Authorization") == "Bearer "+l.key {
		l.k.hear(l.key, doubted)
	}
	return resp, err
}

func isNo(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func (k *Keeper) hear(key string, w word) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.heard = heard{key: key, word: w, at: k.clock()}
}

// said is what was heard last about a key, or 0.
func (k *Keeper) said(key string) word {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key == "" || k.heard.key != key {
		return 0
	}
	return k.heard.word
}

// ready says whether a key can be used without asking Cloudflare anything. Of
// a pasted one only Cloudflare knows when it ends, so it is asked now and then.
func (k *Keeper) ready(h held) bool {
	w := k.said(h.Access)
	if h.How == BySignIn {
		return h.fresh(k.clock()) && w != doubted && w != refused
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	since := k.clock().Sub(k.heard.at)
	return w == good && since >= 0 && since < sureFor
}

// mended is the connection once it is ready again. It is seen to once for all
// who wait, and goes on when one of them stops waiting: a renewal whose answer
// nobody hears has used up the only key there was.
func (k *Keeper) mended(ctx context.Context) (held, error) {
	k.mu.Lock()
	m := k.mending
	if m == nil {
		m = &mending{done: make(chan struct{})}
		k.mending = m
		own, stop := context.WithTimeout(context.WithoutCancel(ctx), mendFor)
		go func() {
			defer stop()
			m.it, m.err = k.mend(own)
			k.mu.Lock()
			k.mending = nil
			k.mu.Unlock()
			close(m.done)
		}()
	}
	k.mu.Unlock()
	select {
	case <-m.done:
		return m.it, m.err
	case <-ctx.Done():
		return held{}, ctx.Err()
	}
}

func (k *Keeper) mend(ctx context.Context) (held, error) {
	unlock, err := k.alone(ctx)
	if err != nil {
		return held{}, err
	}
	defer unlock()
	// Read again: another Quilzo may have renewed it while this one waited.
	h, err := k.read()
	if err != nil {
		return h, err
	}
	if h, err = k.settleOwed(h); err != nil || k.ready(h) {
		return h, err
	}
	if h.How == ByToken || h.fresh(k.clock()) {
		err := k.check(ctx, h)
		if err == nil || h.How == ByToken || !errors.Is(err, ErrAgain) {
			return h, err
		}
	}
	return k.renew(ctx, h)
}

// settleOwed writes down what the disk did not take the last time.
func (k *Keeper) settleOwed(h held) (held, error) {
	k.mu.Lock()
	o := k.owed
	k.mu.Unlock()
	if o == nil {
		return h, nil
	}
	if o.from == h.Refresh {
		if err := k.write(o.it); err != nil {
			return h, err
		}
		h = o.it
	}
	k.owe(nil)
	return h, nil
}

func (k *Keeper) owe(o *owed) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.owed = o
}

// check asks Cloudflare whether it still takes the key.
//
// A token somebody pasted is not thrown away when it does not: it may be let
// in again, when it was refused for where this computer is, and otherwise the
// next one takes its place.
func (k *Keeper) check(ctx context.Context, h held) error {
	of, err := k.reach(ctx, h.Access)
	if p := (*Problem)(nil); errors.As(err, &p) && p.badKey() ||
		err == nil && !slices.ContainsFunc(of, func(a Account) bool { return a.ID == h.Account }) {
		k.hear(h.Access, refused)
		return ErrAgain
	}
	if err == nil {
		k.hear(h.Access, good)
	}
	return err
}

// badKey says whether it is the key that Cloudflare does not take.
func (p *Problem) badKey() bool {
	return isNo(p.Status) || p.Code == 1000 || p.Code == 6003 || p.Code == 9109
}

// reach is the accounts a key opens.
func (k *Keeper) reach(ctx context.Context, key string) ([]Account, error) {
	c := k.with(key)
	got, err := steady(ctx, func() (got []Account, err error) {
		ctx, stop := context.WithTimeout(ctx, each)
		defer stop()
		err = c.ask(ctx, http.MethodGet, "/accounts?per_page=50", nil, "", &got)
		return got, err
	})
	if p := (*Problem)(nil); errors.As(err, &p) {
		p.Said = strings.ReplaceAll(p.Said, key, "…")
		return nil, err
	}
	if err != nil {
		return nil, unreached(err)
	}
	for i, a := range got {
		if !isID(a.ID) {
			return nil, errors.New("Cloudflare named an account in a way this Quilzo does not know. Get the newest Quilzo, and try again")
		}
		got[i].Name = plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(a.Name)), " "), 100, "…")
	}
	return got, nil
}

// renew gets a new key for one that is due. What comes is on the disk before
// it is used.
func (k *Keeper) renew(ctx context.Context, h held) (held, error) {
	at := k.clock()
	// Asked again when the line is cut, with the same key: when Cloudflare had
	// heard it the first time, it either answers once more or says that the
	// key is spent, and nothing can be lost by asking.
	g, err := k.trade(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {h.Refresh}, "client_id": {h.Client}})
	spent := isSpent(err)
	if err != nil && !spent {
		return held{}, err
	}
	// Somebody may have disconnected meanwhile, which waits for nobody.
	switch now, err := k.read(); {
	case errors.Is(err, ErrNone):
		if !spent {
			_ = k.tell(ctx, g.refresh, h.Client)
		}
		return held{}, ErrNone
	case err == nil && now.Refresh != h.Refresh:
		return now, nil
	}
	if spent {
		k.forget(h)
		return held{}, ErrAgain
	}
	from := h.Refresh
	h.take(g, at)
	if err := k.write(h); err != nil {
		k.owe(&owed{it: h, from: from})
		return held{}, err
	}
	return h, nil
}

// take puts what Cloudflare gave at a time in the place of what it gave
// before. One that comes without a new key for renewing leaves the old one.
func (h *held) take(g grant, at time.Time) {
	h.Access, h.Given, h.Until = g.access, at, at.Add(g.lasts)
	if g.refresh != "" {
		h.Refresh = g.refresh
	}
}

// forget leaves only whose connection it was.
func (k *Keeper) forget(h held) {
	h = held{Account: h.Account, Name: h.Name, How: h.How, Since: h.Since, Over: true}
	if k.write(h) != nil {
		_ = atomicfile.Remove(k.file)
	}
}

// looksLikeToken is one of Cloudflare's, as far as can be seen from it.
func looksLikeToken(s string) bool {
	return len(s) >= 20 && len(s) <= 256 && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && r != '-' && r != '_'
	})
}

// UseToken connects with a token the person made at Cloudflare (TokenLink) and
// pasted. It is asked about before it is kept.
func (k *Keeper) UseToken(ctx context.Context, token string) (Connection, error) {
	if token = strings.TrimSpace(token); !looksLikeToken(token) {
		return Connection{}, errors.New("that is not one of Cloudflare's tokens. Copy it again, without anything around it")
	}
	k.stopSigning()
	of, err := k.reach(ctx, token)
	if err != nil {
		return Connection{}, err
	}
	return k.settle(ctx, held{How: ByToken, Access: token}, of)
}

// settle keeps what reaches one account, and lets the person choose when it
// reaches several.
func (k *Keeper) settle(ctx context.Context, h held, of []Account) (Connection, error) {
	switch {
	case len(of) == 0 && h.How == ByToken:
		return Connection{}, errors.New("this token reaches no account. Make one with the button above, which chooses what it needs")
	case len(of) == 0:
		return Connection{}, errors.New("there is no Cloudflare account behind this sign-in. Make one at cloudflare.com, and connect again")
	case len(of) == 1:
		return k.keep(ctx, h, of[0])
	}
	k.mu.Lock()
	k.choice = &choice{it: h, of: of}
	k.mu.Unlock()
	return Connection{}, &Several{slices.Clone(of)}
}

// Choose finishes a connection that ended with Several, with one of its
// Accounts. What there was before stays until then.
func (k *Keeper) Choose(ctx context.Context, accountID string) (Connection, error) {
	k.mu.Lock()
	c := k.choice
	k.mu.Unlock()
	if c == nil {
		return Connection{}, errors.New("there is no account to choose any more. Connect again")
	}
	i := slices.IndexFunc(c.of, func(a Account) bool { return a.ID == accountID })
	if i < 0 {
		return Connection{}, errors.New("that is not one of your accounts. Choose one from the list")
	}
	return k.keep(ctx, c.it, c.of[i])
}

// keep has h be the connection from now on, in the place of any other.
func (k *Keeper) keep(ctx context.Context, h held, a Account) (Connection, error) {
	unlock, err := k.alone(ctx)
	if err != nil {
		return Connection{}, err
	}
	defer unlock()
	was, why := k.read()
	h.Account, h.Name, h.Since = a.ID, a.Name, k.clock().Truncate(time.Second)
	if err := k.write(h); err != nil {
		return Connection{}, err
	}
	if why == nil && !was.Over {
		if last := k.owing(was.Refresh); last != "" {
			was.Refresh = last
		}
		if was.Refresh != h.Refresh {
			k.end(was)
		}
	}
	k.hear(h.Access, good)
	k.mu.Lock()
	k.choice, k.owed = nil, nil
	k.mu.Unlock()
	return h.connection(), nil
}

// end has Cloudflare end a sign-in nobody here has any more: one that another
// took the place of, or whose account was never chosen. Nobody waits for it,
// and one that cannot be told is as it was before anybody told.
func (k *Keeper) end(h held) {
	if h.How == ByToken || h.Refresh == "" {
		return
	}
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), each)
		defer stop()
		_ = k.tell(ctx, h.Refresh, h.Client)
	}()
}

// Disconnect forgets the connection, whatever else goes wrong, and then has
// Cloudflare end it as well. It is ErrNotTold when that could not be done. A
// token somebody pasted is theirs to delete there.
func (k *Keeper) Disconnect(ctx context.Context) error {
	k.stopSigning()
	// A renewal has the file for a moment. One that takes longer finds the
	// connection gone, and ends what it was given.
	short, stop := context.WithTimeout(ctx, 3*time.Second)
	unlock, busy := k.alone(short)
	stop()
	h, why := k.read()
	if why == nil && k.owing(h.Refresh) != "" {
		h.Refresh = k.owing(h.Refresh)
	}
	gone := atomicfile.Remove(k.file)
	if busy == nil {
		unlock()
	}
	k.owe(nil)
	if gone != nil && !errors.Is(gone, fs.ErrNotExist) {
		return &plainly{"the connection could not be forgotten: this computer would not delete the file it is in. Try again", gone}
	}
	switch {
	case errors.Is(why, ErrNone), h.Over, why == nil && h.How == ByToken:
		return nil
	case why != nil: // it could not be opened, so there is nothing to tell Cloudflare with
		return &plainly{ErrNotTold.Error(), errors.Join(ErrNotTold, why)}
	}
	ctx, stop = context.WithTimeout(ctx, each)
	defer stop()
	if err := k.tell(ctx, h.Refresh, h.Client); err != nil {
		return &plainly{ErrNotTold.Error(), errors.Join(ErrNotTold, err)}
	}
	return nil
}

// owing is the key for renewing that took the place of from and is not on the
// disk, or "".
func (k *Keeper) owing(from string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.owed == nil || k.owed.from != from {
		return ""
	}
	return k.owed.it.Refresh
}
