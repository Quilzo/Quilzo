// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/trade"
)

// What a shop says of itself at the foot of its pages (internal/trade), beside
// what every business does (businesscmd.go).

func shopCardPath(root string) string { return filepath.Join(root, "shop.json") }

// loadShopCard is the card, and nil where nobody saved one.
func loadShopCard(root string) (*trade.Card, error) {
	b, err := atomicfile.Read(shopCardPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := trade.Parse(b)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// shopRows is what stands at the foot of the pages, and nothing where nothing is
// sold or the card was never saved.
func shopRows(root string) []trade.Row {
	c, err := loadShopCard(root)
	if err != nil || c == nil {
		return nil
	}
	if goods, err := goodsFor(root); err != nil || len(goods) == 0 {
		return nil
	}
	d, err := loadBusiness(root)
	if err != nil || d == nil {
		return nil
	}
	return trade.Rows(*d, *c, siteName(root))
}

func shopKept(root string) (admin.ShopKept, error) {
	out := admin.ShopKept{Name: siteName(root)}
	d, err := loadBusiness(root)
	if d != nil {
		out.Details = *d
	}
	c, cerr := loadShopCard(root)
	if c != nil {
		out.Card, out.Set = *c, true
	}
	return out, errors.Join(err, cerr)
}

// saveShopCard keeps the details first: with them alone the card still says what
// is true, and the other way round it could name a number without its shop.
func saveShopCard(root string, pieces map[string]string, c trade.Card, caller *Caller) error {
	c, err := c.Checked()
	if err != nil {
		return err
	}
	if _, err := changeBusiness(root, pieces, caller); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(shopCardPath(root), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("business.shop", "/", audit.Success, nil))
}
