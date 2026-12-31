// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/export"
	"github.com/quilzo/quilzo/internal/importer"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/starter"
)

// Getting a site in and out, and starting from something.
//
// Import and export are the two operations that decide whether a CMS is a
// place you can leave. Having them only on the command line makes the answer
// "yes, if you have a shell on the server", which is a different answer.
//
// The import here reports and does not write. What an importer skipped is more
// important than what it took — an importer that quietly drops half an export
// is worse than one that refuses, because the loss is found months later by a
// reader — so the report is a screen somebody reads before deciding.

// Transfer moves whole sites.
type Transfer struct {
	// Pages is the current draft, for an export.
	Pages func() (map[string]any, error)
	// Save writes an accepted import into the draft.
	//
	// base is the commit the pages were read from, so the write is
	// compare-and-swap rather than last-one-wins. Two people importing at the
	// same moment would otherwise lose one of the two imports with no error.
	Save func(pages map[string]any, message, author, base string) error
	// SiteName and BaseURL describe this site, for formats that carry them.
	SiteName, BaseURL string
	// Banner is the deployment's classification banner, which every
	// exported file carries, or empty for a deployment that does not mark;
	// an error when the scheme cannot be read refuses the export. Nil marks
	// nothing.
	//
	// `quilzo export` marked every file and this export marked none,
	// whatever the scheme said: an export is the copy that ends up on
	// removable media, and a file with no marking does not look like one
	// whose marking was lost.
	Banner func() (string, error)
	// Export builds the export a download carries, for the person signed
	// in, and records it: the one export every surface builds (`quilzo
	// export` and MCP's export_site), with every collection's records, when
	// each page last changed and the redirects, which this screen's hint
	// promised and its own export, of the pages alone, did not carry. Nil
	// builds that export here from Pages, SiteName, BaseURL and Banner, for
	// an embedder that wires only those.
	Export func(format export.Format, by Actor) ([]export.File, error)
}

// MaxImport bounds an uploaded export.
//
// Well under internal/importer's own limit, because that one bounds what the
// parser will accept and this one bounds what a browser will send: a WordPress
// export of a large site is tens of megabytes, and a request that streams
// forever is the same denial of service whatever is at the other end.
const MaxImport = 64 << 20

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	formats, sources := exportChoices(), importChoices
	if s.Desk != nil {
		formats, sources = deskFormats, deskSources
	}
	s.render(w, r, "transfer.html", map[string]any{
		"Nav": "transfer", "Title": "Transfer", "Principal": p,
		"Formats": formats, "Sources": sources,
		"Starters": starter.All(),
		"Message":  r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"CanCopy":    s.Copy != nil && s.PolicyNow().Evaluate(p.Name, auth.ActGrant, "/").Allowed,
		"CanWrite":   s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
		"CanRestore": s.Copy != nil && s.Copy.Restore != nil,
	})
}

// choice is one option in a select: the value sent, and the words a
// person reads.
type choice struct{ Value, Label string }

// formatLabels says what each export format is for; a format without one
// shows its own name.
var formatLabels = map[export.Format]string{
	export.Markdown: "Markdown, for static site tools",
	export.JSON:     "JSON, lossless",
	export.WXR:      "WordPress export file",
	export.ROCrate:  "Archive deposit (RO-Crate)",
}

func exportChoices() []choice {
	var out []choice
	for _, f := range export.Formats() {
		label := formatLabels[f]
		if label == "" {
			label = string(f)
		}
		out = append(out, choice{string(f), label})
	}
	return out
}

// deskFormats and deskSources are the same by what a person has them for. The
// kind of file is the program's affair; the archive's is left out, for an
// archive is an organisation's.
var (
	deskFormats = []choice{
		{string(export.WXR), "WordPress"},
		{string(export.Markdown), "Text files, one for each page"},
		{string(export.JSON), "Another Quilzo"},
	}
	deskSources = []choice{
		{string(importer.WordPress), "A file from WordPress"},
		{string(importer.Markdown), "Text files"},
		{string(importer.JSON), "A file from another Quilzo"},
	}
)

// importChoices is every format the importer reads. The form's first option,
// an empty value, has the importer work the format out from the file.
var importChoices = []choice{
	{string(importer.WordPress), "WordPress export file"},
	{string(importer.Markdown), "Markdown"},
	{string(importer.JSON), "JSON exported from Quilzo"},
}

// handleExport writes the site out.
//
// A download rather than a rendered page: the point of an export is a file
// somebody keeps, and a copy that went through a browser's rendering is a copy
// whose bytes nobody can compare.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Transfer == nil || s.Transfer.Pages == nil {
		s.transferRedirect(w, r, "", "export is not wired up in this build")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	pages, err := s.Transfer.Pages()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// An export is every page, so every page must be this session's to
	// read; a deny on part of the site is not seen by the check on "/".
	// Refused rather than left out, so nobody keeps a copy believing it
	// whole. Counted and not named: the page list leaves out a page this
	// session may not read, and naming one here ("hr/salaries among them")
	// told the reader what the deny was for.
	hidden := 0
	for name := range pages {
		if !s.allows(p, auth.ActView, pageResource(name)) {
			hidden++
		}
	}
	if hidden > 0 {
		s.transferRedirect(w, r, "", fmt.Sprintf("an export holds every page, and %s not yours "+
			"to read; an administrator can say which", plural2(hidden, "one of them is", fmt.Sprintf("%d of them are", hidden))))
		return
	}
	format := export.Format(r.FormValue("format"))
	var files []export.File
	if s.Transfer.Export != nil {
		// The one export, which records itself as every surface's does.
		if files, err = s.Transfer.Export(format, p.actor()); err != nil {
			s.transferRedirect(w, r, "", err.Error())
			return
		}
	} else {
		// The deployment's banner on every file (see Transfer.Banner).
		banner := ""
		if s.Transfer.Banner != nil {
			b, berr := s.Transfer.Banner()
			if berr != nil {
				s.transferRedirect(w, r, "", berr.Error())
				return
			}
			banner = b
		}
		files, err = export.Export(format, export.Site{
			Pages: pages, Name: s.Transfer.SiteName, BaseURL: s.Transfer.BaseURL,
			Banner: banner,
		}, time.Now())
		if err != nil {
			s.transferRedirect(w, r, "", err.Error())
			return
		}
		s.auditPub(p, "export", "/", map[string]string{
			"format": string(format), "files": fmt.Sprint(len(files))})
	}

	// One file is served as itself. Several are concatenated with a header per
	// file rather than zipped, because zip means an archive writer and this
	// binary has no dependencies — and a concatenated text export is something
	// a person can read, which an archive is not.
	var buf bytes.Buffer
	if len(files) == 1 {
		buf.Write(files[0].Body)
	} else {
		for _, f := range files {
			fmt.Fprintf(&buf, "===== %s =====\n", f.Path)
			buf.Write(f.Body)
			buf.WriteString("\n\n")
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(
		`attachment; filename="export-%s.txt"`, format))
	_, _ = w.Write(buf.Bytes())
}

// handleImport reads an export and reports what it found.
//
// By default nothing is written: the report says what would come in, what was
// skipped and why, and which redirects the old URLs need. Writing is a second
// upload with the box ticked.
//
// Two passes over the same file rather than holding the parsed result between
// requests, which was the other option and is worse in both available shapes.
// Keeping it on the server makes the preview stateful, so a second person's
// import can be accepted by the first. Putting it in a hidden field ships an
// entire site through the browser twice and invites somebody to edit it in
// between. Re-reading the file costs a second parse of something that was
// already uploaded once, and the parse is not the expensive part of a
// migration.
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.shieldedOff(w, "import") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxImport)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		s.transferRedirect(w, r, "", fmt.Sprintf(
			"that file could not be read: %v. The limit is %d MB.",
			err, MaxImport>>20))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		s.transferRedirect(w, r, "", "no file was attached")
		return
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		s.transferRedirect(w, r, "", err.Error())
		return
	}

	src := importer.Source(strings.TrimSpace(r.FormValue("source")))
	if src == "" {
		detected, ok := importer.Detect(body)
		if !ok {
			s.transferRedirect(w, r, "", "this does not look like any export "+
				"this can read. Choose the format explicitly if you know what "+
				"it is.")
			return
		}
		src = detected
	}
	rep, err := importer.Import(src, bytes.NewReader(body), time.Now())
	if err != nil {
		s.transferRedirect(w, r, "", err.Error())
		return
	}
	action, written := "import.preview", false
	if r.FormValue("write") != "" {
		if s.Transfer == nil || s.Transfer.Save == nil || s.Transfer.Pages == nil {
			s.transferRedirect(w, r, "", "import is not wired up in this build")
			return
		}
		// Captured before the pages are read, so a draft that moves while this
		// import is being parsed makes the write fail rather than silently
		// discard whatever moved it.
		base := s.Store.GetRef(site.RefDraft)
		pages, err := s.Transfer.Pages()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if pages == nil {
			pages = map[string]any{}
		}
		// Each page as the import would write it, and the page it would
		// replace, for a credential limited to some content types or
		// languages (fieldsLimit), as `quilzo import` asks of its pages. The
		// gate above asked about the whole site, which is no one type or
		// language, so a token issued `--locales fr` replaced the English
		// page here, and started English pages.
		for _, pg := range rep.Pages {
			why := cmp.Or(s.fieldsLimit(p, auth.ActEditDraft, pg.Name, pg.Fields), s.hiddenReuse(p, pg.Name, pg.Fields))
			if old, exists := pages[pg.Name]; exists && why == "" {
				why = s.fieldsLimit(p, auth.ActEditDraft, pg.Name, old)
			}
			if why != "" {
				s.transferRedirect(w, r, "", pg.Name+": "+why)
				return
			}
		}
		// Merged over what is there rather than replacing it. An import that
		// replaces the draft deletes everything the site had that the export
		// did not mention, which is most of a site when somebody is importing
		// one section of an old one.
		for _, pg := range rep.Pages {
			pages[pg.Name] = pg.Fields
		}
		if err := s.Transfer.Save(pages, fmt.Sprintf("import %s from %s",
			countOf(len(rep.Pages), "page", "pages"), src), p.Name, base); err != nil {
			s.transferRedirect(w, r, "", err.Error())
			return
		}
		action, written = "import", true
	}
	s.auditPub(p, action, "/", map[string]string{
		"source": string(src), "file": header.Filename,
		"pages": fmt.Sprint(len(rep.Pages)), "skipped": fmt.Sprint(len(rep.Skipped))})

	s.render(w, r, "import.html", map[string]any{
		"Nav": "transfer", "Title": "Import", "Principal": p,
		"Report": rep, "Source": src, "Filename": header.Filename,
		"Written":  written,
		"CanWrite": s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
	})
}

// handleStarter applies a starting point.
func (s *Server) handleStarter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Whether they may write anything; which page is asked below, once the
	// form has named it. A starter replaces a whole page, so this is the same
	// authority as editing it.
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return
	}
	if s.Transfer == nil || s.Transfer.Save == nil || s.Transfer.Pages == nil {
		s.transferRedirect(w, r, "", "starters are not wired up in this build")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	// Which page, and whether they may have it, before anything else is
	// looked up. Authorising after the work is done reads the same when it
	// happens to refuse and is a different program when somebody reorders it.
	page := strings.TrimSpace(r.FormValue("page"))
	if page == "" {
		page = "index"
	}
	if !s.canPage(w, r, p, auth.ActEditDraft, page) {
		return
	}

	name := r.FormValue("name")
	t, found := starter.Get(name)
	if !found {
		s.transferRedirect(w, r, "", "there is no starter called "+name)
		return
	}
	base := s.Store.GetRef(site.RefDraft)
	pages, err := s.Transfer.Pages()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if pages == nil {
		pages = map[string]any{}
	}
	if _, exists := pages[page]; exists && r.FormValue("overwrite") == "" {
		// Refused rather than merged. A starter's sample content is a complete
		// page, so applying it over one somebody wrote replaces their work
		// with an example, and "it looked like a draft" is not a defence.
		s.transferRedirect(w, r, "", page+" already exists. Applying a starter "+
			"replaces the whole page with its sample content, so this is "+
			"refused unless it is asked for explicitly.")
		return
	}
	pages[page] = t.Sample
	if err := s.Transfer.Save(pages, "apply the "+t.Name+" starter to "+page,
		p.Name, base); err != nil {
		s.transferRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "template.apply", "/"+page, map[string]string{"starter": t.Name})
	s.transferRedirect(w, r, "applied "+t.Name+" to "+page+". Its fields are "+
		strings.Join(t.Fields, ", ")+".", "")
}

func (s *Server) transferRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/transfer"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}
