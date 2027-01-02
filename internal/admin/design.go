// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"github.com/quilzo/quilzo/internal/icons"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/starter"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/webfont"
)

// The design screen: the tokens, the layouts and the typefaces, in the browser.
//
// # Why this screen exists rather than a stylesheet field
//
// Every capability in this program has to exist in all three interfaces or carry
// a written reason. Until now the design was the exception nobody had noticed:
// applying a starter in the browser wrote its sample content and left the markup
// alone, so somebody who only ever used the admin got the fields of a design
// they were not being served. The screen and the command are the same operation
// now.
//
// # Why there is no live drag-and-drop editor here
//
// The admin's own policy forbids script entirely — not "discourages", forbids;
// the header says script-src 'none' and a test asserts it. A drag-and-drop
// canvas is a JavaScript application, so building one means either an exception
// for the most attacker-interesting surface in the system or a second admin that
// does not have the property this one is built on.
//
// So the editing model is different rather than worse: named tokens with a value
// each, a contrast number beside every text pair, and section order as content
// that moves with buttons. It is less fluid than dragging a box, and it is
// legible without a mouse, works with a screen reader, and cannot be turned into
// a payload by anybody who gets one string into the page.

// Design is how the admin reads and changes a site's design.
//
// Function fields rather than a directory path, for the same reason the rest of
// this package takes them: this package does not know where anything lives and
// deliberately must not. The host wires it, and a build that does not wire it
// gets a screen that says so instead of a screen that half works.
type Design struct {
	// Dir is shown, so somebody editing the files by hand knows which
	// directory this screen is about.
	Dir string
	// Tokens returns the overrides this site has set.
	Tokens func() (map[string]string, error)
	// Save replaces them.
	Save func(map[string]string) error
	// In is the stylesheet and the theme as they would be with other tokens,
	// for a picture of a look before it is chosen.
	In func(tokens map[string]string) (css string, th *theme.Theme, err error)
	// Steps are the changes of look that can be taken back, the newest last,
	// and SaveSteps keeps them (desklook.go).
	Steps     func() ([]LookStep, error)
	SaveSteps func([]LookStep) error
	// Layouts lists the layouts a page may name.
	Layouts func() []string
	// Fonts lists the typefaces served from this origin.
	Fonts func() []string
	// FontNotes says which files in the fonts directory are not served, and
	// why. The screen said "No typefaces of your own" over a directory with
	// a renamed .ttf in it and nothing more, so the face somebody had put
	// there was missing without a word; the reason was on the server's error
	// output, which the person looking at this screen does not see.
	FontNotes func() []string
	// FontFile is one of those typefaces, by the name a stylesheet asks
	// for, so the preview draws a page in the site's own type.
	FontFile func(name string) ([]byte, bool)
	// OwnStylesheet reports whether a hand-written site.css is being served, in
	// which case none of the tokens are in effect and the screen has to say so
	// rather than showing values nobody gets.
	OwnStylesheet func() bool
	// InstallLayout writes a starter's markup and returns what it wrote. This
	// is the half the browser used to be missing.
	InstallLayout func(starterName string) ([]string, error)
	// Layer reads the site's style layer, "" when it has none, and SaveLayer
	// replaces it, or takes it away when given "". Nil means this build
	// cannot reach the file, and the screen says so rather than offering a
	// form that does nothing.
	Layer     func() (string, error)
	SaveLayer func(css string) error
	// AddFont makes a typeface this site serves out of an uploaded file: a
	// .ttf or an .otf made into a WOFF, or a .woff or .woff2 checked as it
	// is. name, when given, is the served name's contract (Family-400-700);
	// replace says a face already served under that name may be overwritten.
	// The same operation as `quilzo theme font add`, so the screen and the
	// command cannot accept different fonts.
	AddFont func(filename string, body []byte, name string, replace bool) (FontAdded, error)
	// Published records the design as it stands as the one a publish has
	// passed, so the public site takes it with that publish, and says
	// whether it differs from the one the last publish took; undo puts the
	// record back, for a publish whose pages then fail to go live. A change
	// to the design alone moved no page, so publishing it moved nothing and
	// the site kept the old design: the screen said a design change is
	// served from the next publish, and there was no publish that served it.
	//
	// checked is what Digest said before the publish's checks ran. A design
	// that is no longer that one is refused rather than recorded: read again
	// once the checks had passed, a palette saved past the gate while they
	// ran was recorded as the one they passed, and went to readers.
	Published func(checked string) (changed bool, undo func(), err error)
	// Digest is the design as it stands, as a digest, taken before a
	// publish's checks run and handed to Published once they pass.
	Digest func() string
	// Waits is whether the design was changed since the last publish, so a
	// publish has something to put up although no page changed.
	Waits func() bool
}

// FontAdded is what AddFont wrote.
type FontAdded struct {
	// File is the name it is served under, at /fonts/.
	File string `json:"file"`
	// Family, Weight and Style are what the filename says, as the
	// stylesheet will declare them.
	Family string `json:"family"`
	Weight string `json:"weight"`
	Style  string `json:"style"`
	// From is what the upload was: truetype, opentype, woff or woff2.
	From string `json:"from"`
	// Replaced says a face already served under that name was overwritten,
	// which changes every page that names it without anybody naming it
	// again, so the record has to be able to say so.
	Replaced bool `json:"replaced,omitempty"`
	// NamedFromFace says the served name took its weight or style from the
	// face's own tables, because the file's name did not say them.
	NamedFromFace bool `json:"named_from_face,omitempty"`
	// WeightUnread says the face is served as every weight because its name
	// says none and its tables could not be read: a WOFF2, whose tables are
	// Brotli. That is right for a variable face and wrong for a static one,
	// and only the person adding it knows which.
	WeightUnread bool `json:"weight_unread,omitempty"`
}

func (s *Server) handleDesign(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// The same authority as editing a draft: the design is what every page is
	// rendered through, so changing it is a content change with a very wide
	// blast radius rather than a preference.
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	s.showDesign(w, r, p, nil)
}

// showDesign draws the Design screen. extra is laid over what the screen
// would show anyway, for a form that was refused and is given back as it
// was written (see handleDesignLayer); nil for an ordinary visit.
func (s *Server) showDesign(w http.ResponseWriter, r *http.Request, p principal, extra map[string]any) {
	data := map[string]any{
		"Title": "Design", "Principal": p, "Nav": "design",
		"Message": r.URL.Query().Get("m"),
		"Error":   r.URL.Query().Get("e"),
	}
	show := func() {
		for k, v := range extra {
			data[k] = v
		}
		s.render(w, r, "design.html", data)
	}
	if s.DesignSet == nil || s.DesignSet.Tokens == nil {
		data["Unavailable"] = "this server was started without a template " +
			"directory, so there is no design to show"
		show()
		return
	}

	overrides, err := s.DesignSet.Tokens()
	if err != nil {
		data["Unavailable"] = err.Error()
		show()
		return
	}
	th, problems := theme.New(overrides, s.siteFamilies())

	type item struct {
		Token string
		// Label is what it is called here, and More the rest of what it is.
		Label, More string
		// Typed and TypedDark are what somebody wrote that was refused.
		Typed, TypedDark string
		Wrong            bool
		Kind             string
		Summary          string
		Light            string
		Dark             string
		Overridden       bool
		IsColour         bool
		Stacks           []string
	}
	// Counted so each group can be a disclosure that says what is inside it.
	//
	// Eight token groups, a hundred and seven inputs, forty-seven forms, all
	// expanded — thirty-five kilobytes of controls on one screen. A group
	// opens itself when something in it has been changed from the theme's
	// default, because that is the part somebody came back to look at.
	type group struct {
		Name    string
		Label   string
		Items   []item
		Changed int
		// Open is a group somebody has work in.
		Open bool
	}
	var groups []group
	index := map[string]int{}
	for _, tok := range theme.Tokens() {
		if tok.Kind == theme.Choice {
			continue // chosen in the Look section, not typed into a table
		}
		light, setLight := th.Value(tok.Name, false)
		dark, setDark := th.Value(tok.Name, true)
		it := item{
			Token: tok.Name, Kind: string(tok.Kind), Summary: tok.Summary,
			Label: designLabel(tok.Name), More: designMore(tok.Summary),
			Light: light, Dark: dark,
			Overridden: setLight || setDark,
			IsColour:   tok.Kind == theme.Colour,
		}
		if tok.Kind == theme.FontStack {
			it.Stacks = append(theme.StackNames(), s.designFonts()...)
		}
		if q := r.URL.Query(); q.Get("t") == tok.Name && q.Get("e") != "" {
			it.Typed, it.TypedDark, it.Wrong = q.Get("light"), q.Get("dark"), true
		}
		i, seen := index[tok.Group]
		if !seen {
			groups = append(groups, group{
				Name: tok.Group, Label: designGroupLabel(tok.Group)})
			i = len(groups) - 1
			index[tok.Group] = i
		}
		groups[i].Items = append(groups[i].Items, it)
		if it.Overridden {
			groups[i].Changed++
		}
		groups[i].Open = groups[i].Open || it.Overridden || it.Wrong
	}

	var blocking, advisory []theme.Finding
	for _, f := range th.Check() {
		if f.Blocking {
			blocking = append(blocking, f)
		} else {
			advisory = append(advisory, f)
		}
	}

	var styles, motions, schemes, levels []lookChoice
	// Each choice is named once. Style, motion and colour scheme all had an
	// option called Expressive, and the default style was called Classic
	// while this admin is drawn in Material 3 Expressive, so the look a
	// person was looking at seemed to be a second option rather than the
	// one they had.
	styleLabels := map[string]string{"expressive": "Material 3 Expressive"}
	for _, st := range theme.Styles {
		label := styleLabels[st]
		if label == "" {
			label = strings.ToUpper(st[:1]) + st[1:]
		}
		styles = append(styles, lookChoice{Name: st, Label: label, Words: theme.StyleWords[st], On: th.Style() == st})
	}
	motionLabels := map[string]string{"subtle": "Subtle", "expressive": "Springy", "none": "None"}
	motionWords := map[string]string{"subtle": "Short, gentle transitions. The default.", "expressive": "Movement that overshoots a little and settles, as Material 3 Expressive's springs do.", "none": "Nothing moves."}
	for _, m := range theme.Motions {
		motions = append(motions, lookChoice{Name: m, Label: motionLabels[m], Words: motionWords[m], On: th.Motion() == m})
	}
	schemeLabels := map[string]string{"tonal": "Tonal", "vibrant": "Vibrant", "expressive": "Playful", "neutral": "Neutral", "monochrome": "Monochrome"}
	schemeWords := map[string]string{"tonal": "Calm. The one it starts with.", "vibrant": "Fuller colours, close to yours.",
		"expressive": "Yours with others beside it.", "neutral": "Only a little colour.", "monochrome": "Only greys."}
	for i, sc := range theme.Schemes {
		schemes = append(schemes, lookChoice{Name: sc, Label: schemeLabels[sc], Words: schemeWords[sc], On: i == 0})
	}
	levelWords := map[string]string{"standard": "Easy to read for most people. Publishing needs at least this.", "medium": "Stronger.", "high": "The strongest, for tired eyes and bright sun."}
	for i, l := range theme.ContrastLevels {
		levels = append(levels, lookChoice{Name: l, Label: strings.ToUpper(l[:1]) + l[1:], Words: levelWords[l], On: i == 0})
	}
	data["Styles"], data["Motions"], data["Schemes"], data["Levels"] = styles, motions, schemes, levels
	// The corner and the colour schemes the site is drawn in. "Schemes" is
	// already the palette generator's, so these are named for what they
	// choose.
	var corners, drawn []lookChoice
	for _, c := range theme.Corners {
		corners = append(corners, lookChoice{Name: c, Label: strings.ToUpper(c[:1]) + c[1:], Words: theme.CornerWords[c], On: th.Corner() == c})
	}
	drawnLabels := map[string]string{"both": "Both", "dark": "Dark only", "light": "Light only"}
	for _, sc := range theme.SchemeChoices {
		drawn = append(drawn, lookChoice{Name: sc, Label: drawnLabels[sc], Words: theme.SchemeWords[sc], On: th.Scheme() == sc})
	}
	data["Corners"], data["DrawnIn"] = corners, drawn
	// What a backdrop's veil leaves readable, which refuses only a page with a
	// backdrop, so it is said here beside the palette rather than counted
	// with the failures that refuse every page.
	var veil []theme.Finding
	for _, f := range th.CheckBackdrop() {
		if f.Blocking {
			veil = append(veil, f)
		}
	}
	data["Veil"] = veil
	s.designLayerData(data, th, p)
	type iconChoice struct {
		Name, Label string
		Preview     template.HTML
		On          bool
	}
	var iconChoices []iconChoice
	for _, st := range icons.Styles {
		var b strings.Builder
		for _, n := range []string{"bolt", "shield", "schedule", "favorite"} {
			b.WriteString(icons.SVG(n, st))
		}
		label := strings.ToUpper(st[:1]) + strings.ReplaceAll(st[1:], "-", ", ")
		if s.Desk != nil {
			label = plainIcons[st]
		}
		// Path data from the generated set only: see internal/icons.
		iconChoices = append(iconChoices, iconChoice{Name: st, Label: label,
			Preview: template.HTML(b.String()), On: th.IconStyle() == st})
	}
	data["IconChoices"] = iconChoices
	seed, _ := th.Value("primary", false)
	data["Seed"] = seed
	data["Groups"] = groups
	data["Blocking"] = blocking
	data["Advisory"] = advisory
	data["Problems"] = problems
	// What a browser shows somebody installing the site, what stops it,
	// and where they would open it to (public.Install).
	if s.SiteInstall != nil {
		data["Install"] = s.SiteInstall()
	}
	data["Dir"] = s.DesignSet.Dir
	data["Layouts"] = s.designLayouts()
	data["Fonts"] = s.designFonts()
	if s.DesignSet != nil && s.DesignSet.FontNotes != nil {
		data["FontNotes"] = s.DesignSet.FontNotes()
	}
	data["Starters"] = starter.All()
	var letters []lookChoice
	for _, l := range theme.Letters {
		letters = append(letters, lookChoice{Name: l, Label: capital(l), Words: theme.LettersWords[l], On: th.Letters() == l})
	}
	data["Letters"] = letters
	if s.Desk != nil {
		s.deskLook(data, overrides, th)
		// What was pressed a moment ago, and whether it is behind "More".
		pressed := r.URL.Query().Get("now")
		data["Pressed"], data["More"] = pressed, slices.Contains([]string{"scheme", "motion", "corner", "icons"}, pressed)
	}
	data["Own"] = s.DesignSet.OwnStylesheet != nil && s.DesignSet.OwnStylesheet()
	// The Install buttons likewise. An author was shown one for every
	// starter and each answered with a page saying the credential could not
	// do that, so the screen says who can, and lists the designs to ask for.
	data["CanInstall"] = s.DesignSet.InstallLayout != nil && s.allows(p, auth.ActPublish, "/")
	data["InstallNeedsPublish"] = s.DesignSet.InstallLayout != nil && !s.allows(p, auth.ActPublish, "/")
	// The typeface form only for somebody who may use it. An author was
	// shown it, chose a file, sent it, and was answered with a page saying
	// the credential could not do that; the screen now says who can before
	// anybody picks a file.
	data["CanAddFont"] = s.DesignSet.AddFont != nil && s.allows(p, auth.ActPublish, "/")
	data["FontNeedsPublish"] = s.DesignSet.AddFont != nil && !s.allows(p, auth.ActPublish, "/")
	show()
}

func (s *Server) designLayouts() []string {
	if s.DesignSet == nil || s.DesignSet.Layouts == nil {
		return nil
	}
	return s.DesignSet.Layouts()
}

// siteFamilies are the typefaces this site serves, as the theme checks them.
//
// Checked against none, a token naming the site's own font was reported as
// one it does not serve, and saving it from this screen was refused — while
// `quilzo theme set` accepted the same value, because the terminal passed
// the families and this did not.
func (s *Server) siteFamilies() []theme.Family {
	var out []theme.Family
	for _, name := range s.designFonts() {
		out = append(out, theme.Family{Name: name})
	}
	return out
}

func (s *Server) designFonts() []string {
	if s.DesignSet == nil || s.DesignSet.Fonts == nil {
		return nil
	}
	return s.DesignSet.Fonts()
}

// handleDesignSave changes one token, or resets it.
//
// One at a time, and refused when the result is unreadable. The refusal is the
// point: a colour picker that lets somebody set grey on grey and tells them at
// publish time has moved the discovery to the least convenient moment.
func (s *Server) handleDesignSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.DesignSet == nil || s.DesignSet.Save == nil {
		s.designRedirect(w, r, "", "the design is not writable in this build")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	overrides, err := s.DesignSet.Tokens()
	if err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	next := map[string]string{}
	for k, v := range overrides {
		next[k] = v
	}

	token := strings.TrimSpace(r.FormValue("token"))
	if _, known := theme.Lookup(baseToken(token)); !known {
		s.designRedirect(w, r, "", s.says("there is no "+token+" token", noSuchLook))
		return
	}
	if r.FormValue("reset") != "" {
		// Every key the token is set under, ".light" among them: a palette
		// generated here or by `theme generate` writes one per scheme, and a
		// reset that left that one behind said "back to the shipped value"
		// with the light scheme still wearing the generated colour.
		delete(next, token)
		delete(next, token+".light")
		delete(next, token+".dark")
		if err := s.wear(next, wornAs(token, "")); err != nil {
			s.designRedirect(w, r, "", err.Error())
			return
		}
		s.auditPub(p, "theme.unset", "/", map[string]string{"setting": token})
		s.designRedirect(w, r, "“"+designLabel(token)+"” is as it came", "")
		return
	}

	light := strings.TrimSpace(r.FormValue("light"))
	dark := strings.TrimSpace(r.FormValue("dark"))
	if light != "" {
		// Into the key that is in charge of the light scheme. A generated
		// palette holds "primary.light", which wins over "primary", so the
		// light value went into a key that reached no reader and the screen
		// said "primary saved".
		if _, perScheme := next[token+".light"]; perScheme {
			next[token+".light"] = light
		} else {
			next[token] = light
		}
	}
	if dark != "" {
		next[token+".dark"] = dark
	}

	th, problems := theme.New(next, s.siteFamilies())
	for _, pr := range problems {
		if pr.Blocking {
			s.designRefused(w, r, token, s.says(pr.Detail, noSuchLook))
			return
		}
	}
	// Only the pairs this token is part of. Refusing a change because a colour
	// somebody set last week is too low would make the screen unusable while
	// they fix it — and the whole palette is checked at publish anyway.
	for _, f := range th.Check() {
		if f.Blocking && f.Token == token {
			s.designRefused(w, r, token, s.says(f.Detail, hardToRead))
			return
		}
	}
	// A choice is part of no pair and can still break one: drawing a site in
	// light alone puts its light palette in front of every reader, and the
	// neon style's titles are a colour of their own. So a choice is refused
	// when it makes a pair fail that did not fail before it.
	if tok, _ := theme.Lookup(baseToken(token)); tok.Kind == theme.Choice {
		before, _ := theme.New(overrides, s.siteFamilies())
		had := map[string]bool{}
		for _, f := range before.Check() {
			if f.Blocking {
				had[f.Detail] = true
			}
		}
		for _, f := range th.Check() {
			if f.Blocking && !had[f.Detail] {
				s.designRefused(w, r, token, s.says(f.Detail, hardToRead))
				return
			}
		}
	}
	if err := s.wear(next, wornAs(token, light)); err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "theme.set", "/", map[string]string{"setting": token})
	if s.Desk != nil {
		s.worn(w, r, token, wornAs(token, light))
		return
	}
	s.designRedirect(w, r, "“"+designLabel(token)+"” is saved", "")
}

// handleDesignGenerate replaces the palette with one built from a colour,
// a scheme and a contrast level. Every colour it writes is chosen against
// the pairs the gate checks, so it cannot produce an unpublishable theme.
func (s *Server) handleDesignGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.DesignSet == nil || s.DesignSet.Save == nil {
		s.designRedirect(w, r, "", "the design is not writable in this build")
		return
	}
	seed := strings.TrimSpace(r.FormValue("seed"))
	generated, err := theme.GenerateWith(seed, theme.Options{Scheme: r.FormValue("scheme"), Contrast: r.FormValue("contrast")})
	if err != nil {
		s.designRedirect(w, r, "", s.says(err.Error(), noSuchLook))
		return
	}
	overrides, err := s.DesignSet.Tokens()
	if err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	next := map[string]string{}
	for k, v := range overrides {
		// The colours are replaced whole: a generated palette with last
		// month's hand-set link colour left in it is not the palette chosen.
		if tok, ok := theme.Lookup(baseToken(k)); ok && tok.Kind == theme.Colour {
			continue
		}
		next[k] = v
	}
	for k, v := range generated {
		// The veil over a backdrop comes with a palette whose words need a
		// stronger one than the shipped, and a stronger one the site chose
		// is kept, as `quilzo theme generate` keeps it.
		if k == "scrim-strength" {
			v = theme.StrongerVeil(overrides[k], v)
		}
		next[k] = v
	}
	th, problems := theme.New(next, s.siteFamilies())
	if theme.Blocks(problems) || theme.Blocks(th.Check()) {
		s.designRedirect(w, r, "", s.says("the generated palette did not pass the checks; nothing was changed",
			"No colours that are easy to read go with that one, so nothing was changed. Choose another."))
		return
	}
	if err := s.wear(next, colourSaid(seed)); err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	s.auditPub(p, "theme.generate", "/", map[string]string{"seed": seed, "scheme": r.FormValue("scheme"), "contrast": r.FormValue("contrast")})
	said := "A new palette from " + seed + " is in place"
	if _, veiled := generated["scrim-strength"]; veiled {
		said += ", with a veil of " + next["scrim-strength"] + " over a backdrop, as strong as the words on it need"
	}
	if s.Desk != nil {
		s.worn(w, r, "colour", colourSaid(seed))
		return
	}
	s.designRedirect(w, r, said, "")
}

// handleDesignInstall writes a starter's markup and its palette.
//
// The operation the browser was missing. Applying a starter used to write its
// sample content and nothing else, so the fields of a design arrived without the
// design — and there was no way to get the markup without a shell.
func (s *Server) handleDesignInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Publisher rather than author. Replacing the markup changes every page at
	// once, including pages this person may not edit, so it needs the authority
	// that covers the whole site rather than the one that covers a draft.
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	if s.DesignSet == nil || s.DesignSet.InstallLayout == nil {
		s.designRedirect(w, r, "", "this build cannot write template files")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("starter"))
	st, found := starter.Get(name)
	if !found {
		s.designRedirect(w, r, "", "there is no starter called "+name)
		return
	}
	written, err := s.DesignSet.InstallLayout(name)
	if err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	// template.use, as `quilzo template use` writes the same starter's
	// markup and palette. This wrote template.install, so a change of the
	// site's design made here was missed by whatever looked for the
	// command line's name.
	s.auditPub(p, "template.use", "/", map[string]string{
		"starter": st.Name, "layout": st.LayoutName(),
	})
	sort.Strings(written)
	s.designRedirect(w, r, "installed the "+st.Name+" design: "+
		strings.Join(written, ", ")+". A page renders through it with "+
		`"layout": "`+st.LayoutName()+`"`, "")
}

// handleDesignFont adds a typeface from a file somebody has.
//
// The route in for a customer whose foundry sent a TrueType or OpenType
// file, which there was none of: the screen said to put a .woff2 in a
// directory, and nothing here could make one.
//
// Publisher rather than author, as installing a layout is. It took the
// authority of setting a token, on the reasoning that a face nobody names
// changes no page; but a replaced face is already named, and an added one is
// named by a token an author may set. A face is the glyphs every page that
// names it is drawn with, and they are whatever its maker drew: one whose
// digits are drawn as other digits changes every price and telephone number
// at once. No gate reads a glyph, and a publisher reviewing an author's
// draft sees its words, not the shapes the next publish draws them in.
func (s *Server) handleDesignFont(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	if s.DesignSet == nil || s.DesignSet.AddFont == nil {
		s.designRedirect(w, r, "", "this build cannot add typefaces")
		return
	}
	// The form's own 2 MiB limit holds (limitBody): a face larger than that
	// cannot become one under the half megabyte a site serves.
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		s.designRedirect(w, r, "", fmt.Sprintf("that file could not be read: %v. "+
			"The most a typeface can be before it is made smaller is %d KiB", err,
			webfont.MaxSourceBytes>>10))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		s.designRedirect(w, r, "", "choose a .ttf, .otf, .woff or .woff2 file")
		return
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, webfont.MaxSourceBytes+1))
	if err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	added, err := s.DesignSet.AddFont(header.Filename, body,
		strings.TrimSpace(r.FormValue("name")), r.FormValue("replace") == "1")
	if err != nil {
		s.designRedirect(w, r, "", err.Error())
		return
	}
	detail := map[string]string{"file": added.File, "family": added.Family, "from": added.From}
	if added.Replaced {
		detail["replaced"] = "true"
	}
	s.auditPub(p, "theme.font.add", "/", detail)
	named := ""
	if added.NamedFromFace {
		// The served name is not the file's, so say where it came from
		// rather than leave somebody looking for a file they did not name.
		named = " The weight and style are the ones the face declares, because the file's name does not give them as a served name does (Family-700-italic); give a name under Served as to choose another."
	}
	if added.WeightUnread {
		// The one case the face could not be asked, so the screen says what
		// was assumed rather than let a static face claim every weight
		// unnoticed.
		named = " A .woff2's tables cannot be read here, so it is served as its name says: every weight from 100 to 900, which is right for a variable face. If it is one weight, give the file in " + s.DesignSet.Dir + "/fonts/ a name that says which, such as " + added.Family + "-400.woff2."
	}
	s.designRedirect(w, r, fmt.Sprintf("The typeface is served from this origin at "+
		"/fonts/%s: family %s, weight %s, %s.%s Choose %s for a font token below; the "+
		"site serves it from its next publish", added.File, added.Family,
		added.Weight, added.Style, named, added.Family), "")
}

func (s *Server) designRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/design"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

// designRefused goes back with what was typed, so that it is mended and not
// written again.
func (s *Server) designRefused(w http.ResponseWriter, r *http.Request, token, why string) {
	http.Redirect(w, r, "/design?"+url.Values{"e": {why}, "t": {token}, "light": {plaintext.Clip(r.FormValue("light"), 200, "")},
		"dark": {plaintext.Clip(r.FormValue("dark"), 200, "")}}.Encode(), http.StatusSeeOther)
}

// designLabel is a setting's name for people: the beginning of what it is.
// The name the stylesheet has for it stands beside it.
func designLabel(token string) string {
	tok, known := theme.Lookup(baseToken(token))
	if !known {
		return token
	}
	name, _ := cutSummary(tok.Summary)
	return strings.ToUpper(name[:1]) + name[1:]
}

func designMore(summary string) string {
	_, more := cutSummary(summary)
	return more
}

func cutSummary(s string) (name, more string) {
	at := strings.IndexAny(s, ":;,(")
	if at < 1 {
		return s, ""
	}
	name, more = strings.TrimSpace(s[:at]), s[at:]
	if s[at] != '(' {
		more = strings.TrimSpace(more[1:])
	}
	return name, more
}

// baseToken strips the scheme suffix, so "primary.dark" is looked up as
// "primary".
func baseToken(name string) string {
	if base, cut := strings.CutSuffix(name, ".dark"); cut {
		return base
	}
	if base, cut := strings.CutSuffix(name, ".light"); cut {
		return base
	}
	return name
}

// designGroupLabel names a token group in words.
//
// The headings on this screen were the group keys themselves — `surfaces`,
// `accents`, `gradient`, `breakpoints`, `lines`, `semantics`, `type`, `shape`.
// Three of those say what they hold and the rest need opening to find out,
// which is the opposite of what a summary is for.
//
// An unknown group keeps its own key rather than being guessed at, so a group
// added later reads as itself instead of as something else.
func designGroupLabel(key string) string {
	switch key {
	case "surfaces":
		return "Backgrounds and text"
	case "accents":
		return "Accent colours"
	case "semantics":
		return "Success, warning and error"
	case "gradient":
		return "Gradient"
	case "lines":
		return "Borders and rules"
	case "type":
		return "Typography"
	case "shape":
		return "Corners and spacing"
	case "breakpoints":
		return "Breakpoints"
	case "effects":
		return "Glow and backdrops"
	}
	return key
}

// handleSiteFont serves the site's own typefaces to the preview.
//
// The preview renders a page with the site's stylesheet, and that
// stylesheet names /fonts/FAMILY.woff2 — an address the published site
// answers and this server did not, so every preview fell back to a system
// face and showed a page in a typeface its readers never see. Looked up by
// name in the set the site loaded, as the published site does, so there is
// no path to traverse; and behind sign-in, like the preview that asks.
func (s *Server) handleSiteFont(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuth(w, r); !ok {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/fonts/")
	if s.DesignSet == nil || s.DesignSet.FontFile == nil || name == "" ||
		strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	body, found := s.DesignSet.FontFile(name)
	if !found && s.Desk != nil {
		// A look that is not worn yet is drawn in its own letters.
		b, err := webfont.Shelf(name)
		body, found = b, err == nil
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", webfont.ContentType(name))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(body)
}
