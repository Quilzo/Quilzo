// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/schedule"
	"github.com/quilzo/quilzo/internal/site"
)

// Running a site: where the work is, when it goes out, and who is holding it.
//
// Three capabilities that were only ever on the command line, on one screen
// because they are one question. "Can I publish this now" is answered by all
// three at once — whether staging has it, whether something is already
// scheduled for later, and whether somebody else is mid-edit — and answering
// it used to mean three commands in a terminal the person doing the editing
// does not have open.

// Publishing gives the admin the deployment pipeline.
type Publishing struct {
	// Envs is the configured environment set and how to change it.
	Envs     func() (*site.Envs, error)
	SaveEnvs func(*site.Envs) error
	// Schedule is work queued for later, and UpdateSchedule changes it
	// under the lock the command line and the server's own timer take, so
	// an entry added here while the timer fires one is not lost when the
	// two write the file.
	Schedule       func() (*schedule.Schedule, error)
	UpdateSchedule func(func(*schedule.Schedule) error) error
	// InServer says whether this server publishes scheduled entries itself
	// (schedule.in_server), so the screen can say who will.
	InServer func() bool
	// CannotPublish says why this server's scheduler may not publish, and
	// is empty when it may: it fires as the identity the server was started
	// with, and one started without a token that may publish fires nothing.
	CannotPublish func() string
}

// envView is one environment as the screen shows it.
type envView struct {
	site.Behind
	// Next names where this one promotes to, so the button can say it rather
	// than making somebody work out the order from the list.
	Next string
}

func (s *Server) handlePublishing(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Publishing == nil {
		s.unwired(w, r, p, "Publishing", "environments and scheduling")
		return
	}

	envs, err := s.Publishing.Envs()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	behind, err := site.Status(s.Store, envs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sorted := envs.Sorted()
	views := make([]envView, 0, len(behind))
	for i, b := range behind {
		v := envView{Behind: b}
		if i+1 < len(sorted) {
			v.Next = sorted[i+1].Name
		}
		views = append(views, v)
	}

	draft := s.Store.GetRef(site.RefDraft)

	// What is queued, and whether it still describes the draft anybody has
	// looked at. A stale entry is the failure mode of scheduled publishing and
	// it is invisible unless it is drawn.
	var pending []schedule.Staleness
	var fired []firedView
	if s.Publishing.Schedule != nil {
		if sch, err := s.Publishing.Schedule(); err == nil {
			pending = sch.Check(draft, time.Now())
			fired = recentlyFired(sch, time.Now())
		}
	}
	inServer := s.Publishing.InServer != nil && s.Publishing.InServer()
	cannot := ""
	if inServer {
		cannot = s.scheduleCannotPublish()
	}

	var held []collab.Lock
	if s.Locks != nil {
		if locks, err := s.Locks(); err == nil {
			held = locks.Active(time.Now())
			sort.Slice(held, func(i, j int) bool { return held[i].Page < held[j].Page })
		}
	}

	s.render(w, r, "publishing.html", map[string]any{
		"Nav": "publishing", "Title": "Publishing", "Principal": p,
		"Envs": views, "Draft": shortHash(draft), "Pending": pending,
		"Fired": fired, "InServer": inServer, "CannotPublish": cannot,
		"Locks": held, "Now": time.Now().Unix(),
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"CanPromote": s.Policy.Evaluate(p.Name, auth.ActPublish, "/").Allowed,
		"CanEdit":    s.Policy.Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
	})
}

// handlePromote moves one environment's ref to what another holds.
//
// Nothing is copied. The environment being promoted to serves the same objects
// the one before it served, which is what makes "it was checked in staging" an
// exact statement rather than a hopeful one.
func (s *Server) handlePromote(w http.ResponseWriter, r *http.Request) {
	p, ok := s.publishWriter(w, r, auth.ActPublish)
	if !ok {
		return
	}
	envs, err := s.Publishing.Envs()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	from, to := r.FormValue("from"), r.FormValue("to")
	// Skipping an environment is possible and has to be asked for by name. A
	// pipeline that can silently skip staging is one that eventually does, in
	// a hurry, at the worst moment — so the checkbox exists and its state is
	// recorded.
	skip := r.FormValue("skip") != ""

	if s.Frozen != nil {
		if ferr := s.Frozen(); ferr != nil {
			s.auditPub(p, "env.promote", "/", map[string]string{
				"from": from, "to": to, "outcome": "denied", "reason": ferr.Error()})
			s.pubRedirect(w, r, "", ferr.Error())
			return
		}
	}
	plan, err := site.PlanPromotion(s.Store, envs, from, to, skip)
	if err == nil && plan.IntoProduction() {
		s.promoteByPublishing(w, r, p, plan, skip)
		return
	}
	var prom site.Promotion
	if err == nil {
		prom, err = site.Promote(s.Store, envs, from, to, skip)
	}
	if err != nil {
		s.auditPub(p, "env.promote", "/", map[string]string{
			"from": from, "to": to, "outcome": "denied", "reason": err.Error()})
		s.pubRedirect(w, r, "", err.Error())
		return
	}
	detail := map[string]string{"from": prom.From, "to": prom.To,
		"commit": shortHash(prom.Commit), "was": shortHash(prom.Previous)}
	if skip {
		detail["skipped"] = "an environment was bypassed deliberately"
	}
	s.auditPub(p, "env.promote", "/", detail)

	if prom.Identical {
		s.pubRedirect(w, r, fmt.Sprintf("%s already held %s; nothing moved",
			prom.To, shortHash(prom.Commit)), "")
		return
	}
	s.pubRedirect(w, r, fmt.Sprintf(
		"%s → %s, %s. The same objects, not a copy.",
		prom.From, prom.To, countOf(len(prom.Changes), "change", "changes")), "")
}

// promoteByPublishing makes a promotion into production as Review →
// Publish makes a publish, on the commit the promotion would move: every
// check, with the reason given here waiving what a reason waives there,
// then the live ref, the record and the webhooks. It used to move the live
// ref with none of them, so a draft Publish refused went live from this
// screen, straight from the draft or by way of staging, and nobody
// listening was told.
func (s *Server) promoteByPublishing(w http.ResponseWriter, r *http.Request, p principal,
	plan site.PromotionPlan, skip bool) {

	detail := map[string]string{"from": plan.From, "to": plan.To.Name,
		"commit": shortHash(plan.Commit), "was": shortHash(s.Store.GetRef(site.RefLive))}
	if skip {
		detail["skipped"] = "an environment was bypassed deliberately"
	}
	if plan.To.Ref != site.RefLive {
		msg := fmt.Sprintf("%s is served from the ref %q, and publishing moves %q.",
			plan.To.Name, plan.To.Ref, site.RefLive)
		s.auditPub(p, "env.promote", "/", map[string]string{
			"from": plan.From, "to": plan.To.Name, "outcome": "denied", "reason": msg})
		s.pubRedirect(w, r, "", msg)
		return
	}
	// What production already holds moves nothing, so nothing is published
	// and no check about publishing applies. Put through the checks anyway,
	// promoting staging again after it had gone live was refused on
	// whatever the version already live would fail today.
	if s.Store.GetRef(site.RefLive) == plan.Commit {
		s.auditPub(p, "env.promote", "/", detail)
		s.pubRedirect(w, r, fmt.Sprintf("%s already held %s; nothing moved",
			plan.To.Name, shortHash(plan.Commit)), "")
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	// The design as the checks find it, so the promotion records that one.
	checked := s.designDigest()
	waived, refusal := s.publishChecks(p, plan.Commit, reason)
	if refusal != nil {
		s.auditPub(p, "env.promote", "/", map[string]string{
			"from": plan.From, "to": plan.To.Name, "outcome": "denied",
			"reason": "a check publishing makes"})
		s.showRefusal(w, r, refusal, map[string]any{"From": plan.From, "To": plan.To.Name, "Skip": skip})
		return
	}
	// The design the checks rendered through goes live with the pages, as
	// it does with the Publish button: the public site takes only the
	// design a publish recorded.
	designChanged, undoDesign, derr := s.publishDesign(checked)
	if derr != nil {
		s.auditPub(p, "env.promote", "/", map[string]string{
			"from": plan.From, "to": plan.To.Name, "outcome": "denied", "reason": derr.Error()})
		s.pubRedirect(w, r, "", derr.Error())
		return
	}
	pub, err := site.Publish(s.Store, plan.Commit)
	if err != nil {
		undoDesign()
		s.auditPub(p, "env.promote", "/", map[string]string{
			"from": plan.From, "to": plan.To.Name, "outcome": "denied", "reason": err.Error()})
		s.pubRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "env.promote", "/", detail)
	if pub.Previous == pub.Published {
		s.pubRedirect(w, r, fmt.Sprintf("%s already held %s; nothing moved",
			plan.To.Name, shortHash(plan.Commit)), "")
		return
	}
	s.recordPublishedDesign(p, pub, waived, reason, designChanged)
	s.pubRedirect(w, r, fmt.Sprintf(
		"%s → %s, %s, published. The same objects, not a copy.",
		plan.From, plan.To.Name, countOf(len(pub.Changes), "change", "changes")), "")
}

// handleEnvSave adds an environment.
func (s *Server) handleEnvSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.publishWriter(w, r, auth.ActPublish)
	if !ok {
		return
	}
	envs, err := s.Publishing.Envs()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	before := strings.TrimSpace(r.FormValue("before"))

	order := 50
	if before != "" {
		target, found := envs.Lookup(before)
		if !found {
			s.pubRedirect(w, r, "", "there is no environment called "+before)
			return
		}
		low := 0
		if prev, has := envs.Previous(target.Name); has {
			low = prev.Order
		}
		// Midway between, so several can be inserted without renumbering.
		order = (low + target.Order) / 2
		if order == low || order == target.Order {
			s.pubRedirect(w, r, "", fmt.Sprintf(
				"there is no room between %s and %s for another environment; "+
					"the orders have to be renumbered by hand", before, target.Name))
			return
		}
	}
	envs.Environments = append(envs.Environments, site.Env{
		Name: name, Ref: "env-" + name, Order: order,
		Description: strings.TrimSpace(r.FormValue("description")),
	})
	if err := s.Publishing.SaveEnvs(envs); err != nil {
		s.pubRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "env.add", "/", map[string]string{"environment": name})
	s.pubRedirect(w, r, "added "+name, "")
}

// handleEnvRemove takes an environment out of the sequence.
//
// The ref is deliberately left alone. Removing the environment removes a name
// from a list; deleting the ref would discard the record of what it was
// serving, which is exactly the thing somebody asks about afterwards.
func (s *Server) handleEnvRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.publishWriter(w, r, auth.ActPublish)
	if !ok {
		return
	}
	envs, err := s.Publishing.Envs()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := r.FormValue("name")
	target, found := envs.Lookup(name)
	if !found {
		s.pubRedirect(w, r, "", "there is no environment called "+name)
		return
	}
	if target.Production {
		s.pubRedirect(w, r, "", target.Name+" is production; removing it would "+
			"leave nothing serving the public")
		return
	}
	kept := envs.Environments[:0]
	for _, e := range envs.Environments {
		if e.Name != target.Name {
			kept = append(kept, e)
		}
	}
	envs.Environments = kept
	if err := s.Publishing.SaveEnvs(envs); err != nil {
		s.pubRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "env.remove", "/", map[string]string{"environment": name})
	s.pubRedirect(w, r, "removed "+name+". Its ref is left in place, so what it "+
		"was serving is still recoverable.", "")
}

// recentlyFired is what scheduled publishing did in the last thirty days,
// newest first, at most ten: whether each went out, and if not, why.
//
// Without it an entry vanished from the screen when it fired, and somebody
// whose launch was refused — a gate failed, or they could no longer
// publish — had nowhere to find out.
// firedView is an entry that fired, and whether it was refused.
type firedView struct {
	schedule.Entry
	Refused bool
}

func recentlyFired(sch *schedule.Schedule, now time.Time) []firedView {
	var out []firedView
	since := now.Add(-30 * 24 * time.Hour).Unix()
	for _, e := range sch.Entries {
		if !e.Done {
			continue
		}
		when := e.FiredAt
		if when == 0 {
			when = e.At
		}
		if when >= since {
			out = append(out, firedView{Entry: e, Refused: strings.HasPrefix(e.Result, "refused")})
		}
	}
	sort.Slice(out, func(i, j int) bool { return firedAt(out[i].Entry) > firedAt(out[j].Entry) })
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func firedAt(e schedule.Entry) int64 {
	if e.FiredAt != 0 {
		return e.FiredAt
	}
	return e.At
}

// handleScheduleAdd queues the current draft for later.
func (s *Server) handleScheduleAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.publishWriter(w, r, auth.ActPublish)
	if !ok {
		return
	}
	if s.Publishing.Schedule == nil {
		s.pubRedirect(w, r, "", "scheduling is not wired up in this build")
		return
	}
	draft := s.Store.GetRef(site.RefDraft)
	if draft == "" {
		s.pubRedirect(w, r, "", "there is no draft to schedule")
		return
	}
	when, err := schedule.ParseWhen(strings.TrimSpace(r.FormValue("when")), time.Now())
	if err != nil {
		s.pubRedirect(w, r, "", err.Error())
		return
	}
	note := strings.TrimSpace(r.FormValue("note"))
	// The reason to publish pages with no provenance, as Review → Publish
	// takes one, applied as that waiver when it fires (Entry.UnmarkedReason).
	reason := strings.TrimSpace(r.FormValue("reason"))
	// Signed in, so verified: the publish goes out on this person's
	// authority when it fires, checked again then.
	who := schedule.Who{Name: p.Name, Kind: "human", Verified: true}
	if err := schedule.QueueWaiving(s.Publishing.UpdateSchedule, draft, when, who, note, reason, time.Now()); err != nil {
		var refused *schedule.Refused
		if errors.As(err, &refused) {
			s.pubRedirect(w, r, "", refused.Error())
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "schedule.add", "/", schedule.DetailWaiving(draft, when, note, p.Name, reason))
	if s.Told != nil {
		go s.Told("scheduled", draft, nil)
	}
	// Scheduled, and said plainly what will stop it, rather than promised:
	// the person who scheduled a launch found out it had not happened from
	// the page saying "pending" after its time, or from a refusal there.
	at := when.UTC().Format("15:04 on 2 Jan 2006")
	if s.Publishing.InServer != nil && s.Publishing.InServer() {
		if why := s.scheduleCannotPublish(); why != "" {
			s.pubRedirect(w, r, "", fmt.Sprintf(
				"%s is scheduled for %s, and this server cannot publish it then: %s. "+
					"Start quilzo serve with a token that may publish, or run quilzo "+
					"schedule run with one.",
				shortHash(draft), at, why))
			return
		}
	}
	// The one gate every page saved here fails, since a page saved in the
	// browser has no provenance record, asked now as it will be then.
	if unmarked, uerr := s.unmarkedPages(draft); uerr == nil && len(unmarked) > 0 && reason == "" {
		s.pubRedirect(w, r, "", fmt.Sprintf(
			"%s is scheduled for %s, and %s no provenance, so at that time it "+
				"is refused: %s. Say who or what wrote each on Provenance, or "+
				"cancel this and schedule it with a reason to publish them anyway.",
			shortHash(draft), at, countOf(len(unmarked), "page has", "pages have"),
			strings.Join(unmarked, ", ")))
		return
	}
	s.pubRedirect(w, r, fmt.Sprintf(
		"%s will publish at %s. Every gate runs then, against the content as it "+
			"stands, not now.",
		shortHash(draft), when.UTC().Format("15:04 on 2 Jan 2006")), "")
}

// scheduleCannotPublish is why this server's scheduler may not publish, or
// the empty string when it may or nobody wired the question.
func (s *Server) scheduleCannotPublish() string {
	if s.Publishing == nil || s.Publishing.CannotPublish == nil {
		return ""
	}
	return s.Publishing.CannotPublish()
}

func (s *Server) handleScheduleCancel(w http.ResponseWriter, r *http.Request) {
	p, ok := s.publishWriter(w, r, auth.ActPublish)
	if !ok {
		return
	}
	if s.Publishing.Schedule == nil {
		s.pubRedirect(w, r, "", "scheduling is not wired up in this build")
		return
	}
	commit := r.FormValue("commit")
	if err := schedule.Withdraw(s.Publishing.UpdateSchedule, commit); err != nil {
		if errors.Is(err, schedule.ErrNothingPending) {
			s.pubRedirect(w, r, "", "nothing pending matches "+shortHash(commit))
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "schedule.cancel", "/", schedule.CancelDetail(commit, p.Name))
	s.pubRedirect(w, r, "cancelled", "")
}

// handleLockRelease takes somebody else's claim off a page.
//
// Allowed, and recorded. A lock here is advisory — it never prevented the write
// — so refusing to release it would only mean the claim outlives the person who
// made it, which is the state locks are supposed to prevent rather than cause.
func (s *Server) handleLockRelease(w http.ResponseWriter, r *http.Request) {
	// publishWriterScoped rather than publishWriter: promoting and scheduling
	// act on the whole site and ask about "/", and this acts on one page and
	// asks about it below, once the form has been read.
	p, ok := s.publishWriterScoped(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	if s.ChangeLocks == nil {
		s.pubRedirect(w, r, "", "locks are not wired up in this build")
		return
	}
	page, holder := r.FormValue("page"), r.FormValue("holder")
	// Releasing somebody else's claim is deliberate, per the comment above.
	// Doing it to a page you are not allowed to edit is not: an advisory lock
	// is a message to colleagues, and taking one off is an edit to that
	// message.
	if !s.canPage(w, r, p, auth.ActEditDraft, page) {
		return
	}
	freed := false
	if err := s.ChangeLocks(func(locks *collab.Locks) error {
		freed = locks.Release(page, holder, time.Now())
		return released(freed)
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !freed {
		s.pubRedirect(w, r, "", "nobody is holding "+page)
		return
	}
	s.auditPub(p, "lock.release", "/"+page,
		map[string]string{"held_by": holder})
	s.pubRedirect(w, r, "released "+page, "")
}

// released is a change to the claims that took one off, or nothing to write.
func released(some bool) error {
	if some {
		return nil
	}
	return atomicfile.ErrUnchanged
}

// publishWriterScoped is publishWriter for a handler that acts on one page and
// checks that page itself once it has the name.
func (s *Server) publishWriterScoped(w http.ResponseWriter, r *http.Request,
	act auth.Action) (principal, bool) {

	return s.publishPreamble(w, r, act, true)
}

func (s *Server) publishWriter(w http.ResponseWriter, r *http.Request,
	act auth.Action) (principal, bool) {

	return s.publishPreamble(w, r, act, false)
}

func (s *Server) publishPreamble(w http.ResponseWriter, r *http.Request,
	act auth.Action, scoped bool) (principal, bool) {

	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	if scoped {
		if !s.canAnywhere(w, r, p, act) {
			return principal{}, false
		}
	} else if !s.can(w, r, p, act, "/") {
		return principal{}, false
	}
	if s.Publishing == nil {
		s.unwired(w, r, p, "Publishing", "environments and scheduling")
		return principal{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return principal{}, false
	}
	return p, true
}

func (s *Server) auditPub(p principal, action, resource string,
	detail map[string]string) {

	if s.Audit == nil {
		return
	}
	if detail == nil {
		detail = map[string]string{}
	}
	detail["by"] = p.Name
	s.Audit(action, resource, detail)
}

func (s *Server) pubRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/publishing"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}
