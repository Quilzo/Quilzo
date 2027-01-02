// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/theme"
)

// How one person's web app looks (assets/deskdesign.html): a row of colours,
// three strengths of letters, and their own first page in each look. One press
// wears it, and one press takes it back. What is for somebody who draws for a
// living is behind "More".

// lookSays is each look in words a child knows: how it feels, since the
// picture shows what it is.
var lookSays = map[string]string{
	"studio":     "Calm and roomy, with one big picture.",
	"atelier":    "Like a fine printed book, with a lot of white.",
	"poster":     "One strong colour and huge letters, like a poster on a wall.",
	"signal":     "Dark, with a light behind it, like a screen at night.",
	"expressive": "Cheerful, with big round shapes.",
	"classic":    "Quiet and tidy. Nothing shouts.",
	"glass":      "Light and see-through, like frosted glass.",
	"editorial":  "Like a newspaper: words first, and fine lines between them.",
	"bold":       "Loud: thick letters, square corners and hard shadows.",
	"soft":       "Gentle and round, like a cushion.",
	"business":   "Small, neat and serious. A lot fits on a page.",
	"neon":       "On a dark screen its letters glow, like a sign at night.",
}

// firstLooks are shown at once, and the rest one press further: twelve at a
// time is more than anybody compares.
var firstLooks = []string{"studio", "atelier", "poster", "signal", "expressive", "soft"}

// lookChoice is one of several ways something can look.
type lookChoice struct {
	Name, Label, Words string
	On                 bool
}

// lookColour is one colour to choose: what it is asked for by, and what the
// pages are then drawn in.
type lookColour struct {
	Name, Seed, Shown string
	On                bool
}

// deskColours is the row of them, as a box of paints has them.
var deskColours = []lookColour{{Name: "Red", Seed: "#c62828"}, {Name: "Orange", Seed: "#d9560b"}, {Name: "Gold", Seed: "#a87900"},
	{Name: "Green", Seed: "#2e7d32"}, {Name: "Sea green", Seed: "#00796b"}, {Name: "Sky blue", Seed: "#0277bd"}, {Name: "Blue", Seed: "#2f4fe0"},
	{Name: "Violet", Seed: "#6a35c9"}, {Name: "Pink", Seed: "#c2185b"}, {Name: "Brown", Seed: "#795548"}, {Name: "Grey", Seed: "#5f6368"}}

// paletteOf is what the pages are drawn in for a colour, worked out once.
var paletteOf = func() func(seed string) map[string]string {
	var made sync.Map
	return func(seed string) map[string]string {
		if p, ok := made.Load(seed); ok {
			return p.(map[string]string)
		}
		p, err := theme.Generate(seed)
		if err != nil {
			return nil
		}
		made.Store(seed, p)
		return p
	}
}()

// lookLetters is how strong the letters can be, the thinnest first.
var lookLetters = []lookChoice{{Name: "thin", Label: "Thin"}, {Name: "normal", Label: "Normal"}, {Name: "thick", Label: "Thick"}}

// plainChoices are the words for what is behind "More": the names a designer
// has for these say nothing to anybody else.
var plainChoices = map[string]map[string]lookChoice{
	"Schemes": {
		"tonal":      {Label: "Some", Words: "Calm. The row of colours above uses this."},
		"vibrant":    {Label: "A lot", Words: "Full and strong, close to your colour."},
		"expressive": {Label: "Several", Words: "Yours, with others beside it."},
		"neutral":    {Label: "Only a little", Words: "Nearly grey, with a touch of yours."},
		"monochrome": {Label: "None", Words: "Black, white and grey."},
	},
	"Levels": {
		"standard": {Label: "Clear", Words: "Easy to read for most people."},
		"medium":   {Label: "Clearer", Words: "For small letters and old screens."},
		"high":     {Label: "As clear as can be", Words: "For tired eyes and bright sun."},
	},
	"DrawnIn": {
		"both":  {Label: "Both", Words: "Dark for people who have their computer or telephone dark, and light for the others."},
		"light": {Label: "Always light", Words: "For everybody."},
		"dark":  {Label: "Always dark", Words: "For everybody."},
	},
	"Motions": {
		"subtle":     {Label: "A little", Words: "Things come in softly."},
		"expressive": {Label: "More", Words: "Things bounce a little before they rest."},
		"none":       {Label: "Nothing", Words: "The page stands still."},
	},
	"Corners": {
		"round":   {Label: "Round", Words: "Soft corners on pictures and buttons."},
		"chamfer": {Label: "Cut", Words: "As if cut off with scissors."},
	},
}

// plainIcons are the drawings by how they look.
var plainIcons = map[string]string{"rounded": "Round lines", "outlined": "Fine lines", "sharp": "Sharp lines",
	"rounded-filled": "Round and full", "outlined-filled": "Full", "sharp-filled": "Sharp and full"}

// deskLook is what the screen shows besides what the designer's has.
func (s *Server) deskLook(data map[string]any, tokens map[string]string, th *theme.Theme) {
	var first, rest []lookChoice
	for _, name := range append(slices.Clone(firstLooks), theme.Styles...) {
		if slices.ContainsFunc(append(slices.Clone(first), rest...), func(c lookChoice) bool { return c.Name == name }) {
			continue
		}
		card := lookChoice{Name: name, Label: capital(name), Words: lookSays[name], On: th.Style() == name}
		if card.On || slices.Contains(firstLooks, name) {
			first = append(first, card)
		} else {
			rest = append(rest, card)
		}
	}
	data["Looks"], data["MoreLooks"] = first, rest

	colours := slices.Clone(deskColours)
	for i := range colours {
		p := paletteOf(colours[i].Seed)
		colours[i].Shown = cmp.Or(p["primary.light"], p["primary"], colours[i].Seed)
		colours[i].On = sameColours(tokens, p)
	}
	if own := s.ownColour(tokens); own.Seed != "" {
		colours = append([]lookColour{own}, colours...)
	}
	data["Colours"] = colours

	letters := slices.Clone(lookLetters)
	for i := range letters {
		letters[i].On = th.Letters() == letters[i].Name
	}
	data["Letters"] = letters
	for list, words := range plainChoices {
		given, _ := data[list].([]lookChoice)
		for i, c := range given {
			given[i].Label, given[i].Words = words[c.Name].Label, words[c.Name].Words
		}
	}
	data["Draft"], data["FirstPage"] = s.firstPage()
	if last, ok := s.lastLook(); ok {
		data["Undo"] = last.What
	}
}

// ownColour is the colour that is not one of the row: the one the web app
// began with, or one somebody mixed. It stays in the row after another is
// pressed, so that it is one press back to it and not six times Undo.
func (s *Server) ownColour(tokens map[string]string) lookColour {
	var steps []LookStep
	if s.DesignSet != nil && s.DesignSet.Steps != nil {
		steps, _ = s.DesignSet.Steps()
	}
	for look, i := tokens, len(steps); ; look = steps[i].Was {
		if !slices.ContainsFunc(deskColours, func(c lookColour) bool { return sameColours(look, paletteOf(c.Seed)) }) {
			th, _ := theme.New(look, nil)
			shown, _ := th.Value("primary", false)
			return lookColour{Name: "Yours", Seed: seedOf(look, shown), Shown: shown, On: i == len(steps)}
		}
		// What was worn before this web app was made is not its own.
		if i--; i < 0 || !maps.Equal(steps[i].Now, look) {
			return lookColour{}
		}
	}
}

// seedOf is the colour a look was made from: that of the beginning it has the
// colours of, and otherwise the one it shows.
func seedOf(look map[string]string, shown string) string {
	for _, k := range feature.SiteKinds() {
		if sameColours(look, paletteOf(k.Colour)) {
			return k.Colour
		}
	}
	return shown
}

func sameColours(tokens, palette map[string]string) bool {
	for k, v := range palette {
		if k != "scrim-strength" && tokens[k] != v {
			return false
		}
	}
	return len(palette) > 0
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// Why something was not taken on the Look screen.
const (
	noSuchLook = "That could not be used. Choose one of those on the screen."
	hardToRead = "With that, some words would be hard to read, so it was not changed. Choose another, or choose your colour again first."
)

// lookAsked is the look a picture is asked for in, for the address of its
// stylesheet, and "" for the one that is worn.
func lookAsked(r *http.Request) string {
	if look := r.URL.Query().Get("look"); slices.Contains(theme.Styles, look) {
		return "&look=" + look
	}
	return ""
}

// stylesheetFor is the site's stylesheet, in the look a picture asks for.
func (s *Server) stylesheetFor(r *http.Request) (string, error) {
	look := r.URL.Query().Get("look")
	if s.Desk == nil || lookAsked(r) == "" || s.DesignSet == nil || s.DesignSet.In == nil {
		return s.siteStylesheet(), nil
	}
	tokens, err := s.DesignSet.Tokens()
	if err != nil {
		return "", err
	}
	next := maps.Clone(tokens)
	if next == nil {
		next = map[string]string{}
	}
	next["style"] = look
	css, _, err := s.DesignSet.In(next)
	return css, err
}

// LookStep is one change of how it looks, to take back.
type LookStep struct {
	// What is the change as it is called, and When it was made.
	What string    `json:"what"`
	When time.Time `json:"when"`
	// Was and Now are the whole look before and after it.
	Was map[string]string `json:"was"`
	Now map[string]string `json:"now"`
}

// maxLookSteps is how many are kept: somebody who tries every look and every
// colour twice can still go back to where they began.
const maxLookSteps = 60

// wear saves how it looks, and keeps what it was for Undo.
func (s *Server) wear(next map[string]string, what string) error {
	if s.Desk == nil || s.DesignSet.SaveSteps == nil {
		return s.DesignSet.Save(next)
	}
	was, err := s.DesignSet.Tokens()
	if err != nil || maps.Equal(was, next) {
		return err
	}
	if err := s.DesignSet.Save(next); err != nil {
		return err
	}
	steps, err := s.DesignSet.Steps()
	if err != nil {
		steps = nil // what cannot be read cannot be taken back, and this can
	}
	steps = append(steps, LookStep{What: what, When: time.Now(), Was: was, Now: next})
	return s.DesignSet.SaveSteps(steps[max(0, len(steps)-maxLookSteps):])
}

// lastLook is the change of look that Undo takes back, when it is the last
// thing that was done to the look.
func (s *Server) lastLook() (LookStep, bool) {
	if s.Desk == nil || s.DesignSet == nil || s.DesignSet.Steps == nil || s.DesignSet.Tokens == nil {
		return LookStep{}, false
	}
	steps, err := s.DesignSet.Steps()
	if err != nil || len(steps) == 0 {
		return LookStep{}, false
	}
	now, err := s.DesignSet.Tokens()
	last := steps[len(steps)-1]
	return last, err == nil && maps.Equal(now, last.Now)
}

// undoLook takes the last change of look back, and says which it was.
func (s *Server) undoLook(p principal) (string, error) {
	last, ok := s.lastLook()
	if !ok {
		return "", errors.New("There is no change of the look to take back.")
	}
	if err := s.DesignSet.Save(last.Was); err != nil {
		return "", err
	}
	steps, err := s.DesignSet.Steps()
	if err != nil {
		return "", err
	}
	s.auditPub(p, "theme.undo", "/", map[string]string{"setting": last.What})
	return last.What, s.DesignSet.SaveSteps(steps[:len(steps)-1])
}

// handleDesignUndo is the button of that name.
func (s *Server) handleDesignUndo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if _, ok := s.lastLook(); !ok {
		s.designRedirect(w, r, "", "There is no change of the look to take back.")
		return
	}
	what, err := s.undoLook(p)
	if err != nil {
		s.designRedirect(w, r, "", plainOr(err, "That could not be taken back. Do it once more."))
		return
	}
	s.designRedirect(w, r, "Taken back: "+what+".", "")
}

// worn goes back to the screen and says what the web app has now. What was
// pressed, which is the one that is worn in its group, has the focus again, so
// that somebody on the keyboard goes on from there.
func (s *Server) worn(w http.ResponseWriter, r *http.Request, group, what string) {
	http.Redirect(w, r, "/design?"+url.Values{"m": {"Your web app has " + what + " now."}, "now": {group}}.Encode(), http.StatusSeeOther)
}

// wornSaid is what a web app has after a press, where that is not a name.
var wornSaid = map[string]map[string]string{
	"letters": {"thin": "thin letters", "normal": "normal letters", "thick": "thick letters"},
	"scheme":  {"both": "a light and a dark side", "light": "only a light side", "dark": "only a dark side"},
	"motion":  {"subtle": "a little movement", "expressive": "more movement", "none": "no movement"},
	"corner":  {"round": "round corners", "chamfer": "cut corners"},
}

// wornAs is a change of look as somebody would say it.
func wornAs(token, value string) string {
	if said := wornSaid[token][value]; said != "" {
		return said
	}
	switch token {
	case "style":
		return "the look " + capital(value)
	case "icons":
		return "the drawings “" + cmp.Or(plainIcons[value], value) + "”"
	}
	return strings.ToLower(designLabel(token))
}

// colourSaid is a colour by its name in the row.
func colourSaid(seed string) string {
	for _, c := range deskColours {
		if strings.EqualFold(c.Seed, seed) {
			return "the colour " + strings.ToLower(c.Name)
		}
	}
	return "your own colour"
}

// firstPage is whether there is a first page to show, and when the draft is
// another one, so that a picture of it is asked for again.
func (s *Server) firstPage() (ref string, ok bool) {
	ref = s.Store.GetRef(site.RefDraft)
	if ref == "" {
		return "", false
	}
	ids, err := site.PageIDsAt(s.Store, ref)
	return shortHash(ref), err == nil && ids["index"] != ""
}
