// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/export"
	"github.com/quilzo/quilzo/internal/importer"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// Taking pages to another program and bringing pages in, for one person.
//
// A team's download is every file of an export in one text, for whoever runs a
// server to take apart. WordPress could not read that, neither could another
// Quilzo, and the pages in it were empty for WordPress, because the words of a
// page are in its parts. Here each choice is one file that the other program
// opens.

// What a file of pages may hold.
const (
	deskMostTexts = 2000
	deskMostText  = 2 << 20
)

// deskExport answers with the one file that was asked for.
func (s *Server) deskExport(w http.ResponseWriter, r *http.Request, p principal, pages map[string]any) {
	if len(pages) == 0 {
		s.transferRedirect(w, r, "", "There are no pages yet. Make your web app first, under Your web app.")
		return
	}
	format := export.Format(r.FormValue("format"))
	if format != export.JSON {
		// One that stands for each thing they sell has no words of its own,
		// and another program would show it as an empty page.
		each := standForEach(pages)
		pages = maps.Clone(pages)
		maps.DeleteFunc(pages, func(name string, _ any) bool { return each[name] })
	}
	name, kind := "", ""
	var body []byte
	var err error
	switch format {
	case export.WXR, export.JSON:
		name, kind = "my-pages-for-wordpress.xml", "application/xml"
		if format == export.JSON {
			name, kind = "my-pages-for-quilzo.json", "application/json"
		}
		called := ""
		if s.Settings != nil && s.Settings.Load != nil {
			if cfg, err := s.Settings.Load(); err == nil {
				called = cfg.Raw("site.name")
			}
		}
		var files []export.File
		files, err = export.Export(format, export.Site{Pages: pages, Name: called,
			Words: func(page any) string { return string(tmpl.Prose(wordsToTake(page))) }}, time.Now())
		if err == nil {
			body = files[0].Body
		}
	case export.Markdown:
		name, kind = "my-pages.zip", "application/zip"
		body, err = textsOf(pages)
	default:
		s.transferRedirect(w, r, "", "Choose what you need the pages for.")
		return
	}
	if err != nil {
		s.transferRedirect(w, r, "", plainOr(err, "Your pages could not be put in a file. Do it once more."))
		return
	}
	s.auditPub(p, "export", "/", map[string]string{"format": string(format), "pages": strconv.Itoa(len(pages))})
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(body)
}

// wordsToTake are the words of a page, without the sentences that still wait for
// something only its owner knows.
func wordsToTake(page any) string {
	out, _ := section.LeaveOut(page, unwritten(page), nil, nil)
	return public.PageWords(out)
}

// unwritten are the blanks of a page.
func unwritten(page any) map[string]bool {
	out := map[string]bool{}
	for _, b := range section.Unfilled(page) {
		out[b.What] = true
	}
	return out
}

// textsOf is a text file for each page, packed together, each called what the
// page is called.
func textsOf(pages map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	taken := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		title := titleOf(pages[name])
		if title == "" {
			title = wordsOf(name)
		}
		file := fileNamed(title)
		for n := 2; taken[strings.ToLower(file)]; n++ {
			file = fileNamed(title) + " " + strconv.Itoa(n)
		}
		taken[strings.ToLower(file)] = true
		f, err := z.Create(file + ".txt")
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(f, "# "+title+"\n\n"+wordsToTake(pages[name])+"\n"); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fileNamed is a title as the name of a file on any computer.
func fileNamed(title string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ' '
		}
		return r
	}, title)
	name = strings.Trim(strings.Join(strings.Fields(name), " "), ". ")
	if name == "" || windowsOwn.MatchString(strings.ToLower(name)) {
		name = strings.TrimSpace("Page " + name)
	}
	return name
}

// Bringing in.

// notPages is why a file brings no page in, in words for one person.
type notPages string

func (e notPages) Error() string { return string(e) }

const (
	whatComesIn = "What can be brought in is a file from WordPress, text files, and a file from another Quilzo."
	brokenFile  = notPages("That file could not be read: a part of it is missing, or it is not what its name says. Get it again from where it came, and bring that in.")
	notForAll   = notPages("Nothing in that file is public where it comes from, and what you bring in goes online with the rest. Make it public there first, get a new file, and bring that in.")
)

// cameIn is what was brought in, for the screen that says so.
type cameIn struct {
	File  string
	Pages []camePage
	// Kept are the pages that are not public where they come from, Left how
	// many other things stayed there, Pictures how many pictures, and Lists how
	// many parts and pages that show a list which is not here.
	Kept                  []string
	Left, Pictures, Lists int
}

// camePage is one page: what it is called now, and Was what it was called, when
// there is a page of that name already.
type camePage struct{ Name, Title, Was string }

// deskImport brings pages in beside the ones there are. Nothing is asked
// before, because nothing is lost by it: a page here with the same name stays,
// where the import for a team puts the one in the place of the other.
func (s *Server) deskImport(w http.ResponseWriter, r *http.Request, p principal) {
	no := func(why string) { s.transferRedirect(w, r, "", why) }
	sent := r.Body
	r.Body = http.MaxBytesReader(w, sent, MaxImport)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var over *http.MaxBytesError
		if errors.As(err, &over) {
			// Read to its end, so that the browser hears the answer.
			_, _ = io.CopyN(io.Discard, sent, 4<<30)
			no(fmt.Sprintf("That file is too large: %d MB is the most.", MaxImport>>20))
			return
		}
		no(plainOr(err, "The file did not arrive whole. Bring it in once more."))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		no("Choose a file first.")
		return
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		no(plainOr(err, "The file did not arrive whole. Bring it in once more."))
		return
	}

	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	read := s.Store.GetRef(site.RefDraft)
	sum := sha256.Sum256(body)
	came := s.Desk.came
	if came == nil || s.Desk.cameSum != sum || s.Desk.cameAt != read {
		if came, err = s.bringIn(p, header.Filename, body); err != nil {
			var plain notPages
			if errors.As(err, &plain) {
				no(string(plain))
				return
			}
			no(plainOr(err, "The pages could not be saved, and nothing was changed. Do it once more."))
			return
		}
		s.Desk.came, s.Desk.cameSum, s.Desk.cameAt = came, sum, s.Store.GetRef(site.RefDraft)
		s.auditPub(p, "import", "/", map[string]string{"file": header.Filename, "pages": strconv.Itoa(len(came.Pages)), "skipped": strconv.Itoa(len(came.Kept) + came.Left)})
	}
	s.render(w, r, "deskimport.html", map[string]any{"Nav": "transfer", "Title": "Pages brought in", "Principal": p, "Came": came})
}

// bringIn puts the pages of a file into what is worked on.
func (s *Server) bringIn(p principal, filename string, body []byte) (*cameIn, error) {
	came := &cameIn{File: plaintext.Clip(path.Base(strings.ReplaceAll(filename, `\`, "/")), 80, "…")}
	in, err := pagesIn(filename, body, came, true)
	if err != nil {
		return nil, err
	}
	if len(in) == 0 {
		return nil, notPages("There is no page in that file. " + whatComesIn)
	}
	read := s.Store.GetRef(site.RefDraft)
	if read == "" {
		read = s.Store.GetRef(site.RefLive)
	}
	pages := map[string]any{}
	if read != "" {
		if pages, err = site.PagesAt(s.Store, read); err != nil {
			return nil, err
		}
	}
	titles := map[string]bool{}
	for _, body := range pages {
		titles[strings.ToLower(titleOf(body))] = true
	}
	moved := map[string]string{}
	fresh := map[string]map[string]any{}
	lists := s.listsHere()
	for _, one := range in {
		if d, each := render.DetailOf(one.Fields); each {
			if !lists[d.Listing] {
				came.Lists++
				continue
			}
			if _, has := goodsShow(pages, d.Listing); has != "" {
				continue // each thing has its page here already
			}
		}
		fields, title := asDeskPage(one)
		came.Lists += withoutLists(fields, lists)
		name := comesAs(pages, fresh, one.Name, title)
		if name != one.Name {
			moved[one.Name] = name
		}
		c := camePage{Name: name, Title: title}
		for n := 2; titles[strings.ToLower(c.Title)]; n++ {
			c.Title, c.Was = title+" "+strconv.Itoa(n), title
		}
		titles[strings.ToLower(c.Title)] = true
		fields["title"] = c.Title
		if !s.allows(p, auth.ActEditDraft, pageResource(name)) {
			return nil, notPages("You may not add pages here.")
		}
		fresh[name] = fields
		came.Pages = append(came.Pages, c)
	}
	if len(fresh) == 0 {
		return nil, notPages("There is no page in that file. " + whatComesIn)
	}
	lost := map[string]bool{}
	for name, fields := range fresh {
		pages[name] = s.settled(fields, moved, lost)
		if s.CheckTypes != nil && len(s.CheckTypes(map[string]any{name: pages[name]})) > 0 {
			return nil, notPages("“" + titleOf(pages[name]) + "” is a page of a kind that has to have more on it here than it has, so nothing was brought in.")
		}
	}
	came.Pictures += len(lost)
	now, _, err := site.SaveDraftOver(s.Store, pages, "bring in "+countOf(len(fresh), "page", "pages"), p.Name, read)
	if err != nil {
		var moved *site.Conflict
		if errors.As(err, &moved) {
			return nil, notPages("Something else was saved in the same moment, so nothing was brought in. Do it once more.")
		}
		return nil, err
	}
	s.byHand(p, read, now)
	return came, nil
}

// listsHere are the lists there are here, by name.
func (s *Server) listsHere() map[string]bool {
	out := map[string]bool{}
	if s.Listings != nil && s.Listings.Load != nil {
		if set, err := s.Listings.Load(); err == nil {
			for _, l := range set.Listings {
				out[l.Name] = true
			}
		}
	}
	return out
}

// withoutLists takes the parts off a page that show a list which is not here,
// and says how many. With one of them on it no page could go online.
func withoutLists(fields map[string]any, here map[string]bool) int {
	parts, _ := fields[section.Field].([]any)
	left := slices.DeleteFunc(slices.Clone(parts), func(p any) bool {
		part, _ := p.(map[string]any)
		shows, is := part[listing.SectionKind].(map[string]any)
		name, _ := shows["name"].(string)
		return is && !here[name]
	})
	if len(left) < len(parts) {
		fields[section.Field] = left
	}
	return len(parts) - len(left)
}

// pagesIn are the pages of a file, by what is in it. packed is whether it may
// be many files in one.
func pagesIn(name string, body []byte, came *cameIn, packed bool) ([]importer.Page, error) {
	ending := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	switch {
	case len(bytes.TrimSpace(body)) == 0:
		return nil, notPages("There is nothing in that file. Choose another.")
	case bytes.HasPrefix(body, []byte("PK\x03\x04")):
		switch ending {
		case "docx", "odt", "pages", "xlsx", "pptx", "ods", "odp":
			return nil, notPages("A document of that kind cannot be brought in. Open it, press Save as, choose Plain text, and bring that file in.")
		case "qzb":
			return nil, brokenFile
		}
		if !packed {
			return nil, nil
		}
		return packedPages(body, came)
	}
	src, known := importer.Detect(body)
	if !known || src == importer.Markdown {
		switch ending {
		case "txt", "md", "markdown", "text":
		case "qzb":
			return nil, notPages("That is a copy of everything. Open it above, under “Open a copy again”, with its key.")
		case "doc", "rtf", "pdf":
			return nil, notPages("A document of that kind cannot be brought in. Open it, press Save as, choose Plain text, and bring that file in.")
		case "html", "htm":
			return nil, notPages("A page saved from a browser cannot be brought in. Copy its words, and put them in a new page.")
		default:
			if !known {
				return nil, notPages("That file cannot be brought in. " + whatComesIn)
			}
		}
		text, ok := textIn(body)
		if !ok {
			return nil, notPages("The letters in that file cannot be read. Open it in Notepad, press Save as, choose UTF-8 beside Encoding, and bring that in.")
		}
		if len(text) > deskMostText {
			return nil, notPages("That text is too long for one page. Cut it into a file for each page.")
		}
		src, body = importer.Markdown, []byte(text)
	}
	rep, err := importer.Import(src, bytes.NewReader(body), time.Now())
	if err != nil {
		if strings.Contains(err.Error(), "does not make") {
			return nil, notForAll
		}
		return nil, brokenFile
	}
	if rep.Collection != "" {
		return nil, notPages("That file holds a list, and no pages. Lists cannot be brought in here.")
	}
	for _, skipped := range rep.Skipped {
		if m := keptThere.FindStringSubmatch(skipped); m != nil {
			if title, err := strconv.Unquote(m[1]); err == nil && title != "" {
				came.Kept = append(came.Kept, plaintext.Clip(title, 80, "…"))
				continue
			}
		}
		if !strings.HasSuffix(skipped, "a WordPress internal, not content") {
			came.Left++
		}
	}
	came.Pictures += len(rep.Media)
	if src == importer.Markdown && rep.Pages[0].Fields["title"] == nil {
		// A file of words alone is called what the file is called.
		rep.Pages[0].Name = ""
		rep.Pages[0].Fields["title"] = strings.TrimSuffix(path.Base(name), path.Ext(name))
	}
	return rep.Pages, nil
}

// keptThere is how the importer says that a page is not public where it is.
var keptThere = lazyre.New(`^("(?:[^"\\]|\\.)*") — .*does not make it public$`)

// packedPages are the pages of every text in a packed folder. One that cannot
// be read is counted, and is no reason to leave the others.
func packedPages(body []byte, came *cameIn) ([]importer.Page, error) {
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, brokenFile
	}
	var out []importer.Page
	room := int64(MaxImport)
	var last error
	for i, f := range z.File {
		base := path.Base(strings.ReplaceAll(f.Name, `\`, "/"))
		if f.FileInfo().IsDir() || strings.HasPrefix(base, ".") || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if i >= deskMostTexts || room <= 0 {
			return nil, notPages("There is more in that file than can be brought in at once. Bring it in in parts.")
		}
		in, err := f.Open()
		if err != nil {
			return nil, brokenFile
		}
		// What it says of its size is its own word, and is not taken.
		one, err := io.ReadAll(io.LimitReader(in, room+1))
		in.Close()
		if err != nil {
			return nil, brokenFile
		}
		if room -= int64(len(one)); room < 0 {
			return nil, notPages("There is more in that file than can be brought in at once. Bring it in in parts.")
		}
		pages, err := pagesIn(base, one, came, false)
		if err != nil || len(pages) == 0 {
			if err != nil {
				last = err
			}
			came.Left++
			continue
		}
		out = append(out, pages...)
	}
	if len(out) == 0 && last != nil && len(z.File) == 1 {
		return nil, last
	}
	return out, nil
}

// textIn is a text file as its words, in the ways a computer with Windows
// writes one.
func textIn(body []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}):
		body = body[3:]
	case bytes.HasPrefix(body, []byte{0xFF, 0xFE}), bytes.HasPrefix(body, []byte{0xFE, 0xFF}):
		little := body[0] == 0xFF
		body = body[2:]
		units := make([]uint16, 0, len(body)/2)
		for i := 0; i+1 < len(body); i += 2 {
			hi, lo := body[i], body[i+1]
			if little {
				hi, lo = lo, hi
			}
			units = append(units, uint16(hi)<<8|uint16(lo))
		}
		body = []byte(string(utf16.Decode(units)))
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return "", false
	}
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(body)), true
}

// asDeskPage is a page as the ones made here are: words in parts, which can be
// changed by pressing them. One that has its parts is as it was.
func asDeskPage(one importer.Page) (fields map[string]any, title string) {
	title = strings.Join(strings.Fields(plaintext.Clean(plainBrackets(titleIn(one.Fields)))), " ")
	if title == "" {
		title = wordsOf(one.Name)
	}
	title = plaintext.Clip(title, 78, "…")
	if parts, ok := one.Fields[section.Field].([]any); ok && len(parts) > 0 {
		out, _ := section.LeaveOut(one.Fields, unwritten(one.Fields), nil, nil)
		return maps.Clone(out.(map[string]any)), title
	}
	text, _ := one.Fields["body"].(string)
	text = strings.TrimSpace(plainBrackets(text))
	if first, rest, _ := strings.Cut(text, "\n"); strings.TrimSpace(strings.TrimPrefix(first, "# ")) == title && strings.HasPrefix(first, "# ") {
		text = strings.TrimSpace(rest)
	}
	fields = map[string]any{"title": title, "hero": map[string]any{"title": title}}
	if about, _ := one.Fields["description"].(string); strings.TrimSpace(about) != "" {
		fields["description"] = plaintext.Clip(strings.Join(strings.Fields(plainBrackets(about)), " "), 300, "…")
	}
	if text == "" {
		text = section.Mark(pageAsks(title))
	}
	fields[section.Field] = []any{map[string]any{"prose": map[string]any{"body": text}}}
	return fields, title
}

func titleIn(fields map[string]any) string {
	t, _ := fields["title"].(string)
	return t
}

// comesAs is the address of a page that comes in: its own, where that is free
// and is one a page can have.
func comesAs(pages map[string]any, fresh map[string]map[string]any, name, title string) string {
	taken := func(n string) bool { return pages[n] != nil || fresh[n] != nil }
	if name == "" || name == "index" && taken(name) || strings.HasPrefix(name, "imported") {
		name = addressFor(title)
	}
	if name != "" && addressTaken(name) {
		name = strings.Trim(addressFor(strings.ReplaceAll(name, "/", "-")), "-")
	}
	if name == "" {
		name = "page-" + strconv.Itoa(len(pages)+len(fresh)+1)
	}
	free := name
	for n := 2; taken(free); n++ {
		free = name + "-" + strconv.Itoa(n)
	}
	return free
}

var (
	pictureID = lazyre.New(`^(?:/media/)?([0-9a-f]{64})(?:[?#].*)?$`)
	ownLink   = lazyre.New(`^/([^?#]*?)/?([?#].*)?$`)
	textLink  = lazyre.New(`(\]\()(/[^)\s]*)(\))`)
)

// settled is a page that came in with its links to the others where they are
// now, and without the pictures that did not come. Those are added to lost.
func (s *Server) settled(fields map[string]any, moved map[string]string, lost map[string]bool) map[string]any {
	to := func(link string) string {
		m := ownLink.FindStringSubmatch(link)
		if m == nil || moved[m[1]] == "" {
			return link
		}
		return "/" + moved[m[1]] + m[2]
	}
	here := func(id string) bool {
		if s.Media == nil || s.Media.Library == nil {
			return false
		}
		lib, err := s.Media.Library()
		if err != nil || lib == nil {
			return false
		}
		_, err = lib.Stat(id)
		return err == nil
	}
	var walk func(key string, v any) any
	walk = func(key string, v any) any {
		switch v := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, x := range v {
				out[k] = walk(k, x)
			}
			return out
		case []any:
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = walk(key, x)
			}
			return out
		case string:
			if m := pictureID.FindStringSubmatch(v); m != nil && !here(m[1]) {
				lost[m[1]] = true
				return ""
			}
			if key == "href" || key == "link" || strings.HasSuffix(key, "_href") {
				return to(v)
			}
			return textLink.ReplaceAllStringFunc(v, func(l string) string {
				m := textLink.FindStringSubmatch(l)
				return m[1] + to(m[2]) + m[3]
			})
		}
		return v
	}
	out, _ := walk("", fields).(map[string]any)
	return out
}

// Change is where the screen leads to change it.
func (c camePage) Change() string { return "/change?page=" + url.QueryEscape(c.Name) }
