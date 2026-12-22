// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// languagesHooks gives the Languages screen what the lang command does to a
// translation, each as the same function the command calls, with the person
// signed in as the caller.
func languagesHooks(root string, s *store.Store, on *admin.Languages) {
	on.Translations = func() ([]admin.Translation, error) {
		cfg, err := loadLocales(root)
		if err != nil || cfg == nil || s.GetRef(site.RefDraft) == "" {
			return nil, err
		}
		tree, err := translatable(s, site.RefDraft)
		if err != nil {
			return nil, err
		}
		notes, err := translationNotes(root, s, cfg, tree)
		if err != nil {
			return nil, err
		}
		var rows []admin.Translation
		for _, n := range notes {
			stored := cfg.Path(n.Page, n.Locale)
			t := admin.Translation{Page: n.Page, Locale: n.Locale, Stored: stored, Hash: tree[stored],
				Drafted: n.how(), Reviewer: n.Reviewer, Reviewed: n.Reviewed, Live: n.Live, Blocked: n.Blocked}
			for _, f := range n.Findings {
				t.Findings = append(t.Findings, admin.TranslationFinding{Key: f.Key(), Text: f.String(), Says: f.Says,
					Accepted: f.Accepted})
			}
			rows = append(rows, t)
		}
		return rows, nil
	}
	on.Translate = func(ctx context.Context, by admin.Actor, page string, l i18n.Locale) (string, error) {
		tr, err := translatePage(ctx, root, s, sessionCaller(by), page, l, false)
		if err != nil {
			return "", err
		}
		said := fmt.Sprintf("%s is drafted: %d of its sentences from the translation memory, %d by %s.",
			tr.Stored, tr.FromMemory, tr.FromModel, otherwise(tr.Model, "no model"))
		if tr.Untranslated > 0 {
			said += fmt.Sprintf(" %d left as they were, for a person to translate.", tr.Untranslated)
		}
		if len(tr.Findings) > 0 {
			said += fmt.Sprintf(" The glossary finds %d thing(s) in it, below.", len(tr.Findings))
		}
		return said, nil
	}
	on.Review = func(by admin.Actor, t admin.Translation, note string, seen []string) (string, error) {
		rv, err := reviewTranslation(root, s, sessionCaller(by), t.Page, t.Locale,
			reviewOptions{Note: note, Accept: true, Seen: seen, Hash: t.Hash, AIAct: true})
		if err != nil {
			return "", err
		}
		said := fmt.Sprintf("Reviewed: %s, as the draft has it now, is approved by %s.", rv.Stored, rv.By)
		if rv.AIAct {
			said += " You take editorial responsibility for publishing it (EU AI Act Article 50(4))."
		}
		if rv.Stale {
			said += fmt.Sprintf(" %s has changed since this was translated from it.", rv.Page)
		}
		return said, nil
	}
	on.AlsoReviewed = func(by admin.Actor, stored, hash, note string) (said, left string) {
		rv, left := reviewedAsTranslation(root, s, sessionCaller(by), stored, hash, note)
		if rv == nil {
			return "", left
		}
		return fmt.Sprintf("It is reviewed as a translation into %s too.", rv.Locale), left
	}
	on.SetReviewer = func(by admin.Actor, l i18n.Locale, name string) (string, error) {
		said, err := setReviewer(root, sessionCaller(by), l, strings.TrimSpace(name))
		if err != nil {
			return "", err
		}
		return said + ".", nil
	}
	on.ChangeGlossary = func(by admin.Actor, verb string, t i18n.Term) (string, error) {
		said, _, err := changeGlossary(root, sessionCaller(by), verb, t)
		if err != nil {
			return "", err
		}
		return said + ".", nil
	}
}
