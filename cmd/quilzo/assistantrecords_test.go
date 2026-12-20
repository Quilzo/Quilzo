// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// A chatbot that reads a collection answers from its published records,
// and one that does not, does not.
func TestAChatbotAnswersFromRecords(t *testing.T) {
	root := demoStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	ask := func(collections string) assistant.Answer {
		t.Helper()
		args := []string{"add", "shop", "--title", "Shop"}
		if collections != "" {
			args = append(args, "--collections", collections)
		}
		_ = cmdAssistant(root, []string{"remove", "shop"})
		if err := cmdAssistant(root, args); err != nil {
			t.Fatal(err)
		}
		a, _ := loadAssistant(root, "shop")
		idx, err := assistantIndex(root, a)
		if err != nil {
			t.Fatal(err)
		}
		ans, err := assistant.Respond(context.Background(), a, idx, nil, "how big is the desk blotter?")
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}
	ans := ask("products")
	found := false
	for _, s := range ans.Sources {
		if s.Record != "" && s.Title == "Desk blotter" {
			found = true
			// Cited at its own page, where a visitor reads it.
			if s.Link() != "/product/desk-blotter" {
				t.Errorf("the record is cited at %q", s.Link())
			}
		}
	}
	if ans.Refused || !found || !strings.Contains(ans.Text, "600") {
		t.Fatalf("not answered from the record: %+v", ans)
	}
	for _, s := range ask("").Sources {
		if s.Record != "" {
			t.Fatal("a chatbot that reads no collection read a record")
		}
	}
}

// A chatbot tried here reads records as the site shows them: no field the
// listings leave out (the SKU), and no collection listed only on a page for
// members, which the owner is told when they declare it and when they list
// the chatbots.
func TestAChatbotTriedHereReadsRecordsAsTheSiteShowsThem(t *testing.T) {
	root := demoStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	stockists, _ := pages["stockists"].(map[string]any)
	stockists["members_only"] = true
	if _, err := site.SaveDraft(s, pages, "stockists for members", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	saved := w
	t.Cleanup(func() { w = saved })
	var said bytes.Buffer
	w = &out.Writer{Out: &said, Err: &bytes.Buffer{}}
	if err := cmdAssistant(root, []string{"add", "shop", "--title", "Shop", "--collections", "products,stockists"}); err != nil {
		t.Fatal(err)
	}
	const note = "stockists is on no public page, so the chatbot answers nothing from it"
	if !strings.Contains(said.String(), note) || strings.Contains(said.String(), "products is") {
		t.Errorf("declaring it said:\n%s", said.String())
	}
	said.Reset()
	if err := cmdAssistant(root, []string{"list"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), note) {
		t.Errorf("listing the chatbots said:\n%s", said.String())
	}
	a, _ := loadAssistant(root, "shop")
	idx, warnings, err := assistantKnowledge(root, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(warnings, note) {
		t.Errorf("the console is not told: %q", warnings)
	}
	products := 0
	for _, p := range idx.Passages {
		if strings.HasPrefix(p.Record, "stockists/") {
			t.Errorf("a record only members see is read: %+v", p)
		}
		if strings.HasPrefix(p.Record, "products/") {
			products++
			if strings.Contains(p.Text, "sku") {
				t.Errorf("a field no listing shows is read: %s", p.Text)
			}
		}
	}
	if products == 0 {
		t.Error("no product is read")
	}
}
