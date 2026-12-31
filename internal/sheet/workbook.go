// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package sheet

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/xlsx"
)

// An Excel workbook, which Google Sheets and Numbers save as well
// (internal/xlsx). Its first sheet a person sees is read, by its cells'
// values: a formula is what it last came to, and a date is a date and never
// a number to guess the order of.

// IsWorkbook reports whether a file is an Excel workbook, by its bytes.
func IsWorkbook(body []byte) bool { return bytes.HasPrefix(body, []byte("PK\x03\x04")) }

// workbookLimits bound what a workbook may open out to: a sheet is held
// whole, and a small file may say a great deal.
var workbookLimits = xlsx.Limits{File: MaxBytes, Rows: MaxRows + 1000, Total: 192 << 20, Cells: 1_000_000}

func workbook(body []byte) (*grid, error) {
	wb, err := xlsx.Read(body, workbookLimits)
	if err != nil {
		return nil, fmt.Errorf("it cannot be read as an Excel workbook: %w", err)
	}
	var sh *xlsx.Sheet
	others := 0
	for _, s := range wb.Sheets {
		switch {
		case s.State != "visible":
		case sh == nil:
			sh = s
		case len(s.Rows) > 0:
			others++
		}
	}
	if sh == nil {
		return nil, errors.New("it has no sheet that is not hidden")
	}
	g := &grid{}
	if others > 0 {
		g.notes = append(g.notes, fmt.Sprintf("only its first sheet, %q, is read", sh.Name))
	}
	hidden, unsaid, wrong := 0, 0, 0
	shapes := map[string]shape{}
	for _, r := range sh.Rows {
		rec := []string{}
		for _, c := range r.Cells {
			text := cellText(c, shapes)
			if strings.TrimSpace(text) == "" {
				if c.Formula != "" {
					unsaid++
				}
				continue
			}
			if c.Kind == xlsx.Error {
				wrong++
			}
			if c.Col > MaxColumns {
				return nil, fmt.Errorf("row %d has something in column %d, and at most %d are read", r.N, c.Col, MaxColumns)
			}
			for len(rec) < c.Col {
				rec = append(rec, "")
			}
			rec[c.Col-1] = text
		}
		if len(rec) == 0 {
			continue
		}
		if g.header == nil {
			g.header = rec
			continue
		}
		if len(g.rows) == MaxRows {
			return nil, fmt.Errorf("it has more than %d rows: bring it in parts", MaxRows)
		}
		if r.Hidden {
			hidden++
		}
		g.rows = append(g.rows, rec)
		g.lines = append(g.lines, r.N)
	}
	if g.header == nil {
		return nil, errors.New("it is empty")
	}
	if unsaid > 0 {
		g.notes = append(g.notes, fmt.Sprintf("%d of its formulas have no answer in the file, and are read as empty: "+
			"open it where it was made, save it, and send it again", unsaid))
	}
	if wrong > 0 {
		g.notes = append(g.notes, fmt.Sprintf("%d of its cells show an error, such as #REF!, and are read as that", wrong))
	}
	if hidden > 0 {
		g.notes = append(g.notes, fmt.Sprintf("%d of its rows are hidden in the workbook, and are read with the rest", hidden))
	}
	return g, nil
}

// cellText is a cell as a CSV of the sheet would hold it.
func cellText(c xlsx.Cell, shapes map[string]shape) string {
	switch {
	case c.Kind == xlsx.Date && c.Date.Year() < 1901:
		return c.Date.Format("15:04") // a time of day, which Excel counts from 1900
	case c.Kind == xlsx.Date && c.Date.Equal(c.Date.Truncate(24*time.Hour)):
		return c.Date.Format(time.DateOnly)
	case c.Kind == xlsx.Date:
		return c.Date.Format("2006-01-02 15:04")
	case c.Kind == xlsx.Number:
		// Worked out once for each format: a sheet has a handful, and may
		// have a million cells.
		sh, ok := shapes[c.Format]
		if !ok {
			sh = shapeOf(c.Format)
			shapes[c.Format] = sh
		}
		return sh.of(c.Number)
	}
	return c.Text
}

var (
	twoPlaces = lazyre.New(`0\.00?(?:[^0]|$)`)
	// moneySign is a currency in a number's format: [$£-809], [$EUR], "£" or
	// a sign as it is.
	moneySign = lazyre.New(`\[\$([^\]\-]{1,4})(?:-[^\]]*)?\]|"\s*([^"]{1,4}?)\s*"|\\?([$£€¥₹₩₽₦₱฿₺₴])`)
)

// moneySigns are the signs a number is read with beside it (values.go).
const moneySigns = "$£€¥₹₩₽₦₱฿₺₴"

// shape is how a number format shows a number, as far as it says what the
// number is: two decimals, and the sign of a currency.
type shape struct {
	sign string
	two  bool
}

func shapeOf(format string) shape {
	format, _, _ = strings.Cut(format, ";")
	sh := shape{two: twoPlaces.MatchString(format)}
	if m := moneySign.FindStringSubmatch(format); m != nil {
		// One written in letters, kr or CHF, is left for the sheet's own
		// column or the business's country to say: a number is not read with
		// letters beside it. Nor is a word such as "kg" money.
		if sh.sign = strings.TrimSpace(m[1] + m[2] + m[3]); len([]rune(sh.sign)) != 1 || !strings.Contains(moneySigns, sh.sign) {
			return shape{}
		}
	}
	return sh
}

// of is a number as its cell shows it where that is money or has two
// decimals. A price list says £12.00, and the file holds 12 and how to show
// it: read as 12 it could be twelve pounds or twelve pence.
func (sh shape) of(n float64) string {
	plain := strconv.FormatFloat(n, 'f', -1, 64)
	if sh.two {
		if _, decimals, _ := strings.Cut(plain, "."); len(decimals) < 2 {
			plain = strconv.FormatFloat(n, 'f', 2, 64)
		}
	}
	if rest, minus := strings.CutPrefix(plain, "-"); minus {
		return "-" + sh.sign + rest
	}
	return sh.sign + plain
}
