// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import "slices"

// Letters is how strong the letters of a site are: as its style draws them,
// thinner, or thicker. Somebody who finds a style beautiful and its headings
// too loud, or too thin to read, changes that and keeps the style.
var Letters = []string{"normal", "thin", "thick"}

// LettersWords says what each does.
var LettersWords = map[string]string{
	"normal": "As the style draws them. The default.",
	"thin":   "Headings in thin letters.",
	"thick":  "Headings in thick letters, and the text a little stronger.",
}

// lettersCSS comes after every style's own rules. Only the weight is said, so
// a style's sizes, faces and colours stay.
var lettersCSS = map[string]string{
	"thin": `
/* letters: thin */
h1, h2, h3, h4, .hero h1, .hero h2, .section-head h2, .brand, blockquote.pull p { font-weight: 400; }
`,
	"thick": `
/* letters: thick */
body { font-weight: 500; }
h1, h2, h3, h4, .hero h1, .hero h2, .section-head h2, .brand, .btn, blockquote.pull p { font-weight: 800; }
`,
}

// Letters is how strong this theme's are.
func (t *Theme) Letters() string {
	if t != nil {
		if v, ok := t.light["letters"]; ok && slices.Contains(Letters, v) {
			return v
		}
	}
	return Letters[0]
}

// LettersCSS is the rules for it, "" for a site that chose nothing.
func (t *Theme) LettersCSS() string { return lettersCSS[t.Letters()] }
