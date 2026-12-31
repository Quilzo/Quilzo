// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/throttle"
)

// A member's own records: the claims, applications and requests a site
// keeps for its members (internal/memberdata).
//
// # Why they cannot leak from here
//
// Everything is drawn by the server, for the member signed in, from their
// own directory of the store: /my/claims lists the records the session's
// member owns, and /my/claims/ID reads the file at their account's path
// and no other, so another member's id finds nothing and is answered as
// an address that names nothing. There is no query, no listing, no feed
// and no script: the browser is handed a page, never data to ask for more
// with. A visitor who is not signed in is shown the way to sign in and
// nothing else. Every answer is no-store, so no cache and no service
// worker keeps one for the next person at the device.
//
// What the owner sees, sends and changes is what the collection's rules
// name for the owner, field by field; a field no rule names is not on the
// page. Creating and changing are POSTs from this site's own pages, with
// the timing stamp and the field nobody sees that every form here carries,
// and are limited per member.

// MemberData gives the public server the records members keep. Nil means
// there are none, and /my/ is an ordinary address.
type MemberData struct {
	// Set is the declarations, read per request so one taken away stops
	// being served at once.
	Set   func() (*memberdata.Set, error)
	Store *memberdata.Store
	// Limit bounds creates and changes per member.
	Limit *throttle.Limiter
	// Audit records that a member created or changed one of their records,
	// by the account's random id and the collection, never what it says.
	Audit func(action, member, collection string, ok bool)
	// Notify says that a member added one or changed one, for the app's jobs
	// and whoever else is told: which, and never what it says.
	Notify func(what, collection, id string)
	// SentOn is the hosts of the services that the jobs reading a
	// collection work with, where what is in it may go on to.
	SentOn func(collection string) []string
	// Tried is a site that is only being tried, where nobody signs in and
	// nothing is kept: figures and charts are of made-up numbers, and say so.
	Tried bool
}

func (d *MemberData) sentOn(c *memberdata.Collection) []string {
	if d == nil || d.SentOn == nil {
		return nil
	}
	return d.SentOn(c.Name)
}

func (st *Site) memberDataOn() bool {
	return st.MemberData != nil && st.MemberData.Store != nil && st.MemberData.Set != nil && st.membersOn()
}

// ownedCollection is the declared collection a /my/ address names, or
// false when there is none: the address is then an ordinary page's.
func (st *Site) ownedCollection(name string) (*memberdata.Collection, bool) {
	if !st.memberDataOn() {
		return nil, false
	}
	set, err := st.MemberData.Set()
	if err != nil {
		return nil, false
	}
	return set.Get(name)
}

// MyPath is where a member's records of a collection are, and one of them.
func MyPath(collection string) string { return "/my/" + collection }

// mine answers /my/COLLECTION: a member's records of it, and the form
// that sends a new one.
func (st *Site) mine(w http.ResponseWriter, r *http.Request) {
	c, ok := st.ownedCollection(r.PathValue("collection"))
	if !ok {
		st.page(w, r)
		return
	}
	m, in := st.signedIn(r)
	if r.Method == http.MethodPost {
		if files, ok := st.ownedWrite(w, r, c, m, in); ok {
			st.ownedCreate(w, r, c, m, files)
		}
		return
	}
	if !in {
		st.membersOnlyGate(w, r.URL.Path)
		return
	}
	st.renderMine(w, r, c, m, "", nil, http.StatusOK)
}

// mineOne answers /my/COLLECTION/ID: one of the member's own records, and
// the form that changes what they may change of it.
func (st *Site) mineOne(w http.ResponseWriter, r *http.Request) {
	c, ok := st.ownedCollection(r.PathValue("collection"))
	if !ok {
		st.page(w, r)
		return
	}
	m, in := st.signedIn(r)
	if r.Method == http.MethodPost {
		if files, ok := st.ownedWrite(w, r, c, m, in); ok {
			st.ownedChange(w, r, c, m, r.PathValue("id"), files)
		}
		return
	}
	if !in {
		st.membersOnlyGate(w, r.URL.Path)
		return
	}
	rec, err := st.MemberData.Store.Mine(c.Name, m.ID, r.PathValue("id"))
	if err != nil {
		// Somebody else's, or nobody's: the same answer, the site's own
		// "not here".
		privately(w)
		st.notFoundPage(w, r)
		return
	}
	st.renderOne(w, r, c, rec, "", nil, http.StatusOK)
}

// ownedWrite makes the checks every create and change makes before
// anything is read, and answers for a request that fails one. Then it reads
// what was sent, and answers the files in it.
func (st *Site) ownedWrite(w http.ResponseWriter, r *http.Request, c *memberdata.Collection, m member.Member, in bool) (map[string]form.Upload, bool) {
	if !st.sameSite(r) {
		http.Error(w, "this can only be done from this site's own pages", http.StatusForbidden)
		return nil, false
	}
	if !in {
		http.Redirect(w, r, "/account?next="+url.QueryEscape(r.URL.Path), http.StatusSeeOther)
		return nil, false
	}
	if l := st.MemberData.Limit; l != nil {
		subj := throttle.Subject{Source: "member:" + m.ID}
		if d := l.Take(subj); !d.Allowed {
			privately(w)
			http.Error(w, "you have sent a lot in a short time; wait a minute", http.StatusTooManyRequests)
			return nil, false
		}
	}
	if c.HasFiles() {
		slowly(w, r)
	}
	_, files, ok := readSent(w, r, c.Fields)
	if !ok {
		says, status := "that could not be read", http.StatusBadRequest
		if c.HasFiles() {
			says = fmt.Sprintf("that could not be read: the files may be over %d MB together, or the connection was lost", form.MaxUploadBytes>>20)
			if r.ContentLength > form.MaxUploadBytes {
				status = http.StatusRequestEntityTooLarge
			}
		}
		privately(w)
		http.Error(w, says, status)
		return nil, false
	}
	return files, true
}

func sent(r *http.Request) map[string]string {
	values := map[string]string{}
	for k, v := range r.PostForm {
		if len(v) > 0 {
			values[k] = v[0]
		}
	}
	return values
}

func (st *Site) ownedAudit(action, id, coll string, ok bool) {
	if st.MemberData.Audit != nil {
		st.MemberData.Audit(action, id, coll, ok)
	}
}

func (st *Site) ownedCreate(w http.ResponseWriter, r *http.Request, c *memberdata.Collection, m member.Member, files map[string]form.Upload) {
	if _, until, off := st.shielded("member-records"); off {
		st.resting(w, r, "Sending this", until)
		return
	}
	fields := c.Creates(readerOf(m))
	if len(fields) == 0 {
		privately(w)
		http.Error(w, "this site does not take these from its members", http.StatusForbidden)
		return
	}
	taken, err := c.Accept(r.URL.Path, fields, memberdata.Sent{Values: sent(r), Files: files}, nil, st.formsNow(), st.stampKey())
	var rec memberdata.Record
	if err == nil {
		err = st.linking(m).fit(c, taken, nil)
	}
	if err == nil {
		rec, err = st.MemberData.Store.Add(c, m.ID, taken)
	}
	if err == nil && !st.stillMember(m.ID) {
		// Signed in when the request came, and deleted while it was being
		// written: the account's erasure ran before this record was there,
		// so it is erased here, and nothing is kept for an account that is
		// gone. An account that cannot be looked up is taken for gone.
		_, _ = st.MemberData.Store.Erase([]memberdata.Record{rec})
		st.ownedAudit("memberdata.create", m.ID, c.Name, false)
		privately(w)
		http.Error(w, "this account was deleted, so nothing was kept", http.StatusForbidden)
		return
	}
	st.ownedAudit("memberdata.create", m.ID, c.Name, err == nil)
	if err != nil {
		if errors.Is(err, form.ErrSpam) {
			st.signal(FormSpam, "my:"+c.Name, r)
		}
		st.renderMine(w, r, c, m, forVisitor(againWith(err, files))+".", sent(r), http.StatusUnprocessableEntity)
		return
	}
	st.appTell("added", c.Name, rec.ID)
	http.Redirect(w, r, MyPath(c.Name)+"/"+rec.ID+"?done=sent", http.StatusSeeOther)
}

func (st *Site) ownedChange(w http.ResponseWriter, r *http.Request, c *memberdata.Collection, m member.Member, id string, files map[string]form.Upload) {
	if _, until, off := st.shielded("member-records"); off {
		st.resting(w, r, "Changing this", until)
		return
	}
	rec, err := st.MemberData.Store.Mine(c.Name, m.ID, id)
	if err != nil {
		privately(w)
		st.notFoundPage(w, r)
		return
	}
	fields := c.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Change)
	if len(fields) == 0 {
		privately(w)
		http.Error(w, "this site does not let its members change these", http.StatusForbidden)
		return
	}
	taken, err := c.Accept(r.URL.Path, fields, memberdata.Sent{Values: sent(r), Files: files}, &rec, st.formsNow(), st.stampKey())
	if err == nil {
		err = st.linking(m).fit(c, taken, &rec)
	}
	if err == nil {
		var kept memberdata.Record
		if kept, err = st.MemberData.Store.Put(c, rec, readerOf(m), taken, ""); err == nil {
			// Shown below as it was when the change was not kept.
			rec = kept
			st.appTell("changed", c.Name, rec.ID)
		}
	}
	st.ownedAudit("memberdata.change", m.ID, c.Name, err == nil)
	if err != nil {
		if errors.Is(err, form.ErrSpam) {
			st.signal(FormSpam, "my:"+c.Name, r)
		}
		st.renderOne(w, r, c, rec, forVisitor(againWith(err, files))+".", sent(r), http.StatusUnprocessableEntity)
		return
	}
	http.Redirect(w, r, MyPath(c.Name)+"/"+rec.ID+"?done=changed", http.StatusSeeOther)
}

// privately is the headers of every answer about a member's records: one
// member's, never a cache's, never a search engine's, and never sent on
// as a referrer.
func privately(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Cookie")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "same-origin")
}

// ownedField is one field as a page of a member's records draws it.
type ownedField struct {
	Name, Label, Kind, Help, Value, Unit string
	Required                             bool
	Choices                              []string
	Options                              []appOption
	File                                 *appFile
	Accept, Takes                        string
}

type ownedRow struct {
	Href, Title, When string
	Shown             []ownedField
}

type ownedView struct {
	Site, Title, Intro, Told, Problem, Message, Action, Stamp, Honeypot string
	Rows                                                                []ownedRow
	Shown, Ask                                                          []ownedField
	Past                                                                []appStep
	Back, Created, Updated                                              string
	// Full is a member at the collection's limit, and Unshown a collection
	// whose rules let its owner send one and read none.
	Full, Unshown bool
	// Shared is a form filled in with what somebody shared to the app
	// (share.go), which is all the page is about.
	Shared bool
}

// Files reports whether the form asks for a file.
func (v ownedView) Files() bool {
	return slices.ContainsFunc(v.Ask, func(f ownedField) bool { return f.Kind == appFileField })
}

// ownedFields is the fields named, as the collection declares them, with
// the values given and the files rec holds.
func ownedFields(c *memberdata.Collection, names []string, values map[string]string, rec memberdata.Record) []ownedField {
	var out []ownedField
	for _, n := range names {
		fl, ok := c.Field(n)
		if !ok {
			continue
		}
		f := ownedField{Name: fl.Name, Label: fl.Label, Kind: string(fl.Kind), Help: fl.Help,
			Value: values[fl.Name], Unit: fl.Unit, Required: fl.Required, Choices: fl.Choices}
		if fl.Kind == form.File {
			f.File, f.Accept, f.Takes = fileOf(c, rec, fl.Name), fl.AcceptTypes(), fl.Takes()
		}
		out = append(out, f)
	}
	return out
}

// ownedShown is a record's fields as its owner reads them, with what is
// worked out from them.
func (st *Site) ownedShown(c *memberdata.Collection, names []string, rec memberdata.Record, links *linker) []ownedField {
	out := ownedFields(c, names, c.Worked(rec, st.formsNow()).Values, rec)
	for i := range out {
		fl, _ := c.Field(out[i].Name)
		out[i].Value = links.word(c, fl.Name, memberdata.Written(fl, out[i].Value, st.siteLang()))
	}
	return out
}

var ownedDone = map[string]string{
	"sent":    "It is sent. It is kept here for you, and you can come back to it.",
	"changed": "Your change is kept.",
}

func (st *Site) renderMine(w http.ResponseWriter, r *http.Request, c *memberdata.Collection, m member.Member,
	problem string, typed map[string]string, status int) {
	v := ownedView{Site: st.siteName(), Title: c.Title, Intro: c.Intro, Problem: problem,
		Honeypot: form.Honeypot, Back: "/account"}
	links := st.linking(m)
	reads := c.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Read)
	v.Shared = typed != nil && problem == ""
	v.Unshown = len(reads) == 0
	if !v.Unshown {
		recs, err := st.MemberData.Store.Owned(c.Name, m.ID)
		held := memberdata.Counted(recs)
		var bad *memberdata.UnreadError
		if errors.As(err, &bad) {
			held += len(bad.Records)
			// The rest are shown, and the member is told one is missing
			// rather than shown a list that looks whole.
			if v.Problem == "" {
				v.Problem = fmt.Sprintf("%d of your records could not be read, so they are not shown here. "+
					"The site's staff can see which, and erase them if you ask.", len(bad.Records))
			}
		} else if err != nil {
			privately(w)
			http.Error(w, "your records could not be read just now", http.StatusServiceUnavailable)
			return
		}
		for _, rec := range recs {
			shown := st.ownedShown(c, reads, rec, links)
			title := rec.Created.Format("2 January 2006")
			if at := slices.IndexFunc(shown, func(f ownedField) bool { return f.Kind != appFileField && f.Kind != appLinkField }); at >= 0 &&
				strings.TrimSpace(shown[at].Value) != "" {
				title = shown[at].Value
			}
			v.Rows = append(v.Rows, ownedRow{Href: MyPath(c.Name) + "/" + rec.ID, Title: title,
				When: rec.Created.Format("2 January 2006"), Shown: shown})
		}
		v.Full = held >= c.Limit()
	}
	if ask := c.Creates(readerOf(m)); len(ask) > 0 && !v.Full {
		v.Ask, v.Action, v.Told = links.owned(c, ownedFields(c, ask, typed, memberdata.Record{})), MyPath(c.Name), c.TellingOf(st.MemberData.sentOn(c))
		v.Stamp = st.stamp(v.Action, st.formsNow())
		if v.Shared {
			v.Message = "Nothing is kept until you press Send."
		}
	}
	st.writeOwned(w, MyPath(c.Name), v, status)
}

func (st *Site) renderOne(w http.ResponseWriter, r *http.Request, c *memberdata.Collection, rec memberdata.Record,
	problem string, typed map[string]string, status int) {
	v := ownedView{Site: st.siteName(), Title: c.Title, Problem: problem, Message: ownedDone[r.URL.Query().Get("done")],
		Honeypot: form.Honeypot, Back: MyPath(c.Name),
		Created: rec.Created.Format("2 January 2006"), Updated: rec.Updated.Format("2 January 2006")}
	m, _ := st.signedIn(r)
	links := st.linking(m)
	reads := c.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Read)
	v.Past = st.pastOf(c, rec, m, links)
	v.Shown = st.ownedShown(c, reads, rec, links)
	if change := c.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Change); len(change) > 0 {
		values := rec.Values
		if typed != nil {
			values = typed
		}
		v.Ask, v.Action, v.Told = links.owned(c, ownedFields(c, change, values, rec)), MyPath(c.Name)+"/"+rec.ID, c.TellingOf(st.MemberData.sentOn(c))
		v.Stamp = st.stamp(v.Action, st.formsNow())
	}
	st.writeOwned(w, MyPath(c.Name)+"/"+rec.ID, v, status)
}

func (st *Site) writeOwned(w http.ResponseWriter, path string, v ownedView, status int) {
	privately(w)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	st.writeNative(w, status, path, true, ownedTemplate, map[string]any{"V": v, "Icon": template.HTML(st.iconLink())})
}

// ownedCollections are the collections a member keeps records in, for the
// account page: those whose rules let the owner read or send one.
func (st *Site) ownedCollections(who memberdata.Reader) []memberPage {
	if !st.memberDataOn() {
		return nil
	}
	set, err := st.MemberData.Set()
	if err != nil {
		return nil
	}
	var out []memberPage
	for _, c := range set.Collections {
		owner := memberdata.Who{Kind: memberdata.Owner}
		if c.Allows(owner, memberdata.Read) || len(c.Creates(who)) > 0 {
			out = append(out, memberPage{Title: c.Title, Href: MyPath(c.Name)})
		}
	}
	return out
}

// stillMember is whether an account is there to keep a record for.
func (st *Site) stillMember(id string) bool {
	if st.Members == nil || st.Members.Store == nil {
		return false
	}
	_, err := st.Members.Store.Get(id)
	return err == nil
}

// forgetMember deletes an account with everything it keeps here, its
// records' directories whole (memberdata.Store.Forget). It answers whether
// the account is gone, and whether anything of it is left: an account
// whose records could not be erased is not deleted, and can try again.
func (st *Site) forgetMember(id string, del func() error) (deleted bool, err error) {
	if st.MemberData == nil || st.MemberData.Store == nil {
		return del() == nil, nil
	}
	_, err = st.MemberData.Store.Forget(id, del)
	return !st.stillMember(id), err
}

var ownedTemplate = template.Must(template.New("owned").Parse(`{{define "file"}}{{if .File.Picture}}<a href="{{.File.Href}}"><img src="{{.File.Small}}" alt="{{.Label}}"{{if .File.Width}} width="{{.File.Width}}" height="{{.File.Height}}"{{end}} loading="lazy" class="qz-record-pic"></a>{{else}}<a href="{{.File.Href}}">{{.File.Name}}</a> <span class="qz-small">{{.File.Size}}</span>{{end}}{{end}}<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.V.Title}} — {{.V.Site}}</title>
<meta name="robots" content="noindex">
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="/ask.css">
{{.Icon}}</head>
<body class="qz-ask qz-account"><main>
<p class="qz-home"><a href="/">{{.V.Site}}</a> · <a href="{{.V.Back}}">Back</a></p>
{{if .V.Message}}<p class="qz-notice" role="status">{{.V.Message}}</p>{{end}}
{{if .V.Problem}}<p class="qz-problem" role="alert">{{.V.Problem}}</p>{{end}}
<h1>{{.V.Title}}</h1>
{{with .V.Intro}}<p>{{.}}</p>{{end}}
{{if .V.Created}}<p class="qz-small">Sent {{.V.Created}}{{if ne .V.Updated .V.Created}}, last changed {{.V.Updated}}{{end}}</p>
{{if .V.Shown}}<dl class="qz-record">{{range .V.Shown}}<dt>{{.Label}}</dt><dd>{{if .File}}{{template "file" .}}{{else if .Value}}{{.Value}}{{else}}<span class="qz-small">not given</span>{{end}}</dd>{{end}}</dl>{{end}}
{{if .V.Past}}<details class="qz-past"><summary>What it said before</summary><ol>{{range .V.Past}}<li><time datetime="{{.Stamp}}">{{.When}}</time>, {{.By}}: {{range $i, $s := .Said}}{{if $i}}; {{end}}{{.Label}} {{if .Was}}was {{.Was}}{{else}}was empty{{end}}, now {{if .Now}}{{.Now}}{{else}}empty{{end}}{{end}}</li>{{end}}</ol></details>{{end}}
{{else if not .V.Shared}}{{if .V.Rows}}<section class="qz-turn" aria-labelledby="mine-h">
  <h2 id="mine-h">Yours</h2>
  <ul class="qz-keys">{{range .V.Rows}}<li><span><a href="{{.Href}}">{{.Title}}</a>, {{.When}}</span></li>{{end}}</ul>
</section>{{else if .V.Unshown}}<p>What you send here is read by the site's staff, and is not shown back to you.</p>
{{else if not .V.Problem}}<p>You have none yet.</p>{{end}}
{{end}}{{if .V.Full}}<p class="qz-notice">You keep as many of these as this site takes.</p>{{end}}
{{if .V.Ask}}<section class="qz-turn" aria-labelledby="ask-h">
  <h2 id="ask-h">{{if .V.Created}}Change it{{else}}Send a new one{{end}}</h2>
  <form method="post" action="{{.V.Action}}" class="qz-record-form"{{if .V.Files}} enctype="multipart/form-data"{{end}}>
    <input type="hidden" name="form_started" value="{{.V.Stamp}}">
    <p class="qz-sr" aria-hidden="true"><label>Leave this empty <input name="{{.V.Honeypot}}" tabindex="-1" autocomplete="off"></label></p>
    {{range .V.Ask}}<p>{{if eq .Kind "agree"}}<label><input type="checkbox" name="{{.Name}}" value="yes"{{if .Value}} checked{{end}}{{if .Required}} required{{end}}> {{.Label}}</label>{{else}}<label for="f-{{.Name}}">{{.Label}}{{with .Unit}} <span class="qz-small">({{.}})</span>{{end}}</label><br>
    {{if eq .Kind "para"}}<textarea id="f-{{.Name}}" name="{{.Name}}" rows="5"{{if .Required}} required{{end}}>{{.Value}}</textarea>{{else if eq .Kind "choice"}}<select id="f-{{.Name}}" name="{{.Name}}"{{if .Required}} required{{end}}><option value="">Choose one</option>{{$v := .Value}}{{range .Choices}}<option{{if eq . $v}} selected{{end}}>{{.}}</option>{{end}}</select>{{else if eq .Kind "record"}}<select id="f-{{.Name}}" name="{{.Name}}"{{if .Required}} required{{end}}><option value="">Choose one</option>{{range .Options}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Label}}</option>{{end}}</select>{{else if eq .Kind "file"}}{{if .File}}{{template "file" .}}{{if not .Required}} <label><input type="checkbox" name="{{.Name}}-gone" value="yes"> Take it away</label>{{end}}<br>{{end}}<input id="f-{{.Name}}" name="{{.Name}}" type="file" accept="{{.Accept}}" aria-describedby="f-{{.Name}}-takes"{{if and .Required (not .File)}} required{{end}}>
    <br><span class="qz-small" id="f-{{.Name}}-takes">{{.Takes}}.{{if .File}} Choosing one puts it in place of this one.{{end}}</span>{{else}}<input id="f-{{.Name}}" name="{{.Name}}" value="{{.Value}}"{{if eq .Kind "email"}} type="email" autocomplete="email"{{else if eq .Kind "number"}} inputmode="decimal"{{else if eq .Kind "date"}} type="date"{{end}}{{if .Required}} required{{end}}>{{end}}{{end}}
    {{with .Help}}<br><span class="qz-small">{{.}}</span>{{end}}</p>{{end}}
    <p class="qz-small">{{.V.Told}}</p>
    <p><button type="submit" class="qz-button">{{if .V.Created}}Save the change{{else}}Send{{end}}</button></p>
  </form>
</section>{{end}}
</main></body></html>`))
