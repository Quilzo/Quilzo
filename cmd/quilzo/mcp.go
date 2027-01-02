// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/shield"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/vector"
)

// The MCP surface is the third interface onto the same content, and the two
// before it each shipped with a control present in one and missing from the
// other. So every operation here goes through the same gates as the CLI and the
// admin, and the write path marks content as AI-generated without being asked —
// an agent calling a write tool is a model writing content, whatever the tool is
// called.

func cmdMCP(root string, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	tplDir := fs.String("templates", "templates", "where page.html lives")
	list := fs.Bool("list", false, "print the operations and exit")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	srv := buildMCP(root, s, caller, *tplDir)

	if *list {
		// The operations as one document under --json. This printed its
		// table whatever was asked for, so a program finding out what the
		// agent interface offers had columns to cut apart.
		type operation struct {
			Name    string `json:"name"`
			Kind    string `json:"kind"`
			Summary string `json:"summary"`
		}
		ops := make([]operation, 0, len(srv.Operations()))
		for _, op := range srv.Operations() {
			kind := "read"
			if op.Writes {
				kind = "write"
			}
			if op.Publishes {
				kind = "publish"
			}
			ops = append(ops, operation{op.Name, kind, op.Summary})
		}
		if w.JSON(map[string]any{"operations": ops, "tools": len(srv.Tools())}) {
			return nil
		}
		for _, op := range srv.Operations() {
			kind := "read"
			if op.Writes {
				kind = "write"
			}
			if op.Publishes {
				kind = "publish"
			}
			fmt.Printf("  %-22s %-7s %s\n", op.Name, kind, op.Summary)
		}
		fmt.Printf("\n  %s%d operations behind %d tools; an agent loads only what it "+
			"searches for%s\n", dim, len(srv.Operations()), len(srv.Tools()), reset)
		return nil
	}

	// Asked again at each call who this is. A client keeps this running for
	// days, and a key that was taken away in Settings went on working in it.
	may := srv.Authorise
	srv.Authorise = func(op mcp.Operation) error {
		caller.look(root)
		return asTheWindow(root, "", caller, may(op))
	}

	// stdio. A hosted deployment fronts this with streamable HTTP, and the
	// framing is the only difference — the routing and the gates are identical,
	// which is why they live in buildMCP rather than in a transport.
	return serveStdio(root, srv, caller, os.Stdin, os.Stdout)
}

// stdioLine is one message read on standard input, or the end of it.
type stdioLine struct {
	line    []byte
	tooLong bool
	err     error
}

// serveStdio answers the messages read from in, in order, on out.
//
// A reader reads ahead while a tool call runs, so a notifications/cancelled
// for that call cancels it (the handler's context ends), and, as MCP asks,
// nothing is answered for it. Every other message waits its turn. Read one
// at a time with the call in between, a cancellation was read only once
// the call it cancelled had finished, and a call waiting on a hung model
// waited out its two minutes for a client that had gone.
func serveStdio(root string, srv *mcp.Server, caller *Caller, stdin io.Reader, stdout io.Writer) error {
	in := bufio.NewReaderSize(stdin, 64*1024)
	out := json.NewEncoder(stdout)
	lines := make(chan stdioLine, 8)
	go func() {
		defer close(lines)
		for {
			line, tooLong, err := readMessageLine(in, stdioMaxMessage)
			lines <- stdioLine{line, tooLong, err}
			if err != nil {
				return
			}
		}
	}()
	var waiting []stdioLine
	next := func() (stdioLine, bool) {
		if len(waiting) > 0 {
			l := waiting[0]
			waiting = waiting[1:]
			return l, true
		}
		if lines == nil {
			return stdioLine{}, false
		}
		l, ok := <-lines
		return l, ok
	}
	for {
		l, ok := next()
		if !ok {
			return nil
		}
		if l.err != nil && !errors.Is(l.err, io.EOF) {
			return l.err
		}
		switch {
		case l.tooLong:
			// Answered and passed over, as HTTP answers a body past its
			// limit. The scanner this replaced stopped at the first
			// message over eight megabytes: the server exited 1, answered
			// nothing, and every request after it on the stream was lost.
			if err := out.Encode(mcp.Response{JSONRPC: "2.0", Error: &mcp.Error{Code: mcp.CodeInvalidRequest,
				Message: fmt.Sprintf("a message is at most %d bytes", stdioMaxMessage)}}); err != nil {
				return err
			}
		case len(bytes.TrimSpace(l.line)) > 0:
			req, bad := mcp.ParseMessage(l.line)
			if bad != nil {
				if err := out.Encode(bad); err != nil {
					return err
				}
				break
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan *mcp.Response, 1)
			go func() { done <- stdioHandle(ctx, root, srv, caller, req) }()
			var resp *mcp.Response
			cancelled := false
			for resp == nil {
				select {
				case resp = <-done:
				case more, open := <-lines:
					if !open {
						lines = nil // read to the end; wait for the call
						continue
					}
					if len(req.ID) > 0 && cancels(more.line, req.ID) {
						cancelled = true
						cancel()
						continue
					}
					waiting = append(waiting, more)
				}
			}
			cancel()
			// A notification has no id and expects no reply, and a call
			// cancelled is not answered.
			if len(req.ID) > 0 && !cancelled {
				if err := out.Encode(resp); err != nil {
					return err
				}
			}
		}
	}
}

// cancels reports whether a line is MCP's notifications/cancelled for the
// request with this id.
func cancels(line []byte, id json.RawMessage) bool {
	req, bad := mcp.ParseMessage(line)
	if bad != nil || req.Method != "notifications/cancelled" || len(req.ID) > 0 {
		return false
	}
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(req.Params, &p) != nil {
		return false
	}
	return bytes.Equal(bytes.TrimSpace(p.RequestID), bytes.TrimSpace(id))
}

// stdioMaxMessage bounds one message on standard input, as MaxBody bounds
// one over HTTP: twice as much, since a local client writing a page is
// not a stranger.
const stdioMaxMessage = 2 * mcp.MaxBody

// readMessageLine reads one line of at most limit bytes, without its end.
// A longer line is read to its end and dropped, and tooLong says so, so the
// message after it is read as the next one.
func readMessageLine(r *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	for {
		chunk, rerr := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit+2 { // the end of a line is not the message
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		if tooLong {
			return nil, true, rerr
		}
		return bytes.TrimRight(line, "\r\n"), false, rerr
	}
}

// stdioHandle handles one request read on standard input, held to the
// revision it names (mcp.StdioRevision), and records a tool call as HTTP
// does, whatever became of it.
func stdioHandle(ctx context.Context, root string, srv *mcp.Server, caller *Caller, req mcp.Request) *mcp.Response {
	var resp *mcp.Response
	if e := mcp.StdioRevision(req); e != nil {
		resp = &mcp.Response{JSONRPC: "2.0", ID: req.ID, Error: e}
	} else {
		resp = srv.HandleContext(ctx, req)
	}
	// Every call recorded, reads and refusals included, as over HTTP
	// (wireInterface's Called): on standard input only a write left a
	// record, so what a local agent read, and a publish it was refused,
	// were invisible to the shield and to whoever reads the log.
	if req.Method == "tools/call" {
		tool, op := mcp.CallNames(req.Params)
		record(root, stdioCallRecord(caller, tool, op, resp.Error))
	}
	return resp
}

// quoteInput is something a caller sent, as a refusal quotes it: enough to
// say which, and no more. read_page quoted a page name whole, so a reader
// naming one just under the 2 MiB body limit had it sent back, and stored in
// the log with the refusal, on every request.
func quoteInput(s string) string { return strconv.Quote(clip(s, 80)) }

// draftRefusal is what an agent is told when a write to the draft is
// refused.
//
// A refusal, not a failure: an agent that reads "conflict" as "the server
// broke" will retry blindly. And a retryable one when somebody else's write
// got there first and changed the same thing, because every write here
// reads the draft itself, so the next call is made against the draft as it
// is then rather than against the one this call read. It said otherwise,
// retryable:false beside a comment that a retry "fails identically forever",
// and a client that believed it gave up on writes a second call would make.
func draftRefusal(err error) *mcp.Refusal {
	var moved *site.Conflict
	var disagreed *site.MergeConflict
	if errors.As(err, &moved) || errors.As(err, &disagreed) {
		return &mcp.Refusal{Retryable: true, Reason: err.Error() +
			"\n  read what you were changing again and send what you still mean to: " +
			"the next call is made against the draft as it is then"}
	}
	return &mcp.Refusal{Reason: err.Error()}
}

func buildMCP(root string, s *store.Store, caller *Caller, tplDir string) *mcp.Server {
	srv := mcp.NewServer("quilzo", version)
	tellsOnePerson(root, srv)
	// quilzo_write takes an idempotency key, kept as the caller's.
	srv.Once, srv.Scope = keysAt(root), caller.mcpScope()

	// Every operation is authorised here, from the role it declares.
	//
	// The three handlers that checked authority themselves keep their checks;
	// they are the write paths and a second look at a write costs nothing.
	// What this adds is the twenty that had none, and the guarantee that the
	// twenty-fourth does not need anybody to remember.
	srv.Authorise = func(op mcp.Operation) error {
		action, err := actionForRole(op.NeedsRole)
		if err != nil {
			// An operation with no role declared is refused rather than
			// allowed. The alternative is the behaviour being fixed: a new
			// operation is open until somebody notices.
			return fmt.Errorf("%q declares no role, so it cannot be "+
				"authorised: %v", op.Name, err)
		}
		if caller.Remote {
			if err := remoteRefusal(root, caller, auth.Role(op.NeedsRole)); err != nil {
				return err
			}
		}
		if say := windowsTools[op.Name]; say != "" && byKey(root, caller) {
			return errAsksWindow{say}
		}
		// The shield turned the machine interface off: whatever drives it
		// (an agent, a model) waits until a person lifts that.
		if p, off := shield.Find(root, shield.Feature, "mcp", time.Now()); off && p.Level == shield.Off {
			return fmt.Errorf("the machine interface is turned off until about %s: %s",
				p.Until.UTC().Format("15:04 UTC"), p.Reason)
		}
		// An operation of a feature the security profile switches off is
		// refused as its command is (profilecmd.go).
		if err := profileRefusesOperation(root, op.Name); err != nil {
			return err
		}
		if why := houseRefuses(root, caller, op.Name); why != "" {
			return errors.New(why)
		}
		// A change made through this interface is an agent's, and is
		// refused while its record could not be written (auditReady).
		// Reads go on, and their records are what tell this process the
		// log is back.
		if op.Writes {
			if err := auditReady(root); err != nil {
				return err
			}
		}
		if op.Area != "" {
			return authoriseUnder(root, caller, action, op.Area)
		}
		err = authorise(root, caller, action, "/")
		for _, area := range op.AlsoIn {
			if err != nil && authorise(root, caller, action, area) == nil {
				return nil
			}
		}
		return err
	}

	// -- reading ------------------------------------------------------------

	srv.Register(mcp.Operation{
		Name: "list_pages", NeedsRole: "reader", Summary: "list pages in the draft and whether they differ from live",
		// Area "/": anybody who may read somewhere passes the first check,
		// and each page is then asked about its own path (pageauth.go).
		Area:     "/",
		Keywords: []string{"pages", "list", "content", "what", "site", "overview", "contents"},
	}, func(context.Context, map[string]any) (any, error) {
		pages, err := site.PagesAt(s, site.RefDraft)
		if err != nil {
			return nil, err
		}
		if pages, err = visiblePages(root, caller, pages); err != nil {
			return nil, err
		}
		names := make([]string, 0, len(pages))
		for n := range pages {
			names = append(names, n)
		}
		sort.Strings(names)
		return strings.Join(names, ", "), nil
	})

	srv.Register(mcp.Operation{
		Name: "read_page", NeedsRole: "reader", Summary: "read one page's fields",
		Args:     map[string]string{"page": "the page name"},
		Required: []string{"page"},
		Area:     "/",
		Keywords: []string{"read", "get", "page", "content", "fields", "show", "see", "says", "text", "view"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		name, _ := a["page"].(string)
		// No page is the call's mistake, not a page that is missing. Left
		// out, or given as "" or null, it was read as the empty name, and an
		// agent was told there is no page "" and concluded the content was
		// missing, as it had been told for a page given as a number.
		if strings.TrimSpace(name) == "" {
			return nil, &mcp.ArgumentError{Reason: "read_page needs arguments.page, the name of the page to read"}
		}
		if err := authorise(root, caller, auth.ActView, pageResource(name)); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		pages, err := site.PagesAt(s, site.RefDraft)
		if err != nil {
			return nil, err
		}
		body, ok := pages[name]
		if !ok {
			return nil, &mcp.Refusal{Reason: "there is no page " + quoteInput(name)}
		}
		b, _ := json.MarshalIndent(body, "", "  ")
		return string(b), nil
	})

	// Content search and similarity, over the draft.
	//
	// Both indexes already existed — a lexical one in internal/search and a
	// TF-IDF one in internal/vector — built at publish, handed to the public
	// API, and reachable from no agent at all. An agent asked which page
	// covered a subject had one move: list every page and read them one at a
	// time until its budget ran out.
	//
	// Registered here rather than only in internal/agentexec because this
	// registry is what a manifest is validated against: an operation no
	// interface offers cannot be declared as a capability. One name, two
	// surfaces, each enforcing its own authority — the same arrangement
	// read_page and write_page already have.
	//
	// `find` is not this. That one locates a screen, a setting, a content
	// type or a file as well as a page, and answers with admin paths; it is
	// "where is the thing", not "which page says this".
	srv.Register(mcp.Operation{
		Name: "search_pages", NeedsRole: "reader",
		Summary: "find the pages whose content matches some words",
		Detail: "Ranked by where the words appear — a title match outweighs " +
			"a body match — and every word must appear somewhere in the " +
			"page. An any-word search on two words returns most of the site " +
			"and buries the page somebody wanted.",
		Args: map[string]string{
			"query": "the words to look for",
			"limit": "optional, default and maximum 20",
		},
		Types:    map[string]string{"limit": "number"},
		Required: []string{"query"},
		Area:     "/",
		Keywords: []string{"search", "content", "pages", "words", "which page", "site", "mention", "mentions", "anything"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		query, _ := a["query"].(string)
		if strings.TrimSpace(query) == "" {
			return nil, &mcp.ArgumentError{Reason: "search_pages needs arguments.query, the words to look for"}
		}
		pages, err := site.PagesAt(s, site.RefDraft)
		if err != nil {
			return nil, err
		}
		// The index is built over what the caller may read, so a hidden
		// page shapes neither the hits nor their ranks.
		if pages, err = visiblePages(root, caller, pages); err != nil {
			return nil, err
		}
		idx := search.Build(s.GetRef(site.RefDraft), pages)
		hits := idx.Search(query, mcpHits(a))
		if len(hits) == 0 {
			return fmt.Sprintf("nothing matches %q", query), nil
		}
		var b strings.Builder
		for _, h := range hits {
			title := h.Title
			if strings.TrimSpace(title) == "" {
				title = h.Page
			}
			fmt.Fprintf(&b, "%s\t%s\tmatched %d\t%s\n",
				h.Page, title, h.Matched, strings.Join(h.Fields, ","))
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "similar_pages", NeedsRole: "reader",
		Summary: "the pages closest in content to one named page",
		Detail: "Cosine over TF-IDF vectors, exhaustive rather than " +
			"approximate. Each result carries the terms the two pages share, " +
			"strongest first. Read those as a hint and not as an " +
			"explanation: on a small site common words survive the filter, " +
			"so a match whose shared terms are all function words is " +
			"probably a coincidence.",
		Args: map[string]string{
			"page":  "the page to compare against",
			"limit": "optional, default and maximum 20",
		},
		Types:    map[string]string{"limit": "number"},
		Required: []string{"page"},
		Area:     "/",
		Keywords: []string{"similar", "related", "like", "nearest", "duplicate"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		name, _ := a["page"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, &mcp.ArgumentError{Reason: "similar_pages needs arguments.page, the page to compare with"}
		}
		if err := authorise(root, caller, auth.ActView, pageResource(name)); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		pages, err := site.PagesAt(s, site.RefDraft)
		if err != nil {
			return nil, err
		}
		if pages, err = visiblePages(root, caller, pages); err != nil {
			return nil, err
		}
		idx := vector.Build(s.GetRef(site.RefDraft), pages, search.Tokenise)
		v, ok := idx.Vectors[name]
		if !ok {
			return nil, &mcp.Refusal{Reason: "there is no page " + quoteInput(name)}
		}
		near, err := idx.Nearest(v, mcpHits(a), name)
		if err != nil {
			return nil, err
		}
		if len(near) == 0 {
			return fmt.Sprintf("nothing else is close to %q", name), nil
		}
		var b strings.Builder
		for _, n := range near {
			fmt.Fprintf(&b, "%s\t%.3f\t%s\n",
				n.Page, n.Score, strings.Join(n.Shared, " "))
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "diff", NeedsRole: "reader", Summary: "what differs between the draft and what is live",
		Area:     "/",
		Keywords: []string{"diff", "changes", "pending", "review", "since", "changed", "published", "last"},
	}, func(context.Context, map[string]any) (any, error) {
		// No draft is the store's state, not a fault: it read the empty
		// ref as an object and answered "not an object id" as an internal
		// error.
		draft := s.GetRef(site.RefDraft)
		if draft == "" {
			return nil, &site.UnsetError{Ref: site.RefDraft, Msg: "there is no draft yet, so nothing differs; " +
				"`quilzo add NAME=FILE.json` starts one"}
		}
		changes, err := site.Diff(s, keptThere(s), draft)
		if err != nil {
			return nil, err
		}
		may, err := pageCheck(root, caller, auth.ActView)
		if err != nil {
			return nil, err
		}
		whole := authorise(root, caller, auth.ActView, "/") == nil
		kept := changes[:0]
		for _, c := range changes {
			id := c.After
			if id == "" {
				id = c.Before
			}
			if (s.IsTree(id) && whole) || (!s.IsTree(id) && may(c.Path)) {
				kept = append(kept, c)
			}
		}
		changes = kept
		if len(changes) == 0 {
			return "no differences", nil
		}
		var b strings.Builder
		for _, c := range changes {
			fmt.Fprintf(&b, "%s %s\n", c.Kind, c.Path)
			// And what changed inside it, for whoever approves it to read.
			if c.Kind == "modified" {
				if fields, ferr := site.FieldChanges(s, c); ferr == nil {
					b.WriteString(fieldChangesText(fields, "  "))
				}
			}
		}
		return strings.TrimSpace(b.String()), nil
	})

	// -- writing ------------------------------------------------------------

	srv.Register(mcp.Operation{
		Name: "write_page", Summary: "create or change a page in the draft",
		Detail: "Writes to the draft only. The page is recorded as AI-generated, " +
			"which the EU AI Act requires and which you cannot opt out of.",
		Args: map[string]string{
			"page": "page name: letters, digits, dot, dash, underscore",
			"fields": "object of field names to values: text, or a number, true or false or a list " +
				"where the page's content type takes one",
		},
		Types:  map[string]string{"fields": "object"},
		Writes: true, NeedsRole: "author", Area: "/",
		Keywords: []string{"write", "edit", "create", "update", "page", "change", "new", "add", "heading"},
		Required: []string{"page", "fields"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		name, _ := a["page"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, &mcp.Refusal{Reason: "no page name given"}
		}
		// The page's own path, so a deny on /legal stops a write to
		// legal/notice and a grant on /blog reaches blog/*.
		if err := authorise(root, caller, auth.ActEditDraft, pageResource(name)); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		fields, _ := a["fields"].(map[string]any)
		if len(fields) == 0 {
			return nil, &mcp.Refusal{Reason: "no fields given; nothing to write"}
		}
		// A field with no name, or a null for a value, is in no page any
		// other door writes and in no content type, and was kept in the
		// draft as it came. A number, true or false, a list or an object
		// stays a value: content types declare number, boolean and list
		// fields, and some pages hold structured ones.
		for k, v := range fields {
			if strings.TrimSpace(k) == "" {
				return nil, &mcp.ArgumentError{Reason: "write_page: a field in arguments.fields has no name"}
			}
			if v == nil {
				// By a short form of its name, which is the caller's, as
				// every name a refusal quotes is (quoteInput).
				return nil, &mcp.ArgumentError{Reason: fmt.Sprintf(
					"write_page: arguments.fields.%s is null; give it as \"\" to empty it", clip(k, 80))}
			}
		}

		// The page set and the commit it is read from, which is what this
		// write is made against (site.SaveDraftOver). An unreadable draft is
		// an error rather than an empty site: written over, it would have
		// become a draft holding this one page.
		base, pages, err := draftOrLive(s)
		if err != nil {
			return nil, err
		}
		existing, _ := pages[name].(map[string]any)
		body := map[string]any{}
		for k, v := range existing {
			body[k] = v
		}
		for k, v := range fields {
			body[k] = v
		}
		isNew := existing == nil
		// Whoever's token it is, over this interface a model is writing
		// (markAssisted below says so), and a model drafts a script only
		// while the site's scripts are on: a person approves what runs.
		if why := refusedToModel(root, name, pages[name], body); why != "" {
			return nil, &mcp.Refusal{Reason: why}
		}
		pages[name] = body
		// And the page as it would be, whose language the fields may give
		// it (writeLimits): authorise asked about the page as it was.
		if why := writeLimits(root, caller, name, body); why != "" {
			return nil, &mcp.Refusal{Reason: why}
		}

		// The same gate the CLI and the web UI use. An agent given a looser
		// contract than a person is the most likely writer to produce content
		// nobody looks at before it ships.
		types, err := gateWrite(root, pages)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}

		// Merged with whatever landed since it was read. Checked against the
		// base alone, the first of ten agents writing ten different pages at
		// once landed and the other nine were refused, each told the draft
		// had moved because of a page it never touched.
		// What it left for a person to fill in is known before it is there,
		// or the page could be published with it.
		if err := keepTalkBlanks(root, map[string]any{name: existing}, map[string]any{name: body}); err != nil {
			return nil, err
		}
		cid, _, err := site.SaveDraftOver(s, pages, "mcp: write "+name,
			caller.Name, base)
		if err != nil {
			return nil, draftRefusal(err)
		}

		// Marked without being asked. An agent is a model, and a model writing
		// a page is exactly what Article 50 is about — leaving this to the
		// caller would mean the one interface built for agents is the one that
		// forgets.
		//
		// By the client that wrote it (interfaceClient): the app, when an app
		// was given the token. Every page was marked as written by
		// mcp-client, so with two apps connected for one person the mark
		// could not say which wrote it, and only the call's own record named
		// the app.
		who, model := interfaceClient(caller.Name, caller.Client, caller.Actor)
		if err := markAssisted(root, s, cid, []string{name},
			map[string]bool{name: isNew}, model, "written over MCP",
			caller.Name); err != nil {
			return nil, fmt.Errorf("the page was written but not marked: %w", err)
		}

		if err := types.Keep(nil); err != nil {
			return nil, err
		}

		// Verified as the caller was: a token proves it over HTTP, and the
		// interface's own record of the call says so. This said false
		// whoever called, so every write an app made with a token was in
		// the log as verified and as not, and the agent watch counted the
		// second as an act nobody verified was behind.
		record(root, audit.Record{
			Action: "mcp.write_page", Resource: "/" + name, Outcome: audit.Success,
			Principal: who, Kind: audit.KindAI, Model: model,
			Verified: caller.Verified, Detail: noteActor(map[string]string{"on_behalf_of": caller.Name}, caller),
		})
		said := writtenSaid(root, name, cid)
		// A script, drafted: what runs is what a person approves, and what
		// the lint saw is for the model to fix before they read it.
		if sc, err := site.ScriptOf(body); err == nil {
			said += fmt.Sprintf(". It is a script, drafted by a model: it runs nowhere until a person reads it and "+
				"approves its digest, %s", sc.Digest())
			for _, f := range site.Lint(sc) {
				said += fmt.Sprintf("\n  %s, %s: %s", f.Kind, f.Where(), f.What)
			}
		} else if site.IsScript(body) {
			said += ". It is a script whose declaration is wrong, so it runs nowhere: " + err.Error()
		}
		// Somebody's claim on the page, as the browser's editor shows it: an
		// agent writing over an afternoon's rewrite was told nothing.
		if claim := claimSaid(root, caller.Name, name); claim != "" {
			said += ". " + claim
		}
		return said, nil
	})

	srv.Register(mcp.Operation{
		Name: "list_locks", NeedsRole: "reader",
		Summary: "who has claimed which pages for editing, and why",
		Detail: "Claims are advisory: they never stop a write. Check them before " +
			"rewriting a page, as a person would look before starting on it.",
		Area:     "/",
		Keywords: []string{"lock", "locks", "claim", "claimed", "editing", "busy", "who"},
	}, func(context.Context, map[string]any) (any, error) {
		locks, err := loadLocks(root)
		if err != nil {
			return nil, err
		}
		may, err := pageCheck(root, caller, auth.ActView)
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		for _, l := range locks.Active(time.Now()) {
			if !may(l.Page) {
				continue
			}
			fmt.Fprintf(&b, "%s\t%s\tuntil %s\t%s\n", l.Page, l.Holder,
				time.Unix(l.Until, 0).Format("15:04"), l.Note)
		}
		if b.Len() == 0 {
			return "nobody has claimed anything", nil
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(publishSaid(root, mcp.Operation{
		Name: "publish", Summary: "make the draft live",
		Detail: "Runs the accessibility and provenance gates first and refuses if " +
			"either fails. There is no override here; that is a human decision.",
		Writes: true, Publishes: true, NeedsRole: "publisher",
		Keywords: []string{"publish", "live", "release", "deploy", "ship", "put", "go", "launch", "changes"},
	}), func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		// The draft, read once: every check below is asked about this commit
		// and this commit is what goes live. The publish used to read the
		// draft again, so a save landing after the checks went live unchecked.
		draft := s.GetRef(site.RefDraft)
		if draft == "" {
			return nil, &mcp.Refusal{Reason: "there is nothing to publish: no page has been drafted yet"}
		}
		// One person's pages keep their open questions, and what visitors get
		// of them is what is checked and made live.
		theirs, err := visitorsOf(root, s, draft)
		if err != nil {
			return nil, err
		}
		draft = theirs
		if err := mayPublishChanges(root, s, caller, draft); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}

		// Both gates refuse when they cannot run, rather than when they run
		// and fail.
		//
		// They were written as `err == nil && ...`, so a missing template
		// directory or an unreadable provenance index skipped the check and
		// published. On the one surface where the caller is a model, which is
		// the surface where "there is no override here; that is a human
		// decision" is printed two lines above. The CLI has refused on a gate
		// error since the day somebody noticed the same shape there, and the
		// comment it carries says why at length: a gate that cannot run must
		// not exit like a gate that passed.
		// Past the environment before production by promotion only, as
		// from the command line and the browser.
		if uerr := unstagedPublish(root, s, draft); uerr != nil {
			return nil, &mcp.Refusal{Reason: uerr.Error()}
		}
		checked, reports, err := checkAccessibilityOf(root, s, draft, tplDir)
		if err != nil {
			return nil, &mcp.Refusal{Reason: fmt.Sprintf(
				"the accessibility check could not run, so publishing would "+
					"claim a check that did not happen: %v", err)}
		}
		if n := a11y.BlockingCount(reports); n > 0 {
			return nil, &mcp.Refusal{Reason: fmt.Sprintf(
				"%d blocking accessibility failure(s); this content is unusable "+
					"for someone. Fix them, or ask a person to override", n)}
		}
		unmarked, err := unmarkedAt(root, s, draft)
		if err != nil {
			return nil, &mcp.Refusal{Reason: fmt.Sprintf(
				"the provenance check could not run, so publishing would "+
					"claim a check that did not happen: %v", err)}
		}
		if len(unmarked) > 0 {
			return nil, &mcp.Refusal{Reason: fmt.Sprintf(
				"%d page(s) have no provenance: %s. Article 50 requires AI-generated "+
					"content to be marked", len(unmarked), strings.Join(unmarked, ", "))}
		}

		// Every check about the content, the same set the command line and
		// the browser run. This surface had two of nine.
		refused, _, gerr := contentGates(root, s, draft, tplDir).Run()
		if gerr != nil {
			return nil, &mcp.Refusal{Reason: gerr.Error()}
		}
		if refused != nil {
			return nil, &mcp.Refusal{Reason: refused.Error()}
		}

		// And dual authorization, which is the gate that exists for exactly
		// this caller. RequireHumanForAI is set to stop a model publishing its
		// own work, and the model published through here without it.
		if pol, perr := loadApprovalPolicy(root); perr != nil {
			return nil, &mcp.Refusal{Reason: fmt.Sprintf(
				"the approval policy could not be read, so publishing would "+
					"claim a check that did not happen: %v", perr)}
		} else if pol.Required > 0 || pol.RequireHumanForAI {
			prop, _, cerr := proposalFor(root, s, draft)
			if cerr != nil {
				return nil, &mcp.Refusal{Reason: fmt.Sprintf(
					"the approval check could not run: %v", cerr)}
			}
			// kindOfPrincipal, the same answer every other surface gets. The
			// proposal's author is whoever wrote the draft, and whether that
			// was a person is what RequireHumanForAI turns on — not who is
			// asking to publish it.
			if d := pol.Evaluate(*prop, kindOfPrincipal(root), time.Now()); !d.Allowed {
				return nil, &mcp.Refusal{Reason: d.Reason}
			}
		}

		if ferr := refuseWhileFrozen(root); ferr != nil {
			return nil, &mcp.Refusal{Reason: ferr.Error()}
		}
		if beforeLiveMoves != nil {
			beforeLiveMoves()
		}
		// The design the gate above rendered through goes with it, a
		// change to it alone included, as it does from the command line.
		designChanged, undoDesign, derr := markDesignPublished(root, tplDir, designDigest(checked))
		var moved errDesignMoved
		if errors.As(derr, &moved) {
			return nil, &mcp.Refusal{Reason: derr.Error()}
		}
		if derr != nil {
			return nil, derr
		}
		pub, err := site.Publish(s, draft)
		if err != nil {
			undoDesign()
			return nil, err
		}
		// Verified as the caller was, as mcp.write_page is.
		who, model := interfaceClient(caller.Name, caller.Client, caller.Actor)
		detail := noteActor(map[string]string{"on_behalf_of": caller.Name}, caller)
		if designChanged {
			detail["design"] = "changed"
		}
		record(root, audit.Record{
			Action: "mcp.publish", Resource: "/", Outcome: audit.Success,
			Principal: who, Kind: audit.KindAI, Model: model,
			Verified: caller.Verified, Detail: detail,
		})
		keepToGoBackTo(root, tplDir, s, caller)
		var changed []string
		for _, c := range pub.Changes {
			changed = append(changed, c.Path)
		}
		fireWebhooks(root, "published", pub.Published, changed)
		// Nothing printed: standard output may be this conversation. In the
		// background, as a payment provider may be slow, and awaited, as
		// all such work is (inBackground): started bare, nothing waited for
		// it, so the agent interface could exit in the middle of a sync, and
		// it went on writing into a store whose caller had finished with it.
		inBackground(func() { _, _, _ = syncPay(root, caller) })
		if isOnePersons(root) {
			return keptHere(root), nil
		}
		if designChanged && len(pub.Changes) == 0 {
			return "published; the design is live, and the pages were live already", nil
		}
		return fmt.Sprintf("published; %d change(s) are live", len(pub.Changes)), nil
	})

	// -- checking -----------------------------------------------------------

	srv.Register(mcp.Operation{
		Name: "site_view", NeedsRole: "reader",
		Summary: "what a visitor gets at a path, as an outline, and what is wrong there",
		Detail: "The page is asked of the site itself, published or (draft true) as the draft would publish it, " +
			"and comes back as the outline a browser gives an agent: headings, words, links, fields and buttons, " +
			"each control with a reference. With it: what the publish gate's accessibility checks find on it, " +
			"links to the site's own pages that lead nowhere, blanks still on it, and each script it carries with " +
			"what turned it on. Nothing is changed.",
		Args:     map[string]string{"path": "the page's path on the site, such as / or /about", "draft": "true for the draft"},
		Types:    map[string]string{"draft": "boolean"},
		Keywords: []string{"view", "see", "looks", "outline", "preview", "render", "visitor", "rendered", "links", "broken"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		path, _ := a["path"].(string)
		draft, _ := a["draft"].(bool)
		if _, err := viewPath(path); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		if draft {
			if err := everyDraftPage(root, s, caller); err != nil {
				return nil, &mcp.Refusal{Reason: err.Error()}
			}
		}
		v, err := viewSite(root, tplDir, path, draft)
		if err != nil {
			return nil, err
		}
		b, err := mcpJSON(v)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "site_check", NeedsRole: "reader",
		Summary: "whether the site installs as an app, what stops it, and what each platform gives",
		Detail: "Read from the manifest the site serves and the settings behind it. Each finding names the setting " +
			"that changes it, and says whether it stops Chrome, Edge and Android offering to install the site. " +
			"Then what somebody gets on a computer, Android, an iPhone or iPad, a Mac and Firefox; what the app does " +
			"beyond installing, each feature on or off and whether it is set up; and whether its pages work by touch, " +
			"laid out in a browser as a phone does, with each control smaller than 24 by 24 pixels by a selector and " +
			"its size. Nothing is changed.",
		Keywords: []string{"install", "installable", "app", "pwa", "manifest", "icon", "home", "screen", "offline", "platform",
			"touch", "tap", "mobile", "android", "assetlinks"},
	}, func(context.Context, map[string]any) (any, error) {
		c, err := checkSite(root, tplDir)
		if err != nil {
			return nil, err
		}
		b, err := mcpJSON(c)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "site_scripts", NeedsRole: "reader",
		Summary: "the scripts the site's people wrote: what each is for, where it runs, what it reaches, and whether it runs now",
		Detail: "Each with its declaration's digest, its state (runs; approved, with the site's scripts off; not approved; " +
			"changed since it was approved; or wrong, with why), who approved it, whether a model drafted it, and what " +
			"the lint saw in it (cannot: what will not work where it runs; look: what a reviewer reads twice). " +
			"Published by default; draft true for the draft's. Only the scripts this token may read. Reading only: " +
			"while the site's scripts are on, write_page drafts a script, and a person approves it by its digest; " +
			"a model approves none, takes no approval back and fetches no vendor's copy.",
		Args:     map[string]string{"draft": "optional; true for the draft's scripts"},
		Types:    map[string]string{"draft": "boolean"},
		Keywords: []string{"script", "scripts", "javascript", "js", "component", "widget", "tag", "approve", "csp"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		draft, _ := a["draft"].(bool)
		ref := site.RefLive
		if draft {
			ref = site.RefDraft
		}
		pages, err := site.PagesAt(s, ref)
		var unset *site.UnsetError
		if errors.As(err, &unset) {
			pages, err = map[string]any{}, nil
		}
		if err != nil {
			return nil, err
		}
		if pages, err = visiblePages(root, caller, pages); err != nil {
			return nil, err
		}
		approvals, err := loadScriptApprovals(root)
		if err != nil {
			return nil, err
		}
		vc, err := loadVendorChecks(root)
		if err != nil {
			return nil, err
		}
		on, _ := scriptsOn(root)
		list := scriptsAt(pages, approvals, vc, on, time.Now())
		if list == nil {
			list = []scriptState{}
		}
		if err := markDrafted(root, s, ref, list); err != nil {
			return nil, err
		}
		b, err := mcpJSON(map[string]any{"ref": ref, "scripts_on": on, "scripts": list})
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "site_try", NeedsRole: "reader",
		Summary: "use the site's forms as a visitor would: fill fields, press buttons, follow links; nothing is kept or sent",
		Detail: "Starts at a path, published or (draft true) as the draft would publish, and takes steps in order: " +
			`{"fill": NAME, "value": TEXT} fills a field, {"press": NAME} presses a button or follows a link, ` +
			"each named as the outline names it or by its reference there. " +
			`{"as": WHO} goes on as somebody made up for the try: "member", "another member", a role the app has, ` +
			`or "visitor"; {"open": PATH} opens another page in the same copy, so one can book and the desk can ` +
			"see it. A browser with no scripts does it, as " +
			"the site needs none: what a form sends is what its markup says to. Contact forms, bookings, the " +
			"newsletter's sign-up and the boards write to a copy made for the try, and what the site would have " +
			"sent (webhooks, mail) is listed and sent nowhere. Each step's page comes back as an outline; a step " +
			"that cannot be done says why, and the try stops there.",
		Args: map[string]string{"path": "the page to start at, such as /contact", "draft": "true for the draft",
			"steps": `the steps, in order: {"fill": NAME, "value": TEXT}, {"press": NAME}, {"as": WHO} or {"open": PATH}`},
		Types:    map[string]string{"draft": "boolean", "steps": "array"},
		Keywords: []string{"try", "submit", "fill", "form", "press", "click", "sign", "book", "booking", "works", "test", "send"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		path, _ := a["path"].(string)
		draft, _ := a["draft"].(bool)
		if _, err := viewPath(path); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		steps, err := tryStepsOf(a["steps"])
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		if draft {
			if err := everyDraftPage(root, s, caller); err != nil {
				return nil, &mcp.Refusal{Reason: err.Error()}
			}
		}
		who, model := interfaceClient(caller.Name, caller.Client, caller.Actor)
		res, err := trySiteSteps(root, tplDir, path, draft, steps, tryBy{Principal: who, Kind: audit.KindAI,
			Model: model, Verified: caller.Verified, Detail: noteActor(map[string]string{"on_behalf_of": caller.Name}, caller)})
		if err != nil {
			return nil, err
		}
		b, err := mcpJSON(res)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "check_accessibility", NeedsRole: "reader", Summary: "run the accessibility checks on the draft",
		Keywords: []string{"check", "accessibility", "a11y", "wcag", "blocking"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := everyDraftPage(root, s, caller); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		reports, err := checkAccessibility(root, s, s.GetRef(site.RefDraft), tplDir)
		if err != nil {
			return nil, err
		}
		n := a11y.BlockingCount(reports)
		var b strings.Builder
		fmt.Fprintf(&b, "%d blocking failure(s)\n", n)
		for _, r := range reports {
			for _, f := range r.Findings {
				fmt.Fprintf(&b, "%s %s: %s (%s)\n", f.Severity, r.Page, f.Rule, f.Criterion)
			}
		}
		return strings.TrimSpace(b.String()), nil
	})

	srv.Register(mcp.Operation{
		Name: "check_provenance", NeedsRole: "reader", Summary: "which pages lack an AI-content mark",
		Keywords: []string{"check", "provenance", "ai", "marked", "article 50"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := everyDraftPage(root, s, caller); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		unmarked, err := unmarkedAt(root, s, s.GetRef(site.RefDraft))
		if err != nil {
			return nil, err
		}
		if len(unmarked) == 0 {
			return "every page has usable provenance", nil
		}
		return fmt.Sprintf("%d page(s) without provenance: %s",
			len(unmarked), strings.Join(unmarked, ", ")), nil
	})

	// What the law asks of the published site, read-only. Asked in the
	// compliance area, as `quilzo compliance site` is: it names the forms
	// and where personal data sits, so a role over the site reaches it only
	// as administrator (auth's guarded areas), and the compliance officer
	// and the auditor, whose jobs are granted there, reach it too. Asked of
	// the whole site, it refused them the report their command gives them.
	srv.Register(mcp.Operation{
		Name: "site_report", NeedsRole: "reader", Area: auth.AreaCompliance,
		Summary: "what the law asks of the published site and where it stands: " +
			"accessibility, the statement, forms, personal data, AI disclosure and marking, browser protections",
		Detail: "Read-only. A duty marked clear means the checks found nothing, not that the duty is met. " +
			"Pass statement=true for the draft accessibility statement as Markdown.",
		Args:     map[string]string{"statement": "true for only the draft accessibility statement"},
		Types:    map[string]string{"statement": "boolean"},
		Keywords: []string{"compliance", "accessibility", "statement", "gdpr", "ai act", "eaa", "headers", "privacy", "site"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		rep, err := buildSiteReport(root, tplDir, time.Now())
		if err != nil {
			return nil, err
		}
		if want, _ := a["statement"].(bool); want {
			return rep.Statement.Markdown(), nil
		}
		var b strings.Builder
		for _, d := range rep.Duties {
			fmt.Fprintf(&b, "%s %s (%s): %s", d.State, d.Title, d.Law, d.Says)
			if d.Fix != "" {
				fmt.Fprintf(&b, " Fix: %s", d.Fix)
			}
			b.WriteString("\n")
		}
		for _, h := range rep.Headers {
			fmt.Fprintf(&b, "header %s %s: %s\n", h.Name, h.Grade, h.Why)
		}
		for _, it := range rep.PersonalData {
			fmt.Fprintf(&b, "personal data on %s: %s\n", it.Page, it.Detail)
		}
		b.WriteString(rep.Caveat)
		return b.String(), nil
	})

	// Records, types, media, the pipeline and the read-only assurance
	// operations. In another file because this one was already the length where
	// somebody adding an operation stops reading the gates at the top.
	registerContentOps(srv, root, s, caller, tplDir)
	registerShieldOps(srv, root, caller)
	registerEvalOps(srv, root, caller)
	registerAssistantOps(srv, root, caller)
	registerDecideOps(srv, root, caller)
	registerResearchOps(srv, root, caller)
	registerSiteOps(srv, root, caller)
	registerAnalyticsOps(srv, root, caller)
	registerOnlineOps(srv, root, tplDir, caller)
	registerBusinessOps(srv, root, caller)
	registerLetterOps(srv, root, caller)
	registerLinkOps(srv, root, caller)
	registerNextOp(srv, root, caller)
	registerExperimentOps(srv, root, caller)
	registerSkills(srv, root)
	// And the security modules' own, each registered from its own file
	// (modules.go), so that two modules built side by side edit no list.
	registerModuleOps(srv, root, caller)

	return srv
}

// unmarkedAt lists pages with no usable provenance at a commit.
//
// # Pages, not everything in the tree
//
// This walked the commit tree directly, so a records collection — which is a
// tree sharing the same root, and is called "data" — was handed to
// provenance.Check as though it were a page. It can never be given a
// provenance record, `provenance backfill` correctly writes nothing for it,
// and the publish gate therefore refused every publish, permanently, on any
// site holding records. A fresh `quilzo demo` could be published once, by the
// demo command, and never again.
//
// site.PageIDsAt is the same walk with the same filter every other reader of
// the tree uses: by what the object *is* rather than by name, because a list
// of reserved names has to be updated by whoever adds the next branch and they
// will not know to.
//
// The comment on pageHashes already described this exact bug and named two
// places it had been fixed — `lang check` and `provenance check`. This was a
// third caller, and the one where it mattered most.
func unmarkedAt(root string, s *store.Store, commitID string) ([]string, error) {
	if commitID == "" {
		return nil, nil
	}
	idx, err := loadProvenance(root)
	if err != nil {
		return nil, err
	}
	tree, err := site.PageIDsAt(s, commitID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, st := range provenance.Unmarked(provenance.Check(idx, tree)) {
		out = append(out, st.Page)
	}
	sort.Strings(out)
	return out, nil
}

// actionForRole maps the role an operation declares to the action checked.
//
// Roles rather than actions on the Operation because that is what an agent is
// shown, and a surface that tells a caller "needs author" and then checks
// something else is the mismatch this whole change is about.
func actionForRole(role string) (auth.Action, error) {
	switch role {
	case "reader":
		return auth.ActView, nil
	case "author":
		return auth.ActEditDraft, nil
	case "publisher":
		return auth.ActPublish, nil
	case "admin":
		// The agent-activity, evaluation and scanning reports. The admin
		// restricts these screens to an administrator on the grounds that a
		// detailed list of where this system's defences are thin is a target
		// list, and this surface handed the same list to anybody who could
		// start the process. The posture, the inventory, the shield and the
		// site report are asked in their own areas instead (Operation.Area),
		// which a role over the site reaches only as administrator, as
		// their commands are.
		return auth.ActGrant, nil
	}
	return "", fmt.Errorf("%q is not a role this program has", role)
}

// mcpHits is how many results a retrieval operation was asked for, bounded.
//
// The same cap as agentexec.MaxHits, and for the same reason: without one the
// caller decides how much of its own context the answer consumes, and a model
// asking for a thousand results is not making a judgement about that.
func mcpHits(a map[string]any) int {
	if n, ok := a["limit"].(float64); ok && n > 0 && int(n) <= agentexec.MaxHits {
		return int(n)
	}
	return agentexec.MaxHits
}
