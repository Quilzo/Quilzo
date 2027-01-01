// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package cloudput puts Quilzo on its owner's own Cloudflare account and
// moves what they made on their computer there.
//
// It does it with a token the owner makes for this and may take back at once:
// it is held for as long as the work takes and written nowhere. What goes up
// is the program of this release, checked against the digest the release
// carries, and then the store, straight from here to the part of it nobody
// else reaches (cloud/move.js).
package cloudput

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// TokenLink opens Cloudflare's own page for making a token, with what it may
// do filled in: put programs there, and read which accounts and domains there
// are. It can do nothing with a bill, a member or another product.
const TokenLink = "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=" +
	"%5B%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C" +
	"%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%2C" +
	"%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%5D&accountId=*&zoneId=all&name=Quilzo"

// Cloudflare is an account's owner at Cloudflare's own interface.
type Cloudflare struct {
	// API is where that is.
	API    string
	Client *http.Client
	token  string
}

// With is Cloudflare for whoever made token.
func With(token string) (*Cloudflare, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("paste the key Cloudflare gave you")
	}
	if len(token) > 512 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("that is not a key from Cloudflare: copy it again, without anything around it")
	}
	return &Cloudflare{API: "https://api.cloudflare.com/client/v4", token: token,
		Client: fetch.Speaking("cloud", fetch.Public, 15*time.Minute)}, nil
}

// Problem is what Cloudflare answered instead of doing it.
type Problem struct {
	Status, Code int
	Said         string
	// At is what was asked, without the account.
	At string
	// After is how long it asks to be left alone.
	After time.Duration
}

// KeyEnded says whether Cloudflare no longer knows the key at all. It says so
// with 403 as well, the answer to a key it knows that may not do something,
// and then only the code tells the two apart.
func (p *Problem) KeyEnded() bool {
	return p.Status == http.StatusUnauthorized || p.Code == 9109 || p.Code == 1000 || p.Code == 6003 ||
		p.Code == 10000 && p.Status != http.StatusForbidden
}

// Exactly is what was asked and answered, for the record: what a person is
// told does not say at which step Cloudflare refused.
func (p *Problem) Exactly() string {
	return strings.TrimSpace(fmt.Sprintf("%s: %d, code %d. %s", p.At, p.Status, p.Code, p.Said))
}

func (p *Problem) Error() string {
	switch {
	case p.KeyEnded():
		return "Cloudflare does not accept this key. Make a new one and copy all of it"
	case p.Status == http.StatusForbidden:
		return "this token may not do that. Make one with the button above, which chooses what it needs"
	case p.Status == http.StatusTooManyRequests:
		return "Cloudflare is asked too often just now. Try again in a few minutes"
	case p.Status >= 500, p.Said == "" && p.Status/100 == 2:
		return "Cloudflare is busy or being mended just now. Try again in a few minutes"
	case p.Said == "":
		return fmt.Sprintf("Cloudflare answered %d and did not say why", p.Status)
	}
	return "Cloudflare says: " + p.Said
}

// ask makes one call and reads its result into out.
func (c *Cloudflare) ask(ctx context.Context, method, path string, body io.Reader, kind string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "quilzo")
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return unreached(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return unreached(err)
	}
	var said struct {
		Success bool
		Errors  []struct {
			Code    int
			Message string
		}
		Result json.RawMessage
	}
	if json.Unmarshal(raw, &said) != nil || !said.Success || resp.StatusCode/100 != 2 {
		p := &Problem{Status: resp.StatusCode, After: afterOf(resp.Header), At: method + " " + asked(path)}
		for i, e := range said.Errors {
			if i == 0 {
				p.Code = e.Code
			}
			p.Said = strings.TrimSpace(p.Said + " " + e.Message)
		}
		p.Said = plaintext.Clip(strings.Join(strings.Fields(p.Said), " "), 300, "…")
		return p
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(said.Result, out)
}

// asked is a path without its account and without what follows a "?".
func asked(path string) string {
	path, _, _ = strings.Cut(path, "?")
	if rest, ok := strings.CutPrefix(path, "/accounts/"); ok {
		if _, after, ok := strings.Cut(rest, "/"); ok {
			return "/" + after
		}
	}
	return path
}

func (c *Cloudflare) send(ctx context.Context, method, path string, what, out any) error {
	b, err := json.Marshal(what)
	if err != nil {
		return err
	}
	return c.ask(ctx, method, path, bytes.NewReader(b), "application/json", out)
}

// Account is one the token may use.
type Account struct{ ID, Name string }

// Accounts are those.
func (c *Cloudflare) Accounts(ctx context.Context) ([]Account, error) {
	var got []Account
	if err := c.ask(ctx, http.MethodGet, "/accounts?per_page=50", nil, "", &got); err != nil {
		return nil, err
	}
	if len(got) == 0 {
		return nil, errors.New("this key reaches no account. Make one with the link above, which chooses what it needs")
	}
	for _, a := range got {
		if !isID(a.ID) {
			return nil, errors.New("Cloudflare named an account in a way this does not know")
		}
	}
	return got, nil
}

// isID is one of Cloudflare's identifiers, which go into addresses.
func isID(s string) bool {
	return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == ""
}

// noAddress is what Cloudflare answers for an account that has none yet.
const noAddress = 10007

// Home is an account's own name under workers.dev, which every program there
// has its address below; one is taken for an account that has none, from want
// or from something near it.
func (c *Cloudflare) Home(ctx context.Context, account, want string) (home string, fresh bool, err error) {
	at := "/accounts/" + account + "/workers/subdomain"
	var got struct{ Subdomain string }
	err = c.ask(ctx, http.MethodGet, at, nil, "", &got)
	if p := (*Problem)(nil); err != nil && (!errors.As(err, &p) || p.Code != noAddress && p.Status != http.StatusNotFound) {
		return "", false, err
	}
	if got.Subdomain != "" {
		if !IsName(got.Subdomain) {
			return "", false, errors.New("Cloudflare gave this account an address this does not know")
		}
		return got.Subdomain, false, nil
	}
	for _, name := range []string{want, want + "-" + random(4), want + "-" + random(8)} {
		if err = c.send(ctx, http.MethodPut, at, map[string]string{"subdomain": name}, &got); err == nil {
			return cmp.Or(got.Subdomain, name), true, nil
		}
		// Taken by somebody else, or not allowed: the next is tried.
		if p := (*Problem)(nil); !errors.As(err, &p) || p.Status == http.StatusUnauthorized || p.Status == http.StatusForbidden {
			return "", false, err
		}
	}
	return "", false, err
}

// Script is a program on the account, and which of its changes to what it
// keeps were made.
type Script struct {
	ID        string
	Migration string `json:"migration_tag"`
	// Tags are its marks, among them the one of the app it is (Tag).
	Tags []string `json:"tags"`
}

// Scripts are the programs the account has.
func (c *Cloudflare) Scripts(ctx context.Context, account string) ([]Script, error) {
	var got []Script
	return got, c.ask(ctx, http.MethodGet, "/accounts/"+account+"/workers/scripts", nil, "", &got)
}

// Upload is a part under its name, and what it is told.
type Upload struct {
	Part Part
	Name string
	// Beside is what the other part is called, or "" while there is none.
	Beside string
	Vars   map[string]string
	// Secrets are kept by Cloudflare where nobody reads them again. What was
	// set before and is not named here stays.
	Secrets map[string]string
	// Migration is the last change made to what this one keeps, "" for one
	// that is new.
	Migration string
}

// binding is one thing a program is given by name.
type binding struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	Class      string `json:"class_name,omitempty"`
	Service    string `json:"service,omitempty"`
	Entrypoint string `json:"entrypoint,omitempty"`
	Text       string `json:"text,omitempty"`
}

func (u Upload) metadata() ([]byte, error) {
	m := map[string]any{
		"main_module":        u.Part.Main,
		"compatibility_date": u.Part.Date,
		// What Quilzo prints is kept, and no list of requests: their addresses
		// hold people's sign-in and share links, and who asked.
		"observability": map[string]any{"enabled": true, "logs": map[string]bool{"enabled": true, "invocation_logs": false}},
		"keep_bindings": []string{"secret_text"},
	}
	var given []binding
	for _, o := range u.Part.Objects.Bindings {
		given = append(given, binding{Type: "durable_object_namespace", Name: o.Name, Class: o.Class})
	}
	if u.Beside != "" {
		for _, s := range u.Part.Services {
			given = append(given, binding{Type: "service", Name: s.Binding, Service: u.Beside, Entrypoint: s.Entrypoint})
		}
	}
	for _, k := range sorted(u.Vars) {
		if u.Vars[k] != "" {
			given = append(given, binding{Type: "plain_text", Name: k, Text: u.Vars[k]})
		}
	}
	for _, k := range sorted(u.Secrets) {
		given = append(given, binding{Type: "secret_text", Name: k, Text: u.Secrets[k]})
	}
	m["bindings"] = given
	all := u.Part.Migrations
	from := slices.IndexFunc(all, func(x Migration) bool { return x.Tag == u.Migration }) + 1
	if u.Migration != "" && from == 0 {
		return nil, fmt.Errorf("%s was put there by a newer Quilzo than this one. Put it there again with that one", u.Name)
	}
	if from < len(all) {
		change := map[string]any{"new_tag": all[len(all)-1].Tag, "steps": steps(all[from:])}
		if u.Migration != "" {
			change["old_tag"] = u.Migration
		}
		m["migrations"] = change
	}
	return json.Marshal(m)
}

func steps(ms []Migration) []map[string][]string {
	var out []map[string][]string
	for _, m := range ms {
		out = append(out, map[string][]string{"new_sqlite_classes": m.Classes})
	}
	return out
}

// Put uploads a part. sent is told how much of it has gone.
func (c *Cloudflare) Put(ctx context.Context, account string, u Upload, sent func(int64)) error {
	meta, err := u.metadata()
	if err != nil {
		return err
	}
	r, w := io.Pipe()
	form := multipart.NewWriter(w)
	go func() { w.CloseWithError(write(form, meta, u.Part.Files, sent)) }()
	defer r.Close()
	return c.ask(ctx, http.MethodPut, "/accounts/"+account+"/workers/scripts/"+u.Name, r, form.FormDataContentType(), nil)
}

func write(form *multipart.Writer, meta []byte, files []File, sent func(int64)) error {
	p, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="metadata"`},
		"Content-Type": {"application/json"}})
	if err != nil {
		return err
	}
	if _, err := p.Write(meta); err != nil {
		return err
	}
	for _, f := range files {
		p, err := form.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {multipart.FileContentDisposition(f.Name, f.Name)}, "Content-Type": {f.kind()}})
		if err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		_, err = io.Copy(p, &told{in, sent})
		in.Close()
		if err != nil {
			return err
		}
	}
	return form.Close()
}

// told is a reader that says how much was read.
type told struct {
	io.Reader
	to func(int64)
}

func (t *told) Read(p []byte) (int, error) {
	n, err := t.Reader.Read(p)
	if t.to != nil && n > 0 {
		t.to(int64(n))
	}
	return n, err
}

// Running is the version of a program that answers now, "" for one that never
// ran.
func (c *Cloudflare) Running(ctx context.Context, account, name string) (string, error) {
	var got struct {
		Deployments []struct {
			Versions []struct {
				ID string `json:"version_id"`
			}
		}
	}
	err := c.ask(ctx, http.MethodGet, "/accounts/"+account+"/workers/scripts/"+name+"/deployments", nil, "", &got)
	if err != nil || len(got.Deployments) == 0 || len(got.Deployments[0].Versions) != 1 {
		return "", err
	}
	return got.Deployments[0].Versions[0].ID, nil
}

// AtOnce has what was just put there take the place of what is running. By
// itself Cloudflare lets one that is busy go on as it was for five minutes
// more, and who asks meanwhile is answered by it: whether the new one works, or
// by an office that does not know the link its owner was just given.
//
// was is what ran before. While that is still what Cloudflare names, it is
// asked again: the one before would be the one to take over.
func (c *Cloudflare) AtOnce(ctx context.Context, account, name, was string) error {
	var v string
	err := again(ctx, patience/6, func() (err error) {
		if v, err = c.Running(ctx, account, name); err == nil && (v == "" || v == was) {
			err = notYet{fmt.Errorf("Cloudflare does not name the new release of %s yet", name)}
		}
		return err
	})
	if err != nil {
		return err
	}
	return c.Back(ctx, account, name, v)
}

// Back has a version from before answer again, and at once. What the program
// keeps is not touched by it, and Cloudflare refuses one from before a change
// to that.
func (c *Cloudflare) Back(ctx context.Context, account, name, version string) error {
	return c.send(ctx, http.MethodPost, "/accounts/"+account+"/workers/scripts/"+name+"/deployments?force=true", map[string]any{
		"strategy": "percentage", "versions": []map[string]any{{"percentage": 100, "version_id": version}},
		"code_update_strategy": map[string]string{"mode": "immediate"}}, nil)
}

// Open gives a program its address under workers.dev.
func (c *Cloudflare) Open(ctx context.Context, account, name string) error {
	return c.send(ctx, http.MethodPost, "/accounts/"+account+"/workers/scripts/"+name+"/subdomain",
		map[string]bool{"enabled": true, "previews_enabled": false}, nil)
}

// Attach gives a program a domain of the owner's, which has to be one that
// Cloudflare looks after in the same account.
func (c *Cloudflare) Attach(ctx context.Context, account, name, host string) error {
	// The domain is the host's own or one above it.
	for zone := host; strings.Contains(zone, "."); _, zone, _ = strings.Cut(zone, ".") {
		var got []struct {
			ID, Name string
			Account  struct{ ID string }
		}
		if err := c.ask(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(zone), nil, "", &got); err != nil {
			return err
		}
		for _, z := range got {
			if z.Name == zone && z.Account.ID == account {
				return c.send(ctx, http.MethodPut, "/accounts/"+account+"/workers/domains", map[string]any{
					"hostname": host, "service": name, "zone_id": z.ID, "zone_name": z.Name,
					"environment": "production", "enabled": true, "previews_enabled": false}, nil)
			}
		}
	}
	return fmt.Errorf("%s is not a domain of this Cloudflare account. Add it there first (Domains, then "+
		"Add a domain), or go on without it and give it later", host)
}
