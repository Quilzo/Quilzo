// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Records on the command line.
//
// The same operations the API and the admin offer, because a feature that
// exists on one surface and not the others is a feature somebody cannot
// automate, or cannot see, depending on which one they are standing on.

func cmdRecords(root string, args []string) error {
	if len(args) == 0 {
		return recordsCollections(root)
	}
	switch args[0] {
	case "collections":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return recordsCollections(root)
	case "list":
		return recordsList(root, args[1:])
	case "get":
		return recordsGet(root, args[1:])
	case "add":
		return recordsAdd(root, args[1:])
	case "delete":
		return recordsDelete(root, args[1:])
	case "import":
		return recordsImport(root, args[1:])
	case "export":
		return recordsExport(root, args[1:])
	default:
		return errMisused{fmt.Errorf("unknown records command %q; try collections, "+
			"list, get, add, delete, import or export", args[0])}
	}
}

// draftTree resolves the tree records are read from and written against.
func draftTree(s *store.Store) (string, error) {
	cid := s.GetRef(site.RefDraft)
	if cid == "" {
		cid = s.GetRef(site.RefLive)
	}
	if cid == "" {
		return "", nil
	}
	c, err := s.GetCommit(cid)
	if err != nil {
		return "", err
	}
	return c.Tree, nil
}

// commitTree makes the draft what change makes of it, under the ref lock:
// change is handed the draft's tree as it is once the lock is held, and
// gives back the tree to commit and the commit's message.
//
// The tree is read here, inside the lock, and not by the caller. This took
// a tree its callers had already read and changed, and said it ran "against
// the draft the caller read" while checking nothing: whatever landed between
// their read and this write was not in the tree it made the draft. Ten
// `quilzo records add` run beside ten `quilzo add` kept two to five of the
// ten records and five or six of the ten pages, a deleted record came back,
// and all of them exited 0. write_record, the admin and the content API
// already read, change and write under the one lock.
func commitTree(s *store.Store, author string,
	change func(tree string) (next, message string, err error)) error {

	return s.Together(func(tx *store.Store) error {
		tree, err := draftTree(tx)
		if err != nil {
			return err
		}
		next, message, err := change(tree)
		if err != nil {
			return err
		}
		return commitTreeNoLock(tx, next, message, author)
	})
}

func recordsCollections(root string) error {
	s, err := open(root)
	if err != nil {
		return err
	}
	tree, err := draftTree(s)
	if err != nil {
		return err
	}
	names, err := collection.Names(s, tree)
	if err != nil {
		return err
	}
	type row struct {
		Name  string `json:"name"`
		Count int    `json:"records"`
	}
	var rows []row
	caller := resolveCaller(root, "")
	for _, n := range names {
		// Only the collections this caller may read, each asked about
		// itself, as GET /api/v1/records and list_collections answer. This
		// listed every one, with its count, to a token limited to other
		// content types, which the command it is listed for then refuses.
		if authorise(root, caller, auth.ActView, auth.DataResource(n)) != nil {
			continue
		}
		c, _ := collection.Count(s, tree, n)
		rows = append(rows, row{n, c})
	}
	if w.JSON(rows) {
		return nil
	}
	if len(rows) == 0 {
		w.Human("no collections\n")
		w.Human("  %sa collection is many records of one shape, which is what "+
			"an application holds%s\n", dim, reset)
		w.Human("  %squilzo records add devices hostname=laptop-14%s\n", dim, reset)
		return nil
	}
	for _, r := range rows {
		w.Human("  %-24s %d record(s)\n", r.Name, r.Count)
	}
	return nil
}

func recordsList(root string, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	where := fs.String("where", "", "field=value filters, comma separated")
	contains := fs.String("contains", "", "field=substring filters")
	sortBy := fs.String("sort", "", "field to order by")
	desc := fs.Bool("desc", false, "reverse the order")
	limit := fs.Int("limit", collection.DefaultLimit, "how many")
	offset := fs.Int("offset", 0, "where to start")
	rest, flags := leadingArgs(args, 1)
	if err := parseFlags(fs, flags, &rest, 1); err != nil {
		return err
	}
	if len(rest) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo records list <collection> [--where field=value]")}
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	tree, err := draftTree(s)
	if err != nil {
		return err
	}
	q := collection.Query{
		Equals: pairs(*where), Contains: stringPairs(*contains),
		Sort: *sortBy, Descending: *desc, Limit: *limit, Offset: *offset,
	}
	recs, total, err := collection.List(s, tree, rest[0], q)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"total": total, "records": recs}) {
		return nil
	}
	if total == 0 {
		w.Human("no records match\n")
		return nil
	}
	// The whole id, which is what `records get` and `records delete` take.
	// The first twelve characters were shown, and both refused them as not
	// a record id, so the list could not be followed by either without
	// --json.
	for _, r := range recs {
		w.Human("  %s%s%s\n", bold, r.ID, reset)
		for _, k := range sortedKeys(r.Fields) {
			w.Human("    %-16s %v\n", k, r.Fields[k])
		}
	}
	w.Human("\n  %d of %d\n", len(recs), total)
	return nil
}

func recordsGet(root string, args []string) error {
	if len(args) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo records get <collection> <id>")}
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	tree, err := draftTree(s)
	if err != nil {
		return err
	}
	r, err := collection.Get(s, tree, args[0], args[1])
	if err != nil {
		return err
	}
	if w.JSON(r) {
		return nil
	}
	w.Human("%s%s%s\n", bold, r.ID, reset)
	for _, k := range sortedKeys(r.Fields) {
		w.Human("  %-16s %v\n", k, r.Fields[k])
	}
	w.Human("  %screated %s · updated %s%s\n", dim,
		time.Unix(r.Created, 0).Format("2 Jan 2006 15:04"),
		time.Unix(r.Updated, 0).Format("2 Jan 2006 15:04"), reset)
	return nil
}

func recordsAdd(root string, args []string) error {
	// Split by shape rather than by position. leadingArgs takes a fixed number
	// of positional arguments, and this command has a variable number of them:
	// with it, every field=value pair after the collection name was handed to
	// the flag parser, which ignored them — so the command reported "a record
	// with no fields" while looking at four of them.
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	id := fs.String("id", "", "update this record instead of creating one")
	fromFile := fs.String("from", "", "read fields from a JSON file")
	var rest, flags []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			// A flag that takes a value consumes the next argument, unless it
			// was written as --flag=value.
			if !strings.Contains(a, "=") && i+1 < len(args) &&
				!strings.HasPrefix(args[i+1], "-") {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		rest = append(rest, a)
	}
	if err := parseFlags(fs, flags, nil, 0); err != nil {
		return err
	}
	if len(rest) < 1 {
		return errMisused{fmt.Errorf(
			"usage: quilzo records add <collection> field=value [...]\n" +
				"   or: quilzo records add <collection> --from record.json")}
	}
	coll := rest[0]

	fields := map[string]any{}
	if *fromFile != "" {
		body, err := asWords(readInput(*fromFile, 16<<20))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(body, &fields); err != nil {
			return fmt.Errorf("%s: %w", *fromFile, err)
		}
	}
	for _, kv := range rest[1:] {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return errMisused{fmt.Errorf("%q is not field=value", kv)}
		}
		fields[k] = typed(v)
	}
	if len(fields) == 0 {
		return errMisused{fmt.Errorf("a record with no fields is not a record")}
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	var rec collection.Record
	if err := commitTree(s, caller.Name, func(tree string) (string, string, error) {
		next, put, err := collection.Put(s, tree, coll,
			collection.Record{ID: *id, Fields: fields}, time.Now(),
			recordGate(root))
		rec = put
		return next, "records: write " + coll, err
	}); err != nil {
		return err
	}
	record(root, caller.auditRecord("records.write", "/"+coll, audit.Success,
		map[string]string{"collection": coll, "record": rec.ID[:12]}))
	emitEvent(root, event.Event{Type: event.RecordChanged, Subject: coll}, caller)

	if w.JSON(rec) {
		return nil
	}
	w.Human("%s  %s\n", rec.ID, coll)
	return nil
}

func recordsDelete(root string, args []string) error {
	if len(args) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo records delete <collection> <id>")}
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	if err := commitTree(s, caller.Name, func(tree string) (string, string, error) {
		next, err := collection.Delete(s, tree, args[0], args[1])
		return next, "records: delete " + args[0], err
	}); err != nil {
		return err
	}
	record(root, caller.auditRecord("records.delete", "/"+args[0],
		audit.Success, map[string]string{
			"collection": args[0], "record": args[1][:12]}))
	emitEvent(root, event.Event{Type: event.RecordChanged, Subject: args[0]}, caller)
	w.Human("deleted\n")
	return nil
}

// recordsImport brings a spreadsheet, a JSON list or a calendar into a
// collection, in one write (recordsheet.go).
//
// One commit for the whole file rather than one per record: the cost of a
// commit is paid per commit, so importing ten thousand records one at a time
// pays for ten thousand tree rebuilds and ten thousand ref moves.
func recordsImport(root string, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	key := fs.String("key", "", "the field saying which record already here a row is, or none; "+
		"the page link when the type has one")
	mapping := fs.String("map", "", "columns to fields by hand: 'Heading=field,Other=' (empty leaves it out)")
	dates := fs.String("dates", "", "dmy or mdy: which comes first in a date like 03/04/2026")
	skipBad := fs.Bool("skip-bad", false, "bring the rows that can be, and report the rest")
	dryRun := fs.Bool("dry-run", false, "say what would be brought, and write nothing")
	noPictures := fs.Bool("no-pictures", false, "leave out pictures named by address rather than fetch them")
	flags, rest := splitFlags(args, map[string]bool{"key": true, "map": true, "dates": true})
	if err := parseFlags(fs, flags, nil, 0); err != nil {
		return err
	}
	if len(rest) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo records import <collection> <file.xlsx|file.csv|file.json|file.ics> " +
			"[--key FIELD|none] [--map 'Heading=field,…'] [--dates dmy|mdy] [--skip-bad] [--dry-run] [--no-pictures]")}
	}
	if *dates != "" && *dates != "dmy" && *dates != "mdy" {
		return fmt.Errorf("--dates is dmy (day first) or mdy (month first), not %q", *dates)
	}
	body, err := readInput(rest[1], sheet.MaxBytes)
	if err != nil {
		return err
	}
	opts := bringOptions{key: strings.TrimSpace(*key), dates: *dates, mapping: stringPairsKeepEmpty(*mapping),
		skipBad: *skipBad, dryRun: *dryRun, pictures: !*noPictures}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	b, err := bringFile(ctx, root, rest[0], filepath.Base(rest[1]), body, opts, resolveCaller(root, flagToken))
	if w.JSON(map[string]any{"brought": b, "error": errString(err)}) {
		return err
	}
	sayBrought(root, b, filepath.Base(rest[1]))
	var amb *sheet.AmbiguousDates
	if errors.As(err, &amb) {
		return fmt.Errorf("%w (--dates dmy, or --dates mdy)", err)
	}
	return err
}

// recordsExport writes a collection as a spreadsheet, or a JSON list,
// which records import brings back as the same records.
func recordsExport(root string, args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	format := fs.String("format", "csv", "csv, for a spreadsheet, or json")
	outPath := fs.String("o", "", "write to this file rather than the terminal")
	excel := fs.Bool("excel", false, "begin the file with the mark Excel needs to read accents")
	flags, rest := splitFlags(args, map[string]bool{"format": true, "o": true})
	if err := parseFlags(fs, flags, nil, 0); err != nil {
		return err
	}
	if len(rest) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo records export <collection> [--format csv|json] [-o FILE] [--excel]")}
	}
	if *format != "csv" && *format != "json" {
		return fmt.Errorf("--format is csv or json, not %q", *format)
	}
	body, n, err := sheetOf(root, rest[0], *format, *excel)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	record(root, caller.auditRecord("records.export", "/"+rest[0], audit.Success,
		map[string]string{"collection": rest[0], "records": fmt.Sprint(n), "format": *format}))
	if toStdout(*outPath) {
		_, err := os.Stdout.Write(body)
		return err
	}
	if err := atomicfile.Write(*outPath, body, 0o600); err != nil {
		return err
	}
	w.Human("wrote %d record(s) from %s to %s\n", n, rest[0], *outPath)
	return nil
}

// stringPairsKeepEmpty is stringPairs keeping a pair with nothing after
// its =, which --map uses to leave a column out.
func stringPairsKeepEmpty(s string) map[string]string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.TrimSpace(k) != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// putCheckedRecords writes many records in one commit, each checked against
// the collection's type first. One that does not satisfy it refuses the
// whole import: a half-imported file is harder to put right than none.
func putCheckedRecords(root, name string, rows []map[string]any, caller *Caller) (int, error) {
	check := recordGate(root)
	var bad []string
	for i, f := range rows {
		if err := check(name, f); err != nil {
			bad = append(bad, fmt.Sprintf("record %d: %v", i+1, err))
			if len(bad) == 5 {
				bad = append(bad, "and perhaps more")
				break
			}
		}
	}
	if len(bad) > 0 {
		return 0, fmt.Errorf("nothing was imported into %s; these do not satisfy its type:\n  %s",
			name, strings.Join(bad, "\n  "))
	}
	s, err := open(root)
	if err != nil {
		return 0, err
	}
	batch := make([]collection.Record, 0, len(rows))
	for _, f := range rows {
		batch = append(batch, collection.Record{Fields: f})
	}
	var out []collection.Record
	if err := commitTree(s, caller.Name, func(tree string) (string, string, error) {
		next, put, err := collection.PutMany(s, tree, name, batch, time.Now())
		out = put
		return next, fmt.Sprintf("records: import %d into %s", len(put), name), err
	}); err != nil {
		return 0, err
	}
	record(root, caller.auditRecord("records.import", "/"+name,
		audit.Success, map[string]string{
			"collection": name, "count": fmt.Sprintf("%d", len(out))}))
	emitEvent(root, event.Event{Type: event.RecordChanged, Subject: name}, caller)
	return len(out), nil
}

// typed turns a command-line value into the type it looks like.
//
// A field typed as 443 should compare equal to a stored 443, and one typed as
// "true" should be a boolean. Without this every value is a string, every
// numeric filter silently matches nothing, and the store looks broken rather
// than the input being untyped.
func typed(v string) any {
	switch v {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	var n float64
	if err := json.Unmarshal([]byte(v), &n); err == nil {
		return n
	}
	// A list, written as JSON: tags='["rye","bread"]'. Only a whole, valid
	// array is one, so a title like "[Draft] Rye" stays the words it is.
	if strings.HasPrefix(v, "[") {
		var list []any
		if err := json.Unmarshal([]byte(v), &list); err == nil {
			return list
		}
	}
	return v
}

func pairs(s string) map[string]any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := map[string]any{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[strings.TrimSpace(k)] = typed(strings.TrimSpace(v))
		}
	}
	return out
}

func stringPairs(s string) map[string]string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStringsInPlace(out)
	return out
}

func sortStringsInPlace(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// commitTreeNoLock makes a tree the draft for a caller already inside the ref
// lock.
//
// The API holds the lock across its own read, its If-Match comparison and this
// write, so taking it again here would deadlock — the same reentrancy the
// store's own locking was bitten by twice.
func commitTreeNoLock(s *store.Store, tree, message, author string) error {
	parent := s.GetRef(site.RefDraft)
	if parent == "" {
		parent = s.GetRef(site.RefLive)
	}
	var parents []string
	if parent != "" {
		parents = []string{parent}
	}
	cid, err := s.PutCommit(store.Commit{
		Tree: tree, Parents: parents, Message: message,
		Author: author, At: time.Now().Unix(),
	})
	if err != nil {
		return err
	}
	return s.SetRef(site.RefDraft, cid)
}
