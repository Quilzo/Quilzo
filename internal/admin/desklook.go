// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

// plainLook is how the Look screen says what somebody can choose, where one
// person works: what they will see, and not how it is drawn.
var plainLook = map[string]map[string]string{
	"style": {
		"studio":     "Calm and large. The picture and the page are one.",
		"atelier":    "Like a printed book: fine letters, a tall picture, thin lines and much white.",
		"poster":     "One colour from edge to edge, and very large letters.",
		"signal":     "Dark, with light that comes from behind.",
		"expressive": "The one it starts with: big round shapes and strong letters.",
		"classic":    "Like the one it starts with, smaller and quieter.",
		"glass":      "As if you look through milk glass at soft colours.",
		"editorial":  "Like a newspaper: words first, thin lines and no boxes.",
		"bold":       "Heavy letters, square corners and thick lines.",
		"soft":       "Very round corners, much space and soft shadows.",
		"business":   "Small and quiet, with fine lines.",
		"neon":       "Letters and buttons that glow, cut corners and capital letters.",
	},
	"motion": {
		"subtle": "Short and gentle. The one it starts with.", "expressive": "Things swing a little before they stand still.",
		"none": "Nothing moves.",
	},
	"corner": {"round": "Round. Most styles have them.", "chamfer": "Cut off, as with scissors."},
	"scheme": {
		"both":  "Light or dark, as each visitor has set their telephone or computer.",
		"dark":  "Dark for everybody.",
		"light": "Light for everybody.",
	},
	"contrast": {"standard": "Easy to read for most people.", "medium": "Stronger.", "high": "The strongest, for tired eyes and bright sun."},
}

// plainCalled are the names that say how something is drawn, as what it is.
var plainCalled = map[string]map[string]string{
	"style":    {"expressive": "Lively"},
	"corner":   {"chamfer": "Cut"},
	"colours":  {"tonal": "Calm", "vibrant": "Strong", "neutral": "Pale", "monochrome": "Grey"},
	"contrast": {"standard": "Normal"},
}

// lookWords are a choice's name and words for who reads them.
func (s *Server) lookWords(what, choice, label, words string) (string, string) {
	if s.Desk == nil {
		return label, words
	}
	if l := plainCalled[what][choice]; l != "" {
		label = l
	}
	if w := plainLook[what][choice]; w != "" {
		words = w
	}
	return label, words
}

// Why something was not taken on the Look screen.
const (
	noSuchLook = "That could not be used. Choose one of those on the screen."
	hardToRead = "With that, some words would be hard to read, so it was not changed. Choose another, or choose your colour again first."
)
