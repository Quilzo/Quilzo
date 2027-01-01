// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// What the screens ask about people, lists and boards online, and what their
// buttons do.

// whyHidden are the reasons for not showing something, by their numbers from 1.
// Whoever wrote it reads the one that was chosen, in the page's language.
var whyHidden = []string{"It hurts or threatens somebody", "It says something about a person who did not agree to it",
	"It sells something", "It has nothing to do with this page", "It may be against the law"}

// Screen gives the card "Join", and what waits for the person.
func (peoplePart) Screen(root string, o *admin.OnlineParts) {
	s := peopleScreen{root}
	o.Join.Switches = append(o.Join.Switches, admin.Switch{Key: "people", Label: "Let people join", Now: s.now, Set: s.set})
	o.Join.Door, o.Join.SetDoor, o.Join.People = s.door, s.setDoor, s.people
	o.Join.Invite, o.Join.Again, o.Join.Block, o.Join.Erase = s.invite, s.again, s.block, s.erase
	o.Join.Reads, o.Join.Right = s.reads, s.right
	o.Join.Lost, o.Join.PutBack = s.lost, s.putBack
	o.Waiting = append(o.Waiting, admin.WaitingFor{List: s.waiting, Do: s.press})
}

type peopleScreen struct{ root string }

// kept is what is remembered, and the mark of the web app, "" for one that has
// no letterbox yet.
func (s peopleScreen) kept() (*peopleKept, string, error) {
	app, err := onlineApp(s.root)
	if err != nil {
		return nil, "", err
	}
	p, err := loadPeople(s.root, app)
	return p, app, err
}

// change writes something down, and who did it.
func (s peopleScreen) change(action string, by admin.Actor, detail map[string]string, change func(p *peopleKept) error) error {
	app, err := onlineApp(s.root)
	if err != nil {
		return err
	}
	if app == "" {
		return errNoLetterbox
	}
	if err := changePeople(s.root, app, change); err != nil || action == "" {
		return err
	}
	return recordE(s.root, sessionCaller(by).auditRecord(action, "/account", audit.Success, detail))
}

// mode is the setting site.members.
func (s peopleScreen) mode() (string, error) {
	cfg, err := loadConfig(s.root)
	if err != nil {
		return "", err
	}
	return membersMode(cfg), nil
}

func (s peopleScreen) setMode(mode string, by admin.Actor) error {
	cfg, err := loadConfig(s.root)
	if err != nil || membersMode(cfg) == mode {
		return err
	}
	if err := cfg.Set("site.members", mode, "who may join online", by.Name); err != nil {
		return err
	}
	if err := saveConfig(s.root, cfg); err != nil {
		return err
	}
	return recordE(s.root, sessionCaller(by).auditRecord("site.members", "/", audit.Success, map[string]string{"mode": mode}))
}

// sends has the letterbox hear of a change, and says whether it did. What could
// not go now goes by itself with the next look.
func (s peopleScreen) sends(ctx context.Context) bool {
	_, err := fetchLetters(ctx, s.root)
	return err == nil
}

// goesOnline ends a sentence about something that was done.
func goesOnline(done string, there bool) string {
	if there {
		return done + " It is so online too."
	}
	return done + " It goes online as soon as there is a connection."
}

func (s peopleScreen) now() (admin.SwitchNow, error) {
	n := admin.SwitchNow{Costs: "Free"}
	p, app, err := s.kept()
	if err != nil {
		return n, err
	}
	mode, err := s.mode()
	if err != nil {
		return n, err
	}
	widened, err := s.widened(p)
	if err != nil {
		return n, err
	}
	if app == "" {
		n.First, n.At = "Put your web app online first.", "/online"
		return n, nil
	}
	if n.On = p.On && mode != "off"; !n.On {
		if widened {
			n.First = "Look at who can read what, and press That is right."
		}
		return n, nil
	}
	k, err := loadPages(s.root)
	if err != nil {
		return n, err
	}
	st, err := loadBox(s.root, app)
	if err != nil {
		return n, err
	}
	n.There = k.Box.With.Parts && st.Offer.Sum != ""
	people, full := 0, p.fullList()
	for _, x := range p.Things {
		if x.Kind == kindMember {
			people++
		}
	}
	switch {
	case st.Lost+p.Lost > 0:
		n.Says = "The people and lists are no longer online."
	case widened:
		n.Says = "A rule shows more than before. People see it once you press That is right."
	case people >= peopleMost:
		n.Says = fmt.Sprintf("It is full: %d people is the most.", peopleMost)
	case full != "":
		n.Says = full
	default:
		n.Says = count(people, "person") + " joined."
		if people != 1 {
			n.Says = fmt.Sprintf("%d people joined.", people)
		}
	}
	return n, nil
}

// fullList is what is said of the fullest list, "" while each has room: from
// four fifths on, for then somebody can still do something about it.
func (p *peopleKept) fullList() string {
	has := map[string]int{}
	for _, x := range p.Things {
		if x.Kind == kindRecord {
			has[x.Shelf]++
		}
	}
	said, most := "", 0.8
	for _, name := range slices.Sorted(maps.Keys(p.Agreed)) {
		s := p.Agreed[name]
		if s.Most < 1 || float64(has[name])/float64(s.Most) < most {
			continue
		}
		if most = float64(has[name]) / float64(s.Most); most >= 1 {
			said = fmt.Sprintf("The list %s is full. Nobody can add to it until you put the old ones away.", s.Title)
		} else {
			said = fmt.Sprintf("The list %s is nearly full. Put the old ones away.", s.Title)
		}
	}
	return said
}

func (s peopleScreen) set(ctx context.Context, on bool, by admin.Actor) (string, error) {
	p, app, err := s.kept()
	if err != nil {
		return "", err
	}
	if app == "" {
		return "", errNoLetterbox
	}
	if !on {
		if err := s.change("people.off", by, nil, func(p *peopleKept) error { p.On = false; return nil }); err != nil {
			return "", err
		}
		return goesOnline("Nobody can join or sign in any more. Nothing was deleted.", s.sends(ctx)), nil
	}
	widened, err := s.widened(p)
	if err != nil {
		return "", err
	}
	if widened {
		return "", errors.New("look first at who can read what, and press That is right")
	}
	mode, err := s.mode()
	if err != nil {
		return "", err
	}
	if mode == "off" {
		if err := s.setMode("invite", by); err != nil {
			return "", err
		}
	}
	if err := s.change("people.on", by, nil, func(p *peopleKept) error { p.On = true; return nil }); err != nil {
		return "", err
	}
	said := map[string]string{joinAny: "Anybody can join.", joinNone: "Those who have an account can sign in."}[first(p.join(mode))]
	return goesOnline(cmp.Or(said, "People you invite can join."), s.sends(ctx)), nil
}

func first(who string, _ bool) string { return who }

func (s peopleScreen) door() (string, bool, error) {
	p, _, err := s.kept()
	if err != nil {
		return "", false, err
	}
	mode, err := s.mode()
	who, on := p.join(mode)
	if !on {
		who = joinAsked
	}
	return who, p.Children, err
}

func (s peopleScreen) setDoor(door string, children bool, by admin.Actor) error {
	mode := "invite"
	switch {
	case door == joinAny && children:
		return errors.New("a web app for children has no open door. Invite them, or their parents")
	case door == joinAny:
		mode = "open"
	case door != joinAsked && door != joinNone:
		return errors.New("choose who may join: anybody, only people you invite, or nobody new")
	}
	if now, err := s.mode(); err != nil {
		return err
	} else if now != "off" { // accounts go on with their switch
		if err := s.setMode(mode, by); err != nil {
			return err
		}
	} else if door == joinAny {
		return errors.New("let people join first, and then open the door")
	}
	return s.change("people.door", by, map[string]string{"door": door, "children": fmt.Sprint(children)}, func(p *peopleKept) error {
		p.Closed, p.Children = door == joinNone, children
		return nil
	})
}

func (s peopleScreen) people() ([]admin.Person, error) {
	p, _, err := s.kept()
	if err != nil {
		return nil, err
	}
	h, err := openPeople(s.root)
	if err != nil {
		return nil, err
	}
	all, _, err := h.things()
	if err != nil {
		return nil, err
	}
	has := map[string]int{}
	for _, x := range all {
		has[x.Who]++
	}
	// Those that can be read are shown where another cannot.
	list, err := h.members.List()
	out := make([]admin.Person, 0, len(list))
	for _, m := range list {
		out = append(out, admin.Person{ID: m.ID, Name: m.Name, Roles: m.Roles, Since: m.Created, Blocked: m.Disabled, Alone: p.Alone[m.ID], Has: has[m.ID]})
	}
	return out, err
}

// joinLink is the address where a code is used, "" while no page is online.
func joinLink(root, code string) (string, error) {
	k, err := loadPages(root)
	if err != nil || k.live() == nil {
		return "", err
	}
	return strings.TrimSuffix(k.Site, "/") + "/join#" + strings.ReplaceAll(code, "-", ""), nil
}

var errNoSite = errors.New("put your web app online first: the link leads there")

func (s peopleScreen) invite(ctx context.Context, roles []string, most int, by admin.Actor) (string, error) {
	p, _, err := s.kept()
	if err != nil {
		return "", err
	}
	switch door, _, err := s.door(); {
	case err != nil:
		return "", err
	case !p.On:
		return "", errors.New("let people join first")
	case door == joinNone:
		return "", errors.New("nobody new may join. Change that first")
	}
	if at, err := joinLink(s.root, ""); err != nil || at == "" {
		return "", errors.Join(err, errNoSite)
	}
	store, err := openMembers(s.root)
	if err != nil {
		return "", err
	}
	code, inv, err := store.NewInviteFor(by.Name, "", most, roles)
	if err != nil {
		return "", err
	}
	if err := recordE(s.root, sessionCaller(by).auditRecord("member.invited", "/account", audit.Success, map[string]string{"member": inv.Hash[:12]})); err != nil {
		return "", err
	}
	// A link that does not work yet is not given out.
	if err := codeGoes(ctx, s.root, inv.Hash); err != nil {
		return "", errors.Join(fmt.Errorf("the invitation did not go online, so it is taken back: %w", err), store.RevokeInvite(inv.Hash))
	}
	return joinLink(s.root, code)
}

// codeGoes has a code go to the letterbox now.
func codeGoes(ctx context.Context, root, hash string) error {
	if _, err := fetchLetters(ctx, root); err != nil {
		return err
	}
	app, err := onlineApp(root)
	if err != nil {
		return err
	}
	p, err := loadPeople(root, app)
	if err == nil && !p.has(hash) {
		err = errors.New("the letterbox did not take it. Try again in a minute")
	}
	return err
}

// again makes a link that opens one account with a new device. The old ones,
// and every code of it, end with the order.
func (s peopleScreen) again(ctx context.Context, id string, by admin.Actor) (string, error) {
	root := s.root
	app, err := onlineApp(root)
	if err != nil {
		return "", err
	}
	if at, err := joinLink(root, ""); err != nil || at == "" || app == "" {
		return "", errors.Join(err, errNoSite)
	}
	store, err := openMembers(root)
	if err != nil {
		return "", err
	}
	if _, err := store.Get(id); err != nil {
		return "", err
	}
	code, hash, err := member.NewCode()
	if err != nil {
		return "", err
	}
	if err := changePeople(root, app, func(p *peopleKept) error {
		if _, there := p.Things[id]; !there {
			return errors.New("this account is not online yet")
		}
		p.Codes = append(p.Codes, onlineCode{Hash: hash, Kind: codeAgain, Who: id, Until: time.Now().Add(member.InviteLife).UTC()})
		return nil
	}); err != nil {
		return "", err
	}
	if err := codeGoes(ctx, root, hash); err != nil {
		return "", errors.Join(fmt.Errorf("the link did not go online, so nothing was changed: %w", err), changePeople(root, app, func(p *peopleKept) error {
			p.Codes = slices.DeleteFunc(p.Codes, func(c onlineCode) bool { return c.Hash == hash && !c.Sent })
			return nil
		}))
	}
	if err := recordE(root, sessionCaller(by).auditRecord("member.let-in-again", "/account", audit.Success, map[string]string{"member": id})); err != nil {
		return "", err
	}
	return joinLink(root, code)
}

func (s peopleScreen) block(ctx context.Context, id string, off bool, by admin.Actor) error {
	store, err := openMembers(s.root)
	if err != nil {
		return err
	}
	if err := blockMember(s.root, store, id, off); err != nil {
		return err
	}
	action := "member.enabled"
	if off {
		action = "member.disabled"
	}
	if err := recordE(s.root, sessionCaller(by).auditRecord(action, "/account", audit.Success, map[string]string{"member": id})); err != nil {
		return err
	}
	if !s.sends(ctx) {
		return errors.New("done on this computer. Online it is so once there is a connection: until then nothing has changed for them")
	}
	return nil
}

func (s peopleScreen) erase(ctx context.Context, id string, by admin.Actor) error {
	store, err := openMembers(s.root)
	if err != nil {
		return err
	}
	if err := removeMember(s.root, store, id, func(id string) error {
		return recordE(s.root, sessionCaller(by).auditRecord("member.removed", "/account", audit.Success, map[string]string{"member": id}))
	}); err != nil {
		return err
	}
	if !s.sends(ctx) {
		return errors.New("erased on this computer. Online it goes once there is a connection")
	}
	return nil
}

// shelves are the rules as they are now, by name.
func (s peopleScreen) shelves(p *peopleKept) (map[string]letterbox.Shelf, error) {
	mode, err := s.mode()
	if err != nil {
		return nil, err
	}
	who, _ := p.join(mode)
	return shelvesHere(s.root, who == joinAny || p.Children)
}

// widened is whether a rule shows more than the person agreed to.
func (s peopleScreen) widened(p *peopleKept) (bool, error) {
	now, err := s.shelves(p)
	for name, x := range now {
		if len(x.Wider(p.Agreed[name])) > 0 {
			return true, err
		}
	}
	return false, err
}

func (s peopleScreen) reads() (rows []admin.ReadBy, widened bool, err error) {
	p, _, err := s.kept()
	if err != nil {
		return nil, false, err
	}
	now, err := s.shelves(p)
	if err != nil {
		return nil, false, err
	}
	set, err := memberdata.Load(s.root)
	if err != nil {
		return nil, false, err
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		x := now[name]
		c, _ := set.Get(name)
		for _, f := range x.Fields {
			if c == nil && f.N == board.OnlinePage {
				continue // that is the page it stands on
			}
			row := admin.ReadBy{List: x.Title, Field: "What people write"}
			if c != nil {
				fl, _ := c.Field(f.N)
				row.Field = fl.Label
			}
			for _, who := range slices.Sorted(maps.Keys(x.See)) {
				if !slices.Contains(x.See[who], f.N) {
					continue
				}
				role, isRole := strings.CutPrefix(who, memberdata.Role+":")
				switch {
				case isRole:
					row.Roles = append(row.Roles, role)
				case who == memberdata.Owner:
					row.Owner = true
				case who == memberdata.Member:
					row.Members = true
				case who == memberdata.OnlineVisitor:
					row.Everybody = true
				}
			}
			rows = append(rows, row)
		}
	}
	widened, err = s.widened(p)
	return rows, widened, err
}

func (s peopleScreen) right(by admin.Actor) error {
	return s.change("people.rules-agreed", by, nil, func(p *peopleKept) error {
		now, err := s.shelves(p)
		if err == nil {
			p.Agreed = now
		}
		return err
	})
}

func (s peopleScreen) lost() (int, time.Time, error) {
	p, app, err := s.kept()
	if err != nil || app == "" {
		return 0, time.Time{}, err
	}
	st, err := loadBox(s.root, app)
	if err != nil || st.Lost+p.Lost == 0 {
		return 0, time.Time{}, err
	}
	n := 0
	for id, x := range p.Things {
		if _, there := st.Things[id]; !there && x.Kind != kindTotal {
			n++
		}
	}
	return n, p.Came, nil
}

// putBack has what is here go into a letterbox that has none of it. Passkeys
// were only ever there, so everybody needs a link.
func (s peopleScreen) putBack(ctx context.Context, by admin.Actor) error {
	_, app, err := s.kept()
	if err != nil {
		return err
	}
	g, err := loadGone(app)
	if err != nil {
		return err
	}
	st, err := loadBox(s.root, app)
	if err != nil {
		return err
	}
	if err := s.change("people.put-back", by, nil, func(p *peopleKept) error {
		h, err := openPeople(s.root)
		if err != nil {
			return err
		}
		t := &peopleTaker{root: s.root, app: app, h: h, p: p, g: g}
		if err := h.applyGone(g, t.away); err != nil {
			return err
		}
		for id, x := range p.Things {
			if _, there := st.Things[id]; there {
				continue
			}
			if delete(p.Things, id); x.Kind == kindMember && !g.erased(id, "") {
				p.Alone[id] = true
			}
		}
		p.Lost, p.Anew, p.Again, p.No, p.Self = 0, false, map[string]bool{}, map[string]notTaken{}, st.Self
		p.Codes, p.Look = nil, g.Look
		return nil
	}); err != nil {
		return err
	}
	if err := changeBox(s.root, app, nil, func(st *boxState) { st.Lost = 0 }); err != nil {
		return err
	}
	_, err = fetchLetters(ctx, s.root)
	return err
}

// The kinds of thing that wait, as they stand before the number of one.
const (
	waitsPost      = "post"
	waitsRecord    = "record"
	waitsMeanwhile = "changed"
)

// waiting are the posts and records that nobody but their writer sees yet, and
// what the person wrote while somebody else changed the same.
func (s peopleScreen) waiting() ([]admin.Waiting, error) {
	p, _, err := s.kept()
	if err != nil {
		return nil, err
	}
	h, err := openPeople(s.root)
	if err != nil {
		return nil, err
	}
	yes, no := admin.Press{Do: "show", Label: "Show"}, admin.Press{Do: "hide", Label: "Hide", Words: true, Of: whyHidden}
	var out []admin.Waiting
	for _, x := range h.posts.Held() {
		if _, looked := p.Hidden[x.ID]; !looked {
			out = append(out, admin.Waiting{ID: waitsPost + ":" + x.ID, Kind: waitsPost, Who: x.Name, Text: x.Body, About: "On your page " + x.Thread,
				Look: "/boards", At: x.Created, Yes: yes, No: no})
		}
	}
	for i := range h.set.Collections {
		c := &h.set.Collections[i]
		if len(c.Others()) == 0 {
			continue
		}
		recs, _, _, err := h.recs.Look(c.Name)
		if err != nil {
			return nil, err
		}
		for _, r := range recs {
			if _, looked := p.Hidden[r.ID]; r.Held && !looked {
				out = append(out, admin.Waiting{ID: waitsRecord + ":" + c.Name + ":" + r.ID, Kind: waitsRecord, Who: h.called(r.Owner),
					Text: saysAll(c, r.Values), About: "In your list " + c.Title, Look: "/member-records/in/" + c.Name, At: r.Updated, Yes: yes, No: no})
			}
		}
	}
	for id, x := range p.Meanwhile {
		c, ok := h.set.Get(x.Shelf)
		if !ok {
			continue
		}
		out = append(out, admin.Waiting{ID: waitsMeanwhile + ":" + id, Kind: waitsMeanwhile, Who: x.By, Text: saysAll(c, x.Mine),
			About: changedMeanwhile(x.By) + " It is in your list " + c.Title, Look: "/member-records/in/" + c.Name, At: x.At,
			Yes: admin.Press{Do: "mine", Label: "Put mine in its place"}, No: admin.Press{Do: "theirs", Label: "Leave it as it is"}})
	}
	slices.SortStableFunc(out, func(a, b admin.Waiting) int { return a.At.Compare(b.At) })
	return out, nil
}

// called is the name of an account.
func (h *peopleHere) called(id string) string {
	m, err := h.members.Get(id)
	if err != nil {
		return ""
	}
	return m.Name
}

// saysAll are answers with their questions, a line each.
func saysAll(c *memberdata.Collection, values map[string]string) string {
	var out []string
	for _, f := range c.Fields {
		if says, ok := values[f.Name]; ok {
			out = append(out, f.Label+": "+says)
		}
	}
	return strings.Join(out, "\n")
}

// press is one of the buttons of what waits.
func (s peopleScreen) press(ctx context.Context, id, do, words string, by admin.Actor) (string, error) {
	kind, id, _ := strings.Cut(id, ":")
	caller := sessionCaller(by)
	var err error
	switch {
	case do == "hide" && (kind == waitsPost || kind == waitsRecord):
		why := slices.Index(whyHidden, words) + 1
		if why == 0 {
			return "", errors.New("choose a reason. Whoever wrote it reads it")
		}
		_, last, found := strings.Cut(id, ":")
		if !found {
			last = id
		}
		if err := s.change("people.hidden", by, map[string]string{"id": last, "why": fmt.Sprint(why)}, func(p *peopleKept) error {
			p.Hidden[last] = notShown{Why: why}
			return nil
		}); err != nil {
			return "", err
		}
		return goesOnline("It stays hidden, and whoever wrote it reads why.", s.sends(ctx)), nil
	case do == "show" && kind == waitsPost:
		var posts *board.Store
		if posts, err = openPosts(s.root); err == nil {
			err = posts.Approve(id)
		}
		if err == nil {
			err = recordE(s.root, caller.auditRecord("board.post-approved", "/", audit.Success, map[string]string{"board": id}))
		}
	case do == "show" && kind == waitsRecord:
		list, rec, _ := strings.Cut(id, ":")
		_, err = letMembersRecord(s.root, list, rec, true, caller)
	case kind == waitsMeanwhile && (do == "mine" || do == "theirs"):
		p, _, kerr := s.kept()
		x, ok := p.Meanwhile[id]
		if kerr != nil || !ok {
			return "", errors.Join(kerr, errors.New("this was answered already"))
		}
		if do == "mine" {
			if _, _, err := decideMembersRecord(s.root, x.Shelf, id, memberdata.Sent{Values: x.Mine}, caller); err != nil {
				return "", err
			}
		}
		if err := s.change("", by, nil, func(p *peopleKept) error { delete(p.Meanwhile, id); return nil }); err != nil {
			return "", err
		}
		if do == "theirs" {
			return "It stays as it is.", nil
		}
		return goesOnline("What you wrote is in its place.", s.sends(ctx)), nil
	default:
		return "", errors.New("there is no such button")
	}
	if err != nil {
		return "", err
	}
	return goesOnline("It is shown.", s.sends(ctx)), nil
}
