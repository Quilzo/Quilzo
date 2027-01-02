// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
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
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/importer"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

func cmdImport(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	from := fs.String("from", "", "wordpress, markdown or json (detected if omitted)")
	dryRun := fs.Bool("dry-run", false, "report what would happen and write nothing")
	prefix := fs.String("prefix", "", "prepend this to every imported page name")
	// Credit, and not who the import is recorded under (recordedAs). It
	// was the commit's author, "import" unless it named somebody, and
	// somebody who imported pages under another person's name approved
	// them as that person's work.
	author := fs.String("author", "", "who to credit for what is imported; "+
		"the import is recorded as yours whatever this names")
	redirectsOut := fs.String("redirects-out", "redirects.json",
		"where to write the generated redirect map")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo import <export-file> [--from wordpress]")}
	}

	body, err := asWords(atomicfile.Read(pos[0]))
	if err != nil {
		return err
	}
	src := importer.Source(*from)
	if src == "" {
		detected, ok := importer.Detect(body)
		if !ok {
			return fmt.Errorf("cannot tell what %s is; pass --from wordpress, "+
				"markdown or json", pos[0])
		}
		src = detected
		w.Human("%sdetected %s%s\n", dim, src, reset)
	}

	rep, err := importer.Import(src, strings.NewReader(string(body)), time.Now())
	if err != nil {
		return err
	}

	// A name no page may have, said with the way round it before anything is
	// reported or written, --dry-run too: the save would refuse the whole
	// import for it, and the file or the --prefix is the importer's to
	// change. Under data/ is how a name the store holds can fail
	// (store.CheckPageName): a page there is read as a record, or hides
	// every record.
	var refused []string
	for _, p := range rep.Pages {
		if err := store.CheckPageName(*prefix + p.Name); err != nil {
			refused = append(refused, err.Error())
		}
	}
	if len(refused) > 0 {
		return errBlocked{fmt.Errorf(
			"%d page(s) cannot be written under the names they would have:\n  %s\n"+
				"  use --prefix to import them under another address",
			len(refused), strings.Join(refused, "\n  "))}
	}

	if w.Mode == out.JSON {
		w.JSON(rep)
		if *dryRun {
			return nil
		}
	} else {
		w.Human("\n%s%d page(s)%s from %s\n", bold, len(rep.Pages), reset, src)
		for _, p := range rep.Pages {
			w.Human("  %s\n", *prefix+p.Name)
			for _, d := range p.Dropped {
				w.Human("    %s- %s%s\n", dim, d, reset)
			}
		}
		// What was not imported, always. An importer that quietly drops half an
		// export is worse than one that refuses, because the loss is found
		// months later by a reader.
		if len(rep.Skipped) > 0 {
			w.Human("\n  %snot imported:%s\n", yellow, reset)
			for _, s := range rep.Skipped {
				w.Human("    %s%s%s\n", dim, s, reset)
			}
		}
		for _, n := range rep.Notes {
			w.Human("\n  %s%s%s\n", yellow, wrapIndent(n, 70, 4), reset)
		}
	}

	if *dryRun {
		w.Human("\n  %snothing written (--dry-run)%s\n", dim, reset)
		return nil
	}

	s, err := open(root)
	if err != nil {
		return err
	}

	// A collections file is its own thing: it carries records, not pages, and
	// it goes into the collection it names rather than through the page
	// pipeline. Handled before the page path so a catalogue is never written
	// as two pages called "collection" and "records".
	if rep.Collection != "" {
		return importRecords(root, s, rep, *author)
	}

	// The page set and the commit it is read from, which the import is
	// written against (site.SaveDraftOver). The base was the draft ref, so a
	// store with no draft yet had none, which the write took as "whatever
	// the draft is by then": on a new store an import beside five adds wrote
	// its pages over whichever of them landed while it converted the file,
	// and those adds had exited 0.
	base, pages, err := draftOrLive(s)
	if err != nil {
		return err
	}

	// Refuse to overwrite. An import that silently replaces a page somebody
	// wrote is the worst possible way to find out the names collided.
	var clashes []string
	for _, p := range rep.Pages {
		name := *prefix + p.Name
		if _, exists := pages[name]; exists {
			clashes = append(clashes, name)
		}
	}
	if len(clashes) > 0 {
		return errBlocked{fmt.Errorf(
			"%d page(s) already exist and would be replaced: %s\n"+
				"  use --prefix to import them alongside",
			len(clashes), strings.Join(clashes, ", "))}
	}

	// The caller's real identity, for the commit as for the record below.
	caller := resolveCaller(root, "")
	for _, p := range rep.Pages {
		// Each page in the language the file gives it (writeLimits): the
		// gate asked about the whole site, which is no one language.
		if why := writeLimits(root, caller, *prefix+p.Name, p.Fields); why != "" {
			return errBlocked{fmt.Errorf("%s: %s", *prefix+p.Name, why)}
		}
		pages[*prefix+p.Name] = p.Fields
	}

	// The same gate every other write goes through. Imported content is content
	// from a system somebody else administered, which makes it the least
	// trustworthy input this program accepts.
	types, err := gateWrite(root, pages)
	if err != nil {
		return err
	}
	who, message := caller.recordedAs(*author, fmt.Sprintf("import %d page(s) from %s", len(rep.Pages), src))
	// Merged with whatever landed since it was read, and refused where
	// somebody else wrote a page this brings (a merge conflict), so a page
	// that arrived meanwhile is neither replaced nor dropped.
	cid, _, err := site.SaveDraftOver(s, pages, message, who, base)
	if err != nil {
		var imported []string
		for _, pg := range rep.Pages {
			imported = append(imported, *prefix+pg.Name)
		}
		return conflictError(err, imported)
	}
	if err := types.Keep(nil); err != nil {
		return err
	}

	// Where these pages came from. An import is content this program converted
	// out of somebody else's export, which is a thing it knows and the
	// operator would otherwise have to assert page by page before the first
	// publish. See markgenerated.go.
	//
	// Answered for by whoever imported them, as the transfer screen's are.
	// Named by --author, the person it named was one of the people whose
	// model's or program's pages are in the draft (draftStarters), and so
	// not asked to read anybody else's.
	markGeneratedQuietly(root, s, who,
		"imported from "+string(src)+" by quilzo import")

	// The caller's real identity and its real verification state. The first
	// version recorded this as a verified service principal, which the audit
	// package refused outright — a service is only a service because a
	// credential proved it. The record was silently dropped, leaving the least
	// trustworthy operation in the system as the one with no log entry.
	record(root, audit.Record{
		Action: "import", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"source": string(src), "pages": fmt.Sprintf("%d", len(rep.Pages)),
			"skipped":   fmt.Sprintf("%d", len(rep.Skipped)),
			"redirects": fmt.Sprintf("%d", len(rep.Redirects)),
			"commit":    short(cid), "author": who,
		},
	})

	// Written, not just described. The report says to serve this file, and a
	// message naming a file the tool did not produce is the kind of instruction
	// people follow once and then stop trusting.
	if len(rep.Redirects) > 0 && *redirectsOut != "" {
		out := struct {
			Redirects []seo.Redirect `json:"redirects"`
		}{rep.Redirects}
		if err := saveJSON(*redirectsOut, out); err != nil {
			return fmt.Errorf("the pages were imported but the redirect map "+
				"could not be written (%w). Links to the old URLs will break "+
				"until it exists", err)
		}
		w.Human("\n  wrote %s%s%s with %d redirect(s)\n",
			bold, *redirectsOut, reset, len(rep.Redirects))
		w.Human("  %sserve them: quilzo site --redirects %s%s\n",
			dim, *redirectsOut, reset)
	}

	w.Human("\n  draft %s\n", short(cid))
	w.Human("  %snothing is public until someone publishes%s\n", dim, reset)
	return nil
}

func cmdMedia(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"formats"}
	}
	switch args[0] {
	case "add":
		return mediaAdd(root, args[1:])
	case "get":
		return mediaGet(root, args[1:])
	case "list":
		return mediaList(root, args[1:])
	case "remove":
		return mediaRemove(root, args[1:])
	case "replace":
		return mediaReplace(root, args[1:])
	case "renditions":
		return mediaRenditions(root, args[1:])
	case "origin":
		return mediaOrigin(root, args[1:])
	case "focus":
		return mediaFocus(root, args[1:])
	case "edit":
		return mediaEdit(root, args[1:])
	case "generate":
		return mediaGenerate(root, args[1:])
	case "captions":
		return mediaCaptions(root, args[1:])
	case "transcribe":
		return mediaTranscribe(root, args[1:])
	case "speak":
		return mediaSpeak(root, args[1:])
	case "film":
		return mediaFilm(root, args[1:])
	case "verify":
		return cmdMediaVerify(root, args[1:])
	case "formats":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return mediaFormats()
	default:
		return errMisused{fmt.Errorf("unknown media command %q; try add, get, list, "+
			"remove, replace, renditions, origin, focus, edit, generate, "+
			"captions, transcribe, speak, verify or formats", args[0])}
	}
}

// mediaRenditions makes the narrower copies for pictures that have none.
//
// New uploads get them at the point they are stored. This is for everything
// uploaded before that existed: without it a library keeps serving one file per
// picture to every reader forever, and the only way to fix it would be
// re-uploading every image — which changes every id and every page that names
// one.
//
// Idempotent. A picture that already has its copies is skipped, so this can be
// run after every upload batch or from a cron job without making a second set.
func mediaRenditions(root string, args []string) error {
	fs := flag.NewFlagSet("renditions", flag.ContinueOnError)
	dry := fs.Bool("dry-run", false, "say what would be made, and make nothing")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	lib, err := openMedia(root)
	if err != nil {
		return fmt.Errorf("the media library could not be opened: %w", err)
	}
	all, err := lib.List()
	if err != nil {
		return err
	}

	made, skipped, saved := 0, 0, int64(0)
	for _, f := range all {
		if f.Kind != media.Image || len(f.Renditions) > 0 || f.Width == 0 {
			skipped++
			continue
		}
		// A rendition is itself in the library, and re-rendering one is how a
		// library grows a chain of ever smaller pictures.
		if strings.Contains(f.Name, "-480w.") ||
			strings.Contains(f.Name, "-960w.") ||
			strings.Contains(f.Name, "-1440w.") {
			skipped++
			continue
		}
		if *dry {
			// The work is done and thrown away, rather than assumed.
			//
			// This used to print "would make copies of" for any picture wide
			// enough, and the real run then made none — because a narrower
			// copy is kept only when it is actually smaller, and for a flat
			// graphic a 480-wide JPEG can be larger than the PNG it came
			// from. A dry run exists to say what would happen, so saying
			// something else is the only bug it can have.
			_, body, gerr := lib.Get(f.ID)
			if gerr != nil {
				return gerr
			}
			would, rerr := media.Renditions(f.Format, body, lib.Options)
			if rerr != nil || len(would) == 0 {
				skipped++
				continue
			}
			w.Human("would make %d cop(ies) of %s%s%s %s(%dx%d)%s\n",
				len(would), bold, f.Name, reset, dim, f.Width, f.Height, reset)
			for _, m := range would {
				w.Human("  %sat %dw · %d kB%s\n", dim, m.Width,
					len(m.Body)/1000, reset)
			}
			made++
			continue
		}
		_, body, gerr := lib.Get(f.ID)
		if gerr != nil {
			return gerr
		}
		// Through Put, which is where renditions are made — so this command
		// cannot make a different set from the one an upload makes.
		if perr := lib.Put(f, body); perr != nil {
			return perr
		}
		after, serr := lib.Stat(f.ID)
		if serr != nil {
			return serr
		}
		if len(after.Renditions) == 0 {
			skipped++
			continue
		}
		made++
		for _, r := range after.Renditions {
			saved += f.Size - r.Size
			w.Human("  %s%s at %dw · %d kB%s\n", dim, short(r.ID), r.Width,
				r.Size/1000, reset)
		}
		w.Human("%s%s%s\n", bold, f.Name, reset)
	}
	for _, note := range lib.Warnings {
		w.Human("  %s%s%s\n", dim, note, reset)
	}
	if w.JSON(map[string]any{"made": made, "skipped": skipped}) {
		return nil
	}
	w.Human("\n%s%d picture(s) given narrower copies, %d skipped%s\n",
		bold, made, skipped, reset)
	if made > 0 && !*dry {
		w.Human("  %sa reader on a phone now fetches the width their screen "+
			"can use%s\n", dim, reset)
		w.Human("  %spages do not change: the layouts ask for these by "+
			"themselves%s\n", dim, reset)
	}
	return nil
}

// mediaRemove takes a file out of the library.
//
// The admin has had this button since the library existed and the command line
// had nothing: files could be added from three interfaces and removed from one,
// so an operator working in a terminal had no way to undo an upload. The
// library's own Remove is what the button calls; this calls the same function.
//
// A file the live site uses is refused unless somebody says otherwise. The
// library's comment argues that a 404 is better than an image that silently
// changed, and that is right about the storage layer — but a command that
// quietly breaks a published page is not the same thing as a visible failure,
// and the check is cheap because `quilzo rights` already walks the content for
// image references.
func mediaRemove(root string, args []string) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	force := fs.Bool("force", false,
		"remove it even though a published page uses it")
	// The flags on either side of what it acts on, as `media captions` takes
	// them. Read from the front only, `quilzo media remove --force ID` was
	// answered with the usage line.
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo media remove <id> [--force]")}
	}
	id := pos[0]

	lib, err := openMedia(root)
	if err != nil {
		return fmt.Errorf("the media library could not be opened: %w", err)
	}
	f, err := lib.Stat(id)
	if err != nil {
		return err
	}

	if !*force {
		if used, uerr := mediaInUse(root, id); uerr == nil && used {
			return errBlocked{fmt.Errorf(
				"%s is used by the live site. Removing it would leave a "+
					"published page pointing at a 404.\n"+
					"  Publish a page that does not use it, or pass --force",
				short(id))}
		}
	}

	if err := lib.Remove(id); err != nil {
		return err
	}
	// The narrower copies go with it. They exist only for this picture, and a
	// library holding renditions of a file that is gone is holding bytes
	// nothing can reach.
	gone := 0
	for _, r := range f.Renditions {
		if rerr := lib.Remove(r.ID); rerr == nil {
			gone++
		}
	}
	record(root, resolveCaller(root, "").auditRecord("media.remove", "/",
		audit.Success, map[string]string{"id": short(id), "file": f.Name,
			"renditions": fmt.Sprint(gone)}))
	if w.JSON(map[string]any{"removed": id, "name": f.Name}) {
		return nil
	}
	w.Human("removed %s%s%s\n", bold, f.Name, reset)
	if gone > 0 {
		w.Human("  %sand %d narrower copy(ies) that existed only for it%s\n",
			dim, gone, reset)
	}
	w.Human("  %sanything still pointing at it now gets a 404, which is "+
		"visible%s\n", dim, reset)
	return nil
}

// mediaInUse reports whether the live content references an asset.
//
// Built on the same walk `quilzo rights` uses, so "in use" means here exactly
// what it means there.
func mediaInUse(root, id string) (bool, error) {
	s, err := open(root)
	if err != nil {
		return false, err
	}
	// Nothing published uses nothing, rather than being a question that
	// could not be answered.
	if s.GetRef(site.RefLive) == "" {
		return false, nil
	}
	lib, err := openMedia(root)
	if err != nil {
		return false, err
	}
	uses, err := assetUses(s, lib, site.RefLive)
	if err != nil {
		return false, err
	}
	if _, used := uses[id]; used {
		return true, nil
	}
	// A narrower copy is used when its parent is: no page names it, the
	// browser chooses it from a srcset, and removing it would leave a
	// candidate the browser may pick and fail to fetch.
	f, serr := lib.Stat(id)
	if serr == nil && f.RenditionOf != "" {
		_, used := uses[f.RenditionOf]
		return used, nil
	}
	// And a caption file is used when a video the live site shows carries
	// it. No page names it either, the site reads it off the video; removed,
	// it took the captions off the published page with no publish, which
	// is the WCAG 1.2.2 failure the gate exists to refuse.
	if serr == nil && f.Kind == media.Caption {
		for _, u := range uses {
			for _, t := range u.File.Tracks {
				if t.ID == id {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// mediaList prints what the library holds.
//
// There was no way to ask. Files went in and the id came back once, on the
// terminal that put them there; a week later the only route to the path a page
// needs was reading the store by hand. The assistant interface could already
// list them, which made the gap plainer rather than smaller.
//
// The path comes first on each line, because that is the part being copied.
func mediaList(root string, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	all := fs.Bool("all", false,
		"include the narrower copies made for phones")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	lib, err := openMedia(root)
	if err != nil {
		return fmt.Errorf("the media library could not be opened: %w", err)
	}
	files, err := lib.List()
	if err != nil {
		return err
	}
	// Renditions are hidden. They are files, and they are not answers to
	// "which picture goes on this page" — a library of eighteen pictures
	// listed fifty entries once every picture had its narrower copies, and the
	// listing exists to be read.
	if !*all {
		kept := files[:0]
		for _, f := range files {
			if f.RenditionOf == "" {
				kept = append(kept, f)
			}
		}
		files = kept
	}
	if w.JSON(files) {
		return nil
	}
	// Built from the whole library rather than from the filtered list: a
	// picture may be superseded by a file this listing is hiding, and the
	// interesting direction is the one the reader cannot see from the record
	// they are looking at. Supersedes points backwards, so there is no other
	// way to answer "has this one been retired".
	replacedBy := map[string][]string{}
	if everything, lerr := lib.List(); lerr == nil {
		for _, f := range everything {
			if f.Supersedes != "" {
				replacedBy[f.Supersedes] = append(replacedBy[f.Supersedes], f.Name)
			}
		}
	}
	// Sorted, because nothing stops two pictures claiming to replace the same
	// one — retire it, then retire it again with something else — and a list
	// that named whichever the map happened to yield would say something
	// different each time it was read.
	for id := range replacedBy {
		sort.Strings(replacedBy[id])
	}
	if len(files) == 0 {
		w.Human("nothing has been uploaded\n")
		w.Human("  %squilzo media add photo.png --alt \"...\"%s\n", dim, reset)
		return nil
	}
	for _, f := range files {
		w.Human("/media/%s%s%s\n", bold, f.ID, reset)
		w.Human("  %s%s · %s · %d bytes", dim, f.Name, f.Format, f.Size)
		if f.Width > 0 {
			w.Human(" · %dx%d", f.Width, f.Height)
		}
		// Whether a recording has sound decides what a page showing it needs
		// and whether it may be a backdrop, and it was said only once, when
		// the file was added.
		if f.Kind == media.Video {
			w.Human(" · %s", soundPhrase(f))
		}
		w.Human("%s\n", reset)
		if f.Alt != "" {
			w.Human("  %s%s%s\n", dim, f.Alt, reset)
		}
		if n := len(f.Renditions); n > 0 {
			w.Human("  %s%d narrower copy(ies) for phones%s\n", dim, n, reset)
		}
		// The half a succession is recorded for. Storing the fact and never
		// showing it would leave the next person to find the retired picture
		// in this list with no way to know it was retired.
		if f.Supersedes != "" {
			if was, serr := lib.Stat(f.Supersedes); serr == nil {
				w.Human("  %sreplaces %s%s\n", dim, was.Name, reset)
			} else {
				w.Human("  %sreplaces %s, which is no longer stored%s\n",
					dim, short(f.Supersedes), reset)
			}
		}
		if by := replacedBy[f.ID]; len(by) > 0 {
			w.Human("  %sreplaced by %s%s\n", yellow, strings.Join(by, " and "), reset)
		}
		if f.Kind == media.Image && f.Alt == "" {
			// Not a refusal: it is already stored. But a picture with no
			// description fails the accessibility gate at publish, and finding
			// that out here is cheaper than finding it out then.
			w.Human("  %sno description; a page using this will not publish%s\n",
				dim, reset)
		}
	}
	return nil
}

func mediaFormats() error {
	if w.JSON(map[string]any{"accepted": media.Accepted()}) {
		return nil
	}
	w.Human("%saccepted%s\n  %s\n\n", bold, reset,
		strings.Join(media.Accepted(), ", "))
	w.Human("%srefused, with reasons%s\n", bold, reset)
	for _, ext := range []string{"svg", "html", "js", "php", "zip", "docx", "exe"} {
		w.Human("  %s%-6s%s %s\n", dim, ext, reset,
			wrapIndent(media.WhyRefused(ext), 62, 9))
	}
	w.Human("\n  %severy accepted format is decoded, not sniffed: magic bytes "+
		"are%s\n", dim, reset)
	w.Human("  %sbypassable with a polyglot, so the file has to actually parse%s\n",
		dim, reset)
	return nil
}

func mediaAdd(root string, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	alt := fs.String("alt", "", "description, required for images (WCAG 1.1.1)")
	// The browser's "Decorative, and needs no description", which the
	// command line told people to wait for.
	decorative := fs.Bool("decorative", false,
		"the image is decorative and needs no description")
	replaceAlt := fs.Bool("replace-alt", false,
		"if the file is already in the library, give it this description "+
			"instead of the one it has, wherever it is used")
	// The flags on either side of what it acts on, as `media captions` takes
	// them. Read from the front only, `quilzo media add --alt "…" FILE` was
	// answered with the usage line.
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo media add <file> [--alt \"...\" | --decorative] [--replace-alt]")}
	}
	if *decorative && strings.TrimSpace(*alt) != "" {
		return fmt.Errorf("--decorative says the image needs no description, " +
			"and --alt gives it one; say which")
	}

	body, err := asWords(atomicfile.Read(pos[0]))
	if err != nil {
		return err
	}
	f, err := media.Accept(pos[0], body, time.Now())
	if err != nil {
		return errBlocked{err}
	}

	// Optimised after acceptance, never before. Accept decodes the file to
	// prove it is what it claims to be, and optimising first would mean
	// re-encoding bytes nothing had validated — handing the optimiser the
	// polyglot the format check exists to catch.
	if f.Kind == media.Image {
		cfg, cerr := loadConfig(root)
		if cerr != nil {
			return cerr
		}
		opt, oerr := media.Optimise(f.Format, body, mediaOptions(cfg))
		if oerr != nil {
			// Reported, not fatal. The file has already been proved to be a
			// valid image; failing the upload because the optimiser could not
			// improve it would refuse something acceptable.
			fmt.Fprintf(os.Stderr, "  %snot optimised: %v%s\n", noteDim, oerr, noteReset)
		} else if len(opt.Did) > 0 {
			body = opt.Body
			for _, did := range opt.Did {
				fmt.Fprintf(os.Stderr, "  %s%s%s\n", noteDim, did, noteReset)
			}
			if opt.StrippedMetadata {
				fmt.Fprintf(os.Stderr, "  %sthe original carried metadata — a "+
					"photograph from a phone usually holds GPS coordinates%s\n",
					noteYellow, noteReset)
			}
			// Re-accepted so the stored id is the hash of what is actually
			// stored. Skipping this would file the optimised bytes under the
			// original's hash, and every integrity check downstream would be
			// verifying a claim about a file that no longer exists.
			f, err = media.Accept(pos[0], body, time.Now())
			if err != nil {
				return fmt.Errorf("the optimised image no longer validates, "+
					"so it has not been stored: %w", err)
			}
		}
		if len(body) > media.SingleFileWarn {
			fmt.Fprintf(os.Stderr, "  %sthis one file is %d KB; a page carrying "+
				"a few of these will be slow on a phone%s\n",
				noteYellow, len(body)/1024, noteReset)
		}
	}

	// Alt text is required at the point an image enters, not checked later. A
	// library full of undescribed images is a library somebody has to go back
	// through, and nobody ever does.
	lib, err := openMedia(root)
	if err != nil {
		return fmt.Errorf("the media library could not be opened: %w", err)
	}
	// A file already here keeps its description unless --replace-alt asks
	// for this one instead (medialib.Arriving), so a description is needed
	// only of a new file, or of one whose description is being replaced.
	_, _, here := lib.Arriving(f, false)
	if f.Kind == media.Image && strings.TrimSpace(*alt) == "" && !*decorative && (!here || *replaceAlt) {
		return errBlocked{fmt.Errorf(
			"this image needs a description: --alt \"what it shows\"\n" +
				"  Say what the image conveys, not that it is an image. If it is " +
				"purely decorative, pass --decorative, which is a claim you are " +
				"making rather than a step being skipped")}
	}
	f.Alt = strings.TrimSpace(*alt)
	upload := f
	f, was, here := lib.Arriving(upload, *replaceAlt)

	// Stored, which it was not.
	//
	// This command validated the bytes, wrote an audit record saying the upload
	// had succeeded, printed "accepted", and then dropped the file. Nothing was
	// ever in the library, so nothing was ever served — and the audit log said
	// otherwise, which is worse than the missing feature.
	//
	// internal/medialib exists precisely for this and its own package comment
	// says so: "stores accepted uploads, which nothing did". It was written and
	// the command was never wired to it. Found by adding three images for a
	// demonstration and finding an empty picker.
	if !here || f.Alt != was.Alt {
		if err := lib.Put(f, body); err != nil {
			return fmt.Errorf("%s was accepted and could not be stored: %w", f.Name, err)
		}
	}
	// What the probe found when it was stored: whether a recording has sound,
	// which decides whether a page showing it owes captions or a description.
	if f.Kind == media.Video {
		if stored, serr := lib.Stat(f.ID); serr == nil {
			f.Sound = stored.Sound
		}
	}

	// An accepted upload is a file this site will serve to the public.
	// Recorded before the JSON answer as well as the words, which it was not:
	// `--json` returned first and the upload went unlogged.
	detail := map[string]string{"file": f.Name, "id": short(f.ID), "format": string(f.Format)}
	if f.Kind == media.Video {
		detail["sound"] = f.SoundWord()
	}
	if w.JSON(f) {
		record(root, resolveCaller(root, "").auditRecord("media.add", "/", audit.Success, detail))
		return nil
	}
	record(root, resolveCaller(root, "").auditRecord("media.add", "/", audit.Success, detail))
	if here {
		w.Human("%s\n", medialib.AlreadyHere(upload.Name, was, f))
		if f.Alt == was.Alt && upload.Alt != was.Alt {
			w.Human("  %sto give it your description instead: --replace-alt%s\n", dim, reset)
		}
	} else {
		w.Human("stored %s%s%s\n", bold, f.Name, reset)
	}
	w.Human("  %s%s · %s · %d bytes", dim, f.Format, f.Kind, f.Size)
	if f.Width > 0 {
		w.Human(" · %dx%d", f.Width, f.Height)
	}
	w.Human("%s\n", reset)
	// The whole id, and the path a page actually asks for.
	//
	// This printed f.ID[:32] — half of it. The id is the only thing anybody
	// wants from this command, and a truncated one put into a page 404s, so
	// what it printed was a value that looked usable and was not. Found by
	// building a demo page from the output and getting four grey boxes.
	w.Human("  %sid %s%s\n", dim, f.ID, reset)
	w.Human("  %sin a page: /media/%s%s\n", dim, f.ID, reset)
	if f.Kind == media.Video {
		switch f.SoundWord() {
		case "no":
			w.Human("  %sno sound: a page showing it needs its description rather than captions, and it may be a backdrop%s\n", dim, reset)
		case "yes":
			w.Human("  %shas sound: a page showing it needs captions (quilzo media captions)%s\n", dim, reset)
		default:
			w.Human("  %swhether it has sound could not be read (no ffprobe here), so a page showing it needs captions%s\n", dim, reset)
		}
	}
	if !f.Inline() {
		w.Human("  %sserved as a download, not rendered in the page's origin%s\n",
			dim, reset)
	}
	return nil
}

func mediaGet(root string, args []string) error {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	alt := fs.String("alt", "", "description, required for images")
	// The flags on either side of what it acts on, as `media captions` takes
	// them. Read from the front only, `quilzo media get --alt "…" URL` was
	// answered with the usage line.
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo media get <https://...> [--alt \"...\"]")}
	}

	c := fetch.For("import")
	res, err := c.Get(context.Background(), pos[0])
	if err != nil {
		return errBlocked{err}
	}
	f, err := keepFetched(root, res, *alt)
	if errors.Is(err, errNeedsAlt) {
		return errBlocked{fmt.Errorf("this image needs a description: --alt \"...\"")}
	}
	if err != nil {
		return errBlocked{fmt.Errorf("%s: %w", pos[0], err)}
	}

	if w.JSON(f) {
		return nil
	}
	record(root, resolveCaller(root, "").auditRecord("media.get", "/",
		audit.Success, map[string]string{"file": f.Name, "id": short(f.ID),
			"format": string(f.Format), "source": f.Source}))
	w.Human("fetched and stored %s%s%s\n", bold, f.Name, reset)
	if f.Alt != strings.TrimSpace(*alt) {
		w.Human("  %sit was already in the library, and keeps the description %q%s\n",
			dim, f.Alt, reset)
	}
	w.Human("  %sfrom %s%s\n", dim, res.FinalURL, reset)
	w.Human("  %s%s · %d bytes%s\n", dim, f.Format, f.Size, reset)
	w.Human("  %sid %s%s\n", dim, f.ID, reset)
	w.Human("  %sin a page: /media/%s%s\n", dim, f.ID, reset)
	return nil
}

// importRecords writes an imported collection back into the store.
//
// The records keep the ids the export gave them. Fresh ids would make every
// record a different record from the one anything else links to, and the
// broken relations are found by a reader rather than by this command.
//
// named is whoever --author credits, and the records are recorded as the
// caller's whatever it names (recordedAs), as the pages are.
func importRecords(root string, s *store.Store, rep *importer.Report,
	named string) error {

	recs := make([]collection.Record, 0, len(rep.Records))
	for _, r := range rep.Records {
		recs = append(recs, collection.Record{
			ID: r.ID, Fields: r.Fields, Created: r.Created, Updated: r.Updated,
		})
	}
	caller := resolveCaller(root, "")
	// Into the collection the file names, asked about that collection as
	// `quilzo records import` asks. The gate could not know it and asked
	// about the whole site, so a token issued `--types policy` wrote a file
	// of products into the products collection.
	if err := authorise(root, caller, auth.ActEditDraft, auth.DataResource(rep.Collection)); err != nil {
		return err
	}
	author, _ := caller.recordedAs(named, "")
	// Checked and written against the draft as it is under the lock
	// (commitTree), so a record somebody wrote meanwhile is neither replaced
	// nor dropped.
	var written []collection.Record
	if err := commitTree(s, author, func(tree string) (string, string, error) {
		// Refuse to overwrite, exactly as the page path does. An import that
		// silently replaced a record somebody edited is the worst way to
		// discover the ids collided.
		var clashes []string
		for _, r := range rep.Records {
			if _, err := collection.Get(s, tree, rep.Collection, r.ID); err == nil {
				clashes = append(clashes, r.ID)
			}
		}
		if len(clashes) > 0 {
			shown := clashes
			if len(shown) > 5 {
				shown = shown[:5]
			}
			return "", "", errBlocked{fmt.Errorf(
				"%d record(s) already exist in %s and would be replaced: %s",
				len(clashes), rep.Collection, strings.Join(shown, ", "))}
		}
		// RestoreMany, not PutMany: the dates the export carried are real
		// information and no destination can reconstruct them. A catalogue
		// that arrives with every item created at import time sorts wrongly
		// from its first day.
		next, put, err := collection.RestoreMany(s, tree, rep.Collection, recs,
			time.Now())
		written = put
		_, message := caller.recordedAs(named, fmt.Sprintf("import %d record(s) into %s",
			len(put), rep.Collection))
		return next, message, err
	}); err != nil {
		return err
	}
	cid := s.GetRef(site.RefDraft)

	record(root, audit.Record{
		Action: "import", Resource: "/" + rep.Collection, Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"source": string(rep.Source), "collection": rep.Collection,
			"records": fmt.Sprintf("%d", len(written)),
			"skipped": fmt.Sprintf("%d", len(rep.Skipped)),
			"commit":  short(cid), "author": author,
		},
	})

	if w.JSON(map[string]any{
		"collection": rep.Collection, "records": len(written),
		"skipped": rep.Skipped, "commit": cid,
	}) {
		return nil
	}
	w.Human("\n%s%d record(s)%s into %s%s%s\n",
		bold, len(written), reset, bold, rep.Collection, reset)
	w.Human("\n  draft %s\n", short(cid))
	return nil
}

// errNeedsAlt is a fetched picture that came with no description.
var errNeedsAlt = errors.New("an image needs a description")

// keepFetched checks a fetched file, makes a picture smaller where it can,
// and keeps it in the media library with its description and where it came
// from: `quilzo media get` and `quilzo site import` both come in here. A
// picture with no description is refused: one somebody did not write is not
// one this makes up.
func keepFetched(root string, res *fetch.Result, alt string) (media.File, error) {
	if res.Status != 0 && res.Status != 200 {
		return media.File{}, fmt.Errorf("answered %d, not a file", res.Status)
	}
	if res.Truncated {
		return media.File{}, fmt.Errorf("larger than the fetcher reads, so only part of it came")
	}
	f, err := media.Accept(res.FinalURL, res.Body, time.Now())
	if err != nil {
		return media.File{}, fmt.Errorf("fetched but refused: %w", err)
	}
	if f.Kind == media.Image && strings.TrimSpace(alt) == "" {
		return media.File{}, errNeedsAlt
	}
	f.Alt = strings.TrimSpace(alt)
	f.Source = res.FinalURL

	// The same pipeline an uploaded image goes through.
	//
	// `media get` once ran no optimiser at all, which made it the one path
	// that stored a photograph unresized with its EXIF intact — on the
	// surface that fetches a file from somebody else's server, where the
	// uploader is a stranger and the GPS tag is somebody else's home. See
	// mediaOptions.
	body := res.Body
	if f.Kind == media.Image {
		opt, oerr := media.Optimise(f.Format, body, mediaOptionsAt(root))
		if oerr != nil {
			// Reported, not fatal, the same as `media add`: the file has
			// already been proved a valid image, and refusing it because the
			// optimiser could not improve it would refuse something
			// acceptable.
			fmt.Fprintf(os.Stderr, "  %snot optimised: %v%s\n", noteDim, oerr, noteReset)
		} else if len(opt.Did) > 0 {
			body = opt.Body
			for _, did := range opt.Did {
				fmt.Fprintf(os.Stderr, "  %s%s%s\n", noteDim, did, noteReset)
			}
			// Re-accepted, because the id is the hash of the bytes and these
			// are different bytes. Storing them under the original's hash
			// would make every integrity check downstream verify a claim
			// about a file that does not exist.
			reaccepted, rerr := media.Accept(res.FinalURL, body, time.Now())
			if rerr != nil {
				return media.File{}, fmt.Errorf(
					"the optimised image no longer validates, so it has not "+
						"been stored: %w", rerr)
			}
			reaccepted.Alt, reaccepted.Source = f.Alt, f.Source
			f = reaccepted
		}
	}

	// The same hole as `media add` had: fetched, validated, announced, dropped.
	lib, err := openMedia(root)
	if err != nil {
		return media.File{}, fmt.Errorf("the media library could not be opened: %w", err)
	}
	// A file already here keeps its record, description, rights and all, as
	// an upload of it does (medialib.Arriving): fetched again by an import,
	// it replaced the description a person had written with the one the old
	// site gave it.
	f, _, here := lib.Arriving(f, false)
	if here {
		return f, nil
	}
	if err := lib.Put(f, body); err != nil {
		return media.File{}, fmt.Errorf("fetched and could not be stored: %w", err)
	}
	return f, nil
}

// soundPhrase says what the library knows of a recording's sound, in the
// words `media list` and the MCP media list use.
func soundPhrase(f media.File) string {
	switch f.SoundWord() {
	case "no":
		return "no sound"
	case "yes":
		return "has sound"
	}
	return "sound not known"
}
