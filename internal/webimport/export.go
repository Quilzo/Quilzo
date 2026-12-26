// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webimport

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/export"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// A site brought from the file its last home exported.
//
// What a crawl reads from a live site, an export says outright: which pages
// are pages and which are posts, when each went out and who wrote it, the
// menus, the main picture of each post and what it shows. So an export is
// read into the same Site a crawl makes, with its posts beside its pages,
// and becomes a package the same way, read and approved as one decision.
//
// Nothing in an export is fetched while it is read. Its pictures are
// addresses, fetched afterwards through the fetcher that refuses private
// addresses, as a crawl's are, or files in the same folder.

// MaxExportBytes bounds an export file.
const MaxExportBytes = 256 << 20

// Kinds of export, as Detect names them.
const (
	KindWordPress = "wordpress"
	KindGhost     = "ghost"
	KindFiles     = "files"
)

// Detect says what an export file is from its first bytes: a WordPress
// export (which Squarespace, WordPress.com and others write), a Ghost
// export, a zip of files, or nothing this reads.
func Detect(head []byte) string {
	if len(head) > 8192 {
		head = head[:8192]
	}
	s := strings.TrimSpace(strings.TrimPrefix(string(head), "\ufeff"))
	switch {
	case strings.HasPrefix(s, "PK\x03\x04"):
		return KindFiles
	case strings.HasPrefix(s, "<") && strings.Contains(s, "<rss") &&
		(strings.Contains(s, "wordpress.org/export") || strings.Contains(s, "<wp:")):
		return KindWordPress
	case strings.HasPrefix(s, "{") && (strings.Contains(s, `"db"`) || strings.Contains(s, `"posts"`)) &&
		(strings.Contains(s, `"meta"`) || strings.Contains(s, `"exported_on"`) || strings.Contains(s, `"data"`)):
		return KindGhost
	}
	return ""
}

// -- WordPress ----------------------------------------------------------------

// WordPressExport is a WordPress export (WXR) as it is written, read here
// for every reader of one: `quilzo site import`, which makes a site of it
// (FromWordPress), and `quilzo import`, which makes pages of it
// (internal/importer). Each had a parser of its own, and they named the same
// pages differently: on WordPress's default plain links (/?page_id=11) site
// import named every page alike and refused the export, while quilzo import
// read it.
type WordPressExport struct {
	Channel struct {
		Title       string            `xml:"title"`
		Link        string            `xml:"link"`
		Description string            `xml:"description"`
		BaseSite    string            `xml:"base_site_url"`
		Authors     []WordPressAuthor `xml:"author"`
		Items       []WordPressItem   `xml:"item"`
	} `xml:"channel"`
}

// WordPressAuthor is an author an export names.
type WordPressAuthor struct {
	Login   string `xml:"author_login"`
	Display string `xml:"author_display_name"`
}

// WordPressItem is one item of an export: a page, a post, an attachment, a
// menu entry or one of WordPress's internals.
type WordPressItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	Creator string `xml:"creator"`
	// Both content:encoded and excerpt:encoded, told apart by namespace,
	// which changes with the export's version.
	Encoded []struct {
		XMLName xml.Name
		Value   string `xml:",chardata"`
	} `xml:"encoded"`
	ID       string `xml:"post_id"`
	Date     string `xml:"post_date"`
	Modified string `xml:"post_modified"`
	Name     string `xml:"post_name"`
	Status   string `xml:"status"`
	// Password is the password WordPress asked a reader for before it
	// showed the item (post_password), "" when it asked for none.
	Password   string `xml:"post_password"`
	Parent     string `xml:"post_parent"`
	MenuOrder  int    `xml:"menu_order"`
	Type       string `xml:"post_type"`
	AttachURL  string `xml:"attachment_url"`
	Categories []struct {
		Domain   string `xml:"domain,attr"`
		Nicename string `xml:"nicename,attr"`
		Value    string `xml:",chardata"`
	} `xml:"category"`
	Meta []struct {
		Key   string `xml:"meta_key"`
		Value string `xml:"meta_value"`
	} `xml:"postmeta"`
	Comments []struct {
		ID string `xml:"comment_id"`
	} `xml:"comment"`
}

func (it WordPressItem) meta(key string) string {
	for _, m := range it.Meta {
		if m.Key == key {
			return strings.TrimSpace(m.Value)
		}
	}
	return ""
}

func (it WordPressItem) encoded(space string) string {
	for _, e := range it.Encoded {
		if strings.Contains(e.XMLName.Space, space) {
			return e.Value
		}
	}
	return ""
}

// Content is the item's content, as HTML (content:encoded).
func (it WordPressItem) Content() string { return it.encoded("content") }

// Excerpt is the item's excerpt (excerpt:encoded).
func (it WordPressItem) Excerpt() string { return it.encoded("excerpt") }

// Held says why WordPress did not show the item to everybody, or "" when
// nothing in the export says it was kept back: its status is anything but
// published (private, a draft, waiting for review, scheduled, in the trash),
// or it is published behind a password. An item with no status at all is one
// WordPress did not write, and nothing marks it.
//
// Every reader of an export asks this before it brings an item, because what
// is brought is published with the rest of the site. `quilzo site import`
// left such items out; `quilzo import` brought each as an ordinary page with
// a field, status: draft, that nothing reads, and the owner who published as
// the import told them to served a private post's words to anybody. Neither
// read the password: a members-only recipe behind one has the status publish,
// and came in as a public post through both. The password itself is never
// part of the answer.
func (it WordPressItem) Held() string {
	switch status := strings.TrimSpace(it.Status); status {
	case "publish", "":
		if it.Protected() {
			return "behind a password"
		}
		return ""
	case "private":
		return "private"
	case "draft", "auto-draft":
		return "a draft"
	case "pending":
		return "waiting for review"
	case "future":
		return "scheduled and not yet published"
	case "trash":
		return "in the trash"
	default:
		return "not published (its status is " + clip(status, 40) + ")"
	}
}

// Protected says whether WordPress asked a reader for a password before it
// showed the item.
func (it WordPressItem) Protected() bool { return strings.TrimSpace(it.Password) != "" }

// PageName is the name the item's page is given, by every reader of an
// export: WordPress's own slug for it (post_name); else its link's path,
// when that names a page rather than the home with a query, as the plain
// links of a fresh install do (/?page_id=11); else its title. Each is made a
// page name by export.Slug, the rule every page an import names is held to,
// and a path as a crawled page's is (pageName). It is "" for an item with
// none of the three.
//
// Unifying that rule with sheet.Slug, which a sheet's rows and a crawled
// page's address are named by, changes names `quilzo import` gives today
// (an apostrophe is a break in one and not the other), and is the owner's
// to decide. Both spell a letter outside ASCII the same way
// (asciifold.Spell), so "Naïve café" is naive-cafe by either.
//
// An item none of the three can name, one in a script with no spelling in
// ASCII (Arabic, Hebrew, Chinese), is page-<its number>, as a post with no
// title is post-<its number>: it was not brought at all, "an item with no
// title or slug", for want of letters.
func (it WordPressItem) PageName() string {
	if n := export.Slug(it.Slug()); n != "" {
		return n
	}
	if u, err := url.Parse(strings.TrimSpace(it.Link)); err == nil && strings.Trim(u.Path, "/") != "" {
		if n := pageName(u); n != "index" && n != "page" {
			return n
		}
	}
	if n := export.Slug(html.UnescapeString(it.Title)); n != "" {
		return n
	}
	if id := export.Slug(it.ID); id != "" {
		return "page-" + id
	}
	return ""
}

// Slug is WordPress's own slug for the item (post_name), as its letters.
//
// WordPress stores a slug in another alphabet percent-encoded, and the
// escapes were read as the slug: ürünlerimiz is %c3%bcr%c3%bcnlerimiz in
// an export, and came in as the page c3bcrc3bcnlerimiz and the post
// c3-bc-r-c3-bc-nlerimiz. A slug that does not decode is as it was written.
func (it WordPressItem) Slug() string {
	if dec, err := url.PathUnescape(it.Name); err == nil {
		return dec
	}
	return it.Name
}

// ReadWordPress reads a WordPress export, and refuses one that does not
// parse as one (NotWordPress). How large an export may be is the reader's
// to bound.
func ReadWordPress(body []byte) (*WordPressExport, error) {
	var doc WordPressExport
	dec := xml.NewDecoder(bytes.NewReader(body))
	// Strict, and with no entity table: an entity the document declares is
	// an error, never text expanded from somewhere else (see
	// internal/importer for the attack this is). A parser that passes &xxe;
	// through is a parser handing the payload to whatever reads its output
	// next.
	dec.Strict = true
	if err := dec.Decode(&doc); err != nil {
		return nil, NotWordPress(err)
	}
	return &doc, nil
}

// NotWordPress is why a file that does not parse as a WordPress export is
// refused, said the same way by every reader of one.
//
// An entity the file declares is named for what it is. `quilzo import` said
// so, and `quilzo site import` said only "invalid character entity" about the
// same file, which reads as a broken export rather than as the attack that hit
// WordPress twice (CVE-2021-29447, and again in 5.7).
func NotWordPress(err error) error {
	if strings.Contains(err.Error(), "invalid character entity") {
		return fmt.Errorf("the export declares XML entities, which are "+
			"not resolved here. If this file is a legitimate export, the "+
			"entities are being used for text and can be replaced; if it is "+
			"not, this is the attack that has hit WordPress twice: %w", err)
	}
	return fmt.Errorf("this does not read as a WordPress export: %w", err)
}

// FromWordPress reads a WordPress export (WXR): its published pages and
// posts, their main pictures, its main menu, and what it left behind.
func FromWordPress(body []byte, origin string) (*Site, error) {
	if len(body) > MaxExportBytes {
		return nil, fmt.Errorf("the export is larger than %d MB", MaxExportBytes>>20)
	}
	doc, err := ReadWordPress(body)
	if err != nil {
		return nil, err
	}
	ch := doc.Channel
	home, err := url.Parse(strings.TrimSpace(ch.Link))
	if err != nil || home.Host == "" || (home.Scheme != "http" && home.Scheme != "https") {
		home, _ = url.Parse("https://wordpress.invalid/")
	}
	if home.Path == "" {
		home.Path = "/"
	}
	s := &Site{Home: home, From: KindWordPress, Origin: origin, Name: strings.TrimSpace(html.UnescapeString(ch.Title)),
		Description: strings.TrimSpace(html.UnescapeString(ch.Description))}
	if strings.EqualFold(s.Description, "Just another WordPress site") {
		s.Description = ""
	}
	authors := map[string]string{}
	for _, a := range ch.Authors {
		if d := strings.TrimSpace(a.Display); d != "" {
			authors[a.Login] = d
		}
	}
	type attachment struct{ url, alt string }
	attachments := map[string]attachment{}
	links := map[string]string{}
	// titles are the items' titles by id, the last of an id winning, for a
	// menu entry with no title of its own: each one looked through every
	// item for its page, so 40,000 of them (2.2 MB) took 45 seconds.
	titles := map[string]string{}
	for _, it := range ch.Items {
		if it.Type == "attachment" && it.AttachURL != "" {
			alt := it.meta("_wp_attachment_image_alt")
			attachments[it.ID] = attachment{it.AttachURL, alt}
		}
		if it.Link != "" {
			links[it.ID] = it.Link
		}
		titles[it.ID] = it.Title
	}
	held, protected, other, comments, shortcodes := 0, 0, map[string]int{}, 0, 0
	var pages []Page
	homeAt := -1
	type menuItem struct {
		order          int
		label, href    string
		parent, menuID string
	}
	menus := map[string][]menuItem{}
	for _, it := range ch.Items {
		title := strings.TrimSpace(html.UnescapeString(it.Title))
		switch it.Type {
		case "attachment", "revision", "custom_css", "customize_changeset", "wp_global_styles", "wp_template",
			"wp_template_part", "wp_block", "wp_navigation", "oembed_cache", "user_request", "wp_font_family",
			"wp_font_face":
			continue
		case "nav_menu_item":
			menu := ""
			for _, c := range it.Categories {
				if c.Domain == "nav_menu" {
					menu = c.Nicename
				}
			}
			href := it.meta("_menu_item_url")
			if obj := it.meta("_menu_item_object_id"); it.meta("_menu_item_type") != "custom" && links[obj] != "" {
				href = links[obj]
			}
			label := title
			if label == "" {
				label = strings.TrimSpace(html.UnescapeString(titles[it.meta("_menu_item_object_id")]))
			}
			if href != "" && label != "" {
				menus[menu] = append(menus[menu], menuItem{it.MenuOrder, label, href, it.meta("_menu_item_menu_item_parent"),
					menu})
			}
			continue
		}
		if it.Type != "page" && it.Type != "post" {
			other[it.Type]++
			continue
		}
		if it.Status != "publish" {
			held++
			continue
		}
		// Published, to whoever has its password: the same kind of keeping
		// back as a private status, and moving it must not undo it. Counted
		// apart, because the owner may not know which posts these are.
		if it.Protected() {
			protected++
			continue
		}
		comments += len(it.Comments)
		link, err := url.Parse(strings.TrimSpace(it.Link))
		if err != nil || link.Host == "" {
			link = home.ResolveReference(&url.URL{Path: "/" + it.Slug() + "/"})
		}
		content, n := wpContent(it.Content())
		shortcodes += n
		read := Read([]byte("<main>"+content+"</main>"), link)
		if it.Type == "page" {
			pg := Page{URL: link, Name: it.PageName(), Title: title,
				Blocks: append([]Block{{Kind: "h1", Text: title}}, read.Blocks...), Left: read.Left}
			if excerpt := plainText(it.Excerpt()); excerpt != "" {
				pg.Description = clip(excerpt, 300)
			}
			pages = append(pages, pg)
			// The home's address, without a query: on plain links every
			// page is at the home's path, and the first was taken for it.
			if homeAt < 0 && ((link.RawQuery == "" && strings.TrimSuffix(link.Path, "/") == strings.TrimSuffix(home.Path, "/")) ||
				it.Name == "home" || strings.EqualFold(title, "home")) {
				homeAt = len(pages) - 1
			}
			continue
		}
		pst := Post{URL: link, Title: title, Slug: it.Slug(), Published: day(it.Date), Blocks: read.Blocks,
			Byline: authors[it.Creator]}
		if pst.Title == "" {
			// WordPress shows a post with no title; so does this.
			pst.Title = "Untitled"
			if pst.Slug == "" {
				pst.Slug = "post-" + it.ID
			}
		}
		// A post neither its slug nor its title can link, in a script with
		// no spelling in ASCII, is linked by its number, as one with no
		// title is. It was not brought: a post needs a link.
		if slugOf(pst.Slug) == "" && slugOf(pst.Title) == "" && it.ID != "" {
			pst.Slug = "post-" + it.ID
		}
		if pst.Byline == "" {
			pst.Byline = it.Creator
		}
		if m := day(it.Modified); m > pst.Published {
			pst.Revised = m
		}
		pst.Summary = clip(plainText(it.Excerpt()), 300)
		if a, ok := attachments[it.meta("_thumbnail_id")]; ok {
			if u, err := link.Parse(a.url); err == nil {
				pst.Image, pst.Alt = u, a.alt
			}
		}
		// tagged are the tags kept, by foldKey.
		tagged := map[string]bool{}
		for _, c := range it.Categories {
			v := strings.TrimSpace(html.UnescapeString(c.Value))
			if (c.Domain == "category" || c.Domain == "post_tag") && v != "" && !strings.EqualFold(v, "Uncategorized") &&
				!tagged[foldKey(v)] {
				pst.Tags = append(pst.Tags, v)
				tagged[foldKey(v)] = true
			}
		}
		s.Posts = append(s.Posts, pst)
	}
	// The home page first, as a crawl reads it.
	var front Page
	if homeAt >= 0 {
		front = pages[homeAt]
		front.URL = home
		pages = append(pages[:homeAt:homeAt], pages[homeAt+1:]...)
	} else {
		front = Page{URL: home, Title: s.Name}
	}
	// The main menu: the one with most top-level entries.
	var best []menuItem
	for _, items := range menus {
		var top []menuItem
		for _, m := range items {
			if m.parent == "" || m.parent == "0" {
				top = append(top, m)
			}
		}
		if len(top) > len(best) {
			best = top
		}
	}
	sort.SliceStable(best, func(i, j int) bool { return best[i].order < best[j].order })
	if len(best) > 0 {
		var nav Nav
		for _, m := range best {
			if u, err := home.Parse(m.href); err == nil {
				nav.Links = append(nav.Links, Link{Label: m.label, URL: u})
			}
		}
		front.Navs = []Nav{nav}
	} else {
		// No menu: the top-level pages, in their order.
		var nav Nav
		for _, pg := range pages {
			if len(nav.Links) < 7 && strings.Count(strings.Trim(pg.URL.Path, "/"), "/") == 0 {
				nav.Links = append(nav.Links, Link{Label: pg.Title, URL: pg.URL})
			}
		}
		front.Navs = []Nav{nav}
	}
	s.Pages = append([]Page{front}, pages...)
	if held > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d draft, private, pending or scheduled post(s) and page(s) were not "+
			"brought: only what was published", held))
	}
	if protected > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d password-protected post(s) and page(s) were not brought: a page here "+
			"is public, and moving them must not make them so", protected))
	}
	if comments > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d comment(s) were not brought: posts here take none yet", comments))
	}
	if shortcodes > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d shortcode(s) were left out, such as galleries and embeds; their "+
			"words were kept", shortcodes))
	}
	var kinds []string
	for k, n := range other {
		kinds = append(kinds, fmt.Sprintf("%d %s", n, k))
	}
	sort.Strings(kinds)
	if len(kinds) > 0 {
		s.Notes = append(s.Notes, "not pages or posts, so not brought: "+strings.Join(kinds, ", "))
	}
	if len(s.Pages) == 1 && len(s.Posts) == 0 && len(front.Blocks) == 0 {
		return nil, errors.New("the export has no published pages or posts")
	}
	return s, nil
}

var (
	reShortcode = lazyre.New(`\[/?([a-zA-Z][\w-]*)((?:\s[^\[\]]*)?)/?\]`)
	reBlockOpen = lazyre.New(`(?i)^<(p|div|h[1-6]|ul|ol|li|blockquote|pre|figure|table|img|hr|section|!--)\b`)
)

// wpContent is a post's content as HTML: shortcodes taken out, keeping what
// is between an opening and a closing one, and paragraphs made of blank
// lines, as WordPress does when it shows a post written in its classic
// editor. It says how many shortcodes were not captions.
func wpContent(s string) (string, int) {
	n := 0
	s = reShortcode.ReplaceAllStringFunc(s, func(m string) string {
		name := reShortcode.FindStringSubmatch(m)[1]
		if name != "caption" && !strings.HasPrefix(m, "[/") {
			n++
		}
		return ""
	})
	if strings.Contains(s, "<p") {
		return s, n
	}
	var b strings.Builder
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		if reBlockOpen.MatchString(para) {
			b.WriteString(para + "\n")
			continue
		}
		b.WriteString("<p>" + strings.ReplaceAll(para, "\n", "<br>") + "</p>\n")
	}
	return b.String(), n
}

// plainText is markup as its words.
func plainText(s string) string {
	var words []string
	for _, b := range Read([]byte("<main><p>"+s+"</p></main>"), &url.URL{Scheme: "https", Host: "x.invalid"}).Blocks {
		if b.Text != "" {
			words = append(words, b.Text)
		}
	}
	return strings.Join(words, " ")
}

// day is the date part of a timestamp, or "" when it has none.
func day(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' && !strings.HasPrefix(s, "0000") {
		if _, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return s[:10]
		}
	}
	return ""
}

// foldKey is s with each letter as the least of the letters it is in
// another case, so that two strings have one key when strings.EqualFold
// says they are the same. Tags are kept once each by their keys: kept by
// looking through all those kept so far for each, a post with 80,000 tags
// took 23 seconds.
func foldKey(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, s)
}

// -- Ghost --------------------------------------------------------------------

type ghostDoc struct {
	DB   []struct{ Data ghostData } `json:"db"`
	Data *ghostData                 `json:"data"`
}

type ghostData struct {
	Posts []struct {
		ID              string          `json:"id"`
		Title           string          `json:"title"`
		Slug            string          `json:"slug"`
		HTML            string          `json:"html"`
		Plaintext       string          `json:"plaintext"`
		FeatureImage    string          `json:"feature_image"`
		Type            string          `json:"type"`
		Page            json.RawMessage `json:"page"`
		Status          string          `json:"status"`
		Visibility      string          `json:"visibility"`
		PublishedAt     any             `json:"published_at"`
		UpdatedAt       any             `json:"updated_at"`
		CustomExcerpt   string          `json:"custom_excerpt"`
		MetaDescription string          `json:"meta_description"`
	} `json:"posts"`
	PostsMeta []struct {
		PostID          string `json:"post_id"`
		FeatureImageAlt string `json:"feature_image_alt"`
		MetaDescription string `json:"meta_description"`
	} `json:"posts_meta"`
	Tags []struct {
		ID, Name string
	} `json:"tags"`
	PostsTags []struct {
		PostID    string `json:"post_id"`
		TagID     string `json:"tag_id"`
		SortOrder int    `json:"sort_order"`
	} `json:"posts_tags"`
	Users []struct {
		ID, Name string
	} `json:"users"`
	PostsAuthors []struct {
		PostID    string `json:"post_id"`
		AuthorID  string `json:"author_id"`
		SortOrder int    `json:"sort_order"`
	} `json:"posts_authors"`
	Settings []struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	} `json:"settings"`
}

// ghostTime reads the times Ghost writes, as text or as milliseconds.
func ghostTime(v any) string {
	switch t := v.(type) {
	case string:
		return day(t)
	case float64:
		return time.UnixMilli(int64(t)).UTC().Format("2006-01-02")
	}
	return ""
}

// FromGhost reads a Ghost export: its published public posts and pages, its
// navigation, name, description and accent colour. base is where the site
// was, which Ghost writes its pictures' addresses relative to; without it
// they cannot be fetched.
func FromGhost(body []byte, origin string, base *url.URL) (*Site, error) {
	if len(body) > MaxExportBytes {
		return nil, fmt.Errorf("the export is larger than %d MB", MaxExportBytes>>20)
	}
	var doc ghostDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("this does not read as a Ghost export: %w", err)
	}
	var d *ghostData
	switch {
	case len(doc.DB) > 0:
		d = &doc.DB[0].Data
	case doc.Data != nil:
		d = doc.Data
	default:
		return nil, errors.New("this does not read as a Ghost export: it has no data")
	}
	home := base
	if home == nil || home.Host == "" {
		home, _ = url.Parse("https://ghost.invalid/")
	}
	if home.Path == "" {
		home = home.JoinPath("/")
	}
	s := &Site{Home: home, From: KindGhost, Origin: origin}
	settings := map[string]string{}
	for _, st := range d.Settings {
		if v, ok := st.Value.(string); ok {
			settings[st.Key] = v
		}
	}
	s.Name, s.Description, s.Colour = settings["title"], settings["description"], settings["accent_color"]
	// Ghost writes its own address as __GHOST_URL__.
	ghostURL := func(raw string) *url.URL {
		raw = strings.Replace(strings.TrimSpace(raw), "__GHOST_URL__", strings.TrimSuffix(home.String(), "/"), 1)
		if raw == "" {
			return nil
		}
		u, err := home.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil
		}
		return u
	}
	alts, metaDesc := map[string]string{}, map[string]string{}
	for _, m := range d.PostsMeta {
		alts[m.PostID], metaDesc[m.PostID] = m.FeatureImageAlt, m.MetaDescription
	}
	tagNames := map[string]string{}
	for _, t := range d.Tags {
		tagNames[t.ID] = t.Name
	}
	tags := map[string][]string{}
	sort.SliceStable(d.PostsTags, func(i, j int) bool { return d.PostsTags[i].SortOrder < d.PostsTags[j].SortOrder })
	for _, pt := range d.PostsTags {
		// A tag beginning # is Ghost's own, for its theme, not a reader's.
		if name := tagNames[pt.TagID]; name != "" && !strings.HasPrefix(name, "#") {
			tags[pt.PostID] = append(tags[pt.PostID], name)
		}
	}
	users := map[string]string{}
	for _, u := range d.Users {
		users[u.ID] = u.Name
	}
	byline := map[string]string{}
	sort.SliceStable(d.PostsAuthors, func(i, j int) bool { return d.PostsAuthors[i].SortOrder < d.PostsAuthors[j].SortOrder })
	for _, pa := range d.PostsAuthors {
		if byline[pa.PostID] == "" {
			byline[pa.PostID] = users[pa.AuthorID]
		}
	}
	held, members, noWords := 0, 0, 0
	var pages []Page
	for _, gp := range d.Posts {
		isPage := gp.Type == "page" || string(gp.Page) == "true" || string(gp.Page) == "1"
		switch {
		case gp.Status != "published":
			held++
			continue
		case gp.Visibility != "" && gp.Visibility != "public":
			// A post for members or paying subscribers is not made public
			// by moving it.
			members++
			continue
		}
		link := home.JoinPath(gp.Slug + "/")
		content := gp.HTML
		if strings.TrimSpace(content) == "" && strings.TrimSpace(gp.Plaintext) != "" {
			// Built up in place: added to a paragraph at a time, each copied
			// all those before it, so 100,000 (500 KB) took 12 seconds.
			var b strings.Builder
			b.WriteString(content)
			for _, para := range strings.Split(gp.Plaintext, "\n\n") {
				b.WriteString("<p>" + html.EscapeString(para) + "</p>")
			}
			content = b.String()
		}
		if strings.TrimSpace(content) == "" {
			noWords++
			continue
		}
		content = strings.ReplaceAll(content, "__GHOST_URL__", strings.TrimSuffix(home.String(), "/"))
		read := Read([]byte("<main>"+content+"</main>"), link)
		excerpt := strings.TrimSpace(gp.CustomExcerpt)
		if excerpt == "" {
			excerpt = strings.TrimSpace(metaDesc[gp.ID])
		}
		if excerpt == "" {
			excerpt = strings.TrimSpace(gp.MetaDescription)
		}
		if isPage {
			pages = append(pages, Page{URL: link, Title: gp.Title, Description: clip(excerpt, 300),
				Blocks: append([]Block{{Kind: "h1", Text: gp.Title}}, read.Blocks...), Left: read.Left})
			continue
		}
		pst := Post{URL: link, Title: gp.Title, Slug: gp.Slug, Published: ghostTime(gp.PublishedAt),
			Blocks: read.Blocks, Summary: clip(excerpt, 300), Byline: byline[gp.ID], Tags: tags[gp.ID]}
		if r := ghostTime(gp.UpdatedAt); r > pst.Published {
			pst.Revised = r
		}
		if u := ghostURL(gp.FeatureImage); u != nil {
			pst.Image, pst.Alt = u, alts[gp.ID]
		}
		s.Posts = append(s.Posts, pst)
	}
	front := Page{URL: home, Title: s.Name}
	for _, key := range []string{"navigation", "secondary_navigation"} {
		var items []struct{ Label, URL string }
		if json.Unmarshal([]byte(settings[key]), &items) != nil {
			continue
		}
		nav := Nav{Foot: key != "navigation"}
		for _, it := range items {
			if u := ghostURL(it.URL); u != nil && strings.TrimSpace(it.Label) != "" {
				nav.Links = append(nav.Links, Link{Label: strings.TrimSpace(it.Label), URL: u})
			}
		}
		if len(nav.Links) > 0 {
			front.Navs = append(front.Navs, nav)
		}
	}
	s.Pages = append([]Page{front}, pages...)
	if held > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d draft or scheduled post(s) were not brought: only what was published", held))
	}
	if members > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d post(s) for members or paying subscribers were not brought: a post "+
			"here is public, and moving them must not make them so", members))
	}
	if noWords > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d post(s) had no words in the export, which happens with older Ghost "+
			"versions; export again from Ghost 5", noWords))
	}
	if base == nil || base.Host == "" {
		s.Notes = append(s.Notes, "Ghost names its pictures by its own address: give the address it was at to bring them")
	}
	if len(s.Posts) == 0 && len(pages) == 0 {
		return nil, errors.New("the export has no published public posts or pages")
	}
	return s, nil
}
