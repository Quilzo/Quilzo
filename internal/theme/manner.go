// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/dtcg"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Manner is what a style sheet says about how a site looks: its colours,
// its kind of letters and how round it is. It is read from a design somebody
// brings, so that theirs is followed rather than guessed at. Nothing of the
// sheet itself is kept or served.
type Manner struct {
	// Colours are the ones it uses most, as #rrggbb, most used first.
	Colours []string
	// Main is the one that marks things: the most used that is a colour and
	// not a grey; empty when it has none.
	Main string
	// Display and Body are the families its headings and its text are set in,
	// as it names them.
	Display, Body string
	// Radius is the corner it uses most.
	Radius string
	// Dark says its page is dark.
	Dark bool
}

// MaxManner is how much of a style sheet is read.
const MaxManner = 2 << 20

var (
	reMannerRule  = lazyre.New(`(?s)([^{}]*)\{([^{}]*)\}`)
	reMannerVar   = lazyre.New(`(?i)(--[\w-]+)\s*:\s*([^;}]+)`)
	reMannerUse   = lazyre.New(`(?i)var\(\s*(--[\w-]+)\s*(?:,[^()]*)?\)`)
	reMannerHex   = lazyre.New(`(?i)#([0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{3,4})\b`)
	reMannerRGB   = lazyre.New(`(?i)\brgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)`)
	reMannerHSL   = lazyre.New(`(?i)\bhsla?\(\s*([\d.]+)(?:deg)?[\s,]+([\d.]+)%[\s,]+([\d.]+)%`)
	reMannerRound = lazyre.New(`^(\d+(?:\.\d+)?)(px|rem|em)$`)
	reMannerRoot  = lazyre.New(`(?i)(?:^|[\s,}])(?:html|body|:root)(?:$|[\s,.:\[])`)
	reMannerHead  = lazyre.New(`(?i)(?:^|[\s,>])h[12](?:$|[\s,.:\[>])|headline|display|hero[\w-]*title`)
)

// ReadManner reads a style sheet. What it cannot make out it leaves empty.
func ReadManner(css string) Manner {
	css, bad := stripComments(plaintext.Clip(css, MaxManner, ""))
	if bad != "" {
		return Manner{}
	}
	vars := map[string]string{}
	for _, m := range reMannerVar.FindAllStringSubmatch(css, -1) {
		if _, have := vars[m[1]]; !have {
			vars[m[1]] = strings.TrimSpace(m[2])
		}
	}
	settle := func(v string) string {
		for range 4 {
			next := reMannerUse.ReplaceAllStringFunc(v, func(use string) string {
				return vars[reMannerUse.FindStringSubmatch(use)[1]]
			})
			if next == v || len(next) > 4096 {
				break
			}
			v = next
		}
		return v
	}
	var m Manner
	uses, rounds := map[string]int{}, map[string]int{}
	for _, r := range reMannerRule.FindAllStringSubmatch(css, -1) {
		sel := r[1]
		root, head := reMannerRoot.MatchString(sel), reMannerHead.MatchString(sel)
		for decl := range strings.SplitSeq(r[2], ";") {
			prop, v, ok := strings.Cut(decl, ":")
			if !ok {
				continue
			}
			prop, v = strings.ToLower(strings.TrimSpace(prop)), strings.TrimSpace(settle(v))
			if strings.HasPrefix(prop, "--") {
				continue // counted where it is used
			}
			for _, c := range coloursIn(v) {
				uses[c]++
			}
			switch {
			case prop == "border-radius":
				if reMannerRound.MatchString(v) {
					rounds[v]++
				}
			case prop == "font-family" || prop == "font":
				if f := firstFamily(prop, v); f != "" {
					if head && m.Display == "" {
						m.Display = f
					} else if root {
						m.Body = f
					}
				}
			case root && (prop == "background" || prop == "background-color"):
				if c := coloursIn(v); len(c) > 0 {
					l, ok := luminance(c[0])
					m.Dark = ok && l < 0.18
				}
			}
		}
	}
	if r := byUse(rounds); len(r) > 0 {
		m.Radius = r[0]
	}
	m.settle(uses)
	return m
}

// TokenManner reads a file of design tokens. Which token is which is guessed
// from its name, which import.go refuses to do and is right to: there the
// guess would become the site's values. Here it is where a design starts
// from, and a person sees what comes of it.
func TokenManner(f *dtcg.File) Manner {
	var m Manner
	uses := map[string]int{}
	named := func(path string, words ...string) bool {
		path = strings.ToLower(path)
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(path, w) })
	}
	for _, t := range f.Tokens() {
		v := ""
		switch x := t.Value.(type) {
		case string:
			v = x
		case float64:
			v = strconv.FormatFloat(x, 'f', -1, 64)
		case []any:
			if len(x) > 0 {
				v, _ = x[0].(string)
			}
		case map[string]any:
			if n, ok := x["value"].(float64); ok {
				unit, _ := x["unit"].(string)
				v = strconv.FormatFloat(n, 'f', -1, 64) + unit
			} else if hex, ok := x["hex"].(string); ok {
				v = hex
			}
		}
		for _, c := range coloursIn(v) {
			uses[c]++
			if _, s, l, ok := toHSL(c); ok && s >= 0.25 && l > 0.12 && l < 0.88 && m.Main == "" &&
				named(t.Path, "primary", "brand", "accent") && !named(t.Path, "on-", "text", "contrast") {
				m.Main = c
			}
			if l, ok := luminance(c); ok && named(t.Path, "background", "surface", "canvas") && !named(t.Path, "dark", "inverse", "on-") {
				m.Dark = l < 0.18
			}
		}
		switch {
		case t.Type == "fontFamily" || named(t.Path, "font-family", "fontfamily"):
			if f := firstFamily("font-family", v); f != "" {
				if m.Display == "" && named(t.Path, "display", "heading", "headline", "title") {
					m.Display = f
				} else if m.Body == "" {
					m.Body = f
				}
			}
		case named(t.Path, "radius", "radii", "corner") && m.Radius == "" && reMannerRound.MatchString(v):
			m.Radius = v
		}
	}
	m.settle(uses)
	return m
}

// settle works out what is most used.
func (m *Manner) settle(uses map[string]int) {
	m.Colours = byUse(uses)
	for _, c := range m.Colours {
		if m.Main != "" {
			break
		}
		if _, s, l, ok := toHSL(c); ok && s >= 0.25 && l > 0.12 && l < 0.88 {
			m.Main = c
		}
	}
	if len(m.Colours) > 8 {
		m.Colours = m.Colours[:8]
	}
	if m.Display == "" {
		m.Display = m.Body
	}
}

// byUse is the keys of a count, the most counted first.
func byUse(n map[string]int) []string {
	out := make([]string, 0, len(n))
	for k := range n {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), cmp.Compare(a, b)) })
	return out
}

// coloursIn is every colour a value writes out, as #rrggbb.
func coloursIn(v string) (out []string) {
	for _, m := range reMannerHex.FindAllStringSubmatch(v, -1) {
		h := strings.ToLower(m[1])
		if len(h) < 6 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		out = append(out, "#"+h[:6])
	}
	num := func(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }
	for _, m := range reMannerRGB.FindAllStringSubmatch(v, -1) {
		out = append(out, fmt.Sprintf("#%02x%02x%02x", byteOf(num(m[1])/255), byteOf(num(m[2])/255), byteOf(num(m[3])/255)))
	}
	for _, m := range reMannerHSL.FindAllStringSubmatch(v, -1) {
		out = append(out, fromHSL(num(m[1]), num(m[2])/100, num(m[3])/100))
	}
	return out
}

func byteOf(f float64) int { return int(math.Round(255 * min(max(f, 0), 1))) }

// firstFamily is the first family a value names that is one: not a word for
// whatever the device has.
func firstFamily(prop, v string) string {
	if prop == "font" {
		// "700 16px/1.5 Family, serif": the families follow the size.
		i := strings.IndexAny(v, "0123456789")
		for ; i >= 0 && i < len(v) && v[i] != '"' && v[i] != '\''; i++ {
			if v[i] == ' ' && i+1 < len(v) && (v[i+1] == '"' || v[i+1] == '\'' || v[i+1] >= 'A' && v[i+1] <= 'Z') {
				break
			}
		}
		if i < 0 || i >= len(v) {
			return ""
		}
		v = v[i:]
	}
	for f := range strings.SplitSeq(v, ",") {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		low := strings.ToLower(f)
		if f == "" || len(f) > 60 || strings.ContainsAny(f, "(){}<>;\n") || strings.HasPrefix(low, "-apple") ||
			slices.Contains([]string{"inherit", "initial", "unset", "system-ui", "sans-serif", "serif", "monospace", "ui-sans-serif", "ui-serif", "blinkmacsystemfont"}, low) {
			continue
		}
		return f
	}
	return ""
}

// NearestFace is the typeface that comes with the program closest in kind to
// a named one, for a site that has not brought the font itself.
func NearestFace(family string) string {
	low := strings.ToLower(family)
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(low, w) })
	}
	switch {
	case low == "":
		return ""
	case has("mono", "code", "courier", "consol"):
		return "quilzo-mono"
	case has("condensed", "narrow", "grotesk", "grotesque", "oswald", "anton", "bebas", "barlow", "archivo", "compressed", "druk", "impact"):
		return "quilzo-display"
	case has("sans", "gothic"):
		return "flex"
	case has("serif", "times", "georgia", "garamond", "lora", "playfair", "caslon", "baskerville", "merriweather", "tiempos", "canela", "fraunces", "newsreader", "cormorant", "didot", "bodoni", "charter", "palatino", "crimson", "spectral", "freight", "book"):
		return "quilzo-serif"
	case has("plex"):
		return "quilzo-sans"
	}
	return "flex"
}

// Tokens is the manner as a look's own values, for a design followed without
// a model: the letters nearest in kind, and its corners. Its colour is kept
// apart (Main), since a palette is made from one.
func (m Manner) Tokens() map[string]string {
	out := map[string]string{}
	if f := NearestFace(m.Display); f != "" {
		out["font-display"] = f
	}
	if f := NearestFace(m.Body); f != "" {
		out["font-body"] = f
	}
	if p := reMannerRound.FindStringSubmatch(m.Radius); p != nil {
		if n, err := strconv.ParseFloat(p[1], 64); err == nil {
			if p[2] != "px" {
				n *= 16
			}
			out["radius"] = strconv.Itoa(int(min(n, 32))) + "px"
		}
	}
	return out
}

// Empty reports whether nothing was made out.
func (m Manner) Empty() bool {
	return len(m.Colours) == 0 && m.Display == "" && m.Body == "" && m.Radius == ""
}

// Words is the manner as a model is told it. Everything in it was read by
// this program and written by it: names of families are the only words of the
// sheet's own, and hold no more than a name can.
func (m Manner) Words() string {
	var b strings.Builder
	if len(m.Colours) > 0 {
		b.WriteString("Colours, most used first: " + strings.Join(m.Colours, ", ") + ".")
		if m.Main != "" {
			b.WriteString(" The one that marks things looks to be " + m.Main + ".")
		}
		b.WriteString("\n")
	}
	if m.Display != "" {
		fmt.Fprintf(&b, "Headings are set in %q, nearest here: %s.\n", m.Display, NearestFace(m.Display))
	}
	if m.Body != "" {
		fmt.Fprintf(&b, "Text is set in %q, nearest here: %s.\n", m.Body, NearestFace(m.Body))
	}
	if m.Radius != "" {
		b.WriteString("Corners are mostly " + m.Radius + ".\n")
	}
	if m.Dark {
		b.WriteString("Its page is dark.\n")
	}
	return b.String()
}
