// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package dataclass says how far data may travel, and carries that with a
// call to a model.
//
// Every kind of record in the security register declares a class
// (internal/register), and every model route declares the highest class it
// may be sent (internal/gateway, Route.Accepts). An agent's run is
// labelled with the highest class it has read, and every model call it
// makes after that goes to a route that accepts it. The label rides on the
// call's context (WithFloor), so the gateway refuses a route that does not
// accept what the call carries however the call reached it: the run's own
// model, a pipeline's step, a decider, a reviewer, a delegate, or an
// operation the run asked for that calls a model itself.
//
// The classes, least restricted first:
//
//	public        what the organisation has published
//	internal      the working record: pages in draft, controls, tests
//	confidential  held under an agreement: vendor reports
//	restricted    board, incident and vulnerability material, and anything
//	              about a person
//
// A route accepts at least internal, since every route is sent the working
// record (a draft the writing assistant is asked about, a page a chatbot
// answers from), and a route that declares nothing accepts exactly that.
// Only a run that read the register's confidential or restricted records
// carries more.
package dataclass

import (
	"context"
	"fmt"
	"strings"
)

// Class is how far data may travel.
type Class string

const (
	// Public is what the organisation has published.
	Public Class = "public"
	// Internal is the working record: controls, tests, metrics, drafts.
	Internal Class = "internal"
	// Confidential is held under an agreement: vendor reports and what is
	// shared under a non-disclosure agreement.
	Confidential Class = "confidential"
	// Restricted is board, incident and vulnerability material, and
	// anything about a person.
	Restricted Class = "restricted"
)

// Default is what a route that declares no class accepts.
const Default = Internal

var order = []Class{Public, Internal, Confidential, Restricted}

// Values lists the classes, least restricted first.
func (Class) Values() []string {
	out := make([]string, len(order))
	for i, c := range order {
		out[i] = string(c)
	}
	return out
}

// Valid reports whether c is one of the classes.
func (c Class) Valid() bool { return c.rank() >= 0 }

// rank is c's place in the order, or -1 for no class at all.
func (c Class) rank() int {
	for i, o := range order {
		if c == o {
			return i
		}
	}
	return -1
}

// Above reports whether c travels less far than d: restricted is above
// internal. Nothing is above a class it equals, and no class (the empty
// one) is above nothing.
func (c Class) Above(d Class) bool { return c.rank() > d.rank() }

// Max is the more restricted of two classes.
func Max(a, b Class) Class {
	if b.Above(a) {
		return b
	}
	return a
}

// Parse reads a class as it is written, refusing anything else.
func Parse(s string) (Class, error) {
	c := Class(strings.TrimSpace(s))
	if !c.Valid() {
		return "", fmt.Errorf("%q is not a class of data; use one of %s", s, strings.Join(c.Values(), ", "))
	}
	return c, nil
}

// Accepts reports whether a route declaring accepts may be sent data of
// class c. A route that declares nothing accepts Default.
func Accepts(accepts, c Class) bool {
	if accepts == "" {
		accepts = Default
	}
	return !c.Above(accepts)
}

type floorKey struct{}

// WithFloor is ctx carrying, for every model call made under it, the class
// of what the call may hold: what floor says when the call is made, since
// a run's label rises as it reads. A floor set inside another never lowers
// it: a delegate's call carries the higher of its own and its
// supervisor's.
func WithFloor(ctx context.Context, floor func() Class) context.Context {
	if floor == nil {
		return ctx
	}
	if outer, ok := ctx.Value(floorKey{}).(func() Class); ok {
		inner := floor
		floor = func() Class { return Max(outer(), inner()) }
	}
	return context.WithValue(ctx, floorKey{}, floor)
}

// Fixed is a floor that does not move: a run's record, read after it
// ended.
func Fixed(c Class) func() Class { return func() Class { return c } }

// Floor is the class a model call made under ctx carries: empty when no
// run or record set one, which any route accepts.
func Floor(ctx context.Context) Class {
	if ctx == nil {
		return ""
	}
	if f, ok := ctx.Value(floorKey{}).(func() Class); ok {
		return f()
	}
	return ""
}

// Beyond is why what, data of class c, is not read for a run whose models
// accept data up to top: read, it could be sent to none of them.
func Beyond(what string, c, top Class) error {
	return fmt.Errorf("%s is %s data, and the models this run may use accept data up to %s, so it would be read "+
		"and could be sent to none of them; a gateway route declared to accept it (quilzo gateway route add NAME "+
		"... --accepts %s) lets a run read it", what, c, top, c)
}
