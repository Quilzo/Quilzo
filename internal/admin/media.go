// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/search"
)

// The media library, in the interface, and stored at all.
//
// Two problems at once. The screen was missing, which was the known gap; and
// the thing the screen would have shown did not exist, which was not. `quilzo
// media add` validated an upload thoroughly and then discarded it — see
// internal/medialib for what that looked like from the outside.
//
// So this screen is the first place in the product where an image can be put
// in and then used. It serves the bytes too, under /media/file/, because an
// asset nothing serves is an asset no page can reference.

// Media gives the admin the asset library.
type Media struct {
	Library func() (*medialib.Library, error)
	// Options are the optimisation settings from configuration, read per
	// upload so a change takes effect without a restart.
	Options func() media.Options
	// InUse is whether the live site shows a file, or a page there needs it.
	InUse func(id string) (bool, error)
}

// MaxUpload caps a single file arriving through the browser.
//
// Larger than MaxRequestBody, which is 2 MiB and right for a form: a
// photograph is routinely bigger than any amount of typed text, and applying
// the text limit to a file upload would refuse most cameras.
//
// # It is not above every format's own cap, and used to claim it was
//
// This said "the formats have their own caps below this", which is true of
// images at 24 MiB and documents at 64, and false of audio and video at 512.
// So the format table advertised half a gigabyte and the browser refused
// anything over a sixteenth of it — with an error naming 64 MB, which reads as
// the limit being wrong rather than as there being two.
//
// There are two, and the smaller one is about the road rather than the
// destination. A file arriving this way comes through one multipart form post:
// no progress, no resumption, and no way to tell a slow upload from a stalled
// one, because the interface serves no script to draw any of that. Five
// hundred megabytes over that is a spinning tab and a guess. The store will
// hold it — `quilzo media add` puts a full-length recording in without going
// near this — and this is the limit of what is reasonable to ask somebody to
// do through a form.
//
// Stated on the screen for the same reason: a limit somebody discovers by
// waiting for a failure is a limit nobody was told.
const MaxUpload = 64 << 20 // 64 MiB

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Media == nil {
		s.unwired(w, r, p, "Media", "the media library")
		return
	}
	lib, err := s.Media.Library()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	files, err := lib.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// A picture's narrower copies are listed with it rather than as cards of
	// their own, unless asked for, as `quilzo media list` hides them unless
	// --all. Every copy was a card with its own "rights: undeclared", so
	// three uploads read as twelve files. A recording's still says whose it
	// is, because its name could be the name of a poster somebody uploaded.
	//
	// Only under a picture that is there. Removing a picture leaves the
	// copies made from it, and folded under a picture that was gone they
	// were on no card at all: the screen counted no files while it held
	// some, and nothing showed them to remove.
	all := r.URL.Query().Get("all") == "1"
	names := make(map[string]string, len(files))
	for _, f := range files {
		names[f.ID] = f.Name
		if strings.TrimSpace(f.Name) == "" {
			names[f.ID] = shortHash(f.ID)
		}
	}
	folded := func(f media.File) bool {
		_, there := names[f.RenditionOf]
		return f.RenditionOf != "" && there
	}
	copies := map[string]int{}
	hidden := 0
	for _, f := range files {
		if folded(f) {
			copies[f.RenditionOf]++
			hidden++
		}
	}
	stillOf := map[string]string{}
	for _, f := range files {
		if f.PosterOf != "" {
			stillOf[f.ID] = names[f.PosterOf]
		}
	}
	shown := files
	if !all {
		shown = make([]media.File, 0, len(files)-hidden)
		for _, f := range files {
			if !folded(f) {
				shown = append(shown, f)
			}
		}
	}
	var total int64
	now := time.Now().UTC()
	rights := make(map[string]rightsRow, len(files))
	undeclared := 0
	for _, f := range files {
		total += f.Size
		if f.Kind != media.Image {
			continue
		}
		row := s.rightsOf(f, now)
		rights[f.ID] = row
		if row.State == "undeclared" && !folded(f) {
			undeclared++
		}
	}

	// One screen of them at a time. Every card names every other file it could
	// be replaced with, and a thousand pictures were a page of a hundred
	// megabytes that took twenty seconds.
	find := strings.TrimSpace(r.URL.Query().Get("find"))
	if folded := search.FoldLetters(find); folded != "" {
		shown = slices.DeleteFunc(slices.Clone(shown), func(f media.File) bool {
			return !strings.Contains(search.FoldLetters(f.Name), folded) && !strings.Contains(search.FoldLetters(f.Alt), folded)
		})
	}
	matched := len(shown)
	pg := paginate(r, matched, PageSize)
	if at := slices.IndexFunc(shown, func(f media.File) bool { return f.ID == r.URL.Query().Get("show") }); at >= 0 {
		// The one a screen leads to, wherever in the list it is.
		to := r.Clone(r.Context())
		to.URL.RawQuery = "from=" + strconv.Itoa(at/PageSize*PageSize)
		pg = paginate(to, matched, PageSize)
	}
	start, end := pg.slice(matched)
	shown = shown[start:end]

	webp, haveWebP := media.HaveWebP()
	// Said for the same reason the WebP encoder is: a store that cannot read
	// a recording holds the same recordings and does less with them, and
	// somebody wondering why their video has no poster is owed the answer
	// rather than left to guess it is a bug.
	ffmpeg, haveFFmpeg := media.HaveFFmpeg()

	s.render(w, r, "media.html", map[string]any{
		// The nine places, per file, worked out here so the template does not
		// have to compare a point to nine others.
		"Spots": mediaSpots(shown),
		// Which files may stand in for each one, and what has already
		// replaced what. Both worked out here: a template comparing every
		// file to every other file is a template doing a join.
		"Replacements": replacementsFor(files, shown),
		"Whys":         whys, "WhyKnown": whyKnown,
		"Count": len(files) - hidden, "Find": find, "Paging": pg, "PagePath": "/media",
		"ReplacedBy": supersededBy(files),
		"Nav":        "media", "Title": "Media", "Principal": p,
		"Files": shown, "Total": total, "Accepted": media.Accepted(),
		"All": all, "Copies": copies, "Hidden": hidden, "StillOf": stillOf, "Names": names,
		"Rights": rights, "Undeclared": undeclared,
		"WebP": webp, "HaveWebP": haveWebP,
		"FFmpeg": ffmpeg, "HaveFFmpeg": haveFFmpeg,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"CanWrite":  s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
		"MaxUpload": humanSize(MaxUpload), "Sizes": media.Sizes,
		"Spoken": s.spokenLanguages(), "CaptionFiles": captionFiles(files),
	})
}

// handleMediaUpload accepts a file from the browser.
func (s *Server) handleMediaUpload(w http.ResponseWriter, r *http.Request) {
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
	if s.shieldedOff(w, "uploads") {
		return
	}
	if s.Media == nil {
		s.unwired(w, r, p, "Media", "the media library")
		return
	}

	// The time a file this size takes to arrive, now that the sender is
	// known to be somebody who may add one. Not before: until here the body
	// has a form's thirty seconds, so somebody signed out is not waited on
	// for the hours a large file is given (internal/listen).
	listen.Receive(r)
	// The body limit applied by the middleware is for forms. A file upload
	// needs its own, larger, and it is still a limit: without one a single
	// request makes the process allocate until it dies, which needs no
	// credential and no cleverness.
	sent := r.Body
	r.Body = http.MaxBytesReader(w, sent, MaxUpload)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var over *http.MaxBytesError
		if errors.As(err, &over) && s.Desk != nil {
			// The rest of a file that is a little over is read and thrown
			// away, so that the browser hears the answer. Stopped in the
			// middle, it said that the connection was lost.
			_, _ = io.CopyN(io.Discard, sent, 4<<30)
			s.mediaRedirect(w, r, "", "That file is too large. A picture can be 24 MB, and a film, a sound or a document 64 MB. Make it smaller or shorter, and bring that in")
			return
		}
		s.mediaRedirect(w, r, "", s.says(fmt.Sprintf(
			"that upload could not be read: %v. The limit is %d MB.",
			err, MaxUpload>>20), plainOr(err, "The file did not arrive whole. Bring it in once more")))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		s.mediaRedirect(w, r, "", s.says("no file was attached", "Choose a file first, and then press Upload."))
		return
	}
	defer file.Close()

	body, err := io.ReadAll(file)
	if err != nil {
		s.mediaRedirect(w, r, "", err.Error())
		return
	}

	now := time.Now()
	f, err := media.Accept(header.Filename, body, now)
	if err != nil {
		// The refusal explains itself. internal/media says why a format is not
		// accepted rather than listing what is, because "svg is not in the
		// list" does not tell somebody that an SVG is a script container.
		s.mediaRedirect(w, r, "", s.says(err.Error(), media.Plainly(header.Filename, body, err)))
		return
	}
	if s.Desk != nil && f.Format == "avif" {
		// Its place cannot be taken out here, and the screen says that it is.
		if _, perr := media.Plain(f.Format, body, 0); errors.Is(perr, media.ErrSaysMore) {
			s.mediaRedirect(w, r, "", media.Plainly(header.Filename, body, perr))
			return
		}
	}

	// Optimised after acceptance, never before. Accept decodes the file to
	// prove it is what it claims to be; optimising first would hand the
	// encoder bytes nothing had validated — which is the polyglot the format
	// check exists to catch.
	var did []string
	stripped := false
	if f.Kind == media.Image && s.Media.Options != nil {
		opt, oerr := media.Optimise(f.Format, body, s.Media.Options())
		if errors.Is(oerr, media.ErrNotWhole) {
			s.mediaRedirect(w, r, "", s.says(oerr.Error(), media.Plainly(header.Filename, body, oerr)))
			return
		}
		if oerr == nil && len(opt.Did) > 0 {

			body, did, stripped = opt.Body, opt.Did, opt.StrippedMetadata
			// Re-accepted so the stored id is the hash of what is actually
			// stored. Skipping this files the optimised bytes under the
			// original's hash, and every integrity check downstream then
			// verifies a claim about a file that no longer exists.
			f, err = media.Accept(header.Filename, body, now)
			if err != nil {
				s.mediaRedirect(w, r, "", "the optimised image no longer "+
					"validates, so it has not been stored: "+err.Error())
				return
			}
		}
	}

	// Alt text is required at the point an image enters, not audited later. A
	// library full of undescribed images is a library somebody has to go back
	// through, and nobody ever does.
	alt := strings.TrimSpace(r.FormValue("alt"))
	lib, err := s.Media.Library()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// A file already here keeps its description unless the uploader asks
	// for theirs to replace it (medialib.Arriving), so a description is only
	// needed of a new one, or of one whose description is being replaced.
	replaceAlt := r.FormValue("replace_alt") != ""
	_, _, here := lib.Arriving(f, false)
	// One person who drops a photo on their page sees it there first and is
	// asked what is in it straight after, where the page waits for the answer
	// like for everything only they know (changeone.go).
	later := s.Desk != nil && r.FormValue("later") != ""
	if f.Kind == media.Image && alt == "" && !later && r.FormValue("decorative") == "" && (!here || replaceAlt) {
		s.mediaRedirect(w, r, "", s.says("this image needs a description. Say what it "+
			"conveys, not that it is an image — or mark it decorative, which "+
			"is a claim somebody is making rather than a box being skipped.",
			"Say in one sentence what is in the picture, for people who cannot see it. Or tick “It is only decoration”."))
		return
	}
	f.Alt, f.UploadedBy = alt, p.Name
	upload := f
	f, was, here := lib.Arriving(upload, replaceAlt)
	if !here || f.Alt != was.Alt {
		if err := lib.Put(f, body); err != nil {
			s.mediaRedirect(w, r, "", err.Error())
			return
		}
	}

	detail := map[string]string{"file": f.Name, "id": shortHash(f.ID),
		"format": f.Format, "size": strconv.FormatInt(f.Size, 10)}
	if len(did) > 0 {
		detail["optimised"] = strings.Join(did, "; ")
	}
	if stripped {
		detail["metadata"] = "stripped"
	}
	// Whether a recording has sound, as the probe found it at upload: the
	// accessibility gate holds a silent one to a description and a loud one
	// to captions, so what was recorded is part of what was added.
	sound := ""
	if f.Kind == media.Video {
		if stored, serr := lib.Stat(f.ID); serr == nil {
			sound = stored.SoundWord()
			detail["sound"] = sound
		}
	}
	s.auditPub(p, "media.add", "/", detail)

	msg := "stored " + f.Name
	if here {
		msg = medialib.AlreadyHere(upload.Name, was, f)
		if f.Alt == was.Alt && upload.Alt != was.Alt {
			msg += ". To give it your description instead, upload it again with " +
				"\"Replace the description it has\" ticked"
		}
	}
	if len(did) > 0 {
		msg += " — " + strings.Join(did, ", ")
	}
	switch sound {
	case "no":
		msg += ". It has no sound, so a page showing it needs its description rather than captions, and it may be a backdrop."
	case "yes":
		msg += ". It has sound, so a page showing it needs captions."
	case "unknown":
		msg += ". Whether it has sound could not be read here, so a page showing it needs captions."
	}
	if stripped {
		msg += ". The original carried metadata; a photograph from a phone " +
			"usually holds GPS coordinates, and it has been removed."
	}
	if s.Desk != nil {
		msg = deskStored(upload, was, f, here, stripped, sound)
	}
	if r.Header.Get("X-Quilzo-Change") != "" {
		writeJSON(w, map[string]string{"id": f.ID, "name": f.Name, "alt": f.Alt})
		return
	}
	s.mediaRedirect(w, r, msg, "")
}

// handleMediaDelete removes a file.
func (s *Server) handleMediaDelete(w http.ResponseWriter, r *http.Request) {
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
	if s.Media == nil {
		s.unwired(w, r, p, "Media", "the media library")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	lib, err := s.Media.Library()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	id := r.FormValue("id")
	if s.Desk != nil && !s.deskMayDelete(w, r, p, lib, id) {
		return
	}
	// A page visitors read would have a hole in it from this moment.
	if s.Media.InUse != nil {
		if used, err := s.Media.InUse(id); err != nil || used {
			s.mediaRedirect(w, r, "", "Your live site uses this file. Take it off the page, publish, then delete it.")
			return
		}
	}
	if err := lib.Remove(id); err != nil {
		said := err.Error()
		if s.Desk != nil && strings.HasPrefix(said, "there is no file") {
			said = "That file is not there any more."
		}
		s.mediaRedirect(w, r, "", said)
		return
	}
	s.auditPub(p, "media.remove", "/", map[string]string{"id": shortHash(id)})
	s.mediaRedirect(w, r, s.says("removed. Any page still pointing at it will now get "+
		"a 404, which is visible — better than an image that quietly changed.", "It is deleted."), "")
}

// handleMediaFile serves the bytes.
//
// The MIME type comes from the format table, never from anything the upload
// said: a caller-supplied Content-Type is a request, not a fact. Anything the
// media package does not fully understand is sent as an attachment rather than
// rendered, so a format with an unclear parser cannot become a page inside
// this origin.
// mediaByHash recognises the address a rendered page uses for a file.
//
// The public site serves media at /media/<sha256>, so that is what every page
// links. The preview renders those same pages here, where the library screen
// already owns /media and the bytes were at /media/file/ — so every image in
// every preview was a 404. Exactly sixty-four lower-case hex digits and
// nothing else: this is a hash, not a path, and nothing that could name a
// directory reaches the library.
func mediaByHash(path string) (string, bool) {
	id, ok := strings.CutPrefix(path, "/media/")
	if !ok || len(id) != 64 {
		return "", false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return id, true
}

// handleMediaByHash serves /media/<sha256>, and 404s everything else under
// /media/ that no more specific route claimed.
func (s *Server) handleMediaByHash(w http.ResponseWriter, r *http.Request) {
	if _, ok := mediaByHash(r.URL.Path); !ok {
		http.NotFound(w, r)
		return
	}
	s.handleMediaFile(w, r)
}

func (s *Server) handleMediaFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Media == nil {
		http.NotFound(w, r)
		return
	}
	lib, err := s.Media.Library()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/media/file/")
	if hashed, ok := mediaByHash(r.URL.Path); ok {
		id = hashed
	}
	// A handle rather than the bytes, for the same reason the public server
	// takes one: this hands the result to ServeContent, which answers a range
	// request — and Safari asks for two bytes of a film before it will play
	// it. Reading half a gigabyte to answer that is a cost the editor pays on
	// every scrub of the timeline.
	f, handle, err := lib.Open(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer handle.Close()

	h := w.Header()
	h.Set("Content-Type", f.MIME())
	h.Set("X-Content-Type-Options", "nosniff")
	if f.Inline() {
		h.Set("Content-Disposition", "inline")
		// Opened on its own, a picture or a film is a document the browser
		// builds around it, and Chrome styles that document inline. Under
		// the admin's style-src 'self' every one of those styles was
		// refused: an error in the console for each, and the picture
		// pinned to the corner of a white page instead of centred on a
		// dark one. Nothing inline here is markup — the formats that are
		// shown in place are pictures, sound, film and captions — so the
		// browser's own styles may run, and sandbox keeps the document an
		// origin of its own with nothing to execute.
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; "+
			"media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'none'; "+
			"base-uri 'none'; form-action 'none'; sandbox")
	} else {
		h.Set("Content-Disposition", `attachment; filename="`+f.DownloadName()+`"`)
	}
	// The id is the hash of the bytes, so it is the ETag rather than something
	// derived from it. A different file is a different URL, which is why this
	// can be cached hard and never purged.
	h.Set("ETag", `"`+f.ID+`"`)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	// Through ServeContent, so a preview of a film can be scrubbed and Safari
	// will play it at all: it asks for a byte range before it starts and gives
	// up on a server that answers 200 with the whole file. Conditional
	// requests are answered against the ETag set above, which is what the
	// hand-rolled 304 here used to do.
	modtime := time.Time{}
	if f.UploadedAt > 0 {
		modtime = time.Unix(f.UploadedAt, 0).UTC()
	}
	http.ServeContent(w, r, "", modtime, handle)
}

func (s *Server) mediaRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	// From the page being changed, which stays where it is and says it there.
	if errMsg != "" && r.Header.Get("X-Quilzo-Change") != "" {
		if s.Desk != nil {
			errMsg = deskSaid(errMsg)
		}
		writeJSONError(w, http.StatusUnprocessableEntity, errors.New(errMsg))
		return
	}
	u := "/media"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

// humanSize writes a byte count the way somebody reading a form limit does.
func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatInt(n/(1<<30), 10) + " GB"
	case n >= 1<<20:
		return strconv.FormatInt(n/(1<<20), 10) + " MB"
	default:
		return strconv.FormatInt(n/(1<<10), 10) + " kB"
	}
}
