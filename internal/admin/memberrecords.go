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
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/seckit"
)

// The Member records screens: the collections kept for the site's members,
// the records of one, and one record, with what staff may decide on it. The
// same as `quilzo memberdata`, over the same code: the edit permission on
// the collection's data, then the collection's own rules, which deny unless
// one allows, and every read on the record.
//
// Declaring a collection is not here. Its rules say who reads members'
// records, which is written down in a file somebody reviews.

func init() {
	registerScreens(screens{
		module: "memberdata",
		routes: []screenRoute{
			{path: "/member-records", handle: (*Server).handleMemberCollections},
			{path: "/member-records/in/", handle: (*Server).handleMemberRecords},
			{path: "/member-records/decide", handle: (*Server).handleMemberDecide},
			{path: "/member-records/erase", handle: (*Server).handleMemberErase},
		},
		nav: []navEntry{{
			destination: destination{Key: "memberrecords", Label: "Member records", Path: "/member-records", Group: "Content",
				Doc: "members", Needs: auth.ActEditDraft},
			icon: "folder", area: auth.AreaData,
			also: []string{"claims", "applications", "requests", "cases", "portal", "customer records", "personal data"},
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
	// Decide sets the fields given and answers which were changed.
	Decide func(name, id string, values map[string]string, by Actor) ([]string, error)
	Erase  func(name, id string, by Actor) error
}

// MemberCollection is one collection kept for members.
type MemberCollection struct {
	Name, Title, Purpose, Basis string
	KeptDays, Held, Unreadable  int
	Rules                       []memberdata.Rule
	// Reads is whether its rules let staff read it: the edit permission on
	// it is not enough by itself.
	Reads bool
}

// MemberRecord is one record, with what staff may see of it.
type MemberRecord struct {
	ID, Owner, OwnerName string
	Created, Updated     time.Time
	// Shown are the fields the rules let staff read, Ask those they may
	// change.
	Shown, Ask []MemberField
}

// MemberField is one field of a record.
type MemberField struct {
	Name, Label, Kind, Value, Help string
	Required                       bool
	Choices                        []string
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
		if s.Policy != nil && !s.Policy.AnywhereUnder(p.Name, auth.ActEditDraft, auth.AreaData) {
			return p, s.can(w, r, p, auth.ActEditDraft, auth.AreaData)
		}
	} else if !s.can(w, r, p, auth.ActEditDraft, auth.DataResource(name)) {
		return p, false
	}
	if s.MemberRecords == nil {
		s.unwired(w, r, p, "Member records", "the records kept for members")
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
	s.render(w, r, "message.html", map[string]any{"Status": status, "Title": "Member records", "Nav": "memberrecords",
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
	s.render(w, r, "memberrecords.html", map[string]any{"Title": "Member records", "Nav": "memberrecords", "Principal": p,
		"Header": seckit.Header{Title: "Member records", Lead: "What the site keeps for its members: a client's claims, an " +
			"applicant's applications. Each record belongs to one member, and a collection's rules say who else reads " +
			"and changes which fields."},
		"Said": memberSaid(r.URL.Query().Get("said")), "Collections": colls,
		"Empty": seckit.Empty{Title: "No collection is kept for members",
			Body: "One is declared at the console, in a file that says what a record holds, what the member is told, how " +
				"long it is kept, and who may read it: quilzo memberdata declare FILE."}})
}

// memberSaid is what a redirect back says, from a fixed list: the query is
// anybody's to write.
func memberSaid(said string) string {
	return map[string]string{
		"decided": "Your decision is kept. The member's page shows as much of it as the rules let them read.",
		"same":    "Nothing was different, so nothing was changed.",
		"erased":  "The record is erased.",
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
	narrowed := false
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
		Cells                        []string
	}
	var rows []row
	for _, m := range recs {
		x := row{Href: "/member-records/in/" + coll.Name + "/" + m.ID, ID: m.ID[:min(8, len(m.ID))], Member: m.Owner,
			MemberName: m.OwnerName, Sent: m.Created, Changed: m.Updated}
		for _, f := range filters {
			x.Cells = append(x.Cells, memberValue(m, f.Name))
		}
		rows = append(rows, x)
	}
	s.render(w, r, "memberrecord_list.html", map[string]any{"Title": coll.Title, "Nav": "memberrecords", "Principal": p,
		"Header": seckit.Header{Title: coll.Title, Lead: fmt.Sprintf("%s. Kept %s after it last changed, on the basis of %s.",
			strings.TrimRight(sentenceCase(strings.TrimSpace(coll.Purpose)), "."), countOf(coll.KeptDays, "day", "days"), strings.ReplaceAll(coll.Basis, "-", " "))},
		"Said": memberSaid(q.Get("said")), "Coll": coll, "Rows": rows, "Filters": filters, "Narrowed": narrowed || owner != "",
		"Owner": owner, "Total": all, "Unreadable": bad, "Paging": pg, "PagePath": "/member-records/in/" + coll.Name,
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
	}
	data := map[string]any{"Title": coll.Title, "Nav": "memberrecords", "Principal": p,
		"Header": seckit.Header{Title: coll.Title, Lead: "Sent by " + memberCalled(m) + " on " +
			m.Created.Format("2 January 2006") + "."},
		"Said": memberSaid(r.URL.Query().Get("said")), "Coll": coll, "M": m, "Problem": problem,
		"Changed": !m.Updated.Equal(m.Created), "ReadOnly": p.Limits.ReadOnly,
		"CanErase": s.allows(p, auth.ActGrant, auth.DataResource(coll.Name)) && !p.Limits.ReadOnly}
	if problem != "" {
		data["Status"] = http.StatusUnprocessableEntity
	}
	s.render(w, r, "memberrecord.html", data)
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
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return p, "", "", false
	}
	name, id = r.PostForm.Get("collection"), r.PostForm.Get("id")
	if name == "" || id == "" {
		http.Error(w, "say which record", http.StatusBadRequest)
		return p, "", "", false
	}
	p, ok = s.memberRecordsReady(w, r, name)
	if ok && p.Limits.ReadOnly {
		http.Error(w, "this session is read-only", http.StatusForbidden)
		return p, "", "", false
	}
	return p, name, id, ok
}

func (s *Server) handleMemberDecide(w http.ResponseWriter, r *http.Request) {
	p, name, id, ok := s.memberPost(w, r)
	if !ok {
		return
	}
	// The fields the form asked for, each under f.NAME, a box left
	// unticked with them: which may be set is the rules' to say, there.
	values := map[string]string{}
	for _, f := range r.PostForm["asked"] {
		values[f] = r.PostForm.Get("f." + f)
	}
	changed, err := s.MemberRecords.Decide(name, id, values, p.actor())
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

func (s *Server) handleMemberErase(w http.ResponseWriter, r *http.Request) {
	p, name, id, ok := s.memberPost(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, auth.DataResource(name)) {
		return
	}
	if r.PostForm.Get("confirm") != "erase" {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusUnprocessableEntity, "Title": "Member records",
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
