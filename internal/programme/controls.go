// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"fmt"

	"github.com/quilzo/quilzo/internal/register"
)

// Controls, and what they are mapped to.
//
// A control is what the organisation does; a mapping says how it relates
// to a requirement, in one of NIST IR 8477's five relationships, with why.
// A mapping without a relation would be a line drawn between two boxes, and
// the register refuses one: the relation is what says whether passing the
// control is all of the requirement or part of it.

// AddControl writes a control.
func (p *Programme) AddControl(by register.Actor, c register.Control) (register.ID, register.Receipt, error) {
	id, err := register.IDOf(c)
	if err != nil {
		return "", register.Receipt{}, err
	}
	rc, err := p.Reg.Put(by, "the control "+c.Ref, c)
	return id, rc, err
}

// Judgement is how a person says a control relates to a requirement.
type Judgement struct {
	// Control, Framework and Ref name the two, as they are filed.
	Control, Framework, Ref string
	Relation                register.Relation
	// Why is the rationale, and Remainder what is left uncovered by a
	// relation that is a part of the requirement.
	Why, Remainder string
}

// MapControl writes how a control relates to a requirement, and why, as the
// judgement of by, now. The words are kept in the register's side store and
// the mapping holds their digests. The same judgement again writes nothing:
// it is still the one made when it was made.
func (p *Programme) MapControl(by register.Actor, j Judgement) (register.ID, register.Receipt, error) {
	control, framework, ref := j.Control, j.Framework, j.Ref
	v, err := p.Reg.At("")
	if err != nil {
		return "", register.Receipt{}, err
	}
	cid, err := named(v, register.KindControl, register.Local, control)
	if err != nil {
		return "", register.Receipt{}, err
	}
	rid, err := register.DeriveID(register.KindRequirement, framework, ref)
	if err != nil || !has(v, rid) {
		return "", register.Receipt{}, fmt.Errorf("%w: the programme holds no requirement %s of %s", register.ErrNotFound,
			clip(ref), clip(framework))
	}
	if err := checkWords(j.Why); err != nil {
		return "", register.Receipt{}, fmt.Errorf("%w: %v", register.ErrInvalid, err)
	}
	m := register.Mapping{From: cid, To: rid, Relation: j.Relation, Rationale: TextOf(j.Why), Judged: by.Subject,
		On: register.TimeOf(p.now())}
	if j.Remainder != "" {
		m.Remainder = TextOf(j.Remainder)
	}
	if err := register.Validate(m); err != nil {
		return "", register.Receipt{}, err
	}
	id, err := register.IDOf(m)
	if err != nil {
		return "", register.Receipt{}, err
	}
	if e, err := v.Get(id); err == nil {
		if was := e.Record.(register.Mapping); was.Relation == m.Relation && was.Rationale == m.Rationale && was.Remainder == m.Remainder {
			m.Judged, m.On = was.Judged, was.On
		}
	}
	for _, words := range []string{j.Why, j.Remainder} {
		if words == "" {
			continue
		}
		if _, err := p.keepWords(by, register.KindMapping, words); err != nil {
			return "", register.Receipt{}, err
		}
	}
	rc, err := p.Reg.Put(by, fmt.Sprintf("the control %s mapped to %s %s", control, framework, ref), m)
	return id, rc, err
}
