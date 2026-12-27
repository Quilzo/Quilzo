// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/site"
)

// `quilzo eval jobs`: the assistant is given building jobs an owner might
// type, one after another, each on a site of its own that is thrown away,
// and what it left is judged by code (internal/evals/jobs.go).
//
// It is the assistant itself that is measured, by the same conversation the
// Assistant screen has: its tools, its checks, the spending limits of this
// installation and the stronger model it may ask. Nothing of this
// installation's site is read or changed; only its models are used.

// jobModels are the models the jobs are done with.
type jobModels struct {
	Model    func(person string) (assist.Model, error)
	Stronger func(person string, than assist.Model) assist.Model
}

// jobOwner is who asks, on the sites the jobs are done on.
var jobOwner = admin.Actor{Name: "owner", Role: auth.RoleAdmin, Scope: "/"}

// jobSites makes the two sites a job starts from under dir, the shop and an
// empty one, each a store and its design.
func jobSites(root, dir string) error {
	for _, empty := range []bool{false, true} {
		at := jobStart(dir, empty)
		store := filepath.Join(at, "store")
		if _, err := makeStore(store); err != nil {
			return err
		}
		if _, err := updatePolicy(store, func(p *auth.Policy) error {
			return p.Grant(auth.Binding{Principal: jobOwner.Name, Role: auth.RoleAdmin, Resource: "/"})
		}); err != nil {
			return err
		}
		// Drawn with this installation's browser, when it has one.
		if path, _, err := browserPath(root); err == nil {
			cfg, err := loadConfig(store)
			if err != nil {
				return err
			}
			if err := cfg.Set("browser.path", path, "to draw the pages of a building job", jobOwner.Name); err != nil {
				return err
			}
			if err := saveConfig(store, cfg); err != nil {
				return err
			}
		}
		templates := filepath.Join(at, "templates")
		if err := os.MkdirAll(templates, 0o700); err != nil {
			return err
		}
		// The layouts a new site has.
		if _, err := installStarter(templates, "sections"); err != nil {
			return err
		}
		if empty {
			continue
		}
		featureDesignDir = templates
		p, body, err := readFeatureBytes(store, evals.Shop, "")
		if err != nil {
			return fmt.Errorf("the site the jobs start from: %w", err)
		}
		if _, err := requestFeature(store, p, body, sessionCaller(jobOwner), false, false, nil); err != nil {
			return fmt.Errorf("the site the jobs start from: %w", err)
		}
	}
	return nil
}

func jobStart(dir string, empty bool) string {
	if empty {
		return filepath.Join(dir, "empty")
	}
	return filepath.Join(dir, "shop")
}

// jobServer is the admin over a job's site, as much of it as the assistant
// uses.
func jobServer(at string, with jobModels) (*admin.Server, error) {
	store, templates := filepath.Join(at, "store"), filepath.Join(at, "templates")
	s, err := open(store)
	if err != nil {
		return nil, err
	}
	pol, err := loadPolicy(store)
	if err != nil {
		return nil, err
	}
	design, err := loadDesign(templates)
	if err != nil {
		return nil, err
	}
	srv, err := admin.New(s, pol, &auth.TokenStore{}, design.Layouts)
	if err != nil {
		return nil, err
	}
	srv.Listings = &admin.Listings{Load: func() (*listing.Set, error) { return loadListings(store) }}
	srv.Structure = &admin.Structure{Menus: func() (*menu.Set, error) { return loadMenus(store) },
		SaveMenus: func(set *menu.Set) error { return saveMenus(store, set) }}
	srv.DesignSet = adminDesignHooks(templates, newDesignWatch(templates, design, nil))
	srv.Features = featureHooks(store, sessionCaller)
	srv.Assist = assistHooks(store, s, templates)
	srv.Assist.Model, srv.Assist.Stronger = with.Model, with.Stronger
	return srv, nil
}

// doJob does one job on a copy of the site it starts from, under dir, and
// judges it.
func doJob(ctx context.Context, dir string, j evals.Job, with jobModels) (evals.JobResult, error) {
	out := evals.JobResult{Job: j.Name, Asked: j.Asked}
	at, err := os.MkdirTemp(dir, "job-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(at)
	if err := copyForTry(jobStart(dir, j.Empty), at); err != nil {
		return out, err
	}
	featureDesignDir = filepath.Join(at, "templates")
	m, err := with.Model(jobOwner.Name)
	if err != nil {
		return out, err
	}
	with.Model = func(string) (assist.Model, error) { return m, nil }
	srv, err := jobServer(at, with)
	if err != nil {
		return out, err
	}
	// A whole site is written by the site builder, which has a plain one of
	// its own for when a model's cannot be used.
	plain := false
	srv.Features.Site = func(ctx context.Context, b feature.SiteBrief, _ bool, by admin.Actor) (admin.BuiltSite, error) {
		built, err := buildSiteWith(ctx, filepath.Join(at, "store"), b, m, "", sessionCaller(by))
		plain = err == nil && built.Model == ""
		return forAdmin(built, err)
	}
	pages := func() (map[string]any, error) { return pagesOrNone(srv.Store, srv.Store.GetRef(site.RefDraft)) }
	came := evals.Outcome{}
	if came.Before, err = pages(); err != nil {
		return out, err
	}
	began := time.Now()
	if came.Turn, err = srv.TalkOnce(ctx, jobOwner, j.Mode, j.Asked); err != nil {
		return out, err
	}
	if out.Took = time.Since(began); ctx.Err() != nil {
		return out, ctx.Err()
	}
	if came.Turn.State == buildchat.Failed && came.Turn.Asks == 0 {
		return out, fmt.Errorf("the model did not answer: %s", came.Turn.Problem)
	}
	if came.After, err = pages(); err != nil {
		return out, err
	}
	// What waits for the person is judged as it would be.
	for name, body := range came.Turn.Pages {
		if came.After[name] = body; body == nil {
			delete(came.After, name)
		}
	}
	menus, err := srv.Structure.Menus()
	if err != nil {
		return out, err
	}
	if m := came.Turn.Menus; m != nil && !m.Done {
		if menus, err = buildchat.MenusFrom(m.After); err != nil {
			return out, err
		}
	}
	if m, ok := menus.Get("main"); ok {
		came.Menu = *m
	}
	t := came.Turn
	if out.Why = j.Judge(came); plain {
		out.Why = append(out.Why, "what the model wrote could not be used")
	}
	out.Right = len(out.Why) == 0
	out.Model, out.Helper, out.Steps, out.Drawn = t.Model, t.Helper, t.Asks, t.Drawn
	out.TokensIn, out.TokensOut, out.Cost = t.TokensIn, t.TokensOut, t.Cost
	return out, nil
}

// doJobs does the named building jobs, or all of them, telling each as it
// ends.
func doJobs(ctx context.Context, root string, names []string, with jobModels, tell func(evals.JobResult)) ([]evals.JobResult, error) {
	jobs, err := evals.Jobs()
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if !slices.ContainsFunc(jobs, func(j evals.Job) bool { return j.Name == n }) {
			var have []string
			for _, j := range jobs {
				have = append(have, j.Name)
			}
			return nil, errNotFound{fmt.Errorf("there is no building job called %q; there are %s", n, strings.Join(have, ", "))}
		}
	}
	dir, err := os.MkdirTemp("", "quilzo-jobs-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	defer func(was string) { featureDesignDir = was }(featureDesignDir)
	if err := jobSites(root, dir); err != nil {
		return nil, err
	}
	var out []evals.JobResult
	for _, j := range jobs {
		if len(names) > 0 && !slices.Contains(names, j.Name) {
			continue
		}
		res, err := doJob(ctx, dir, j, with)
		if err != nil {
			return out, fmt.Errorf("%s: %w", j.Name, err)
		}
		out = append(out, res)
		tell(res)
	}
	return out, nil
}

func evalJobsCmd(root string, names []string, caller *Caller) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m, err := assistModel(root, caller.Name)
	if err != nil {
		return fmt.Errorf("connect a model first: the jobs are done with it (%w)", err)
	}
	currency := ""
	if gw, _, err := modelGateway(root); err == nil && gw != nil {
		currency = gw.Currency()
	}
	w.Human("Building jobs, each on a site of its own that is thrown away, with %s.\n", printable(assist.ServedBy(m)))
	w.Human("%sYour site is not touched. What the model costs is charged to you as the Assistant is.%s\n", dim, reset)
	if !canSee(root) {
		w.Human("%sThere is no browser here, so no page is measured on a screen (quilzo browser install).%s\n", dim, reset)
	}
	with := jobModels{
		Model: func(string) (assist.Model, error) { return assistModel(root, caller.Name) },
		Stronger: func(_ string, than assist.Model) assist.Model {
			return strongerModel(root, caller.Name, than)
		},
	}
	done, err := doJobs(ctx, root, names, with, func(r evals.JobResult) { printJob(r, currency) })
	if len(done) > 0 {
		sum := jobSum(done)
		if !w.JSON(sum) {
			printJobSum(sum, currency)
		}
		record(root, caller.auditRecord("assist.evaluated", "/assist", audit.Success, map[string]string{
			"model": sum.Jobs[0].Model, "jobs": fmt.Sprint(len(done)), "right": fmt.Sprint(sum.Right), "steps": fmt.Sprint(sum.Steps)}))
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("stopped before every job was done")
	}
	return err
}

// jobTotals is what the jobs came to.
type jobTotals struct {
	Jobs      []evals.JobResult `json:"jobs"`
	Right     int               `json:"right"`
	Steps     int               `json:"steps"`
	TokensIn  int               `json:"tokens_in"`
	TokensOut int               `json:"tokens_out"`
	Cost      gateway.Money     `json:"cost"`
	Took      time.Duration     `json:"took"`
}

func jobSum(done []evals.JobResult) jobTotals {
	t := jobTotals{Jobs: done}
	for _, r := range done {
		if r.Right {
			t.Right++
		}
		t.Steps += r.Steps
		t.TokensIn += r.TokensIn
		t.TokensOut += r.TokensOut
		t.Cost += gateway.Money(r.Cost)
		t.Took += r.Took
	}
	return t
}

func jobCost(c gateway.Money, currency string) string {
	if c == 0 {
		return "no price known"
	}
	return strings.TrimSpace(c.String() + " " + currency)
}

func printJob(r evals.JobResult, currency string) {
	mark := green + "right" + reset
	if !r.Right {
		mark = yellow + "wrong" + reset
	}
	w.Human("%s  %-16s %s\n", mark, r.Job, printable(clip(r.Asked, 90)))
	helped := ""
	if r.Helper != "" {
		helped = ", with help from " + printable(r.Helper)
	}
	w.Human("       %s%s, %d tokens, %s, %s%s%s\n", dim, plural(r.Steps, "step", "steps"), r.TokensIn+r.TokensOut,
		jobCost(gateway.Money(r.Cost), currency), r.Took.Round(100*time.Millisecond), helped, reset)
	for _, why := range r.Why {
		w.Human("       %s\n", printable(clip(onOneLine(why), 300)))
	}
}

func printJobSum(t jobTotals, currency string) {
	w.Human("\n%s%d of %d came out right%s, in %s, %d tokens, %s, %s\n", bold, t.Right, len(t.Jobs), reset,
		plural(t.Steps, "step", "steps"), t.TokensIn+t.TokensOut, jobCost(t.Cost, currency), t.Took.Round(time.Second))
}
