// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/designer"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/theme"
)

// Make: features as packages (internal/feature). A person drops in a
// package, reads its permission card and what it would change, and installs
// it; one that holds personal data, collects from the public, sends
// anything outside or adds an agent that acts on its own waits here for a
// second person. Installed features can be rolled back or removed.
//
// The package bytes travel from the check to the install in a hidden field
// with their digest beside them, and the install refuses bytes whose digest
// is not the one the person was shown: what is installed is exactly what
// was read.

// ReadyFeature is a feature that comes with Quilzo, to check and install
// as it is: the blog and events features.
type ReadyFeature struct {
	Name, Title, About string
	Body               []byte
	// Installed says it is already on this site, where it is managed with
	// the rest of what is installed rather than added again.
	Installed bool
}

// FeatureHooks reach the feature store, which the command line owns.
type FeatureHooks struct {
	// Ready are the features that come with Quilzo.
	Ready     func() []ReadyFeature
	Installed func() ([]feature.Installed, error)
	Pending   func() ([]feature.Pending, error)
	// Check reads a package: its card and its plan, changing nothing.
	Check func(body []byte, takeSite bool) (*feature.Package, feature.Card, feature.Plan, error)
	// Install installs for a person, or leaves it waiting; the id is the
	// waiting request's, empty when it went in at once. rows names records
	// kept from a spreadsheet to import with it. Secrets are new webhooks'
	// signing secrets, shown once on the response and never in a
	// redirect, a log or a later page.
	// takeSite lets a site package take over a site somebody set up by
	// hand, as `feature install --take-site` does.
	Install func(body []byte, rows string, takeSite bool, by Actor) (string, []string, error)
	// Draft asks a model for a package from a description; invalid says
	// why the draft would not install yet.
	Draft func(description string, by Actor) (body []byte, notes []string, invalid string, err error)
	// FromData makes a package from a spreadsheet or JSON list, keeping
	// its rows under an id until the install.
	FromData func(name string, data []byte, by Actor) (body []byte, rows string, count int, into string, notes []string, err error)
	// Decision is what approving an install waiting for a second person
	// lets happen, for the person signed in to approve now
	// (waiting.InstallDecision), and what installing it does to the site
	// as it is now, which is what that approves. Approve installs it as
	// that person, with their passkey's signature over that hash, and
	// returns new webhooks' secrets; Decline declines one (makeapproval.go).
	Decision func(id string, by Actor) (approval.Decision, feature.Plan, error)
	Approve  func(id string, person approval.Person, proof approval.Proof, by Actor) ([]string, error)
	Decline  func(id string, by Actor) error
	Remove   func(name string, by Actor) error
	Rollback func(name string, by Actor) (string, error)
	// Site builds a whole site package from a brief; useModel asks a model
	// to write its words. Nothing is installed.
	Site func(ctx context.Context, b feature.SiteBrief, useModel bool, by Actor) (BuiltSite, error)
	// Design reads a design somebody brings: their words, a file of it and
	// the address of a site whose manner to follow, any of them empty.
	Design func(ctx context.Context, words, name string, body []byte, address string) (*feature.OwnDesign, error)
	// Import reads a live site by its address and makes it a site package,
	// keeping the pictures it describes when pictures is set. Nothing is
	// installed.
	Import func(address, name string, pages int, pictures bool, by Actor) (body []byte, notes []string, err error)
	// ImportFile reads the file a site's last home exported, a WordPress,
	// Squarespace or Ghost export or a zip of its files, and makes it a site
	// package, its posts staged for the install; where is the address the
	// site was at. Nothing is installed.
	ImportFile func(filename string, body []byte, where, name string, pictures bool, by Actor) (pkg []byte,
		notes []string, err error)
	// Blanks is what the draft's pages still need filled in, and the pages
	// each blank is on.
	Blanks func() (whats []string, on map[string][]string, err error)
	// Fill writes values in for blanks across the draft's pages; an empty
	// value leaves its blank out.
	Fill func(values map[string]string, by Actor) (filled int, pages []string, err error)
	// FillOrLeave is Fill for a page that goes public the same moment: an
	// empty value takes what was said around its blank with it
	// (section.LeaveOut).
	FillOrLeave func(values map[string]string, by Actor) (filled int, pages []string, err error)
	// NotBuilt is what the site installed here was asked for and still does
	// not have: bookings, things to buy, opening hours (feature.NotBuilt).
	NotBuilt func() []feature.Wanted
	// OnlyAdmin reports whether a person is the only administrator, who
	// approves alone what two would otherwise approve.
	OnlyAdmin func(name string) bool
	// Around is the site a draft is for: what a job in one may name.
	Around func() feature.Around
	// Reader is the model an administrator would have to let read what
	// people send before a job could, and "" when one already may; whole says
	// it would be sent it with email addresses and telephone numbers in it.
	// LetRead lets it, given the name they were shown.
	Reader  func() (name string, whole bool)
	LetRead func(shown string, by Actor) error
	// Proposals are packages agents drafted for a person to read, newest
	// first; Proposal is one, as its package and what was said about it;
	// Dismiss sets one aside unread.
	Proposals func() ([]Proposal, error)
	Proposal  func(id string) (body []byte, from string, notes []string, err error)
	Dismiss   func(id string, by Actor) error
}

// Proposal is a package an agent drafted, waiting for a person: an agent
// may draft a package and may not install one.
type Proposal struct {
	ID, Name, Version, Title string
	// What says what it is; By is the agent, For the person it acted for.
	What, By, For string
	At            time.Time
	Notes         int
}

var (
	reFeatureName = lazyre.New(`^[a-z][a-z0-9-]{1,62}$`)
	reRowsID      = lazyre.New(`^[0-9a-f]{24}$`)
)

func (s *Server) handleMake(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	typed, useModel := feature.SiteBrief{}, true
	if r.Method == http.MethodPost {
		// "Build it without a model", pressed on the first screen, brings the
		// sentence written there.
		r.Body = http.MaxBytesReader(w, r.Body, designer.MaxFile+64<<10)
		typed.Description, useModel = plaintext.Clip(strings.TrimSpace(r.FormValue("asked")), feature.MaxBrief, ""), false
	}
	s.renderMake(w, r, p, typed, useModel, r.URL.Query().Get("e"))
}

// renderMake is the screen, with what somebody typed for a site still in its
// boxes: a form that comes back empty with an error on it is filled in twice.
func (s *Server) renderMake(w http.ResponseWriter, r *http.Request, p principal, typed feature.SiteBrief, useModel bool, problem string) {
	w.Header().Set("Cache-Control", "no-store")
	data := map[string]any{"Title": "Make", "Nav": "make", "Principal": p, "Typed": typed, "UseModel": useModel,
		"Message": r.URL.Query().Get("m"), "Error": problem}
	if problem != "" && r.Method == http.MethodPost {
		data["Status"] = http.StatusUnprocessableEntity
	}
	if r.URL.Query().Get("m") != "" && s.Store.GetRef(site.RefDraft) != "" {
		if pages, err := site.PageIDsAt(s.Store, s.Store.GetRef(site.RefDraft)); err == nil && pages["index"] != "" {
			data["See"] = "/change?page=index"
		}
	}
	if s.Features == nil {
		data["Unavailable"] = "This build was started without the feature store."
		s.render(w, r, "make.html", data)
		return
	}
	now := time.Now().UTC()
	if pend, err := s.Features.Pending(); err == nil {
		list := s.installRows(p, pend, now)
		data["Pending"] = list
		for _, row := range list {
			if row.Hash != "" {
				n, _ := nonce()
				data["Nonce"] = n
				data["Ceremony"] = map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}
				s.passkeyPolicy(w, n)
				break
			}
		}
	}
	installed := map[string]bool{}
	if in, err := s.Features.Installed(); err == nil {
		data["Installed"] = in
		for _, f := range in {
			installed[f.Name] = true
		}
	}
	if s.Features.Ready != nil {
		ready := s.Features.Ready()
		for i := range ready {
			ready[i].Installed = installed[ready[i].Name]
		}
		data["Ready"] = ready
	}
	if s.Features.NotBuilt != nil {
		data["NotBuilt"] = s.Features.NotBuilt()
	}
	if s.Features.Blanks != nil {
		if whats, _, err := s.Features.Blanks(); err == nil {
			data["Blanks"] = len(whats)
		}
	}
	if s.Features.Proposals != nil {
		type waitingProposal struct {
			Proposal
			When string
		}
		if list, err := s.Features.Proposals(); err == nil {
			var out []waitingProposal
			for _, pr := range list {
				out = append(out, waitingProposal{pr, agoText(now.Sub(pr.At))})
			}
			data["Proposals"] = out
		}
	}
	data["Kinds"], data["Styles"] = feature.SiteKinds(), theme.Designed
	data["CanDesign"] = s.Features.Design != nil
	data["SiteSchemes"] = theme.SchemeChoices
	data["CanSite"] = s.Features.Site != nil
	data["CanImport"] = s.Features.Import != nil
	data["CanImportFile"] = s.Features.ImportFile != nil
	data["MaxExport"] = MaxExportUpload >> 20
	s.render(w, r, "make.html", data)
}

// handleMakeSite builds a whole site from what somebody says it is for,
// and shows it as any other package is shown, with what only they can
// fill in.
func (s *Server) handleMakeSite(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil || s.Features.Site == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, designer.MaxFile+64<<10)
	own, err := s.broughtDesign(r)
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	b := feature.SiteBrief{Description: r.FormValue("description"), Name: r.FormValue("name"),
		Kind: r.FormValue("kind"), Colour: r.FormValue("colour"), Style: r.FormValue("style"),
		Scheme: r.FormValue("scheme"), Own: own}
	built, err := s.Features.Site(r.Context(), b, r.FormValue("use_model") == "1", p.actor())
	if err != nil {
		s.renderMake(w, r, p, b, r.FormValue("use_model") == "1", err.Error())
		return
	}
	s.renderCheck(w, r, p, built.Body, built.Notes, "", "", 0, "")
}

// broughtDesign is the design somebody brings with a form: what they said
// about it, a file of it, and the address of a site they like. It is nil
// when they brought none.
func (s *Server) broughtDesign(r *http.Request) (*feature.OwnDesign, error) {
	if s.Features == nil || s.Features.Design == nil {
		return nil, nil
	}
	name, body := "", []byte(nil)
	if err := r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return nil, fmt.Errorf("the design could not be read: it may be larger than %d MB", designer.MaxFile>>20)
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		if f, h, err := r.FormFile("design_file"); err == nil {
			defer f.Close()
			if body, err = io.ReadAll(io.LimitReader(f, designer.MaxFile+1)); err != nil {
				return nil, err
			}
			name = h.Filename
		}
	}
	return s.Features.Design(r.Context(), r.FormValue("design_like"), name, body, r.FormValue("design_address"))
}

// BuiltSite is a site package built from a brief, and how it came about.
type BuiltSite struct {
	Body  []byte
	Notes []string
	// Model is the model whose words it holds, empty when the builder's own
	// were used: none was asked, or what it answered could not be.
	Model string
	// Asked is the model that was asked, and Used what that took.
	Asked string
	Used  assist.Usage
}

// handleMakeImport brings a live site in by its address and shows it as
// any package is shown, with what was left behind.
func (s *Server) handleMakeImport(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil || s.Features.Import == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	pages, _ := strconv.Atoi(r.FormValue("pages"))
	body, notes, err := s.Features.Import(strings.TrimSpace(r.FormValue("address")), r.FormValue("name"), pages,
		r.FormValue("pictures") == "1", p.actor())
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	s.renderCheck(w, r, p, body, notes, "", "", 0, "")
}

// MaxExportUpload bounds the export a browser sends: a large blog's
// WordPress export, or a zip of a site's files with its pictures.
const MaxExportUpload = 256 << 20

// handleMakeImportFile brings a site in from the file its last home
// exported and shows it as any package is shown, with what was left behind.
func (s *Server) handleMakeImportFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil || s.Features.ImportFile == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// And its own time, as the media library's upload has, given now that
	// the sender is known to be somebody who may install (internal/listen).
	listen.Receive(r)
	// A file, not a form: its own limit, as an upload to the media library
	// has (the middleware leaves this path to it).
	r.Body = http.MaxBytesReader(w, r.Body, MaxExportUpload+1<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		makeBack(w, r, "", fmt.Errorf("that file could not be read: %v. The limit is %d MB", err, MaxExportUpload>>20))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		makeBack(w, r, "", errors.New("choose the file your old site exported"))
		return
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, MaxExportUpload+1))
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	if len(body) > MaxExportUpload {
		makeBack(w, r, "", fmt.Errorf("the file is larger than %d MB", MaxExportUpload>>20))
		return
	}
	pkg, notes, err := s.Features.ImportFile(header.Filename, body, strings.TrimSpace(r.FormValue("site")),
		r.FormValue("name"), r.FormValue("pictures") == "1", p.actor())
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	s.renderCheck(w, r, p, pkg, notes, "", "", 0, "")
}

// handleMakeProposal shows a package an agent proposed, as any package is
// shown, for a person to install as their own decision; a post sets it
// aside unread.
func (s *Server) handleMakeProposal(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if s.Features == nil || s.Features.Proposal == nil {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		s.renderCheck(w, r, p, nil, nil, "This build was started without the feature store, so nothing an agent "+
			"proposed can be read here.", "", 0, "")
		return
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if r.FormValue("do") != "dismiss" || s.Features.Dismiss == nil {
			http.Error(w, "unknown action", http.StatusBadRequest)
			return
		}
		err := s.Features.Dismiss(r.FormValue("id"), p.actor())
		makeBack(w, r, "Set aside; the agent's proposal is gone.", err)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "get or post", http.StatusMethodNotAllowed)
		return
	}
	body, from, notes, err := s.Features.Proposal(r.URL.Query().Get("id"))
	if err != nil {
		s.renderCheck(w, r, p, nil, nil, err.Error()+". Make lists what agents have proposed, until it is "+
			"installed, set aside or two weeks old.", "", 0, "")
		return
	}
	s.renderCheck(w, r, p, body, notes, "", "", 0, "", from)
}

// handleMakeFill lists what the draft's pages still need filled in, and
// writes in what somebody gives.
func (s *Server) handleMakeFill(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if s.Features == nil || s.Features.Blanks == nil || s.Features.Fill == nil {
		if r.Method == http.MethodPost {
			http.NotFound(w, r)
			return
		}
		s.render(w, r, "make_fill.html", map[string]any{"Title": "Fill in", "Nav": "make", "Principal": p,
			"Unavailable": "This build was started without the feature store, so there is nothing here to fill in."})
		return
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseForm(); err != nil {
			http.Redirect(w, r, "/make/fill?e="+url.QueryEscape("that form could not be read"), http.StatusSeeOther)
			return
		}
		values, back := writtenIn(r), "/make/fill"
		if r.PostForm.Get("from") == "review" {
			back = "/review"
		}
		if len(values) == 0 {
			http.Redirect(w, r, back+"?e="+url.QueryEscape("write in at least one, or tick Leave it out"), http.StatusSeeOther)
			return
		}
		n, pages, err := s.Features.Fill(values, p.actor())
		if err != nil {
			http.Redirect(w, r, back+"?e="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		msg := fmt.Sprintf("Filled in %d %s on %s. The draft has them; publishing is the usual review.", n,
			map[bool]string{true: "blank", false: "blanks"}[n == 1], strings.Join(pages, ", "))
		http.Redirect(w, r, back+"?m="+url.QueryEscape(msg), http.StatusSeeOther)
		return
	}
	list, err := s.blanksFor(p)
	if err != nil {
		s.render(w, r, "make_fill.html", map[string]any{"Title": "Fill in", "Nav": "make", "Principal": p, "Error": err.Error()})
		return
	}
	// The screens it leads to are for whoever may set the site up.
	var wanted []feature.Wanted
	if s.Features.NotBuilt != nil && s.allows(p, auth.ActInstall, "/") {
		wanted = s.Features.NotBuilt()
	}
	s.render(w, r, "make_fill.html", map[string]any{"Title": "Fill in", "Nav": "make", "Principal": p, "NotBuilt": wanted,
		"Blanks": list, "Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e")})
}

// handleMakeCheck reads an uploaded package and shows its card and plan,
// with the bytes kept for the install button.
func (s *Server) handleMakeCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, feature.MaxBytes+64<<10)
	var body []byte
	if err := r.ParseMultipartForm(feature.MaxBytes + 64<<10); err == nil {
		if f, _, ferr := r.FormFile("package"); ferr == nil {
			body, _ = io.ReadAll(io.LimitReader(f, feature.MaxBytes+1))
			f.Close()
		}
	}
	if len(body) == 0 {
		body = []byte(r.FormValue("text"))
	}
	// One of the features that come with Quilzo, named.
	if name := r.FormValue("ready"); name != "" && s.Features.Ready != nil {
		for _, f := range s.Features.Ready() {
			if f.Name == name {
				body = f.Body
			}
		}
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		makeBack(w, r, "", errors.New("choose a package file, or paste one"))
		return
	}
	s.renderCheck(w, r, p, body, nil, "", "", 0, "")
}

// handleMakeDraft asks a model for a package from a description and shows
// it as any other package is shown: its card, its plan, what was left out.
func (s *Server) handleMakeDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil || s.Features.Draft == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	body, notes, invalid, err := s.Features.Draft(r.FormValue("description"), p.actor())
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	s.renderCheck(w, r, p, body, notes, invalid, "", 0, "")
}

// handleMakeFrom makes a package from an uploaded spreadsheet.
func (s *Server) handleMakeFrom(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil || s.Features.FromData == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		makeBack(w, r, "", errors.New("choose a spreadsheet or a CSV file first"))
		return
	}
	f, hdr, err := r.FormFile("data")
	if err != nil {
		makeBack(w, r, "", errors.New("choose a spreadsheet or a CSV file first"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<20))
	f.Close()
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = strings.TrimSuffix(hdr.Filename, filepathExt(hdr.Filename))
	}
	body, rows, count, into, notes, err := s.Features.FromData(name, data, p.actor())
	if err != nil {
		makeBack(w, r, "", err)
		return
	}
	s.renderCheck(w, r, p, body, notes, "", rows, count, into)
}

func filepathExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[i:]
	}
	return ""
}

// renderCheck shows a package's card and plan, or why it cannot install.
func (s *Server) renderCheck(w http.ResponseWriter, r *http.Request, p principal, body []byte, notes []string,
	invalid, rows string, count int, into string, proposed ...string) {
	data := map[string]any{"Title": "Check a feature", "Nav": "make", "Principal": p, "Notes": notes,
		"Body": string(body), "Rows": rows, "RowCount": count, "Into": into, "Proposed": strings.Join(proposed, " ")}
	if invalid == "" {
		takeSite := r.FormValue("take_site") == "1"
		pkg, card, plan, err := s.Features.Check(body, takeSite)
		if err != nil {
			invalid = err.Error()
		} else {
			digest, _ := pkg.Digest()
			data["Package"], data["Card"], data["Plan"], data["Digest"] = pkg, card, plan, digest
			data["Title"] = "Check " + pkg.Title
			data["TakeSite"] = takeSite
			data["Fill"] = pkg.BlankWhats()
			if pkg.Site != nil && pkg.Made != nil {
				data["NotBuilt"] = feature.NotBuilt(pkg.Made.From, pkg)
			}
			data["Reader"], data["Whole"] = s.readerFor(pkg)
			data["MayGrant"] = s.allows(p, auth.ActGrant, "/")
			data["Alone"] = card.Approvers >= 2 && s.Features.OnlyAdmin != nil && s.Features.OnlyAdmin(p.Name)
			// The one conflict a person can resolve here: a site package
			// over a site they set up by hand, taken over when they say so.
			data["SiteByHand"] = len(plan.Conflicts) == 1 && strings.HasPrefix(plan.Conflicts[0], feature.SiteByHand)
		}
	}
	data["Invalid"] = invalid
	s.render(w, r, "make_check.html", data)
}

// handleMakeAct installs a checked package, or decides, removes or rolls
// back one.
func (s *Server) handleMakeAct(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	if s.Features == nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 3*feature.MaxBytes)
	switch do := r.FormValue("do"); do {
	case "install":
		body := []byte(r.FormValue("body"))
		pkg, err := feature.Decode(strings.NewReader(string(body)))
		if err != nil {
			makeBack(w, r, "", err)
			return
		}
		if d, _ := pkg.Digest(); d != r.FormValue("digest") {
			makeBack(w, r, "", errors.New("the package changed after it was checked; check it again"))
			return
		}
		rows := r.FormValue("rows")
		if rows != "" && !reRowsID.MatchString(rows) {
			makeBack(w, r, "", errors.New("those records are not ones this screen kept"))
			return
		}
		let, err := s.letRead(p, pkg, r.FormValue("let_read") == "1", r.FormValue("reader"))
		if err != nil {
			makeBack(w, r, "", err)
			return
		}
		s.keepFirst(p)
		id, secrets, err := s.Features.Install(body, rows, r.FormValue("take_site") == "1", p.actor())
		if err == nil {
			err = let()
		}
		switch {
		case err != nil:
			makeBack(w, r, "", err)
		case id != "":
			msg := fmt.Sprintf("%s waits for a second person to approve it.", pkg.Title)
			// The only administrator, a moment after another was removed:
			// the install recorded the refusal, and this says why.
			if rm := s.aloneRefusal(p.Name, time.Now()); rm != nil {
				msg += " " + aloneSentence(rm)
			}
			makeBack(w, r, msg, nil)
		case len(secrets) > 0:
			w.Header().Set("Cache-Control", "no-store")
			s.render(w, r, "make.html", map[string]any{"Title": "Make", "Nav": "make", "Principal": p,
				"Message": pkg.Title + " is installed. Copy each webhook's secret now: it is not shown again.",
				"Secrets": secrets, "Done": true})
		default:
			msg := pkg.Title + " is installed."
			if len(pkg.Pages) > 0 {
				msg += " Its pages are in the draft; publishing them is the usual review."
			}
			makeBack(w, r, msg, nil)
		}
	case "approve", "decline":
		id := r.FormValue("id")
		if !reInstallID.MatchString(id) {
			makeBack(w, r, "", errors.New("that is not a request"))
			return
		}
		// Approving is the passkey's signature over what installing does
		// (makeapproval.go), which only the page's script can ask for: the
		// form posted with it off is given the console's way instead.
		if do == "approve" {
			line := "quilzo feature approve " + id
			if s.Features.Decision != nil {
				if d, _, err := s.Features.Decision(id, p.actor()); err == nil {
					line += " --surface " + string(d.Digest())
				}
			}
			s.withoutScript(w, r, p, line)
			return
		}
		if s.Features.Decline == nil {
			makeBack(w, r, "", errors.New("nothing is declined in this build"))
			return
		}
		if err := s.Features.Decline(id, p.actor()); err != nil {
			makeBack(w, r, "", err)
			return
		}
		makeBack(w, r, "Declined.", nil)
	case "remove", "rollback":
		name := r.FormValue("name")
		if !reFeatureName.MatchString(name) {
			makeBack(w, r, "", errors.New("that is not a feature"))
			return
		}
		if do == "remove" {
			if err := s.Features.Remove(name, p.actor()); err != nil {
				makeBack(w, r, "", err)
				return
			}
			makeBack(w, r, name+" was removed. Page removals are in the draft, and records people entered are kept.", nil)
			return
		}
		id, err := s.Features.Rollback(name, p.actor())
		switch {
		case err != nil:
			makeBack(w, r, "", err)
		case id != "":
			makeBack(w, r, "Going back to the earlier version waits for a second person.", nil)
		default:
			makeBack(w, r, name+" is back on its earlier version.", nil)
		}
	default:
		makeBack(w, r, "", errors.New("say what to do"))
	}
}

func makeBack(w http.ResponseWriter, r *http.Request, msg string, err error) {
	v := "m=" + url.QueryEscape(msg)
	if err != nil {
		v = "e=" + url.QueryEscape(err.Error())
	}
	http.Redirect(w, r, "/make?"+v, http.StatusSeeOther)
}
