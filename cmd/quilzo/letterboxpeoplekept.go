// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// What is remembered of the people and the lists that are online:
//
//	letterbox/people.json    peopleKept, in the web app and so in its copies
//	letterbox/pieces/        pieces of files that are on their way here
//	letterbox-APP.gone       goneKept, beside the keys and outside of the web
//	                         app, so that no old copy brings back who was erased

// peopleKept is what the person switched on, and what was there when this
// computer looked last.
type peopleKept struct {
	// App is whose letterbox this is about.
	App string `json:"app,omitempty"`
	// On is that people may join online. Closed is that nobody new may, and
	// Children that the web app is for children.
	On       bool `json:"on,omitempty"`
	Closed   bool `json:"closed,omitempty"`
	Children bool `json:"children,omitempty"`
	// Agreed are the rules the person said are right, by the names of their
	// shelves. None goes online that shows more than the one here.
	Agreed map[string]letterbox.Shelf `json:"agreed,omitempty"`

	// Things are the accounts, records, posts and totals that are there, by
	// their numbers.
	Things map[string]sharedThing `json:"things,omitempty"`
	// Again are those that have not come once more, while all is fetched anew.
	Again map[string]bool `json:"again,omitempty"`
	// Anew is that all has to be fetched anew: so much time went by that what was
	// erased there may not be told of any more, or what was here is lost.
	Anew bool `json:"anew,omitempty"`
	// Self is what the letterbox called itself, and Lost how many things were in
	// one that is gone, where only this file knows of that.
	Self string `json:"self,omitempty"`
	Lost int    `json:"lost,omitempty"`
	// Look is a word that is written here and in goneKept with each look that
	// brought something. Where the two differ this is a copy, and others have
	// looked since.
	Look string `json:"look,omitempty"`
	// Came is when that was.
	Came time.Time `json:"came,omitzero"`

	Codes []onlineCode `json:"codes,omitempty"`
	// Alone are the accounts that have no passkey there, and so need a link.
	Alone map[string]bool `json:"alone,omitempty"`
	// Hidden is what the person looked at and did not let be seen.
	Hidden map[string]notShown `json:"hidden,omitempty"`
	// Meanwhile is what was written here while somebody else changed the same,
	// and No what the letterbox did not take.
	Meanwhile map[string]meanwhile `json:"meanwhile,omitempty"`
	No        map[string]notTaken  `json:"no,omitempty"`
}

// The kinds of thing of this part, as the letterbox calls them.
const (
	kindMember = "member"
	kindRecord = "rec" // of a list or a board
	kindTotal  = "sum"
)

// sharedThing is one thing as it is there.
type sharedThing struct {
	Kind  string `json:"k"`
	Shelf string `json:"s,omitempty"`
	Who   string `json:"w,omitempty"`
	At    int64  `json:"a,omitempty"`
	// Mark is what it says, in a word. While it says the same here there is
	// nothing to send.
	Mark string `json:"m,omitempty"`
	// Odd is that it is none this computer can keep, so it is not missed here.
	Odd bool `json:"o,omitempty"`
}

// onlineCode opens something there once: an invitation, or an account for a new
// device. Only its hash is known, here as there.
type onlineCode struct {
	Hash  string    `json:"hash"`
	Kind  string    `json:"kind"`
	Who   string    `json:"who,omitempty"`
	Until time.Time `json:"until"`
	// Sent is that the letterbox has it.
	Sent bool `json:"sent,omitempty"`
}

// has is whether the letterbox has a code.
func (p *peopleKept) has(hash string) bool {
	return slices.ContainsFunc(p.Codes, func(c onlineCode) bool { return c.Hash == hash && c.Sent })
}

const (
	codeInvite = "invite"
	codeAgain  = "again"
)

// notShown is why something is not shown, one of whyHidden by its number, which
// whoever wrote it reads there. Sent is that the letterbox has it.
type notShown struct {
	Why  int  `json:"why"`
	Sent bool `json:"sent,omitempty"`
}

// why is the number as an order says it.
func (h notShown) why() string {
	if h.Why == 0 {
		return ""
	}
	return strconv.Itoa(h.Why)
}

// notTaken is why something did not go there, as it was then. It is tried again
// when it is another, when the letterbox was told something else since (Offer),
// and after a while.
type notTaken struct {
	Mark  string    `json:"m"`
	Why   string    `json:"why"`
	At    time.Time `json:"at"`
	Offer int64     `json:"offer,omitempty"`
}

func peoplePath(root string) string { return filepath.Join(boxDir(root), "people.json") }

// loadPeople is what is kept for the letterbox of app. Of another one, which
// was taken down, only what the person said of the web app is still so.
func loadPeople(root, app string) (*peopleKept, error) {
	p := &peopleKept{}
	switch err := loadJSON(peoplePath(root), p); {
	case isDamaged(err):
		p = &peopleKept{App: app}
	case err != nil:
		return nil, err
	}
	if p.App != app {
		p = &peopleKept{App: app, Closed: p.Closed, Children: p.Children, Agreed: p.Agreed}
	}
	made(&p.Things)
	made(&p.Again)
	made(&p.Agreed)
	made(&p.Alone)
	made(&p.Hidden)
	made(&p.Meanwhile)
	made(&p.No)
	return p, nil
}

func made[V any](m *map[string]V) {
	if *m == nil {
		*m = map[string]V{}
	}
}

// changePeople changes it, and leaves what else was written meanwhile. Nothing
// else of the letterbox is changed within: boxState is held first, where both
// are. Where change fails nothing is written.
func changePeople(root, app string, change func(p *peopleKept) error) error {
	if err := os.MkdirAll(boxDir(root), 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(peoplePath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	p, err := loadPeople(root, app)
	if err != nil {
		return err
	}
	if err := change(p); err != nil {
		return err
	}
	return saveJSON(peoplePath(root), p)
}

// goneKept are the numbers of who and what was erased, and of who is blocked.
// It holds no names.
type goneKept struct {
	Erased  []string `json:"erased,omitempty"`
	Blocked []string `json:"blocked,omitempty"`
	// Look is that of peopleKept.
	Look string `json:"look,omitempty"`
}

// goneMost is how many numbers are kept, the newest.
const goneMost = 20_000

func gonePath(app string) (string, error) {
	file, _, err := boxKeysAt(app)
	return strings.TrimSuffix(file, ".keys") + ".gone", err
}

// loadGone is that of a web app. One that cannot be read is empty: what it knew
// comes from the letterbox once more, which tells for half a year what went.
func loadGone(app string) (*goneKept, error) {
	at, err := gonePath(app)
	if err != nil {
		return nil, err
	}
	g := &goneKept{}
	if err := loadJSON(at, g); err != nil && !isDamaged(err) {
		return nil, err
	}
	return g, nil
}

// changeGone changes it where change says that it did.
func changeGone(app string, change func(g *goneKept) bool) error {
	at, err := gonePath(app)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(at + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	g, err := loadGone(app)
	if err != nil || !change(g) {
		return err
	}
	if n := len(g.Erased); n > goneMost {
		g.Erased = g.Erased[n-goneMost:]
	}
	return saveJSON(at, g)
}

func (g *goneKept) erase(ids ...string) (more bool) {
	known := make(map[string]bool, len(g.Erased))
	for _, id := range g.Erased {
		known[id] = true
	}
	for _, id := range ids {
		if id != "" && !known[id] {
			known[id], more = true, true
			g.Erased = append(g.Erased, id)
		}
	}
	return more
}

// erased is whether it was erased here, or whoever it belongs to.
func (g *goneKept) erased(id, who string) bool {
	return slices.Contains(g.Erased, id) || who != "" && slices.Contains(g.Erased, who)
}

func (g *goneKept) block(id string, off bool) (more bool) {
	i := slices.Index(g.Blocked, id)
	switch {
	case off && i < 0:
		g.Blocked = append(g.Blocked, id)
	case !off && i >= 0:
		g.Blocked = slices.Delete(g.Blocked, i, i+1)
	default:
		return false
	}
	return true
}

// onlineApp is the mark of a web app that has a letterbox, and "" for any
// other.
func onlineApp(root string) (string, error) {
	k, err := loadPages(root)
	if err != nil || k.Box == nil {
		return "", err
	}
	return k.App, nil
}

// noteErased writes down that somebody or something was erased here, so that no
// old copy brings it back. What went is gone already where this fails.
func noteErased(root string, ids ...string) error {
	app, err := onlineApp(root)
	if app == "" || len(ids) == 0 || err != nil {
		return err
	}
	return changeGone(app, func(g *goneKept) bool { return g.erase(ids...) })
}

// noteBlocked writes down that somebody was blocked here, or is no longer.
func noteBlocked(root, id string, off bool) error {
	app, err := onlineApp(root)
	if app == "" || err != nil {
		return err
	}
	return changeGone(app, func(g *goneKept) bool { return g.block(id, off) })
}

func newLookWord() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // which never fails: Go ends the program first
	return hex.EncodeToString(b)
}
