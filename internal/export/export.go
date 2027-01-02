// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package export gets content out, in formats other systems already read.
//
// # Why this is a property and not a feature
//
// Every CMS has an export button. Most of them produce something only that CMS
// can read, or something that loses half the content, and nobody finds out
// until the day they try to leave — which is the day the vendor's incentive to
// have fixed it was lowest.
//
// So export here is checked the only way that means anything: a round trip.
// Export a site, import what came out, and the result must be the same site.
// The test does exactly that, on every format, and it fails if a single field
// changes. An export that cannot be re-imported is not an export.
//
// GDPR Article 20 asks for "a structured, commonly used and machine-readable
// format", which is the legal floor. The bar this aims at is higher and
// simpler: somebody should be able to leave without asking us for help.
//
// # The formats, and why these three
//
// Markdown with front matter is the universal escape hatch. Hugo, Eleventy,
// Astro, Jekyll and Eleventy read it directly; every other CMS has an importer
// for it. It is the format with the most destinations.
//
// WXR is WordPress's own export format, and WordPress is where most people go.
// Producing it means "move to WordPress" is a file copy rather than a project.
// There is something faintly absurd about writing an exporter for a competitor,
// which is the point: a tool that makes leaving hard is a tool that has to keep
// earning nothing.
//
// JSON is the round trip. It is what this tool's own importer reads, so it is
// the format that carries everything with no loss at all.
//
// # No bundle format
//
// The output is a directory of ordinary files. Not a zip, not a proprietary
// archive with a manifest nobody else parses. Somebody should be able to read
// an export with `ls` and `cat`, and recover a single page from it without
// running anything.
package export

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/rocrate"
)

// Format is an export format.
type Format string

const (
	// Markdown with flat front matter: the most destinations.
	Markdown Format = "markdown"
	// JSON: lossless, and what this tool's own importer reads.
	JSON Format = "json"
	// WXR: WordPress's own format, so leaving for WordPress is a file copy.
	WXR Format = "wxr"
	// ROCrate: the markdown export plus a checksum manifest, for a deposit.
	ROCrate Format = "ro-crate"
)

// Formats lists what can be produced.
func Formats() []Format { return []Format{Markdown, JSON, WXR, ROCrate} }

// File is one output file. Paths are relative and always use forward slashes.
type File struct {
	Path string
	Body []byte
}

// Site is what gets exported.
type Site struct {
	// Banner is the deployment's classification marking, or empty. When set,
	// every exported file carries it — see marked.
	Banner string
	// Pages maps a page name to its fields.
	Pages map[string]any
	// Name and BaseURL describe the site, for formats that carry them.
	Name    string
	BaseURL string
	// Changed is when each page's content last actually changed. Carried into
	// the export because it is real information that most systems cannot
	// reconstruct, and losing it on the way out would make the destination's
	// sitemap wrong from its first day.
	Changed map[string]time.Time
	// Redirects are carried so old URLs keep working after the move. An export
	// without them hands somebody a site that loses its rankings on arrival.
	Redirects []Redirect
	// Licence is an SPDX URI. Only the crate format needs one, and it refuses
	// to build without it rather than guessing on a depositor's behalf.
	Licence string
	// Words is what a page says, as HTML, for a page that is made of parts
	// and has no body. WordPress has no such parts: it was given the title of
	// every page and an empty page under it.
	Words func(page any) string
	// Publisher is who is depositing, for formats that record it.
	Publisher string
	// Collections are the records held in every collection, keyed by
	// collection name.
	//
	// Pages were the only thing exported for a long time, and every format
	// silently wrote none of these. On the demo shop that meant an export
	// produced a catalogue page and no products — twelve records, none of
	// them in the file somebody was handed. "There is no lock-in here, and
	// this is how it is proved" was proved only for pages, because the
	// round-trip test only ever built pages.
	Collections map[string][]Record
	// Commit is the published commit this export is of. Content addressing is
	// what makes it worth recording: the same identifier always names the same
	// bytes, so a reader can ask this store for exactly what was deposited.
	Commit string
}

// Record is one row of a collection.
//
// Declared here rather than reusing the store's own type, matching Redirect
// above: this package describes what an export contains, and coupling it to
// the store's internals would make the file format follow refactors.
type Record struct {
	ID     string         `json:"id"`
	Fields map[string]any `json:"fields"`
	// Created and Updated in unix seconds, zero when unknown. Carried because
	// a catalogue that arrives with every item created today sorts wrongly
	// from its first day, and no destination can reconstruct them.
	Created int64 `json:"created,omitempty"`
	Updated int64 `json:"updated,omitempty"`
}

// Redirect is carried through an export unchanged.
type Redirect struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Permanent bool   `json:"permanent"`
	Note      string `json:"note,omitempty"`
}

// Export renders a site into files.
func Export(f Format, s Site, now time.Time) ([]File, error) {
	if len(s.Pages) == 0 && len(s.Collections) == 0 {
		return nil, fmt.Errorf("there is nothing published to export")
	}
	var (
		files []File
		err   error
	)
	switch f {
	case Markdown:
		files, err = exportMarkdown(s)
	case JSON:
		files, err = exportJSON(s)
	case WXR:
		files, err = exportWXR(s, now)
	case ROCrate:
		files, err = exportROCrate(s, now)
	default:
		return nil, fmt.Errorf(
			"unknown format %q; try markdown, json, wxr or ro-crate", f)
	}
	if err != nil {
		return nil, err
	}
	return marked(files, s.Banner), nil
}

// marked puts the deployment's banner on every exported file.
//
// An export leaves the machine. It is the copy that ends up on removable
// media, in somebody's home directory, attached to a mail — and a file with no
// marking on it does not look like a file whose marking was lost, it looks
// like a file that never had one. The transfer manifest records the banner for
// the set; this puts it on each file, because files get separated from the set
// they travelled in and that is exactly when the marking is needed.
//
// Comment syntax by format, so the marking is visible to a reader and inert to
// a parser. A format this does not know how to comment gets no banner rather
// than a corrupted file: an export that will not parse is a worse outcome than
// one whose marking is only in the manifest, and the manifest still has it.
func marked(files []File, banner string) []File {
	if strings.TrimSpace(banner) == "" {
		return files
	}
	out := make([]File, 0, len(files)+1)
	for _, f := range files {
		out = append(out, File{Path: f.Path, Body: markFile(f, banner)})
	}
	// One file at the root for the whole export, always.
	//
	// It covers the formats that cannot carry a comment — JSON is the lossless
	// one this program re-imports, and a banner inside it would change what
	// comes back — and it is where somebody looks who has been handed a
	// directory and does not know what it is.
	out = append(out, File{
		Path: "CLASSIFICATION",
		Body: []byte(banner + "\n\nThis marking applies to everything in " +
			"this directory, including files\nthat carry no marking of " +
			"their own because their format has nowhere to\nput one.\n"),
	})
	return out
}

func markFile(f File, banner string) []byte {
	switch {
	case strings.HasSuffix(f.Path, ".md"):
		// Markdown renders an HTML comment as nothing, so the banner would be
		// invisible in a rendered view — which is the view somebody reads. A
		// plain line is visible in both.
		return []byte(banner + "\n\n" + string(f.Body) + "\n\n" + banner + "\n")
	case strings.HasSuffix(f.Path, ".xml"), strings.HasSuffix(f.Path, ".html"):
		return []byte("<!-- " + banner + " -->\n" + string(f.Body) +
			"\n<!-- " + banner + " -->\n")
	case strings.HasSuffix(f.Path, ".json"), strings.HasSuffix(f.Path, ".jsonld"):
		// JSON has no comments, and a banner injected into the document
		// would change what re-imports. The CLASSIFICATION file at the root
		// covers it.
		return f.Body
	}
	return f.Body
}

// collections returns the collection names in a stable order.
func collections(s Site) []string {
	out := make([]string, 0, len(s.Collections))
	for n := range s.Collections {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func names(s Site) []string {
	out := make([]string, 0, len(s.Pages))
	for n := range s.Pages {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// -- markdown ----------------------------------------------------------------

// exportMarkdown writes one file per page.
//
// Front matter is flat key: value, matching exactly what this tool's importer
// reads. Emitting nested YAML would produce files that look richer and that
// this tool could not read back — an export that fails its own round trip.
func exportMarkdown(s Site) ([]File, error) {
	var out []File
	for _, name := range names(s) {
		fields, ok := s.Pages[name].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("page %q is not an object", name)
		}
		// A page's own id and collection, together, are what tells a
		// record's file from a page's, so a lookbook page naming its own id
		// and its season's collection came back as a record of that
		// collection, and the page was gone. They are set apart as a
		// record's are.
		_, id := fields["id"]
		_, coll := fields["collection"]
		fields = apart(fields, func(k string) bool { return id && coll && (k == "id" || k == "collection") })

		var body string
		var front []string
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			// `body` becomes the document, which is what every consumer of
			// Markdown expects. Leaving it in the front matter would produce a
			// file with an empty document and a very long metadata block.
			if k == "body" {
				body, _ = fields[k].(string)
				continue
			}
			v, err := yamlScalar(fields[k])
			if err != nil {
				return nil, fmt.Errorf("page %q field %q: %w", name, k, err)
			}
			front = append(front, k+": "+v)
		}
		// The day it last changed, unless the page has a date of its own: an
		// event's day, say. Both were written, so the file gave the key twice,
		// which a YAML reader refuses and the rest read as whichever came
		// last, and the page could not be read back.
		if _, own := fields["date"]; !own {
			if t, ok := s.Changed[name]; ok && !t.IsZero() {
				front = append(front, "date: "+t.UTC().Format("2006-01-02"))
			}
		}
		// The page's own name, so a re-import gets it back.
		//
		// Without this line the name is only in the filename, and a reader
		// handed one file has to guess — this tool's own importer guessed from
		// the title, so a round trip renamed every page whose title was not
		// its name. For the front page that is not cosmetic: / serves whatever
		// is called "index", and a site exported and re-imported lost its home
		// page. The JSON exporter had this fixed; markdown did not, and the
		// round-trip test only covered JSON.
		//
		// `slug` rather than a key of this tool's own invention because Hugo,
		// Jekyll and Astro all already read it and mean the same thing by it.
		//
		// Quoted, as every other value is. It was the one written bare, so a
		// page called 404 or 2024 had the number for a link, true a yes and
		// null nothing, and a page read back on its own lost its name to its
		// title's.
		if _, already := fields["slug"]; !already {
			front = append(front, "slug: "+quoteYAML(name))
			sort.Strings(front)
		}

		var b strings.Builder
		b.WriteString("---\n")
		for _, line := range front {
			b.WriteString(line + "\n")
		}
		b.WriteString("---\n\n")
		b.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			b.WriteString("\n")
		}
		out = append(out, File{Path: "content/" + name + ".md", Body: []byte(b.String())})
	}

	// One directory per collection, one file per record. That is the shape
	// Hugo, Astro and Eleventy all call a section, so a catalogue arrives
	// somewhere else as a catalogue rather than as a blob somebody has to
	// write a script for.
	for _, coll := range collections(s) {
		for _, r := range s.Collections[coll] {
			f, err := recordFile(coll, r)
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
	}

	out = append(out, readme(Markdown, s))
	if f, ok := redirectFile(s); ok {
		out = append(out, f)
	}
	return out, nil
}

// bookkeeping is what a record's file says about the record beside its
// fields: which it is, the collection it belongs to, and when it was made
// and last changed.
var bookkeeping = map[string]bool{"id": true, "collection": true, "created": true, "updated": true}

// ownKey is where a page's or record's own fields of those names are
// written, as one map.
//
// They were written beside the export's own, so a product with its own
// collection ("Spring 2027") or id ("SKU-1") gave the key twice, which a
// YAML reader refuses, and one with its own created ("5 January") was
// refused as not a time: one such record and the whole export no longer
// read back. A field of this name goes with them, and so does one holding
// what reads as them, so the reader can always tell the two apart. A page
// or record with none of them is written as it always was, so an earlier
// export reads as it did.
const ownKey = "fields"

// apart returns fields with those clash names moved under ownKey, and a
// field called ownKey with them, or on its own when it reads as such a set
// (isOwn). It returns fields itself when nothing moves, and a copy when
// something does: the site's page or record is not the export's to change.
func apart(fields map[string]any, clash func(string) bool) map[string]any {
	own := map[string]any{}
	for k, v := range fields {
		if clash(k) {
			own[k] = v
		}
	}
	if v, ok := fields[ownKey]; ok && (len(own) > 0 || isOwn(v)) {
		own[ownKey] = v
	}
	if len(own) == 0 {
		return fields
	}
	out := maps.Clone(fields)
	for k := range own {
		delete(out, k)
	}
	out[ownKey] = own
	return out
}

// isOwn says whether a value under ownKey is fields set apart: a map of
// nothing but the names apart moves.
func isOwn(v any) bool {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return false
	}
	for k := range m {
		if !bookkeeping[k] && k != ownKey {
			return false
		}
	}
	return true
}

// recordFile writes one collection record as markdown with front matter.
func recordFile(coll string, r Record) (File, error) {
	fields := map[string]any{}
	for k, v := range r.Fields {
		fields[k] = v
	}
	var body string
	if b, ok := fields["body"].(string); ok {
		body = b
		delete(fields, "body")
	}
	fields = apart(fields, func(k string) bool { return bookkeeping[k] })

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var front []string
	for _, k := range keys {
		v, err := yamlScalar(fields[k])
		if err != nil {
			return File{}, fmt.Errorf("%s record %q field %q: %w",
				coll, r.ID, k, err)
		}
		front = append(front, k+": "+v)
	}
	// The record's own identity, and the collection it belongs to. Without the
	// id a re-import invents new ones, so every link between records breaks
	// and nobody notices until a page renders an empty relation.
	front = append(front, "id: "+quoteYAML(r.ID), "collection: "+quoteYAML(coll))
	if r.Created > 0 {
		front = append(front,
			"created: "+quoteYAML(time.Unix(r.Created, 0).UTC().Format(time.RFC3339)))
	}
	if r.Updated > 0 {
		front = append(front,
			"updated: "+quoteYAML(time.Unix(r.Updated, 0).UTC().Format(time.RFC3339)))
	}
	sort.Strings(front)

	var b strings.Builder
	b.WriteString("---\n")
	for _, line := range front {
		b.WriteString(line + "\n")
	}
	b.WriteString("---\n\n")
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteString("\n")
	}
	return File{
		Path: "content/" + coll + "/" + r.ID + ".md",
		Body: []byte(b.String()),
	}, nil
}

// flowJSON writes a nested value as compact JSON on one line.
//
// JSON is a subset of YAML 1.2, so a flow mapping is read as a mapping by every
// front-matter parser in use. It stays on one line because the alternative is a
// hand-rolled block emitter, and indentation is exactly where a hand-rolled
// emitter is wrong.
func flowJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("this value cannot be written as front matter: %w",
			err)
	}
	return string(b), nil
}

// yamlScalar renders a value as a quoted YAML scalar.
//
// Always quoted, always double, with the two characters that matter escaped.
// Unquoted YAML scalars are a minefield — `no` is false, `1.0` is a float,
// `12:30` is a sexagesimal integer in YAML 1.1, and a leading `&` is an anchor.
// Quoting everything makes the output boring, which is the goal.
func yamlScalar(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return quoteYAML(t), nil
	case bool:
		return fmt.Sprintf("%t", t), nil
	case float64:
		return fmt.Sprintf("%v", t), nil
	case nil:
		return `""`, nil
	case []any:
		// A flow sequence keeps it on one line, which keeps the front matter
		// flat — the subset this tool reads back.
		parts := make([]string, 0, len(t))
		for _, item := range t {
			s, err := yamlScalar(item)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case map[string]any:
		// A nested value, written as JSON — which is valid YAML flow style, so
		// Hugo, Astro, Eleventy and Jekyll all read it back as the map it is.
		//
		// This used to refuse. A page built with the shipped layouts has a hero
		// and a list of sections, both of them maps, so `export markdown`
		// failed outright on the shape this product tells people to write — and
		// the export section of the help says "there is no lock-in here, and
		// this is how it is proved". It proved the opposite for every site with
		// a hero on its front page.
		//
		// Marshalled by encoding/json rather than emitted by hand: the quoting
		// and escaping rules are the part that goes wrong, and they are already
		// written.
		return flowJSON(t)
	}
	return "", fmt.Errorf("%T cannot be written as front matter", v)
}

func quoteYAML(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// -- json --------------------------------------------------------------------

func exportJSON(s Site) ([]File, error) {
	// A map of name to fields, which is one of the two shapes the importer
	// reads. Chosen over an array because it makes a page recoverable by name
	// with a text editor.
	body, err := json.MarshalIndent(s.Pages, "", "  ")
	if err != nil {
		return nil, err
	}
	out := []File{{Path: "content/pages.json", Body: append(body, '\n')}}

	if len(s.Changed) > 0 {
		when := map[string]string{}
		for name, t := range s.Changed {
			if !t.IsZero() {
				when[name] = t.UTC().Format(time.RFC3339)
			}
		}
		b, err := json.MarshalIndent(when, "", "  ")
		if err != nil {
			return nil, err
		}
		// Beside content/ rather than inside it. A directory called content
		// should hold content: this sat next to pages.json, so the obvious
		// `quilzo import content/*.json` failed on a file this tool wrote
		// itself, which reads as the importer being broken.
		out = append(out, File{Path: "last-changed.json", Body: append(b, '\n')})
	}

	// One file per collection, under content/, so `quilzo import
	// content/products.json` is the obvious command and it works. A single
	// combined file would make recovering one collection a scripting job.
	for _, coll := range collections(s) {
		b, err := json.MarshalIndent(
			map[string]any{"collection": coll, "records": s.Collections[coll]},
			"", "  ")
		if err != nil {
			return nil, err
		}
		out = append(out, File{
			Path: "content/" + coll + ".json", Body: append(b, '\n')})
	}

	out = append(out, readme(JSON, s))
	if f, ok := redirectFile(s); ok {
		out = append(out, f)
	}
	return out, nil
}

// -- wxr ---------------------------------------------------------------------

// exportWXR produces a WordPress import file.
//
// There is something faintly absurd about writing an exporter for a competitor,
// and that is the point. A tool that makes leaving hard is a tool that has
// stopped needing to be good.
func exportWXR(s Site, now time.Time) ([]File, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<rss version="2.0"` + "\n")
	b.WriteString(`  xmlns:content="http://purl.org/rss/1.0/modules/content/"` + "\n")
	b.WriteString(`  xmlns:dc="http://purl.org/dc/elements/1.1/"` + "\n")
	b.WriteString(`  xmlns:wp="http://wordpress.org/export/1.2/">` + "\n")
	b.WriteString("<channel>\n")
	b.WriteString("  <title>" + xmlEscape(s.Name) + "</title>\n")
	b.WriteString("  <link>" + xmlEscape(s.BaseURL) + "</link>\n")
	b.WriteString("  <wp:wxr_version>1.2</wp:wxr_version>\n")

	at := wxrPlaces(s)
	for i, name := range names(s) {
		fields, _ := s.Pages[name].(map[string]any)
		title, _ := fields["title"].(string)
		if title == "" {
			title = name
		}
		body, _ := fields["body"].(string)
		if strings.TrimSpace(body) == "" && s.Words != nil {
			body = s.Words(fields)
		}

		when := now
		if t, ok := s.Changed[name]; ok && !t.IsZero() {
			when = t
		}

		b.WriteString("  <item>\n")
		b.WriteString("    <title>" + xmlEscape(title) + "</title>\n")
		if s.BaseURL != "" {
			b.WriteString("    <link>" + xmlEscape(
				strings.TrimSuffix(s.BaseURL, "/")+"/"+name) + "</link>\n")
		}
		b.WriteString("    <dc:creator>" + xmlEscape(str(fields["byline"])) + "</dc:creator>\n")
		// CDATA rather than escaped text, which is what WordPress writes and
		// what its importer expects. The body is escaped for CDATA below.
		b.WriteString("    <content:encoded><![CDATA[" + cdata(body) + "]]></content:encoded>\n")
		b.WriteString(fmt.Sprintf("    <wp:post_id>%d</wp:post_id>\n", i+1))
		b.WriteString("    <wp:post_date>" +
			when.UTC().Format("2006-01-02 15:04:05") + "</wp:post_date>\n")
		b.WriteString("    <wp:post_name>" + xmlEscape(at[name].slug) + "</wp:post_name>\n")
		b.WriteString("    <wp:status>publish</wp:status>\n")
		if at[name].parent > 0 {
			b.WriteString(fmt.Sprintf("    <wp:post_parent>%d</wp:post_parent>\n", at[name].parent))
		}
		b.WriteString("    <wp:post_type>page</wp:post_type>\n")

		// Everything the WXR shape has no field for goes into postmeta rather
		// than being dropped. A lossy export is the thing this package exists
		// not to be, and postmeta is where WordPress itself puts what it has
		// nowhere else for.
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch k {
			case "title", "body", "byline", "slug":
				continue
			}
			v, err := yamlScalar(fields[k])
			if err != nil {
				continue
			}
			b.WriteString("    <wp:postmeta>\n")
			b.WriteString("      <wp:meta_key>" + xmlEscape(k) + "</wp:meta_key>\n")
			b.WriteString("      <wp:meta_value><![CDATA[" +
				cdata(strings.Trim(v, `"`)) + "]]></wp:meta_value>\n")
			b.WriteString("    </wp:postmeta>\n")
		}
		b.WriteString("  </item>\n")
	}

	// Collections become custom post types, which is what WordPress calls the
	// same idea. The alternative was to drop them, and an export that arrives
	// at WordPress as a shop with no products is not a migration.
	id := len(s.Pages)
	for _, coll := range collections(s) {
		for _, r := range s.Collections[coll] {
			id++
			b.WriteString(wxrRecord(coll, r, id, now))
		}
	}

	b.WriteString("</channel>\n</rss>\n")

	// A page WordPress puts at another address is redirected to it, beside
	// the redirects the site already had: one at docs/v1, with no page at
	// docs, is the page docs-v1 there. The home page is never redirected.
	s.Redirects = append([]Redirect(nil), s.Redirects...)
	for _, name := range names(s) {
		if name == "index" || strings.TrimSuffix(at[name].path, "/") == "/"+name {
			continue
		}
		s.Redirects = append(s.Redirects, Redirect{From: "/" + name, To: at[name].path, Permanent: true,
			Note: "where WordPress puts this page"})
	}

	out := []File{{Path: "content/wordpress-export.xml", Body: []byte(strings.Map(inXML, b.String()))}}
	out = append(out, readme(WXR, s))
	if f, ok := redirectFile(s); ok {
		out = append(out, f)
	}
	return out, nil
}

// inXML is a letter as XML can hold it. It has no way at all to write most
// control marks, and a program that reads one in a page's words, where a word
// processor left it, refuses the whole file and every page in it.
func inXML(r rune) rune {
	switch {
	case r == '\t', r == '\n', r == '\r', r >= 0x20 && r <= 0xFFFD, r >= 0x10000:
		return r
	}
	return ' '
}

// cdata neutralises the one sequence that can end a CDATA section early.
//
// A body containing "]]>" would otherwise close the section and let the rest of
// the content be parsed as markup — which in an export is both a corruption and
// an injection into whatever reads it next.
func cdata(s string) string {
	return strings.ReplaceAll(s, "]]>", "]]]]><![CDATA[>")
}

func xmlEscape(s string) string { return xmlReplacer.Replace(s) }

// Built once rather than per field of per item of per export.
var xmlReplacer = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// -- shared ------------------------------------------------------------------

func redirectFile(s Site) (File, bool) {
	if len(s.Redirects) == 0 {
		return File{}, false
	}
	body, err := json.MarshalIndent(
		map[string]any{"redirects": s.Redirects}, "", "  ")
	if err != nil {
		return File{}, false
	}
	return File{Path: "redirects.json", Body: append(body, '\n')}, true
}

// readme explains the export to whoever opens it, including how to load it
// somewhere else.
//
// Written because an export nobody can work out how to use is an export that
// exists to satisfy a checkbox. The instructions name real tools rather than
// gesturing at "your new platform's documentation".
func readme(f Format, s Site) File {
	var b strings.Builder
	b.WriteString("# Export\n\n")
	fmt.Fprintf(&b, "%d page(s) from %s.\n\n", len(s.Pages), orUnnamed(s.Name))

	switch f {
	case Markdown:
		b.WriteString("`content/` holds one Markdown file per page, with flat\n")
		b.WriteString("`key: value` front matter.\n\n")
		b.WriteString("This is the format with the most destinations:\n\n")
		b.WriteString("- **Hugo**: copy `content/` into your site's `content/`.\n")
		b.WriteString("- **Astro**: copy into `src/content/`, then define a collection.\n")
		b.WriteString("- **Eleventy** and **Jekyll**: copy the files in as-is.\n")
		b.WriteString("- **WordPress**: use a Markdown importer plugin, or take\n")
		b.WriteString("  the `wxr` export instead, which WordPress reads natively.\n")
	case JSON:
		b.WriteString("`content/pages.json` maps each page name to its fields.\n\n")
		b.WriteString("This is the lossless format for content: no page or record\n")
		b.WriteString("was flattened or dropped to produce it, and `quilzo import`\n")
		b.WriteString("reads it back under the same names. `last-changed.json` records\n")
		b.WriteString("when each page's content actually last changed, which is\n")
		b.WriteString("worth carrying across so the new system's sitemap is not\n")
		b.WriteString("wrong from its first day.\n")
	case WXR:
		b.WriteString("`content/wordpress-export.xml` is a WordPress WXR file.\n\n")
		b.WriteString("In WordPress: Tools → Import → WordPress, then upload it.\n\n")
		b.WriteString("Pages are WordPress pages, a page under another a child page\n")
		b.WriteString("of it, and the blog's posts are posts. With Settings →\n")
		b.WriteString("Permalinks set to \"Post name\", a page keeps its address,\n")
		b.WriteString("and one WordPress cannot keep is in `redirects.json`.\n\n")
		b.WriteString("Every other collection is a custom post type named after it\n")
		b.WriteString("(products, for one). WordPress skips an item of a type it\n")
		b.WriteString("does not know, so register those types first, with a plugin\n")
		b.WriteString("or your theme, then import. Their addresses are WordPress's\n")
		b.WriteString("to give, and are not redirected here.\n\n")
		b.WriteString("Fields with no WXR equivalent are carried as postmeta\n")
		b.WriteString("rather than dropped.\n")
	}

	if len(s.Redirects) > 0 {
		fmt.Fprintf(&b, "\n## Redirects\n\n`redirects.json` holds %d redirect(s) "+
			"from URLs this content\nhad previously. Carry them across, or links "+
			"published before the\nmove will break. Google asks for at least a "+
			"year.\n", len(s.Redirects))
	}

	// Said in every format, because none of them holds it. The JSON export
	// called itself lossless and stopped there, and a site moved with it
	// arrived with no menus, no content types and one language: an export
	// is the content, and those are kept beside the content.
	b.WriteString("\n## What is not here\n\n")
	b.WriteString("This is the site's content: its pages, the records of its\n")
	b.WriteString("collections and its redirects. The site's menus, content types,\n")
	b.WriteString("languages, settings and media library are kept beside the\n")
	b.WriteString("content and are not in an export. `quilzo backup create`\n")
	b.WriteString("carries the whole store, those included, to another Quilzo.\n")

	b.WriteString("\n## Media\n\n")
	b.WriteString("Files referenced by content are not included here, so this\n")
	b.WriteString("stays small enough to read: a picture is named by its id in\n")
	b.WriteString("the media library. `quilzo backup create` carries the library.\n")

	b.WriteString("\n---\n\nEverything in this export is a plain file. There is no\n")
	b.WriteString("archive to unpack and no manifest to parse: `ls` and `cat` are\n")
	b.WriteString("enough to recover any single page by hand.\n")

	return File{Path: "README.md", Body: []byte(b.String())}
}

func orUnnamed(s string) string {
	if strings.TrimSpace(s) == "" {
		return "an unnamed site"
	}
	return s
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// -- ro-crate ----------------------------------------------------------------

// exportROCrate wraps the markdown export in a research object.
//
// The files are the markdown ones, unchanged: a crate is a directory with a
// metadata file at its root, not a container format, so the content stays
// readable with `cat` and re-importable by every tool that reads markdown. The
// crate adds what a deposit needs and an ordinary export cannot carry — a
// sha256 per file, a licence, a publisher, and the commit the bytes came from.
//
// Producing markdown rather than JSON is deliberate. A crate is read by people
// as often as by machines, and the round-trip guarantee is the same either way
// because both are formats this tool's own importer reads.
func exportROCrate(s Site, now time.Time) ([]File, error) {
	files, err := exportMarkdown(s)
	if err != nil {
		return nil, err
	}

	entries := make([]rocrate.File, 0, len(files))
	for _, f := range files {
		sum := sha256.Sum256(f.Body)
		e := rocrate.File{
			Path:      f.Path,
			SHA256:    hex.EncodeToString(sum[:]),
			Size:      int64(len(f.Body)),
			MediaType: mediaTypeOf(f.Path),
		}
		// A page's own title is a better name in a catalogue than its
		// filename, and the store already knows it. Files that are not pages —
		// the README the markdown export writes — keep their filename, which
		// is what they are called.
		name := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
		e.Name = path.Base(f.Path)
		if fields, ok := s.Pages[name].(map[string]any); ok {
			if t, ok := fields["title"].(string); ok && t != "" {
				e.Name = t
			}
		}
		if when, ok := s.Changed[name]; ok && !when.IsZero() {
			e.DateModified = when.UTC().Format(time.RFC3339)
		}
		entries = append(entries, e)
	}

	crate, err := rocrate.Build(entries, now, rocrate.Options{
		Name:        nonBlank(s.Name, "Published site"),
		Description: crateDescription(s),
		License:     s.Licence,
		Publisher:   s.Publisher,
		Commit:      s.Commit,
	})
	if err != nil {
		return nil, err
	}
	// Validate before writing rather than after. A crate that fails is a
	// directory with a JSON file in it, and the person who finds out is
	// whoever the deposit was for.
	if err := crate.Validate(); err != nil {
		return nil, fmt.Errorf("this crate would not be readable: %w", err)
	}

	body, err := json.MarshalIndent(crate, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(files, File{
		Path: rocrate.MetadataFile, Body: append(body, '\n')}), nil
}

// wxrPlace is where a page goes in WordPress: its slug, the item number of
// the page it is under (0 for none), and the address that makes.
type wxrPlace struct {
	slug   string
	parent int
	path   string
}

// wxrPlaces is where each page goes in WordPress, by its name.
//
// Every page went out as a blog post with its name as its slug, and a slug
// WordPress holds has no slash or dot and no capital: tr/about came in at
// another address, with no redirect. A page under another that is in the
// export is a child page of it, which WordPress puts at the same address
// (/tr/about/, with permalinks set to the post's name); any other has its
// name as one slug (docs/v1 is docs-v1). Item numbers are the order of
// names, as the items are written.
func wxrPlaces(s Site) map[string]wxrPlace {
	all := names(s)
	id := map[string]int{}
	for i, name := range all {
		id[name] = i + 1
	}
	out := map[string]wxrPlace{}
	taken := map[string]bool{}
	var place func(name string) wxrPlace
	place = func(name string) wxrPlace {
		if p, ok := out[name]; ok {
			return p
		}
		var p wxrPlace
		under := ""
		if i := strings.LastIndex(name, "/"); i > 0 && id[name[:i]] > 0 {
			under = name[:i]
			p.slug, p.parent = Slug(name[i+1:]), id[under]
		} else {
			p.slug = Slug(name)
		}
		if p.slug == "" {
			p.slug = fmt.Sprintf("page-%d", id[name])
		}
		// WordPress numbers a slug taken beside it, so this does too, and
		// the redirect says where it really went.
		base := p.slug
		for k := 2; taken[under+"\x00"+p.slug]; k++ {
			p.slug = fmt.Sprintf("%s-%d", base, k)
		}
		taken[under+"\x00"+p.slug] = true
		p.path = "/" + p.slug + "/"
		if under != "" {
			p.path = place(under).path + p.slug + "/"
		}
		out[name] = p
		return p
	}
	for _, name := range all {
		place(name)
	}
	return out
}

// wxrRecord writes one collection record as a WordPress item.
//
// A blog's posts are WordPress posts, which is what they are there; it
// had them as a post type named posts, which WordPress does not have. Any
// other collection is a custom post type named after it, which has to be
// registered before WordPress imports it (the README says so). A record
// with a page link of its own (its slug) keeps it, rather than going out
// named by its id.
func wxrRecord(coll string, r Record, id int, now time.Time) string {
	fields := r.Fields
	title := str(fields["title"])
	if title == "" {
		title = str(fields["name"])
	}
	if title == "" {
		title = r.ID
	}
	when := now
	if r.Updated > 0 {
		when = time.Unix(r.Updated, 0)
	}

	var b strings.Builder
	b.WriteString("  <item>\n")
	b.WriteString("    <title>" + xmlEscape(title) + "</title>\n")
	b.WriteString("    <content:encoded><![CDATA[" +
		cdata(str(fields["body"])) + "]]></content:encoded>\n")
	b.WriteString(fmt.Sprintf("    <wp:post_id>%d</wp:post_id>\n", id))
	b.WriteString("    <wp:post_date>" +
		when.UTC().Format("2006-01-02 15:04:05") + "</wp:post_date>\n")
	slug := Slug(str(fields["slug"]))
	if slug == "" {
		slug = r.ID
	}
	kind := coll
	if coll == "posts" {
		kind = "post"
	}
	b.WriteString("    <wp:post_name>" + xmlEscape(slug) + "</wp:post_name>\n")
	b.WriteString("    <wp:status>publish</wp:status>\n")
	b.WriteString("    <wp:post_type>" + xmlEscape(kind) + "</wp:post_type>\n")

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "title" || k == "body" {
			continue
		}
		v, err := yamlScalar(fields[k])
		if err != nil {
			continue
		}
		b.WriteString("    <wp:postmeta>\n")
		b.WriteString("      <wp:meta_key>" + xmlEscape(k) + "</wp:meta_key>\n")
		b.WriteString("      <wp:meta_value><![CDATA[" +
			cdata(strings.Trim(v, `"`)) + "]]></wp:meta_value>\n")
		b.WriteString("    </wp:postmeta>\n")
	}
	b.WriteString("  </item>\n")
	return b.String()
}

func crateDescription(s Site) string {
	n := len(s.Pages)
	page := "pages"
	if n == 1 {
		page = "page"
	}
	records := 0
	for _, rs := range s.Collections {
		records += len(rs)
	}
	what := fmt.Sprintf("%d %s", n, page)
	if records > 0 {
		what += fmt.Sprintf(" and %d record(s) across %d collection(s)",
			records, len(s.Collections))
	}
	d := fmt.Sprintf("%s published from %s, each listed with the sha256 of "+
		"its bytes so a reader can check the file is the one described here",
		what, nonBlank(s.Name, "a Quilzo site"))
	if s.BaseURL != "" {
		d += ". Served at " + s.BaseURL
	}
	return d + "."
}

func mediaTypeOf(p string) string {
	if t := mime.TypeByExtension(path.Ext(p)); t != "" {
		return t
	}
	switch path.Ext(p) {
	case ".md":
		// Registered as text/markdown by RFC 7763, but the Go table does not
		// always carry it and a missing type is worse than a correct one.
		return "text/markdown"
	}
	return ""
}

func nonBlank(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
