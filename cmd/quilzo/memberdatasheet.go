// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/sheet"
)

// Bringing an app the records its owner already has, from a spreadsheet
// (memberdata.Bring): `quilzo memberdata import`, and the App data screen,
// which calls the same function.
//
// Records of what an app's people keep are theirs, so each row says whose
// it is or all of them are one person's. Whoever does this writes as other
// people, so it takes what erasing their records takes: a person who may
// grant on the collection.

// whoseColumn is the field the column of accounts is read into. It is no
// field's name, since none may begin so.
const whoseColumn = "-whose"

// whoseHeadings are what a column of accounts may be headed.
var whoseHeadings = []string{"account", "member", "owner", "whose", "person"}

type importOptions struct {
	// owner is whose a record is when its row does not say: an account's
	// id, or the name on it.
	owner   string
	mapping map[string]string
	dates   string
	skipBad bool
	dryRun  bool
}

// importedRecords is what bringing a spreadsheet in did, or would do.
type importedRecords struct {
	Collection string `json:"collection"`
	// Rows is how many the file has, New how many become records, and There
	// how many say what a record of the same person's says already.
	Rows     int             `json:"rows"`
	New      int             `json:"new"`
	There    int             `json:"already_there"`
	People   int             `json:"accounts"`
	Columns  []sheet.Column  `json:"columns,omitempty"`
	Problems []sheet.Problem `json:"problems,omitempty"`
	Notes    []string        `json:"notes,omitempty"`
	DryRun   bool            `json:"dry_run,omitempty"`

	coll *memberdata.Collection
	// first are the first few as they would be, with whose each is.
	first []importedRow
}

type importedRow struct {
	line   int
	who    string
	values map[string]string
}

// importShown is how many of the rows a dry look shows as they would be.
const importShown = 5

func importMembersRecords(root, name, file string, body []byte, opts importOptions, c *Caller) (*importedRecords, error) {
	_, coll, err := memberCollection(root, name)
	if err != nil {
		return nil, err
	}
	if err := memberDataStaff(root, c, auth.ActGrant, auth.DataResource(coll.Name)); err != nil {
		return nil, err
	}
	out := &importedRecords{Collection: coll.Name, DryRun: opts.dryRun, coll: coll}
	may := coll.Brings()
	if len(may) == 0 {
		return out, errBlocked{fmt.Errorf("no rule of %s lets whoever keeps a record, or staff, write in one, so there is nothing a spreadsheet may fill in", coll.Name)}
	}
	members, err := openMembers(root)
	if err != nil {
		return out, err
	}
	find, err := accountsBy(members)
	if err != nil {
		return out, err
	}
	fallback := ""
	if opts.owner != "" {
		m, why := find(opts.owner)
		if why != "" {
			return out, errMisused{errors.New(why)}
		}
		fallback = m
	}
	sh, err := sheet.Read(body, sheet.Options{Type: sheetTypeOf(coll, may), Map: whoseMapped(coll, opts.mapping), Dates: opts.dates})
	if err != nil {
		return out, fmt.Errorf("%s: %w", file, err)
	}
	out.Rows, out.Columns, out.Notes = len(sh.Rows), columnsSaid(coll, may, sh.Columns), sh.Notes
	if fallback == "" && !slices.ContainsFunc(sh.Columns, func(c sheet.Column) bool { return c.Field == whoseColumn }) {
		return out, errMisused{errors.New("say whose these records are: one person for all of them (--owner), or a column headed Account " +
			"with the id or the name of an account on each row")}
	}
	st, err := openMemberData(root)
	if err != nil {
		return out, err
	}
	kept, _, err := memberUnread(st.All(coll.Name))
	if err != nil {
		return out, err
	}
	links := &memberLinks{root: root, by: c}
	var rows []memberdata.Row
	for _, r := range sh.Rows {
		bad := r.Problems
		owner := fallback
		if who, _ := r.Fields[whoseColumn].(string); who != "" {
			m, why := find(who)
			if why != "" {
				bad = append(bad, why)
			}
			owner = m
		} else if owner == "" {
			bad = append(bad, "it does not say whose it is")
		}
		var values map[string]string
		if len(bad) == 0 {
			said := wordsOf(r.Fields)
			bad = links.finds(coll, said)
			var err error
			if values, err = coll.TakeRow(said); err != nil && len(bad) == 0 {
				bad = append(bad, err.Error())
			}
		}
		if len(bad) > 0 {
			out.Problems = append(out.Problems, sheet.Problem{Line: r.Line, Text: strings.Join(bad, "; ")})
			continue
		}
		rows = append(rows, memberdata.Row{Owner: owner, Values: values, Line: r.Line})
	}
	fresh := coll.Fresh(kept, rows)
	people := map[string]bool{}
	for _, row := range fresh {
		people[row.Owner] = true
		if len(out.first) < importShown {
			out.first = append(out.first, importedRow{line: row.Line, who: row.Owner, values: row.Values})
		}
	}
	out.New, out.There, out.People = len(fresh), len(rows)-len(fresh), len(people)
	if len(out.Problems) > 0 && !opts.skipBad && !opts.dryRun {
		return out, errBlocked{fmt.Errorf("%s: nothing was added, because %s cannot be: %s", file, count(len(out.Problems), "row"),
			(&sheet.Plan{Problems: out.Problems}).Summary())}
	}
	if room := memberdata.Room(kept); len(fresh) > room {
		return out, errBlocked{memberdata.ErrTooMany{Rows: len(fresh), Room: room, Title: coll.Title}}
	}
	if opts.dryRun || len(fresh) == 0 {
		return out, nil
	}
	// What is there is looked at again as it is written: somebody else may
	// be bringing the same file in now.
	recs, err := st.Bring(coll, rows)
	if err != nil {
		var many memberdata.ErrTooMany
		if errors.As(err, &many) {
			err = errBlocked{err}
		}
		return out, err
	}
	out.New, out.There = len(recs), len(rows)-len(recs)
	// An account deleted while this wrote had its records erased before
	// these were there: they go too.
	var gone []memberdata.Record
	for _, r := range recs {
		if _, err := members.Get(r.Owner); err != nil {
			gone = append(gone, r)
		}
	}
	if len(gone) > 0 {
		if _, err := st.Erase(gone); err != nil {
			return out, err
		}
		out.New -= len(gone)
		out.Notes = append(out.Notes, fmt.Sprintf("%s belonged to an account deleted meanwhile, and went with it", count(len(gone), "record")))
	}
	return out, recordE(root, c.auditRecord("memberdata.import", auth.DataResource(coll.Name), audit.Success,
		map[string]string{"records": strconv.Itoa(out.New), "accounts": strconv.Itoa(out.People), "left_out": strconv.Itoa(len(out.Problems))}))
}

// undoMembersImport takes away what a spreadsheet brought in, the last one
// when id is empty, but for the records somebody has changed since.
func undoMembersImport(root, name, id string, c *Caller) (gone, kept int, err error) {
	_, coll, err := memberCollection(root, name)
	if err != nil {
		return 0, 0, err
	}
	if err := memberDataStaff(root, c, auth.ActGrant, auth.DataResource(coll.Name)); err != nil {
		return 0, 0, err
	}
	st, err := openMemberData(root)
	if err != nil {
		return 0, 0, err
	}
	if id == "" {
		recs, _, err := memberUnread(st.All(coll.Name))
		if err != nil {
			return 0, 0, err
		}
		if id, _, _ = memberdata.LastBrought(recs); id == "" {
			return 0, 0, errNotFound{fmt.Errorf("no record in %s came from a spreadsheet and is still as it was then", coll.Name)}
		}
	}
	gone, kept, err = st.Undo(coll.Name, id)
	if gone == 0 {
		return gone, kept, err
	}
	return gone, kept, errors.Join(err, recordE(root, c.auditRecord("memberdata.import.undo", auth.DataResource(coll.Name), audit.Success,
		map[string]string{"records": strconv.Itoa(gone), "kept": strconv.Itoa(kept)})))
}

// accountsBy finds an account by its id, or by the name on it when only one
// has that name. why says why it cannot.
func accountsBy(members *member.Store) (func(said string) (id, why string), error) {
	list, err := members.List()
	if err != nil {
		return nil, err
	}
	ids, named := map[string]bool{}, map[string][]string{}
	for _, m := range list {
		ids[m.ID] = true
		key := strings.ToLower(strings.Join(strings.Fields(m.Name), " "))
		named[key] = append(named[key], m.ID)
	}
	return func(said string) (string, string) {
		said = strings.Join(strings.Fields(said), " ")
		if ids[strings.ToLower(said)] {
			return strings.ToLower(said), ""
		}
		switch found := named[strings.ToLower(said)]; len(found) {
		case 1:
			return found[0], ""
		case 0:
			return "", fmt.Sprintf("nobody with an account is called %q", clip(said, 60))
		default:
			return "", fmt.Sprintf("%d accounts are called %q, so say which by its id", len(found), clip(said, 60))
		}
	}, nil
}

// sheetTypeOf is a collection as the sheet reader knows one: the fields a
// row may fill in, and whose it is.
func sheetTypeOf(c *memberdata.Collection, may []string) *schema.Type {
	kinds := map[form.Kind]schema.Kind{form.Line: schema.Text, form.Para: schema.LongText, form.Email: schema.Email,
		form.Number: schema.Number, form.Date: schema.Date, form.Choice: schema.Choice, form.Agree: schema.Boolean}
	t := &schema.Type{Name: c.Name, Fields: []schema.Field{{Name: whoseColumn, Kind: schema.Text}}}
	for _, name := range may {
		fl, _ := c.Field(name)
		t.Fields = append(t.Fields, schema.Field{Name: fl.Name, Label: fl.Label, Kind: kinds[fl.Kind], Choices: fl.Choices})
	}
	return t
}

// whoseMapped is the columns matched by hand, with a column headed as one of
// accounts is, unless a field is called that or that column was asked about.
func whoseMapped(c *memberdata.Collection, asked map[string]string) map[string]string {
	out := map[string]string{}
	for _, h := range whoseHeadings {
		if !slices.ContainsFunc(c.Fields, func(fl form.Field) bool { return sameHeading(h, fl) }) &&
			!slices.ContainsFunc(slices.Collect(maps.Keys(asked)), func(k string) bool { return sheet.Same(h, k) }) {
			out[h] = whoseColumn
		}
	}
	for h, field := range asked {
		if _, ok := c.Field(field); !ok && slices.Contains(whoseHeadings, strings.ToLower(field)) {
			field = whoseColumn
		}
		out[h] = field
	}
	return out
}

// sameHeading reports whether a column is headed as a field is called.
func sameHeading(heading string, fl form.Field) bool {
	return sheet.Same(heading, fl.Name) || sheet.Same(heading, fl.Label)
}

// columnsSaid is how each column is read, in words about an app's records:
// a column of a file, or of a field nobody may write, says that rather than
// that there is no such field.
func columnsSaid(c *memberdata.Collection, may []string, cols []sheet.Column) []sheet.Column {
	out := slices.Clone(cols)
	for i, col := range out {
		if col.Field == whoseColumn {
			out[i].Field, out[i].Note = "account", "whose each record is"
			continue
		}
		out[i].Note = strings.ReplaceAll(col.Note, whoseColumn, "whose each record is")
		if col.Field != "" || !strings.Contains(col.Note, "no field") {
			continue
		}
		for _, fl := range c.Fields {
			if !sameHeading(col.Header, fl) || slices.Contains(may, fl.Name) {
				continue
			}
			switch fl.Kind {
			case form.File:
				out[i].Note = "left out: a spreadsheet holds no files, so add each on its record"
			case form.Formula:
				out[i].Note = "left out: this is worked out from the other fields, so nobody fills it in"
			default:
				out[i].Note = "left out: the rules let neither whoever keeps a record nor staff write this"
			}
		}
	}
	return out
}

// wordsOf is a row's values as somebody would have typed them.
func wordsOf(fields map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range fields {
		switch x := v.(type) {
		case string:
			out[k] = x
		case float64:
			out[k] = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			if x {
				out[k] = "yes"
			}
		}
	}
	delete(out, whoseColumn)
	return out
}

func memberDataImport(root string, args []string, c *Caller) error {
	fs := flag.NewFlagSet("memberdata import", flag.ContinueOnError)
	owner := fs.String("owner", "", "whose the records are when a row does not say: an account's id, or the name on it")
	mapping := fs.String("map", "", "columns to fields by hand: 'Heading=field,Other=' (empty leaves it out, account says whose)")
	dates := fs.String("dates", "", "dmy or mdy: which comes first in a date like 03/04/2026")
	skipBad := fs.Bool("skip-bad", false, "add the rows that can be, and report the rest")
	dryRun := fs.Bool("dry-run", false, "say what would be added and which rows are wrong, and write nothing")
	undo := fs.Bool("undo", false, "take away the records the last spreadsheet brought in, but those changed since")
	flags, rest := splitFlags(args, map[string]bool{"owner": true, "map": true, "dates": true})
	if err := parseFlags(fs, flags, nil, 0); err != nil {
		return err
	}
	if *undo && len(rest) == 1 && fs.NFlag() == 1 {
		gone, kept, err := undoMembersImport(root, rest[0], "", c)
		if w.JSON(map[string]any{"undone": gone, "kept": kept, "error": errString(err)}) || err != nil {
			return err
		}
		w.Human("%s taken away from %s\n", count(gone, "record"), rest[0])
		if kept > 0 {
			w.Human("%s changed since, and still there\n", count(kept, "record"))
		}
		return nil
	}
	if len(rest) != 2 || *undo {
		return errMisused{errors.New("usage: quilzo memberdata import NAME FILE.csv|FILE.xlsx [--owner ID] [--map 'Heading=field,…'] " +
			"[--dates dmy|mdy] [--skip-bad] [--dry-run] | import NAME --undo")}
	}
	if *dates != "" && *dates != sheet.DayFirst && *dates != sheet.MonthFirst {
		return errMisused{fmt.Errorf("--dates is dmy (day first) or mdy (month first), not %q", *dates)}
	}
	body, err := readInput(rest[1], sheet.MaxBytes)
	if err != nil {
		return err
	}
	file := filepath.Base(rest[1])
	b, err := importMembersRecords(root, rest[0], file, body, importOptions{owner: strings.TrimSpace(*owner),
		mapping: stringPairsKeepEmpty(*mapping), dates: *dates, skipBad: *skipBad, dryRun: *dryRun}, c)
	if w.JSON(map[string]any{"imported": b, "error": errString(err)}) {
		return err
	}
	if b != nil {
		sayImported(b, file, err == nil, *skipBad)
	}
	var amb *sheet.AmbiguousDates
	if errors.As(err, &amb) {
		return fmt.Errorf("%w (--dates dmy, or --dates mdy)", err)
	}
	return err
}

func sayImported(b *importedRecords, file string, read, skipBad bool) {
	for _, c := range b.Columns {
		if c.Field == "" {
			w.Human("  %-24s %s%s%s\n", c.Header, dim, c.Note, reset)
		} else if c.Note != "" {
			w.Human("  %-24s → %s %s(%s)%s\n", c.Header, c.Field, dim, c.Note, reset)
		} else {
			w.Human("  %-24s → %s\n", c.Header, c.Field)
		}
	}
	for _, n := range b.Notes {
		w.Human("  %s%s%s\n", dim, n, reset)
	}
	for i, p := range b.Problems {
		if i == 20 {
			w.Human("  %sand %d more%s\n", dim, len(b.Problems)-20, reset)
			break
		}
		w.Human("  %s%s%s\n", yellow, p, reset)
	}
	if !read {
		return
	}
	if b.There > 0 {
		w.Human("%s there already, and left as they are\n", count(b.There, "row"))
	}
	if !b.DryRun {
		w.Human("%s of %s added to %s, for %s\n", count(b.New, "record"), file, b.Collection, count(b.People, "account"))
		return
	}
	w.Human("%s of %s would be added to %s, for %s\n", count(b.New, "record"), file, b.Collection, count(b.People, "account"))
	then := "run it again without --dry-run to add them"
	if len(b.Problems) > 0 && !skipBad {
		then = "put the rows above right first, or add the rest without them (--skip-bad)"
	}
	w.Human("%snothing was written: %s%s\n", dim, then, reset)
}
