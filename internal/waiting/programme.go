// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package waiting

import (
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/untrusted"
)

// RecordScreen is the admin page a record of the security programme is read
// on: its own where its kind has one, and the register's page of any record
// where it has not.
func RecordScreen(kind register.Kind, id register.ID) string {
	switch kind {
	case register.KindRisk:
		return "/programme/risks/item/" + string(id)
	case register.KindException:
		return "/programme/exceptions/item/" + string(id)
	case register.KindDecision:
		return "/programme/decisions/item/" + string(id)
	case register.KindMetric:
		return "/programme/metrics/item/" + string(id)
	}
	return "/register/record/" + string(id)
}

// DueScreen is the page something due is decided on, or where what it is
// about is read.
func DueScreen(d programme.Due) string {
	switch d.Need {
	case programme.NeedApproval:
		return "/register/approvals/item/" + string(d.Record)
	case programme.NeedReview:
		return "/register/approvals/held/" + string(d.Record)
	}
	return RecordScreen(d.Kind, d.Record)
}

// OfProgramme is what a programme's record says has to be decided again.
// What waits for its approval is left out: it is a proposal, and Register
// lists it.
func OfProgramme(p *programme.Programme) ([]Due, error) {
	post, err := p.PostureOfRecord()
	if err != nil {
		return nil, err
	}
	var out []Due
	for _, d := range post.Due {
		spec, _ := register.SpecOf(string(d.Kind))
		item := Due{ID: string(d.Record), Why: d.Why, Act: auth.ActEditDraft, Resource: spec.Resource(),
			Href: DueScreen(d), Since: d.Since.At()}
		switch d.Need {
		case programme.NeedLapsed:
			item.What, item.Decide = "Decide what follows the exception "+d.Label, "quilzo exception show "+untrusted.Word(d.Ref, "REF")
		case programme.NeedWorse:
			item.What, item.Decide = "Decide the risk "+d.Label+" again", "quilzo risk show "+untrusted.Word(d.Ref, "REF")
		case programme.NeedBreach:
			item.What, item.Decide = "Decide about the metric "+d.Label, "quilzo metric show "+untrusted.Word(d.Ref, "NAME")
		case programme.NeedAgain:
			item.What, item.Decide = "Ask for "+d.Label+" to be approved again", "quilzo approval show "+string(d.Record)
		case programme.NeedReview:
			item.What, item.Decide = "Review what one person approved alone: "+d.Label, "quilzo approval show "+string(d.Record)
			item.Kind, item.Act = "review", auth.ActApprove
			for _, who := range d.Signers {
				item.Not = append(item.Not, p.Who(who))
			}
		default:
			continue
		}
		out = append(out, item)
	}
	return out, nil
}
