// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"fmt"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/pii"
)

// Guarded is a model reached without the gateway's routes (the single
// model an install configures with QUILZO_MODEL_URL) behind the same
// privacy guard: what may not leave is masked before the prompt does, and
// put back in the answer.
type Guarded struct {
	Model assist.Model
	// Personal says it may receive personal data.
	Personal bool
	// Accepts is the highest class of data it may be sent, as a route's
	// (Route.Accepts): empty is internal.
	Accepts    dataclass.Class
	OwnDomains []string
	OnMasked   func(counts map[string]int)
}

func (g Guarded) Name() string { return g.Model.Name() }

func (g Guarded) Complete(ctx context.Context, system, user string) (string, error) {
	out, _, err := g.CompleteMetered(ctx, system, user)
	return out, err
}

// mayTake refuses a call that carries data of a class above what the model
// was declared to accept.
func (g Guarded) mayTake(ctx context.Context) error {
	if floor := dataclass.Floor(ctx); !dataclass.Accepts(g.Accepts, floor) {
		return fmt.Errorf("%w: the configured model accepts data up to %s, and this call "+
			"carries %s data, which goes only to a gateway route declared to accept it (quilzo gateway route add "+
			"NAME ... --accepts %s)", ErrNoRoute, Route{Accepts: g.Accepts}.AcceptsClass(), floor, floor)
	}
	return nil
}

func (g Guarded) CompleteMetered(ctx context.Context, system, user string) (string, assist.Usage, error) {
	if err := g.mayTake(ctx); err != nil {
		return "", assist.Usage{}, err
	}
	mask := &pii.Masker{Allowed: g.OwnDomains, Secrets: codescan.SecretSpans}
	sys, usr, hidden := visible(system, user)
	sys, usr = mask.Mask(sys, g.Personal), mask.Mask(usr, g.Personal)
	var out string
	var used assist.Usage
	err := assist.Again(ctx, func() (err error) {
		if mm, ok := g.Model.(assist.Metered); ok {
			out, used, err = mm.CompleteMetered(ctx, sys, usr)
		} else if out, err = g.Model.Complete(ctx, sys, usr); err == nil {
			used = assist.Estimate(sys+usr, out)
		}
		return err
	})
	counts := mask.Masked()
	if hidden > 0 {
		counts["invisible"] = hidden
	}
	if len(counts) > 0 && g.OnMasked != nil {
		g.OnMasked(counts)
	}
	return mask.Restore(out), used, err
}
