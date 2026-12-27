// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// The files and photographs in what an app's people keep: how they arrive,
// and the address one is read at.
//
// There is no address that shows a file to whoever has it. Each request is
// asked for whom it is, the record is read again, and the rules say whether
// that person reads that field now (memberdata.Reads), as they do for the
// words beside it. Not signed in, not shown it, deleted a moment ago and
// never there are one answer. No cache keeps one, the browser's worker
// among them.

// appFileField is what fileOf draws a file with: a field's kind on a page.
const appFileField = string(form.File)

// appFile is a file as a page shows it.
type appFile struct {
	Name, Size, Href, Small string
	Picture                 bool
	Width, Height           int
	// Sample is one that is not there, on a page drawn to be looked at.
	Sample bool
}

// fileOf is the file a record holds in a field, for a page, or nil.
func fileOf(c *memberdata.Collection, r memberdata.Record, field string) *appFile {
	k, ok := r.FileIn(field)
	if !ok {
		return nil
	}
	href := "/app/" + c.Name + "/" + r.ID + "/" + field + "?v=" + k.SHA256[:min(12, len(k.SHA256))]
	f := &appFile{Name: k.Name, Size: sizeSaid(k.Size), Href: href, Small: href, Picture: k.Picture(), Width: k.Width, Height: k.Height}
	if k.Small {
		f.Small = href + "&small=1"
	}
	return f
}

// sizeSaid is a size as somebody waiting for it to arrive reads one.
func sizeSaid(n int64) string {
	if n >= 1<<20 {
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	}
	return strconv.FormatInt(max(1, (n+1<<9)>>10), 10) + " kB"
}

// recordFile answers GET /app/COLLECTION/ID/FIELD: what is in a file a
// record holds, for somebody the field is shown to.
func (st *Site) recordFile(w http.ResponseWriter, r *http.Request) {
	c, ok := st.ownedCollection(r.PathValue("collection"))
	if !ok {
		st.page(w, r)
		return
	}
	privately(w)
	m, in := st.signedIn(r)
	if !in {
		m.ID = ""
	}
	k, data, ok := st.fileFor(c, r.PathValue("id"), r.PathValue("field"), readerOf(m), r.URL.Query().Get("small") != "")
	if !ok {
		st.notFoundPage(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", k.MIME())
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// Whatever it is, it is no page of this site's: nothing in it runs.
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", dispositionOf(k))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(listen.ResponseFor(int64(len(data)))))
	_, _ = w.Write(data)
}

// dispositionOf shows a picture where it is asked for, and saves anything
// else, under the name it was sent with.
func dispositionOf(k memberdata.Kept) string {
	how := "attachment"
	if k.Picture() {
		how = "inline"
	}
	if says := mime.FormatMediaType(how, map[string]string{"filename": k.SaveAs()}); says != "" {
		return says
	}
	return how
}

func (st *Site) fileFor(c *memberdata.Collection, id, field string, who memberdata.Reader, small bool) (memberdata.Kept, []byte, bool) {
	var none memberdata.Kept
	recs, _, _, err := st.MemberData.Store.Look(c.Name)
	if err != nil {
		return none, nil, false
	}
	at := slices.IndexFunc(recs, func(r memberdata.Record) bool { return r.ID == id })
	if at < 0 {
		return none, nil, false
	}
	// The look says whose it is, and the record itself what is in it now.
	rec, err := st.MemberData.Store.Mine(c.Name, recs[at].Owner, id)
	if err != nil || !slices.Contains(c.Reads(rec, who), field) {
		return none, nil, false
	}
	k, data, err := st.MemberData.Store.File(rec, field, small)
	return k, data, err == nil
}

// withFiles gives each field that is a file the one the record holds.
func withFiles(c *memberdata.Collection, r memberdata.Record, fields []appField) []appField {
	for i := range fields {
		if fields[i].Kind == appFileField {
			fields[i].File = fileOf(c, r, fields[i].Name)
		}
	}
	return fields
}

// slowly gives a body with files in it the time its size takes on a slow
// link, where a form's words have half a minute. For somebody signed in.
func slowly(w http.ResponseWriter, r *http.Request) {
	const most = form.MaxUploadBytes + form.MaxSubmission
	size := r.ContentLength
	if size < 0 || size > most {
		size = most
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(listen.ResponseFor(size)))
}

// againWith is why something was not taken, for somebody who sent a file
// with it: a browser does not put a file back in the form by itself.
func againWith(why error, files map[string]form.Upload) error {
	if len(files) == 0 {
		return why
	}
	return fmt.Errorf("%w. Choose the file again before you send it", why)
}

// sampleFile is the file on a made-up record.
func sampleFile(fl form.Field) *appFile {
	f := &appFile{Sample: true, Name: "example.pdf", Size: "120 kB", Picture: true}
	for _, kind := range fl.Accept {
		f.Picture = kind == string(media.Image)
		if f.Picture {
			break
		}
	}
	return f
}
