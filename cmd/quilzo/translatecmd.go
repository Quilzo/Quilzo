// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/translate"
)

// Translation by a model, reviewed by a person.
//
// `quilzo lang translate` drafts a page in another language into the
// draft, never live. Each sentence a person approved before comes from
// the translation memory and is not sent anywhere; the rest go to a model
// through the site's model gateway and nothing else, so a site whose route
// is a model on its own machine keeps its text there. The draft is marked
// with what made it: a model, named as the gateway named the one that
// answered; the memory, which is people's approved words; or both.
//
// Publishing then asks two things of a translation (translationGate):
//
//   - in a language with a reviewer (`quilzo lang reviewer fr dana`), that
//     the reviewer, a person, reviewed the page as it is, byte for byte;
//   - that nothing the glossary says is broken, unless a person reviewed
//     the page with the finding in front of them and published it anyway,
//     since a reviewer may know better than a list of words.
//
// The review is one act, `quilzo lang review PAGE LOCALE`: the locale's
// review, the EU AI Act's review of a page a model wrote (aiact.go), and
// the approved sentences kept in the memory.

// memoryPath is where the translation memory is kept.
func memoryPath(root string) string { return filepath.Join(root, "translation-memory.json") }

// loadMemory reads the translation memory; none is an empty one.
func loadMemory(root string) (*translate.Memory, error) {
	m := &translate.Memory{}
	return m, loadJSON(memoryPath(root), m)
}

// changeMemory changes the memory as it is stored now, under its lock:
// two reviews at once each keep their sentences.
func changeMemory(root string, change func(*translate.Memory) error) error {
	return atomicfile.Update(memoryPath(root), change)
}

// changeLocales changes the languages as they are stored now, under the
// file's lock: what a translation or a review records is worked out again
// on what is there, so it is never written over somebody's change.
func changeLocales(root string, change func(*i18n.Config) error) error {
	return atomicfile.Update(localesPath(root), change)
}

// errNoLanguages is a site that has not said what language it is in.
func errNoLanguages() error {
	return fmt.Errorf("no languages are configured; run `quilzo lang init`")
}

// changeSiteLocales is changeLocales for a site that has languages.
func changeSiteLocales(root string, change func(*i18n.Config) error) error {
	return changeLocales(root, func(c *i18n.Config) error {
		if c.Default == "" {
			return errNoLanguages()
		}
		return change(c)
	})
}

// personDecides refuses anybody but a person, and records that it did.
func personDecides(root string, caller *Caller, action, resource, why string) error {
	if caller.Kind == audit.KindHuman && caller.Actor == "" {
		return nil
	}
	record(root, caller.auditRecord(action, resource, audit.Denied, map[string]string{"reason": "not a person"}))
	return errBlocked{errors.New(why)}
}

// mayReadTranslation says of each page whether caller may read both it, as
// it is stored, and the page it was made from: what is listed about a
// translation quotes both.
func mayReadTranslation(root string, caller *Caller, cfg *i18n.Config) (func(stored string) bool, error) {
	may, err := pageCheck(root, caller, auth.ActView)
	if err != nil {
		return nil, err
	}
	return func(stored string) bool {
		_, page := cfg.Split(stored)
		return may(stored) && may(page)
	}, nil
}

// typedFor is what a page's content type says of its fields: which are
// text a reader reads. Nil when it has none.
func typedFor(root, page string) translate.Typed {
	st, err := schema.Load(root)
	if err != nil || st == nil {
		return nil
	}
	name, ok := st.Bound[page]
	if !ok {
		return nil
	}
	t, ok := st.Registry.Get(name)
	if !ok {
		return nil
	}
	out := translate.Typed{}
	for _, f := range t.Fields {
		out[f.Name] = f.Kind == schema.Text || f.Kind == schema.LongText
	}
	return out
}

// translationAsk is how a translation asks a model: through the site's
// model gateway, charged to "translate" and to whoever set it off, and
// never otherwise. why says what is missing when it cannot.
func translationAsk(root string, caller *Caller) (ask translate.Ask, why string) {
	gw, _, err := modelGateway(root)
	if err != nil {
		return nil, "the model gateway could not be read: " + err.Error()
	}
	const add = "a translation asks a model only through the site's model gateway, and %s: quilzo gateway " +
		"route add NAME --url URL --model M (a model on this machine keeps the text here)"
	if gw == nil {
		return nil, fmt.Sprintf(add, "this site has no route")
	}
	var payers []string
	switch {
	case caller != nil && caller.run != nil:
		payers = append(payers, "agent:"+caller.run.Manifest().Name)
		if caller.runFor != "" {
			payers = append(payers, "person:"+caller.runFor)
		}
	default:
		payers = personConsumer(caller)
	}
	m, ok := gw.For("translate", payers...).(interface {
		Serves() (route, model string)
		CompleteAnswered(context.Context, string, string) (string, string, assist.Usage, int64, error)
	})
	if !ok {
		return nil, "the model gateway does not say which model answered, and a translation's record has to"
	}
	if route, _ := m.Serves(); route == "" {
		return nil, fmt.Sprintf(add, "it has no route that can answer now")
	}
	return func(ctx context.Context, system, user string) (string, string, error) {
		answer, model, used, cost, err := m.CompleteAnswered(ctx, system, user)
		caller.chargeRun(used, cost)
		return answer, model, err
	}, ""
}

// translated is one page drafted in one language.
type translated struct {
	Page   string      `json:"page"`
	Locale i18n.Locale `json:"locale"`
	// Stored is the translation's own name, fr/about.
	Stored string                `json:"stored"`
	Commit string                `json:"commit"`
	Source provenance.SourceType `json:"digital_source_type"`
	Model  string                `json:"model,omitempty"`
	// The sentences: how many, and where each came from.
	Sentences    int      `json:"sentences"`
	FromMemory   int      `json:"from_memory"`
	FromModel    int      `json:"from_model"`
	Untranslated int      `json:"untranslated,omitempty"`
	Calls        int      `json:"model_calls"`
	Left         []string `json:"left,omitempty"`
	// Findings are what the glossary says of the draft.
	Findings []translate.Finding `json:"glossary,omitempty"`
	// Reviewer is the person whose review it publishes after, if the
	// language has one.
	Reviewer string `json:"reviewer,omitempty"`
}

// errTheirWords is a translation a person wrote, or changed since it was
// drafted, that nobody has reviewed: drafting it again would put a model's
// words where theirs are.
var errTheirWords = errors.New("holds a person's words that are not in the translation memory")

// translatePage drafts page in l into the draft, for caller. replace lets
// it draft over a translation a person wrote.
func translatePage(ctx context.Context, root string, s *store.Store, caller *Caller,
	page string, l i18n.Locale, replace bool) (translated, error) {

	cfg, err := loadLocales(root)
	if err != nil {
		return translated{}, err
	}
	if cfg == nil {
		return translated{}, errNoLanguages()
	}
	switch {
	case l == cfg.Default:
		return translated{}, errMisused{fmt.Errorf("%s is the language translations are made from", l)}
	case !cfg.Has(l):
		return translated{}, errNotFound{fmt.Errorf("%s is not one of this site's languages: quilzo lang add %s", l, l)}
	}
	if from, rest := cfg.Split(page); from != cfg.Default {
		return translated{}, errMisused{fmt.Errorf("%s is the %s translation of %s; name the page as %s has it: %s",
			page, from, rest, cfg.Default, rest)}
	}
	stored := cfg.Path(page, l)
	// The page it is made from is read, and what it says comes back in the
	// other language: somebody who may not read it may not have it drafted.
	if err := authorise(root, caller, auth.ActView, pageResource(page)); err != nil {
		return translated{}, err
	}
	if err := authorise(root, caller, auth.ActEditDraft, pageResource(stored)); err != nil {
		return translated{}, err
	}

	if why := refusedToModel(root, stored, nil, nil); why != "" {
		return translated{}, errBlocked{errors.New(why)}
	}

	// The pages and the commit they were read from, before a model is
	// asked: what is written is merged with whatever landed while it
	// thought (site.SaveDraftOver).
	base, pages, err := draftOrLive(s)
	if err != nil {
		return translated{}, err
	}
	src, ok := pages[page]
	if !ok {
		return translated{}, errNotFound{fmt.Errorf("there is no %s to translate from", page)}
	}
	if site.IsScript(src) {
		return translated{}, errMisused{fmt.Errorf("%s is a script, which is code and is not translated", page)}
	}
	ids, err := site.PageIDsAt(s, base)
	if err != nil {
		return translated{}, err
	}
	if now, there := ids[stored]; there && !replace {
		t, _ := cfg.Recorded(page, l)
		if asDrafted := t.Drafted != nil && t.Drafted.Hash == now; !asDrafted && !t.Reviewed(now) {
			return translated{}, errBlocked{fmt.Errorf("%s %w, and drafting it again would replace them. Review it "+
				"first and its sentences are kept and reused: quilzo lang review %s %s. Or replace it: --replace",
				stored, errTheirWords, page, l)}
		}
	}
	mem, err := loadMemory(root)
	if err != nil {
		return translated{}, err
	}
	// The memory costs nothing; a model is the store's to spend, and is
	// asked for by whoever may. Without one, a page whose every sentence
	// was approved before is still drafted.
	var ask translate.Ask
	why := "you may not use models here"
	if authorise(root, caller, auth.ActUseModels, "/") == nil {
		ask, why = translationAsk(root, caller)
	}
	typed := typedFor(root, page)
	res, err := translate.Draft(ctx, translate.Request{Body: src, Typed: typed, From: cfg.Default, To: l,
		Terms: cfg.Terms(l), Memory: mem, Ask: ask})
	if errors.Is(err, translate.ErrNeedsModel) {
		return translated{}, errBlocked{fmt.Errorf("%s: %w; %s", page, err, why)}
	}
	if errors.Is(err, translate.ErrNothingUsable) {
		return translated{}, errBlocked{fmt.Errorf("%s is not drafted in %s: %w", page, l, err)}
	}
	if err != nil {
		return translated{}, fmt.Errorf("%s into %s: %w", page, l, err)
	}

	if why := writeLimits(root, caller, stored, res.Body); why != "" {
		return translated{}, errBlocked{fmt.Errorf("%s: %s", stored, why)}
	}
	pages[stored] = res.Body
	types, err := gateWrite(root, pages)
	if err != nil {
		return translated{}, err
	}
	who := caller.writesFor()
	cid, _, err := site.SaveDraftOver(s, pages, fmt.Sprintf("lang: translate %s into %s", page, l), who, base)
	if err != nil {
		return translated{}, conflictError(err, []string{stored})
	}
	if err := types.Keep(nil); err != nil {
		return translated{}, err
	}
	after, err := site.PageIDsAt(s, cid)
	if err != nil {
		return translated{}, err
	}
	hash := after[stored]
	model := strings.Join(res.Models, ", ")

	rec := translationRecord(res, hash, who, page, cfg.Default, l)
	if err := changeProvenance(root, func(idx *provenance.Index) error { return idx.Set(stored, rec) }); err != nil {
		// Written and unmarked is what this exists to prevent; said loudly.
		return translated{}, fmt.Errorf("%s was drafted but its provenance could not be recorded (%w); "+
			"do not publish it until `quilzo provenance check` is clean", stored, err)
	}
	now := time.Now()
	if err := changeLocales(root, func(c *i18n.Config) error {
		c.Record(page, l, ids[page], who, now)
		c.Translation(page, l).Drafted = &i18n.Drafted{Hash: hash, Model: model,
			FromMemory: res.FromMemory, FromModel: res.FromModel, At: now.Unix()}
		return nil
	}); err != nil {
		return translated{}, err
	}

	detail := map[string]string{"page": page, "locale": string(l), "commit": short(cid),
		"sentences": fmt.Sprint(res.Sentences), "from_memory": fmt.Sprint(res.FromMemory),
		"from_model": fmt.Sprint(res.FromModel), "on_behalf_of": who}
	if res.FromModel > 0 {
		// A model wrote the words, and is recorded as the one that did, as
		// the writing assistant's are (assist.go).
		record(root, audit.Record{Action: "lang.translate", Resource: "/" + stored, Outcome: audit.Success,
			Principal: "translator", Kind: audit.KindAI, Model: model, Verified: caller.Verified, Detail: detail})
	} else {
		record(root, caller.auditRecord("lang.translate", "/"+stored, audit.Success, detail))
	}

	return translated{Page: page, Locale: l, Stored: stored, Commit: cid, Source: rec.SourceType, Model: model,
		Sentences: res.Sentences, FromMemory: res.FromMemory, FromModel: res.FromModel,
		Untranslated: res.Untranslated, Calls: res.Calls, Left: res.Left,
		Findings: translate.CheckGlossary(cfg.Terms(l), l, src, res.Body, typed),
		Reviewer: cfg.Reviewers[l]}, nil
}

// translationRecord is the provenance of a drafted translation, said as
// it was made. A model wrote every sentence: generated. Some came from
// the memory: a model's sentences among people's. Every one came from the
// memory: people's approved words, put together by this program, and no
// model's; marked as a person's, with who approved them in its note.
func translationRecord(res translate.Result, hash, author, page string, from, to i18n.Locale) provenance.Record {
	model := strings.Join(res.Models, ", ")
	rec := provenance.Record{ContentHash: hash, Author: author,
		Instruction: fmt.Sprintf("translate %s from %s into %s", page, from, to)}
	var said []string
	if res.FromModel > 0 {
		who := model
		if who == "" {
			who = "a model the gateway did not name"
		}
		said = append(said, fmt.Sprintf("%d of %d sentence(s) written by %s through the site's model gateway",
			res.FromModel, res.Sentences, who))
	}
	if res.FromMemory > 0 {
		said = append(said, fmt.Sprintf("%d of %d from the translation memory, approved by %s",
			res.FromMemory, res.Sentences, strings.Join(res.Approvers, ", ")))
	}
	if res.Untranslated > 0 {
		said = append(said, fmt.Sprintf("%d left in %s, as the model's answer could not be used", res.Untranslated, from))
	}
	switch {
	case res.FromModel > 0 && res.FromMemory == 0 && res.Untranslated == 0:
		rec.SourceType, rec.Model = provenance.TrainedAlgorithmicMedia, model
	case res.FromModel > 0:
		rec.SourceType, rec.Model = provenance.CompositeWithTrainedAlgorithmicMedia, model
	case res.FromMemory > 0:
		rec.SourceType = provenance.HumanEdits
	default:
		rec.SourceType = provenance.AlgorithmicMedia
		said = append(said, "nothing in it a reader reads, so it is the source's, copied")
	}
	rec.Note = "translated: " + strings.Join(said, "; ")
	return rec
}

// langTranslate is `quilzo lang translate PAGE --to LOCALE`, and with
// --all every page missing or stale in that language, or in every one.
func langTranslate(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("translate", flag.ContinueOnError)
	to := fs.String("to", "", "the language to draft it in; with --all and no --to, every language the site has")
	all := fs.Bool("all", false, "every page that is missing or stale in the language")
	replace := fs.Bool("replace", false, "draft over a translation a person wrote or changed, which is otherwise left as it is")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if (len(pos) == 1) == *all || (!*all && *to == "") {
		return errMisused{fmt.Errorf("usage: quilzo lang translate PAGE --to LOCALE [--replace], or quilzo lang translate --all [--to LOCALE] [--replace]")}
	}
	cfg, err := loadLocales(root)
	if err != nil {
		return err
	}
	if cfg == nil {
		return errNoLanguages()
	}
	var locales []i18n.Locale
	if *to != "" {
		l, err := i18n.ParseLocale(*to)
		if err != nil {
			return errMisused{err}
		}
		locales = append(locales, l)
	} else {
		for _, l := range cfg.Locales {
			if l != cfg.Default {
				locales = append(locales, l)
			}
		}
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	type job struct {
		page string
		l    i18n.Locale
	}
	var jobs []job
	if *all {
		states, err := translationStates(s, cfg)
		if err != nil {
			return err
		}
		want := map[i18n.Locale]bool{}
		for _, l := range locales {
			if l == cfg.Default || !cfg.Has(l) {
				return errMisused{fmt.Errorf("%s is not one of the languages this site translates into", l)}
			}
			want[l] = true
		}
		// Every page the caller may read and draft: one that a deny keeps
		// from them is not theirs to have translated, or to be told about.
		reads, err := pageCheck(root, caller, auth.ActView)
		if err != nil {
			return err
		}
		edits, err := pageCheck(root, caller, auth.ActEditDraft)
		if err != nil {
			return err
		}
		for _, st := range states {
			if want[st.Locale] && (st.Status == i18n.Missing || st.Status == i18n.Stale) &&
				reads(st.Page) && edits(cfg.Path(st.Page, st.Locale)) {
				jobs = append(jobs, job{st.Page, st.Locale})
			}
		}
	} else {
		jobs = append(jobs, job{pos[0], locales[0]})
	}

	done, left := []translated{}, []string{}
	patient := assist.Patient(context.Background())
	for _, j := range jobs {
		tr, err := translatePage(patient, root, s, caller, j.page, j.l, *replace)
		if *all && errors.Is(err, errTheirWords) {
			left = append(left, cfg.Path(j.page, j.l))
			if w.Mode != out.JSON {
				w.Human("%s%s%s left as it is: %v\n", bold, cfg.Path(j.page, j.l), reset, err)
			}
			continue
		}
		if err != nil {
			// What was drafted before it stopped is in the draft whatever
			// happens next, so it is said in either form.
			if len(done) > 0 && !w.JSON(map[string]any{"translated": done, "left": left}) {
				w.Human("  %sstopped at %s in %s; what is above was drafted%s\n", dim, j.page, j.l, reset)
			}
			return err
		}
		done = append(done, tr)
		if w.Mode != out.JSON {
			printTranslated(tr)
		}
	}
	if w.JSON(map[string]any{"translated": done, "left": left}) {
		return nil
	}
	if len(jobs) == 0 {
		w.Human("nothing is missing or stale\n")
		return nil
	}
	if len(done) == 0 {
		return nil
	}
	w.Human("\n  %sin the draft, not live; review each: quilzo lang review PAGE LOCALE%s\n", dim, reset)
	return nil
}

func printTranslated(tr translated) {
	w.Human("%s%s%s drafted in %s from %s\n", bold, tr.Stored, reset, tr.Locale, tr.Page)
	switch {
	case tr.Sentences == 0:
		w.Human("  %snothing in it to translate; copied as it is%s\n", dim, reset)
	default:
		w.Human("  %d sentence(s): %d from the translation memory, %d written by %s\n",
			tr.Sentences, tr.FromMemory, tr.FromModel, otherwise(tr.Model, "no model"))
	}
	w.Human("  %smarked %s%s\n", dim, tr.Source.Describe(), reset)
	for _, l := range tr.Left {
		w.Human("  %sleft as it was: %s%s\n", yellow, l, reset)
	}
	for _, f := range tr.Findings {
		w.Human("  %sglossary: %s%s\n", yellow, f, reset)
	}
	if tr.Reviewer != "" {
		w.Human("  %spublishes after %s, the reviewer for %s, has reviewed it%s\n", dim, tr.Reviewer, tr.Locale, reset)
	}
}

func otherwise(s, none string) string {
	if strings.TrimSpace(s) == "" {
		return none
	}
	return s
}

// translationStates is lang check's answer about the draft, or what is
// live when there is no draft.
func translationStates(s *store.Store, cfg *i18n.Config) ([]i18n.State, error) {
	ref := site.RefDraft
	if s.GetRef(ref) == "" {
		ref = site.RefLive
	}
	tree, err := translatable(s, ref)
	if err != nil {
		return nil, err
	}
	return statesOf(cfg, tree), nil
}

// translatable is the pages a site's languages are about, by name and
// object id: every one but the scripts.
func translatable(s *store.Store, ref string) (map[string]string, error) {
	tree, err := pageHashes(s, ref)
	if err != nil {
		return nil, err
	}
	return site.WithoutScripts(s, tree)
}

// statesOf is where each page of tree stands in each language.
func statesOf(cfg *i18n.Config, tree map[string]string) []i18n.State {
	sources, present := map[string]string{}, map[string]bool{}
	for stored, oid := range tree {
		present[stored] = true
		if l, page := cfg.Split(stored); l == cfg.Default {
			sources[page] = oid
		}
	}
	return cfg.Check(sources, present)
}

// -- the glossary ------------------------------------------------------------

// langGlossary is `quilzo lang glossary`: list, keep TERM, set TERM --locale
// L --as WORD, remove TERM.
func langGlossary(root string, args []string) error {
	if len(args) == 0 || args[0] == "list" {
		if len(args) > 1 {
			return noArguments(args[1:])
		}
		cfg, err := loadLocales(root)
		if err != nil {
			return err
		}
		if cfg == nil {
			return errNoLanguages()
		}
		if w.JSON(map[string]any{"glossary": glossaryOf(cfg)}) {
			return nil
		}
		if len(cfg.Glossary) == 0 {
			w.Human("the glossary is empty\n")
			w.Human("  %squilzo lang glossary keep NAME — a name every translation keeps as it is%s\n", dim, reset)
			return nil
		}
		for _, t := range cfg.Glossary {
			in := otherwise(string(t.Locale), "every language")
			if t.Kept() {
				w.Human("  %-24s kept as it is, in %s\n", t.Term, in)
			} else {
				w.Human("  %-24s %s, in %s\n", t.Term, t.As, in)
			}
		}
		return nil
	}
	verb := args[0]
	pos, flags := leadingArgs(args[1:], 1)
	fs := flag.NewFlagSet("glossary "+verb, flag.ContinueOnError)
	locale := fs.String("locale", "", "the language the entry is for; a kept term with none is kept in every language")
	as := fs.String("as", "", "the translation required")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo lang glossary keep TERM [--locale L] | set TERM --locale L --as WORD | remove TERM [--locale L]")}
	}
	var l i18n.Locale
	if *locale != "" {
		parsed, err := i18n.ParseLocale(*locale)
		if err != nil {
			return errMisused{err}
		}
		l = parsed
	}
	said, cfg, err := changeGlossary(root, resolveCaller(root, flagToken), verb, i18n.Term{Term: pos[0], Locale: l, As: *as})
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"glossary": glossaryOf(cfg)}) {
		return nil
	}
	w.Human("%s\n", said)
	w.Human("  %severy drafted translation is checked against it, and the translator is told it%s\n", dim, reset)
	return nil
}

// glossaryOf is the glossary as a list, empty rather than null.
func glossaryOf(cfg *i18n.Config) []i18n.Term {
	return append([]i18n.Term{}, cfg.Glossary...)
}

// changeGlossary keeps, sets or removes one term for caller, and says what
// it did, in the words both the command and the Languages screen use.
//
// The glossary decides what a translation is refused for, so a person
// changes it: an agent that could take a term out could publish past it.
func changeGlossary(root string, caller *Caller, verb string, t i18n.Term) (said string, cfg *i18n.Config, err error) {
	if err := personDecides(root, caller, "lang.glossary", "/", "the glossary says what a translation is refused for, so a "+
		"person changes it: an agent's or a program's credential is not somebody"); err != nil {
		return "", nil, err
	}
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return "", nil, err
	}
	t.Term, t.As = strings.TrimSpace(t.Term), strings.TrimSpace(t.As)
	in := otherwise(string(t.Locale), "every language")
	switch verb {
	case "keep":
		if t.As != "" {
			return "", nil, errMisused{fmt.Errorf("a kept term is kept as it is written; a translation is `glossary set TERM --locale L --as WORD`")}
		}
		said = fmt.Sprintf("%q is kept as it is written, in %s", t.Term, in)
	case "set":
		if t.As == "" {
			return "", nil, errMisused{fmt.Errorf("say what it is translated as: --as WORD")}
		}
		said = fmt.Sprintf("%q is translated as %q in %s", t.Term, t.As, in)
	case "remove", "rm":
		verb = "remove"
		said = fmt.Sprintf("%q is out of the glossary for %s", t.Term, in)
	default:
		return "", nil, errMisused{fmt.Errorf("unknown glossary command %q; try list, keep, set or remove", verb)}
	}
	if err := changeSiteLocales(root, func(c *i18n.Config) error {
		cfg = c
		if verb == "remove" {
			if !c.RemoveTerm(t.Term, t.Locale) {
				return errNotFound{fmt.Errorf("the glossary has no %q for %s", t.Term, in)}
			}
			return nil
		}
		if err := c.SetTerm(t); err != nil {
			return errMisused{err}
		}
		return nil
	}); err != nil {
		return "", nil, err
	}
	record(root, caller.auditRecord("lang.glossary", "/", audit.Success,
		map[string]string{"change": verb, "term": t.Term, "locale": string(t.Locale), "as": t.As}))
	return said, cfg, nil
}

// -- the memory ----------------------------------------------------------------

// langMemory is `quilzo lang memory [--locale L]`, what it holds, and
// `quilzo lang memory forget ID... | --locale L | --page P | --all`.
func langMemory(root string, args []string) error {
	forget := len(args) > 0 && args[0] == "forget"
	if forget {
		args = args[1:]
	}
	fs := flag.NewFlagSet("memory", flag.ContinueOnError)
	locale := fs.String("locale", "", "only the sentences of this language")
	page := fs.String("page", "", "only the sentences approved in this translated page, as it is stored (fr/about)")
	everything := fs.Bool("all", false, "with forget: every sentence the memory holds")
	var ids []string
	n := 0
	if forget {
		n = 1 << 10
	}
	if err := parseFlags(fs, args, &ids, n); err != nil {
		return err
	}
	var l i18n.Locale
	if *locale != "" {
		parsed, err := i18n.ParseLocale(*locale)
		if err != nil {
			return errMisused{err}
		}
		l = parsed
	}
	match := func(e translate.Entry) bool {
		return (l == "" || e.Locale == l) && (*page == "" || e.Page == *page)
	}
	if !forget {
		if *everything {
			return errMisused{fmt.Errorf("--all is for forget: the list is every sentence already")}
		}
		mem, err := loadMemory(root)
		if err != nil {
			return err
		}
		// Its sentences are pages' own words, so a page a deny keeps from
		// the caller is kept from them here too.
		may := func(string) bool { return true }
		if cfg, err := loadLocales(root); err != nil {
			return err
		} else if cfg != nil {
			if may, err = mayReadTranslation(root, resolveCaller(root, flagToken), cfg); err != nil {
				return err
			}
		}
		rows := []translate.Entry{}
		for _, e := range mem.Sorted() {
			if match(e) && may(e.Page) {
				rows = append(rows, e)
			}
		}
		if w.JSON(map[string]any{"entries": rows}) {
			return nil
		}
		if len(rows) == 0 {
			if l != "" || *page != "" {
				w.Human("nothing in the translation memory matches\n")
			} else {
				w.Human("the translation memory is empty\n")
			}
			w.Human("  %sa sentence is kept when a person reviews a translation: quilzo lang review PAGE LOCALE%s\n", dim, reset)
			return nil
		}
		for _, e := range rows {
			w.Human("%s%s%s %s  %s\n", dim, e.ID, reset, e.Locale, onOneLine(e.Source))
			w.Human("    %s\n", onOneLine(e.Target))
			drafted := ""
			if e.DraftedBy != "" {
				drafted = ", first drafted by " + e.DraftedBy
			}
			w.Human("    %sapproved by %s on %s in %s%s%s\n", dim, e.ApprovedBy,
				time.Unix(e.ApprovedAt, 0).UTC().Format("2 Jan 2006"), e.Page, drafted, reset)
		}
		w.Human("\n  %s%d sentence(s); quilzo lang memory forget ID takes one out%s\n", dim, len(rows), reset)
		return nil
	}

	if len(ids) == 0 && !*everything && l == "" && *page == "" {
		return errMisused{fmt.Errorf("usage: quilzo lang memory forget ID... | --locale L | --page P | --all")}
	}
	if len(ids) > 0 && (*everything || l != "" || *page != "") {
		return errMisused{fmt.Errorf("name sentences by their ids, or by --locale, --page or --all, not both")}
	}
	// A person's, as approving one is: what a translation reuses without
	// asking anybody is decided by people, and taking it out is too.
	caller := resolveCaller(root, flagToken)
	if err := personDecides(root, caller, "lang.memory.forget", "/", "the translation memory is changed by a person: "+
		"an agent's or a program's credential is not somebody"); err != nil {
		return err
	}
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return err
	}
	named := map[string]bool{}
	for _, id := range ids {
		named[strings.TrimSpace(id)] = true
	}
	var gone []translate.Entry
	if err := changeMemory(root, func(m *translate.Memory) error {
		gone = m.Forget(func(e translate.Entry) bool {
			if len(named) > 0 {
				return named[e.ID]
			}
			return match(e)
		})
		if len(gone) == 0 {
			return atomicfile.ErrUnchanged
		}
		return nil
	}); err != nil {
		return err
	}
	if len(named) > 0 && len(gone) < len(named) {
		found := map[string]bool{}
		for _, e := range gone {
			found[e.ID] = true
		}
		var missing []string
		for id := range named {
			if !found[id] {
				missing = append(missing, id)
			}
		}
		sort.Strings(missing)
		if len(gone) == 0 {
			return errNotFound{fmt.Errorf("the translation memory holds no %s", strings.Join(missing, ", "))}
		}
		if w.Mode != out.JSON {
			w.Human("  %snot in the memory: %s%s\n", dim, strings.Join(missing, ", "), reset)
		}
	}
	record(root, caller.auditRecord("lang.memory.forget", "/", audit.Success,
		map[string]string{"sentences": fmt.Sprint(len(gone)), "locale": string(l), "page": *page}))
	if w.JSON(map[string]any{"forgotten": gone}) {
		return nil
	}
	w.Human("forgot %d sentence(s); a translation asks a model for them again\n", len(gone))
	return nil
}

// -- the reviewer ----------------------------------------------------------------

// langReviewer is `quilzo lang reviewer`, every language's reviewer, and
// `quilzo lang reviewer LOCALE NAME | --none`, setting one.
func langReviewer(root string, args []string) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("reviewer", flag.ContinueOnError)
	none := fs.Bool("none", false, "the language has no reviewer, and its translations publish as any page does")
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) == 0 {
		if *none {
			return errMisused{fmt.Errorf("usage: quilzo lang reviewer LOCALE --none")}
		}
		cfg, err := loadLocales(root)
		if err != nil {
			return err
		}
		if cfg == nil {
			return errNoLanguages()
		}
		named := map[i18n.Locale]string{}
		for l, who := range cfg.Reviewers {
			named[l] = who
		}
		if w.JSON(map[string]any{"reviewers": named}) {
			return nil
		}
		for _, l := range cfg.Locales {
			if l == cfg.Default {
				continue
			}
			if named[l] == "" {
				w.Human("  %-10s %sno reviewer%s\n", l, dim, reset)
				continue
			}
			w.Human("  %-10s %s\n", l, named[l])
		}
		return nil
	}
	if (len(pos) == 2) == *none {
		return errMisused{fmt.Errorf("usage: quilzo lang reviewer LOCALE NAME, or quilzo lang reviewer LOCALE --none")}
	}
	l, err := i18n.ParseLocale(pos[0])
	if err != nil {
		return errMisused{err}
	}
	name := ""
	if !*none {
		if name = strings.TrimSpace(pos[1]); name == "" {
			return errMisused{fmt.Errorf("name the reviewer, or say --none")}
		}
	}
	said, err := setReviewer(root, resolveCaller(root, flagToken), l, name)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"locale": l, "reviewer": name}) {
		return nil
	}
	w.Human("%s\n", said)
	if name != "" {
		w.Human("  %sone publishes only after %s has reviewed it as it is: quilzo lang review PAGE %s%s\n", dim, name, l, reset)
	}
	return nil
}

// setReviewer names the person every translation into l waits for, or with
// no name says it waits for nobody.
//
// Who must read a language's translations before they go live is a rule
// about publishing, set as a count of approvals is (review require): by a
// person who may grant on the whole site.
func setReviewer(root string, caller *Caller, l i18n.Locale, name string) (string, error) {
	if err := personDecides(root, caller, "lang.reviewer", "/", "a language's reviewer is named by a person: an agent's "+
		"or a program's credential is not somebody"); err != nil {
		return "", err
	}
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return "", err
	}
	if name != "" {
		if why := notAReviewer(root, name); why != "" {
			return "", errBlocked{errors.New(why)}
		}
	}
	if err := changeSiteLocales(root, func(c *i18n.Config) error {
		switch {
		case l == c.Default:
			return errMisused{fmt.Errorf("%s is the language translations are made from; its pages are not translations", l)}
		case !c.Has(l):
			return errNotFound{fmt.Errorf("%s is not one of this site's languages: quilzo lang add %s", l, l)}
		}
		if name == "" {
			delete(c.Reviewers, l)
			return nil
		}
		if c.Reviewers == nil {
			c.Reviewers = map[i18n.Locale]string{}
		}
		c.Reviewers[l] = name
		return nil
	}); err != nil {
		return "", err
	}
	// The person named is under a key the log pseudonymises.
	detail := map[string]string{"locale": string(l), "change": "named"}
	if name == "" {
		detail["change"] = "none"
	} else {
		detail["subject"] = name
	}
	record(root, caller.auditRecord("lang.reviewer", "/", audit.Success, detail))
	if name == "" {
		return fmt.Sprintf("%s has no reviewer: its translations publish as any page does", l), nil
	}
	return fmt.Sprintf("%s reviews every translation into %s", name, l), nil
}

// notAReviewer says why name cannot review a language's translations, or
// "" when they can. A reviewer is a person: never an agent, and where the
// store grants access, somebody the policy names.
func notAReviewer(root, name string) string {
	if name == "" {
		return "a reviewer is named"
	}
	if strings.HasPrefix(name, agent.PrincipalPrefix) {
		return name + " is an agent, and a translation is reviewed by a person: an agent's say-so is " +
			"what a review exists not to be"
	}
	if !reviewerIsPerson(root)(name) {
		return name + " is not a person of this store: grant them a role first (quilzo auth grant " + name + " ...)"
	}
	return ""
}

// -- the review ----------------------------------------------------------------

// translationReview is what one review recorded.
type translationReview struct {
	Page     string              `json:"page"`
	Locale   i18n.Locale         `json:"locale"`
	Stored   string              `json:"stored"`
	Hash     string              `json:"sha256"`
	By       string              `json:"reviewed_by"`
	Findings []translate.Finding `json:"glossary,omitempty"`
	// AIAct says the same act was recorded as the page's EU AI Act review
	// (a model wrote some of it).
	AIAct bool `json:"ai_act_review"`
	// Stale says the source has changed since this was translated from it:
	// what was reviewed is still a translation of the earlier page.
	Stale bool `json:"stale,omitempty"`
	// Kept is how many approved sentences went into the memory, and
	// Unaligned how many could not be paired with the source.
	Kept      int `json:"kept_in_memory"`
	Unaligned int `json:"unaligned,omitempty"`
}

// reviewOptions are what a review was asked with.
type reviewOptions struct {
	Note string
	// Accept says the reviewer has seen the glossary's findings and
	// publishes the page with them. Seen, when it is not nil, is the
	// findings they were shown, by their Key: one that is not among them
	// is not accepted.
	Accept bool
	Seen   []string
	// Hash, when it is not empty, is the page's content as the reviewer
	// read it, and a draft that holds anything else is refused.
	Hash string
	// AIAct records the review as the page's EU AI Act review as well,
	// which provenance review has already done when it is the caller.
	AIAct bool
}

// reviewTranslation records that caller, a person, read stored, the
// translation of page into l, as the draft has it now, and approves it.
func reviewTranslation(root string, s *store.Store, caller *Caller, page string, l i18n.Locale,
	opt reviewOptions) (translationReview, error) {

	if err := personDecides(root, caller, "lang.reviewed", "/"+page, "a translation is reviewed by a person: a model's "+
		"or a program's credential is not somebody, and an agent is never a reviewer"); err != nil {
		return translationReview{}, err
	}
	cfg, err := loadLocales(root)
	if err != nil {
		return translationReview{}, err
	}
	if cfg == nil {
		return translationReview{}, errNoLanguages()
	}
	switch {
	case l == cfg.Default:
		return translationReview{}, errMisused{fmt.Errorf("%s is the language translations are made from", l)}
	case !cfg.Has(l):
		return translationReview{}, errNotFound{fmt.Errorf("%s is not one of this site's languages", l)}
	}
	stored := cfg.Path(page, l)
	// Answering for a page going live is for somebody who may publish it,
	// as provenance review asks.
	if err := authorise(root, caller, auth.ActPublish, pageResource(stored)); err != nil {
		record(root, caller.auditRecord("lang.reviewed", "/"+stored, audit.Denied, map[string]string{"reason": "authorisation"}))
		return translationReview{}, err
	}
	if who := cfg.Reviewers[l]; who != "" && who != caller.Name {
		record(root, caller.auditRecord("lang.reviewed", "/"+stored, audit.Denied, map[string]string{"reason": "not the reviewer"}))
		return translationReview{}, errBlocked{fmt.Errorf("translations into %s are reviewed by %s, its reviewer, "+
			"and you are %s", l, who, caller.Name)}
	}
	draft := s.GetRef(site.RefDraft)
	if draft == "" {
		return translationReview{}, errNotFound{fmt.Errorf("there is no draft, so no %s to review", stored)}
	}
	ids, err := site.PageIDsAt(s, draft)
	if err != nil {
		return translationReview{}, err
	}
	hash, ok := ids[stored]
	if !ok {
		return translationReview{}, errNotFound{fmt.Errorf("no %s in the draft: quilzo lang translate %s --to %s", stored, page, l)}
	}
	if opt.Hash != "" && opt.Hash != hash {
		return translationReview{}, errBlocked{fmt.Errorf("%s changed after it was read: read it as it is now", stored)}
	}
	var body any
	if err := s.GetBlob(hash, &body); err != nil {
		return translationReview{}, err
	}
	t, _ := cfg.Recorded(page, l)
	source := sourceOf(s, t, ids[page])
	typed := typedFor(root, page)
	findings := translate.CheckGlossary(cfg.Terms(l), l, source, body, typed)
	rv := translationReview{Page: page, Locale: l, Stored: stored, Hash: hash, By: caller.Name, Findings: findings,
		Stale: t.SourceHash != "" && ids[page] != "" && t.SourceHash != ids[page]}
	unread := 0
	for _, f := range findings {
		if !opt.Accept || (opt.Seen != nil && !slices.Contains(opt.Seen, f.Key())) {
			unread++
		}
	}
	if unread > 0 {
		return rv, errBlocked{fmt.Errorf("%d glossary finding(s) in %s; read them, and if the translation is right as "+
			"it is, review it again with --accept-glossary", unread, stored)}
	}

	now := time.Now()
	accepted := make([]string, 0, len(findings))
	for _, f := range findings {
		accepted = append(accepted, f.Key())
	}
	if err := changeSiteLocales(root, func(c *i18n.Config) error {
		r := c.Translation(page, l)
		if r.SourceHash == "" {
			// Nobody recorded what it was made from. The reviewer read it
			// against the source as it is, so that is what it is a
			// translation of, and a change to the source shows as one.
			r.SourceHash, r.TranslatedBy, r.At = ids[page], caller.Name, now.Unix()
		}
		r.ReviewedHash, r.ReviewedBy, r.ReviewedAt, r.Accepted = hash, caller.Name, now.Unix(), accepted
		return nil
	}); err != nil {
		return rv, err
	}

	// The EU AI Act's review of a page a model wrote, in the same act: the
	// reviewer read these bytes and answers for them, which is what
	// Article 50(4) asks of a person (aiact.go). A page no model wrote has
	// nothing to review there.
	if opt.AIAct {
		err := changeProvenance(root, func(idx *provenance.Index) error {
			_, _, rerr := idx.Review(stored, hash, caller.Name, opt.Note, now.Unix())
			return rerr
		})
		switch {
		case err == nil:
			rv.AIAct = true
		case errors.Is(err, provenance.ErrUnrecorded), errors.Is(err, provenance.ErrNotGenerated),
			errors.Is(err, provenance.ErrStale):
		default:
			return rv, err
		}
	} else if idx, err := loadProvenance(root); err == nil {
		r, ok := idx.Get(stored)
		rv.AIAct = ok && r.ContentHash == hash && r.ReviewRecorded() && r.ReviewedBy == caller.Name
	}

	// The approved sentences, for the next translation to reuse.
	if source != nil {
		pairs, unaligned := translate.Pairs(source, body, typed)
		rv.Unaligned = unaligned
		drafted := ""
		if t.Drafted != nil {
			drafted = t.Drafted.Model
		}
		if len(pairs) > 0 {
			if err := changeMemory(root, func(m *translate.Memory) error {
				changed := 0
				for _, p := range pairs {
					did, err := m.Keep(translate.Entry{Locale: l, Source: p.Source, Target: p.Target,
						ApprovedBy: caller.Name, ApprovedAt: now.Unix(), Page: stored, DraftedBy: drafted})
					if err != nil {
						return err
					}
					if did {
						changed++
					}
				}
				rv.Kept = len(pairs)
				if changed == 0 {
					return atomicfile.ErrUnchanged
				}
				return nil
			}); err != nil {
				return rv, err
			}
		}
	}

	detail := map[string]string{"page": page, "locale": string(l), "sha256": hash, "note": strings.TrimSpace(opt.Note),
		"kept_in_memory": fmt.Sprint(rv.Kept), "glossary_accepted": fmt.Sprint(len(accepted))}
	if err := recordE(root, caller.auditRecord("lang.reviewed", "/"+stored, audit.Success, detail)); err != nil {
		return rv, err
	}
	return rv, nil
}

// reviewedAsTranslation is what a review of a page's provenance
// (`quilzo provenance review`, and the button on Provenance) also is when
// the page is a translation: the same person read the same bytes, so the
// language's own review is recorded in the same act. Where it cannot be,
// because the language has another reviewer or the glossary finds
// something, left says what is still to do. Both are empty for a page that
// is not a translation.
func reviewedAsTranslation(root string, s *store.Store, caller *Caller, stored, hash, note string) (rv *translationReview, left string) {
	cfg, err := loadLocales(root)
	if err != nil {
		return nil, err.Error()
	}
	if cfg == nil {
		return nil, ""
	}
	l, page := cfg.Split(stored)
	if l == cfg.Default {
		return nil, ""
	}
	if who := cfg.Reviewers[l]; who != "" && who != caller.Name {
		return nil, fmt.Sprintf("translations into %s are reviewed by %s, so it publishes after they review it: "+
			"quilzo lang review %s %s", l, who, page, l)
	}
	got, err := reviewTranslation(root, s, caller, page, l, reviewOptions{Note: note, Hash: hash})
	if err != nil {
		return nil, err.Error()
	}
	return &got, ""
}

// sourceOf is the source a translation was made from, as it was then
// when its record says, and otherwise the source as it is now; nil when
// neither can be read.
func sourceOf(s *store.Store, t i18n.Translation, current string) any {
	for _, oid := range []string{t.SourceHash, current} {
		if oid == "" {
			continue
		}
		var v any
		if err := s.GetBlob(oid, &v); err == nil {
			return v
		}
	}
	return nil
}

// langReview is `quilzo lang review PAGE LOCALE [--note "..."]
// [--accept-glossary]`.
func langReview(root string, args []string) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	note := fs.String("note", "", "what you checked, for whoever reads the record later")
	accept := fs.Bool("accept-glossary", false, "you have read the glossary's findings and the translation is right as it is")
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo lang review PAGE LOCALE [--note \"...\"] [--accept-glossary]")}
	}
	l, err := i18n.ParseLocale(pos[1])
	if err != nil {
		return errMisused{err}
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	rv, err := reviewTranslation(root, s, resolveCaller(root, flagToken), pos[0], l,
		reviewOptions{Note: *note, Accept: *accept, AIAct: true})
	if w.Mode == out.JSON {
		// What was found, when it was refused for that; a refusal that read
		// nothing has nothing to give.
		if rv.Hash != "" {
			w.JSON(rv)
		}
		return err
	}
	for _, f := range rv.Findings {
		w.Human("  %sglossary: %s%s\n", yellow, f, reset)
		w.Human("    %s%s%s\n", dim, f.Says, reset)
	}
	if err != nil {
		return err
	}
	w.Human("%s%s%s reviewed by %s, bound to sha256:%s\n", bold, rv.Stored, reset, rv.By, short(rv.Hash))
	if rv.AIAct {
		w.Human("  %sand recorded as its EU AI Act review: you take editorial responsibility for publishing it%s\n", dim, reset)
	}
	if len(rv.Findings) > 0 {
		w.Human("  %sit publishes with %d glossary finding(s), which you accepted%s\n", dim, len(rv.Findings), reset)
	}
	if rv.Stale {
		w.Human("  %s%s has changed since this was translated from it: quilzo lang translate %s --to %s%s\n",
			yellow, rv.Page, rv.Page, rv.Locale, reset)
	}
	w.Human("  %s%d sentence(s) kept in the translation memory%s\n", dim, rv.Kept, reset)
	if rv.Unaligned > 0 {
		w.Human("  %s%d sentence(s) not kept: where the translation does not line up with its source sentence by sentence%s\n",
			dim, rv.Unaligned, reset)
	}
	w.Human("  %sa change to it ends the review; it is reviewed again as it is then%s\n", dim, reset)
	return nil
}

// -- publishing ----------------------------------------------------------------

// translationGate is the check every way of publishing runs on the
// translations a commit would put live.
//
// A translation a language's reviewer has not reviewed as it is does not
// go live; nor does one the glossary finds fault with, unless a person
// reviewed it with the finding shown and accepted it. Only what the
// commit changes from what is live is asked about: a reviewer named today
// is not a reason to take down what went out last year.
//
// Blocking rather than warning, for the glossary as for the reviewer: a
// warning on a publish is read once and then scrolled past, and a brand
// written wrong in a translation is published in a language the person
// publishing often cannot read. The way through is a person who can read
// it saying so.
func translationGate(root string, s *store.Store, at func() string) gate.Check {
	return gate.Check{
		Name: "translation review",
		Refusal: func(n int) string {
			return fmt.Sprintf("%d translation(s) would be published that their language's reviewer has not "+
				"reviewed as they are, or with a glossary finding nobody accepted.\n  Have the reviewer read each "+
				"and approve it: quilzo lang review PAGE LOCALE", n)
		},
		Run: func() (blocking, advisory []gate.Finding, err error) {
			cfg, err := loadLocales(root)
			if err != nil || cfg == nil {
				return nil, nil, err
			}
			if len(cfg.Reviewers) == 0 && len(cfg.Glossary) == 0 {
				return nil, nil, nil
			}
			commit := at()
			if commit == "" {
				return nil, nil, nil
			}
			ids, err := site.PageIDsAt(s, commit)
			if err != nil {
				return nil, nil, err
			}
			live, err := livePageIDs(s)
			if err != nil {
				return nil, nil, err
			}
			person := reviewerIsPerson(root)
			names := make([]string, 0, len(ids))
			for n := range ids {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, stored := range names {
				hash := ids[stored]
				l, page := cfg.Split(stored)
				if l == cfg.Default || live[stored] == hash {
					continue
				}
				t, _ := cfg.Recorded(page, l)
				reviewer := cfg.Reviewers[l]
				reviewed, accepted := reviewStands(t, hash, reviewer, person)
				if reviewer != "" && !reviewed {
					blocking = append(blocking, gate.Finding{Page: stored, Detail: unreviewedWhy(t, hash, reviewer, page, l)})
					continue
				}
				terms := cfg.Terms(l)
				if len(terms) == 0 {
					continue
				}
				var body any
				if err := s.GetBlob(hash, &body); err != nil {
					return nil, nil, err
				}
				for _, f := range translate.CheckGlossary(terms, l, sourceOf(s, t, ids[page]), body, typedFor(root, page)) {
					if !accepted[f.Key()] {
						blocking = append(blocking, gate.Finding{Page: stored, Detail: "glossary: " + f.String() +
							"; a person who reads it may publish it anyway: quilzo lang review " + page + " " + string(l) +
							" --accept-glossary"})
					}
				}
			}
			return blocking, nil, nil
		},
	}
}

// livePageIDs is what is live, by name: nothing before the first publish.
func livePageIDs(s *store.Store) (map[string]string, error) {
	ref := s.GetRef(site.RefLive)
	if ref == "" {
		return map[string]string{}, nil
	}
	return site.PageIDsAt(s, ref)
}

// reviewStands reports whether a translation is reviewed as it is, by the
// person whose review counts, and which of the glossary's findings that
// review accepted. The gate and everything that says beforehand what the
// gate would do ask it here.
func reviewStands(t i18n.Translation, hash, reviewer string, person func(string) bool) (bool, map[string]bool) {
	accepted := map[string]bool{}
	if !t.Reviewed(hash) || !person(t.ReviewedBy) || (reviewer != "" && t.ReviewedBy != reviewer) {
		return false, accepted
	}
	for _, k := range t.Accepted {
		accepted[k] = true
	}
	return true, accepted
}

// unreviewedWhy is what a translation lacks, said as precisely as its
// record allows.
func unreviewedWhy(t i18n.Translation, hash, reviewer, page string, l i18n.Locale) string {
	how := "quilzo lang review " + page + " " + string(l)
	switch {
	case t.ReviewedHash == "":
		return fmt.Sprintf("%s reviews translations into %s, and has not reviewed this one: %s", reviewer, l, how)
	case t.ReviewedHash != hash:
		return fmt.Sprintf("it changed after %s reviewed it, and %s reviews translations into %s: %s",
			otherwise(t.ReviewedBy, "somebody"), reviewer, l, how)
	case t.ReviewedBy != reviewer:
		return fmt.Sprintf("%s reviewed it, and %s reviews translations into %s: %s", t.ReviewedBy, reviewer, l, how)
	}
	return fmt.Sprintf("%s, recorded as reviewing it, is not a person of this store", t.ReviewedBy)
}

// translationNotes are what lang check says of a translation beyond
// whether it is current: what drafted it, who reviewed it, and what the
// glossary finds.
type translationNote struct {
	Page    string        `json:"page"`
	Locale  i18n.Locale   `json:"locale"`
	Drafted *i18n.Drafted `json:"drafted,omitempty"`
	// Changed says it is not the page as it was drafted: somebody has
	// edited it since.
	Changed  bool           `json:"changed_since_drafted,omitempty"`
	Reviewer string         `json:"reviewer,omitempty"`
	Reviewed string         `json:"reviewed_by,omitempty"`
	Findings []notedFinding `json:"glossary,omitempty"`
	// Live says it is live as it is, which no reviewer or term set since
	// takes down.
	Live bool `json:"live,omitempty"`
	// Blocked says publishing would refuse it as it is.
	Blocked bool `json:"blocked"`
}

// notedFinding is a glossary finding, and whether the review that stands
// accepted it.
type notedFinding struct {
	translate.Finding
	Accepted bool `json:"accepted"`
}

// how says what made a translation, or nothing when nothing drafted it.
func (n translationNote) how() string {
	d := n.Drafted
	if d == nil {
		return ""
	}
	said := fmt.Sprintf("%d sentence(s) from the memory, %d by %s", d.FromMemory, d.FromModel, otherwise(d.Model, "no model"))
	if n.Changed {
		said += "; changed since"
	}
	return said
}

// translationNotes is lang check's view of each translation in tree.
func translationNotes(root string, s *store.Store, cfg *i18n.Config, tree map[string]string) ([]translationNote, error) {
	live, err := livePageIDs(s)
	if err != nil {
		return nil, err
	}
	person := reviewerIsPerson(root)
	var out []translationNote
	names := make([]string, 0, len(tree))
	for n := range tree {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, stored := range names {
		l, page := cfg.Split(stored)
		if l == cfg.Default {
			continue
		}
		hash := tree[stored]
		t, _ := cfg.Recorded(page, l)
		n := translationNote{Page: page, Locale: l, Reviewer: cfg.Reviewers[l], Live: live[stored] == hash}
		if t.Drafted != nil {
			n.Drafted, n.Changed = t.Drafted, t.Drafted.Hash != hash
		}
		reviewed, accepted := reviewStands(t, hash, n.Reviewer, person)
		if reviewed {
			n.Reviewed = t.ReviewedBy
		}
		n.Blocked = n.Reviewer != "" && !reviewed
		if terms := cfg.Terms(l); len(terms) > 0 {
			var body any
			if err := s.GetBlob(hash, &body); err != nil {
				return nil, err
			}
			for _, f := range translate.CheckGlossary(terms, l, sourceOf(s, t, tree[page]), body, typedFor(root, page)) {
				n.Findings = append(n.Findings, notedFinding{f, accepted[f.Key()]})
				n.Blocked = n.Blocked || !accepted[f.Key()]
			}
		}
		n.Blocked = n.Blocked && !n.Live
		if n.Drafted != nil || n.Reviewer != "" || len(n.Findings) > 0 {
			out = append(out, n)
		}
	}
	return out, nil
}

// printTranslationNotes is lang check's lines about them.
func printTranslationNotes(notes []translationNote) {
	for _, n := range notes {
		w.Human("  %s%s/%s%s\n", bold, n.Locale, n.Page, reset)
		if how := n.how(); how != "" {
			w.Human("            %sdrafted: %s%s\n", dim, how, reset)
		}
		switch {
		case n.Reviewed != "":
			w.Human("            %sreviewed by %s as it is%s\n", dim, n.Reviewed, reset)
		case n.Reviewer != "" && n.Live:
			w.Human("            %snot reviewed by %s, its reviewer; live as it is, and stays so%s\n", dim, n.Reviewer, reset)
		case n.Reviewer != "":
			w.Human("            %snot reviewed by %s, its reviewer, as it is%s\n", yellow, n.Reviewer, reset)
		}
		for _, f := range n.Findings {
			if f.Accepted {
				w.Human("            %sglossary, accepted in the review: %s%s\n", dim, plaintext.Clip(f.String(), 160, "…"), reset)
				continue
			}
			w.Human("            %sglossary: %s%s\n", yellow, plaintext.Clip(f.String(), 160, "…"), reset)
		}
	}
}
