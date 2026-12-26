// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"github.com/quilzo/quilzo/internal/a2a"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/public"
)

// agentCard makes the card that tells other people's agents what the ones
// here do. A card names only agents that may run, and what an agent may do is
// known by the whole program. The public part on its own does not hold it
// (commandline.go), and there the card is one of the published files.
var agentCard func(root string, cfg *config.Config, st *public.Site) func() (a2a.Card, error)

func cardOfAgents(root string, cfg *config.Config, st *public.Site) func() (a2a.Card, error) {
	return func() (a2a.Card, error) {
		set, err := loadAgents(root)
		if err != nil {
			return a2a.Card{}, err
		}
		// Validated on the way out, by the public server, which serves
		// nothing for a card that does not validate: no card is a site
		// that is not discoverable, which is true and harmless; an
		// invalid one is a site that looks discoverable and breaks
		// whatever tried to use it. An error here is for a card that
		// could not be built, which is a fault; returning the
		// validation failure as one made it a 500, and a 500 stops
		// every static copy of the site.
		//
		// The site's own sentence leads the card's description: the
		// configured one, or the one `quilzo site --description`
		// gave this run, read when the card is asked for so the flag
		// is honoured too.
		return a2a.From(set.Agents, knownCapabilities(root), a2a.Options{
			SiteName:         cfg.Raw("site.name"),
			Description:      st.Description,
			BaseURL:          st.BaseURL,
			Version:          version,
			DocumentationURL: cfg.Raw("site.docs_url"),
			Provider:         cfg.Raw("site.provider"),
			ProviderURL:      cfg.Raw("site.provider_url"),
			TaskURL:          a2aTaskURL(cfg),
		}), nil
	}
}
