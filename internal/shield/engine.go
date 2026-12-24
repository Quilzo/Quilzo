// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package shield

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/clientip"
)

// Signal is something a server saw, raised as it saw it.
type Signal struct {
	Name string
	// Source is the requester's address, as the edge decided it
	// (internal/clientip). It is turned into a handle, a network or a
	// provider here and is never stored.
	Source string
	// Handle stands in for Source when the address is not known, as in a
	// dry run over the audit log, which holds only handles.
	Handle string
	// Provider stands in for the address's provider when the address is
	// not known: the audit log records the provider's number beside the
	// handle, which is not personal data.
	Provider uint32
	// Subject is the chatbot, form, agent or address the signal is about;
	// for form spam, "booking:SERVICE" or "newsletter:signup" when it is
	// not a form (subjectFeature).
	Subject string
	At      time.Time
	// Unverified says the source's address cannot be trusted enough to
	// block it: it came forwarded by a proxy nobody named, or by one only
	// assumed to be a proxy because it is on this machine
	// (clientip.Client.Unverified). It is counted, and a person is told; it
	// is not blocked or slowed.
	Unverified bool
	// Where is the surface it came from, Admin or Site, when known.
	Where string
	// By is who raised it, as a network's handle, for a trigger that counts
	// one subject's signals by how many different places sent them.
	By string
}

// Response is what a playbook did, or would have done, about a signal.
type Response struct {
	At       time.Time `json:"at"`
	Playbook string    `json:"playbook"`
	Stage    int       `json:"stage"`
	// Mode is act; watch; held (every playbook is held to watching); or
	// limited (the playbook reached its hourly limit, did nothing, and is
	// quiet for the rest of the hour: about everything, or, when what it
	// reached is the count of sources it may never block, about those).
	Mode string   `json:"mode"`
	Key  string   `json:"key"`
	Did  []string `json:"did"`
	// Applied are the protections it put in force.
	Applied []string `json:"applied,omitempty"`
	// Tell marks a response a person must hear about even though its
	// playbook did not say so: a step the guardrails stopped, or the hourly
	// limit reached.
	Tell bool `json:"tell,omitempty"`
}

// Engine runs playbooks against signals as they arrive.
type Engine struct {
	Root  string
	Guard *Guard
	// Playbooks are the playbooks in force, read on each signal.
	Playbooks func() []Playbook
	// Notify and OpenCase are the two steps that reach people.
	Notify   func(r Response, s Signal)
	OpenCase func(r Response, s Signal)
	// Record writes to the audit log.
	Record func(action string, detail map[string]string)
	// CanLockdown reports whether some administrator could still sign in
	// during a lockdown, with a passkey or single sign-on. A lockdown nobody
	// can get past is not applied by a playbook; nil means it cannot be
	// told, which is the same.
	CanLockdown func() bool
	Now         func() time.Time

	mu     sync.Mutex
	counts map[string][]hit
	stages map[string][]mark
	// sim are the stages watching and held playbooks would have reached:
	// what they say they would have done escalates as it would have, and
	// never counts toward what an acting one does.
	sim    map[string][]mark
	quiet  map[string]time.Time
	hourly map[string][]time.Time
	// spared is hourly for the responses that could put nothing in force,
	// their source being one the shield never blocks (cross).
	spared map[string][]time.Time
	touch  map[string]time.Time
}

type hit struct {
	at      time.Time
	subject string
}

// mark is a stage a key reached, and what it applied: a person lifting one
// of those protections early takes the stage back, so the next crossing
// does not escalate past a decision that was wrong.
type mark struct {
	at  time.Time
	ids []string
}

// Cooldown is how long a key is not counted after a stage fires for it.
// Every process counts on its own and a block reaches the others within a
// second, so without it one burst could run two stages at once.
const Cooldown = 5 * time.Minute

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) state(now time.Time) *State {
	if e.Guard == nil {
		return &State{}
	}
	return e.Guard.state(now)
}

func addrOf(s Signal) netip.Addr {
	if s.Source == "" {
		return netip.Addr{}
	}
	a, _ := clientip.Parse(s.Source)
	return a
}

// keyOf is what a trigger counts by, for this signal: a source's handle, a
// provider's number, a subject, or everything.
func (e *Engine) keyOf(per string, s Signal, addr netip.Addr) (string, bool) {
	switch per {
	case "source":
		h := s.Handle
		if h == "" && addr.IsValid() && e.Guard != nil {
			h = e.Guard.Handle(clientip.Source(addr))
		}
		return h, h != ""
	case "provider":
		n := s.Provider
		if n == 0 && addr.IsValid() && e.Guard != nil && e.Guard.ASN != nil {
			n, _ = e.Guard.ASN(addr)
		}
		if n == 0 {
			return "", false
		}
		return "asn:" + strconv.FormatUint(uint64(n), 10), true
	case "subject":
		return s.Subject, s.Subject != ""
	case "any":
		return "*", true
	}
	return "", false
}

func prune(ts []time.Time, since time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if t.After(since) {
			out = append(out, t)
		}
	}
	return out
}

func pruneHits(hs []hit, since time.Time) []hit {
	out := hs[:0]
	for _, h := range hs {
		if h.at.After(since) {
			out = append(out, h)
		}
	}
	return out
}

func distinct(hs []hit) int {
	seen := map[string]bool{}
	for _, h := range hs {
		seen[h.subject] = true
	}
	return len(seen)
}

// maxKeys bounds what the engine remembers, so signals from a great many
// sources cannot grow it without limit. Past it, the keys touched longest
// ago are forgotten first, down to nine tenths; one actor rotating sources
// forgets its own oldest keys, not everybody's escalation.
const maxKeys = 50000

func (e *Engine) sweep() {
	if len(e.touch) <= maxKeys {
		return
	}
	type kt struct {
		k string
		t time.Time
	}
	all := make([]kt, 0, len(e.touch))
	for k, t := range e.touch {
		all = append(all, kt{k, t})
	}
	// Keys that only count are what a flood of sources makes cheaply, so
	// they go first, oldest first; a key carrying a stage somebody earned
	// goes only when there is nothing else left to forget.
	sort.Slice(all, func(i, j int) bool {
		mi, mj := len(e.stages[all[i].k]) > 0, len(e.stages[all[j].k]) > 0
		if mi != mj {
			return !mi
		}
		return all[i].t.Before(all[j].t)
	})
	for _, x := range all[:len(all)-maxKeys*9/10] {
		delete(e.counts, x.k)
		delete(e.stages, x.k)
		delete(e.sim, x.k)
		delete(e.quiet, x.k)
		delete(e.touch, x.k)
	}
}

type crossing struct {
	pb    Playbook
	key   string
	ck    string
	addr  netip.Addr
	stage int
	mode  string
	// spared says the response was counted with those that could put
	// nothing in force (spared), so a limit reached is that count's.
	spared bool
}

// spared reports a stage that can put nothing in force for this signal:
// all it does besides telling somebody is block or slow the source, and
// the source is one no playbook blocks or slows (step): this machine, a
// trusted network, or an address that cannot be trusted enough to act on
// (Signal.Unverified).
func spared(stage Stage, st *State, addr netip.Addr, s Signal) bool {
	if !s.Unverified && !(addr.IsValid() && trusted(st, addr)) {
		return false
	}
	blocks := false
	for _, step := range stage.Do {
		switch {
		case strings.HasPrefix(step.Action, "block-") || strings.HasPrefix(step.Action, "slow-"):
			blocks = true
		case step.Action != "notify" && step.Action != "open-case":
			return false
		}
	}
	return blocks
}

// liftedEarly reports whether a person ended any of these protections
// before their time: a decision that the stage was wrong.
func liftedEarly(st *State, ids []string) bool {
	for _, id := range ids {
		for _, list := range [][]Protection{st.Protections, st.Ended} {
			for _, p := range list {
				if p.ID == id && !p.Lifted.IsZero() && p.ReplacedBy == "" {
					return true
				}
			}
		}
	}
	return false
}

// cross counts a signal against every playbook and returns the ones whose
// trigger it met, with the stage each has reached.
func (e *Engine) cross(pbs []Playbook, s Signal, now time.Time, st *State) []crossing {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.counts == nil {
		e.counts, e.stages, e.hourly = map[string][]hit{}, map[string][]mark{}, map[string][]time.Time{}
		e.spared = map[string][]time.Time{}
		e.sim = map[string][]mark{}
		e.quiet, e.touch = map[string]time.Time{}, map[string]time.Time{}
	}
	e.sweep()
	addr := addrOf(s)
	var due []crossing
	for _, pb := range pbs {
		if pb.Mode == "off" || pb.On.Signal != s.Name {
			continue
		}
		key, ok := e.keyOf(pb.On.Per, s, addr)
		if !ok {
			continue
		}
		ck := pb.Name + "|" + key
		e.touch[ck] = s.At
		if q, ok := e.quiet[ck]; ok {
			if s.At.Before(q) {
				continue
			}
			delete(e.quiet, ck)
		}
		// What is counted as different: the subject for a source's trigger
		// (three different admin addresses), who sent it for a subject's
		// (five different networks reporting one violation).
		what := s.Subject
		if pb.On.Per == "subject" {
			what = s.By
		}
		hs := append(pruneHits(e.counts[ck], s.At.Add(-time.Duration(pb.On.Within))), hit{s.At, what})
		if len(hs) > pb.On.Count*4+16 {
			hs = hs[len(hs)-(pb.On.Count*4+16):]
		}
		e.counts[ck] = hs
		n := len(hs)
		if pb.On.Distinct {
			n = distinct(hs)
		}
		if n < pb.On.Count {
			continue
		}
		delete(e.counts, ck) // the next stage needs the count again
		acting := pb.Mode == "act" && st.Watching == nil
		book := e.stages
		if !acting {
			book = e.sim
		}
		var marks []mark
		for _, m := range book[ck] {
			if m.at.After(s.At.Add(-Escalate)) && !liftedEarly(st, m.ids) {
				marks = append(marks, m)
			}
		}
		book[ck] = marks
		stage := min(len(marks), len(pb.Stages)-1)
		// The hourly limit, watching or acting: past it, the playbook says
		// so once and is then quiet until the hour has moved on, so a flood
		// blocks nobody more and writes nothing more.
		//
		// A response that can put nothing in force, its source being one
		// the shield never blocks, has a count of its own to the same
		// limit. In one count, thirty-one such sources used the limit up
		// with "did not block or slow", and being one takes no more than
		// a forwarding header on the request, which makes its address one
		// the shield does not act on alone (Signal.Unverified); the
		// playbook then blocked nobody for the rest of the hour, the real
		// source included. Apart, they are still said only so often, and
		// what the playbook may do is kept for the sources it can do it
		// to.
		limit := pb.PerHour
		if limit == 0 {
			limit = DefaultPerHour
		}
		hour, idle := e.hourly, spared(pb.Stages[stage], st, addr, s)
		if idle {
			hour = e.spared
		}
		hour[pb.Name] = prune(hour[pb.Name], now.Add(-time.Hour))
		used := len(hour[pb.Name])
		if used > limit {
			continue
		}
		hour[pb.Name] = append(hour[pb.Name], now)
		mode := pb.Mode
		switch {
		case used == limit:
			mode = "limited"
		case mode == "act" && st.Watching != nil:
			mode = "held"
		}
		// Rest at least the trigger's own window: a count-one trigger on
		// something that keeps happening (a spent budget, a refused route)
		// would otherwise go round its stages every five minutes.
		e.quiet[ck] = s.At.Add(max(Cooldown, time.Duration(pb.On.Within)))
		due = append(due, crossing{pb, key, ck, addr, stage, mode, idle})
	}
	return due
}

// Wake ends the rest that every playbook this signal meets takes after
// acting on what it is about, so the signal is counted when it is next
// observed. It is for a caller that raises the same thing on a timer and
// knows what the playbook applied will end before it comes round again:
// the self-check finds an exploited flaw every hour, and turning its
// feature off lasts a day at most (MaxAuto), as long as the playbook's
// rest. Left resting, the feature came back on when the day ran out and
// stayed on until the run after. Woken first, a flaw still there meets a
// new protection with its own start, and the rest of the stage's steps,
// telling the security contact among them, run again with it. Nothing is
// renewed behind the playbook's back: what it does still depends on its
// mode, a hold and every guardrail, as on any signal.
func (e *Engine) Wake(s Signal) {
	if e == nil || e.Playbooks == nil {
		return
	}
	pbs := e.Playbooks()
	addr := addrOf(s)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, pb := range pbs {
		if pb.On.Signal != s.Name {
			continue
		}
		if key, ok := e.keyOf(pb.On.Per, s, addr); ok {
			delete(e.quiet, pb.Name+"|"+key)
		}
	}
}

// Observe runs every playbook a signal meets. It is called on the request
// that raised the signal, so a block is in force before the next one.
func (e *Engine) Observe(s Signal) []Response {
	if e == nil || e.Playbooks == nil {
		return nil
	}
	now := e.now()
	if s.At.IsZero() {
		s.At = now
	}
	st := e.state(now)
	var out []Response
	for _, d := range e.cross(e.Playbooks(), s, now, st) {
		r := e.respond(d, s, now, st)
		// A stage is remembered only when it acted, with what it applied,
		// so a person lifting that can take it back. Watching, being held
		// or reaching the hourly limit applies nothing and moves nothing on:
		// otherwise the first real action after a hold would be the last
		// stage.
		e.mu.Lock()
		switch d.mode {
		case "act":
			e.stages[d.ck] = append(e.stages[d.ck], mark{at: s.At, ids: r.Applied})
		case "watch", "held":
			e.sim[d.ck] = append(e.sim[d.ck], mark{at: s.At})
		}
		e.mu.Unlock()
		// A hold stops the shield acting while somebody works out why it
		// did, and its notify steps still tell the security contact. They
		// used to be held too, so a decoy touched during a hold blocked
		// nobody and reached nobody: an intruder holding the playbooks first
		// would have gone unheard. Telling a person changes nothing about
		// who gets in; everything else a held playbook would do waits.
		told := false
		for _, step := range d.pb.Stages[d.stage].Do {
			switch {
			case step.Action == "notify" && e.Notify != nil && (d.mode == "act" || d.mode == "held"):
				e.Notify(r, s)
				told = true
			case step.Action == "open-case" && e.OpenCase != nil && d.mode == "act":
				e.OpenCase(r, s)
			}
		}
		if r.Tell && !told && e.Notify != nil {
			e.Notify(r, s)
		}
		if e.Record != nil {
			action := "shield.responded"
			if d.mode != "act" {
				action = "shield.would-respond"
			}
			e.Record(action, map[string]string{"playbook": d.pb.Name, "stage": strconv.Itoa(r.Stage),
				"signal": s.Name, "mode": d.mode, "did": strings.Join(r.Did, "; ")})
		}
		err := Change(e.Root, now, func(st *State) error {
			st.Responses = append(st.Responses, r)
			if len(st.Responses) > maxKept {
				st.Responses = st.Responses[len(st.Responses)-maxKept:]
			}
			return nil
		})
		if err != nil && e.Record != nil {
			e.Record("shield.unrecorded", map[string]string{"playbook": d.pb.Name, "error": err.Error()})
		}
		if e.Guard != nil {
			e.Guard.Refresh()
		}
		out = append(out, r)
	}
	return out
}

func (e *Engine) respond(d crossing, s Signal, now time.Time, st *State) Response {
	r := Response{At: now, Playbook: d.pb.Name, Stage: d.stage + 1, Mode: d.mode, Key: d.key}
	if d.mode == "limited" {
		r.Tell = true
	}
	for _, step := range d.pb.Stages[d.stage].Do {
		did, id, tell := e.step(d.pb, d.stage, step, d.mode, d.key, d.addr, s, now, st)
		r.Did = append(r.Did, did)
		if id != "" {
			r.Applied = append(r.Applied, id)
		}
		r.Tell = r.Tell || tell
	}
	if d.mode == "limited" && d.spared {
		// No step says so for it: each stopped at the source before it
		// came to the limit.
		r.Did = append(r.Did, "says no more this hour about sources it may not block or slow, having "+
			"reached its hourly limit of those; it still acts on the others")
	}
	return r
}

// step does one step, or says what it would do; it returns what it did in
// words, the protection it applied, and whether a person must be told.
func (e *Engine) step(pb Playbook, stage int, step Step, mode, key string, addr netip.Addr, s Signal, now time.Time, st *State) (string, string, bool) {
	p := Protection{Auto: true, By: "playbook:" + pb.Name, Playbook: pb.Name, Stage: stage + 1,
		Reason: fmt.Sprintf("%s (stage %d)", pb.Title, stage+1),
		At:     now, Until: now.Add(time.Duration(step.For)), Where: step.Where}
	note := ""
	if strings.HasPrefix(step.Action, "block-") || strings.HasPrefix(step.Action, "slow-") {
		if addr.IsValid() && trusted(st, addr) {
			return "did not block or slow: the source is this machine or on a trusted network", "", false
		}
		if s.Unverified {
			return "did not block or slow: its address came through a proxy that is not named in network.trusted_proxies, so it may be everybody's", "", true
		}
		// Never lock out somebody who runs this place: a source an
		// administrator signed in from strongly keeps the admin.
		if p.Where != Site && e.vouched(st, addr, s, now) {
			if p.Where == Admin {
				return "did not block the admin: an administrator signed in from here with a passkey or single sign-on in the last 30 days", "", true
			}
			p.Where = Site
			note = " (not the admin: an administrator signed in from here with a passkey or single sign-on in the last 30 days)"
		}
	}
	switch step.Action {
	case "block-source":
		handle := key
		if pb.On.Per != "source" {
			handle = s.Handle
			if handle == "" && addr.IsValid() && e.Guard != nil {
				handle = e.Guard.Handle(clientip.Source(addr))
			}
		}
		if handle == "" {
			return "could not block the source: its address is not known", "", false
		}
		p.Kind, p.Target = Block, "source:"+handle
	case "slow-source":
		handle := key
		if pb.On.Per != "source" {
			handle = s.Handle
			if handle == "" && addr.IsValid() && e.Guard != nil {
				handle = e.Guard.Handle(clientip.Source(addr))
			}
		}
		if handle == "" {
			return "could not slow the source: its address is not known", "", false
		}
		p.Kind, p.Target = Slow, "source:"+handle
	case "block-network":
		if !addr.IsValid() {
			if mode != "act" {
				return "would have blocked the source's network", "", false
			}
			return "could not block the network: the address is not known", "", false
		}
		bits := 24
		if addr.Is6() {
			bits = 48
		}
		pfx, _ := addr.Prefix(bits)
		p.Kind, p.Target = Block, "net:"+pfx.String()
	case "block-provider":
		n := s.Provider
		if n == 0 && addr.IsValid() && e.Guard != nil && e.Guard.ASN != nil {
			n, _ = e.Guard.ASN(addr)
		}
		if n == 0 {
			return "could not block the provider: it is not known", "", false
		}
		p.Kind, p.Target = Block, "asn:"+strconv.FormatUint(uint64(n), 10)
	case "shield-feature":
		target := step.Feature
		if target == "subject" {
			target = subjectFeature(s)
		}
		p.Kind, p.Target, p.Level = Feature, target, step.Level
	case "lockdown":
		p.Kind = Lockdown
		if mode == "act" && (e.CanLockdown == nil || !e.CanLockdown()) {
			return "did not lock the admin down: no administrator has a passkey or single sign-on to get past it", "", true
		}
	case "freeze":
		p.Kind = Freeze
	case "pause-agent":
		name, isAgent := strings.CutPrefix(s.Subject, "agent:")
		if s.Name == "agent-hijacked" {
			name, isAgent = s.Subject, true
		}
		if !isAgent {
			return "nothing to pause: " + s.Subject + " is not an agent", "", false
		}
		p.Kind, p.Target = Agent, name
	case "cut-route":
		p.Kind, p.Target = Route, s.Subject
	case "notify":
		switch mode {
		case "act":
			return "told the security contact", "", false
		case "held":
			return "told the security contact; a hold stops the shield acting, not telling", "", false
		}
		return "would have told the security contact", "", false
	case "open-case":
		if mode != "act" {
			return "would have opened a case", "", false
		}
		return "opened a case", "", false
	default:
		return "nothing: " + step.Action + " is not an action", "", false
	}
	what := describe(p) + note
	switch mode {
	case "act":
	case "limited":
		return "would have " + what + ", but the playbook reached its hourly limit", "", false
	case "held":
		return "would have " + what + ", but every playbook is being held to watching", "", false
	default:
		return "would have " + what, "", false
	}
	applied, _, err := Apply(e.Root, p, now)
	if err != nil {
		return "did not " + what + ": " + err.Error(), "", true
	}
	return what, applied.ID, note != ""
}

// subjectFeature is the feature a signal's subject names, for a playbook
// that turns down what a signal is about: the chatbot, the form, or a
// feature by its own name.
//
// Form spam is said by everything that refuses spam as a form does, and
// four of those are not forms. They name themselves "booking:SERVICE",
// "newsletter:signup", "my:COLLECTION" and "app:COLLECTION", with a colon no
// form's name can have. Every such subject used to be made a form's: a flood at the
// newsletter turned off form:newsletter, which closes a form called
// newsletter if there is one and leaves the sign-up open, and a flood at a
// booking named form:booking:SERVICE, which is not a name, so nothing was
// turned off at all.
func subjectFeature(s Signal) string {
	switch s.Name {
	case "chatbot-injection":
		return "chatbot:" + s.Subject
	case "form-spam":
		if kind, _, ok := strings.Cut(s.Subject, ":"); ok {
			switch kind {
			case "booking":
				// Bookings are one feature: no switch turns one service off.
				return "bookings"
			case "newsletter":
				return "newsletter"
			case "my", "app":
				// What an app's people keep, sent at /my/COLLECTION or from
				// one of its pages: one feature too.
				return "member-records"
			}
		}
		return "form:" + s.Subject
	}
	return s.Subject // a feature by its own name
}

// vouched reports whether the signal's source signed in strongly lately.
func (e *Engine) vouched(st *State, addr netip.Addr, s Signal, now time.Time) bool {
	var hs []string
	if addr.IsValid() && e.Guard != nil {
		hs = e.Guard.Handles(addr)
	}
	if s.Handle != "" {
		hs = append(hs, s.Handle)
	}
	return st.IsVouched(hs, now)
}

// describe is a protection in words, for a history.
func describe(p Protection) string {
	until := "until " + p.Until.UTC().Format("2 Jan 15:04 UTC")
	if !p.At.IsZero() {
		until = "for " + roughly(p.Until.Sub(p.At))
	}
	switch p.Kind {
	case Block:
		kind, value, _ := strings.Cut(p.Target, ":")
		what := map[string]string{"source": "the source", "net": "the network " + value, "asn": "provider AS" + value}[kind]
		return fmt.Sprintf("blocked %s on %s %s", what, map[string]string{Admin: "the admin", Site: "the site", All: "the admin and the site"}[p.Where], until)
	case Slow:
		kind, value, _ := strings.Cut(p.Target, ":")
		what := map[string]string{"source": "the source", "net": "the network " + value, "asn": "provider AS" + value}[kind]
		return fmt.Sprintf("slowed %s on %s %s", what, map[string]string{Admin: "the admin", Site: "the site", All: "the admin and the site"}[p.Where], until)
	case Feature:
		if p.Level == Limited {
			return fmt.Sprintf("limited %s to quoting pages %s", p.Target, until)
		}
		if id, ok := strings.CutPrefix(p.Target, "upload:"); ok {
			return fmt.Sprintf("quarantined the upload %s %s", id[:min(12, len(id))], until)
		}
		return fmt.Sprintf("turned off %s %s", p.Target, until)
	case Lockdown:
		return "locked the admin to passkeys and single sign-on " + until
	case Freeze:
		return "froze publishing " + until
	case Agent:
		return "paused the agent " + p.Target + " " + until
	case Route:
		return "cut the model route " + p.Target + " " + until
	case Token:
		if strings.HasPrefix(p.Target, "gr_") {
			return "suspended the app connection " + p.Target + " and its tokens " + until
		}
		return "suspended the token " + p.Target + " and its sessions " + until
	}
	return p.Kind
}

// roughly is how long a protection lasted, for its history: "an hour",
// "4 hours", "1 minute". A step may last as little as a minute, and the
// history of one said "for 1 minutes".
func roughly(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		if d == time.Hour {
			return "an hour"
		}
		return strconv.Itoa(int(d/time.Hour)) + " hours"
	case d >= time.Minute:
		if m := int(d.Round(time.Minute) / time.Minute); m != 1 {
			return strconv.Itoa(m) + " minutes"
		}
		return "1 minute"
	}
	return d.Round(time.Second).String()
}

// inWords is one of the shield's limits as a person says it: "a day", "a
// week", "3 days", and below a day as a history says a span (roughly).
// The refusals that name a limit printed Go's own rendering, "ends within
// 168h0m0s", which is exact and is not English.
func inWords(d time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case d == day:
		return "a day"
	case d == 7*day:
		return "a week"
	case d > day && d%day == 0:
		return strconv.Itoa(int(d/day)) + " days"
	}
	return roughly(d)
}

// Describe is a protection in words.
func Describe(p Protection) string { return describe(p) }

// DryRun is what a playbook would have done over a run of past signals, in
// order: nothing is applied, and nothing is written. A source the playbook
// would have blocked sends nothing more while it would have been blocked,
// as it could not have; and an early lift, which only a person makes, is
// not imagined.
func DryRun(pb Playbook, signals []Signal) []Response {
	signals = append([]Signal(nil), signals...)
	sort.SliceStable(signals, func(i, j int) bool { return signals[i].At.Before(signals[j].At) })
	pb.Mode = "watch"
	e := &Engine{}
	st := &State{}
	blocked := map[string]time.Time{}
	var out []Response
	for _, s := range signals {
		if until, ok := blocked[s.Handle]; ok && s.Handle != "" && s.At.Before(until) {
			continue
		}
		for _, d := range e.cross([]Playbook{pb}, s, s.At, st) {
			r := e.respond(d, s, s.At, st)
			e.sim[d.ck] = append(e.sim[d.ck], mark{at: s.At})
			for _, step := range pb.Stages[d.stage].Do {
				// Only a block that would have been applied, on the surface the
				// signal came from, stops what that source sends next.
				covers := step.Where == All || s.Where == "" || step.Where == s.Where
				if step.Action == "block-source" && s.Handle != "" && covers && d.mode != "limited" {
					if u := s.At.Add(time.Duration(step.For)); u.After(blocked[s.Handle]) {
						blocked[s.Handle] = u
					}
				}
			}
			out = append(out, r)
		}
	}
	return out
}
