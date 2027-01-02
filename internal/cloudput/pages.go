// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Finished pages, and nothing that runs.
//
// What somebody made goes to their account as files: Cloudflare gives each one
// out as it is, and no program of ours is there to break into. Quilzo and all
// it keeps stay on the owner's computer.
//
// Nothing a visitor sees changes until the last call but one: the files go up
// first, and one call puts all of them in the place of the ones before.

// What Cloudflare takes on its free plan, for one set of pages.
const (
	MostFiles = 20000
	MostBytes = 25 << 20 // of one file
	// rulesMost is how long a list of headers or of moved addresses is.
	rulesMost = 100 << 10
)

// Pages is one set of finished pages and where it goes.
type Pages struct {
	Account, Name string
	// App marks what was put there from here, so that nothing else of the
	// account is ever replaced or taken away.
	App string
	// Files is the set, by address without its first slash.
	Files map[string][]byte
	// Headers and Redirects are Cloudflare's lists of those names.
	Headers, Redirects string
	// At is where it will be (Address): the pages name it themselves.
	At Address
	// Going is told just before everybody may see it: until then nothing at
	// that address has changed.
	Going func(Online) error
	// There is told when it is, before it is looked at.
	There func(Online) error
}

// Address is where a set of pages is to be.
type Address struct {
	Site string
	// Domain is the owner's own, or "".
	Domain string
	// Fresh is an address of an account that had none until now.
	Fresh bool
}

// AddressOf is the address of a name on an account, which is asked for one
// of its own when it has none.
func (c *Cloudflare) AddressOf(ctx context.Context, account, name, domain string) (Address, error) {
	if !isID(account) || !IsName(name) {
		return Address{}, errName
	}
	at := Address{Domain: domain}
	home, err := steady(ctx, func() (string, error) {
		// The account's own word stands in the address of everything it has,
		// so it is no app's name.
		word, fresh, err := c.Home(ctx, account, "app-"+random(6))
		at.Fresh = at.Fresh || fresh
		return word, err
	})
	if err != nil {
		return Address{}, err
	}
	at.Site = "https://" + name + "." + home + ".workers.dev"
	if domain != "" {
		at.Site = "https://" + domain
	}
	return at, nil
}

var errName = errors.New("the address is small letters, digits and dashes, like my-shop")

// Online is where a set of pages is.
type Online struct {
	Account string `json:"account"`
	Name    string `json:"name"`
	Site    string `json:"site"`
	// Build is the set's own mark and Version Cloudflare's name for it.
	Build   string `json:"build"`
	Version string `json:"version"`
}

// The steps of putting pages online, told to whoever waits.
const (
	PagesAsking  = "Asking Cloudflare"
	PagesSending = "Sending your pages"
	PagesOpening = "Opening the address"
	PagesLooking = "Looking whether it is there"
)

// asset is one file as Cloudflare counts it.
type asset struct {
	Hash string `json:"hash"`
	Size int    `json:"size"`
	kind string
	body []byte
}

// kinds are the endings Go's own table leaves to the computer it runs on: a
// Windows whose registry calls a stylesheet text/plain would have put the site
// online without one.
var kinds = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".json": "application/json; charset=utf-8", ".webmanifest": "application/manifest+json; charset=utf-8",
	".xml": "application/xml; charset=utf-8", ".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
	".ics": "text/calendar; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".svg": "image/svg+xml",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/x-icon", ".pdf": "application/pdf", ".woff2": "font/woff2", ".woff": "font/woff",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".wav": "audio/wav",
	".vtt": "text/vtt; charset=utf-8", ".wasm": "application/wasm", ".zip": "application/zip",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

// KindOf is what a file is given out as.
func KindOf(name string, body []byte) string {
	if name == "speculationrules.json" {
		return "application/speculationrules+json" // a browser takes no other
	}
	if k := kinds[strings.ToLower(path.Ext(name))]; k != "" {
		return k
	}
	return http.DetectContentType(body[:min(len(body), 512)])
}

func assetOf(name string, body []byte) asset {
	a := asset{Size: len(body), kind: KindOf(name, body), body: body}
	h := sha256.New()
	// Cloudflare keeps a file once by its hash, with the kind it first came as.
	h.Write([]byte(a.kind + "\n"))
	h.Write(body)
	a.Hash = hex.EncodeToString(h.Sum(nil))[:32]
	return a
}

// manifest is the set as Cloudflare is told of it, and its mark: the same
// files make the same one.
func (p Pages) manifest() (all map[string]asset, build string, err error) {
	if len(p.Files) == 0 {
		return nil, "", errors.New("there is nothing to put online yet")
	}
	if len(p.Files) > MostFiles {
		return nil, "", fmt.Errorf("this is %d files, and Cloudflare takes %d", len(p.Files), MostFiles)
	}
	if len(p.Headers) > rulesMost || len(p.Redirects) > rulesMost {
		return nil, "", errors.New("the list of moved addresses is longer than Cloudflare takes")
	}
	all = make(map[string]asset, len(p.Files))
	sum := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(p.Files)) {
		body := p.Files[name]
		if len(body) > MostBytes {
			return nil, "", fmt.Errorf("%s is %d MB, and Cloudflare takes files up to 25", name, len(body)>>20)
		}
		if clean := path.Clean("/" + name); name == "" || clean != "/"+name || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == '\\' || r == '?' || r == '#' }) {
			return nil, "", fmt.Errorf("%q is not an address a file can have", name)
		}
		a := assetOf(name, body)
		all["/"+name] = a
		fmt.Fprintf(sum, "%s\x00%s\n", name, a.Hash)
	}
	fmt.Fprintf(sum, "\x00%s\x00%s", p.Headers, p.Redirects)
	return all, hex.EncodeToString(sum.Sum(nil))[:16], nil
}

// Build is the set's mark, which is at BuildHeader of every page of it.
func (p Pages) Build() (string, error) {
	_, build, err := p.manifest()
	return build, err
}

// BuildHeader names the header that says which set a page is of.
const BuildHeader = "X-Build"

// Tag is the mark of one app of this computer's on a program there.
func Tag(app string) string { return "quilzo-app-" + app }

func isApp(app string) bool {
	return len(app) >= 16 && len(app) <= 40 && strings.Trim(app, "0123456789abcdef") == ""
}

// Marked is a program put there from a Quilzo that has another mark: another
// web app's, or this one's from another computer or from before a copy of it
// was opened. App is its mark.
type Marked struct{ App string }

func (m *Marked) Error() string {
	return "a web app of that name was put there with Quilzo before, from another computer or from before a copy was opened"
}
func (m *Marked) Is(err error) bool { return err == ErrTaken }

// find is the program of that name on the account, nil where there is none,
// and refuses one that is not this app's.
func (c *Cloudflare) find(ctx context.Context, account, name, app string) (*Script, error) {
	if !isID(account) || !IsName(name) || !isApp(app) {
		return nil, errName
	}
	all, err := c.Scripts(ctx, account)
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.ID == name {
			if slices.Contains(s.Tags, Tag(app)) {
				return &s, nil
			}
			for _, t := range s.Tags {
				if other, ok := strings.CutPrefix(t, Tag("")); ok && isApp(other) {
					return nil, &Marked{App: other}
				}
			}
			return nil, ErrTaken
		}
	}
	return nil, nil
}

// ours says whether the account has this app's pages under that name, and
// refuses what is not this app's, or is its letterbox: pages keep nothing, and
// what does would be lost with them.
func (c *Cloudflare) ours(ctx context.Context, account, name, app string) (there bool, err error) {
	it, err := steady(ctx, func() (*Script, error) { return c.find(ctx, account, name, app) })
	if err == nil && it != nil && it.Migration != "" {
		err = ErrTaken
	}
	return it != nil, err
}

// overTLS keeps visitors on https. Cloudflare answers http as well, and a host
// of files cannot send anybody on. So whoever comes that way gets what the page
// is made of over https, hears there that this address is https from now on,
// and stays on it with the first link or form.
const overTLS = "  Strict-Transport-Security: max-age=31536000\n" +
	"  Content-Security-Policy: upgrade-insecure-requests\n"

// PutPages puts the set online, in the place of the one before. say is told
// what is being done and how much of it is. With ErrSlow it is online and was
// not seen yet, and with ErrShut it is there and its address may not open.
func (c *Cloudflare) PutPages(ctx context.Context, p Pages, say func(what string, done, of int64)) (Online, error) {
	all, build, err := p.manifest()
	if err != nil {
		return Online{}, err
	}
	say(PagesAsking, 0, 0)
	if _, err := c.ours(ctx, p.Account, p.Name, p.App); err != nil {
		return Online{}, err
	}
	if p.At.Site == "" {
		return Online{}, errName
	}
	on := Online{Account: p.Account, Name: p.Name, Build: build, Site: p.At.Site}
	done, err := c.sendFiles(ctx, p.Account, p.Name, all, say)
	if err != nil {
		return Online{}, err
	}
	// Asked again just before: somebody may have taken the name meanwhile.
	if _, err := c.ours(ctx, p.Account, p.Name, p.App); err != nil {
		return Online{}, err
	}
	say(PagesOpening, 0, 0)
	meta, err := json.Marshal(map[string]any{
		"compatibility_date": "2026-12-01",
		"tags":               []string{"quilzo", Tag(p.App)},
		"annotations":        map[string]string{"workers/tag": build, "workers/message": "Put online with Quilzo"},
		"assets": map[string]any{"jwt": done, "config": map[string]string{
			// /about is answered from about/index.html as it is, with no detour.
			"html_handling": "drop-trailing-slash", "not_found_handling": "404-page",
			"_headers": p.Headers + "/*\n" + overTLS + "  " + BuildHeader + ": " + build + "\n", "_redirects": p.Redirects}},
	})
	if err != nil {
		return Online{}, err
	}
	body, kind, err := formOf(formPart{name: "metadata", kind: "application/json", body: meta})
	if err != nil {
		return Online{}, err
	}
	if p.Going != nil {
		if err := p.Going(on); err != nil {
			return Online{}, err
		}
	}
	at := "/accounts/" + p.Account + "/workers/scripts/" + p.Name
	if _, err := steady(ctx, func() (struct{}, error) {
		return struct{}{}, c.ask(ctx, http.MethodPut, at, bytes.NewReader(body), kind, nil)
	}); err != nil {
		return Online{}, err
	}
	if _, err := steady(ctx, func() (struct{}, error) { return struct{}{}, c.Open(ctx, p.Account, p.Name) }); err != nil {
		return on, fmt.Errorf("%w: %w", ErrShut, err)
	}
	if p.At.Domain != "" {
		if _, err := steady(ctx, func() (struct{}, error) {
			return struct{}{}, c.Attach(ctx, p.Account, p.Name, p.At.Domain)
		}); err != nil {
			return on, fmt.Errorf("%w: %w", ErrShut, err)
		}
	}
	// What it is called there, to go back to. Not knowing it costs only that.
	if v, err := steady(ctx, func() (string, error) { return c.Running(ctx, p.Account, p.Name) }); err == nil {
		on.Version = v
	}
	if p.There != nil {
		if err := p.There(on); err != nil {
			return on, err
		}
	}
	say(PagesLooking, 0, 0)
	if p.At.Fresh {
		// A name server asked too early for a new address remembers for half an
		// hour that there is none.
		if wait(ctx, Waits.Fresh) != nil {
			return on, ErrSlow
		}
	}
	return on, c.shows(ctx, on.Site, build)
}

// Waits are the pauses taken with Cloudflare, which a rehearsal makes short.
var Waits = struct {
	// Fresh is how long a new address is left alone before it is asked for,
	// and Look how long it is then asked whether it shows what was sent.
	Fresh, Look time.Duration
	// Pause is the first of those between two tries, and each is twice the
	// one before.
	Pause time.Duration
}{20 * time.Second, 4 * time.Minute, time.Second}

// ErrSlow is a set that is there, and was not seen at its address yet.
var ErrSlow = errors.New("your pages are at Cloudflare, and the address does not show them yet. That can take some minutes the first time")

// ErrShut is a set that is there, behind an address that was not opened.
var ErrShut = errors.New("your pages are at Cloudflare, and their address was not opened")

// shows waits until the address gives out this set. It is there all the same
// when that takes too long, or nobody waits for it: ErrSlow.
func (c *Cloudflare) shows(ctx context.Context, site, build string) error {
	err := again(ctx, Waits.Look, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, site+"/", nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "quilzo")
		req.Header.Set("Cache-Control", "no-cache")
		resp, err := c.Client.Do(req)
		if err != nil {
			return notYet{err}
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode != http.StatusOK || resp.Header.Get(BuildHeader) != build {
			return notYet{fmt.Errorf("the address answered %d", resp.StatusCode)}
		}
		return nil
	})
	if err != nil {
		return ErrSlow
	}
	return nil
}

// sendFiles sends what Cloudflare does not have yet, and answers with the mark
// that stands for the whole set.
func (c *Cloudflare) sendFiles(ctx context.Context, account, name string, all map[string]asset, say func(string, int64, int64)) (string, error) {
	type session struct {
		JWT     string `json:"jwt"`
		Buckets [][]string
	}
	list, err := json.Marshal(map[string]any{"manifest": all})
	if err != nil {
		return "", err
	}
	byHash := map[string]asset{}
	for _, a := range all {
		byHash[a.Hash] = a
	}
	// A mark lasts an hour. On a slow line a second or third time around sends
	// only what is still missing.
	for range 4 {
		s, err := steady(ctx, func() (s session, err error) {
			err = c.ask(ctx, http.MethodPost, "/accounts/"+account+"/workers/scripts/"+name+"/assets-upload-session",
				bytes.NewReader(list), "application/json", &s)
			return s, err
		})
		if err != nil {
			return "", err
		}
		if s.JWT == "" {
			return "", errors.New("Cloudflare did not say how to send the files")
		}
		var of int64
		for _, b := range s.Buckets {
			for _, h := range b {
				a, ok := byHash[h]
				if !ok {
					return "", errors.New("Cloudflare asked for a file that is not one of these")
				}
				of += int64(a.Size)
			}
		}
		if of == 0 && len(s.Buckets) == 0 {
			return s.JWT, nil
		}
		say(PagesSending, 0, of)
		done, err := c.sendBuckets(ctx, account, s.JWT, s.Buckets, byHash, func(n int64) { say(PagesSending, n, of) })
		if err != nil {
			if p := (*Problem)(nil); errors.As(err, &p) && (p.Status == http.StatusUnauthorized || p.Status == http.StatusForbidden) {
				continue // the mark ran out: ask for a new one
			}
			return "", err
		}
		if done != "" {
			return done, nil
		}
	}
	return "", errors.New("Cloudflare did not take all of the files. Try again: what is there already is not sent twice")
}

// sendBuckets sends each lot, three at a time.
func (c *Cloudflare) sendBuckets(ctx context.Context, account, jwt string, buckets [][]string, by map[string]asset, sent func(int64)) (string, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		done string
		bad  error
		n    int64
	)
	line := make(chan []string)
	for range min(3, len(buckets)) {
		wg.Go(func() {
			for b := range line {
				got, err := c.sendBucket(ctx, account, jwt, b, by)
				mu.Lock()
				if done = cmp.Or(done, got); bad == nil {
					bad = err
				}
				if err != nil {
					stop()
				} else {
					for _, h := range b {
						n += int64(by[h].Size)
					}
					sent(n) // one at a time, and never less than before
				}
				mu.Unlock()
			}
		})
	}
feed:
	for _, b := range buckets {
		select {
		case line <- b:
		case <-ctx.Done():
			break feed
		}
	}
	close(line)
	wg.Wait()
	if bad == nil {
		bad = context.Cause(ctx)
	}
	return done, bad
}

func (c *Cloudflare) sendBucket(ctx context.Context, account, jwt string, hashes []string, by map[string]asset) (string, error) {
	parts := make([]formPart, 0, len(hashes))
	for _, h := range hashes {
		a := by[h]
		parts = append(parts, formPart{name: h, file: h, kind: a.kind, body: []byte(base64.StdEncoding.EncodeToString(a.body))})
	}
	body, kind, err := formOf(parts...)
	if err != nil {
		return "", err
	}
	got, err := steady(ctx, func() (got struct {
		JWT string `json:"jwt"`
	}, err error) {
		as := *c
		as.token = jwt
		err = as.ask(ctx, http.MethodPost, "/accounts/"+account+"/workers/assets/upload?base64=true", bytes.NewReader(body), kind, &got)
		return got, err
	})
	return got.JWT, err
}

type formPart struct {
	name, file, kind string
	body             []byte
}

func formOf(parts ...formPart) ([]byte, string, error) {
	var out bytes.Buffer
	w := multipart.NewWriter(&out)
	for _, p := range parts {
		h := textproto.MIMEHeader{"Content-Type": {p.kind}}
		if p.file != "" {
			h.Set("Content-Disposition", multipart.FileContentDisposition(p.name, p.file))
		} else {
			h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": p.name}))
		}
		to, err := w.CreatePart(h)
		if err != nil {
			return nil, "", err
		}
		if _, err := to.Write(p.body); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return out.Bytes(), w.FormDataContentType(), nil
}

// steady asks again when the line was cut or Cloudflare was busy, five times
// in all. Everything asked through it may be done twice and come to the same.
func steady[T any](ctx context.Context, do func() (T, error)) (T, error) {
	pause := Waits.Pause
	for n := 1; ; n++ {
		got, err := do()
		if err == nil || n == 5 || ctx.Err() != nil {
			return got, err
		}
		p := (*Problem)(nil)
		if errors.As(err, &p) {
			switch {
			case p.Status == http.StatusTooManyRequests:
				pause = max(pause, min(p.After, time.Minute))
			case p.Status < 500:
				return got, err
			}
		}
		if err := wait(ctx, pause); err != nil {
			return got, err
		}
		pause *= 2
	}
}

// BackTo has an earlier set of this app's answer again.
func (c *Cloudflare) BackTo(ctx context.Context, on Online, app string) error {
	there, err := c.ours(ctx, on.Account, on.Name, app)
	if err != nil {
		return err
	}
	if !there || on.Version == "" {
		return errors.New("Cloudflare does not have that one any more. Put it online again from here")
	}
	if _, err := steady(ctx, func() (struct{}, error) {
		return struct{}{}, c.Back(ctx, on.Account, on.Name, on.Version)
	}); err != nil {
		return err
	}
	// Taking it down may have been cut off once the address was closed.
	if _, err := steady(ctx, func() (struct{}, error) { return struct{}{}, c.Open(ctx, on.Account, on.Name) }); err != nil {
		return err
	}
	return c.shows(ctx, on.Site, on.Build)
}

// TakeDown closes the address and takes this app's pages off the account. One
// that is gone already is as good as taken down.
func (c *Cloudflare) TakeDown(ctx context.Context, on Online, app string) error {
	there, err := c.ours(ctx, on.Account, on.Name, app)
	if err != nil || !there {
		return err
	}
	if err := c.remove(ctx, on.Account, on.Name); err != nil {
		return err
	}
	if there, err = c.ours(ctx, on.Account, on.Name, app); err == nil && there {
		return errStill
	}
	return err
}

var errStill = errors.New("Cloudflare still has it. Try once more")

// remove closes a program's address and then deletes it, with all it keeps.
func (c *Cloudflare) remove(ctx context.Context, account, name string) error {
	at := "/accounts/" + account + "/workers/scripts/" + name
	if _, err := steady(ctx, func() (struct{}, error) {
		return struct{}{}, c.send(ctx, http.MethodPost, at+"/subdomain", map[string]bool{"enabled": false, "previews_enabled": false}, nil)
	}); err != nil {
		return err
	}
	_, err := steady(ctx, func() (struct{}, error) {
		err := c.ask(ctx, http.MethodDelete, at+"?force=true", nil, "", nil)
		if p := (*Problem)(nil); errors.As(err, &p) && p.Status == http.StatusNotFound {
			err = nil
		}
		return struct{}{}, err
	})
	return err
}

// afterOf reads how long an answer asks to be left alone.
func afterOf(h http.Header) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After")))
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}
