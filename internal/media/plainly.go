// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrNotWhole is a picture whose file stops in the middle.
var ErrNotWhole = errors.New("this picture is not whole: a part of its file is missing")

// errEmpty is a file with nothing in it, and errPixels a picture of more dots
// than are drawn here.
var (
	errEmpty  = errors.New("the file is empty")
	errPixels = errors.New("a small file that decodes to gigabytes is a decompression bomb, not a photograph")
	errSize   = errors.New("limit")
)

// heic are the brands of the pictures an iPhone keeps.
var heic = []string{"heic", "heix", "heim", "heis", "hevc", "mif1", "msf1"}

// otherFilms and otherSounds are endings of what a computer or a phone plays
// and a browser may not: such a file is not broken, and was said to be.
var (
	otherFilms  = []string{"avi", "mov", "mkv", "wmv", "flv", "3gp", "3g2", "mpg", "mpeg", "mts", "m2ts", "vob", "ogv"}
	otherSounds = []string{"wma", "flac", "aac", "aif", "aiff", "amr", "opus", "mid", "midi", "ape", "caf"}
)

// Plainly is why a file was not taken (Accept), for somebody who is no
// technician: what it is, and what to do with it.
//
// The refusal itself says what the format has done to servers, which is for
// whoever looks after one.
func Plainly(name string, body []byte, err error) string {
	said := "“" + displayName(name) + "”"
	ext := extensionOf(name)
	last := strings.ToLower(name[strings.LastIndexByte(name, '.')+1:])
	switch {
	case errors.Is(err, errEmpty):
		return said + " is empty: there is nothing in the file. Choose another, or make it once more."
	case refused[ext] != "" && ext != strings.TrimSpace(last):
		return fmt.Sprintf("%s has “.%s” in the middle of its name, and such files are not taken. Give it a name with one ending, and bring it in again.", said, ext)
	case refused[ext] != "":
		return said + " " + refusedPlainly(ext)
	case len(body) >= 12 && string(body[4:8]) == "ftyp" && slices.Contains(heic, string(body[8:12])):
		return said + " is a picture as an iPhone keeps it (HEIC), and many people's browsers cannot show that. Open it on this computer, save it as a JPG, and bring that in. " +
			"On the iPhone, Settings, Camera, Formats, Most Compatible makes every new one a JPG."
	case errors.Is(err, errPixels):
		return said + " is larger than can be worked with here: 50 million dots are the most, which is 8,000 across and 6,000 down. Make it smaller in a picture program, and bring that in."
	case errors.Is(err, errSize):
		return said + " is too large. " + sizesPlainly()
	case errors.Is(err, ErrNotWhole):
		return said + " is not whole: a part of the file is missing. Fetch it again from where it came from, or open it in a picture program and save it anew."
	case errors.Is(err, ErrSaysMore):
		return said + " says more than it shows, such as where it was taken, and that cannot be taken out of this kind of file. Save it as a JPG, and bring that in."
	case slices.Contains(otherFilms, last) || len(body) >= 12 && string(body[4:8]) == "ftyp":
		return said + " is a kind of film that many people's browsers cannot show. Save it as an MP4 in the program you watch or cut films with, and bring that in."
	case slices.Contains(otherSounds, last):
		return said + " is a kind of sound that many people's browsers cannot play. Save it as an MP3, and bring that in."
	case errors.Is(err, ErrUnknown):
		return said + " is no kind of file that a web page can show. Pictures are JPG, PNG, GIF, WebP and AVIF; films MP4 and WebM; sound MP3, OGG and WAV; documents PDF."
	}
	if bytes.HasPrefix(body, []byte("%PDF")) {
		return said + " does something by itself when it is opened, as a form or a program does, and that is not taken. Print it to a new PDF, and bring that in."
	}
	return said + " cannot be read: the file is broken, or it is not what its name says. Open it on this computer, save it anew, and bring that in."
}

// Sizes is how large a file may be that somebody brings in.
const Sizes = "A picture can be 24 MB, and a film, a sound or a document 64 MB."

func sizesPlainly() string { return Sizes + " Make it smaller or shorter, and bring that in." }

// refusedPlainly is what to do with a kind of file that is not taken.
func refusedPlainly(ext string) string {
	switch ext {
	case "svg":
		return "is a drawing that can hold a program (SVG), so it is not taken. Save it as a PNG, and bring that in."
	case "docx", "doc", "xlsx", "xls", "pptx", "ppt":
		return "opens only for people who have the program it was made with. Save it as a PDF, which everybody can open, and bring that in."
	case "zip", "gz", "tar", "rar", "7z":
		return "is a packed folder. Open it first, and bring in the files that are in it."
	case "bmp", "tiff", "tif", "ico", "psd", "eps", "ps":
		return "is a picture that browsers do not show. Open it in a picture program, save it as a JPG or PNG, and bring that in."
	case "html", "htm", "xhtml", "xml", "js", "mjs", "wasm", "php", "jsp", "asp", "aspx", "phtml":
		return "is a piece of a website, and not a picture or a document. To have such a page, make a new page here and write it on that."
	}
	return "is a program, and a web app does not give programs to its visitors. Bring in a picture, a film, a sound or a document."
}
