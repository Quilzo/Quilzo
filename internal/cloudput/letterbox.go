// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// The letterbox is the small program beside the pages that takes what people
// send (internal/letterbox).

// Box is the letterbox of a web app.
type Box struct {
	// Name is the letterbox's own, BoxName of the pages'.
	Account, Name, App string
	// Place is where it keeps things: "eu", or empty for wherever is near. It
	// is chosen once.
	Place string
	// Sign is the public half of the key this computer signs with, for both of
	// its signatures (letterbox.SignKey).
	Sign []byte
	// Run is the module that is run, and Modules all there are, by name.
	Run     string
	Modules map[string]string
	// Pay is the secret that the payment company signs its word with, Push the
	// key that rings are signed with, and Model that it may ask a model. Each is
	// given to it only while it is needed.
	Pay, Push string
	Model     bool
}

// boxModules are those that every letterbox has.
var boxModules = []string{"box.js", "sign.js", "times.js"}

// whole is whether it is one that can be put there.
func (b Box) whole() bool {
	if b.Place != "" && b.Place != "eu" || len(b.Sign) != boxKey || b.Modules[b.Run] == "" {
		return false
	}
	for _, name := range boxModules {
		if b.Modules[name] == "" {
			return false
		}
	}
	return true
}

// boxKey is how long the key is that a letterbox knows this computer by: a
// point of P-384, and a key of ML-DSA-87.
const boxKey = 97 + 2592

// BoxSending is the step of putting it there, told to whoever waits.
const BoxSending = "Sending the letterbox"

const boxEnd = "-letterbox"

// BoxName is what the letterbox of the pages called name is called.
func BoxName(name string) string { return name + boxEnd }

var (
	errBoxLong = fmt.Errorf("that address is too long for web apps that people can write to: %d letters at most. Choose a shorter one", mostName)
	errBoxName = errors.New("that is not the name of a letterbox")
	errPlace   = errors.New("the letterbox was made to keep things in another part of the world, and that cannot be changed: " +
		"it would begin empty there. Take your web app down first, and put it online anew")
)

// isBoxName refuses what is no letterbox's name, so that the pages are never
// taken for it, and one that is too long, before anything is sent.
func isBoxName(name string) error {
	pages, ok := strings.CutSuffix(name, boxEnd)
	switch {
	case !ok:
		return errBoxName
	case len(pages) > mostName:
		return errBoxLong
	case !IsName(pages):
		return errName
	}
	return nil
}

// said is a word the program is given by name. Cloudflare wants it also where
// it is empty.
type said struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Text string `json:"text"`
}

// boxClass is the part of the program that keeps things, and boxChange the
// one change ever made to how. Cloudflare goes back to no version from before
// such a change, so there is never a second.
const (
	boxClass  = "Letterbox"
	boxChange = "v1"
)

// boxFlag gives the program the newer cryptography of Cloudflare's runtime.
// Without it there is no ML-DSA there, and the letterbox would take nobody for
// this computer (internal/letterbox/js/sign.js).
const boxFlag = "webcrypto_modern_algorithms"

// metadata describes it to Cloudflare. change is the last change made to what
// it keeps, "" for one that is new.
func (b Box) metadata(change string) ([]byte, error) {
	type migrations struct {
		New   string                `json:"new_tag"`
		Steps []map[string][]string `json:"steps"`
	}
	m := struct {
		Main       string      `json:"main_module"`
		Date       string      `json:"compatibility_date"`
		Flags      []string    `json:"compatibility_flags"`
		Bindings   []any       `json:"bindings"`
		Migrations *migrations `json:"migrations,omitempty"`
		// They are on where nobody says so, and keep the addresses of whoever
		// asks for a week.
		Logs struct {
			Enabled bool `json:"enabled"`
		} `json:"observability"`
		Tags []string `json:"tags"`
	}{Main: b.Run, Date: "2026-12-01", Flags: []string{boxFlag}, Tags: []string{"quilzo", Tag(b.App)},
		Bindings: []any{
			binding{Type: "durable_object_namespace", Name: "BOX", Class: boxClass},
			said{"plain_text", "APP", b.App},
			said{"plain_text", "PC", base64.StdEncoding.EncodeToString(b.Sign)},
			said{"plain_text", "PLACE", b.Place},
		}}
	for _, s := range []said{{"secret_text", "PAY", b.Pay}, {"secret_text", "PUSH", b.Push}} {
		if s.Text != "" {
			m.Bindings = append(m.Bindings, s)
		}
	}
	if b.Model {
		m.Bindings = append(m.Bindings, binding{Type: "ai", Name: "AI"})
	}
	if change == "" {
		m.Migrations = &migrations{boxChange, steps([]Migration{{Tag: boxChange, Classes: []string{boxClass}}})}
	}
	return json.Marshal(m)
}

// PutBox puts it there, or a newer one in its place, and answers with its
// address. What it keeps stays. Anything of it may be done twice.
func (c *Cloudflare) PutBox(ctx context.Context, b Box, say func(what string, done, of int64)) (at string, err error) {
	if err := isBoxName(b.Name); err != nil {
		return "", err
	}
	if !b.whole() {
		return "", errors.New("this is not a whole letterbox")
	}
	say(PagesAsking, 0, 0)
	before, err := c.boxThere(ctx, b)
	if err != nil {
		return "", err
	}
	was := ""
	if before != nil {
		if was, err = steady(ctx, func() (string, error) { return c.Running(ctx, b.Account, b.Name) }); err != nil {
			return "", err
		}
	}
	where, err := c.AddressOf(ctx, b.Account, b.Name, "")
	if err != nil {
		return "", err
	}
	say(BoxSending, 0, 0)
	if err := c.sendBox(ctx, b); err != nil {
		return "", err
	}
	if before != nil {
		// Until it is told to stop, the one before goes on answering, and it
		// knows another key where this computer is a new one.
		if _, err := steady(ctx, func() (struct{}, error) { return struct{}{}, c.AtOnce(ctx, b.Account, b.Name, was) }); err != nil {
			return "", err
		}
	}
	say(PagesOpening, 0, 0)
	_, err = steady(ctx, func() (struct{}, error) { return struct{}{}, c.Open(ctx, b.Account, b.Name) })
	return where.Site, err
}

// sendBox uploads it. Each try looks again at what is there: of one whose
// answer was lost, the change to what it keeps may have been made, and
// Cloudflare refuses to make it twice.
func (c *Cloudflare) sendBox(ctx context.Context, b Box) error {
	_, err := steady(ctx, func() (struct{}, error) {
		it, err := c.find(ctx, b.Account, b.Name, b.App)
		if err != nil {
			return struct{}{}, err
		}
		change := ""
		if it != nil {
			change = it.Migration
		}
		meta, err := b.metadata(change)
		if err != nil {
			return struct{}{}, err
		}
		parts := []formPart{{name: "metadata", kind: "application/json", body: meta}}
		for _, name := range slices.Sorted(maps.Keys(b.Modules)) {
			parts = append(parts, formPart{name: name, file: name, kind: "application/javascript+module", body: []byte(b.Modules[name])})
		}
		body, form, err := formOf(parts...)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, c.ask(ctx, http.MethodPut, "/accounts/"+b.Account+"/workers/scripts/"+b.Name, bytes.NewReader(body), form, nil)
	})
	return err
}

// boxThere is the letterbox that is there already, and refuses one that keeps
// its things in another place than b.
func (c *Cloudflare) boxThere(ctx context.Context, b Box) (*Script, error) {
	it, err := steady(ctx, func() (*Script, error) { return c.find(ctx, b.Account, b.Name, b.App) })
	if err != nil || it == nil {
		return nil, err
	}
	type settings struct{ Bindings []said }
	got, err := steady(ctx, func() (got settings, err error) {
		return got, c.ask(ctx, http.MethodGet, "/accounts/"+b.Account+"/workers/scripts/"+b.Name+"/settings", nil, "", &got)
	})
	if err != nil {
		return nil, err
	}
	for _, x := range got.Bindings {
		if x.Name == "PLACE" && x.Text != b.Place {
			return nil, errPlace
		}
	}
	return it, nil
}

// BoxThere says whether the app has one. name is the letterbox's own, as in
// Box. ErrTaken is one of another app.
func (c *Cloudflare) BoxThere(ctx context.Context, account, name, app string) (bool, error) {
	if err := isBoxName(name); err != nil {
		return false, err
	}
	it, err := steady(ctx, func() (*Script, error) { return c.find(ctx, account, name, app) })
	return it != nil && err == nil, err
}

// TakeBoxDown closes it and deletes it, and all it keeps. name is the
// letterbox's own, as in Box. One that is gone already is as good as deleted.
func (c *Cloudflare) TakeBoxDown(ctx context.Context, account, name, app string) error {
	there, err := c.BoxThere(ctx, account, name, app)
	if err != nil || !there {
		return err
	}
	if err := c.remove(ctx, account, name); err != nil {
		return err
	}
	if there, err = c.BoxThere(ctx, account, name, app); err == nil && there {
		return errStill
	}
	return err
}
