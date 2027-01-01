// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pricelist

import (
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Coins are what people write beside a price, in front of it or after it.
const Coins = `[€$£¥₹₨₱₩₪₺₴₦]|(?:eur|euros?|usd|dollars?|gbp|pounds?|pence|chf|francs?|sek|nok|dkk|kr|npr|inr|rs|rupees?|aud|cad|nzd|zł|pln|kč|czk|ft|huf|lei|ron)\b\.?`

// Number is a price in figures: 5, 4.50, 4,50, 1,200.00 or 3.-.
const Number = `\d{1,3}(?:[ ,.']\d{3})+(?:[.,]\d{1,2})?|\d+(?:[.,]\d{1,2})?(?:\.-|,-)?`

var (
	// rePriced is a line that ends with a price, and what stands between its
	// name and it.
	rePriced = lazyre.New(`(?i)^(.*?)[\s.…:;,|=–—-]*((?:(?:` + Coins + `)\s*)?(?:` + Number + `)(?:\s*(?:` + Coins + `))?(?:\s*(?:/|per|each|a|an)\s*[\p{L}.]{1,12}|\s*each)?)$`)
	// reBullet is what stands before a line of a list somebody typed.
	reBullet = lazyre.New(`^\s*(?:[-*•·–—]|\d{1,3}[.)])\s+`)
)

// Read is the lines in a text somebody pasted: a table from another program, a
// menu from a letter, or a list they typed. A line with no price is a name, and
// the price is left for them to write.
func Read(text string) []Line {
	var out []Line
	for _, row := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(text), "\n") {
		if n, ok := One(row); ok && len(out) < Most {
			out = append(out, n)
		}
	}
	return out
}

// One is what one line of such a text says.
func One(row string) (Line, bool) {
	if strings.TrimSpace(row) == "" {
		return Line{}, false
	}
	if boxes := strings.Split(row, "\t"); len(boxes) > 1 {
		// From a table: the name first, and the price in the last box that has
		// anything in it.
		n := Line{At: -1, Name: strings.TrimSpace(boxes[0])}
		for _, b := range boxes[1:] {
			if b = strings.TrimSpace(b); b != "" {
				n.Price = b
			}
		}
		return n, n.Name != "" || n.Price != ""
	}
	row = strings.TrimSpace(reBullet.ReplaceAllString(row, ""))
	if m := rePriced.FindStringSubmatch(row); m != nil && strings.TrimSpace(m[1]) != "" {
		return Line{At: -1, Name: tidy(m[1]), Price: strings.TrimSpace(m[2])}, true
	}
	return Line{At: -1, Name: tidy(row)}, tidy(row) != ""
}

func tidy(name string) string {
	return strings.TrimSpace(strings.Trim(strings.Join(strings.Fields(name), " "), ".,:;|=–—- "))
}
