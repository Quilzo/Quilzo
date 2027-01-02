// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agentwatch"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/checked"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/compliance"
	"github.com/quilzo/quilzo/internal/controls"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/export"
	"github.com/quilzo/quilzo/internal/find"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/ipfs"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/odp"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// The rest of the machine interface.
//
// Seven operations covered pages, and an agent asked to build an application
// needs the things an application is made of: the records, the types those
// records have to satisfy, the assets, and the state of the pipeline that puts
// any of it in front of anybody.
//
// # What is deliberately not here, and why
//
// Not everything. An agent surface that can grant a role, mint a token,
// register an extension, rotate a key or export the audit log with identifiers
// revealed has a blast radius that has nothing to do with content — and a
// prompt injection in a page this agent is reading is a plausible way to reach
// it. So the administrative controls stay off this surface, and each refusal
// is written down in the coverage table next to the command rather than being
// a thing nobody wrote down.
//
// The line is: anything that reads, and anything that authors content, is
// here. Anything that changes who may do what, what code runs, or what the
// keys are, is not. That is a decision rather than an omission, which is the
// distinction this project keeps having to make explicit.

func registerContentOps(srv *mcp.Server, root string, s *store.Store, caller *Caller, tplDir string) {
	// -- finding anything ---------------------------------------------------

	// Why an agent gets this at all
	//
	// The four tools are deliberately short and one of them is already called
	// quilzo_find — which finds the *operation* for a task. This finds the
	// thing in the store, which is the question an agent asks next and
	// previously had to answer by listing pages, listing media, listing types
	// and reading all of it into a context window.
	//
	// Reader, because it reads. The settings are left out on this surface
	// rather than gated: a key's summary describes a control, and the reason
	// the administrative commands are off MCP — "a prompt injection in a page
	// this agent is reading is a plausible way to reach it" — applies to
	// reconnaissance over the controls just as much as to changing them.
	srv.Register(mcp.Operation{
		Name: "find", NeedsRole: "reader",
		Summary: "find a page, screen, content type or file by words",
		Detail: "Words, not a query: there is no syntax, and a colon or a " +
			"quote is a character in a word. Configuration keys are not " +
			"searched here even though the interface searches them.",
		Args: map[string]string{
			"query": "the words to look for",
			"limit": "optional, default 20",
		},
		Types:    map[string]string{"limit": "number"},
		Required: []string{"query"},
		Area:     "/",
		Keywords: []string{"find", "search", "where", "lookup", "locate"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		query, _ := a["query"].(string)
		if strings.TrimSpace(query) == "" {
			return nil, &mcp.ArgumentError{Reason: "find needs arguments.query, the words to look for"}
		}
		limit := 20
		if n, ok := a["limit"].(float64); ok && n > 0 {
			limit = int(n)
		}
		src, err := findSources(root, site.RefDraft, query)
		if err != nil {
			return nil, err
		}
		// Dropped rather than filtered at the edge, so nothing about what
		// exists leaks through a count.
		src.Settings = nil
		// Pages the caller may not read are not searched at all, and the
		// index is not shared, as it no longer describes every page.
		if src.Pages, err = visiblePages(root, caller, src.Pages); err != nil {
			return nil, err
		}
		src.Commit = ""

		hits := find.Search(query, src, limit)
		if len(hits) == 0 {
			return "nothing matched", nil
		}
		var b strings.Builder
		for _, h := range hits {
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", h.Kind, h.Title, h.Path, h.Why)
		}
		return strings.TrimSpace(b.String()), nil
	})

	// -- when a page was last confirmed to be right -------------------------

	// Reading. An agent about to rewrite a page should know that nobody has
	// confirmed it in three years, and that is the whole of what this says.
	//
	// Writing is absent for the same reason as a note: a check records that a
	// named person read the page and found it correct, and a model has not
	// read the page in that sense. An agent that could record one would be
	// signing somebody's name to a judgement nobody made, and the record's
	// only value is that a person stands behind it.
	srv.Register(mcp.Operation{
		Name: "list_checked", NeedsRole: "reader",
		Summary: "when each page was last confirmed to be right, and what is due",
		Detail: "never means nobody has confirmed it; changed means it was " +
			"edited after it was confirmed; overdue means the interval has " +
			"passed. None of these blocks anything. The columns are page, " +
			"state, date, who confirmed it and whose job it is.",
		Args: map[string]string{
			"due":   "optional: true for only what needs attention",
			"owner": "optional: only pages this person is responsible for",
		},
		Types:    map[string]string{"due": "boolean"},
		Area:     "/",
		Keywords: []string{"checked", "review", "stale", "accuracy", "audit", "due"},
	}, func(ctx context.Context, arg map[string]any) (any, error) {
		may, err := pageCheck(root, caller, auth.ActView)
		if err != nil {
			return nil, err
		}
		st, err := openChecked(root)
		if err != nil {
			return nil, err
		}
		records, err := st.All()
		if err != nil {
			return nil, err
		}
		pages, hashes := draftPageIDs(root)
		rows := checked.Survey(pages, hashes, records, reviewEvery(root), time.Now())
		dueOnly, _ := arg["due"].(bool)
		owner, _ := arg["owner"].(string)
		owner = strings.TrimSpace(owner)

		var b strings.Builder
		for _, r := range rows {
			if !may(r.Page) || (dueOnly && !checked.NeedsAttention(r.State)) {
				continue
			}
			if owner != "" && r.Owner != owner {
				continue
			}
			when := "-"
			if r.At != 0 {
				when = time.Unix(r.At, 0).UTC().Format("2006-01-02")
			}
			// The owner last, because it is the column most often empty and a
			// trailing dash is cheaper to read than a middle one.
			who := r.Owner
			if who == "" {
				who = "-"
			}
			// Each name kept to its column. Who confirmed a page and
			// whose job it is are free text, and an owner carrying tabs
			// and a line break answered a row of its own: another page
			// confirmed, by a name its writer chose.
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n",
				oneLine(r.Page), r.State, when, oneLine(r.By), oneLine(who))
		}
		if b.Len() == 0 {
			if owner != "" {
				return "no page matching that owner", nil
			}
			return "every page has been confirmed and none is due", nil
		}
		return strings.TrimSpace(b.String()), nil
	})

	// -- what people have said about a page ---------------------------------

	// Reading, and deliberately not writing.
	//
	// An agent that is about to change a page should know that a reviewer
	// asked for something else, and this is how it finds out — the same
	// argument as every other read on this surface.
	//
	// Writing is absent for the reason the coverage table gives about the
	// administrative commands. A note is one person's message to another and
	// carries their name; an agent that could add one could put words in a
	// colleague's conversation, and the whole value of a review thread is that
	// you can tell who said what. `quilzo assist` already has a way to say
	// what a model did: the provenance record, which is a claim about content
	// rather than a remark attributed to a person.
	srv.Register(mcp.Operation{
		Name: "list_notes", NeedsRole: "reader",
		Summary: "the remarks people have left on a page",
		Detail: "A note marked stale was written against an older version of " +
			"the page and may no longer apply.",
		Args: map[string]string{
			"page":     "optional: one page, or every page with notes",
			"resolved": "optional: true to include the ones somebody dealt with",
		},
		Types:    map[string]string{"resolved": "boolean"},
		Area:     "/",
		Keywords: []string{"notes", "comments", "review", "feedback", "remarks"},
	}, func(ctx context.Context, arg map[string]any) (any, error) {
		may, err := pageCheck(root, caller, auth.ActView)
		if err != nil {
			return nil, err
		}
		st, err := openNotes(root)
		if err != nil {
			return nil, err
		}
		pages := []string{}
		if p, ok := arg["page"].(string); ok && strings.TrimSpace(p) != "" {
			pages = []string{p}
		} else if pages, err = st.Pages(); err != nil {
			return nil, err
		}
		withResolved, _ := arg["resolved"].(bool)

		var b strings.Builder
		for _, page := range pages {
			if !may(page) {
				continue
			}
			notes, lerr := st.List(page)
			if lerr != nil {
				continue
			}
			now := pageHash(root, page)
			for _, n := range notes {
				if n.Resolved && !withResolved {
					continue
				}
				state := "open"
				if n.Resolved {
					state = "resolved"
				}
				if n.Stale(now) {
					state += ",stale"
				}
				// Every column kept to its row, not the text alone. The
				// page, the field and the author are whatever somebody
				// typed, and a field or a page name carrying tabs and a
				// line break printed a row of its own: a note in a
				// colleague's name, to an agent that reads who said what
				// from these columns.
				fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n",
					oneLine(page), oneLine(n.Field), oneLine(n.Author), state, oneLine(n.Text))
			}
		}
		if b.Len() == 0 {
			return "nobody has left a note", nil
		}
		return strings.TrimSpace(b.String()), nil
	})

	// -- records ------------------------------------------------------------

	srv.Register(mcp.Operation{
		Name: "list_collections", NeedsRole: "reader", Area: auth.AreaData,
		Summary:  "the record collections in this store and how many each holds",
		Keywords: []string{"records", "collections", "data", "rows", "list"},
	}, func(context.Context, map[string]any) (any, error) {
		tree, err := draftTree(s)
		if err != nil {
			return nil, err
		}
		names, err := collection.Names(s, tree)
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			return "no collections; records are created by writing one", nil
		}
		// Only the collections this caller may read: one they may not is
		// not named, as a page out of reach is not.
		var b strings.Builder
		for _, n := range names {
			if authorise(root, caller, auth.ActView, auth.DataResource(n)) != nil {
				continue
			}
			count, _ := collection.Count(s, tree, n)
			fmt.Fprintf(&b, "%s %d\n", n, count)
		}
		if b.Len() == 0 {
			return "no collections you may read", nil
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "list_records", NeedsRole: "reader", Area: auth.AreaData,
		Summary: "read records from a collection, filtered",
		Detail: "This is a scan with a filter, not an index. It is fine for the " +
			"collections one node holds and it is not a query planner, so do " +
			"not build something that runs twenty of these to answer one " +
			"question.",
		Args: map[string]string{
			"collection": "the collection name",
			"where":      "optional object of field to exact value",
			"limit":      "optional, at most 1000, default 50",
		},
		Types:    map[string]string{"where": "object", "limit": "number"},
		Keywords: []string{"records", "query", "search", "rows", "find", "data", "products", "items", "entries", "catalogue", "shop", "list"},
		Required: []string{"collection"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		name, _ := a["collection"].(string)
		if err := authorise(root, caller, auth.ActView, auth.DataResource(name)); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		// A collection kept for members is read through member_records,
		// by an agent its rules name, and never here.
		if err := collection.ForMembers(s, name); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error() + "; member_records reads one for an agent a rule of it names"}
		}
		tree, err := draftTree(s)
		if err != nil {
			return nil, err
		}
		q := collection.Query{}
		if where, ok := a["where"].(map[string]any); ok && len(where) > 0 {
			q.Equals = where
		}
		if n, ok := a["limit"].(float64); ok {
			q.Limit = int(n)
		}
		records, total, err := collection.List(s, tree, name, q)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		b, _ := mcpJSONIndent(map[string]any{
			"total": total, "returned": len(records), "records": records,
		}, "", "  ")
		return string(b), nil
	})

	srv.Register(mcp.Operation{
		Name:    "write_record",
		Summary: "create or replace one record in a collection",
		Detail: "The id is assigned by the store and never taken from the " +
			"fields — an identifier that lives in the data is one somebody can " +
			"edit. Leave it out to create. The whole record is written: send every field it is to have. In the " +
			"collection of what the site sells, a field that is left out stays as it is, and price may be written as " +
			"people write it, such as £4.50.",
		Args: map[string]string{
			"collection": "the collection name",
			"fields":     "object of field names to values",
			"id":         "optional; omit to create a new record",
		},
		Types:  map[string]string{"fields": "object"},
		Writes: true, NeedsRole: "author", Area: auth.AreaData,
		Keywords: []string{"record", "write", "create", "update", "data", "row", "add", "new", "product", "item", "entry", "catalogue"},
		Required: []string{"collection", "fields"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if err := noBlanks(a); err != nil {
			return nil, err
		}
		name, _ := a["collection"].(string)
		if err := authorise(root, caller, auth.ActEditDraft, auth.DataResource(name)); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		fields, _ := a["fields"].(map[string]any)
		if len(fields) == 0 {
			return nil, &mcp.Refusal{Reason: "no fields given; nothing to write"}
		}
		id, _ := a["id"].(string)

		var out collection.Record
		err := s.Together(func(tx *store.Store) error {
			tree, err := draftTree(tx)
			if err != nil {
				return err
			}
			fields, err := asGoods(root, tx, tree, name, id, fields)
			if err != nil {
				return err
			}
			next, rec, err := collection.Put(tx, tree, name,
				collection.Record{ID: id, Fields: fields}, time.Now(),
				recordGate(root))
			if err != nil {
				return err
			}
			out = rec
			// For whoever the change is written for, which in a run is
			// the person who started it (writesFor).
			return commitTreeNoLock(tx, next, "mcp: write record in "+name,
				caller.writesFor())
		})
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		// By the client that wrote it, the app when it was one, as a page's
		// write is (interfaceClient). Verified as the caller was, as
		// mcp.write_page is.
		who, model := interfaceClient(caller.Name, caller.Client, caller.Actor)
		record(root, audit.Record{
			Action: "mcp.write_record", Resource: "/" + name,
			Outcome: audit.Success, Principal: who, Kind: audit.KindAI,
			Model: model, Verified: caller.Verified,
			Detail: noteActor(map[string]string{"on_behalf_of": caller.Name, "id": out.ID}, caller),
		})
		emitEvent(root, event.Event{Type: event.RecordChanged, Subject: name, Kind: string(audit.KindAI)}, nil)
		return fmt.Sprintf("wrote %s in %s", out.ID, name), nil
	})

	registerFormOps(srv, root, caller)

	// -- what content has to look like --------------------------------------

	srv.Register(mcp.Operation{
		Name: "list_types", NeedsRole: "reader",
		Summary: "the content types, their fields, and which pages must satisfy them",
		Detail: "Read this before writing a page. A write that does not satisfy " +
			"a bound type is refused, and the refusal is easier to avoid than " +
			"to interpret.",
		Keywords: []string{"types", "schema", "fields", "shape", "validation"},
	}, func(context.Context, map[string]any) (any, error) {
		st, err := schema.Load(root)
		if err != nil {
			return nil, err
		}
		if len(st.Registry.Types) == 0 {
			return "no types are defined, so a page may contain anything", nil
		}
		var b strings.Builder
		for _, n := range st.Registry.Names() {
			t, _ := st.Registry.Get(n)
			fmt.Fprintf(&b, "%s\n", n)
			for _, f := range t.Fields {
				req := ""
				if f.Required {
					req = " required"
				}
				fmt.Fprintf(&b, "  %s %s%s\n", f.Name, f.Kind, req)
			}
		}
		var bound []string
		for page, name := range st.Bound {
			bound = append(bound, page+" must be "+name)
		}
		sort.Strings(bound)
		if len(bound) > 0 {
			fmt.Fprintf(&b, "\n%s", strings.Join(bound, "\n"))
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "list_media", NeedsRole: "reader",
		Summary:  "the images and files this site can use, with their descriptions",
		Keywords: []string{"media", "images", "files", "assets", "uploads"},
	}, func(context.Context, map[string]any) (any, error) {
		lib, err := openMedia(root)
		if err != nil {
			return nil, err
		}
		files, err := lib.List()
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return "nothing has been uploaded", nil
		}
		var b strings.Builder
		for _, f := range files {
			// The path, not a short id. Whatever reads this list is going to
			// put the answer in a page, and a shortened id resolves to nothing
			// — so the useful form is the one a page can carry.
			fmt.Fprintf(&b, "/media/%s %s %s %dx%d %q", f.ID, f.Name,
				f.Format, f.Width, f.Height, f.Alt)
			// A recording's sound, because it decides what a page showing it
			// needs and whether it can be a backdrop: an agent choosing one
			// for write_page could not tell.
			if f.Kind == media.Video {
				fmt.Fprintf(&b, " (%s)", soundPhrase(f))
			}
			b.WriteByte('\n')
		}
		return strings.TrimSpace(b.String()), nil
	})

	// -- the state of things ------------------------------------------------

	srv.Register(mcp.Operation{
		Name: "pipeline_status", NeedsRole: "reader",
		Summary: "each environment, what it is serving, and what is waiting to go out",
		Keywords: []string{"environments", "staging", "production", "promote",
			"pipeline", "deploy", "schedule"},
	}, func(context.Context, map[string]any) (any, error) {
		envs, err := loadEnvs(root)
		if err != nil {
			return nil, err
		}
		states, err := site.Status(s, envs)
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "draft %s\n", short(s.GetRef(site.RefDraft)))
		for _, st := range states {
			switch {
			case st.Empty:
				fmt.Fprintf(&b, "%s nothing promoted yet\n", st.Env.Name)
			case st.Same:
				fmt.Fprintf(&b, "%s %s up to date\n", st.Env.Name, short(st.Commit))
			default:
				fmt.Fprintf(&b, "%s %s %d change(s) waiting\n", st.Env.Name,
					short(st.Commit), st.Pending)
			}
		}
		if sch, err := loadSchedule(root); err == nil {
			for _, e := range sch.Pending(time.Now()) {
				fmt.Fprintf(&b, "scheduled %s at %s\n", short(e.Commit),
					time.Unix(e.At, 0).UTC().Format(time.RFC3339))
			}
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "check_translations", NeedsRole: "reader",
		Summary: "which pages are missing a translation, were translated from content that has since changed, " +
			"or have a translation that would not publish as it is",
		Keywords: []string{"languages", "locales", "translation", "missing", "need", "untranslated", "stale", "i18n"},
	}, func(context.Context, map[string]any) (any, error) {
		cfg, err := loadLocales(root)
		if err != nil || cfg == nil {
			return "no languages are configured", nil
		}
		ref := site.RefDraft
		if s.GetRef(ref) == "" {
			ref = site.RefLive
		}
		tree, err := translatable(s, ref)
		if err != nil {
			return nil, err
		}
		// The pages the caller may read, as list_pages has them: every page
		// wanting a translation was named, a page a deny kept from them
		// included.
		may, err := mayReadTranslation(root, caller, cfg)
		if err != nil {
			return nil, err
		}
		for stored := range tree {
			if !may(stored) {
				delete(tree, stored)
			}
		}
		states := statesOf(cfg, tree)
		counts := i18n.Counts(states)
		var b strings.Builder
		fmt.Fprintf(&b, "%d current, %d stale, %d missing, %d untracked\n",
			counts[i18n.Current], counts[i18n.Stale], counts[i18n.Missing],
			counts[i18n.Untracked])
		for _, st := range states {
			if st.Status != i18n.Current {
				fmt.Fprintf(&b, "%s %s %s\n", st.Status, st.Page, st.Locale)
			}
		}
		notes, err := translationNotes(root, s, cfg, tree)
		if err != nil {
			return nil, err
		}
		for _, n := range notes {
			if !n.Blocked {
				continue
			}
			why := "a glossary finding nobody accepted"
			if n.Reviewer != "" && n.Reviewed == "" {
				why = "waits for " + n.Reviewer + ", the reviewer for " + string(n.Locale)
			}
			fmt.Fprintf(&b, "would not publish %s %s: %s\n", n.Page, n.Locale, why)
			for _, f := range n.Findings {
				if !f.Accepted {
					fmt.Fprintf(&b, "  glossary: %s\n", f)
				}
			}
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "translate_page", NeedsRole: "author", Writes: true,
		Summary: "draft one page in another of the site's languages, for a person to review",
		Detail: "Sentences a person approved before are reused from the translation memory; the rest are written " +
			"through the site's model gateway, told the glossary, with every link, address and piece of code kept as " +
			"it is. The draft is marked with what made it. It never replaces a translation a person wrote, and where the " +
			"language has a reviewer it is not published until they have read it.",
		Args: map[string]string{"page": "the page to translate, as the site's default language names it, like about",
			"locale": "the language to draft it in, one of the site's, like fr"},
		Keywords: []string{"translate", "translation", "language", "locale", "localise", "i18n", "draft"},
		Required: []string{"page", "locale"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		page, _ := a["page"].(string)
		tag, _ := a["locale"].(string)
		l, err := i18n.ParseLocale(tag)
		if err != nil {
			return nil, &mcp.ArgumentError{Reason: err.Error()}
		}
		tr, err := translatePage(ctx, root, s, caller, strings.TrimSpace(page), l, false)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		b, err := mcpJSON(tr)
		return string(b), err
	})

	// -- assurance, read-only -----------------------------------------------

	srv.Register(mcp.Operation{
		Name: "scan_content", NeedsRole: "admin",
		Summary: "run the static security scan over the templates and the draft",
		Detail: "Patterns rather than proofs. Nothing matching is not the same " +
			"as being safe, and a scanner only finds what somebody thought to " +
			"look for.",
		Args: map[string]string{"templates": "where page.html lives; defaults to the templates this " +
			"server was started with, and from the agent interface can be nothing else"},
		Keywords: []string{"scan", "security", "vulnerability", "secrets", "xss"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		dir, err := templatesAsked(a, caller, tplDir)
		if err != nil {
			return nil, err
		}
		inputs, err := collectInputs(root, dir, site.RefDraft)
		if err != nil {
			return nil, err
		}
		found := codescan.Scan(inputs)
		if len(found) == 0 {
			return fmt.Sprintf("%d input(s) scanned, nothing matched", len(inputs)), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d input(s) scanned, %d finding(s)\n", len(inputs), len(found))
		for _, f := range found {
			fmt.Fprintf(&b, "%s %s:%d %s\n", f.Severity, f.Where, f.Line, f.Detail)
		}
		return strings.TrimSpace(b.String()), nil
	})

	// A reader's, as `quilzo verify` is: whether each object is still what
	// its name says reveals nothing the reader cannot read already. And the
	// compliance area's, where Integrity shows it, as the command's is.
	srv.Register(mcp.Operation{
		Name: "verify_store", NeedsRole: "reader", AlsoIn: []string{auth.AreaCompliance},
		Summary:  "re-hash every object and report whether each is still what its name says",
		Keywords: []string{"verify", "integrity", "corruption", "check", "hash"},
	}, func(context.Context, map[string]any) (any, error) {
		n, err := s.Verify()
		if err != nil {
			return nil, err
		}
		return fmt.Sprintf("%d object(s) verified; every one matched its address", n), nil
	})

	// Asked in the compliance area, as `quilzo compliance inventory` is,
	// which a role over the site reaches only as administrator.
	srv.Register(mcp.Operation{
		Name: "inventory", NeedsRole: "reader", Area: auth.AreaCompliance,
		Summary: "the bill of materials, the cryptographic algorithms in use, " +
			"and the known flaws in this build",
		Keywords: []string{"sbom", "compliance", "dependencies", "crypto",
			"licences", "quantum", "vulnerabilities", "go", "self"},
	}, func(context.Context, map[string]any) (any, error) {
		sb, err := compliance.Generate(time.Now())
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		if rep, err := loadSelfReport(root); err == nil {
			fmt.Fprintf(&b, "this build: %s, against the Go vulnerability database of %s; %d of %d advisories concern it\n",
				rep.Go, rep.Database.Format("2006-01-02"), len(rep.Findings), rep.Records)
			for _, f := range rep.Findings {
				fmt.Fprintf(&b, "%s %s: %s (%s)\n", f.Decision, f.ID, f.Summary, f.Why)
			}
			fmt.Fprintf(&b, "the binary: %s\n", rep.Binary.Says)
		}
		fmt.Fprintf(&b, "%s %s, %d component(s), %d not this project\n",
			sb.Format, sb.SpecVersion, len(sb.Components),
			len(compliance.ThirdParty(sb)))
		fmt.Fprintf(&b, "%s\n", compliance.Posture())
		for _, alg := range compliance.Inventory() {
			fmt.Fprintf(&b, "%s %s %s\n", alg.Name, alg.Purpose, alg.Quantum)
		}
		return strings.TrimSpace(b.String()), nil
	})

	// Anybody who may read anything here, the site or an area of the admin:
	// the statements are public in the source, and asked of the whole site
	// only, the compliance officer and the auditor, whose jobs are granted
	// on the compliance area and nowhere else, were refused them.
	srv.Register(mcp.Operation{
		Name: "control_implementation", NeedsRole: "reader", Area: "/",
		Summary: "how Quilzo implements a NIST SP 800-53 control and who does the rest; " +
			"with no control, the list of all of them",
		Detail:   "Read-only. The statements are the software's own and public in its source; a reader may see them.",
		Args:     map[string]string{"control": "a control id such as AC-7 or ac-2.5; omit for the list"},
		Keywords: []string{"control", "800-53", "implementation", "ssp", "responsibility", "shared", "oscal", "nist"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if id, _ := a["control"].(string); strings.TrimSpace(id) != "" {
			im, ok := controls.Lookup(id)
			if !ok {
				return nil, fmt.Errorf("no statement for %s", id)
			}
			out := fmt.Sprintf("%s %s (%s): %s", im.Control, im.Title, im.Responsibility, im.Statement)
			if im.Customer != "" {
				out += " The customer's part: " + im.Customer
			}
			if len(im.Rules) > 0 {
				out += " Checked by: " + strings.Join(im.Rules, ", ") + "."
			}
			if len(im.Settings) > 0 {
				out += " Set by: " + strings.Join(im.Settings, ", ") + "."
			}
			return out, nil
		}
		var b strings.Builder
		for _, im := range controls.All() {
			fmt.Fprintf(&b, "%s %s: %s\n", im.Control, im.Responsibility, im.Title)
		}
		return strings.TrimSpace(b.String()), nil
	})

	// Asked in the compliance area, as `quilzo policy show` is, which a
	// role over the site reaches only as administrator.
	srv.Register(mcp.Operation{
		Name: "policy_status", NeedsRole: "reader", Area: auth.AreaCompliance,
		Summary: "the organisation's NIST organisation-defined parameters: which are declared, " +
			"what the deployment does, whether each is met, and what is waiting for approval",
		Detail: "Read-only. Proposing and approving a value takes two administrators, on the " +
			"Organisation policy screen or with quilzo policy; neither is offered here.",
		Keywords: []string{"policy", "parameters", "odp", "nist", "800-53", "oscal", "session", "lockout", "compliance"},
	}, func(context.Context, map[string]any) (any, error) {
		pol, err := odp.Load(paramsPath(root))
		if err != nil {
			return nil, err
		}
		cfg, err := loadConfig(root)
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		for _, r := range policyRows(pol, cfg) {
			state := "not declared"
			if r.Declared != nil {
				state = "declared " + inline(r.Declared.Value) + ", met"
				if !r.Met {
					state = "declared " + inline(r.Declared.Value) + ", NOT met"
				}
			}
			fmt.Fprintf(&b, "%s (%s, %s): %s; here: %s\n", r.ID, r.Control, r.Label, state, inline(r.Effective))
		}
		for _, p := range pol.Pending(time.Now()) {
			fmt.Fprintf(&b, "waiting %s by %s: %s\n", p.ID, p.By, changesText(p.Changes))
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "agent_activity", NeedsRole: "admin",
		Summary: "what agents have been doing in this store, including this one",
		Detail: "Included deliberately. An agent that can see its own record is " +
			"an agent that can notice it is looping, and hiding it would not " +
			"stop anybody determined from reading the log another way.",
		Keywords: []string{"agents", "activity", "strikes", "refusals", "audit"},
	}, func(context.Context, map[string]any) (any, error) {
		events, err := auditEntries(root)
		if err != nil {
			return nil, err
		}
		reports := agentwatch.Look(events, time.Now())
		if len(reports) == 0 {
			return "no agent activity in the window", nil
		}
		var b strings.Builder
		for _, r := range reports {
			fmt.Fprintf(&b, "%s %d action(s) %d strike(s) %s\n", r.Principal,
				r.Actions, len(r.Strikes), r.Summary)
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "run_listing", NeedsRole: "reader",
		Summary: "run a declared listing and return its rows",
		Detail: "A listing is a query somebody already declared and named. " +
			"You cannot write one here and cannot widen one: the conditions, " +
			"the fields it exposes and the row limit are fixed, and a " +
			"parameter is refused unless its value satisfies the kind the " +
			"listing declared. Leave listing out to see what exists.",
		Args: map[string]string{
			"listing": "the listing name; omit to list what exists",
			"args":    "optional object of parameter name to value",
		},
		Types:    map[string]string{"args": "object"},
		Keywords: []string{"listing", "query", "view", "rows", "report", "filter"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		set, err := loadListings(root)
		if err != nil {
			return nil, err
		}
		name, _ := a["listing"].(string)
		if name == "" {
			if len(set.Listings) == 0 {
				return "no listings are declared", nil
			}
			var b strings.Builder
			for _, n := range set.Names() {
				l, _ := set.Get(n)
				fmt.Fprintf(&b, "%s reads %s", l.Name, l.Collection)
				if len(l.Params) > 0 {
					b.WriteString(" (takes")
					for _, p := range l.Params {
						fmt.Fprintf(&b, " %s:%s", p.Name, p.Kind)
					}
					b.WriteString(")")
				}
				b.WriteString("\n")
			}
			return strings.TrimSpace(b.String()), nil
		}
		l, ok := set.Get(name)
		if !ok {
			return nil, &mcp.Refusal{Reason: "there is no listing " + name}
		}
		tree, err := draftTree(s)
		if err != nil {
			return nil, err
		}
		idx, err := collection.Build(s, tree, l.Collection, nil)
		if err != nil {
			return nil, err
		}
		values := map[string]string{}
		if raw, ok := a["args"].(map[string]any); ok {
			for k, v := range raw {
				values[k] = fmt.Sprint(v)
			}
		}
		res, err := listing.Resolve(l, idx, values)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		b, _ := mcpJSONIndent(res, "", "  ")
		return string(b), nil
	})

	srv.Register(mcp.Operation{
		Name: "list_terms", NeedsRole: "reader",
		Summary: "the controlled vocabularies and what each term means",
		Detail: "Read this before classifying anything. Vocabularies are " +
			"closed by default, so a term that is not here will be refused — " +
			"and the point of that is that inventing one is how a tag list " +
			"becomes two thousand entries with three spellings of each idea.",
		Keywords: []string{"taxonomy", "terms", "tags", "categories",
			"vocabulary", "classify"},
	}, func(context.Context, map[string]any) (any, error) {
		set, err := loadVocabularies(root)
		if err != nil {
			return nil, err
		}
		if len(set.Vocabularies) == 0 {
			return "no vocabularies, so nothing can be classified", nil
		}
		var b strings.Builder
		for _, name := range set.Names() {
			v, _ := set.Get(name)
			state := "closed"
			if v.Open {
				state = "open"
			}
			fmt.Fprintf(&b, "%s (%s)\n", v.Name, state)
			for _, t := range v.Sorted() {
				fmt.Fprintf(&b, "%s  %s", strings.Repeat("  ", t.Depth), t.ID)
				if t.Description != "" {
					fmt.Fprintf(&b, " — %s", t.Description)
				}
				if len(t.Synonyms) > 0 {
					fmt.Fprintf(&b, " [also: %s]", strings.Join(t.Synonyms, ", "))
				}
				b.WriteString("\n")
			}
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "list_menus", NeedsRole: "reader",
		Summary: "the navigation, and whether every entry resolves for a reader",
		Detail: "An entry pointing at a page that is not published works for " +
			"an editor and 404s for everybody else. Publishing refuses while " +
			"that is true, so this is worth checking before proposing one.",
		Keywords: []string{"menu", "navigation", "links", "nav", "broken"},
	}, func(context.Context, map[string]any) (any, error) {
		set, err := loadMenus(root)
		if err != nil {
			return nil, err
		}
		if len(set.Menus) == 0 {
			return "no menus", nil
		}
		draft := site.PagesOf(s, s.GetRef(site.RefDraft))
		live := site.PagesOf(s, s.GetRef(site.RefLive))
		var b strings.Builder
		for _, name := range set.Names() {
			m, _ := set.Get(name)
			fmt.Fprintf(&b, "%s\n", m.Name)
			for _, it := range m.Render(draft, live) {
				state := "ok"
				if !it.Resolves {
					state = "MISSING"
				} else if !it.Live {
					state = "not published"
				}
				fmt.Fprintf(&b, "%s  %s -> %s [%s]\n",
					strings.Repeat("  ", it.Depth), it.Label, it.Target, state)
			}
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "content_id", NeedsRole: "reader",
		Summary: "the IPFS identifier the published site would have",
		Detail: "Computed from the bytes, locally, with nothing asked of any " +
			"service. Use it to check what a pinning service claims: a " +
			"service that returns a different identifier stored something " +
			"other than what it was given.",
		Args: map[string]string{"templates": "where page.html lives; defaults to the templates this " +
			"server was started with, and from the agent interface can be nothing else"},
		Keywords: []string{"ipfs", "cid", "permanent", "decentralised", "hash", "web3"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		dir, err := templatesAsked(a, caller, tplDir)
		if err != nil {
			return nil, err
		}
		if err := everyDraftPage(root, s, caller); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		files, err := renderBundle(root, dir)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		node, err := ipfs.Tree(files)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		return fmt.Sprintf("%s\n%d file(s), %d block(s)\nipfs://%s",
			node.Block.CID, len(files), len(node.All()), node.Block.CID), nil
	})

	srv.Register(mcp.Operation{
		Name: "export_site", NeedsRole: "reader",
		Summary: "the whole site in a portable format",
		Detail: "What `quilzo export` writes, built the same way: the pages, every " +
			"collection's records, when each page last changed and the redirects, " +
			"of what is published unless ref names another. Refused when a page " +
			"or a collection in it is not yours to read, and recorded as an export.",
		Args: map[string]string{
			"format":    "markdown, json, wxr or ro-crate; markdown by default",
			"ref":       "which ref or commit to export; live by default, draft for the draft",
			"licence":   "the SPDX URI an ro-crate deposit is under, which it requires",
			"publisher": "who is depositing an ro-crate",
			"from":      "optional: the file to start at, as the last answer names it; the first by default",
		},
		Types:    map[string]string{"from": "number"},
		Keywords: []string{"export", "backup", "migrate", "portable", "leave"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		opts := exportOptions{Format: export.Markdown, Ref: site.RefLive}
		if f, _ := a["format"].(string); f != "" {
			opts.Format = export.Format(f)
		}
		if r, _ := a["ref"].(string); r != "" {
			opts.Ref = r
		}
		opts.Licence, _ = a["licence"].(string)
		opts.Publisher, _ = a["publisher"].(string)
		// The one export of a whole site (exportsite.go). This built its
		// own, of the draft's pages and the banner: no collections, no change
		// dates, no redirects, and no record that the site was taken out.
		ex, err := exportSite(root, caller, opts)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		from := 0
		if n, ok := a["from"].(float64); ok {
			if n < 0 || n != float64(int(n)) || int(n) > len(ex.Files) {
				return nil, &mcp.ArgumentError{Reason: fmt.Sprintf(
					"export_site: from is a file's place, 0 to %d", len(ex.Files))}
			}
			from = int(n)
		}
		recordExport(root, caller, opts, ex, "mcp")
		return exportPart(ex.Notes, ex.Files, from, exportPartBytes), nil
	})
}

// exportPartBytes bounds one answer of export_site. It answered with the
// whole site in one tool result, 8.8 MB for six large pages, which no
// client's context holds and which a reader's token could ask for in a
// loop. An answer now carries files until the next would pass this, and
// says where the next answer starts; a file larger than the bound is sent
// alone, bounded as a page is by what the store takes.
const exportPartBytes = 256 << 10

// exportPart is the files of an export from the file at from, as many as
// fit in limit bytes, with the notes on the first part, and a closing line
// that says how many of how many files it carried and the from that asks
// for the rest.
func exportPart(notes []string, files []export.File, from, limit int) string {
	var b strings.Builder
	if from == 0 {
		for _, note := range notes {
			fmt.Fprintf(&b, "note: %s\n\n", note)
		}
	}
	next := from
	for next < len(files) {
		f := files[next]
		piece := fmt.Sprintf("===== %s =====\n%s\n\n", f.Path, f.Body)
		if next > from && b.Len()+len(piece) > limit {
			break
		}
		b.WriteString(piece)
		next++
	}
	if next < len(files) {
		fmt.Fprintf(&b, "files %d to %d of %d; the rest from %d (arguments.from)",
			from+1, next, len(files), next)
	}
	return strings.TrimSpace(b.String())
}

// templatesAsked is the templates directory an operation reads: the one this
// server was started with, as check_accessibility and publish use, unless
// the command line's own server is asked for another.
//
// content_id and scan_content read ./templates of wherever the process ran,
// or any directory their argument named. From the agent interface that made
// a reader's token a probe of the server's filesystem, told a file from a
// missing path from a directory with no page.html, rendered the site with
// another store's templates, and scanned what it liked. The argument stays
// for the command line's server, run by whoever owns the machine; from afar
// the only directory there is to name is this server's own, and the refusal
// does not say what was asked for.
//
// An agent's run is refused alike. It calls these through the same
// interface with the caller who started it, who is not at the agent
// interface, so a run's model, choosing its arguments from whatever it had
// read, could still have the server open any path and say which existed.
func templatesAsked(a map[string]any, caller *Caller, tplDir string) (string, error) {
	asked, _ := a["templates"].(string)
	if asked == "" || filepath.Clean(asked) == filepath.Clean(tplDir) {
		return tplDir, nil
	}
	if caller.Remote || caller.run != nil {
		return "", &mcp.Refusal{Reason: "this reads the templates this server was started with; " +
			"a caller at the agent interface or an agent's run cannot name another directory"}
	}
	return asked, nil
}

// oneLine folds a note onto one line for a tab-separated listing.
//
// A note is prose and may carry newlines; a listing where one row spans three
// lines is a listing nothing can parse and nobody can scan.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
