// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/enrol"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Kept is one file of the store, and where it goes there.
type Kept struct {
	Path string
	Open func() (io.ReadCloser, int64, error)
}

// Where Quilzo keeps things there (cloud/share.js).
const (
	Store     = "/app/.quilzo/"
	Templates = "/app/templates/"
)

// Step is what is being done, for whoever waits.
type Step int

// The steps, in order.
const (
	Asking   Step = iota // which account, which address
	Sending              // the two programs
	Starting             // until they answer at their address
	Moving               // the store
	Opening              // the store is there; the site and the admin start
	Done
)

// Way is one putting online.
type Way struct {
	Program Program
	// Account is where, and Name what both programs are called there: the
	// site NAME, the owner's part NAME-office.
	Account, Name string
	// Mine reports whether the programs already called that were put there by
	// this store, in a try that did not get to its end.
	Mine bool
	// Domain is the owner's own for the site, or "".
	Domain string
	// Owner is who it is signed in for there first. Link asks for an address
	// that does it, of a Quilzo that is there already: moving always gives one.
	Owner string
	Link  bool
	// Began is told where everything will be, before anything is made there,
	// and answers with the files that move, those others point to last.
	Began func(Place) ([]Kept, error)
	// Say is told how far it is: of is 0 where nobody can know.
	Say func(step Step, done, of int64)
}

// Place is where a Quilzo is.
type Place struct {
	Account string `json:"account"`
	Name    string `json:"name"`
	Site    string `json:"site"`
	Admin   string `json:"admin"`
}

// Office is what the owner's part of a name is called.
func Office(name string) string { return name + "-office" }

// ErrTaken is a name another program of the account has.
var ErrTaken = errors.New("a program of that name is already on this account, and was not put there from here. Choose another name")

// PutOnline puts Quilzo there, moves the store into it, and gives the address
// that signs its owner in, once.
func (c *Cloudflare) PutOnline(ctx context.Context, w Way) (Place, string, error) {
	if !isID(w.Account) || !IsName(Office(w.Name)) {
		return Place{}, "", errors.New("the address is letters, digits and dashes, 40 at most")
	}
	w.Say(Asking, 0, 0)
	made, err := c.Scripts(ctx, w.Account)
	if err != nil {
		return Place{}, "", err
	}
	before := map[string]string{}
	for _, s := range made {
		if s.ID != w.Name && s.ID != Office(w.Name) {
			continue
		}
		if !w.Mine {
			return Place{}, "", ErrTaken
		}
		before[s.ID] = s.Migration
	}
	home, fresh, err := c.Home(ctx, w.Account, w.Name)
	if err != nil {
		return Place{}, "", err
	}
	at := Place{Account: w.Account, Name: w.Name, Admin: "https://" + Office(w.Name) + "." + home + ".workers.dev",
		Site: "https://" + w.Name + "." + home + ".workers.dev"}
	if w.Domain != "" {
		at.Site = "https://" + w.Domain
	}
	kept, err := w.Began(at)
	if err != nil {
		return at, "", err
	}

	link, move := enrol.NewSecret(), random(64)
	front := Upload{Part: w.Program.Front, Name: w.Name, Migration: before[w.Name]}
	office := Upload{Part: w.Program.Office, Name: Office(w.Name), Beside: w.Name, Migration: before[Office(w.Name)],
		Vars:    map[string]string{"ADMIN_URL": at.Admin, "SITE_URL": at.Site, "BEGIN_FOR": w.Owner},
		Secrets: map[string]string{"BEGIN": link, "MOVE": move}}
	if err := c.both(ctx, w, front, office); err != nil {
		return at, "", err
	}
	if w.Domain != "" {
		if err := c.Attach(ctx, w.Account, w.Name, w.Domain); err != nil {
			return at, "", err
		}
	}
	w.Say(Starting, 0, 0)
	if fresh {
		// Its name is new to the internet: one asked for too early is
		// remembered as not there for longer than it takes to be.
		if err := wait(ctx, 20*time.Second); err != nil {
			return at, "", err
		}
	}
	d := &door{at: at.Admin, secret: move, client: c.Client}
	if err := d.move(ctx, kept, w.Say); err != nil {
		return at, "", err
	}
	return at, at.Admin + "/enrol/" + link, nil
}

// both uploads both parts, each knowing the other. The public one goes first:
// alone where there is no office yet, since a part can only be given another
// that is there. And the office keeps some of its files with it, so an office
// that is newer than it asks for a folder it does not know.
func (c *Cloudflare) both(ctx context.Context, w Way, front, office Upload) error {
	alone, joined := front, front
	joined.Beside = office.Name
	order := []Upload{alone, office, joined}
	if front.Migration != "" && office.Migration != "" {
		order = []Upload{joined, office}
	}
	if last := joined.Part.Migrations; len(order) == 3 {
		order[2].Migration = last[len(last)-1].Tag
	}
	var all, gone int64
	for _, u := range order {
		for _, f := range u.Part.Files {
			all += f.Size
		}
	}
	for _, u := range order {
		was, there := "", u.Migration != ""
		if there {
			var err error
			if was, err = c.Running(ctx, w.Account, u.Name); err != nil {
				return err
			}
		}
		if err := c.Put(ctx, w.Account, u, func(n int64) { gone += n; w.Say(Sending, gone, all) }); err != nil {
			return err
		}
		if there {
			if err := c.AtOnce(ctx, w.Account, u.Name, was); err != nil {
				return err
			}
		}
	}
	for _, u := range []Upload{front, office} {
		if err := c.Open(ctx, w.Account, u.Name); err != nil {
			return err
		}
	}
	return nil
}

// Renew puts the program of this release in the place of the one that is
// there. What it keeps stays as it is. Asked to, it gives an address that
// signs its owner in, which works while nobody has been in there yet.
func (c *Cloudflare) Renew(ctx context.Context, w Way, at Place) (link string, err error) {
	w.Account, w.Name = at.Account, at.Name
	if !isID(w.Account) || !IsName(Office(w.Name)) {
		return "", errors.New("where it is was not kept rightly")
	}
	w.Say(Asking, 0, 0)
	made, err := c.Scripts(ctx, w.Account)
	if err != nil {
		return "", err
	}
	tag := func(name string) (string, bool) {
		i := slices.IndexFunc(made, func(s Script) bool { return s.ID == name })
		if i < 0 {
			return "", false
		}
		return made[i].Migration, true
	}
	ft, f := tag(w.Name)
	ot, o := tag(Office(w.Name))
	if !f || !o {
		return "", errors.New("it is not on this account any more. Choose the account it was put on, or put it online anew")
	}
	office := Upload{Part: w.Program.Office, Name: Office(w.Name), Beside: w.Name, Migration: ot,
		Vars: map[string]string{"ADMIN_URL": at.Admin, "SITE_URL": at.Site, "BEGIN_FOR": w.Owner}}
	if w.Link {
		secret := enrol.NewSecret()
		office.Secrets, link = map[string]string{"BEGIN": secret}, at.Admin+"/enrol/"+secret
	}
	// What runs now is what is gone back to when the new one does not work.
	before := map[string]string{}
	for _, name := range []string{w.Name, office.Name} {
		if before[name], err = c.Running(ctx, w.Account, name); err != nil {
			return "", err
		}
	}
	err = c.both(ctx, w, Upload{Part: w.Program.Front, Name: w.Name, Migration: ft}, office)
	if err == nil {
		w.Say(Opening, 0, 0)
		err = (&door{at: at.Admin, client: c.Client}).holds(ctx, at.Site)
	}
	if err != nil {
		return "", c.back(ctx, w.Account, before, err)
	}
	if w.Domain != "" {
		if err := c.Attach(ctx, w.Account, w.Name, w.Domain); err != nil {
			return "", err
		}
	}
	return link, nil
}

// back puts what ran before in the place of a release that did not work, and
// says which of the two is there now.
func (c *Cloudflare) back(ctx context.Context, account string, before map[string]string, why error) error {
	// The hour may be what ran out, and going back is worth a minute more.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	for _, name := range sorted(before) {
		if before[name] == "" {
			return fmt.Errorf("the new release did not work, and Cloudflare does not say what ran before: %w. Try again", why)
		}
		// One that was not replaced is left at what it is doing.
		if now, err := c.Running(ctx, account, name); err == nil && now == before[name] {
			continue
		}
		if err := c.Back(ctx, account, name, before[name]); err != nil {
			return fmt.Errorf("the new release did not work: %w. The one before could not be put back (%w). "+
				"Nothing that is kept there is lost: try again", why, err)
		}
	}
	return fmt.Errorf("the new release did not work, so the one before it runs again and nothing changed: %w", why)
}

// door is the office while it waits for its files (cloud/move.js).
type door struct {
	at, secret string
	client     *http.Client
}

const (
	atOnce    = 4 << 20 // of the store, in one request
	manyFiles = 200     // in one request
	steadily  = 3       // times it answers before a release is said to work
)

var (
	patience = 6 * time.Minute
	between  = 4 * time.Second
)

// notYet is an answer that will be another one in a while.
type notYet struct{ error }

func (n notYet) Unwrap() error { return n.error }

// post sends one request, again when it was not answered, until much time has
// passed: doing any of them twice comes to the same.
func (d *door) post(ctx context.Context, head any, body []byte, much time.Duration) error {
	h, err := json.Marshal(head)
	if err != nil {
		return err
	}
	whole := slices.Concat(binary.BigEndian.AppendUint32(nil, uint32(len(h))), h, body)
	return again(ctx, much, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.at+"/move", bytes.NewReader(whole))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+d.secret)
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := d.client.Do(req)
		if err != nil {
			return notYet{err}
		}
		defer resp.Body.Close()
		var said struct{ Problem string }
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if err != nil {
			return notYet{err}
		}
		mine := json.Unmarshal(raw, &said) == nil && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json")
		switch {
		case mine && resp.StatusCode == http.StatusOK:
			return nil
		case mine && said.Problem != "":
			return errors.New("it did not take the files: " + plaintext.Clip(said.Problem, 300, "…"))
		}
		return notYet{fmt.Errorf("it answered %d", resp.StatusCode)}
	})
}

// again tries until it works, fails for good, or has been tried for much.
func again(ctx context.Context, much time.Duration, try func() error) error {
	end, pause := time.Now().Add(much), time.Second
	for {
		err := try()
		if n := (notYet{}); err == nil || !errors.As(err, &n) {
			return err
		}
		if time.Now().Add(pause).After(end) {
			return fmt.Errorf("it is up, and did not answer in time: %w. Try again: what is there already is kept", err)
		}
		if err := wait(ctx, pause); err != nil {
			return err
		}
		pause = min(pause*3/2, 10*time.Second)
	}
}

func wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// move sends the store and has it opened.
func (d *door) move(ctx context.Context, kept []Kept, say func(Step, int64, int64)) error {
	if err := d.post(ctx, map[string]string{"do": "begin"}, nil, patience); err != nil {
		return err
	}
	var all, gone int64
	for _, k := range kept {
		in, size, err := k.Open()
		if err != nil {
			return err
		}
		in.Close()
		all += size
	}
	say(Moving, 0, max(all, 1))
	// Of each: its path, its mode, from where in it this is, and how much.
	var files [][4]any
	var body bytes.Buffer
	send := func() error {
		if len(files) == 0 {
			return nil
		}
		sum := sha256.Sum256(body.Bytes())
		err := d.post(ctx, map[string]any{"do": "files", "files": files, "sum": hex.EncodeToString(sum[:])}, body.Bytes(), patience/2)
		gone += int64(body.Len())
		files = files[:0]
		body.Reset()
		say(Moving, min(gone, all), max(all, 1))
		return err
	}
	var count, size int64
	for _, k := range kept {
		n, err := one(k, &files, &body, send)
		if err != nil {
			return fmt.Errorf("%s: %w", k.Path, err)
		}
		count++
		size += n
	}
	if err := send(); err != nil {
		return err
	}
	say(Opening, 0, 0)
	if err := d.post(ctx, map[string]any{"do": "end", "count": count, "size": size}, nil, patience/2); err != nil {
		return err
	}
	return d.answers(ctx)
}

// one adds a file to what is sent next, sending as often as that is full. It
// is as long as it was when it was opened: a log is written to meanwhile.
func one(k Kept, files *[][4]any, body *bytes.Buffer, send func() error) (int64, error) {
	in, size, err := k.Open()
	if err != nil {
		return 0, err
	}
	defer in.Close()
	for at := int64(0); ; {
		if body.Len() >= atOnce || len(*files) >= manyFiles {
			if err := send(); err != nil {
				return 0, err
			}
		}
		n := min(size-at, int64(atOnce-body.Len()))
		if _, err := io.CopyN(body, in, n); err != nil {
			return 0, cmp.Or(err, io.ErrUnexpectedEOF)
		}
		*files = append(*files, [4]any{k.Path, 0o600, at, n})
		if at += n; at >= size {
			return size, nil
		}
	}
}

// answers waits until the admin does, which is the program running there.
// holds waits for the admin and the site to answer, and to go on answering: the
// release before answers for a moment after the new one is there.
func (d *door) holds(ctx context.Context, site string) error {
	if err := d.answers(ctx); err != nil {
		return err
	}
	for range steadily {
		if err := wait(ctx, between); err != nil {
			return err
		}
		if err := d.answers(ctx); err != nil {
			return err
		}
		if err := again(ctx, patience/6, func() error { return d.serves(ctx, site) }); err != nil {
			return err
		}
	}
	return nil
}

// notOpen is public.NotOpen, which this does not import the site for.
const notOpen, notOpenYet = "Site-Status", "not-open-yet"

// serves is the site answering with a page of its own, whichever. One that has
// published nothing says that it is not open yet, with a 503, which is also what
// comes of a program that is not there or cannot read what it is to show: only
// the first says so in a header (public.NotOpen).
func (d *door) serves(ctx context.Context, site string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site+"/", nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return notYet{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 && resp.Header.Get(notOpen) != notOpenYet {
		return notYet{fmt.Errorf("the site answered %d", resp.StatusCode)}
	}
	return nil
}

func (d *door) answers(ctx context.Context) error {
	return again(ctx, patience/2, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.at+"/signin", nil)
		if err != nil {
			return err
		}
		resp, err := d.client.Do(req)
		if err != nil {
			return notYet{err}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return notYet{fmt.Errorf("the admin answered %d", resp.StatusCode)}
		}
		return nil
	})
}

// Host reads a domain as somebody types it.
func Host(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		s = u.Host
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".")
	if s == "" {
		return "", nil
	}
	parts := strings.Split(s, ".")
	if len(s) > 253 || len(parts) < 2 || slices.ContainsFunc(parts, func(p string) bool { return !IsName(p) }) {
		return "", errors.New("a domain is written like example.com or app.example.com")
	}
	return s, nil
}
