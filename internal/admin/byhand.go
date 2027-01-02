// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"log"
	"time"

	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
)

// byHand records that a person changed a page in this interface, which is what
// the publish gate asks of every page: who wrote it, and whether a model did.
//
// Only a person gets here: nothing but a signed-in session reaches this
// interface. Nothing recorded it, so every page somebody corrected by hand
// was refused at Publish until they typed a reason for publishing it anyway,
// and the reason everybody has is that they wrote it. What a model wrote stays
// marked as part a model's (provenance.ByHand), and somebody who pastes in
// what one wrote elsewhere says so on the Provenance screen.
//
// The change is in the draft before this. When the record cannot be written
// the page is refused at Publish as it was, which is the safe way to fail, so
// the save is not reported as one that did not happen.
func (s *Server) byHand(p principal, was, now string) {
	if s.ChangeProvenance == nil {
		return
	}
	before := map[string]string{}
	if was != "" {
		var err error
		if before, err = site.PageIDsAt(s.Store, was); err != nil {
			log.Printf("who changed a page was not recorded: %v", err)
			return
		}
	}
	after, err := site.PageIDsAt(s.Store, now)
	if err != nil {
		log.Printf("who changed a page was not recorded: %v", err)
		return
	}
	var pages []string
	if err := s.ChangeProvenance(func(idx *provenance.Index) error {
		pages = idx.ByHand(before, after, p.Name, time.Now().Unix())
		return nil
	}); err != nil {
		log.Printf("who changed a page was not recorded: %v", err)
		return
	}
	for _, page := range pages {
		s.audit("provenance.set", pageResource(page), map[string]string{"by": p.Name, "how": "changed by hand"})
	}
}
