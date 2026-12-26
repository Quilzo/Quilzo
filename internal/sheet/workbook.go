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
	for _, r := range sh.Rows {
		rec := []string{}
		for _, c := range r.Cells {
			text := cellText(c)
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
func cellText(c xlsx.Cell) string {
	switch {
	case c.Kind == xlsx.Date && c.Date.Year() < 1901:
		return c.Date.Format("15:04") // a time of day, which Excel counts from 1900
	case c.Kind == xlsx.Date && c.Date.Equal(c.Date.Truncate(24*time.Hour)):
		return c.Date.Format(time.DateOnly)
	case c.Kind == xlsx.Date:
		return c.Date.Format("2006-01-02 15:04")
	case c.Kind == xlsx.Number:
		return strconv.FormatFloat(c.Number, 'f', -1, 64)
	}
	return c.Text
}
