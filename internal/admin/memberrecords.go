// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/seckit"
)

// The App data screens: what the people who use the site and its apps keep
// in them, a collection at a time, the records of one, and one record, with
// who sees it and what staff may set on it. The
// same as `quilzo memberdata`, over the same code: the edit permission on
// the collection's data, then the collection's own rules, which deny unless
// one allows, and every read on the record.
//
// Declaring a collection is not here: an app that is built or installed
// brings its own, with the card that says who sees what, and one written by
// hand is declared from a file somebody reviews.

func declareMemberrecords() {
	registerScreens(screens{
		module: "memberdata",
		routes: []screenRoute{
			{path: "/member-records", handle: (*Server).handleMemberCollections},
			{path: "/member-records/in/", handle: (*Server).handleMemberRecords},
			{path: memberDecidePath, handle: (*Server).handleMemberDecide},
			{path: "/member-records/file", handle: (*Server).handleMemberFile},
			{path: memberBringPath, handle: (*Server).handleMemberBring},
			{path: "/member-records/let", handle: (*Server).handleMemberLet},
			{path: "/member-records/erase", handle: (*Server).handleMemberErase},
		},
		nav: []navEntry{{
			destination: destination{Key: "memberrecords", Label: "App data", Path: "/member-records", Group: "Data", Beside: "records",
				Doc: "members", Needs: auth.ActEditDraft},
			icon: "folder", area: auth.AreaData,
			also: []string{"member records", "tasks", "claims", "applications", "requests", "cases", "portal", "customer records", "personal data"},
		}},
	})
}

// MemberRecordsAdmin is the records kept for members, as the admin reaches
// them. Each asks what the console asks, of the session that calls it.
type MemberRecordsAdmin struct {
	// Collections are those the caller may work on.
	Collections func(by Actor) ([]MemberCollection, error)
	// Records is every record of a collection, newest first, or of one
	// account in it, and those that could not be read.
	Records func(name, owner string, by Actor) (MemberCollection, []MemberRecord, []memberdata.Unreadable, error)
	Record  func(name, id string, by Actor) (MemberCollection, MemberRecord, error)
	// Decide sets the fields given, files among them, and answers which
	// were changed.
	Decide func(name, id string, sent memberdata.Sent, by Actor) ([]string, error)
	// File is what is in a file a record holds, or its small copy.
	File func(name, id, field string, small bool, by Actor) (memberdata.Kept, []byte, error)
	// Bring adds records from a spreadsheet, or says what it would add.
	Bring func(name, file string, body []byte, opts MemberBring, by Actor) (*MemberBrought, error)
	// UndoBring takes away what a spreadsheet brought in, by its Last.ID,
	// but for the records changed since.
	UndoBring func(name, id string, by Actor) error
	// People is a collection and the names of some there are to bring
	// records in for.
	People func(name string, by Actor) (MemberCollection, []string, error)
	// Let lets the people a collection's rules name see a record, or, with
	// false, keeps it from them until it is let again.
	Let   func(name, id string, let bool, by Actor) error
	Erase func(name, id string, by Actor) error
}

// MemberCollection is one collection kept for members.
type MemberCollection struct {
	Name, Title, Purpose, Basis string
	// Kept is how long, in words, and SeenBy who sees a record beside its
	// writer and the staff, empty when nobody does.
	Kept, SeenBy string
	// Shared is whether others see any record, once it is let.
	Shared bool
	// Held is how many there are, Unreadable how many of them could not be
	// read, and Waiting how many others see once a person has looked.
	Held, Unreadable, Waiting int
	Rules                     []memberdata.Rule
	// Last is the spreadsheet brought in last, and how many of its records
	// are as they were then: what undoing it takes away.
	Last struct {
		ID   string
		When time.Time
		Left int
	}
	// Reads is whether its rules let staff read it: the edit permission on
	// it is not enough by itself.
	Reads bool
}

// MemberRecord is one record, with what staff may see of it.
type MemberRecord struct {
	ID, Owner, OwnerName string
	Created, Updated     time.Time
	// Waiting is one others do not see until it is let, and Seen one they do.
	Waiting, Seen bool
	// Shown are the fields the rules let staff read, Ask those they may
	// change.
	Shown, Ask []MemberField
	// Past is what it said before, newest first.
	Past []MemberStep
}

// MemberStep is one change of a record: when, by whom, and what it changed.
type MemberStep struct {
	When time.Time
	By   string
	Said []MemberSaid
}

// MemberSaid is a field as it was and as it became.
type MemberSaid struct{ Label, Was, Now string }

// MemberChoice is a record another may belong to.
type MemberChoice struct{ Value, Label string }

// MemberField is one field of a record.
type MemberField struct {
	Name, Label, Kind, Value, Help string
	Required                       bool
	Choices                        []string
	// Options are the records a field that names one chooses from.
	Options []MemberChoice
	// File is the file it holds, read at Href; Accept and Takes are what it
	// may be sent, for the browser and for a person.
	File                *memberdata.Kept
	Href, Accept, Takes string
}

// memberRecordsPageSize is how many records the list shows at once.
const memberRecordsPageSize = 100

// memberColumns is how many of a collection's choices the list shows as
// columns, and offers to filter by.
const memberColumns = 3

// memberRecordsReady is the session, when it may work on a collection's
// records, or on any for the list of them, and this build keeps some.
func (s *Server) memberRecordsReady(w http.ResponseWriter, r *http.Request, name string) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return p, false
	}
	if name == "" {
		if s.PolicyNow() != nil && !s.PolicyNow().AnywhereUnder(p.Name, auth.ActEditDraft, auth.AreaData) {
			return p, s.can(w, r, p, auth.ActEditDraft, auth.AreaData)
		}
	} else if !s.can(w, r, p, auth.ActEditDraft, auth.DataResource(name)) {
		return p, false
	}
	if s.MemberRecords == nil {
		s.unwired(w, r, p, "App data", "what people keep in the site's apps")
		return p, false
	}
	// Personal data: nothing keeps a copy of the page.
	w.Header().Set("Cache-Control", "no-store")
	return p, true
}

// memberProblem says why a record or a collection cannot be shown.
func (s *Server) memberProblem(w http.ResponseWriter, r *http.Request, p principal, err error) {
	status, heading := http.StatusForbidden, "This cannot be shown"
	if errors.Is(err, memberdata.ErrNotFound) {
		status, heading = http.StatusNotFound, "There is no such record"
	}
	s.render(w, r, "message.html", map[string]any{"Status": status, "Title": "App data", "Nav": "memberrecords",
		"Principal": p, "Heading": heading, "Body": err.Error()})
}

func (s *Server) handleMemberCollections(w http.ResponseWriter, r *http.Request) {
	p, ok := s.memberRecordsReady(w, r, "")
	if !ok {
		return
	}
	colls, err := s.MemberRecords.Collections(p.actor())
	if err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	s.render(w, r, "memberrecords.html", map[string]any{"Title": "App data", "Nav": "memberrecords", "Principal": p,
		"Header": seckit.Header{Title: "App data", Lead: "What the people who use your apps keep in them: a team's tasks, " +
			"a client's claims. Each record belongs to whoever wrote it, and its rules say who else sees and changes what."},
		"Said": memberSaid(r.URL.Query().Get("said")), "Collections": colls,
		"Empty": seckit.Empty{Title: "Nobody keeps anything here yet",
			Body: "Say what your app is for, such as a board where a team keeps its tasks, and it is built with what people " +
				"keep in it.", Action: "Build an app", Href: "/assist"}})
}

// memberSaid is what a redirect back says, from a fixed list: the query is
// anybody's to write.
func memberSaid(said string) string {
	return map[string]string{
		"decided": "Saved. Whoever wrote it sees as much of it as the rules let them read.",
		"same":    "Nothing was different, so nothing was changed.",
		"erased":  "The record is erased.",
		"let":     "Others see it now.",
		"hidden":  "Nobody sees it but the person who wrote it and your staff.",
		"brought": "The records are added. Each belongs to the person it is for, who sees it as one of their own.",
		"undone":  "What the spreadsheet added is taken away. A record somebody has changed since is still here.",
	}[said]
}

// handleMemberRecords is /member-records/in/NAME, a collection's records,
// and /member-records/in/NAME/ID, one of them.
func (s *Server) handleMemberRecords(w http.ResponseWriter, r *http.Request) {
	name, id, one := strings.Cut(strings.TrimPrefix(r.URL.Path, "/member-records/in/"), "/")
	if name == "" || one && (id == "" || strings.Contains(id, "/")) {
		http.NotFound(w, r)
		return
	}
	p, ok := s.memberRecordsReady(w, r, name)
	if !ok {
		return
	}
	if one {
		s.memberRecord(w, r, p, name, id, nil, "")
		return
	}
	q := r.URL.Query()
	owner := strings.TrimSpace(q.Get("member"))
	coll, recs, bad, err := s.MemberRecords.Records(name, owner, p.actor())
	if err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	// The choices staff may read are the columns, and what the list is
	// narrowed by: where a claim stands is what somebody works through a
	// list of claims by. What a member wrote in words is on the record's
	// own page and not here.
	type filter struct {
		Name, Label, Value string
		Choices            []string
	}
	var filters []filter
	if len(recs) > 0 {
		for _, f := range recs[0].Shown {
			if f.Kind == "choice" && len(filters) < memberColumns {
				filters = append(filters, filter{Name: f.Name, Label: f.Label, Choices: f.Choices, Value: q.Get("f." + f.Name)})
			}
		}
	}
	all := len(recs)
	narrowed := q.Get("waiting") == "yes"
	if narrowed {
		recs = slices.DeleteFunc(recs, func(m MemberRecord) bool { return !m.Waiting })
	}
	for _, f := range filters {
		if f.Value == "" {
			continue
		}
		narrowed = true
		recs = slices.DeleteFunc(recs, func(m MemberRecord) bool { return memberValue(m, f.Name) != f.Value })
	}
	pg := paginate(r, len(recs), memberRecordsPageSize)
	recs = recs[min(pg.Offset, len(recs)):min(pg.Offset+pg.Size, len(recs))]
	type row struct {
		Href, ID, Member, MemberName string
		Sent, Changed                time.Time
		Waiting                      bool
		Cells                        []string
	}
	var rows []row
	for _, m := range recs {
		x := row{Href: "/member-records/in/" + coll.Name + "/" + m.ID, ID: m.ID[:min(8, len(m.ID))], Member: m.Owner,
			MemberName: m.OwnerName, Sent: m.Created, Changed: m.Updated, Waiting: m.Waiting}
		for _, f := range filters {
			x.Cells = append(x.Cells, memberValue(m, f.Name))
		}
		rows = append(rows, x)
	}
	s.render(w, r, "memberrecord_list.html", map[string]any{"Title": coll.Title, "Nav": "memberrecords", "Principal": p,
		"Header": seckit.Header{Title: coll.Title, Lead: strings.TrimSpace(fmt.Sprintf("%s. Kept %s, on the basis of %s. %s",
			strings.TrimRight(sentenceCase(strings.TrimSpace(coll.Purpose)), "."), coll.Kept, strings.ReplaceAll(coll.Basis, "-", " "), coll.SeenBy))},
		"Said": memberSaid(q.Get("said")), "Coll": coll, "Rows": rows, "Filters": filters, "Narrowed": narrowed || owner != "",
		"Owner": owner, "OnlyWaiting": q.Get("waiting") == "yes", "Total": all, "Unreadable": bad, "Paging": pg, "PagePath": "/member-records/in/" + coll.Name,
		"CanBring": s.MemberRecords.Bring != nil && s.allows(p, auth.ActGrant, auth.DataResource(coll.Name)) && !p.Limits.ReadOnly,
		"CanErase": s.allows(p, auth.ActGrant, auth.DataResource(coll.Name)) && !p.Limits.ReadOnly})
}

func memberValue(m MemberRecord, field string) string {
	for _, f := range m.Shown {
		if f.Name == field {
			return f.Value
		}
	}
	return ""
}

// memberRecord draws one record. typed is what somebody sent that was not
// kept, given back to them with why.
func (s *Server) memberRecord(w http.ResponseWriter, r *http.Request, p principal, name, id string,
	typed map[string]string, problem string) {
	coll, m, err := s.MemberRecords.Record(name, id, p.actor())
	if err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	for i, f := range m.Ask {
		if v, ok := typed[f.Name]; ok {
			m.Ask[i].Value = v
		}
		m.Ask[i].Href = memberFileHref(coll.Name, m.ID, f.Name)
	}
	for i, f := range m.Shown {
		m.Shown[i].Href = memberFileHref(coll.Name, m.ID, f.Name)
	}
	data := map[string]any{"Title": coll.Title, "Nav": "memberrecords", "Principal": p,
		"Header": seckit.Header{Title: coll.Title, Lead: "Written by " + memberCalled(m) + " on " +
			m.Created.Format("2 January 2006") + "."},
		"Said": memberSaid(r.URL.Query().Get("said")), "Coll": coll, "M": m, "Problem": problem,
		"Changed": !m.Updated.Equal(m.Created), "ReadOnly": p.Limits.ReadOnly,
		"Files":    slices.ContainsFunc(m.Ask, func(f MemberField) bool { return f.Accept != "" }),
		"CanLet":   coll.Shared && s.MemberRecords.Let != nil && !p.Limits.ReadOnly,
		"CanErase": s.allows(p, auth.ActGrant, auth.DataResource(coll.Name)) && !p.Limits.ReadOnly}
	if problem != "" {
		data["Status"] = http.StatusUnprocessableEntity
	}
	s.render(w, r, "memberrecord.html", data)
}

// Says is a value as somebody reads it, a date with its month named.
func (f MemberField) Says() string {
	if f.Kind == "date" {
		if t, err := time.Parse(time.DateOnly, f.Value); err == nil {
			return t.Format("2 January 2006")
		}
	}
	return f.Value
}

// memberCalled is who a record belongs to, by the name on their account.
func memberCalled(m MemberRecord) string {
	if m.OwnerName == "" {
		return "an account that is gone"
	}
	return m.OwnerName
}

// memberPost is the session for a change to a record made with POST.
func (s *Server) memberPost(w http.ResponseWriter, r *http.Request) (p principal, name, id string, ok bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "a member's record is changed with POST", http.StatusMethodNotAllowed)
		return p, "", "", false
	}
	if files := r.URL.Path == memberDecidePath && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data"); files {
		// With files in it, so read only from somebody signed in, and given
		// the time their size takes.
		if _, ok := s.requireAuth(w, r); !ok {
			return p, "", "", false
		}
		listen.Receive(r)
		r.Body = http.MaxBytesReader(w, r.Body, memberDecideBody)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, fmt.Sprintf("that could not be read: the files may be over %d MB together", form.MaxUploadBytes>>20), http.StatusBadRequest)
			return p, "", "", false
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "that could not be read", http.StatusBadRequest)
			return p, "", "", false
		}
	}
	name, id = r.PostForm.Get("collection"), r.PostForm.Get("id")
	if name == "" || id == "" {
		http.Error(w, "say which record", http.StatusBadRequest)
		return p, "", "", false
	}
	p, ok = s.memberRecordsReady(w, r, name)
	return p, name, id, ok
}

func (s *Server) handleMemberDecide(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	p, name, id, ok := s.memberPost(w, r)
	if !ok {
		return
	}
	// The fields the form asked for, each under f.NAME, a box left
	// unticked with them: which may be set is the rules' to say, there. A
	// file is under files, and taken away with a tick of its own.
	values := map[string]string{}
	for _, f := range r.PostForm["asked"] {
		values[f] = r.PostForm.Get("f." + f)
	}
	files, err := memberFiles(r, r.PostForm["files"])
	if err != nil {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return
	}
	for _, f := range r.PostForm["files"] {
		if _, sent := files[f]; !sent && r.PostForm.Get("gone."+f) != "" {
			values[f] = ""
		}
	}
	changed, err := s.MemberRecords.Decide(name, id, memberdata.Sent{Values: values, Files: files}, p.actor())
	if err != nil {
		if errors.Is(err, memberdata.ErrNotFound) {
			s.memberProblem(w, r, p, err)
			return
		}
		s.memberRecord(w, r, p, name, id, values, err.Error())
		return
	}
	said := "decided"
	if len(changed) == 0 {
		said = "same"
	}
	http.Redirect(w, r, "/member-records/in/"+url.PathEscape(name)+"/"+url.PathEscape(id)+"?said="+said, http.StatusSeeOther)
}

// handleMemberLet lets others see a record that waits, or keeps one from
// them.
func (s *Server) handleMemberLet(w http.ResponseWriter, r *http.Request) {
	p, name, id, ok := s.memberPost(w, r)
	if !ok {
		return
	}
	if s.MemberRecords.Let == nil {
		http.NotFound(w, r)
		return
	}
	let, said := r.PostForm.Get("let") == "yes", "hidden"
	if let {
		said = "let"
	}
	if err := s.MemberRecords.Let(name, id, let, p.actor()); err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	http.Redirect(w, r, "/member-records/in/"+url.PathEscape(name)+"/"+url.PathEscape(id)+"?said="+said, http.StatusSeeOther)
}

func (s *Server) handleMemberErase(w http.ResponseWriter, r *http.Request) {
	p, name, id, ok := s.memberPost(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, auth.DataResource(name)) {
		return
	}
	if r.PostForm.Get("confirm") != "erase" {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusUnprocessableEntity, "Title": "App data",
			"Nav": "memberrecords", "Principal": p, "Heading": "Nothing was erased",
			"Body": "Type erase to confirm. It cannot be undone."})
		return
	}
	if err := s.MemberRecords.Erase(name, id, p.actor()); err != nil {
		s.memberProblem(w, r, p, err)
		return
	}
	http.Redirect(w, r, "/member-records/in/"+url.PathEscape(name)+"?said=erased", http.StatusSeeOther)
}
