// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/site"
)

// peoplePart is the accounts of a web app and what its people share: lists and
// boards. Online is where they are kept, since people sign in and write while
// this computer is off. Here is a copy of it, in the stores that Quilzo's own
// pages use (members, memberdata, boards), so everything that reads or changes
// those needs not know that there is a letterbox.
//
// Every thing has a mark of what it says. What says something else here than
// when it was last seen there was changed here and goes up, on the number it
// was made on: where somebody was faster, theirs stands.
type peoplePart struct{}

const (
	// peopleMost is how many accounts there can be.
	peopleMost = 500
	// toldGone is how long the letterbox tells of what was erased there, less
	// some days. Who did not ask for longer is given everything anew.
	toldGone = 170 * 24 * time.Hour
	// triesNo is when something that was not taken is tried again, if the
	// letterbox was not told something else before that.
	triesNo = time.Hour
)

// ours is whether a kind of thing is of this part.
func ours(kind string) bool {
	return kind == kindMember || kind == kindRecord || kind == kindTotal
}

// Offer says who may join, and which lists and boards there are. A rule that
// shows more than the person agreed to waits. The one before it stands, without
// what the new one takes away.
func (peoplePart) Offer(root string, k *pagesKept, o *letterbox.Offer) error {
	if k.App == "" {
		return nil
	}
	p, err := loadPeople(root, k.App)
	if err != nil || !p.On || len(p.Agreed) == 0 && !p.agreesToNone(root) {
		return err
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	join, on := p.join(membersMode(cfg))
	if !on {
		return nil
	}
	o.People = &letterbox.PeopleOffer{On: true, Join: join, Most: peopleMost, Children: p.Children, At: []letterbox.PasskeyHome{}}
	for _, h := range o.Home {
		if u, err := url.Parse(h.Page); err == nil && u.Hostname() != "" {
			o.People.At = append(o.People.At, letterbox.PasskeyHome{Page: h.Page, RP: u.Hostname()})
		}
	}
	now, err := shelvesHere(root, join == joinAny || p.Children)
	if err != nil {
		return err
	}
	shows, err := boardPages(root, k)
	if err != nil {
		return err
	}
	o.Shelves = map[string]letterbox.Shelf{}
	narrower := map[string]letterbox.Shelf{}
	for name, s := range now {
		was, agreed := p.Agreed[name]
		switch {
		case !agreed:
			continue
		case len(s.Wider(was)) > 0:
			if s = was.Within(s); s.Mark != was.Mark {
				narrower[name] = s
			}
		case s.Mark != was.Mark:
			narrower[name] = s
		}
		if b, ok := strings.CutPrefix(name, letterbox.BoardName("")); ok {
			s.Fields = slices.Clone(s.Fields)
			s.Fields[0].Of = append([]string{}, shows[b]...)
		}
		o.Shelves[name] = s
	}
	if len(narrower) == 0 {
		return nil
	}
	// What was narrowed is what the person wants from now on: to widen it again
	// is asked about again.
	return changePeople(root, k.App, func(p *peopleKept) error {
		maps.Copy(p.Agreed, narrower)
		return nil
	})
}

// Who may join, as the letterbox calls it.
const (
	joinAny   = "any"
	joinAsked = "asked"
	joinNone  = "none"
)

// join is who may, by the setting site.members and what the person said of the
// web app online. A web app for children has no open door.
func (p *peopleKept) join(mode string) (who string, on bool) {
	switch {
	case mode == "off":
		return "", false
	case p.Closed:
		return joinNone, true
	case mode == "open" && !p.Children:
		return joinAny, true
	}
	return joinAsked, true
}

// agreesToNone is that there is no list and no board, and so nothing about who
// can read what that somebody has to agree to.
func (p *peopleKept) agreesToNone(root string) bool {
	s, err := shelvesHere(root, false)
	return err == nil && len(s) == 0
}

// shelvesHere are the lists and boards of the web app as their rules are now.
// waits is that a post waits whatever its board says.
func shelvesHere(root string, waits bool) (map[string]letterbox.Shelf, error) {
	out := map[string]letterbox.Shelf{}
	set, err := memberdata.Load(root)
	if err != nil {
		return nil, err
	}
	for i := range set.Collections {
		s, err := letterbox.ShelfOf(&set.Collections[i])
		if err != nil {
			return nil, err
		}
		out[set.Collections[i].Name] = s
	}
	boards, err := loadBoards(root)
	if err != nil {
		return nil, err
	}
	for _, b := range boards.Boards {
		out[letterbox.BoardName(b.Name)] = letterbox.BoardShelf(b, waits)
	}
	return out, nil
}

// onlinePages are the pages that are online, and those that are on their way.
func onlinePages(root string, k *pagesKept) ([]map[string]any, error) {
	var out []map[string]any
	seen := map[string]bool{}
	for _, s := range []*pagesSet{k.live(), k.Going} {
		if s == nil || s.Commit == "" || seen[s.Commit] {
			continue
		}
		seen[s.Commit] = true
		st, err := open(root)
		if err != nil {
			return nil, err
		}
		pages, err := site.PagesAt(st, s.Commit)
		if err != nil {
			return nil, err
		}
		out = append(out, pages)
	}
	return out, nil
}

// sectionsOf are the parts of one kind on a page, as they were written down.
func sectionsOf(page any, kind string) []map[string]any {
	m, _ := page.(map[string]any)
	list, _ := m["sections"].([]any)
	var out []map[string]any
	for _, x := range list {
		sec, _ := x.(map[string]any)
		if d, ok := sec[kind].(map[string]any); ok {
			out = append(out, d)
		}
	}
	return out
}

// boardPages are the pages that show each board.
func boardPages(root string, k *pagesKept) (map[string][]string, error) {
	sets, err := onlinePages(root, k)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, pages := range sets {
		for _, name := range slices.Sorted(maps.Keys(pages)) {
			for _, d := range sectionsOf(pages[name], "comments") {
				if b, _ := d["board"].(string); b != "" && !slices.Contains(out[b], name) {
					out[b] = append(out[b], name)
				}
			}
		}
	}
	return out, nil
}

// peopleHere are the stores, open.
type peopleHere struct {
	root    string
	set     *memberdata.Set
	boards  *board.Set
	members *member.Store
	recs    *memberdata.Store
	posts   *board.Store
}

// peopleStores keeps the stores of a web app for as long as this program runs:
// what they read last makes reading again cheap, and a record that was written
// by one is never read old from it.
var peopleStores sync.Map

func openPeople(root string) (*peopleHere, error) {
	h := &peopleHere{root: root}
	if had, ok := peopleStores.Load(root); ok {
		*h = *had.(*peopleHere)
	}
	var err error
	if h.set, err = memberdata.Load(root); err != nil {
		return nil, err
	}
	if h.boards, err = loadBoards(root); err != nil {
		return nil, err
	}
	if h.members, err = openMembers(root); err != nil {
		return nil, err
	}
	if h.recs, err = lookedStore(root); err != nil {
		return nil, err
	}
	h.recs.Fresh() // or what was written just now would wait for the next look
	if h.posts == nil {
		if h.posts, err = openPosts(root); err != nil {
			return nil, err
		}
		peopleStores.Store(root, &peopleHere{root: root, posts: h.posts})
	}
	return h, nil
}

// hereThing is one thing as it is here.
type hereThing struct {
	sharedThing
	ID   string
	Held bool
	// up is when it changed last.
	up time.Time
	// says is what it says, as it is kept there, and shown the mark of the same
	// with Held the other way round.
	says  func() any
	other string
}

// things are all accounts, records and posts here, and the numbers of those that
// cannot be read, "" where nobody can say which they are.
func (h *peopleHere) things() (all []hereThing, unread map[string]bool, err error) {
	unread = map[string]bool{}
	people, err := h.members.List()
	if err != nil {
		if len(people) == 0 {
			return nil, nil, err
		}
		unread[""] = true
	}
	names := map[string]string{}
	for _, m := range people {
		names[memberdata.ByMember(m.ID)] = m.Name
		all = append(all, hereThing{ID: m.ID, sharedThing: sharedThing{Kind: kindMember, At: m.Created.UnixMilli(), Mark: m.OnlineMark()},
			up: m.Created, says: func() any { return m.Online() }})
	}
	for i := range h.set.Collections {
		c := &h.set.Collections[i]
		recs, _, bad, err := h.recs.Look(c.Name)
		if err != nil {
			return nil, nil, err
		}
		if bad > 0 {
			unread[""] = true
		}
		for _, r := range recs {
			turned := r
			turned.Held = !r.Held
			all = append(all, hereThing{ID: r.ID, Held: r.Held, up: r.Updated, other: turned.OnlineMark(),
				sharedThing: sharedThing{Kind: kindRecord, Shelf: c.Name, Who: r.Owner, At: r.Created.UnixMilli(), Mark: r.OnlineMark()},
				says:        func() any { return c.Online(r, func(by string) string { return names[by] }) }})
		}
	}
	posts, bad, err := h.posts.Every()
	if err != nil {
		return nil, nil, err
	}
	for _, id := range bad {
		unread[id] = true
	}
	for _, x := range posts {
		if _, ok := h.boards.Get(x.Board); !ok {
			continue
		}
		turned := x
		if turned.State = board.Held; x.State == board.Held {
			turned.State = board.Visible
		}
		all = append(all, hereThing{ID: x.ID, Held: x.State == board.Held, up: x.Created, other: turned.OnlineMark(),
			sharedThing: sharedThing{Kind: kindRecord, Shelf: letterbox.BoardName(x.Board), Who: x.Author, At: x.Created.UnixMilli(), Mark: x.OnlineMark()},
			says:        func() any { return x.Online() }})
	}
	// Accounts first, for the rest is theirs, and then what is older.
	slices.SortStableFunc(all, func(a, b hereThing) int {
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		return cmp.Or(a.up.Compare(b.up), strings.Compare(a.ID, b.ID))
	})
	return all, unread, nil
}

// settled is whether what is here is what was there at the last look: this is no
// copy, and nothing is on its way here anew. Until then nothing goes up.
func (p *peopleKept) settled(g *goneKept) bool {
	return p.Look == g.Look && len(p.Again) == 0 && !p.Anew
}

// Up holds what is here against what was there, in this order: who and what is
// gone, what is new or another, the codes, and the totals.
func (peoplePart) Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error) {
	p, err := loadPeople(root, st.App)
	if err != nil || most <= 0 || !p.On && len(p.Things) == 0 || st.Lost+p.Lost > 0 || st.Since == 0 && len(p.Things) > 0 {
		return nil, err // with nothing known of what is there, all comes first
	}
	g, err := loadGone(st.App)
	if err != nil || !p.settled(g) {
		return nil, err
	}
	h, err := openPeople(root)
	if err != nil {
		return nil, err
	}
	all, unread, err := h.things()
	if err != nil {
		return nil, err
	}
	u := &peopleUp{root: root, p: p, g: g, st: st, now: now, most: most}
	if u.lost(h, all) {
		return nil, changePeople(root, st.App, func(p *peopleKept) error { p.Anew = true; return nil })
	}
	u.gone(all, unread)
	u.changed(all)
	u.codes(h.members.Invites())
	if len(u.do) < most && p.On {
		err = u.totals(h)
	}
	return u.do[:min(len(u.do), most)], err
}

// peopleUp is one answer of Up.
type peopleUp struct {
	root string
	p    *peopleKept
	g    *goneKept
	st   *boxState
	now  time.Time
	most int
	do   []letterbox.Do
}

// add gives an order, unless it is one that was not taken a short while ago.
// mark is what it says, "" where it only says which.
func (u *peopleUp) add(id, mark string, d letterbox.Do) {
	if no, ok := u.p.No[id]; ok && no.Mark == mark && no.Offer == u.st.Offer.Rev && u.now.Sub(no.At).Abs() < triesNo {
		return
	}
	u.do = append(u.do, d)
}

// storeOf is which of the three stores keeps a thing, "" for a total.
func storeOf(x sharedThing) string {
	switch {
	case x.Kind == kindMember:
		return "members"
	case x.Kind != kindRecord:
		return ""
	case strings.HasPrefix(x.Shelf, letterbox.BoardName("")):
		return "boards"
	}
	return "memberdata"
}

// lost is whether a whole store went from this computer without anybody having
// erased what was in it: a folder was deleted, or a disk failed. Nobody is
// erased online for that, and it is fetched once more. What was old enough to
// go by itself is not missed.
func (u *peopleUp) lost(h *peopleHere, all []hereThing) bool {
	here := map[string]bool{"": true}
	for _, x := range all {
		here[storeOf(x.sharedThing)] = true
	}
	for id, x := range u.p.Things {
		if _, ok := u.st.Things[id]; !ok || x.Odd || here[storeOf(x)] || h.over(x, u.now) || u.g.erased(id, x.Who) {
			continue
		}
		return true
	}
	return false
}

// over is whether a thing is of a list or a board that is no longer, or of a
// list that keeps what is written in it only for so long.
func (h *peopleHere) over(x sharedThing, now time.Time) bool {
	if x.Kind != kindRecord {
		return false
	}
	if b, onBoard := strings.CutPrefix(x.Shelf, letterbox.BoardName("")); onBoard {
		_, ok := h.boards.Get(b)
		return !ok
	}
	c, ok := h.set.Get(x.Shelf)
	return !ok || !c.UntilErased && now.Sub(time.UnixMilli(x.At)) >= c.Retention()
}

// gone are those that were there and are no longer here. With an account goes
// all that is its own. Where something here cannot be read, it may be the one
// that seems to be gone: then only those go that somebody erased.
func (u *peopleUp) gone(all []hereThing, unread map[string]bool) {
	here := make(map[string]bool, len(all))
	for _, x := range all {
		here[x.ID] = true
	}
	with := map[string]bool{}
	for _, kind := range []string{kindMember, kindRecord} {
		for _, id := range slices.Sorted(maps.Keys(u.p.Things)) {
			x := u.p.Things[id]
			there, ok := u.st.Things[id]
			if !ok || x.Kind != kind || here[id] || with[x.Who] {
				continue
			}
			if (x.Odd || unread[""] || unread[id]) && !u.g.erased(id, x.Who) {
				continue
			}
			if kind == kindMember {
				with[id] = true
				u.add(id, "", letterbox.Do{A: "erase", Who: id})
				continue
			}
			u.add(id, "", letterbox.Do{A: "drop", ID: id, N: there.N})
		}
	}
}

// changed are those that are new or say something else than they did there.
func (u *peopleUp) changed(all []hereThing) {
	taken := map[string]map[int64]bool{}
	for _, x := range u.p.Things {
		if taken[x.Shelf] == nil {
			taken[x.Shelf] = map[int64]bool{}
		}
		taken[x.Shelf][x.At] = true
	}
	for _, x := range all {
		if len(u.do) >= u.most {
			return
		}
		there, ok := u.st.Things[x.ID]
		was := u.p.Things[x.ID]
		if !ok {
			if _, agreed := u.p.Agreed[x.Shelf]; !u.p.On || x.Kind == kindRecord && !agreed {
				continue
			}
			// No two of a list are of the same moment, for people leaf through
			// it by that.
			for x.At = max(x.At, 1); taken[x.Shelf][x.At]; x.At++ {
			}
			if taken[x.Shelf] == nil {
				taken[x.Shelf] = map[int64]bool{}
			}
			taken[x.Shelf][x.At] = true
			u.add(x.ID, x.Mark, letterbox.Do{A: "put", ID: x.ID, Kind: x.Kind, Shelf: x.Shelf, Who: x.Who, At: x.At, Held: x.Held, V: asJSON(x.says())})
			continue
		}
		hid, looked := u.p.Hidden[x.ID]
		switch {
		case was.Mark == x.Mark && looked && !hid.Sent:
			u.add(x.ID, "", letterbox.Do{A: "hold", ID: x.ID, N: there.N, Held: true, Why: hid.why()})
		case was.Mark == x.Mark:
		case x.Kind == kindMember:
			u.add(x.ID, x.Mark, letterbox.Do{A: "member", ID: x.ID, N: there.N, V: asJSON(x.says())})
		case was.Mark == x.other:
			u.add(x.ID, "", letterbox.Do{A: "hold", ID: x.ID, N: there.N, Held: x.Held, Why: hid.why()})
		default:
			u.add(x.ID, x.Mark, letterbox.Do{A: "put", ID: x.ID, Kind: x.Kind, Shelf: x.Shelf, Who: x.Who, N: there.N, At: was.At, Held: x.Held, V: asJSON(x.says())})
		}
	}
}

// codes are the invitations that were made or taken back, and the links for
// those who come with a new device.
func (u *peopleUp) codes(invites []member.Invite) {
	sent := map[string]bool{}
	for _, c := range u.p.Codes {
		if !c.Until.After(u.now) {
			continue
		}
		live := slices.ContainsFunc(invites, func(i member.Invite) bool { return i.Hash == c.Hash })
		switch {
		case c.Kind == codeInvite && !live:
			// Its time is over from now on.
			u.add(c.Hash, "", letterbox.Do{A: "code", Hash: c.Hash, Kind: codeInvite, Until: 1, V: asJSON(invited{Roles: []string{}})})
		case c.Kind == codeInvite:
			sent[c.Hash] = true
		case !c.Sent:
			u.add(c.Hash, "", letterbox.Do{A: "again", Who: c.Who, Hash: c.Hash, Until: c.Until.UnixMilli()})
		}
	}
	for _, i := range invites {
		if u.p.On && !sent[i.Hash] && i.Expires.After(u.now) {
			u.add(i.Hash, "", letterbox.Do{A: "code", Hash: i.Hash, Kind: codeInvite, Until: i.Expires.UnixMilli(),
				V: asJSON(invited{Roles: append([]string{}, i.Roles...), Most: max(i.Left, 1)})})
		}
	}
}

// invited is what an invitation gives: which roles, and to how many people.
type invited struct {
	Roles []string `json:"roles"`
	Most  int      `json:"most"`
}

// totals are worked out here for those who may not read what they are of, for
// the pages that show some.
func (u *peopleUp) totals(h *peopleHere) error {
	k, err := loadPages(u.root)
	if err != nil {
		return err
	}
	sets, err := onlinePages(u.root, k)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, pages := range sets {
		for _, name := range slices.Sorted(maps.Keys(pages)) {
			for _, d := range sectionsOf(pages[name], "app_data") {
				coll, _ := d["name"].(string)
				c, ok := h.set.Get(coll)
				if _, agreed := u.p.Agreed[coll]; !ok || !agreed {
					continue
				}
				a := c.Asks(d)
				if !a.Totals {
					continue
				}
				for _, f := range a.Figures {
					id := memberdata.OnlineTotalID(coll, f.Question)
					if wanted[id] {
						continue
					}
					who := memberdata.OnlineVisitor
					if c.CheckTotal(f.Question, false) != nil {
						who = memberdata.Member
						if c.CheckTotal(f.Question, true) != nil {
							continue
						}
					}
					a, err := h.recs.Total(c, f.Question)
					if err != nil {
						return err
					}
					wanted[id] = true
					says, there := asJSON(memberdata.OnlineTotalOf(who, a)), u.st.Things[id]
					mark := sayMark(says)
					if _, ok := u.st.Things[id]; ok && u.p.Things[id].Mark == mark {
						continue
					}
					u.add(id, mark, letterbox.Do{A: "put", ID: id, Kind: kindTotal, Shelf: coll, N: there.N, At: int64(len(wanted)), V: says})
				}
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(u.p.Things)) {
		if there, ok := u.st.Things[id]; ok && u.p.Things[id].Kind == kindTotal && !wanted[id] {
			u.add(id, "", letterbox.Do{A: "drop", ID: id, N: there.N})
		}
	}
	return nil
}

func asJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v) // words and numbers, which always encode
	return b
}

func sayMark(says []byte) string {
	sum := sha256.Sum256(says)
	return hex.EncodeToString(sum[:])[:16]
}

// Asks has everything come anew where what is here may miss something that was
// erased there, and asks for the pieces of files that are not here yet.
func (peoplePart) Asks(root string, st *boxState, now time.Time, a *letterbox.Ask) error {
	p, err := loadPeople(root, st.App)
	if err != nil || !p.On && len(p.Things) == 0 && !anyOurs(st) || st.Lost+p.Lost > 0 {
		return err
	}
	since := now.Sub(time.UnixMilli(st.Since))
	switch {
	case st.Since == 0 && len(p.Things) > 0 && len(p.Again) == 0:
		// What was known of the letterbox was lost, and all comes by itself.
		err = comesAgain(root, st.App)
	case st.Since == 0:
	case p.Anew && since < toldGone || len(p.Things) == 0 && p.Look == "" && anyOurs(st):
		if err = comesAgain(root, st.App); err == nil {
			a.Since = 0
			err = changeBox(root, st.App, st, func(st *boxState) { st.Since, st.Anew = 0, true })
		}
	case !p.Anew && len(p.Things) > 0 && since >= toldGone:
		// This question is asked as any, for its answer says what is missing of
		// the letters. The next has everything come.
		err = changePeople(root, st.App, func(p *peopleKept) error { p.Anew = true; return nil })
	}
	if err != nil {
		return err
	}
	return wantPieces(root, p, now, a)
}

// comesAgain writes down that everything is on its way here once more. What does
// not come was erased.
func comesAgain(root, app string) error {
	for _, at := range []string{membersDir(root), memberDataDir(root), postsDir(root)} {
		if err := os.MkdirAll(at, 0o700); err != nil {
			return err
		}
	}
	return changePeople(root, app, func(p *peopleKept) error {
		for id, x := range p.Things {
			if x.Kind != kindTotal {
				p.Again[id] = true
			}
		}
		if p.Anew = false; p.Look == "" {
			p.Look = "anew" // and not settled, for goneKept says something else
		}
		return nil
	})
}

func anyOurs(st *boxState) bool {
	for _, x := range st.Things {
		if ours(x.Kind) {
			return true
		}
	}
	return false
}

// sharesOnline is whether something of the people of a web app is online, or is
// to be.
func sharesOnline(root string) bool {
	app, err := onlineApp(root)
	if app == "" || err != nil {
		return false
	}
	p, err := loadPeople(root, app)
	return err == nil && (p.On || len(p.Things) > 0)
}

// wroteMeanwhile is what was written here into a record while somebody else
// changed it, and who that was. There is nothing in Mine where nobody did.
func wroteMeanwhile(root, id string) (meanwhile, error) {
	app, err := onlineApp(root)
	if app == "" || err != nil {
		return meanwhile{}, err
	}
	p, err := loadPeople(root, app)
	if err != nil {
		return meanwhile{}, err
	}
	return p.Meanwhile[id], nil
}
