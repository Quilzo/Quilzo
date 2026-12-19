// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Agents write pages at once, and each records that a model wrote its page.
// Each loaded the provenance index, set its own page and wrote back the
// whole, so all but the last lost their record, and a page a model wrote
// read as unrecorded, which the publish gate offers to waive as written by
// hand. Every one is kept now.
func TestPagesMarkedAtOnceAreAllMarked(t *testing.T) {
	root := newStoreWithDraft(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	const n = 12
	var names []string
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("page-%d", i)
		names = append(names, name)
		pages[name] = map[string]any{"title": name}
	}
	cid, err := site.SaveDraft(s, pages, "twelve pages", "dana")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			errs <- markAssisted(root, s, cid, []string{name}, map[string]bool{name: true},
				"a model", "write "+name, "dana")
		}(name)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	idx, err := loadProvenance(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, ok := idx.Get(name); !ok {
			t.Errorf("%s was written by a model and is not marked", name)
		}
	}
}
