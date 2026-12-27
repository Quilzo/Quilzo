// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/sheet"
)

// Files on the App data screens, and the screen that brings an app the
// records its owner has in a spreadsheet.
//
// That one asks twice. The first time the file is only read: which column
// fills which field, the first few records as they would be, and each row
// that is wrong with why. The file goes back to the browser with that, and
// comes again with the answer, so nothing somebody's spreadsheet says is
// left lying on this server while they think about it.

const (
	memberDecidePath = "/member-records/decide"
	memberBringPath  = "/member-records/import"

	// MaxMemberSheet bounds a spreadsheet brought in here: it travels three
	// times. A larger one is brought in from the console.
	MaxMemberSheet = 4 << 20

	memberBringBody  = MaxMemberSheet*4/3 + 1<<20
	memberDecideBody = form.MaxUploadBytes + form.MaxSubmission + 256<<10
)

// MemberBring is how a spreadsheet is brought in.
type MemberBring struct {
	// Owner is whose a record is when its row does not say: an id, or the
	// name on an account.
	Owner string
	// Map is columns matched by hand, a heading to a field, "account" for
	// whose each is, or "" to leave it out.
	Map             map[string]string
	Dates           string
	SkipBad, DryRun bool
}

// fill matches a column to a field. Of two headed alike, the first that
// fills something says what.
func (o *MemberBring) fill(heading, field string) {
	if o.Map == nil {
		o.Map = map[string]string{}
	}
	if heading = sheet.Tidy(heading); o.Map[heading] == "" {
		o.Map[heading] = field
	}
}

// saw is a word for a spreadsheet read this way, for whether what somebody
// asks to add is what they were shown.
func (o MemberBring) saw(body []byte) string {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode([]any{o.Owner, o.Dates, o.Map}) // a map's keys are written in order
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// MemberBrought is what that did, or would do.
type MemberBrought struct {
	Rows, New, There, People int
	Columns                  []MemberColumn
	// Fields are those a row may fill in, and First the first few records as
	// they would be, each with its line for its id.
	Fields          []MemberField
	First           []MemberRecord
	Problems, Notes []string
	SeenBy          string
}

// MemberColumn is one column, the field it fills, and why it does not.
type MemberColumn struct{ Heading, Field, Note string }

// handleMemberFile gives staff a file a record holds.
func (s *Server) handleMemberFile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name, id, field := q.Get("collection"), q.Get("id"), q.Get("field")
	if name == "" || s.MemberRecords != nil && s.MemberRecords.File == nil {
		http.NotFound(w, r)
		return
	}
	p, ok := s.memberRecordsReady(w, r, name)
	if !ok {
		return
	}
	k, data, err := s.MemberRecords.File(name, id, field, q.Get("small") != "", p.actor())
	if err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	how := "attachment"
	if k.Picture() {
		how = "inline"
	}
	if says := mime.FormatMediaType(how, map[string]string{"filename": k.SaveAs()}); says != "" {
		how = says
	}
	h := w.Header()
	h.Set("Content-Type", k.MIME())
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Content-Disposition", how)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(data)
}

// memberFileHref is where a record's file is read by staff.
func memberFileHref(collection, id, field string) string {
	return "/member-records/file?" + url.Values{"collection": {collection}, "id": {id}, "field": {field}}.Encode()
}

// Holds is a file's size, in words.
func (f MemberField) Holds() string {
	if f.File == nil {
		return ""
	}
	return humanBytes(f.File.Size)
}

// memberFiles is what arrived for the fields a form asked a file for, each
// under f.NAME.
func memberFiles(r *http.Request, asked []string) (map[string]form.Upload, error) {
	out := map[string]form.Upload{}
	if r.MultipartForm == nil {
		return out, nil
	}
	for _, f := range asked {
		up, err := uploadOf(r, "f."+f, form.MaxFileBytes)
		if err != nil {
			return nil, err
		}
		if len(up.Data) > 0 {
			out[f] = up
		}
	}
	return out, nil
}

// uploadOf is one file of a multipart form, read no further than a byte
// past most.
func uploadOf(r *http.Request, name string, most int64) (form.Upload, error) {
	in, h, err := r.FormFile(name)
	if errors.Is(err, http.ErrMissingFile) {
		return form.Upload{}, nil
	}
	if err != nil {
		return form.Upload{}, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, most+1))
	return form.Upload{Name: h.Filename, Data: data}, err
}

// handleMemberBring is the screen that brings a spreadsheet in.
func (s *Server) handleMemberBring(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("collection")
	if r.Method == http.MethodPost {
		if _, ok := s.requireAuth(w, r); !ok {
			return
		}
		listen.Receive(r)
		r.Body = http.MaxBytesReader(w, r.Body, memberBringBody)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			http.Error(w, fmt.Sprintf("that could not be read: a spreadsheet brought in here is up to %d MB", MaxMemberSheet>>20), http.StatusBadRequest)
			return
		}
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		name = r.FormValue("collection")
	}
	if name == "" || s.MemberRecords != nil && (s.MemberRecords.Bring == nil || s.MemberRecords.UndoBring == nil || s.MemberRecords.People == nil) {
		http.NotFound(w, r)
		return
	}
	p, ok := s.memberRecordsReady(w, r, name)
	if !ok || !s.can(w, r, p, auth.ActGrant, auth.DataResource(name)) {
		return
	}
	coll, people, err := s.MemberRecords.People(name, p.actor())
	if err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	data := map[string]any{"Title": coll.Title, "Nav": "memberrecords", "Principal": p, "Coll": coll, "People": people,
		"Header": seckit.Header{Title: "Bring records in", Lead: "Add records to " + coll.Title + " from an Excel workbook or a CSV. " +
			"You see what would be added before anything is."}, "Limit": MaxMemberSheet >> 20, "Path": memberBringPath}
	if r.Method != http.MethodPost {
		s.render(w, r, "memberbring.html", data)
		return
	}
	said := func(problem string) {
		data["Problem"], data["Status"] = sentenceCase(strings.TrimRight(problem, "."))+".", http.StatusUnprocessableEntity
		s.render(w, r, "memberbring.html", data)
	}
	if id := r.FormValue("undo"); id != "" {
		if err := s.MemberRecords.UndoBring(name, id, p.actor()); err != nil {
			s.memberProblem(w, r, p, err)
			return
		}
		http.Redirect(w, r, "/member-records/in/"+url.PathEscape(name)+"?said=undone", http.StatusSeeOther)
		return
	}
	file, body, problem := sheetSent(r)
	opts := MemberBring{Owner: strings.TrimSpace(r.FormValue("owner")), Dates: r.FormValue("dates")}
	if opts.Dates != sheet.DayFirst && opts.Dates != sheet.MonthFirst {
		opts.Dates = ""
	}
	for i := 0; i < sheet.MaxColumns && r.MultipartForm.Value["head."+strconv.Itoa(i)] != nil; i++ {
		at := strconv.Itoa(i)
		opts.fill(r.FormValue("head."+at), r.FormValue("fills."+at))
	}
	data["Owner"], data["Dates"] = opts.Owner, opts.Dates
	if problem != "" {
		said(problem)
		return
	}
	data["File"], data["Kept"] = file, base64.StdEncoding.EncodeToString(body)
	// Added is what was looked at and nothing else: another file, column or
	// person chosen since is looked at first.
	do := r.FormValue("do")
	add := do == "add" || do == "rest"
	data["Changed"] = add && r.FormValue("saw") != opts.saw(body)
	opts.SkipBad, opts.DryRun = do == "rest", !add || data["Changed"] == true
	res, err := s.MemberRecords.Bring(name, file, body, opts, p.actor())
	if err == nil && !opts.DryRun {
		http.Redirect(w, r, "/member-records/in/"+url.PathEscape(name)+"?said=brought", http.StatusSeeOther)
		return
	}
	data["B"] = res
	if res != nil {
		opts.Map = nil
		for _, c := range res.Columns {
			opts.fill(c.Heading, c.Field)
		}
		data["Saw"], data["Ready"] = opts.saw(body), err == nil && res.New > 0
	}
	if err != nil {
		data["Refused"] = true
		said(err.Error())
		return
	}
	s.render(w, r, "memberbring.html", data)
}

// sheetSent is the spreadsheet a form sent: one just chosen, or the one
// that came back with the look at it.
func sheetSent(r *http.Request) (name string, body []byte, problem string) {
	up, err := uploadOf(r, "file", MaxMemberSheet)
	switch {
	case err != nil:
		return "", nil, "the file could not be read"
	case len(up.Data) > MaxMemberSheet:
		return "", nil, fmt.Sprintf("the file is larger than %d MB: bring it in from the console, with quilzo memberdata import", MaxMemberSheet>>20)
	case len(up.Data) > 0:
		return up.Name, up.Data, ""
	}
	body, err = base64.StdEncoding.DecodeString(r.FormValue("kept"))
	if err != nil || len(body) == 0 {
		return "", nil, "choose a file to bring in"
	}
	return r.FormValue("name"), body, ""
}
