// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/schema"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
	"github.com/quilzo/quilzo/internal/webhook"
	"github.com/quilzo/quilzo/internal/webimport"
)

// Features: a set of Quilzo's own blocks declared in one package, installed
// as one decision and taken back as one (see internal/feature).
//
// On disk, under features/:
//
//	installed/NAME.json        what is installed, what it owns, its history
//	packages/NAME/DIGEST.json  every version installed or asked for, exactly
//	pending/ID.json            an install waiting for a second person
//
// Installing never publishes. Pages go to the draft, and a feature that
// would take a block somebody else made is refused rather than merged.

const featureContext = "quilzo/feature-package/v1"

func featuresDir(root string) string { return filepath.Join(root, "features") }

func featureInstalledPath(root, name string) string {
	return filepath.Join(featuresDir(root), "installed", name+".json")
}

func featurePackagePath(root, name, digest string) string {
	return filepath.Join(featuresDir(root), "packages", name, digest+".json")
}

func featurePendingPath(root, id string) string {
	return filepath.Join(featuresDir(root), "pending", id+".json")
}

func cmdFeature(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	rest := args[1:]
	switch args[0] {
	case "example":
		if err := noArguments(rest); err != nil {
			return err
		}
		_, err := os.Stdout.Write(feature.Example())
		return err
	case "ready":
		return featureReady(rest)
	case "check":
		return featureCheck(root, rest)
	case "install":
		return featureInstall(root, rest)
	case "approve":
		return featureDecide(root, rest, true)
	case "decline":
		return featureDecide(root, rest, false)
	case "pending":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return featurePendingList(root)
	case "proposals":
		return featureProposalsCmd(root, rest)
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return featureList(root)
	case "show":
		return featureShow(root, rest)
	case "remove":
		return featureRemove(root, rest)
	case "rollback":
		return featureRollback(root, rest)
	case "export":
		return featureExport(root, rest)
	case "capture":
		return featureCapture(root, rest)
	case "draft":
		return featureDraftCmd(root, rest)
	case "from":
		return featureFromCmd(root, rest)
	default:
		return errMisused{fmt.Errorf("unknown feature command %q; try example, ready, draft, from, check, install, approve, decline, "+
			"pending, proposals, list, show, remove, rollback, export or capture", args[0])}
	}
}

// featureReady lists the packages this program ships ready made, or prints
// one, as the file quilzo feature install takes.
func featureReady(args []string) error {
	switch len(args) {
	case 0:
		list := []map[string]string{}
		for _, r := range readyMade() {
			list = append(list, map[string]string{"name": r.p.Name, "version": r.p.Version, "title": r.p.Title, "about": r.about})
		}
		if w.JSON(list) {
			return nil
		}
		for _, r := range list {
			w.Human("%s%s%s %s: %s\n", bold, r["name"], reset, r["version"], r["about"])
		}
		w.Human("%squilzo feature ready NAME > FILE.json writes one to read, change and install%s\n", dim, reset)
		return nil
	case 1:
		r, ok := readyNamed(args[0])
		if !ok {
			return errNotFound{fmt.Errorf("%q is not a package it ships; quilzo feature ready lists them", args[0])}
		}
		if w.JSON(r.p) {
			return nil
		}
		body, err := json.MarshalIndent(r.p, "", "  ")
		if err != nil {
			return err
		}
		w.Human("%s\n", body)
		return nil
	}
	return errMisused{errors.New("usage: quilzo feature ready [NAME]")}
}

// featureChecks are the validations that need this installation.
func featureChecks(root string) feature.Checks {
	caps, kinds := knownCapabilities(root), customKinds(root)
	return feature.Checks{
		Agent: func(m agent.Manifest) error {
			if err := m.ValidateWith(caps, kinds); err != nil {
				return err
			}
			_, err := withSkills(root, m)
			return err
		},
		// A package's URLs are its webhooks' (feature.Package.Webhooks),
		// held to the rule every endpoint is registered by.
		URL:       webhook.CheckURL,
		EventType: webhook.KnownType,
	}
}

// readFeature reads and validates a package file, and checks its signature
// against published keys when keys are given.
func readFeature(root, path, keys string) (*feature.Package, []byte, error) {
	body, err := atomicfile.Read(path)
	if err != nil {
		return nil, nil, err
	}
	return readFeatureBytes(root, body, keys)
}

func readFeatureBytes(root string, body []byte, keys string) (*feature.Package, []byte, error) {
	p, err := feature.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	if err := p.Validate(featureChecks(root)); err != nil {
		return nil, nil, err
	}
	if keys != "" {
		if err := verifyFeature(p, keys); err != nil {
			return nil, nil, err
		}
	} else if p.Signature != nil {
		return nil, nil, fmt.Errorf("%w; give the publisher's keys with --keys head.pub.json "+
			"so the signature is checked rather than ignored", errSignedPackage)
	}
	return p, body, nil
}

// errSignedPackage is a signed package read with no keys to check it by.
// What can be done about that is the command line's to say with its flag,
// and another door's to say in its own words (propose_feature).
var errSignedPackage = errors.New("this package is signed")

func verifyFeature(p *feature.Package, keysPath string) error {
	if p.Signature == nil {
		return errors.New("--keys was given and the package is not signed")
	}
	var k publishedKeys
	body, err := atomicfile.Read(keysPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, &k); err != nil {
		return fmt.Errorf("%s is not a published key file: %w", keysPath, err)
	}
	ed, err1 := base64.StdEncoding.DecodeString(k.Ed25519)
	ml, err2 := base64.StdEncoding.DecodeString(k.MLDSA)
	if err1 != nil || err2 != nil {
		return errors.New("the published keys are not base64")
	}
	v, err := audit.NewHeadVerifier(ed, ml)
	if err != nil {
		return err
	}
	digest, err := p.Digest()
	if err != nil {
		return err
	}
	s := p.Signature
	if err := v.VerifyStatement(featureContext, []byte(digest), audit.Statement{
		KeyID: s.KeyID, Ed25519: s.Ed25519, MLDSA: s.MLDSA, Algorithms: s.Algorithms}); err != nil {
		return fmt.Errorf("the package's signature does not check out: %w", err)
	}
	return nil
}

// featureState reads every existing block's definition and owner.
func featureState(root string) (feature.State, map[string]*feature.Installed, error) {
	return featureStateWith(root, false)
}

// featureStateWith is featureState, with a site made by hand left for a
// site package to take over when takeSite is set.
func featureStateWith(root string, takeSite bool) (feature.State, map[string]*feature.Installed, error) {
	st := feature.State{Current: map[feature.Ref]json.RawMessage{}, Owner: map[feature.Ref]string{}, Taken: ownAddresses(root)}
	put := func(kind, name string, v any) {
		if b, err := json.Marshal(v); err == nil {
			st.Current[feature.Ref{Kind: kind, Name: name}] = b
		}
	}
	types, err := schema.Load(root)
	if err != nil {
		return st, nil, err
	}
	for name, t := range types.Registry.Types {
		put("type", name, t)
	}
	for name, t := range types.Collections {
		put("collection", name, feature.Collection{Name: name, Type: t})
	}
	listings, err := loadListings(root)
	if err != nil {
		return st, nil, err
	}
	for _, l := range listings.Listings {
		put("listing", l.Name, l)
	}
	forms, err := loadForms(root)
	if err != nil {
		return st, nil, err
	}
	for _, f := range forms.Forms {
		put("form", f.Name, f)
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return st, nil, err
	}
	if err := appDataState(root, installed, put); err != nil {
		return st, nil, err
	}
	pages, err := draftPages(root)
	if err != nil {
		return st, nil, err
	}
	for name, body := range pages {
		put("page", name, body)
	}
	menus, err := loadMenus(root)
	if err != nil {
		return st, nil, err
	}
	for _, m := range menus.Menus {
		put("menu", m.Name, m)
		for _, it := range m.Items {
			put(feature.MenuEntry, m.Name+"/"+it.ID, it)
		}
	}
	bots, err := assistant.Load(assistantsPath(root))
	if err != nil {
		return st, nil, err
	}
	for _, a := range bots.Assistants {
		put("chatbot", a.Name, a)
	}
	agents, err := loadAgents(root)
	if err != nil {
		return st, nil, err
	}
	for name, m := range agents.Agents {
		put("agent", name, m)
	}
	hooks, err := loadHooks(root)
	if err != nil {
		return st, nil, err
	}
	for _, e := range hooks.Endpoints {
		put("webhook", e.URL, feature.Webhook{URL: e.URL, Types: e.Types, Note: e.Note})
	}
	for name, in := range installed {
		for _, r := range in.Owns {
			st.Owner[r] = name
		}
	}
	if err := siteState(root, st, installed, takeSite); err != nil {
		return st, nil, err
	}
	// How the site takes bookings, as it is now: without the owner's feed,
	// which no package carries.
	if setup, err := loadBookingSetup(root); err != nil {
		return st, nil, err
	} else if setup != nil {
		setup.Feed = ""
		put(feature.BookingsRef.Kind, feature.BookingsRef.Name, setup)
	}
	// Which listing is the site's events, as it is now.
	if cfg, err := loadConfig(root); err == nil && cfg != nil {
		if name := strings.TrimSpace(cfg.Raw("site.events")); name != "" {
			put(feature.EventsRef.Kind, feature.EventsRef.Name, name)
		}
		if name := strings.TrimSpace(cfg.Raw("site.blog")); name != "" {
			put(feature.BlogRef.Kind, feature.BlogRef.Name, name)
		}
		// One person's own shop is the one they make now. In a team, what
		// somebody chose is not taken from them by an install.
		if name := strings.TrimSpace(cfg.Raw(catalogueKey)); name != "" && (st.Owner[feature.ShopRef] != "" || !isOnePersons(root)) {
			put(feature.ShopRef.Kind, feature.ShopRef.Name, name)
		}
	}
	// A role lives in the package that declared it, so what it is now is
	// read from the version installed.
	for _, in := range installed {
		if !ownsKind(in, "role") {
			continue
		}
		p, _, err := loadFeaturePackage(root, in.Name, in.Digest)
		if err != nil {
			return st, nil, fmt.Errorf("the roles of %s cannot be read: %w", in.Name, err)
		}
		for _, r := range p.Roles {
			put("role", p.FullName(r), r)
		}
	}
	return st, installed, nil
}

func ownsKind(in *feature.Installed, kind string) bool {
	for _, r := range in.Owns {
		if r.Kind == kind {
			return true
		}
	}
	return false
}

func loadInstalledFeatures(root string) (map[string]*feature.Installed, error) {
	out := map[string]*feature.Installed{}
	dir := filepath.Join(featuresDir(root), "installed")
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var in feature.Installed
		if err := loadJSON(filepath.Join(dir, e.Name()), &in); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out[in.Name] = &in
	}
	return out, nil
}

// featureCheck is `quilzo feature check FILE [--keys F]`: the card and the
// plan, changing nothing.
func featureCheck(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("feature check", flag.ContinueOnError)
	keys := fs.String("keys", "", "the publisher's head.pub.json, to check a signed package")
	fs.StringVar(&featureDesignDir, "templates", featureDesignDir, "the site's templates directory, for a site package")
	takeSite := fs.Bool("take-site", false, "as install would with --take-site")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo feature check FILE [--keys head.pub.json] [--templates DIR] [--take-site]")}
	}
	p, _, err := readFeature(root, pos[0], *keys)
	if err != nil {
		return err
	}
	st, installed, err := featureStateWith(root, *takeSite)
	if err != nil {
		return err
	}
	var owned []feature.Ref
	if in := installed[p.Name]; in != nil {
		owned = in.Owns
	}
	card, plan := cardHere(root, p), p.MakePlan(st, owned)
	if w.JSON(map[string]any{"card": card, "plan": plan}) {
		return nil
	}
	printFeatureCard(card)
	printFeaturePlan(plan)
	return nil
}

func printFeatureCard(c feature.Card) {
	w.Human("%s%s%s %s  %s\n", bold, c.Title, reset, c.Version, dim+c.Name+reset)
	w.Human("  %s\n", c.Purpose)
	if c.MadeBy != "" {
		w.Human("  %smade by %s%s\n", dim, c.MadeBy, reset)
	}
	section := func(title string, lines []feature.Line) {
		if len(lines) == 0 {
			return
		}
		w.Human("\n  %s%s%s\n", bold, title, reset)
		for _, l := range lines {
			mark := " "
			if l.Flag != "" && l.Flag != "public" {
				mark = yellow + "!" + reset
			}
			w.Human("  %s %s\n", mark, l.Text)
		}
	}
	section("Stores", c.Stores)
	section("Collects", c.Collects)
	section("Shows", c.Shows)
	section("Sends", c.Sends)
	section("Agents", c.Agents)
	section("Chatbots", c.Chatbots)
	section("Roles for the people who work in it", c.Roles)
	if len(c.Roles) > 0 {
		w.Human("    %snobody holds a role until somebody who grants access gives it to them%s\n", dim, reset)
	}
	who := "one person approves it"
	if c.Approvers == 2 {
		who = "two different people approve it"
	}
	w.Human("\n  risk %s%s%s: %s\n", bold, c.Risk, reset, who)
	for _, b := range c.Because {
		w.Human("    because %s\n", b)
	}
}

func printFeaturePlan(p feature.Plan) {
	w.Human("\n  %sWould change%s\n", bold, reset)
	for _, s := range p.Steps {
		w.Human("    %-7s %s\n", s.Action, s.Ref)
	}
	for _, c := range p.Conflicts {
		w.Human("  %s✗ %s%s\n", red, c, reset)
	}
	if len(p.Conflicts) > 0 {
		w.Human("  %sa feature only changes what it made; rename the block in the package, or remove the existing one%s\n",
			dim, reset)
	}
}

// featureInstall is `quilzo feature install FILE [--keys F]`.
func featureInstall(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("feature install", flag.ContinueOnError)
	keys := fs.String("keys", "", "the publisher's head.pub.json, to check a signed package")
	rowsPath := fs.String("rows", "", "records to import into one of its collections, as quilzo feature from writes them")
	fs.StringVar(&featureDesignDir, "templates", featureDesignDir, "where a site package writes its look and layouts: the site's templates directory")
	takeSite := fs.Bool("take-site", false, "let a site package own a site whose name or look somebody set by hand; it is put back if the package is removed")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo feature install FILE [--keys head.pub.json] [--rows ROWS.json] [--templates DIR] [--take-site]")}
	}
	return installFeatureFileWith(root, pos[0], *keys, *rowsPath, *takeSite, resolveCaller(root, flagToken))
}

// readRows reads a rows file: {"collection": NAME, "records": [...]}.
func readRows(path string) (*feature.Rows, error) {
	if path == "" {
		return nil, nil
	}
	b, err := readBounded(path, 64<<20)
	if err != nil {
		return nil, err
	}
	var r feature.Rows
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s is not a rows file: %w", path, err)
	}
	if len(r.Records) == 0 {
		return nil, fmt.Errorf("%s holds no records", path)
	}
	if len(r.Records) > feature.MaxRows {
		return nil, fmt.Errorf("%s holds %d records; at most %d", path, len(r.Records), feature.MaxRows)
	}
	return &r, nil
}

// installFeatureFile installs a package file for a person.
func installFeatureFile(root, path, keys, rowsPath string, caller *Caller) error {
	return installFeatureFileWith(root, path, keys, rowsPath, false, caller)
}

// installFeatureFileWith is installFeatureFile, with a site made by hand
// left for a site package to take over when takeSite is set.
func installFeatureFileWith(root, path, keys, rowsPath string, takeSite bool, caller *Caller) error {
	if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
		return fmt.Errorf("features are installed and changed by whoever may install them: %w", err)
	}
	if caller.Kind == audit.KindAI {
		return errors.New("a feature is installed by a person. A model may draft a package; it may not install one")
	}
	p, body, err := readFeature(root, path, keys)
	if err != nil {
		return err
	}
	rows, err := readRows(rowsPath)
	if err != nil {
		return err
	}
	o, err := requestFeature(root, p, body, caller, false, takeSite, rows)
	return printOutcome(p, o, err, caller)
}

// featureOutcome is what asking for an install led to.
type featureOutcome struct {
	// Waiting is the request a second person decides, when there is one.
	Waiting *feature.Pending
	Card    feature.Card
	Plan    feature.Plan
	// Secrets are new webhooks' signing secrets, to show once to the
	// person who installed it and nowhere else.
	Secrets []string
	// Imported is how many records came in with it.
	Imported int
	// Alone is an install two people would approve, approved by the only
	// administrator there is.
	Alone bool
	// AloneRefused is why the only administrator did not approve it alone,
	// a moment after another administrator was removed, when that is why
	// it waits.
	AloneRefused string
}

// requestFeature installs at once when one approval is enough, and otherwise
// leaves the request for a second person. It prints nothing: the screen
// calls it too, and a secret printed here would land in the server's log.
func requestFeature(root string, p *feature.Package, body []byte, caller *Caller, rollback, takeSite bool, rows *feature.Rows) (featureOutcome, error) {
	var out featureOutcome
	if err := featureNeeds(root, caller, p); err != nil {
		return out, err
	}
	if rows == nil {
		var err error
		if rows, err = p.InTheShop(homeMoney(root)); err != nil {
			return out, err
		}
	}
	if rows != nil {
		if err := p.CheckRows(rows.Collection, rows.Records); err != nil {
			return out, err
		}
	}
	st, installed, err := featureStateWith(root, takeSite)
	if err != nil {
		return out, err
	}
	var owned []feature.Ref
	if in := installed[p.Name]; in != nil {
		owned = in.Owns
	}
	out.Plan = p.MakePlan(st, owned)
	out.Card = p.MakeCard()
	if len(out.Plan.Conflicts) > 0 {
		return out, fmt.Errorf("%s was not installed: %s", p.Name, strings.Join(out.Plan.Conflicts, "; "))
	}
	digest, err := p.Digest()
	if err != nil {
		return out, err
	}
	if err := keepFeaturePackage(root, p.Name, digest, body); err != nil {
		return out, err
	}
	// One administrator approves alone, as everywhere else two are asked
	// for: an install with one is not left unable to install a contact
	// form, and the record says the decision was made alone.
	out.Alone = out.Card.Approvers >= 2 && onlyAdministrator(root, caller.Name)
	if out.Card.Approvers >= 2 && !out.Alone {
		if rm := aloneRefusal(root, caller.Name, time.Now()); rm != nil {
			out.AloneRefused = refuseAlone(root, caller, rm, map[string]string{"feature": out.Card.Name}).Error()
		}
	}
	if out.Card.Approvers < 2 || out.Alone {
		if out.Alone {
			if err := recordE(root, caller.auditRecord("feature.approved", "/", audit.Success, map[string]string{
				"feature": out.Card.Name, "version": p.Version, "digest": digest[:16], "risk": out.Card.Risk,
				"alone": "true"})); err != nil {
				return out, err
			}
		}
		out.Secrets, err = applyFeature(root, p, digest, out.Plan, caller, []string{caller.Name}, "")
		if err == nil && rows != nil {
			out.Imported, err = putCheckedRecords(root, rows.Collection, rows.Records, caller)
		}
		return out, err
	}
	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		return out, err
	}
	pend := feature.Pending{ID: hex.EncodeToString(id), Name: p.Name, Version: p.Version, Digest: digest,
		RequestedBy: caller.Name, At: time.Now().UTC(), Card: out.Card, Plan: out.Plan, Rollback: rollback,
		TakeSite: takeSite}
	if err := os.MkdirAll(filepath.Dir(featurePendingPath(root, pend.ID)), 0o700); err != nil {
		return out, err
	}
	if rows != nil {
		pend.Rows, pend.RowsCollection = len(rows.Records), rows.Collection
		if err := saveJSON(featurePendingPath(root, pend.ID)+".rows", rows); err != nil {
			return out, err
		}
	}
	if err := saveJSON(featurePendingPath(root, pend.ID), pend); err != nil {
		return out, err
	}
	record(root, caller.auditRecord("feature.requested", "/", audit.Success, map[string]string{
		"feature": out.Card.Name, "version": p.Version, "digest": digest[:16], "risk": out.Card.Risk, "request": pend.ID}))
	out.Waiting = &pend
	return out, nil
}

// printOutcome is the command line's account of an install request.
func printOutcome(p *feature.Package, o featureOutcome, err error, caller *Caller) error {
	if err != nil {
		if len(o.Plan.Conflicts) > 0 {
			printFeaturePlan(o.Plan)
		}
		return err
	}
	if o.Waiting != nil {
		if w.JSON(o.Waiting) {
			return nil
		}
		printFeatureCard(o.Card)
		w.Human("\n%s needs a second person: quilzo feature approve %s, by somebody other than %s\n",
			p.Name, o.Waiting.ID, caller.Name)
		if o.AloneRefused != "" {
			w.Human("  %s%s%s\n", yellow, o.AloneRefused, reset)
		}
		return nil
	}
	// What was installed under --json, with each new webhook's key. This
	// wrote only for a person, so a script installing a feature that sends
	// to another server was answered with nothing, and the keys, shown once,
	// were shown to nobody.
	if w.JSON(featureInstalled{Installed: p.Name, Version: p.Version, Alone: o.Alone,
		Imported: o.Imported, Webhooks: webhookKeys(o.Secrets)}) {
		return nil
	}
	if o.Alone {
		w.Human("%syou are the only administrator, so this is approved as you make it; the record says so%s\n",
			yellow, reset)
	}
	w.Human("installed %s %s%s\n", p.Name, p.Version, map[bool]string{
		true: "; its pages are in the draft, and publishing them is the usual review"}[len(p.Pages) > 0])
	if o.Imported > 0 {
		w.Human("imported %d record(s)\n", o.Imported)
	}
	for _, sec := range o.Secrets {
		w.Human("webhook secret, shown once: %s\n", sec)
	}
	return nil
}

// featureInstalled is what --json answers for a feature installed, whether
// at once or on a second person's approval.
type featureInstalled struct {
	Installed string `json:"installed"`
	Version   string `json:"version"`
	// Alone is that the one administrator approved it as they made it.
	Alone       bool                `json:"alone"`
	RequestedBy string              `json:"requested_by,omitempty"`
	ApprovedBy  string              `json:"approved_by,omitempty"`
	Imported    int                 `json:"imported"`
	Webhooks    []map[string]string `json:"webhooks"`
	// secrets are new webhooks' "URL  KEY" lines, shown once to the
	// person who installed it, wherever they did.
	secrets []string
}

// webhookKeys are a feature's new webhooks and their keys, as --json gives
// them, from the "URL  KEY" lines a person is shown.
func webhookKeys(secrets []string) []map[string]string {
	keys := make([]map[string]string, 0, len(secrets))
	for _, s := range secrets {
		url, key, _ := strings.Cut(s, "  ")
		keys = append(keys, map[string]string{"url": url, "secret": key})
	}
	return keys
}

func keepFeaturePackage(root, name, digest string, body []byte) error {
	path := featurePackagePath(root, name, digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, body, 0o600)
}

func loadFeaturePackage(root, name, digest string) (*feature.Package, []byte, error) {
	body, err := atomicfile.Read(featurePackagePath(root, name, digest))
	if err != nil {
		return nil, nil, err
	}
	p, err := feature.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	if got, err := p.Digest(); err != nil || got != digest {
		return nil, nil, fmt.Errorf("the stored copy of %s %s no longer has the digest it was kept under", name, digest[:12])
	}
	return p, body, nil
}

// featureDecide is `quilzo feature approve ID --surface HASH` and `quilzo
// feature decline ID`. An approval at the console types back the hash of
// what installing does (installDecision); without it, the install is shown
// with its hash and nothing is approved. Declining needs no hash.
func featureDecide(root string, args []string, approve bool) error {
	verb := "approve"
	if !approve {
		verb = "decline"
	}
	args, err := designFlag("feature "+verb, args)
	if err != nil {
		return err
	}
	surface := ""
	if approve {
		if surface, args, err = surfaceFlag(args); err != nil {
			return err
		}
	}
	if len(args) != 1 {
		if approve {
			return errMisused{fmt.Errorf("usage: quilzo feature approve ID --surface HASH")}
		}
		return errMisused{fmt.Errorf("usage: quilzo feature decline ID")}
	}
	id, caller := args[0], resolveCaller(root, flagToken)
	if !approve {
		pend, err := declineFeature(root, id, caller)
		if err != nil {
			return err
		}
		if w.JSON(map[string]string{"declined": id, "feature": pend.Name, "version": pend.Version}) {
			return nil
		}
		w.Human("declined %s %s\n", pend.Name, pend.Version)
		return nil
	}
	pend, err := featureToApprove(root, id, caller)
	if err != nil {
		return err
	}
	if surface == "" {
		d, _, plan, _, err := installDecision(root, pend)
		if err != nil {
			return err
		}
		showInstall(pend, plan, d)
		return errBlocked{fmt.Errorf("nothing was approved: at the console an approval types back the hash " +
			"of what it approves, so that it is that install and nothing else")}
	}
	person, err := consolePerson(root, caller)
	if err != nil {
		return err
	}
	return printApproved(approveFeature(root, id, caller, person,
		approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest(surface), Verified: caller.Verified}}))
}

// printApproved says what an approved install did, at the console.
func printApproved(doc featureInstalled, err error) error {
	if doc.Installed == "" {
		return err
	}
	// Under --json, one document: what was installed, by whom, and each new
	// webhook's key. It is written however the records after it fared, as
	// the keys are for a person, and there is no asking for them again.
	if w.JSON(doc) {
		return err
	}
	for _, sec := range doc.secrets {
		w.Human("webhook secret, shown once: %s\n", sec)
	}
	if doc.Imported > 0 {
		w.Human("imported %d record(s)\n", doc.Imported)
	}
	if err != nil {
		return err
	}
	w.Human("installed %s %s, asked for by %s and approved by %s; its pages are in the draft\n",
		doc.Installed, doc.Version, doc.RequestedBy, doc.ApprovedBy)
	return nil
}

// featureToDecide is the install request id, when the caller may decide it
// now: they may install features, they are a person, and it has not lapsed.
func featureToDecide(root, id string, caller *Caller, verb string) (feature.Pending, error) {
	if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
		return feature.Pending{}, fmt.Errorf("features are installed and changed by whoever may install them: %w", err)
	}
	if caller.Kind == audit.KindAI {
		return feature.Pending{}, fmt.Errorf("a feature is %sd by a person", verb)
	}
	if !reFeatureID.MatchString(id) {
		return feature.Pending{}, errMisused{fmt.Errorf("%q is not a request id", id)}
	}
	var pend feature.Pending
	body, err := atomicfile.Read(featurePendingPath(root, id))
	if err != nil {
		return feature.Pending{}, errNotFound{fmt.Errorf("no request %s is waiting", id)}
	}
	if err := json.Unmarshal(body, &pend); err != nil {
		return feature.Pending{}, err
	}
	if time.Since(pend.At) > feature.PendingTTL {
		_ = os.Remove(featurePendingPath(root, id))
		_ = os.Remove(featurePendingPath(root, id) + ".rows")
		return feature.Pending{}, fmt.Errorf("request %s lapsed after %s; ask again", id, feature.PendingTTL)
	}
	return pend, nil
}

// featureToApprove is an install the caller may approve now: somebody
// other than whoever asked for it approves it.
func featureToApprove(root, id string, caller *Caller) (feature.Pending, error) {
	pend, err := featureToDecide(root, id, caller, "approve")
	if err != nil {
		return feature.Pending{}, err
	}
	if auth.SamePerson(caller.Name, pend.RequestedBy) {
		// Refused by the rule of two people, a gate, 3; it exited 1.
		return feature.Pending{}, errBlocked{fmt.Errorf("%s asked for this install, so somebody else approves it", pend.RequestedBy)}
	}
	return pend, nil
}

// installDecision is what approving a waiting install lets happen
// (waiting.InstallDecision): the package by its digest, checked again now,
// its card, the records imported with it, and what installing it does to
// the site as it is now. It returns the package, that plan and those
// records, which are what is then installed.
func installDecision(root string, pend feature.Pending) (approval.Decision, *feature.Package, feature.Plan, *feature.Rows, error) {
	fail := func(err error) (approval.Decision, *feature.Package, feature.Plan, *feature.Rows, error) {
		return approval.Decision{}, nil, feature.Plan{}, nil, err
	}
	p, _, err := loadFeaturePackage(root, pend.Name, pend.Digest)
	if err != nil {
		return fail(err)
	}
	// Checked again now: what is installed may have moved since the
	// request, and the approval is for what happens now.
	if err := p.Validate(featureChecks(root)); err != nil {
		return fail(err)
	}
	st, installed, err := featureStateWith(root, pend.TakeSite)
	if err != nil {
		return fail(err)
	}
	var owned []feature.Ref
	if in := installed[p.Name]; in != nil {
		owned = in.Owns
	}
	plan := p.MakePlan(st, owned)
	if len(plan.Conflicts) > 0 {
		return fail(fmt.Errorf("%s can no longer be installed: %s", p.Name, strings.Join(plan.Conflicts, "; ")))
	}
	var rows *feature.Rows
	rowsDigest := ""
	if pend.Rows > 0 {
		raw, err := atomicfile.Read(featurePendingPath(root, pend.ID) + ".rows")
		if err != nil {
			return fail(fmt.Errorf("the records %s imports cannot be read, so it is not installed: %w", p.Name, err))
		}
		rows = &feature.Rows{}
		if err := json.Unmarshal(raw, rows); err != nil {
			return fail(fmt.Errorf("the records %s imports do not read, so it is not installed: %w", p.Name, err))
		}
		sum := sha256.Sum256(raw)
		rowsDigest = "sha256:" + hex.EncodeToString(sum[:])
	}
	pend.Card = p.MakeCard()
	d, err := waitlist.InstallDecision(pend, plan, rowsDigest)
	if err != nil {
		return fail(err)
	}
	return d, p, plan, rows, nil
}

// approveFeature approves a waiting install as person, with their proof
// over what it is (installDecision), and installs exactly that. The
// document it returns names what was installed once it was, also when the
// records imported with it then failed.
func approveFeature(root, id string, caller *Caller, person approval.Person, proof approval.Proof) (featureInstalled, error) {
	pend, err := featureToApprove(root, id, caller)
	if err != nil {
		return featureInstalled{}, err
	}
	d, p, plan, rows, err := installDecision(root, pend)
	if err != nil {
		return featureInstalled{}, err
	}
	m, err := approvalsAt(root, caller)
	if err != nil {
		return featureInstalled{}, err
	}
	approved, err := m.Decide(person, d, proof)
	if err != nil {
		return featureInstalled{}, approvalErr(err)
	}
	secrets, err := applyFeature(root, p, pend.Digest, plan, caller, []string{pend.RequestedBy, caller.Name}, approved.Surface)
	if err != nil {
		return featureInstalled{}, err
	}
	doc := featureInstalled{Installed: p.Name, Version: p.Version, RequestedBy: pend.RequestedBy,
		ApprovedBy: caller.Name, Webhooks: webhookKeys(secrets), secrets: secrets}
	_ = os.Remove(featurePendingPath(root, id))
	if rows != nil {
		n, err := putCheckedRecords(root, rows.Collection, rows.Records, caller)
		if err != nil {
			return doc, fmt.Errorf("%s is installed, and its records were not imported: %w", p.Name, err)
		}
		_ = os.Remove(featurePendingPath(root, id) + ".rows")
		doc.Imported = n
	}
	return doc, nil
}

// declineFeature declines a waiting install: whatever it would do, it does
// not happen.
func declineFeature(root, id string, caller *Caller) (feature.Pending, error) {
	pend, err := featureToDecide(root, id, caller, "decline")
	if err != nil {
		return feature.Pending{}, err
	}
	if err := os.Remove(featurePendingPath(root, id)); err != nil {
		return feature.Pending{}, err
	}
	_ = os.Remove(featurePendingPath(root, id) + ".rows")
	record(root, caller.auditRecord("feature.declined", "/", audit.Success, map[string]string{
		"feature": pend.Name, "version": pend.Version, "request": id, "by": caller.Name}))
	return pend, nil
}

// showInstall prints a waiting install as its approver is shown it, and
// its hash.
func showInstall(pend feature.Pending, plan feature.Plan, d approval.Decision) {
	hash := d.Digest()
	if w.JSON(map[string]any{"request": pend.ID, "surface": hash, "shows": d.What}) {
		return
	}
	verb := "install"
	if pend.Rollback {
		verb = "go back to"
	}
	w.Human("%s%s%s asks to %s %s %s\n", bold, onOneLine(pend.RequestedBy), reset, verb, onOneLine(pend.Name), onOneLine(pend.Version))
	w.Human("  risk          %s\n", pend.Card.Risk)
	for _, b := range pend.Card.Because {
		w.Human("  two approve   because %s\n", onOneLine(b))
	}
	if pend.TakeSite {
		w.Human("  it takes over the site somebody set up by hand\n")
	}
	if pend.Rows > 0 {
		w.Human("  imports       %d record(s) into %s\n", pend.Rows, onOneLine(pend.RowsCollection))
	}
	for _, st := range plan.Steps {
		w.Human("  %-13s %s %s\n", st.Action, st.Ref.Kind, onOneLine(st.Ref.Name))
	}
	w.Human("  hash          %s\n", hash)
	w.Human("  %sto approve exactly this, type its hash back: quilzo feature approve %s --surface %s%s\n",
		dim, pend.ID, hash, reset)
}

var reFeatureID = lazyre.New(`^[0-9a-f]{12}$`)

// applyFeature performs a plan. Everything is checked before anything is
// written; the writes then go in dependency order, removals last.
// featureNeeds is what a package asks of whoever installs it beyond
// installing features: a package that declares agents is managing them, and
// one that sends to another system is an administrator's, as declaring
// either on its own would be.
func featureNeeds(root string, caller *Caller, p *feature.Package) error {
	if held, err := heldRolesChanged(root, p); err != nil {
		return err
	} else if len(held) > 0 {
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return fmt.Errorf("%s changes what people holding %s may do, which is granting access: %w",
				p.Name, strings.Join(held, ", "), err)
		}
	}
	for _, m := range p.Agents {
		if err := manageAgent(root, caller, m.Name); err != nil {
			return fmt.Errorf("%s declares the agent %s, and that takes managing it: %w", p.Name, m.Name, err)
		}
	}
	if len(p.AppData) > 0 || len(p.AppParts) > 0 {
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return fmt.Errorf("%s says who reads what people keep in an app, which is granting access: %w", p.Name, err)
		}
	}
	if len(p.Webhooks) > 0 || slices.ContainsFunc(p.Agents, func(m agent.Manifest) bool { return len(feature.SendsByItself(m)) > 0 }) {
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return fmt.Errorf("%s sends to other systems, which is an administrator's decision: %w", p.Name, err)
		}
	}
	return nil
}

func applyFeature(root string, p *feature.Package, digest string, plan feature.Plan, caller *Caller, by []string,
	approved register.Digest) ([]string, error) {
	if err := featureNeeds(root, caller, p); err != nil {
		return nil, err
	}
	// The programs its agents run are pinned as the agents are declared,
	// below. One that cannot be, missing here or not the file the package
	// names, is refused now, before anything is applied, rather than with
	// half of the package installed.
	if len(p.Agents) > 0 {
		declared, err := loadAgents(root)
		if err != nil {
			return nil, err
		}
		for _, m := range p.Agents {
			was := declared.Agents[m.Name].Program
			if prog := keepPin(was, m.Program); prog != nil && !sameProgram(was, prog) {
				if err := reviewProgram(m.Name, prog); err != nil {
					return nil, err
				}
			}
		}
	}
	act := map[feature.Ref]string{}
	for _, s := range plan.Steps {
		act[s.Ref] = s.Action
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return nil, err
	}
	prev := installed[p.Name]
	removing := func(kind string) []string {
		var out []string
		for _, s := range plan.Steps {
			if s.Action == feature.Remove && s.Ref.Kind == kind {
				out = append(out, s.Ref.Name)
			}
		}
		return out
	}
	changes := func(kind, name string) bool {
		a := act[feature.Ref{Kind: kind, Name: name}]
		return a == feature.Add || a == feature.Change
	}

	// Types and collections.
	types, err := schema.Load(root)
	if err != nil {
		return nil, err
	}
	for _, t := range p.Types {
		if changes("type", t.Name) {
			if err := types.Registry.Add(t); err != nil {
				return nil, err
			}
		}
	}
	for _, c := range p.Collections {
		if changes("collection", c.Name) {
			if err := types.BindCollection(c.Name, c.Type); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range removing("collection") {
		types.UnbindCollection(name)
	}
	for _, name := range removing("type") {
		if users := typeUsers(types, name); len(users) > 0 {
			return nil, fmt.Errorf("type %s is still used by %s, which this feature did not make", name, strings.Join(users, ", "))
		}
		delete(types.Registry.Types, name)
	}

	// Listings and forms.
	listings, err := loadListings(root)
	if err != nil {
		return nil, err
	}
	for _, l := range p.Listings {
		if changes("listing", l.Name) {
			_ = listings.Remove(l.Name)
			if err := listings.Add(l); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range removing("listing") {
		_ = listings.Remove(name)
	}
	forms, err := loadForms(root)
	if err != nil {
		return nil, err
	}
	for _, f := range p.Forms {
		if changes("form", f.Name) {
			kept := forms.Forms[:0]
			for _, g := range forms.Forms {
				if g.Name != f.Name {
					kept = append(kept, g)
				}
			}
			forms.Forms = kept
			if err := forms.Add(f); err != nil {
				return nil, err
			}
		}
	}
	if gone := removing("form"); len(gone) > 0 {
		kept := forms.Forms[:0]
		for _, g := range forms.Forms {
			if !slices.Contains(gone, g.Name) {
				kept = append(kept, g)
			}
		}
		forms.Forms = kept
	}

	// What its people keep in it, checked here and written with the rest.
	writeAppData, err := appDataChange(root, p, plan, prev, installed, caller)
	if err != nil {
		return nil, err
	}

	// Pages, staged into the draft together, against the commit they are
	// read from: written back with no base, an install lost every page
	// saved while it was checking and writing everything else
	// (site.SaveDraftOver).
	drafts, err := open(root)
	if err != nil {
		return nil, err
	}
	read, pages, err := draftOrLive(drafts)
	if err != nil {
		return nil, err
	}
	pagesChanged := false
	for _, pg := range p.Pages {
		if changes("page", pg.Name) {
			pages[pg.Name] = pg.Body
			pagesChanged = true
		}
	}
	for _, name := range removing("page") {
		delete(pages, name)
		pagesChanged = true
	}

	// Menus, checked against the pages they will point at.
	menus, err := loadMenus(root)
	if err != nil {
		return nil, err
	}
	owner := func(r feature.Ref) string {
		for name, in := range installed {
			if slices.Contains(in.Owns, r) {
				return name
			}
		}
		return ""
	}
	if err := writeMenus(menus, p, pages, act, owner); err != nil {
		return nil, err
	}
	for _, name := range removing(feature.MenuEntry) {
		in, id := feature.SplitMenuEntry(name)
		dropEntry(menus, in, id)
	}
	for _, name := range removing("menu") {
		_ = menus.Remove(name)
	}

	// Chatbots.
	bots, err := assistant.Load(assistantsPath(root))
	if err != nil {
		return nil, err
	}
	for _, a := range p.Chatbots {
		if changes("chatbot", a.Name) {
			if err := bots.Put(a); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range removing("chatbot") {
		bots.Remove(name)
	}

	// Webhooks: a new endpoint gets its own secret, shown once. The changes
	// are worked out here and made below to the endpoints as stored then.
	var secrets []string
	// Each endpoint a package adds, changes or takes away is recorded on its
	// own, as `quilzo webhook add` records one: an endpoint is somewhere this
	// organisation's events go, and a package installed from CI is not a
	// reason for that to go unseen by whoever watches webhooks.
	type hookChange struct{ action, url, types string }
	var hookChanges []hookChange
	// keys are the stored endpoints' signing keys, for the reference each
	// record carries (webhook.Ref): those it changes or takes away as they
	// were stored, and those it adds as they are stored now.
	keys := map[string]string{}
	var addHooks []webhook.Endpoint
	changeHooks := map[string]feature.Webhook{}
	for _, h := range p.Webhooks {
		switch act[feature.Ref{Kind: "webhook", Name: h.URL}] {
		case feature.Add:
			secret, err := webhook.NewSecret()
			if err != nil {
				return nil, err
			}
			addHooks = append(addHooks, webhook.Endpoint{URL: h.URL, Secret: secret, Types: h.Types, Note: h.Note})
			secrets = append(secrets, h.URL+"  "+secret)
			hookChanges = append(hookChanges, hookChange{"webhook.add", h.URL, strings.Join(h.Types, ",")})
		case feature.Change:
			changeHooks[h.URL] = h
			hookChanges = append(hookChanges, hookChange{"webhook.change", h.URL, strings.Join(h.Types, ",")})
		}
	}
	goneHooks := removing("webhook")
	for _, url := range goneHooks {
		hookChanges = append(hookChanges, hookChange{"webhook.remove", url, ""})
	}

	// Every agent's delegates exist, or arrive with the package, before
	// anything is written.
	if len(p.Agents) > 0 {
		declared, err := loadAgents(root)
		if err != nil {
			return nil, err
		}
		inPkg := map[string]bool{}
		for _, m := range p.Agents {
			inPkg[m.Name] = true
		}
		for _, m := range p.Agents {
			for _, d := range m.Delegates {
				if _, ok := declared.Agents[d]; !ok && !inPkg[d] {
					return nil, fmt.Errorf("agent %s hands work to %s, which is neither declared nor in the package", m.Name, d)
				}
			}
		}
		if len(orderAgents(p.Agents)) != len(p.Agents) {
			return nil, errors.New("the package's agents hand work to each other in a circle")
		}
	}

	// Pages pass the type gate before anything is written, with the new
	// types in place, so a page that does not satisfy its type stops the
	// install here rather than half way through it.
	if pagesChanged {
		if failures := types.Gate(pages); len(failures) > 0 {
			var b strings.Builder
			for _, f := range failures {
				fmt.Fprintf(&b, "\n  %s", f)
			}
			return nil, fmt.Errorf("the feature's pages do not satisfy their types, so nothing was installed:%s", b.String())
		}
	}

	// The writes.
	if err := types.Save(); err != nil {
		return nil, err
	}
	if err := saveListings(root, listings); err != nil {
		return nil, err
	}
	if err := saveForms(root, forms); err != nil {
		return nil, err
	}
	if err := saveMenus(root, menus); err != nil {
		return nil, err
	}
	if writeAppData != nil {
		if err := writeAppData(); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(turnOnAccounts(root, p, caller), turnOnReminders(root, p, caller)); err != nil {
		return nil, err
	}
	if len(addHooks) > 0 || len(changeHooks) > 0 || len(goneHooks) > 0 {
		if err := updateHooks(root, func(f *hookFile) error {
			kept := f.Endpoints[:0]
			for _, e := range f.Endpoints {
				keys[e.URL] = e.Secret
				if slices.Contains(goneHooks, e.URL) {
					continue
				}
				if h, ok := changeHooks[e.URL]; ok {
					e.Types, e.Note = h.Types, h.Note
				}
				kept = append(kept, e)
			}
			for _, e := range addHooks {
				if !slices.ContainsFunc(kept, func(x webhook.Endpoint) bool { return x.URL == e.URL }) {
					kept = append(kept, e)
				}
			}
			for _, e := range kept {
				keys[e.URL] = e.Secret
			}
			f.Endpoints = kept
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if err := assistant.Save(assistantsPath(root), bots); err != nil {
		return nil, err
	}
	if pagesChanged {
		s, err := open(root)
		if err != nil {
			return nil, err
		}
		if err := saveDraftOver(root, s, pages, "feature "+p.Name+" "+p.Version, caller.Name, read); err != nil {
			return nil, err
		}
		var written []string
		for _, pg := range p.Pages {
			if changes("page", pg.Name) {
				written = append(written, pg.Name)
			}
		}
		// The person who asked for the install answers for its pages.
		if err := markFeaturePages(root, s, p, digest, written, by[0]); err != nil {
			return nil, err
		}
	}
	// The records it brings, into the collections just bound to their
	// types, once (siteexport.go).
	if err := applyRecords(root, p, prev == nil, caller); err != nil {
		return nil, err
	}
	// Agents last among additions: a declaration is checked against what
	// exists, and an agent's sponsor is the person who approved it. One that
	// hands work to another goes after it.
	for _, m := range orderAgents(p.Agents) {
		switch act[feature.Ref{Kind: "agent", Name: m.Name}] {
		case feature.Add:
			if err := declareAgent(root, m, true, false, caller); err != nil {
				return nil, err
			}
		case feature.Change:
			// Widening was read on the card and approved with it.
			if err := declareAgent(root, m, false, true, caller); err != nil {
				return nil, err
			}
		}
	}
	if err := letJobsSend(root, p, act, caller, by); err != nil {
		return nil, err
	}
	for _, name := range removing("agent") {
		if err := withdrawAgent(root, name, caller); err != nil {
			return nil, err
		}
	}
	// Roles: whoever holds one that changed holds what it grants now, and
	// one the feature no longer declares is held by nobody.
	if err := reassignRoles(root, p, act, removing("role"), caller); err != nil {
		return nil, err
	}
	// How the site takes bookings: the setup the pages' booking sections
	// book from. Taken away, it stops new bookings; those made stand.
	switch a := act[feature.BookingsRef]; {
	case p.Bookings != nil && (a == feature.Add || a == feature.Change):
		if err := applyBookings(root, p, caller); err != nil {
			return nil, err
		}
	case len(removing(feature.BookingsRef.Kind)) > 0:
		if err := releaseBookings(root, p.Name, caller); err != nil {
			return nil, err
		}
	}
	// Which listing is the site's events. Taken away, the site has none:
	// the records stay, and the calendar answers nothing.
	switch a := act[feature.EventsRef]; {
	case p.Events != "" && (a == feature.Add || a == feature.Change):
		if err := setSiteEvents(root, p.Events, "feature "+p.Name, caller); err != nil {
			return nil, err
		}
	case len(removing(feature.EventsRef.Kind)) > 0:
		if err := setSiteEvents(root, "", "removed with feature "+p.Name, caller); err != nil {
			return nil, err
		}
	}
	// Which listing is the site's blog. Taken away, the site has none: the
	// posts stay, and their pages and the feed go with the listing.
	switch a := act[feature.BlogRef]; {
	case p.Blog != "" && (a == feature.Add || a == feature.Change):
		if err := setSiteBlog(root, p.Blog, "feature "+p.Name, caller); err != nil {
			return nil, err
		}
	case len(removing(feature.BlogRef.Kind)) > 0:
		if err := setSiteBlog(root, "", "removed with feature "+p.Name, caller); err != nil {
			return nil, err
		}
	}
	// What the site sells. Taken away, it sells nothing: the records stay, and
	// their pages and the lists go with the listing.
	switch a := act[feature.ShopRef]; {
	case p.Shop != "" && (a == feature.Add || a == feature.Change):
		if err := setSiteShop(root, p.Shop, "feature "+p.Name, caller); err != nil {
			return nil, err
		}
	case len(removing(feature.ShopRef.Kind)) > 0:
		if err := setSiteShop(root, "", "removed with feature "+p.Name, caller); err != nil {
			return nil, err
		}
	}
	// The site itself, last: the pages its menus point at are in the draft
	// by now, and a site that goes is put back as it was.
	switch a := act[feature.SiteRef]; {
	case p.Site != nil && (a == feature.Add || a == feature.Change):
		if err := applySite(root, p, a, caller); err != nil {
			return nil, err
		}
	case len(removing(feature.SiteRef.Kind)) > 0:
		if err := releaseSite(root, p.Name, caller); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	in := &feature.Installed{Name: p.Name, Version: p.Version, Digest: digest, Title: p.Title, At: now, By: by, Owns: p.Owned(plan)}
	if prev != nil {
		in.History = append([]feature.Version{{Version: prev.Version, Digest: prev.Digest, At: prev.At, By: prev.By}}, prev.History...)
		if len(in.History) > 20 {
			in.History = in.History[:20]
		}
	}
	if err := os.MkdirAll(filepath.Dir(featureInstalledPath(root, p.Name)), 0o700); err != nil {
		return nil, err
	}
	if err := saveJSON(featureInstalledPath(root, p.Name), in); err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, s := range plan.Steps {
		counts[s.Action]++
	}
	detail := map[string]string{"feature": strings.Clone(p.Name), "version": p.Version, "digest": digest[:16],
		"added": fmt.Sprint(counts[feature.Add]), "changed": fmt.Sprint(counts[feature.Change]),
		"removed": fmt.Sprint(counts[feature.Remove])}
	if len(by) > 1 {
		detail["by"] = by[0]
	}
	// The hash of what the second person approved, which the approval's
	// own record names with their evidence.
	if approved != "" {
		detail["surface"] = string(approved)
	}
	// What its card said, so the record shows how risky the install was
	// judged and how many people it took, not only how much it changed.
	card := p.MakeCard()
	detail["risk"], detail["approvers"] = card.Risk, fmt.Sprint(card.Approvers)
	if err := recordE(root, caller.auditRecord("feature.installed", "/", audit.Success, detail)); err != nil {
		return nil, err
	}
	pkg := p.Name
	for _, h := range hookChanges {
		// The host and a reference, as `quilzo webhook add` records an
		// endpoint, never the address (webhook.LogForm).
		d := map[string]string{"endpoint": webhook.LogForm(h.url), "feature": pkg,
			"endpoint_ref": webhook.Ref(webhook.Endpoint{URL: h.url, Secret: keys[h.url]})}
		if h.types != "" {
			d["types"] = h.types
		}
		if err := recordE(root, caller.auditRecord(h.action, "/", audit.Success, d)); err != nil {
			return nil, err
		}
	}
	return secrets, nil
}

// typeUsers is what still depends on a type: bound pages and collections.
func typeUsers(st *schema.Store, name string) []string {
	var out []string
	for page, t := range st.Bound {
		if t == name {
			out = append(out, "page "+page)
		}
	}
	for col, t := range st.Collections {
		if t == name {
			out = append(out, "collection "+col)
		}
	}
	sort.Strings(out)
	return out
}

// freeNames lets go of the types, collections and lists of these names that
// belong to nobody and hold nothing. A computer that stopped while a web app
// was made leaves them so, and with the name taken neither that one nor any
// other that sells could be made again. busy is the first that is somebody's:
// nothing goes then.
func freeNames(root string, names []feature.Ref) (busy *feature.Ref, err error) {
	st, _, err := featureState(root)
	if err != nil {
		return nil, err
	}
	types, err := schema.Load(root)
	if err != nil {
		return nil, err
	}
	set, err := loadListings(root)
	if err != nil {
		return nil, err
	}
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	tree, err := draftTree(s)
	if err != nil {
		return nil, err
	}
	holds := func(coll string) (bool, error) {
		if tree == "" {
			return false, nil
		}
		_, n, err := collection.List(s, tree, coll, collection.Query{Limit: 1})
		return n > 0, err
	}
	for _, r := range names {
		used := st.Owner[r] != ""
		switch r.Kind {
		case "type":
			for coll, of := range types.Collections {
				used = used || of == r.Name && !slices.Contains(names, feature.Ref{Kind: "collection", Name: coll})
			}
			for _, of := range types.Bound {
				used = used || of == r.Name
			}
		case "collection":
			has, err := holds(r.Name)
			if err != nil {
				return nil, err
			}
			used = used || has
		case "listing":
			if l, ok := set.Get(r.Name); ok {
				has, err := holds(l.Collection)
				if err != nil {
					return nil, err
				}
				used = used || has
			}
		default:
			used = true
		}
		if used {
			return &r, nil
		}
	}
	for _, r := range names {
		switch r.Kind {
		case "type":
			delete(types.Registry.Types, r.Name)
		case "collection":
			types.UnbindCollection(r.Name)
		case "listing":
			_ = set.Remove(r.Name)
		}
	}
	if err := types.Save(); err != nil {
		return nil, err
	}
	return nil, saveListings(root, set)
}

func featurePendingList(root string) error {
	pend, err := pendingFeatures(root)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"pending": pend}) {
		return nil
	}
	if len(pend) == 0 {
		w.Human("no feature is waiting for a second person\n")
		return nil
	}
	for _, p := range pend {
		w.Human("%s  %s %s  risk %s, asked by %s %s\n", p.ID, p.Name, p.Version, p.Card.Risk, p.RequestedBy,
			p.At.Format("2 Jan 15:04"))
	}
	return nil
}

func pendingFeatures(root string) ([]feature.Pending, error) {
	dir := filepath.Join(featuresDir(root), "pending")
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []feature.Pending
	for _, e := range ents {
		var p feature.Pending
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if loadJSON(filepath.Join(dir, e.Name()), &p) != nil || time.Since(p.At) > feature.PendingTTL {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

func featureList(root string) error {
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return err
	}
	var names []string
	for n := range installed {
		names = append(names, n)
	}
	sort.Strings(names)
	if w.Mode == out.JSON {
		list := []*feature.Installed{}
		for _, n := range names {
			list = append(list, installed[n])
		}
		w.JSON(map[string]any{"features": list})
		return nil
	}
	if len(names) == 0 {
		w.Human("no features installed\n")
		w.Human("  %squilzo feature example > f.json, edit it, then quilzo feature check f.json%s\n", dim, reset)
		return nil
	}
	for _, n := range names {
		in := installed[n]
		w.Human("%s%s%s %s  %s  %d blocks, by %s %s\n", bold, in.Name, reset, in.Version, in.Title, len(in.Owns),
			strings.Join(in.By, " and "), in.At.Format("2 Jan 2006"))
	}
	return nil
}

func featureShow(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo feature show NAME")}
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return err
	}
	in := installed[args[0]]
	if in == nil {
		return errNotFound{fmt.Errorf("no feature called %s is installed", args[0])}
	}
	p, _, err := loadFeaturePackage(root, in.Name, in.Digest)
	if err != nil {
		return err
	}
	card := p.MakeCard()
	if w.JSON(map[string]any{"installed": in, "card": card}) {
		return nil
	}
	printFeatureCard(card)
	w.Human("\n  %sOwns%s\n", bold, reset)
	pol, _ := loadPolicy(root)
	for _, r := range in.Owns {
		if r.Kind == "role" && pol != nil {
			who := holders(pol, r.Name)
			if len(who) == 0 {
				w.Human("    %s  %sheld by nobody%s\n", r, dim, reset)
			} else {
				w.Human("    %s  %sheld by %s%s\n", r, dim, strings.Join(who, ", "), reset)
			}
			continue
		}
		w.Human("    %s\n", r)
	}
	w.Human("\n  installed %s by %s\n", in.At.Format("2 Jan 2006 15:04"), strings.Join(in.By, " and "))
	for _, h := range in.History {
		w.Human("  %searlier %s, %s%s\n", dim, h.Version, h.At.Format("2 Jan 2006"), reset)
	}
	return nil
}

// featureRemove takes back everything a feature made. Records people
// entered stay: unbinding a collection leaves its records where they are.
func featureRemove(root string, args []string) error {
	args, err := designFlag("feature remove", args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo feature remove NAME")}
	}
	return removeFeature(root, args[0], resolveCaller(root, flagToken))
}

func removeFeature(root, name string, caller *Caller) error {
	if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
		return fmt.Errorf("features are installed and changed by whoever may install them: %w", err)
	}
	if caller.Kind == audit.KindAI {
		return errors.New("a feature is removed by a person")
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return err
	}
	in := installed[name]
	if in == nil {
		return errNotFound{fmt.Errorf("no feature called %s is installed", name)}
	}
	empty := &feature.Package{Format: feature.Format, Name: in.Name, Version: in.Version, Title: in.Title}
	plan := empty.MakePlan(feature.State{}, in.Owns)
	if _, err := applyFeature(root, empty, in.Digest, plan, caller, []string{caller.Name}, ""); err != nil {
		return err
	}
	if err := takeAway(root, keptInstalled+"/"+in.Name+".json"); err != nil {
		return err
	}
	record(root, caller.auditRecord("feature.removed", "/", audit.Success, map[string]string{
		"feature": in.Name, "version": in.Version, "blocks": fmt.Sprint(len(in.Owns))}))
	w.Human("removed %s: %d blocks taken back; page removals are in the draft, and records people entered are kept\n",
		in.Name, len(in.Owns))
	return nil
}

// featureRollback reinstalls the version before the current one, under the
// same approval rule as installing it.
func featureRollback(root string, args []string) error {
	args, err := designFlag("feature rollback", args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{errors.New("usage: quilzo feature rollback NAME")}
	}
	caller := resolveCaller(root, flagToken)
	p, o, err := rollbackFeature(root, args[0], caller)
	if p == nil {
		return err
	}
	return printOutcome(p, o, err, caller)
}

func rollbackFeature(root, name string, caller *Caller) (*feature.Package, featureOutcome, error) {
	if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
		return nil, featureOutcome{}, fmt.Errorf("features are installed and changed by whoever may install them: %w", err)
	}
	if caller.Kind == audit.KindAI {
		return nil, featureOutcome{}, errors.New("a feature is rolled back by a person")
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return nil, featureOutcome{}, err
	}
	in := installed[name]
	if in == nil {
		return nil, featureOutcome{}, errNotFound{fmt.Errorf("no feature called %s is installed", name)}
	}
	if len(in.History) == 0 {
		return nil, featureOutcome{}, fmt.Errorf("%s has no earlier version to go back to", in.Name)
	}
	p, body, err := loadFeaturePackage(root, in.Name, in.History[0].Digest)
	if err != nil {
		return nil, featureOutcome{}, err
	}
	if err := p.Validate(featureChecks(root)); err != nil {
		return nil, featureOutcome{}, fmt.Errorf("version %s no longer passes the checks: %w", p.Version, err)
	}
	o, err := requestFeature(root, p, body, caller, true, false, nil)
	return p, o, err
}

// featureExport is `quilzo feature export NAME [-o FILE] [--sign]`: the
// installed version, exactly, optionally signed with this installation's
// log keys.
func featureExport(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("feature export", flag.ContinueOnError)
	outPath := fs.String("o", "", "write to this file instead of standard output")
	sign := fs.Bool("sign", false, "sign it with this installation's log keys (Ed25519 and ML-DSA)")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo feature export NAME [-o FILE] [--sign]")}
	}
	installed, err := loadInstalledFeatures(root)
	if err != nil {
		return err
	}
	in := installed[pos[0]]
	if in == nil {
		return errNotFound{fmt.Errorf("no feature called %s is installed", pos[0])}
	}
	p, _, err := loadFeaturePackage(root, in.Name, in.Digest)
	if err != nil {
		return err
	}
	return writeFeature(root, p, *outPath, *sign)
}

func writeFeature(root string, p *feature.Package, outPath string, sign bool) error {
	p.Signature = nil
	if sign {
		signer, err := headSigner(root)
		if err != nil {
			return err
		}
		digest, err := p.Digest()
		if err != nil {
			return err
		}
		st, err := signer.SignStatement(featureContext, []byte(digest))
		if err != nil {
			return err
		}
		p.Signature = &feature.Signature{KeyID: st.KeyID, Ed25519: st.Ed25519, MLDSA: st.MLDSA, Algorithms: st.Algorithms}
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if toStdout(outPath) {
		_, err = os.Stdout.Write(b)
		return err
	}
	if err := atomicfile.Write(outPath, b, 0o644); err != nil {
		return err
	}
	if sign {
		w.Human("wrote %s, signed; whoever installs it checks it with --keys %s\n", outPath, headKeysPath(root))
	}
	return nil
}

// featureCapture is `quilzo feature capture NAME --title T --purpose P
// [--type A ...]`: a package made from blocks that already exist, so a
// feature somebody built by hand can be handed to another installation.
func featureCapture(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("feature capture", flag.ContinueOnError)
	title := fs.String("title", "", "what the feature is called")
	purpose := fs.String("purpose", "", "what it is for, in a sentence")
	version := fs.String("version", "1.0.0", "its version")
	outPath := fs.String("o", "", "write to this file instead of standard output")
	sign := fs.Bool("sign", false, "sign it with this installation's log keys")
	var types, cols, lists, forms, apps, pages, menus, bots, agents, hooks multiFlag
	fs.Var(&types, "type", "a content type; repeat for more")
	fs.Var(&cols, "collection", "a bound collection")
	fs.Var(&lists, "listing", "a listing")
	fs.Var(&forms, "form", "a form")
	fs.Var(&apps, "app-data", "what people keep in an app: how it is kept and who sees it, never what they wrote")
	fs.Var(&pages, "page", "a page from the draft")
	fs.Var(&menus, "menu", "a menu")
	fs.Var(&bots, "chatbot", "a chatbot")
	fs.Var(&agents, "agent", "an agent declaration")
	fs.Var(&hooks, "webhook", "a webhook, by URL; its secret is not included")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo feature capture NAME --title T --purpose P [--type A] [--collection C] " +
			"[--listing L] [--form F] [--app-data D] [--page P] [--menu M] [--chatbot B] [--agent A] [--webhook URL] [-o FILE] [--sign]")}
	}
	st, _, err := featureState(root)
	if err != nil {
		return err
	}
	p := &feature.Package{Format: feature.Format, Name: pos[0], Version: *version, Title: *title, Purpose: *purpose,
		Made: &feature.Made{By: resolveCaller(root, flagToken).Name, From: "captured from this installation", At: time.Now().UTC()}}
	get := func(kind, name string, into any) error {
		raw, ok := st.Current[feature.Ref{Kind: kind, Name: name}]
		if !ok {
			return errNotFound{fmt.Errorf("there is no %s %q", kind, name)}
		}
		return json.Unmarshal(raw, into)
	}
	for _, n := range types {
		var t schema.Type
		if err := get("type", n, &t); err != nil {
			return err
		}
		p.Types = append(p.Types, t)
	}
	for _, n := range cols {
		var c feature.Collection
		if err := get("collection", n, &c); err != nil {
			return err
		}
		p.Collections = append(p.Collections, c)
	}
	for _, n := range lists {
		var l listing.Listing
		if err := get("listing", n, &l); err != nil {
			return err
		}
		p.Listings = append(p.Listings, l)
	}
	for _, n := range forms {
		var f form.Form
		if err := get("form", n, &f); err != nil {
			return err
		}
		p.Forms = append(p.Forms, f)
	}
	for _, n := range apps {
		var c memberdata.Collection
		if err := get(kindAppData, n, &c); err != nil {
			return err
		}
		p.AppData = append(p.AppData, c)
	}
	for _, n := range pages {
		var body map[string]any
		if err := get("page", n, &body); err != nil {
			return err
		}
		p.Pages = append(p.Pages, feature.Page{Name: n, Body: body})
	}
	for _, n := range menus {
		var m menu.Menu
		if err := get("menu", n, &m); err != nil {
			return err
		}
		p.Menus = append(p.Menus, m)
	}
	for _, n := range bots {
		var a assistant.Assistant
		if err := get("chatbot", n, &a); err != nil {
			return err
		}
		p.Chatbots = append(p.Chatbots, a)
	}
	for _, n := range agents {
		var m agent.Manifest
		if err := get("agent", n, &m); err != nil {
			return err
		}
		p.Agents = append(p.Agents, m)
	}
	for _, n := range hooks {
		var h feature.Webhook
		if err := get("webhook", n, &h); err != nil {
			return err
		}
		p.Webhooks = append(p.Webhooks, h)
	}
	// Its rules for the agents that go with it, and for no other: an agent
	// or a token of this installation is nobody where the package lands.
	for i := range p.AppData {
		c := &p.AppData[i]
		c.Rules = slices.DeleteFunc(c.Rules, func(r memberdata.Rule) bool {
			kind, name, named := strings.Cut(r.Who, ":")
			return named && (kind != memberdata.Agent || !slices.Contains(agents, name))
		})
	}
	if err := p.Validate(featureChecks(root)); err != nil {
		return err
	}
	return writeFeature(root, p, *outPath, *sign)
}

// orderAgents puts each agent after the package agents it hands work to.
// Agents in a circle are left out, which the caller reports.
func orderAgents(ms []agent.Manifest) []agent.Manifest {
	inPkg := map[string]bool{}
	for _, m := range ms {
		inPkg[m.Name] = true
	}
	done := map[string]bool{}
	var out []agent.Manifest
	for len(out) < len(ms) {
		progressed := false
		for _, m := range ms {
			if done[m.Name] {
				continue
			}
			ready := true
			for _, d := range m.Delegates {
				ready = ready && (!inPkg[d] || done[d])
			}
			if ready {
				done[m.Name], progressed = true, true
				out = append(out, m)
			}
		}
		if !progressed {
			break
		}
	}
	return out
}

// featureHooks are the Make screen's reach into the feature store.
func featureHooks(root string, signedIn func(admin.Actor) *Caller) *admin.FeatureHooks {
	return &admin.FeatureHooks{
		Ready: func() []admin.ReadyFeature {
			var out []admin.ReadyFeature
			for _, r := range readyMade() {
				body, err := readyPackage(root, r.p)
				if err != nil {
					return nil
				}
				out = append(out, admin.ReadyFeature{Name: r.p.Name, Title: r.p.Title, About: r.about, Body: body})
			}
			return out
		},
		Installed: func() ([]feature.Installed, error) {
			m, err := loadInstalledFeatures(root)
			if err != nil {
				return nil, err
			}
			var out []feature.Installed
			for _, in := range m {
				out = append(out, *in)
			}
			sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
			return out, nil
		},
		Pending: func() ([]feature.Pending, error) { return pendingFeatures(root) },
		Check: func(body []byte, takeSite bool) (*feature.Package, feature.Card, feature.Plan, error) {
			return checkFeatureWith(root, body, takeSite)
		},
		Install: func(body []byte, rowsID string, takeSite bool, by admin.Actor) (string, []string, error) {
			caller := signedIn(by)
			if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
				return "", nil, err
			}
			p, body, err := readFeatureBytes(root, body, "")
			if err != nil {
				return "", nil, err
			}
			var rows *feature.Rows
			if rowsID != "" {
				if rows, err = readRows(featureDraftRowsPath(root, rowsID)); err != nil {
					return "", nil, fmt.Errorf("the spreadsheet's records are no longer here; read the file again: %w", err)
				}
			}
			o, err := requestFeature(root, p, body, caller, false, takeSite, rows)
			if err == nil && rowsID != "" {
				_ = os.Remove(featureDraftRowsPath(root, rowsID))
			}
			if o.Waiting != nil {
				return o.Waiting.ID, nil, err
			}
			return "", o.Secrets, err
		},
		Free: func(names []feature.Ref) (*feature.Ref, error) { return freeNames(root, names) },
		Draft: func(description string, by admin.Actor) ([]byte, []string, string, error) {
			ctx, cancel := drafting(context.Background())
			defer cancel()
			d, err := draftFeature(ctx, root, description, signedIn(by))
			if err != nil {
				return nil, nil, "", err
			}
			return d.Body, d.Notes, d.Invalid, nil
		},
		FromData: func(name string, data []byte, _ admin.Actor) ([]byte, string, int, string, []string, error) {
			in, err := inferFrom(root, name, data)
			if err != nil {
				return nil, "", 0, "", nil, err
			}
			body, err := json.MarshalIndent(in.Package, "", "  ")
			if err != nil {
				return nil, "", 0, "", nil, err
			}
			id, err := keepDraftRows(root, &feature.Rows{Collection: in.Collection, Records: in.Rows})
			if err != nil {
				return nil, "", 0, "", nil, err
			}
			return append(body, '\n'), id, len(in.Rows), in.Collection, in.Notes, nil
		},
		Decision: func(id string, by admin.Actor) (approval.Decision, feature.Plan, error) {
			pend, err := featureToApprove(root, id, signedIn(by))
			if err != nil {
				return approval.Decision{}, feature.Plan{}, err
			}
			d, _, plan, _, err := installDecision(root, pend)
			return d, plan, err
		},
		Approve: func(id string, person approval.Person, proof approval.Proof, by admin.Actor) ([]string, error) {
			doc, err := approveFeature(root, id, signedIn(by), person, proof)
			return doc.secrets, err
		},
		Decline: func(id string, by admin.Actor) error {
			_, err := declineFeature(root, id, signedIn(by))
			return err
		},
		Design: ownDesign,
		Site: func(ctx context.Context, b feature.SiteBrief, useModel bool, by admin.Actor) (admin.BuiltSite, error) {
			ctx, cancel := drafting(ctx)
			defer cancel()
			return forAdmin(buildSite(ctx, root, b, useModel, signedIn(by)))
		},
		Import: func(address, name string, pages int, pictures bool, by admin.Actor) ([]byte, []string, error) {
			// Bounded for a browser waiting on the answer; the command line
			// reads more.
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			if pages <= 0 || pages > webimport.MaxPages {
				pages = 40
			}
			b, _, err := importSite(ctx, root, address, name, pages, pictures, signedIn(by))
			if err != nil {
				return nil, nil, err
			}
			body, err := json.MarshalIndent(b.Package, "", "  ")
			return body, b.Notes, err
		},
		ImportFile: func(filename string, data []byte, where, name string, pictures bool, by admin.Actor) ([]byte, []string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			src, err := exportOf(filepath.Base(filename), data)
			if err != nil {
				return nil, nil, err
			}
			b, _, err := importExport(ctx, root, src, name, where, pictures, signedIn(by))
			if err != nil {
				return nil, nil, err
			}
			body, err := json.MarshalIndent(b.Package, "", "  ")
			return body, b.Notes, err
		},
		Proposals: func() ([]admin.Proposal, error) {
			list, err := proposals(root)
			if err != nil {
				return nil, err
			}
			out := make([]admin.Proposal, 0, len(list))
			for _, pr := range list {
				out = append(out, admin.Proposal{ID: pr.ID, Name: pr.Name, Version: pr.Version, Title: pr.Title,
					What: pr.What, By: pr.By, For: pr.For, At: pr.At, Notes: len(pr.Notes)})
			}
			return out, nil
		},
		Proposal: func(id string) ([]byte, string, []string, error) {
			body, pr, err := proposalBody(root, id)
			if err != nil {
				return nil, "", nil, err
			}
			from := fmt.Sprintf("Proposed by %s for %s: %s. Nothing is installed until you install it.",
				pr.By, pr.For, pr.What)
			return body, from, pr.Notes, nil
		},
		Dismiss:  func(id string, by admin.Actor) error { return dismissProposal(root, id, signedIn(by)) },
		NotBuilt: func() []feature.Wanted { return notBuilt(root, time.Now()) },
		Blanks: func() ([]string, map[string][]string, error) {
			pages, err := draftPages(root)
			if err != nil {
				return nil, nil, err
			}
			known, err := builderBlanks(root)
			if err != nil {
				return nil, nil, err
			}
			whats, on := siteBlanks(pages, known)
			return whats, on, nil
		},
		Fill: func(values map[string]string, by admin.Actor) (int, []string, error) {
			caller := signedIn(by)
			if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
				return 0, nil, err
			}
			return fillSite(root, values, caller)
		},
		OnlyAdmin: func(name string) bool { return onlyAdministrator(root, name) },
		Around:    func() feature.Around { return jobsAround(root) },
		Reader:    func() (string, bool) { return readerOfPeople(root) },
		LetRead:   func(shown string, by admin.Actor) error { return letReadPeople(root, shown, signedIn(by)) },
		Remove:    func(name string, by admin.Actor) error { return removeFeature(root, name, signedIn(by)) },
		Rollback: func(name string, by admin.Actor) (string, error) {
			_, o, err := rollbackFeature(root, name, signedIn(by))
			if o.Waiting != nil {
				return o.Waiting.ID, err
			}
			return "", err
		},
	}
}

// checkFeature reads a package and works out its card and its plan against
// what is installed, changing nothing.
func checkFeature(root string, body []byte) (*feature.Package, feature.Card, feature.Plan, error) {
	return checkFeatureWith(root, body, false)
}

// checkFeatureWith is checkFeature, planned as a site package taking over a
// site set up by hand would be when takeSite is set.
func checkFeatureWith(root string, body []byte, takeSite bool) (*feature.Package, feature.Card, feature.Plan, error) {
	p, _, err := readFeatureBytes(root, body, "")
	if err != nil {
		return nil, feature.Card{}, feature.Plan{}, err
	}
	st, installed, err := featureStateWith(root, takeSite)
	if err != nil {
		return nil, feature.Card{}, feature.Plan{}, err
	}
	var owned []feature.Ref
	if in := installed[p.Name]; in != nil {
		owned = in.Owns
	}
	return p, cardHere(root, p), p.MakePlan(st, owned), nil
}

// programCaller is a program presenting a token over HTTP, such as a CI job:
// a service, held to its token's role, path and limits.
func programCaller(tok auth.Token) *Caller {
	life, bound := tok.Assurance()
	return withActor(&Caller{Name: tok.Principal, Role: tok.Role, Scope: tok.Resource, Limits: tok.Scope,
		Kind: audit.KindService, Verified: true, Remote: true, Bound: bound, Life: life}, tok)
}

// featureProgram checks and installs packages for a program's token, under
// the same card, plan and approvals as the Make screen.
func featureProgram(root string) *admin.FeatureProgram {
	forbidden := func(err error) error { return fmt.Errorf("%w: %v", admin.ErrForbidden, err) }
	return &admin.FeatureProgram{
		Check: func(body []byte, tok auth.Token) (*feature.Package, feature.Card, feature.Plan, error) {
			if err := authorise(root, programCaller(tok), auth.ActView, "/"); err != nil {
				return nil, feature.Card{}, feature.Plan{}, forbidden(err)
			}
			return checkFeature(root, body)
		},
		Install: func(body []byte, tok auth.Token) (string, []string, error) {
			caller := programCaller(tok)
			if err := authorise(root, caller, auth.ActInstall, "/"); err != nil {
				return "", nil, forbidden(fmt.Errorf("features are installed by whoever may install them: %w", err))
			}
			if err := riskyNeedsProof(root, caller, auth.RoleAdmin); err != nil {
				return "", nil, forbidden(err)
			}
			p, body, err := readFeatureBytes(root, body, "")
			if err != nil {
				return "", nil, err
			}
			o, err := requestFeature(root, p, body, caller, false, false, nil)
			if o.Waiting != nil {
				return o.Waiting.ID, nil, err
			}
			return "", o.Secrets, err
		},
	}
}

// featureDraftRowsPath is where a spreadsheet's rows wait between reading
// it on the Make screen and installing the feature.
func featureDraftRowsPath(root, id string) string {
	return filepath.Join(featuresDir(root), "drafts", id+".rows.json")
}

// keepDraftRows keeps rows under a new id, readable only here, and clears
// out rows nobody installed within a day.
func keepDraftRows(root string, rows *feature.Rows) (string, error) {
	dir := filepath.Join(featuresDir(root), "drafts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	body, err := json.Marshal(rows)
	if err != nil {
		return "", err
	}
	return id, atomicfile.Write(featureDraftRowsPath(root, id), body, 0o600)
}
