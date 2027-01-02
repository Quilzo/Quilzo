// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
)

// A web app that is online, for Claude: where it is, what would go, how many
// people wrote, and a wish the person presses Yes to (onlinecmd.go).
//
// None of these gives what a visitor wrote, and there is none that does. A
// stranger may write to the web app what they like, and words in a message
// can be orders to a model that reads them.

// wishesOfModels are what Claude may ask for. What goes by itself and the
// copies are the person's own affair, and a command's.
var wishesOfModels = []string{"put", "back", "down", "pause", "resume"}

func registerOnlineOps(srv *mcp.Server, root, templates string, caller *Caller) {
	refuse := func(err error) (any, error) { return nil, &mcp.Refusal{Reason: err.Error()} }
	said := func(v any) (any, error) {
		b, err := mcpJSON(v)
		return string(b), err
	}

	srv.Register(mcp.Operation{
		Name: "online_status", NeedsRole: "reader",
		Summary: "where this web app is online, since when, and what waits for the person's press",
		Detail: "Read from what is kept on this computer. Its earlier versions are numbered as online_ask takes them, and " +
			"new is how many messages and bookings came since somebody last looked. What people wrote is read by the " +
			"person, in the Quilzo window.",
		Keywords: []string{"online", "live", "address", "internet", "cloudflare", "letterbox", "waiting", "where"},
	}, func(context.Context, map[string]any) (any, error) {
		st, err := statusOnline(root, templates)
		if err != nil {
			return nil, err
		}
		return said(st)
	})

	srv.Register(mcp.Operation{
		Name: "online_look", NeedsRole: "author",
		Summary: "what would go online now, and what stops it",
		Detail: "The published pages as they would be sent: each address, what has to be mended first (stops), what to look " +
			"at before (look), and what stays on this computer (stays). Nothing is sent.",
		Keywords: []string{"online", "go", "ready", "stops", "before", "put", "internet"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return refuse(err)
		}
		l, err := lookOnline(root, templates)
		if errors.Is(err, errNothingPublished) {
			return refuse(err)
		}
		if err != nil {
			return nil, err
		}
		return said(l)
	})

	srv.Register(mcp.Operation{
		Name: "online_ask", NeedsRole: "author", Writes: true,
		Summary: "ask the person to put this online, show people an earlier one, take it down, or pause bookings",
		Detail: "This does nothing by itself and cannot. It writes down a wish; the person reads it in the Quilzo window and " +
			"presses Yes or No, and after a day it is gone. Say so to them, and do not say it is done.",
		Args: map[string]string{"do": "put, back, down, pause or resume", "build": "for back: the number or the build of an earlier one, " +
			"from online_status; the one before this one when it is left out", "why": "one sentence the person reads beside Yes and No"},
		Required: []string{"do"},
		Keywords: []string{"online", "put", "publish", "internet", "rollback", "undo", "offline", "pause", "ask", "press"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return refuse(err)
		}
		do, _ := a["do"].(string)
		if !slices.Contains(wishesOfModels, do) {
			return refuse(errors.New("do is one of put, back, down, pause and resume, and not " + quoteInput(do)))
		}
		build, _ := a["build"].(string)
		why, _ := a["why"].(string)
		until, err := wishFor(root, do, build, why, "Claude")
		if err != nil {
			return refuse(err)
		}
		return said(map[string]any{"waiting": true, "done": false, "do": do, "until": until,
			"note": "waiting for a press: the person opens Quilzo and presses Yes or No"})
	})

	srv.Register(mcp.Operation{
		Name: "answers_count", NeedsRole: "author",
		Summary: "how many messages and bookings there are, in numbers only",
		Detail: "How many messages are kept and how many bookings are still to come, and what the last look online brought. " +
			"Never who, and never what they wrote: the person reads that in the Quilzo window, under Customers.",
		Keywords: []string{"messages", "bookings", "answers", "customers", "count", "new", "people", "wrote", "booked", "enquiries", "came"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return refuse(err)
		}
		n, err := answersCount(root, templates)
		if err != nil {
			return nil, err
		}
		return said(n)
	})
}

// answersNumbers is how many wrote and booked.
type answersNumbers struct {
	// Messages are kept here, and ToCome the bookings that are still to come.
	Messages int `json:"messages"`
	ToCome   int `json:"bookings_to_come"`
	// Online is what the letterbox brought, where there is one.
	Online *onlineAnswers `json:"online,omitempty"`
}

func answersCount(root, templates string) (*answersNumbers, error) {
	n := &answersNumbers{}
	forms, err := loadForms(root)
	if err != nil {
		return nil, err
	}
	kept, err := openSubmissions(root)
	if err != nil {
		return nil, err
	}
	for _, f := range forms.Forms {
		list, err := kept.List(f.Name)
		if err != nil {
			return nil, err
		}
		n.Messages += len(list)
	}
	setup, err := loadBookingSetup(root)
	if err != nil {
		return nil, err
	}
	if setup != nil {
		book, err := openBookings(root)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		list, err := book.Busy(now, now.AddDate(1, 0, 0))
		if err != nil {
			return nil, err
		}
		for _, x := range list {
			if x.Cancelled == nil && !x.Blocked && x.Start.After(now) {
				n.ToCome++
			}
		}
	}
	st, err := statusOnline(root, templates)
	if err != nil {
		return nil, err
	}
	n.Online = st.Answers
	return n, nil
}

// lastLooked is when this computer last fetched what came online, nil where
// there is nothing to fetch.
func lastLooked(root, templates string) *time.Time {
	st, err := statusOnline(root, templates)
	if err != nil || st.Answers == nil {
		return nil
	}
	return st.Answers.Last.At
}
