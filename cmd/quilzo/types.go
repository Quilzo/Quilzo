// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

func cmdTypes(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	rest := args[1:]
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return typesList(root)
	case "add":
		return typesAdd(root, rest)
	case "show":
		return typesShow(root, rest)
	case "bind":
		return typesBind(root, rest)
	case "unbind":
		return typesUnbind(root, rest)
	case "bind-collection":
		return typesBindCollection(root, rest)
	case "example":
		return cmdTypeExample(args[1:])
	case "stub":
		return cmdTypeStub(root, args[1:])
	case "check":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return typesCheck(root)
	default:
		return errMisused{fmt.Errorf("unknown type command %q; try list, add, show, bind, unbind, bind-collection or check",
			args[0])}
	}
}

func typesList(root string) error {
	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	names := st.Registry.Names()

	if w.Mode == out.JSON {
		w.JSON(map[string]any{"types": st.Registry.Types, "bound": st.Bound,
			"broken": st.Broken})
		return nil
	}
	// The ones that no longer compile, first, because they are the reason
	// something else is not working. They are not in the registry, so nothing
	// validates against them — which is the point of showing them here rather
	// than refusing to show anything.
	if len(st.Broken) > 0 {
		bad := make([]string, 0, len(st.Broken))
		for name := range st.Broken {
			bad = append(bad, name)
		}
		sort.Strings(bad)
		for _, name := range bad {
			w.Human("%s%s%s  %sis not in use: %s%s\n", bold, name, reset,
				yellow, st.Broken[name], reset)
			w.Human("  %sedit it and `quilzo type add` it again; nothing is "+
				"validated against it meanwhile%s\n", dim, reset)
		}
	}
	if len(names) == 0 && len(st.Broken) == 0 {
		w.Human("no content types\n")
		w.Human("  %sa type is a flat list of fields: no regex, no references, "+
			"no nesting%s\n", dim, reset)
		w.Human("  %sdefine one with: quilzo type add article.json%s\n", dim, reset)
		return nil
	}
	for _, name := range names {
		t, _ := st.Registry.Get(name)
		w.Human("%s%s%s  %s%s%s\n", bold, name, reset, dim, short(schema.Hash(t)), reset)
		for _, f := range t.Fields {
			note := ""
			if f.Required {
				note = " required"
			}
			if len(f.Choices) > 0 {
				note += " (" + strings.Join(f.Choices, ", ") + ")"
			}
			if f.AltFor != "" {
				note += " — alt text for " + f.AltFor
			}
			w.Human("  %-18s %-9s%s%s%s\n", f.Name, f.Kind, dim, note, reset)
		}
		var pages []string
		for page, tn := range st.Bound {
			if tn == name {
				pages = append(pages, page)
			}
		}
		sort.Strings(pages)
		if len(pages) > 0 {
			w.Human("  %sused by: %s%s\n", dim, strings.Join(pages, ", "), reset)
		}
	}
	return nil
}

func typesAdd(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo type add <definition.json>\n" +
			"  quilzo type example > article.json   writes one you can edit")}
	}
	raw, err := atomicfile.Read(args[0])
	if err != nil {
		return err
	}

	var t schema.Type
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	// Unknown keys are refused rather than dropped. A definition carrying
	// "pattern", "$ref" or "oneOf" is somebody expecting JSON Schema, and
	// silently ignoring those keys hands them a type that validates far less
	// than they believe it does.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return fmt.Errorf("%s: %w\n  this is not JSON Schema. There is no pattern, "+
			"$ref, oneOf or nesting, deliberately: those three keywords are the "+
			"whole published attack surface of schema validators", args[0], err)
	}

	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	if err := st.Registry.Add(t); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	// A content type is the gate every write passes through, so changing one
	// changes what every author may store from now on.
	record(root, resolveCaller(root, "").auditRecord("type.add", "/",
		audit.Success, map[string]string{"type": t.Name,
			"fields": fmt.Sprintf("%d", len(t.Fields)),
			"hash":   short(schema.Hash(t))}))
	w.Human("added %s%s%s with %d field(s)  %s%s%s\n",
		bold, t.Name, reset, len(t.Fields), dim, short(schema.Hash(t)), reset)
	return nil
}

func typesShow(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo type show <name>")}
	}
	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	t, ok := st.Registry.Get(args[0])
	if !ok {
		return errNotFound{fmt.Errorf("there is no type %q", args[0])}
	}
	if w.JSON(t) {
		return nil
	}
	w.Human("%s%s%s\n", bold, t.Name, reset)
	w.Human("  address %s\n", schema.Hash(t))
	w.Human("  %spublished content records this address, so editing the type "+
		"cannot%s\n", dim, reset)
	w.Human("  %sretroactively invalidate what already passed it%s\n", dim, reset)
	for _, f := range t.Fields {
		w.Human("\n  %s%s%s  %s\n", bold, f.Name, reset, f.Kind)
		if f.Required {
			w.Human("    required\n")
		}
		if f.MaxLen > 0 {
			w.Human("    at most %d characters\n", f.MaxLen)
		}
		if f.Min != nil || f.Max != nil {
			w.Human("    range %s..%s\n", num(f.Min), num(f.Max))
		}
		if len(f.Choices) > 0 {
			w.Human("    one of: %s\n", strings.Join(f.Choices, ", "))
		}
		if f.AltFor != "" {
			w.Human("    alt text for %s — WCAG 1.1.1 depends on it being filled in\n",
				f.AltFor)
		}
		if f.Help != "" {
			w.Human("    %s%s%s\n", dim, f.Help, reset)
		}
	}
	return nil
}

func num(v *float64) string {
	if v == nil {
		return "any"
	}
	return fmt.Sprintf("%g", *v)
}

// typesBindCollection requires every record in a collection to satisfy a type.
//
// A separate command from `bind` rather than a flag on it, because the two
// constrain different things and a flag would invite the question of what
// happens when both are given. A page names its own type; a collection names
// one for every record in it, including the ones nobody has written yet.
func typesBindCollection(root string, args []string) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("bind-collection", flag.ContinueOnError)
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo type bind-collection <collection> <type>")}
	}
	coll, typeName := pos[0], pos[1]

	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	if err := st.BindCollection(coll, typeName); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	w.Human("every record in %s must now satisfy %s\n", coll, typeName)

	// What is already there is not re-validated, and saying so matters. The
	// store is append-only: records written before the binding stay exactly as
	// they were, and a binding that silently implied otherwise would be a
	// claim about history it cannot make.
	w.Human("  %srecords written before now are unchanged; this applies to "+
		"the next write%s\n", dim, reset)
	return nil
}

func typesBind(root string, args []string) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("bind", flag.ContinueOnError)
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo type bind <page> <type>")}
	}
	page, typeName := pos[0], pos[1]

	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	if err := st.Bind(page, typeName); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	w.Human("%s must now satisfy %s\n", page, typeName)

	// Say straight away whether it currently does. A binding whose effect is
	// only felt at the next write is a binding people find out about at the
	// worst moment.
	pages, err := draftPages(root)
	if err != nil {
		return nil
	}
	if body, ok := pages[page]; ok {
		if problems := st.Check(page, body); len(problems) > 0 {
			w.Human("  %sit does not yet:%s\n", yellow, reset)
			for _, p := range problems {
				w.Human("    %s\n", p)
			}
			w.Human("  %sthe next write to this page will be refused until it does%s\n",
				dim, reset)
		}
	}
	return nil
}

// typesUnbind is the browser's Unbind on Types, from the command line. A page
// bound to a type is refused removal until the binding is cleared (so a later
// page of the same name is not silently bound to something nobody chose), and
// without this the terminal had no way to clear it.
func typesUnbind(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("unbind", flag.ContinueOnError)
	if err := parseOnce(fs, flags); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo type unbind <page>")}
	}
	page := pos[0]
	// Asked about the page as well as the whole site, as binding it is. A
	// page of no type is in reach of every limit to some types
	// (auth.Scope.AllowsType), so a token issued `--types policy`, asked
	// about the whole site alone, unbound the product page and then wrote it.
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActPublish, pageResource(page)); err != nil {
		return err
	}
	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	if _, bound := st.Bound[page]; !bound {
		return errNotFound{fmt.Errorf("%s was not bound to anything", page)}
	}
	delete(st.Bound, page)
	if err := st.Save(); err != nil {
		return err
	}
	record(root, caller.auditRecord("type.unbind", page, audit.Success, nil))
	w.Human("%s no longer has to satisfy a type\n", page)
	return nil
}

func typesCheck(root string) error {
	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	pages, err := draftPages(root)
	if err != nil {
		return err
	}
	failures := st.Gate(pages)
	// Bindings to a page the draft does not have. Nothing fails against
	// them, so they used to be listed as ok, which is how a page removed from
	// the terminal left its binding behind with nothing to say so. Not a
	// failure: a binding on its own breaks nothing, but a later page of the
	// same name is bound to something nobody chose.
	missing := []string{}
	for page := range st.Bound {
		if _, there := pages[page]; !there {
			missing = append(missing, page)
		}
	}
	sort.Strings(missing)

	if w.Mode == out.JSON {
		w.JSON(map[string]any{
			"bound":    len(st.Bound),
			"failures": failures,
			"missing":  missing,
			"valid":    len(failures) == 0,
		})
		if len(failures) > 0 {
			return errBlocked{fmt.Errorf("%d page(s) do not satisfy their type",
				len(failures))}
		}
		return nil
	}

	if len(st.Bound) == 0 {
		w.Human("no page is bound to a type\n")
		w.Human("  %squilzo type bind <page> <type>%s\n", dim, reset)
		return nil
	}
	names := make([]string, 0, len(st.Bound))
	for p := range st.Bound {
		names = append(names, p)
	}
	sort.Strings(names)

	failed := map[string]schema.Failure{}
	for _, f := range failures {
		failed[f.Page] = f
	}
	for _, page := range names {
		if _, there := pages[page]; !there {
			w.Human("  %smissing%s %-18s %s%s, and there is no such page (quilzo type unbind %s)%s\n",
				yellow, reset, page, dim, st.Bound[page], page, reset)
			continue
		}
		f, bad := failed[page]
		if !bad {
			w.Human("  %sok%s     %-18s %s%s%s\n",
				green, reset, page, dim, st.Bound[page], reset)
			continue
		}
		w.Human("  %sfails%s  %-18s %s%s%s\n",
			red, reset, page, dim, st.Bound[page], reset)
		for _, p := range f.Problems {
			w.Human("         %s\n", p)
		}
	}
	if len(failures) > 0 {
		return errBlocked{fmt.Errorf("%d page(s) do not satisfy their type",
			len(failures))}
	}
	return nil
}

func draftPages(root string) (map[string]any, error) {
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	_, pages, err := draftOrLive(s)
	return pages, err
}

// draftOrLive is draftPages with the commit the pages were read from, the
// empty string for a store with neither a draft nor anything live, for a
// writer that changes some of them and writes the set back
// (site.SaveDraftOver).
func draftOrLive(s *store.Store) (string, map[string]any, error) {
	ref := s.GetRef(site.RefDraft)
	if ref == "" {
		ref = s.GetRef(site.RefLive)
	}
	if ref == "" {
		return "", map[string]any{}, nil
	}
	pages, err := site.PagesAt(s, ref)
	return ref, pages, err
}

// draftRead is the draft's pages and the commit they were read from, for a
// command that changes some of them and writes the set back
// (site.SaveDraftOver).
//
// One read of the ref for both. The section and move commands read the
// pages and then took the draft as it was when they wrote as their base,
// which checks nothing: a save that landed in between was simply dropped by
// the write, and the command said it had done what it was asked.
//
// No draft is the error reading one gives (site.PagesAt), which says how to
// start one; these commands change a draft, so what is live does not stand
// in for it.
func draftRead(s *store.Store) (string, map[string]any, error) {
	base := s.GetRef(site.RefDraft)
	if base == "" {
		_, err := site.PagesAt(s, site.RefDraft)
		return "", nil, err
	}
	pages, err := site.PagesAt(s, base)
	return base, pages, err
}

// recordGate is gateWrite's counterpart for records.
//
// Pages go through gateWrite; records go through collection.Put, which takes
// this. Two functions rather than one because the two are validated against
// different bindings — a page names its type, a collection names one for every
// record in it — and a single function taking either would have to be told
// which, by a caller who might be wrong.
func recordGate(root string) collection.Check {
	return schema.RecordGate(func() (*schema.Store, error) {
		return schema.Load(root)
	})
}

// gateWrite is the check every write path in this binary goes through.
//
// One function, called from `add` and from the MCP write operation, because a
// validation rule that lives in one command is a rule about that command. The
// same object is used by the admin server through a function field, so the web
// UI cannot drift from the CLI either.
func gateWrite(root string, pages map[string]any) (*schema.Store, error) {
	st, err := schema.Load(root)
	if err != nil {
		return nil, err
	}

	// publish.require_types was in the settings table with an SI-10 mapping,
	// an OWASP mapping, a rationale — "the store is immutable, so an invalid
	// page that lands in it is in the history for good" — and a Weaker rule
	// demanding a written reason before it is turned off. Nothing read it, so
	// `quilzo config set publish.require_types false --reason "…"` collected
	// the reason, recorded the risk acceptance, reported success, and changed
	// nothing at all.
	//
	// Honoured now, in the one direction that means anything: the default is
	// on and the check is on, so only the off value does work. That is the
	// same shape as publish.require_a11y, and it is what the table's Weaker
	// ceremony exists for — an operator who has written down why gets the
	// behaviour they asked for, and one who has not cannot reach it.
	//
	// Still recorded. A page stored without being validated is exactly what
	// schema.Binding's absence is supposed to mean, so nothing is written
	// down as checked; skipping RecordAll is the honest half of honouring
	// this, and adminwiring.go already states the invariant: unrecorded reads
	// as unvalidated, which is the safe way round.
	if cfg, cerr := loadConfig(root); cerr == nil && cfg != nil &&
		!cfg.Bool("publish.require_types") {
		return st, nil
	}

	failures := st.Gate(pages)
	if len(failures) == 0 {
		st.RecordAll(pages, time.Now())
		return st, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%d page(s) do not satisfy their content type:", len(failures))
	for _, f := range failures {
		fmt.Fprintf(&b, "\n  %s", f)
	}
	return nil, errBlocked{fmt.Errorf("%s", b.String())}
}

// cmdTypeExample prints a definition that works.
//
// Added because a content type could not be discovered from the tool. The
// obvious guess is JSON Schema's vocabulary — "type" for a field's type, "max"
// for a bound — and both are wrong here: the keys are "kind" and "max_len".
// The error said what this is not ("this is not JSON Schema") and never said
// what it is, so the only route to a working definition was reading the Go
// struct tags.
//
// An extensibility feature nobody can use is not an extensibility feature.
// cmdTypeStub prints what a new record of a type starts as.
//
// A record, not a type definition — which is what `type example` prints, and
// the two are a step apart: one is the declaration, this is the first thing
// somebody writes against it. Piped, so the shape does not have to be retyped:
//
//	quilzo type stub product > new.json
//	quilzo records add products --from new.json
func cmdTypeStub(root string, args []string) error {
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errMisused{fmt.Errorf("usage: quilzo type stub <type>\n" +
			"  quilzo type list  names them")}
	}
	st, err := schema.Load(root)
	if err != nil {
		return err
	}
	if st.Registry == nil {
		return fmt.Errorf("this store has no types yet")
	}
	t, ok := st.Registry.Get(args[0])
	if !ok {
		return errNotFound{fmt.Errorf("there is no type called %q; `quilzo type list` "+
			"names them", args[0])}
	}
	body, err := json.MarshalIndent(t.Blank(), "", "  ")
	if err != nil {
		return err
	}
	// The record on stdout alone, so a redirect produces a file the add
	// command accepts. The guidance goes to stderr, for the same reason
	// `type example` does it.
	fmt.Println(string(body))
	var required []string
	for _, f := range t.Fields {
		if f.Required {
			required = append(required, f.Name)
		}
	}
	if len(required) > 0 {
		fmt.Fprintf(os.Stderr, "\n%smust be filled in: %s%s\n",
			noteDim, strings.Join(required, ", "), noteReset)
	}
	fmt.Fprintf(os.Stderr, "%squilzo type stub %s > new.json && quilzo "+
		"records add COLLECTION --from new.json%s\n", noteDim, args[0], noteReset)
	return nil
}

func cmdTypeExample(args []string) error {
	// One name for the type, and a word after it is not dropped.
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	name := "article"
	if len(args) > 0 {
		name = args[0]
	}
	t := schema.Type{
		Name:        name,
		Description: "A single piece of writing.",
		Fields: []schema.Field{
			{Name: "title", Kind: schema.Text, Required: true, MaxLen: 80,
				Label: "Headline", Help: "Shown in search results and tabs."},
			{Name: "slug", Kind: schema.Slug, Required: true},
			{Name: "published", Kind: schema.Date},
			{Name: "body", Kind: schema.LongText, Required: true, MinLen: 1},
			{Name: "section", Kind: schema.Choice,
				Choices: []string{"news", "opinion", "review"}},
			{Name: "tags", Kind: schema.List, MaxLen: 8},
			// image, not hero: hero is reserved for the arrangement every
			// page may carry, and an example declaring it stopped compiling
			// the day it became reserved.
			{Name: "image", Kind: schema.URL},
			{Name: "image_alt", Kind: schema.Text, AltFor: "image",
				Help: "What the image conveys, for a reader who cannot see it."},
			{Name: "featured", Kind: schema.Boolean},
			{Name: "reading_minutes", Kind: schema.Number},
		},
	}
	if err := schema.Compile(t); err != nil {
		// If this ever fires, the example in the tool has drifted from what
		// the tool accepts, which is worse than having no example.
		return fmt.Errorf("the built-in example no longer compiles: %w", err)
	}
	body, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	// The definition goes to stdout on its own so that `quilzo type example >
	// article.json` produces a file that `quilzo type add` accepts. The
	// guidance goes to stderr for the same reason.
	fmt.Println(string(body))
	fmt.Fprintf(os.Stderr, "\n%severy kind: %s%s\n", noteDim,
		strings.Join(schema.Kinds(), ", "), noteReset)
	fmt.Fprintf(os.Stderr, "%sno pattern, $ref, oneOf or nesting, deliberately%s\n",
		noteDim, noteReset)
	fmt.Fprintf(os.Stderr, "%squilzo type example > %s.json && quilzo type "+
		"add %s.json%s\n", noteDim, name, name, noteReset)
	return nil
}
