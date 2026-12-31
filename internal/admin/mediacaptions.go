// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/media"
)

// Captions for a video, from its card on the Media screen.
//
// What `quilzo media captions` does, by the same rules: a file the library
// takes as captions and nothing else, on a video, in a language there is. The
// check before publishing refuses a video with sound and no captions, and told
// somebody in a browser to type a command.
//
// Only added and replaced here. Taking the last captions off a video stops
// every page with it from publishing, so that is asked for at the console.

// language is one that captions are often in: its tag and its own name.
type language struct{ Tag, Name string }

var languages = []language{{"en", "English"}, {"es", "Español"}, {"fr", "Français"}, {"de", "Deutsch"}, {"it", "Italiano"},
	{"pt", "Português"}, {"nl", "Nederlands"}, {"pl", "Polski"}, {"sv", "Svenska"}, {"da", "Dansk"}, {"no", "Norsk"}, {"fi", "Suomi"},
	{"cs", "Čeština"}, {"ro", "Română"}, {"el", "Ελληνικά"}, {"tr", "Türkçe"}, {"uk", "Українська"}, {"ru", "Русский"},
	{"ar", "العربية"}, {"he", "עברית"}, {"fa", "فارسی"}, {"ur", "اردو"}, {"hi", "हिन्दी"}, {"ne", "नेपाली"}, {"bn", "বাংলা"}, {"ta", "தமிழ்"},
	{"id", "Bahasa Indonesia"}, {"vi", "Tiếng Việt"}, {"th", "ไทย"}, {"zh", "中文"}, {"ja", "日本語"}, {"ko", "한국어"}}

// spokenLanguages is those, the site's own first.
func (s *Server) spokenLanguages() []language {
	out := slices.Clone(languages)
	if s.Languages == nil || s.Languages.Load == nil {
		return out
	}
	set, err := s.Languages.Load()
	if err != nil || set == nil {
		return out
	}
	var own []language
	for _, l := range set.Locales {
		tag := string(l)
		if !media.ValidTrackLang(tag) {
			continue
		}
		name := tag
		if i := slices.IndexFunc(out, func(x language) bool { return strings.EqualFold(x.Tag, tag) }); i >= 0 {
			name = out[i].Name
			out = slices.Delete(out, i, i+1)
		}
		at := len(own)
		if l == set.Default {
			at = 0
		}
		own = slices.Insert(own, at, language{tag, name})
	}
	return append(own, out...)
}

// captionFiles is the caption files in the library, for one that was drafted
// or added before.
func captionFiles(files []media.File) []media.File {
	var out []media.File
	for _, f := range files {
		if f.Kind == media.Caption {
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) handleMediaCaptions(w http.ResponseWriter, r *http.Request) {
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
	if s.Media == nil || s.Media.Library == nil {
		s.unwired(w, r, p, "Media", "the media library")
		return
	}
	// Under the limit every form has, which is many hours of captions.
	if err := r.ParseMultipartForm(MaxRequestBody); err != nil {
		s.mediaRedirect(w, r, "", "That file could not be read, or is not captions: they are at most "+humanSize(MaxRequestBody)+".")
		return
	}
	lib, err := s.Media.Library()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	video, err := lib.Stat(strings.TrimSpace(r.FormValue("id")))
	if err != nil {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	if video.Kind != media.Video {
		s.mediaRedirect(w, r, "", video.Name+" is not a video, and captions go on one.")
		return
	}
	lang := language{Tag: strings.TrimSpace(r.FormValue("lang"))}
	if !media.ValidTrackLang(lang.Tag) {
		s.mediaRedirect(w, r, "", "Choose the language the captions are in.")
		return
	}
	lang.Name = lang.Tag
	for _, l := range languages {
		if strings.EqualFold(l.Tag, lang.Tag) {
			lang.Name = l.Name
		}
	}

	var track media.File
	file, header, err := r.FormFile("file")
	switch have := strings.TrimSpace(r.FormValue("track")); {
	case err == nil:
		defer file.Close()
		body, rerr := io.ReadAll(file)
		if rerr != nil {
			s.mediaRedirect(w, r, "", "That file could not be read. Choose it again.")
			return
		}
		if track, err = media.Accept(header.Filename, body, time.Now()); err != nil {
			s.mediaRedirect(w, r, "", "That is not a captions file: "+err.Error()+".")
			return
		}
		if track.Kind != media.Caption {
			s.mediaRedirect(w, r, "", header.Filename+" is not a captions file. The name of one ends in .vtt.")
			return
		}
		track.UploadedBy = p.Name
		if _, err := lib.Stat(track.ID); err != nil {
			if err := lib.Put(track, body); err != nil {
				s.mediaRedirect(w, r, "", err.Error())
				return
			}
		}
	case have != "":
		if track, err = lib.Stat(have); err != nil || track.Kind != media.Caption {
			s.mediaRedirect(w, r, "", "That is not a captions file. Choose another.")
			return
		}
	default:
		s.mediaRedirect(w, r, "", "Choose a captions file. Its name ends in .vtt.")
		return
	}

	_, body, err := lib.Get(video.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// One of captions in a language: the new file is what was wrong put right.
	// A copy: the library's own record is what is drawn meanwhile.
	video.Tracks = slices.DeleteFunc(slices.Clone(video.Tracks), func(t media.Track) bool {
		return t.Kind == media.TrackCaptions && strings.EqualFold(t.Lang, lang.Tag)
	})
	video.Tracks = video.WithTrack(media.Track{ID: track.ID, Lang: lang.Tag, Label: lang.Name, Kind: media.TrackCaptions})
	if err := lib.Put(video, body); err != nil {
		s.mediaRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "media.captions", "/", map[string]string{"video": shortHash(video.ID), "track": shortHash(track.ID),
		"lang": lang.Tag, "kind": media.TrackCaptions})
	s.mediaRedirect(w, r, fmt.Sprintf("%s has captions now: %s. Every page that shows it has them.", video.Name, lang.Name), "")
}
