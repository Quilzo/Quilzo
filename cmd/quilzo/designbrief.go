// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/designer"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/webimport"
)

// ownDesign is the design somebody brings, from what they said, the file
// they gave and the site they pointed at; nil when they brought none. A
// site's style sheets are read through the fetcher that refuses private
// addresses, for their manner alone.
func ownDesign(ctx context.Context, words, name string, body []byte, address string) (*feature.OwnDesign, error) {
	out := &feature.OwnDesign{}
	if len(body) > 0 {
		var err error
		if out, err = designer.Brought(name, body); err != nil {
			return nil, err
		}
	}
	if address = strings.TrimSpace(address); address != "" {
		css, err := webimport.Styles(ctx, address, importGetter())
		if err != nil {
			return nil, fmt.Errorf("the design at that address could not be read: %w", err)
		}
		m := theme.ReadManner(css)
		if m.Empty() && len(body) == 0 {
			return nil, fmt.Errorf("no colour, typeface or corner could be read from that address")
		}
		if out.Manner.Empty() {
			out.Manner, out.From = m, "a site they like"
			if u, err := url.Parse(address); err == nil {
				out.From += ", " + plaintext.Clip(u.Host, 80, "…")
			}
		}
	}
	out.Words = plaintext.Clip(strings.TrimSpace(plaintext.Clean(words)), feature.MaxDesignWords, "…")
	if out.Empty() {
		return nil, nil
	}
	return out, nil
}

// readDesignFile reads a design from a file named on the command line.
func readDesignFile(path string) ([]byte, error) {
	f, err := atomicfile.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, designer.MaxFile+1))
	if err == nil && len(b) > designer.MaxFile {
		err = fmt.Errorf("the design is larger than %d MB", designer.MaxFile>>20)
	}
	return b, err
}

// designSkill is the skill a look is decided by, as this site has it: one
// its owner changed or turned off is what it is here too.
func designSkill(root string) (how []string) {
	for _, f := range designer.Files {
		if says, err := skillStore(root).Open(f); err == nil {
			how = append(how, says)
		}
	}
	return how
}
