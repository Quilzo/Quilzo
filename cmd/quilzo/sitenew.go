// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/designer"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Building a whole site, and filling in what only its owner knows.
//
// `quilzo site new` writes a site package (internal/feature/sitebuild.go),
// drafted by a model when one is allowed and from the kind of site when
// not, and installs it when asked. `quilzo site fill` writes the facts the
// builder left as [[blanks]] into the draft's pages; the publish gate
// refuses a page that still holds one.

// builtPath records the packages this installation's builder made, so an
// install can say truthfully how their pages were written: a package file
// cannot vouch for itself.
func builtPath(root string) string { return filepath.Join(featuresDir(root), "built.json") }

// builtRecord is one package the builder made.
type builtRecord struct {
	Model string    `json:"model,omitempty"`
	At    time.Time `json:"at"`
}

type builtFile struct {
	Packages map[string]builtRecord `json:"packages"`
}

// rememberBuilt notes a package the builder made, by digest. The newest
// hundred are kept: a site built and never installed is not worth more.
func rememberBuilt(root string, p *feature.Package, model string) error {
	digest, err := p.Digest()
	if err != nil {
		return err
	}
	// Into the record as it is, under its lock: a site built from the
	// command line while an assistant built another over MCP lost one, and
	// that one's pages could no longer say they were written by software.
	return atomicfile.Update(builtPath(root), func(f *builtFile) error {
		if f.Packages == nil {
			f.Packages = map[string]builtRecord{}
		}
		f.Packages[digest] = builtRecord{Model: model, At: time.Now().UTC()}
		for len(f.Packages) > 100 {
			oldest, at := "", time.Time{}
			for d, r := range f.Packages {
				if oldest == "" || r.At.Before(at) {
					oldest, at = d, r.At
				}
			}
			delete(f.Packages, oldest)
		}
		return nil
	})
}

// readyPackage is one of the features that come with Quilzo, as the bytes
// installed: remembered as this installation's own making, so the pages it
// puts in the draft are marked as written by software, as a site the
// builder makes without a model is, and can be published.
func readyPackage(root string, p *feature.Package) ([]byte, error) {
	if err := rememberBuilt(root, p, ""); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

// pagesWrittenBy is how a package's pages came to be, for their provenance:
// by this installation's builder, with a model or without one; by a model,
// as the package says; or unknown, which leaves them for a person to say.
func pagesWrittenBy(root string, p *feature.Package, digest string) (provenance.SourceType, string) {
	var f builtFile
	if loadJSON(builtPath(root), &f) == nil {
		if r, ok := f.Packages[digest]; ok {
			if r.Model != "" {
				return provenance.TrainedAlgorithmicMedia, r.Model
			}
			return provenance.AlgorithmicMedia, ""
		}
	}
	// A package that says a model made it is believed: the mark it earns is
	// the one that discloses. One that says nothing is not taken at its word.
	if p.Made != nil && p.Made.Model != "" {
		return provenance.TrainedAlgorithmicMedia, p.Made.Model
	}
	return "", ""
}

// markFeaturePages records the provenance of the pages a package just put
// in the draft, when how they were written is known; author is the person
// who answers for them.
func markFeaturePages(root string, s *store.Store, p *feature.Package, digest string, pages []string, author string) error {
	source, model := pagesWrittenBy(root, p, digest)
	if source == "" || len(pages) == 0 {
		return nil
	}
	ids, err := site.PageIDsAt(s, s.GetRef(site.RefDraft))
	if err != nil {
		return err
	}
	instruction := ""
	if p.Made != nil {
		instruction = p.Made.From
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		for _, name := range pages {
			hash, ok := ids[name]
			if !ok {
				continue
			}
			if err := idx.Set(name, provenance.Record{ContentHash: hash, SourceType: source, Model: model,
				Instruction: instruction, Author: author, At: time.Now().Unix(),
				Note: "installed with the feature " + p.Name + " " + p.Version}); err != nil {
				return err
			}
		}
		return nil
	})
}

// siteBuilt is a site package the builder made, and what came with it.
type siteBuilt struct {
	draftedFeature
	// Model is the model that drafted it, empty when the builder wrote it.
	Model string `json:"model,omitempty"`
	// Fill is what its pages still need from the person, in their words.
	Fill []string `json:"fill,omitempty"`
	// NotBuilt is what they asked for that is set up on a screen of its own.
	NotBuilt []feature.Wanted `json:"not_built,omitempty"`
	// asked is the model that was asked, whether or not its answer was
	// used, and used what that took.
	asked string
	used  assist.Usage
}

// look decides how the site looks before a word of it is written, and is the
// start it is written from with that look on it. A look that cannot be had
// leaves the kind of site's own, and says so.
func (out *siteBuilt) look(ctx context.Context, root string, model assist.Model, b *feature.SiteBrief, start *feature.Package) *feature.Package {
	d := b.Design
	switch {
	case d != nil:
	case model == nil:
		var notes []string
		d, notes = feature.FollowOwn(b.Own)
		out.Notes = append(out.Notes, notes...)
	default:
		got, err := designer.Decide(ctx, model, designSkill(root), *b, start)
		out.used = got.Used
		if err != nil {
			out.Notes = append(out.Notes, "the look is the kind of site's own, because one could not be decided: "+err.Error())
		}
		d = got.Design
		out.Notes = append(out.Notes, got.Notes...)
	}
	b.Design = nil
	if d == nil {
		return start
	}
	next, err := start.Clone()
	if err != nil {
		return start
	}
	d.Apply(next, *b)
	if err := next.Validate(featureChecks(root)); err != nil {
		out.Notes = append(out.Notes, "the look is the kind of site's own, because the one decided did not pass the checks: "+err.Error())
		return start
	}
	b.Design = d
	return next
}

// again asks once more for the pages that came out dull, and keeps what is
// better. Nothing it does can lose the site there is.
func (out *siteBuilt) again(ctx context.Context, root string, model assist.Model, b feature.SiteBrief, start, pkg *feature.Package) *feature.Package {
	request, names, err := feature.AgainRequest(pkg, pkg.Judge())
	if err != nil || request == "" {
		return pkg
	}
	answer, _, used, _, err := assist.Answered(ctx, model, feature.AgainPrompt(section.Kinds()), request)
	out.used = designer.Sum(out.used, used)
	if err != nil {
		return pkg
	}
	better, err := pkg.Again(answer, names, b, start)
	if err != nil || better.Validate(featureChecks(root)) != nil {
		return pkg
	}
	return better
}

// buildSite builds a site package from a brief: drafted by a model when
// one is allowed and wanted, from the kind of site otherwise. It is
// remembered, so installing it marks its pages for what they are.
func buildSite(ctx context.Context, root string, b feature.SiteBrief, useModel bool, caller *Caller) (siteBuilt, error) {
	var model assist.Model
	why := ""
	if useModel && authorise(root, caller, auth.ActUseModels, "/") != nil {
		why = "you may not use models here"
	} else if useModel {
		model, why = draftModelFor(root, caller, "studio:site")
	}
	return buildSiteWith(ctx, root, b, model, why, caller)
}

// buildSiteWith is buildSite with the model that drafts it, or why there is
// none.
func buildSiteWith(ctx context.Context, root string, b feature.SiteBrief, model assist.Model, why string, caller *Caller) (siteBuilt, error) {
	var out siteBuilt
	b.Description = strings.TrimSpace(plaintext.Clean(b.Description))
	b.Name = strings.TrimSpace(plaintext.Clean(b.Name))
	if b.Description == "" && b.Name == "" {
		return out, errors.New("say what the site is for")
	}
	if utf8.RuneCountInString(b.Description) > feature.MaxBrief {
		return out, fmt.Errorf("a description is at most %d characters", feature.MaxBrief)
	}
	if len([]rune(b.Name)) > feature.MaxSiteName || strings.IndexFunc(b.Name, unicode.IsControl) >= 0 {
		return out, fmt.Errorf("a site's name is at most %d characters, on one line", feature.MaxSiteName)
	}
	b.Colour = strings.TrimSpace(b.Colour)
	rules, err := houseStore(root).Load()
	if err != nil {
		return out, err
	}
	if told := rules.Told(); told != "" {
		b.How = append([]string{told}, b.How...)
	}
	name := b.Name
	if name == "" && model != nil {
		// A placeholder for the start; the model names the site.
		name = "Your site"
	}
	start, err := feature.BuildSite(feature.SiteBrief{Description: b.Description, Name: name, Kind: b.Kind,
		Colour: b.Colour, Style: b.Style, Scheme: b.Scheme, InPlaceOf: b.InPlaceOf, PagesOnly: b.PagesOnly, Writes: b.Writes}, caller.Name, time.Now())
	if err != nil {
		if b.Name == "" && why != "" {
			// In the words of whoever is asked for it. Which model was looked
			// for, and where, is on the Models screen and not the answer to a
			// box left empty.
			return out, errNoName
		}
		return out, err
	}
	if verr := start.Validate(featureChecks(root)); verr != nil {
		return out, verr
	}
	start = out.look(ctx, root, model, &b, start)
	pkg := start
	if model != nil {
		request, err := feature.SiteRequest(b, start)
		if err != nil {
			return out, err
		}
		system := feature.SitePrompt(section.Kinds())
		answer, asked, used, _, err := assist.Answered(ctx, model, system, request)
		out.asked, out.used = asked, designer.Sum(out.used, used)
		if err != nil {
			return out, fmt.Errorf("the model did not answer: %w", err)
		}
		drafted, notes, err := feature.ReadSiteDraft(answer, b, start, caller.Name, out.asked, time.Now(), jobsAround(root))
		if err != nil {
			out.Notes = append(out.Notes, "the model's site could not be read, so this is the builder's own: "+err.Error())
		} else if verr := drafted.Validate(featureChecks(root)); verr != nil {
			out.Notes = append(append(out.Notes, notes...), "the model's site did not pass the checks, so this is the builder's own: "+verr.Error())
		} else {
			if b.Name == "" && drafted.Name == start.Name {
				drafted.Name = b.Package(drafted.Site.Name)
			}
			pkg, out.Notes, out.Model = drafted, append(out.Notes, notes...), out.asked
			pkg = out.again(ctx, root, model, b, start, pkg)
		}
	}
	out.Package = pkg
	out.Fill = pkg.BlankWhats()
	out.NotBuilt = feature.NotBuilt(b.Description, pkg)
	out.Body, err = json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return out, err
	}
	out.Body = append(out.Body, '\n')
	if err := rememberBuilt(root, pkg, out.Model); err != nil {
		return out, err
	}
	record(root, caller.auditRecord("site.built", "/", audit.Success, map[string]string{
		"package": pkg.Name, "pages": fmt.Sprint(len(pkg.Pages)), "model": out.Model, "to_fill": fmt.Sprint(len(out.Fill))}))
	return out, nil
}

// forAdmin is a site that was built, as the screens take it.
func forAdmin(b siteBuilt, err error) (admin.BuiltSite, error) {
	if err != nil {
		return admin.BuiltSite{}, err
	}
	return admin.BuiltSite{Body: b.Body, Notes: b.Notes, Model: b.Model, Asked: b.asked, Used: b.used}, nil
}

// siteNewCmd is `quilzo site new "what it is for" [--name N] …`.
func siteNewCmd(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("site new", flag.ContinueOnError)
	name := fs.String("name", "", "what the site is called")
	kind := fs.String("kind", "", "the kind of site: "+strings.Join(siteKindNames(), ", ")+"; read from the description by default")
	colour := fs.String("colour", "", "the main colour, as #rrggbb")
	style := fs.String("style", "", "the style; `quilzo theme styles` lists them")
	scheme := fs.String("scheme", "", "the colour schemes it is drawn in: both, dark or light")
	outPath := fs.String("o", "", "where to write the package; NAME.json by default")
	noModel := fs.Bool("no-model", false, "build from the kind of site only, without asking a model")
	install := fs.Bool("install", false, "install it as well, as `quilzo feature install` does")
	takeSite := fs.Bool("take-site", false, "with --install: let it take over a site somebody set up by hand")
	design := fs.String("design", "", "a design to follow: a PNG or JPEG picture of it, a .css file, a .json file of design tokens, or the address of a site")
	like := fs.String("like", "", "what it should be like, in your words")
	fs.StringVar(&featureDesignDir, "templates", featureDesignDir, "the site's templates directory, for --install")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 && *name == "" {
		return errMisused{errors.New(`usage: quilzo site new "what the site is for" [--name N] [--kind K] [--colour #rrggbb] [--style S] [--scheme both|dark|light] [--design FILE|https://...] [--like "in your words"] [-o FILE] [--install]`)}
	}
	brief := ""
	if len(pos) == 1 {
		brief = pos[0]
	}
	caller := resolveCaller(root, flagToken)
	if *install {
		if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
			return fmt.Errorf("--install installs a feature, which needs whoever may install them: %w", err)
		}
	}
	ctx, cancel := drafting(context.Background())
	defer cancel()
	var own *feature.OwnDesign
	var err error
	if strings.HasPrefix(*design, "https://") || strings.HasPrefix(*design, "http://") {
		own, err = ownDesign(ctx, *like, "", nil, *design)
	} else if *design != "" {
		var body []byte
		if body, err = readDesignFile(*design); err == nil {
			own, err = ownDesign(ctx, *like, *design, body, "")
		}
	} else {
		own, err = ownDesign(ctx, *like, "", nil, "")
	}
	if err != nil {
		return err
	}
	built, err := buildSite(ctx, root, feature.SiteBrief{Description: brief, Name: *name, Kind: *kind,
		Colour: *colour, Style: *style, Scheme: *scheme, Own: own}, !*noModel, caller)
	if errors.Is(err, errNoName) {
		return errMisused{errors.New("what is it called? With no model here to suggest a name, add --name NAME")}
	}
	if err != nil {
		return err
	}
	path := *outPath
	if path == "" {
		path = packageFile(built.Package.Name)
	}
	if err := atomicfile.Write(path, built.Body, 0o644); err != nil {
		return err
	}
	if !*install {
		if w.JSON(map[string]any{"file": path, "site": built, "card": built.Package.MakeCard()}) {
			return nil
		}
		printBuiltSite(built)
		w.Human("\nwrote %s; read it, then: quilzo feature install %s\n", path, path)
		return nil
	}
	printBuiltSite(built)
	return installFeatureFileWith(root, path, "", "", *takeSite, caller)
}

// errNoName is said to whoever left the name's box empty.
var errNoName = errors.New("what is it called? With no model here to suggest a name, write one in")

func siteKindNames() []string {
	var out []string
	for _, k := range feature.SiteKinds() {
		out = append(out, k.Name)
	}
	return out
}

func printBuiltSite(b siteBuilt) {
	printFeatureCard(b.Package.MakeCard())
	if b.Model != "" {
		w.Human("  %swritten by %s, from the builder's start%s\n", dim, b.Model, reset)
	}
	for _, n := range b.Notes {
		w.Human("  %s%s%s\n", dim, n, reset)
	}
	for _, wanted := range b.NotBuilt {
		w.Human("  %s\n", feature.NotBuiltNote(wanted))
	}
	if len(b.Fill) > 0 {
		w.Human("\n%d things only you know, which the pages leave blank until you fill them in:\n", len(b.Fill))
		for _, f := range b.Fill {
			w.Human("  [[%s]]\n", f)
		}
		w.Human("%safter installing: quilzo site fill \"%s=…\"; a page with a blank in it is not published%s\n",
			dim, b.Fill[0], reset)
	}
}

// notBuilt is what the site here was asked for and still does not have. It
// stops being said once it is made, or a month on: by then a sentence that was
// read wrongly has been said often enough.
func notBuilt(root string, now time.Time) []feature.Wanted {
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return nil
	}
	var out []feature.Wanted
	for name, in := range installed {
		p, _, err := loadFeaturePackage(root, name, in.Digest)
		if err != nil || p.Site == nil || p.Made == nil || now.Sub(p.Made.At) > 31*24*time.Hour {
			continue
		}
		for _, wanted := range feature.NotBuilt(p.Made.From, p) {
			if !madeSince(root, wanted.Name) {
				out = append(out, wanted)
			}
		}
	}
	return out
}

// madeSince says that the owner has set it up, or that whether they have
// cannot be read, which its own screen says.
func madeSince(root, want string) bool {
	switch want {
	case feature.WantBookings:
		setup, err := loadBookingSetup(root)
		return err != nil || setup != nil
	case feature.WantDeposit:
		st, err := loadPayState(root)
		return err != nil || st.Provider != ""
	case feature.WantShop:
		sold, could, err := shelves(root)
		return err != nil || sold != nil || len(could) > 0
	case feature.WantHours:
		d, err := loadBusiness(root)
		return err != nil || d != nil && d.Hours != nil
	}
	return true
}

// siteKindsCmd is `quilzo site kinds`.
func siteKindsCmd() error {
	kinds := feature.SiteKinds()
	if w.JSON(kinds) {
		return nil
	}
	for _, k := range kinds {
		w.Human("%-11s %s. %s\n", k.Name, k.Title, k.Summary)
	}
	return nil
}

// builderBlanks is every blank the installed packages' pages were written
// with, every one the assistant left and every one a page or a part just made by
// hand begins with, a second one of each too, which is what the publish gate, `site fill` and Fill in look for.
// Two square brackets are not a blank on their own: a page about shell
// scripts says [[ -f file ]], and a page somebody wrote is theirs.
func builderBlanks(root string) (map[string]bool, error) {
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for name, in := range installed {
		p, _, err := loadFeaturePackage(root, name, in.Digest)
		if err != nil {
			return nil, fmt.Errorf("the feature %s cannot be read to see what it left blank: %w", name, err)
		}
		for _, what := range p.BlankWhats() {
			out[what] = true
		}
	}
	talked, err := loadTalkBlanks(root)
	if err != nil {
		return nil, fmt.Errorf("what the assistant left blank cannot be read: %w", err)
	}
	for _, what := range talked {
		out[what] = true
	}
	pages, err := draftPages(root)
	if err != nil {
		return nil, err
	}
	for _, page := range pages {
		for _, b := range section.Unfilled(page) {
			if first := admin.AskedFirst(b.What); out[first] || admin.AsksByHand(first) {
				out[b.What] = true
			}
		}
	}
	return out, nil
}

// builderWords is every text the installed features came with on their pages,
// by which what somebody wrote on them since is known from it.
func builderWords(root string) (map[string]bool, error) {
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	var add func(v any)
	add = func(v any) {
		switch t := v.(type) {
		case string:
			out[t] = true
		case map[string]any:
			for _, e := range t {
				add(e)
			}
		case []any:
			for _, e := range t {
				add(e)
			}
		}
	}
	for name, in := range installed {
		p, _, err := loadFeaturePackage(root, name, in.Digest)
		if err != nil {
			return nil, fmt.Errorf("the feature %s cannot be read to see what it wrote: %w", name, err)
		}
		for _, page := range p.Pages {
			add(page.Body)
		}
	}
	return out, nil
}

// noBlanks refuses words of a model's that people read at once, or as soon as
// somebody says yes, when they say [[what goes here]]: a record, somebody's
// own record in an app, a chatbot's words, a notice. A page may hold one,
// since it is not published until the blank is filled in.
func noBlanks(words map[string]any) error {
	if left := section.Left(words); len(left) > 0 {
		return &mcp.Refusal{Reason: fmt.Sprintf("%s says [[%s]], which is for a page: ask for it, or leave it out",
			clip(left[0].Field, 80), clip(left[0].What, 120))}
	}
	return nil
}

// unfilledOn is the builder's blanks still on a page.
func unfilledOn(body any, known map[string]bool) []section.Blank {
	var out []section.Blank
	for _, b := range section.Unfilled(body) {
		if known[b.What] {
			out = append(out, b)
		}
	}
	return out
}

// siteBlanks is what the draft's pages still need, by what goes there, and
// the pages each appears on: in reading order, the home page first.
func siteBlanks(pages map[string]any, known map[string]bool) (whats []string, on map[string][]string) {
	on = map[string][]string{}
	names := slices.Sorted(maps.Keys(pages))
	sort.SliceStable(names, func(i, j int) bool { return names[i] == "index" && names[j] != "index" })
	for _, name := range names {
		seen := map[string]bool{}
		for _, b := range unfilledOn(pages[name], known) {
			if seen[b.What] {
				continue
			}
			seen[b.What] = true
			if len(on[b.What]) == 0 {
				whats = append(whats, b.What)
			}
			on[b.What] = append(on[b.What], name)
		}
	}
	return whats, on
}

// checkFill refuses a value that could not stand in a page as written. It is
// counted in letters, as the box it is written in does: a paragraph of Nepali
// was refused as too long at a third of that.
func checkFill(what, value string) error {
	switch {
	case utf8.RuneCountInString(value) > 2000:
		return fmt.Errorf("what goes in [[%s]] is over 2,000 characters", what)
	case strings.Contains(value, "[[") || strings.Contains(value, "]]"):
		return fmt.Errorf("what goes in [[%s]] has [[ or ]] in it, which is how a blank is written", what)
	case strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) >= 0:
		return fmt.Errorf("what goes in [[%s]] has a control character in it", what)
	}
	return nil
}

// fillSite writes values into the draft's pages for the blanks they name,
// and records who did on each page it changed. It returns how many places
// it filled and the pages it changed.
func fillSite(root string, values map[string]string, caller *Caller) (int, []string, error) {
	return fillSiteWith(root, values, false, caller)
}

// fillSiteWith is fillSite; leave has an empty value take what is said around
// its blank with it.
func fillSiteWith(root string, values map[string]string, leave bool, caller *Caller) (int, []string, error) {
	known, err := builderBlanks(root)
	if err != nil {
		return 0, nil, err
	}
	for what, v := range values {
		if !known[what] {
			return 0, nil, fmt.Errorf("no page was built with a blank for %q; `quilzo site fill` lists them", what)
		}
		if err := checkFill(what, v); err != nil {
			return 0, nil, err
		}
	}
	s, err := open(root)
	if err != nil {
		return 0, nil, err
	}
	// The page set and the commit it is read from (site.SaveDraftOver). The
	// base was the draft ref and the pages the draft or else what was live,
	// so on a store with nothing drafted the base was empty and the fill
	// wrote over whatever landed meanwhile.
	base, pages, err := draftOrLive(s)
	if err != nil {
		return 0, nil, err
	}
	empty := map[string]bool{}
	for what, v := range values {
		empty[what] = v == ""
	}
	var stock map[string]bool
	details := false
	if leave {
		if stock, err = builderWords(root); err != nil {
			return 0, nil, err
		}
		b, err := loadBusiness(root)
		if err != nil {
			return 0, nil, err
		}
		if details = b != nil; !details {
			pages = feature.Unreached(pages, empty)
		}
	}
	total := 0
	var changed []string
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		page, n := pages[name], 0
		if leave {
			if out, left := section.LeaveOut(page, empty, stock, details); left {
				page, n = out, 1
			}
		}
		filled, wrote := section.Fill(page, values)
		n += wrote
		if n == 0 {
			continue
		}
		pages[name] = filled
		total += n
		changed = append(changed, name)
	}
	if total == 0 {
		return 0, nil, nil
	}
	// Each page by its own path, as writing it would be: a deny on /legal
	// holds against a fill as it does against an edit. A page the caller
	// may not read is not named, nor is the refusal quoted, which names it:
	// site_blanks leaves such a page out, as list_pages does, and naming it
	// here told them what a deny was there to keep from them.
	mayRead, err := pageCheck(root, caller, auth.ActView)
	if err != nil {
		return 0, nil, err
	}
	for _, name := range changed {
		if err := authorise(root, caller, auth.ActEditDraft, pageResource(name)); err != nil {
			if !mayRead(name) {
				return 0, nil, errors.New("a page you may not read has this blank, and is not yours to change; " +
					"an administrator can say which")
			}
			return 0, nil, fmt.Errorf("the page %s has this blank, and is not yours to change: %w", name, err)
		}
		if caller.Kind == audit.KindAI {
			if why := refusedToModel(root, name, nil, nil); why != "" {
				return 0, nil, errors.New(why)
			}
		}
	}
	msg := fmt.Sprintf("fill in %d %s", total, map[bool]string{true: "blank", false: "blanks"}[total == 1])
	// An agent's fill says so in its commit, as its write_page does, for
	// the reason markFilled marks its pages as an agent's words: the
	// approval gate reads who wrote a commit from its message
	// (collab.MachineWrote). Said as a person's fill, under the name of
	// the person the agent acted for, an agent's facts in the address, the
	// prices and the hours went live with no person having read them.
	byHand := changed
	if caller.Kind == audit.KindAI {
		msg, byHand = "mcp: "+msg, nil
	}
	// Under the person it is written for: in a run, whoever started it
	// (writesFor), and not whoever let its fill go ahead.
	if err := saveDraftOver(root, s, pages, msg, caller.writesFor(), base, byHand...); err != nil {
		return 0, nil, err
	}
	if err := markFilled(root, s, changed, caller); err != nil {
		return 0, nil, err
	}
	// How many, and where; never what, which may be a telephone number.
	if err := recordE(root, caller.auditRecord("site.filled", "/", audit.Success, map[string]string{
		"blanks": fmt.Sprint(total), "pages": strings.Join(changed, ",")})); err != nil {
		return 0, nil, err
	}
	return total, changed, nil
}

// markFilled moves a filled page's provenance on: what a model wrote and a
// person completed is both, and a template a person completed is theirs.
// A page with no record keeps none, for a person to say.
func markFilled(root string, s *store.Store, pages []string, caller *Caller) error {
	ids, err := site.PageIDsAt(s, s.GetRef(site.RefDraft))
	if err != nil {
		return err
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		changed := false
		for _, name := range pages {
			r, ok := idx.Records[name]
			if !ok {
				continue
			}
			r.Note = "blanks filled in by " + caller.Name
			switch {
			case caller.Kind == audit.KindAI:
				// An agent's words, in what the builder or a person wrote: a
				// model's, even when the facts came from the person it acts for.
				r.SourceType, r.Model = provenance.CompositeWithTrainedAlgorithmicMedia, caller.Model
				r.Note = "blanks filled in by an agent for " + caller.Name
			case r.SourceType == provenance.TrainedAlgorithmicMedia || r.SourceType == provenance.CompositeWithTrainedAlgorithmicMedia:
				r.SourceType = provenance.CompositeWithTrainedAlgorithmicMedia
			default:
				r.SourceType, r.Model = provenance.HumanEdits, ""
			}
			r.ContentHash, r.Author, r.At = ids[name], caller.Name, time.Now().Unix()
			if err := idx.Set(name, r); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return atomicfile.ErrUnchanged
		}
		return nil
	})
}

// siteFillCmd is `quilzo site fill ["WHAT=VALUE" …]`.
func siteFillCmd(root string, args []string) error {
	pos, flags := leadingArgs(args, 999)
	fs := flag.NewFlagSet("site fill", flag.ContinueOnError)
	if err := parseFlags(fs, flags, &pos, 999); err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	if len(pos) == 0 {
		pages, err := draftPages(root)
		if err != nil {
			return err
		}
		known, err := builderBlanks(root)
		if err != nil {
			return err
		}
		whats, on := siteBlanks(pages, known)
		if w.JSON(map[string]any{"blanks": whats, "on": on}) {
			return nil
		}
		if len(whats) == 0 {
			w.Human("nothing to fill in: no page in the draft has a [[blank]] left\n")
			return nil
		}
		w.Human("%d things to fill in before the pages they are on can be published:\n", len(whats))
		for _, what := range whats {
			w.Human("  %-50s %s%s%s\n", "[["+what+"]]", dim, strings.Join(on[what], ", "), reset)
		}
		w.Human("\n%squilzo site fill \"%s=what it is\"; an empty value leaves it out%s\n", dim, whats[0], reset)
		return nil
	}
	values := map[string]string{}
	for _, pair := range pos {
		what, value, ok := strings.Cut(pair, "=")
		what = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(what), "[["), "]]"))
		if !ok || what == "" {
			return errMisused{fmt.Errorf("%q is not WHAT=VALUE; `quilzo site fill` lists what there is", pair)}
		}
		values[what] = strings.TrimSpace(value)
	}
	n, changed, err := fillSite(root, values, caller)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"filled": n, "pages": changed}) {
		return nil
	}
	if n == 0 {
		return errors.New("no page in the draft has those blanks; `quilzo site fill` lists what there is")
	}
	w.Human("filled %d %s on %s\n", n, map[bool]string{true: "blank", false: "blanks"}[n == 1], strings.Join(changed, ", "))
	return nil
}
