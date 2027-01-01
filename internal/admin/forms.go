// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/sheet"
)

// Reading the postbag, which the public server deliberately cannot.
//
// Everything that reads, exports or removes a submission lives here, behind
// authentication, in the process that is not exposed to the internet. The
// public half can append and nothing else — see internal/public/forms.go.
//
// The erasure tools are first-class rather than an afterthought. A store
// holding what members of the public typed needs a way to answer "delete
// everything about me", and it needs it to start from an email address rather
// than a submission identifier, because that is what the person asking has.

// Forms gives the admin the declared forms and the submission store.
type Forms struct {
	Load  func() (*form.Set, error)
	Save  func(*form.Set) error
	Store *form.Store
}

func (s *Server) handleForms(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Submissions are what members of the public typed, so reading them needs
	// more than viewing the site. Gated on editing rather than on
	// administration because answering enquiries is an editor's job, and a
	// control only an administrator can use is a control somebody shares an
	// administrator credential to get around.
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Forms == nil || s.Forms.Store == nil {
		s.unwired(w, r, p, "Forms", "forms and submissions")
		return
	}
	set, err := s.Forms.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if s.Desk != nil {
		s.deskMessages(w, r, p, set)
		return
	}

	selected := r.URL.Query().Get("f")
	if selected == "" && len(set.Forms) > 0 {
		selected = set.Names()[0]
	}

	type formRow struct {
		form.Form
		Count     int
		Retention int
		Oldest    int64
	}
	var rows []formRow
	for _, name := range set.Names() {
		f, _ := set.Get(name)
		subs, _ := s.Forms.Store.List(name)
		row := formRow{Form: *f, Count: len(subs),
			Retention: int(f.Retention().Hours() / 24)}
		if len(subs) > 0 {
			row.Oldest = subs[len(subs)-1].At
		}
		rows = append(rows, row)
	}

	var subs []submissionRow
	var fields []form.Field
	var readBy, sentOn []string
	// The markup to paste into a template.
	//
	// A form needs two fields nobody declares — the honeypot and the timestamp
	// — and both are refused when missing. Neither appeared anywhere a person
	// could see them, so a form built entirely through this screen could not be
	// made to work: every submission came back with the deliberately
	// uninformative answer a spam script gets, and there was nothing else to
	// read. Printing the markup is the fix, because the rule is about markup.
	embed, label := "", ""
	if selected != "" {
		f, ok := set.Get(selected)
		if ok {
			label, fields, readBy, sentOn = f.Label, f.Fields, f.ReadBy, f.SentOn
			embed = form.Embed(f)
		}
		all, _ := s.Forms.Store.List(selected)
		for _, one := range all[:min(len(all), 50)] {
			row := submissionRow{Submission: one}
			if ok && f.From(one) != "" && s.Inbox != nil && s.Inbox.Enquiries != nil {
				row.Reply = enquiryPath(one.Form, one.ID)
			}
			subs = append(subs, row)
		}
	}

	// A search, for an erasure request. The person asking gives an address.
	var found []foundRow
	if needle := strings.TrimSpace(r.URL.Query().Get("q")); needle != "" {
		hits, _ := s.Forms.Store.Search(set, needle)
		found = redactFound(set, hits)
	}

	s.render(w, r, "forms.html", map[string]any{
		"Nav": "forms", "Title": "Forms", "Principal": p,
		"Forms": rows, "Selected": selected, "SelectedLabel": label, "Submissions": subs,
		"Fields": fields, "Columns": len(fields) + 2, "ReadBy": readBy, "SentOn": sentOn, "Found": found, "Query": r.URL.Query().Get("q"),
		"Embed": embed,
		"Kinds": []form.Kind{form.Line, form.Para, form.Email, form.Number, form.Date,
			form.Choice, form.Agree, form.File},
		"MaxRetention": form.MaxRetentionDays, "Bases": form.Bases,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"CanPublish": s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed,
		"CanErase":   s.PolicyNow().Evaluate(p.Name, auth.ActGrant, "/").Allowed,
	})
}

// submissionRow is one message with a way to answer it.
type submissionRow struct {
	form.Submission
	// Reply is where it is answered, in the inbox, and "" where they gave no
	// address to answer.
	Reply string
}

// maxReplyBody bounds a draft in a mail link: past about this, a browser
// or a mail program cuts the address off without saying so.
const maxReplyBody = 1500

// mailLink opens somebody's own mail program on an answer.
func mailLink(to, about, body string) string {
	if to == "" {
		return ""
	}
	link := "mailto:" + mailPart(to) + "?subject=" + mailPart("Re: "+about)
	if body != "" && len(body) <= maxReplyBody {
		link += "&body=" + mailPart(strings.ReplaceAll(body, "\n", "\r\n"))
	}
	return link
}

// mailPart is one part of a mail link (RFC 6068). Every mark that could
// begin another part is escaped: the body was drafted by a model reading a
// stranger's message, and an "&bcc=" in it would copy the answer to them.
func mailPart(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// formFieldFromRequest reads one field out of the panel.
//
// One function because there is one panel: whichever branch handleFormSave
// takes, the person filled in the same boxes and meant the same thing by them.
func formFieldFromRequest(r *http.Request) form.Field {
	f := form.Field{
		Name:      strings.TrimSpace(r.FormValue("field")),
		Label:     strings.TrimSpace(r.FormValue("field_label")),
		Kind:      form.Kind(r.FormValue("field_kind")),
		Required:  r.FormValue("required") != "",
		Sensitive: r.FormValue("sensitive") != "",
		Help:      strings.TrimSpace(r.FormValue("field_help")),
	}
	for _, c := range strings.Split(r.FormValue("choices"), ",") {
		if c = strings.TrimSpace(c); c != "" {
			f.Choices = append(f.Choices, c)
		}
	}
	for _, k := range strings.Split(r.FormValue("takes"), ",") {
		if k = strings.TrimSpace(k); k != "" && f.Kind == form.File {
			f.Accept = append(f.Accept, k)
		}
	}
	if on := strings.TrimSpace(r.FormValue("when_field")); on != "" {
		f.When = &form.When{Field: on, Is: strings.TrimSpace(r.FormValue("when_is"))}
	}
	return f
}

// foundRow is one search hit with its sensitive fields taken out.
//
// The listing above honours Sensitive and this table did not, which made the
// search the way around the setting: an editor typing "@" into the erasure box
// got every sensitive value of every matching submission across every form, on
// one screen, with none of the authority erasing them needs. Search matches
// any substring, so one character is enough.
//
// It is the same data the operator marked "held, not shown" three lines up.
type foundRow struct {
	form.Submission
	// Shown is what may be displayed: the fields the form did not mark
	// sensitive, in the same key=value shape the template used before.
	Shown []string
	// Withheld counts what is not shown, so the row does not silently look
	// emptier than the submission is.
	Withheld int
}

func redactFound(set *form.Set, hits []form.Submission) []foundRow {
	out := make([]foundRow, 0, len(hits))
	for _, sub := range hits {
		row := foundRow{Submission: sub}
		sensitive := map[string]bool{}
		if f, ok := set.Get(sub.Form); ok {
			for _, fl := range f.Fields {
				if fl.Sensitive {
					sensitive[fl.Name] = true
				}
			}
		}
		keys := make([]string, 0, len(sub.Values))
		for k := range sub.Values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if sensitive[k] {
				row.Withheld++
				continue
			}
			row.Shown = append(row.Shown, k+"="+sub.Values[k])
		}
		out = append(out, row)
	}
	return out
}

// handleFormSave declares a form, or adds a field to one.
func (s *Server) handleFormSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.formWriter(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	set, err := s.Forms.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := strings.TrimSpace(r.FormValue("form"))
	if s.Desk != nil {
		// The short names a page and a file know a form and its questions
		// by, made from what they are called.
		if name == "" {
			name = fieldName(r.FormValue("label"), "form", len(set.Forms)+1)
			if _, taken := set.Get(name); taken {
				s.formRedirect(w, r, "", "There is a form of that title already. Choose it in the list, or give this one another title.")
				return
			}
		}
		if r.FormValue("field") == "" {
			n := 1
			if f, ok := set.Get(name); ok {
				n = len(f.Fields) + 1
			}
			r.Form.Set("field", fieldName(r.FormValue("field_label"), "question", n))
		}
		switch {
		case name == "":
			s.formRedirect(w, r, "", "Give the form a title.")
			return
		case r.FormValue("field") == "":
			s.formRedirect(w, r, "", "Write the question.")
			return
		}
	}
	f, exists := set.Get(name)
	// A form that is there may be on a page now, and asks visitors for what
	// is added to it from this moment.
	if exists && !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	if !exists {
		days, _ := strconv.Atoi(r.FormValue("retention"))
		fresh := form.Form{
			Name: name, Label: strings.TrimSpace(r.FormValue("label")),
			Intro:         strings.TrimSpace(r.FormValue("intro")),
			Notice:        strings.TrimSpace(r.FormValue("notice")),
			Purpose:       strings.TrimSpace(r.FormValue("purpose")),
			Basis:         strings.TrimSpace(r.FormValue("basis")),
			Thanks:        strings.TrimSpace(r.FormValue("thanks")),
			Next:          strings.TrimPrefix(strings.TrimSpace(r.FormValue("next")), "/"),
			RetentionDays: days,
			// The same field the branch below builds, and from the same
			// function.
			//
			// It used to be built here by hand with three of the seven inputs
			// the panel sends, so declaring a form and adding a field to one
			// disagreed about what a field is — on a screen with one form
			// posting to one route. Ticking "Sensitive" while creating a form
			// stored Sensitive:false, which put personal data in the
			// submissions listing the operator had just asked to keep it out
			// of; choosing "choice" and typing the choices stored none of
			// them, and Validate then refused the form for having no choices,
			// naming the ones the operator had typed.
			Fields: []form.Field{formFieldFromRequest(r)},
		}
		if err := set.Add(fresh); err != nil {
			s.formRedirect(w, r, "", err.Error())
			return
		}
		f, _ = set.Get(name)
	} else if purpose, basis, thanks, next := strings.TrimSpace(r.FormValue("purpose")), strings.TrimSpace(r.FormValue("basis")),
		strings.TrimSpace(r.FormValue("thanks")), strings.TrimPrefix(strings.TrimSpace(r.FormValue("next")), "/"); (purpose != "" || basis != "" || thanks != "" || next != "") && strings.TrimSpace(r.FormValue("field")) == "" {
		// Why it collects, and on what basis, said for a form that did not;
		// or what it says, or where it sends the person, once it is sent.
		was := *f
		if purpose != "" {
			f.Purpose = purpose
		}
		if basis != "" {
			f.Basis = basis
		}
		if thanks != "" {
			f.Thanks = thanks
		}
		if next != "" {
			f.Next = next
		}
		if err := f.Validate(); err != nil {
			*f = was
			s.formRedirect(w, r, "", err.Error())
			return
		}
	} else if fname := strings.TrimSpace(r.FormValue("field")); fname != "" {
		fl := formFieldFromRequest(r)
		replaced := false
		for i := range f.Fields {
			if f.Fields[i].Name == fname {
				f.Fields[i], replaced = fl, true
				break
			}
		}
		if !replaced {
			f.Fields = append(f.Fields, fl)
		}
	}
	if err := f.Validate(); err != nil {
		s.formRedirect(w, r, "", err.Error())
		return
	}
	if err := s.Forms.Save(set); errors.Is(err, atomicfile.ErrChanged) {
		s.formRedirect(w, r, "", err.Error())
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "form.save", "/", map[string]string{"form": name})
	s.formRedirect(w, r, s.says("saved "+name, "Saved."), "")
}

// fieldName is a title as the short name something is known by: "Order a
// cake" is order_a_cake. One with no Latin letter in it, as every title in
// Nepali is, is known by its number.
func fieldName(title, kind string, n int) string {
	name := latinName(title)
	if name == "" && strings.TrimSpace(title) != "" {
		name = kind + "_" + strconv.Itoa(n)
	}
	return name
}

func latinName(title string) string {
	return strings.TrimLeft(strings.ReplaceAll(sheet.Slug(title), "-", "_"), "_0123456789")
}

// handleFormClose stops a form taking anything more, keeping what it has.
func (s *Server) handleFormClose(w http.ResponseWriter, r *http.Request) {
	p, ok := s.formWriter(w, r, auth.ActPublish)
	if !ok {
		return
	}
	set, err := s.Forms.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f, exists := set.Get(r.FormValue("form"))
	if !exists {
		s.formRedirect(w, r, "", "there is no such form")
		return
	}
	f.Closed = !f.Closed
	if err := s.Forms.Save(set); errors.Is(err, atomicfile.ErrChanged) {
		s.formRedirect(w, r, "", err.Error())
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	state := "open"
	if f.Closed {
		state = "closed"
	}
	s.auditPub(p, "form.close", "/", map[string]string{
		"form": f.Name, "state": state})
	said := f.Name + " is now " + state
	if s.Desk != nil {
		said = map[string]string{"open": "People can send you messages again.", "closed": "People cannot send you messages with it now."}[state]
		if s.answersOnline() {
			said = map[string]string{"open": "It takes messages again", "closed": "It takes no more messages"}[state] + ", once you have sent your web app again under Put it online."
		}
	}
	s.formRedirect(w, r, said, "")
}

// handleSubmissionDelete removes one.
//
// The operation the content store cannot offer, and the reason submissions are
// not in it.
func (s *Server) handleSubmissionDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.formWriter(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	if s.Desk != nil && r.FormValue("junk") == "all" {
		s.deleteJunk(w, r, p)
		return
	}
	f, id := r.FormValue("form"), r.FormValue("id")
	if err := s.Forms.Store.Delete(f, id); err != nil {
		s.formRedirect(w, r, "", err.Error())
		return
	}
	// The identifier and the form, never the content. A log outliving the
	// retention period must not be where the deleted data survives.
	s.auditPub(p, "submission.delete", "/"+f,
		map[string]string{"submission": id})
	said := "deleted"
	if s.Desk != nil {
		said = s.alsoThere(p, "Deleted.", thereToo)
	}
	s.formRedirect(w, r, said, "")
}

// handleFormPurge removes everything a form gathered.
//
// Gated harder than deleting one, because it is irreversible across a whole
// campaign rather than one row.
func (s *Server) handleFormPurge(w http.ResponseWriter, r *http.Request) {
	p, ok := s.formWriter(w, r, auth.ActGrant)
	if !ok {
		return
	}
	name := r.FormValue("form")
	if r.FormValue("confirm") != name {
		s.formRedirect(w, r, "", "type the form's name to confirm; this "+
			"removes every submission it has gathered and cannot be undone")
		return
	}
	n, err := s.Forms.Store.Purge(name)
	if err != nil {
		s.formRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "form.purge", "/"+name,
		map[string]string{"removed": strconv.Itoa(n)})
	said := "removed " + countOf(n, "submission", "submissions")
	if s.Desk != nil {
		said = s.alsoThere(p, "Every message of it is deleted.", "Online the locked copies go with the next look.")
	}
	s.formRedirect(w, r, said, "")
}

// handleFormExport writes submissions as CSV.
func (s *Server) handleFormExport(w http.ResponseWriter, r *http.Request) {
	p, ok := s.formWriter(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	set, err := s.Forms.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := r.FormValue("form")
	f, exists := set.Get(name)
	if !exists {
		s.formRedirect(w, r, "", "there is no such form")
		return
	}
	subs, err := s.Forms.Store.List(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Sensitive fields are redacted unless somebody asks for them, which is
	// what internal/form says they are: "not shown in listings and redacted in
	// exports unless somebody asks for it explicitly". The listing honoured
	// that and the export did not — so a CSV was the way to get every value
	// the operator had marked held-not-shown, with no more authority than
	// reading the screen that hides them.
	//
	// Asking is a tick, and it needs the authority that erasing everything
	// needs rather than the one that reads the screen: taking personal data
	// out of the system is the act purge is gated on, and a file on somebody's
	// laptop is out of the system.
	//
	// Through allows, as purge's can asks, so the session's cap counts. The
	// policy alone answered for the person: an administrator signed in with
	// a credential issued `--role author` was refused the purge and exported
	// every held-back value here.
	withSensitive := r.FormValue("sensitive") != ""
	if withSensitive && !s.allows(p, auth.ActGrant, "/") {
		s.formRedirect(w, r, "", "exporting the fields marked sensitive "+
			"needs the authority to erase them too")
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s.csv"`, name))
	cw := csv.NewWriter(w)
	defer cw.Flush()

	head := []string{"id", "received"}
	for _, fl := range f.Fields {
		head = append(head, fl.Name)
	}
	_ = cw.Write(head)
	held := 0
	for _, sub := range subs {
		row := []string{sub.ID, time.Unix(sub.At, 0).UTC().Format(time.RFC3339)}
		for _, fl := range f.Fields {
			if fl.Sensitive && !withSensitive {
				row = append(row, "")
				continue
			}
			row = append(row, csvSafe(sub.Values[fl.Name]))
		}
		_ = cw.Write(row)
	}
	for _, fl := range f.Fields {
		if fl.Sensitive {
			held++
		}
	}
	// Whether the sensitive fields went out is in the record, because that is
	// the part somebody asking later needs to know.
	s.auditPub(p, "form.export", "/"+name, map[string]string{
		"rows":      strconv.Itoa(len(subs)),
		"sensitive": strconv.FormatBool(withSensitive && held > 0),
	})
}

// csvSafe defuses a value a spreadsheet would execute.
//
// CSV injection: a cell beginning =, +, - or @ is a formula in Excel, Numbers
// and Sheets, and =HYPERLINK or =WEBSERVICE will exfiltrate the rest of the
// sheet to whoever typed it. Quoting does not help — the escaping is correct
// CSV and the spreadsheet evaluates it anyway.
//
// Prefixing with an apostrophe is the standard defusal: the cell displays as
// typed and is not evaluated. It changes the stored value, which is why it
// happens here at export rather than at collection — the submission keeps what
// the person actually wrote.
//
// sheet.GuardCell, the one guard every export uses. This copy guarded a
// negative number the records export left alone, so the same value went
// out of one site two ways.
func csvSafe(v string) string { return sheet.GuardCell(v) }

// handleFormExpire runs retention now.
func (s *Server) handleFormExpire(w http.ResponseWriter, r *http.Request) {
	p, ok := s.formWriter(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	set, err := s.Forms.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	n, err := s.Forms.Store.Expire(set, time.Now())
	if err != nil {
		s.formRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "form.expire", "/", map[string]string{
		"removed": strconv.Itoa(n)})
	s.formRedirect(w, r, fmt.Sprintf(
		"%s past their retention period and gone", countOf(n, "submission was", "submissions were")), "")
}

func (s *Server) formWriter(w http.ResponseWriter, r *http.Request,
	act auth.Action) (principal, bool) {

	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	if !s.can(w, r, p, act, "/") {
		return principal{}, false
	}
	if s.Forms == nil || s.Forms.Store == nil {
		s.unwired(w, r, p, "Forms", "forms and submissions")
		return principal{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return principal{}, false
	}
	return p, true
}

func (s *Server) formRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/forms"
	if s.Desk != nil {
		// Back to the page of the list, and the search, they pressed it in.
		u = backWithin(r.FormValue("back"), u)
	} else if f := r.FormValue("form"); f != "" {
		u += "?f=" + url.QueryEscape(f)
	}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	switch {
	case errMsg != "":
		u += sep + "e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += sep + "m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

var _ = sort.Strings

// handleFormFile gives staff a file a submission carries: as a download,
// never shown in the admin's own pages, typed from what the bytes were
// found to be and named afresh, under a policy that runs nothing.
func (s *Server) handleFormFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Reading what the public sent takes what reading submissions takes.
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Forms == nil || s.Forms.Store == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	name, id, field := q.Get("form"), q.Get("id"), q.Get("field")
	// And a file in a field marked sensitive takes what exporting that field
	// takes: the authority to erase it, through this session. The download
	// asked only for editing, so an author, or an administrator's session
	// capped at author, took a scan the listing said was held, not shown, and
	// the export would have held back. A field the form no longer declares is
	// treated as held, because nothing says it is not.
	held := true
	if s.Forms.Load == nil {
		http.NotFound(w, r)
		return
	}
	set, err := s.Forms.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if f, ok := set.Get(name); ok {
		for _, fl := range f.Fields {
			if fl.Name == field {
				held = fl.Sensitive
			}
		}
	}
	if held && !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	ref, data, err := s.Forms.Store.File(name, id, field)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.auditPub(p, "form.file.read", "/forms/"+name, map[string]string{"form": name, "submission": id, "field": field})
	h := w.Header()
	h.Set("Content-Type", ref.MIME())
	h.Set("Content-Disposition", `attachment; filename="`+ref.DownloadName(id)+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
