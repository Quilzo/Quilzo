// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/vault"
)

// The assistant's reach into the store: where conversations are kept, what
// it is told about the site, and how a change is tried and written.

// talksDir holds the conversations, one file each.
func talksDir(root string) string { return filepath.Join(root, "talks") }

// talkBox seals a conversation with the store's keys, each to its own id so
// one cannot be put in another's place.
type talkBox struct{ kr *vault.Keyring }

func talkAAD(id string) []byte { return []byte("talk/" + id) }

func (b talkBox) Seal(id string, plain []byte) ([]byte, error) {
	s, err := b.kr.Seal(plain, talkAAD(id))
	if err != nil {
		return nil, err
	}
	return vault.Marshal(s)
}

func (b talkBox) Open(id string, sealed []byte) ([]byte, error) {
	s, err := vault.Unmarshal(sealed)
	if err != nil {
		return nil, err
	}
	return b.kr.Open(s, talkAAD(id))
}

func talkStore(root string) *buildchat.Store {
	return &buildchat.Store{Dir: talksDir(root), Box: func() (buildchat.Box, error) {
		kr, err := frameKeyring(root)
		if err != nil || kr == nil {
			return nil, err
		}
		return talkBox{kr}, nil
	}}
}

// assistHooks is the assistant as the admin runs it.
func assistHooks(root string, s *store.Store, tplDir string) *admin.Assist {
	a := &admin.Assist{
		Model: func(person string) (assist.Model, error) {
			m, err := assistModel(root, person)
			if err != nil {
				// No model configured is not an error condition, it is a
				// configuration. The screen says so and offers nothing rather
				// than offering a box that cannot answer.
				return nil, nil
			}
			return m, nil
		},
		Stronger: func(person string, than assist.Model) assist.Model { return strongerModel(root, person, than) },
		Talks:    talkStore(root),
		Skills:   skillStore(root),
		Facts:    func() buildchat.Facts { return talkFacts(root) },
		Save: func(pages map[string]any, message, author, read string) (string, error) {
			was, err := pagesOrNone(s, read)
			if err != nil {
				return "", err
			}
			// A model proposed it, whoever accepts it: a script only while
			// the site's scripts are on (scriptWrittenByModel).
			if err := proposedScripts(root, was, pages); err != nil {
				return "", err
			}
			// Before the pages, so a blank is never in the draft without the
			// publish check knowing it for one.
			if err := keepTalkBlanks(root, was, pages); err != nil {
				return "", err
			}
			types, err := gateWrite(root, pages)
			if err != nil {
				return "", err
			}
			commit, _, err := site.SaveDraftOver(s, pages, message, author, read)
			if err != nil {
				return "", err
			}
			return commit, types.Keep(nil)
		},
		Record: func(pages []string, model, author string) (map[string]provenance.Record, error) {
			was := map[string]provenance.Record{}
			err := changeProvenance(root, func(idx *provenance.Index) error {
				for _, name := range pages {
					was[name], _ = idx.Get(name)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			return was, recordAssisted(root, s, pages, model, author)
		},
		Unrecord: func(was map[string]provenance.Record) error {
			return changeProvenance(root, func(idx *provenance.Index) error {
				for name, r := range was {
					if r.ContentHash == "" {
						delete(idx.Records, name)
						continue
					}
					idx.Records[name] = r
				}
				return nil
			})
		},
		Check: func(pages map[string]any, open []string) (admin.Tried, error) {
			return trySite(root, s, tplDir, pages, open)
		},
		Prove: func(ctx context.Context, pages map[string]any, open []string, by admin.Actor, model string) (admin.Tried, error) {
			return proveSite(ctx, root, s, tplDir, pages, open, by, model)
		},
		Try: func(pages map[string]any, page string, do []buildchat.Doing, by admin.Actor, model string) (string, error) {
			return usePage(root, s, tplDir, pages, page, do, by, model)
		},
		See: func(ctx context.Context, pages map[string]any, page string, phone bool, part int) (admin.Picture, error) {
			return seePage(ctx, root, s, tplDir, pages, page, phone, part)
		},
		Sees: func() bool { return canSee(root) },
	}
	talkHooks(root, a)
	return a
}

func pagesOrNone(s *store.Store, commit string) (map[string]any, error) {
	if commit == "" {
		return map[string]any{}, nil
	}
	return site.PagesAt(s, commit)
}

// maxTried bounds the pages opened to try one change. A change to more is
// checked by the publish checks on every page and opened on these.
const maxTried = 8

// trySite is what is wrong with a set of pages as a site: every content
// check a publish makes, all of them and not up to the first refusal, and
// the named pages opened as a visitor would open them.
//
// CommitOnto writes the objects and moves no ref, which is what a
// content-addressed store makes cheap: the candidate is a real commit the
// checks can be pointed at, and nothing anybody can reach points at it.
// Teaching every check to read a map of pages instead would be a second
// implementation of each, which is the drift internal/gate exists to stop.
func trySite(root string, s *store.Store, tplDir string, pages map[string]any, open []string) (admin.Tried, error) {
	var out admin.Tried
	cid, err := asCommit(s, pages)
	if err != nil {
		return out, err
	}
	seen := map[buildchat.Finding]bool{}
	add := func(t admin.Trouble) {
		if !seen[t.Finding] {
			seen[t.Finding] = true
			out.Found = append(out.Found, t)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, b := range section.Unfilled(pages[name]) {
			add(admin.Trouble{Finding: buildchat.Finding{Page: name, Blocks: true, Detail: "needs " + b.What + ", which only you can fill in"}})
		}
		for _, m := range section.Marks(pages[name]) {
			add(admin.Trouble{Finding: buildchat.Finding{Page: name, Detail: "shows " + strconv.Quote(m.What) + " as it is written, in " + m.Field + ": a page's words are plain, with no HTML or Markdown"}, Fix: true})
		}
	}
	for _, c := range contentGates(root, s, cid, tplDir) {
		if c.Name == gate.Blanks {
			continue // Said above, for the blanks nothing knows of yet too.
		}
		refused, advice, err := gate.Set{c}.Run()
		if err != nil {
			return out, fmt.Errorf("%s could not be checked: %w", c.Name, err)
		}
		if refused != nil {
			for _, f := range refused.Findings {
				add(admin.Trouble{Finding: buildchat.Finding{Page: f.Page, Detail: f.Detail, Blocks: true}, Fix: true})
			}
		}
		for _, f := range advice {
			add(admin.Trouble{Finding: buildchat.Finding{Page: f.Page, Detail: f.Detail}})
		}
	}

	if len(open) > maxTried {
		open = open[:maxTried]
	}
	for _, t := range unshown(tplDir, pages, open) {
		add(t)
	}
	for _, name := range open {
		v, err := viewSiteAt(root, tplDir, addressOf(name), siteOpts{Commit: cid})
		if err != nil {
			return out, fmt.Errorf("%s could not be opened: %w", name, err)
		}
		out.Opened++
		page, _ := pages[name].(map[string]any)
		// A members' page answers a visitor with the way to sign in, which
		// is that page working.
		if members, _ := page["members_only"].(bool); members {
			continue
		}
		if v.Status/100 != 2 && v.Status/100 != 3 {
			add(admin.Trouble{Finding: buildchat.Finding{Page: name, Blocks: true,
				Detail: strings.TrimSuffix(fmt.Sprintf("does not open: it answers %d %s: %s", v.Status, strings.ToLower(http.StatusText(v.Status)), v.Why), ": ")}, Fix: true})
			continue
		}
		for _, l := range v.Nowhere {
			add(admin.Trouble{Finding: buildchat.Finding{Page: name, Detail: "has a link to " + l.Href + ", where there is nothing"}, Fix: true})
		}
		for _, f := range v.Access {
			if f.Severity == a11y.Blocking {
				add(admin.Trouble{Finding: buildchat.Finding{Page: name, Blocks: true, Detail: f.Detail}, Fix: true})
			}
		}
	}
	return out, nil
}

// unshown finds the pages with parts on them that their layout does not
// draw, which no visitor sees and nothing else says.
func unshown(tplDir string, pages map[string]any, open []string) []admin.Trouble {
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil // Said by the page that cannot be drawn.
	}
	var with []string
	for _, layout := range design.Layouts.Names() {
		if design.Layouts.ShowsSections(map[string]any{"layout": layout}) {
			with = append(with, layout)
		}
	}
	var out []admin.Trouble
	for _, name := range open {
		page, _ := pages[name].(map[string]any)
		if parts, _ := page["sections"].([]any); len(parts) == 0 || design.Layouts.ShowsSections(page) {
			continue
		}
		layout, _, _ := design.Layouts.For(page)
		say := "has sections nobody sees: its layout, " + layout + ", draws none."
		if len(with) > 0 {
			say += " These do: " + strings.Join(with, ", ") + "."
		}
		out = append(out, admin.Trouble{Finding: buildchat.Finding{Page: name, Detail: say}, Fix: true})
	}
	return out
}

// asCommit is pages as a commit no name points at, for a site to be made of.
func asCommit(s *store.Store, pages map[string]any) (string, error) {
	return site.CommitOnto(s, pages, "a change being tried, and not published", "assistant", s.GetRef(site.RefDraft))
}

// addressOf is where a page is on the site.
func addressOf(page string) string {
	if page == "index" {
		page = ""
	}
	return "/" + page
}

// usePage uses a page as a visitor would, on a site with these pages
// (trySiteAt), and says what came of it in words.
func usePage(root string, s *store.Store, tplDir string, pages map[string]any, page string, do []buildchat.Doing,
	by admin.Actor, model string) (string, error) {
	cid, err := asCommit(s, pages)
	if err != nil {
		return "", err
	}
	steps := make([]tryStep, 0, len(do))
	for _, d := range do {
		steps = append(steps, tryStep(d))
	}
	res, err := trySiteAt(root, tplDir, addressOf(page), siteOpts{Commit: cid}, steps, tryBy{Principal: by.Name, Kind: audit.KindAI, Model: model})
	if err != nil {
		return "", err
	}
	return res.words(), nil
}

// words is a try as a model reads it: each step and what it came to, and
// the page it ended on in full.
func (r *tryResult) words() string {
	var b strings.Builder
	at := func(p *tryPage) string {
		out := fmt.Sprintf("%s answered %d", p.Path, p.Status)
		if p.Title != "" {
			out += ", " + strconv.Quote(p.Title)
		}
		if p.Location != "" {
			out += ", and sends the visitor to " + p.Location
		}
		if p.Why != "" {
			out += ": " + p.Why
		}
		if p.Said != "" {
			out += ", and says " + strconv.Quote(p.Said)
		}
		return out
	}
	last := r.Start
	b.WriteString("Opened")
	if r.As != "" {
		b.WriteString(" as " + tryWho(r.As))
	}
	b.WriteString(": " + at(r.Start) + "\n")
	for i, s := range r.Steps {
		fmt.Fprintf(&b, "%d. %s", i+1, s.Did)
		switch {
		case s.Refused != "":
			b.WriteString(": not done, " + s.Refused)
		case s.Page != nil:
			b.WriteString(": " + at(s.Page))
			last = s.Page
		}
		b.WriteString("\n")
	}
	for _, l := range []struct {
		what string
		list []string
	}{{"It would have sent", r.WouldHaveSent}, {"It kept", r.Kept}} {
		if len(l.list) > 0 {
			b.WriteString(l.what + ": " + strings.Join(l.list, "; ") + "\n")
		}
	}
	for _, sc := range last.Scripts {
		b.WriteString("Not run, since a try runs no scripts: " + sc.Does + "\n")
	}
	if last.Outline != "" {
		b.WriteString("\nOn the page now:\n" + last.Outline)
	}
	return b.String()
}

// talkBlanksPath keeps the blanks the assistant left for a person, so the
// publish check and Fill in know [[your opening hours]] for one. Two square
// brackets are not a blank on their own (builderBlanks).
func talkBlanksPath(root string) string { return filepath.Join(talksDir(root), "blanks.json") }

// maxTalkBlanks bounds the list; the oldest give way.
const maxTalkBlanks = 2000

func loadTalkBlanks(root string) ([]string, error) {
	var list []string
	b, err := atomicfile.Read(talkBlanksPath(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func keepTalkBlanks(root string, was, is map[string]any) error {
	var fresh []string
	for _, name := range slices.Sorted(maps.Keys(is)) {
		had := map[string]bool{}
		for _, b := range section.Unfilled(was[name]) {
			had[b.What] = true
		}
		for _, b := range section.Unfilled(is[name]) {
			if !had[b.What] {
				fresh = append(fresh, b.What)
			}
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	return atomicfile.Update(talkBlanksPath(root), func(list *[]string) error {
		have := map[string]bool{}
		for _, w := range *list {
			have[w] = true
		}
		n := len(*list)
		for _, w := range fresh {
			if !have[w] {
				have[w] = true
				*list = append(*list, w)
			}
		}
		if len(*list) == n {
			return atomicfile.ErrUnchanged
		}
		if len(*list) > maxTalkBlanks {
			*list = (*list)[len(*list)-maxTalkBlanks:]
		}
		return nil
	})
}

// appDataForChat is what people keep in an app, by its shape: its fields,
// and who sees and changes them.
func appDataForChat(c *memberdata.Collection) string {
	var fields []string
	for _, f := range c.Fields {
		s := f.Name + " (" + string(f.Kind)
		if len(f.Choices) > 0 {
			s += ": " + strings.Join(f.Choices, ", ")
		} else if f.Formula != "" {
			s += ": " + f.Formula
		} else if f.In != "" {
			s += " of " + f.In
		}
		fields = append(fields, s+")")
	}
	seen := "seen by its writer and the staff"
	if open := c.Shared(false); len(open) > 0 {
		seen = "everybody sees " + strings.Join(open, ", ")
	} else if members := c.Shared(true); len(members) > 0 {
		seen = "people with an account see " + strings.Join(members, ", ")
	}
	for _, r := range c.Rules {
		if role, ok := strings.CutPrefix(r.Who, memberdata.Role+":"); ok {
			seen += "; the role " + role + " may " + r.May + " " + strings.Join(r.Fields, ", ")
		}
	}
	if c.History {
		seen += "; keeps what each said before"
	}
	if c.Offline {
		seen += "; can be added to without a connection"
	}
	if r := c.Remind; r != nil {
		seen += fmt.Sprintf("; reminds people of %s, %d days before", r.On, r.Before)
	}
	if p := c.Places; p != nil {
		seen += fmt.Sprintf("; places: %d", p.Most)
		if p.Of != "" {
			seen += " of " + p.Of
		}
		if len(p.Per) > 0 {
			seen += " per " + strings.Join(p.Per, ", ")
		}
	}
	if totals := c.Totalled(true); len(totals) > 0 {
		seen += "; others see totals of " + strings.Join(totals, ", ")
	}
	return fmt.Sprintf("%s: %s, with %s; %s", c.Name, c.Title, strings.Join(fields, ", "), seen)
}

// talkFacts is what a model is told about the site beside its pages: names
// and shapes, never an answer somebody sent or a record somebody keeps.
// What cannot be read is left out, since it is for the model's help and
// everything it makes is checked against the real thing.
func talkFacts(root string) buildchat.Facts {
	var f buildchat.Facts
	if cfg, err := loadConfig(root); err == nil {
		f.Name = cfg.Raw("site.name")
	}
	if forms, err := loadForms(root); err == nil && forms != nil {
		for _, x := range forms.Forms {
			f.Forms = append(f.Forms, x.Name+": "+nonBlank(x.Label, "a form"))
		}
	}
	if lists, err := loadListings(root); err == nil && lists != nil {
		for _, x := range lists.Listings {
			f.Listings = append(f.Listings, fmt.Sprintf("%s: %s, from %s", x.Name, nonBlank(x.Label, "a list"), x.Collection))
		}
	}
	if types, err := schema.Load(root); err == nil && types != nil {
		sold, _ := shopKept(root)
		for coll, kind := range types.Collections {
			line := coll + ": records of type " + kind
			if t, ok := types.Registry.Get(kind); ok {
				var fields []string
				for _, x := range t.Fields {
					fields = append(fields, x.Name)
				}
				line += " (" + strings.Join(fields, ", ") + ")"
			}
			if coll == sold.Collection {
				line += ". This is what the site sells"
			}
			f.Records = append(f.Records, line)
		}
		sort.Strings(f.Records)
	}
	if apps, err := memberdata.Load(root); err == nil {
		for i := range apps.Collections {
			f.AppData = append(f.AppData, appDataForChat(&apps.Collections[i]))
		}
	}
	if bots, err := assistant.Load(assistantsPath(root)); err == nil && bots != nil {
		for _, x := range bots.Assistants {
			f.Chatbots = append(f.Chatbots, x.Name+": "+nonBlank(x.Title, "a chatbot"))
		}
	}
	f.Jobs = jobsForChat(root)
	f.Connected, f.Services = connectedForChat(root)
	if lib, err := openMedia(root); err == nil {
		if files, err := lib.List(); err == nil {
			for _, x := range files {
				if x.Kind == media.Image {
					f.Pictures = append(f.Pictures, "/media/"+x.ID+": "+nonBlank(x.Alt, "no description"))
				}
			}
		}
	}
	return f
}
