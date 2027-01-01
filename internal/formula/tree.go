// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package formula

import (
	"encoding/json"
	"time"
)

// twig is one part of a formula as a page reads it.
type twig struct {
	// Op is "number", "words" or "field", a sign (+ - * / = != < <= > >=,
	// minus, and, or, not), or the name of a function.
	Op string `json:"op"`
	// N is a number as a fraction of two whole ones, so that it stays exact.
	N []string `json:"n,omitempty"`
	// S is what the words say, or what the field is called. Words that say
	// nothing stand for a field nobody filled in.
	S string `json:"s,omitempty"`
	// D is the day that words name, where they name one.
	D string `json:"d,omitempty"`
	// Of is what a sign or a function works with.
	Of []twig `json:"of,omitempty"`
}

// Tree is a formula read, for a page that works it out by itself while this
// computer is off (testdata/formulas.json in internal/letterbox holds it to the
// same answers). A page is given no formula as it was written: reading one is
// done here, and only here.
func (f *Formula) Tree() json.RawMessage {
	b, _ := json.Marshal(f.root.twig()) // words, which always encode
	return b
}

func (p *part) twig() twig {
	t := twig{Op: p.op, S: p.s}
	if p.op == "number" {
		t.N = []string{p.n.Num().String(), p.n.Denom().String()}
	}
	if d := p.day(); !d.IsZero() {
		t.D = d.Format(time.DateOnly)
	}
	for _, a := range p.args {
		t.Of = append(t.Of, a.twig())
	}
	return t
}
