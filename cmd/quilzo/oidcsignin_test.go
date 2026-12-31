// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/oidc"
)

const firmTenant = "72f988bf-86f1-41af-91ab-2d7cd011db47"

func firmSetup(client string) *oidc.Setup {
	s := &oidc.Setup{Provider: "microsoft", Tenant: firmTenant, ClientID: client,
		RedirectURI: "https://cms.firm.example/auth/callback", Domains: []string{"firm.example"}}
	if err := s.Complete(); err != nil {
		panic(err)
	}
	return s
}

// standInProvider answers for every provider while up says so.
func standInProvider(t *testing.T, up *atomic.Bool) {
	t.Helper()
	was := discoverOIDC
	discoverOIDC = func(_ context.Context, issuer string, _ *fetch.Client) (*oidc.Provider, error) {
		if !up.Load() {
			return nil, errors.New("the identity provider cannot be reached")
		}
		return &oidc.Provider{Discovery: oidc.Discovery{Issuer: issuer}}, nil
	}
	t.Cleanup(func() { discoverOIDC = was })
}

func eventsNamed(t *testing.T, root, action string) []audit.Event {
	t.Helper()
	all, err := auditEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	var out []audit.Event
	for _, e := range all {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// The admin starts whatever becomes of the provider. It refused to without
// the client secret in its environment, so a store opened from a backup or
// put online never came up, and nor did any on the day its provider was
// down, though people had passkeys.
func TestTheAdminStartsWithoutItsProvider(t *testing.T) {
	root := connectStore(t)
	t.Setenv(oidcSecretEnv, "")
	if err := saveJSON(oidcPath(root), firmSetup("quilzo")); err != nil {
		t.Fatal(err)
	}
	// An address already taken is where a server that got as far as
	// listening stops.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	// In a process of its own: what the server keeps doing beside answering
	// would go on writing after the test.
	t.Setenv("HOME", t.TempDir())
	cmd := exec.Command(os.Args[0], "quilzo-main", "--root", root, "serve", "--addr", taken.Addr().String(), "--templates", t.TempDir())
	said, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(said), "in use") {
		t.Fatalf("with a provider and no client secret: %v\n%s", err, said)
	}
}

// Why nobody can sign in through the provider is said and recorded once,
// and it is tried again by itself.
func TestAProviderThatDoesNotAnswerIsTriedAgain(t *testing.T) {
	root := connectStore(t)
	t.Setenv(oidcSecretEnv, "")
	var up atomic.Bool
	standInProvider(t, &up)
	o := newOIDCSignIn(root)
	o.every = 20 * time.Millisecond

	if st := o.state(); st.Setup != nil || st.In != nil || st.Why != "" {
		t.Fatalf("with none set up: %+v", st)
	}
	cfg := firmSetup("quilzo")
	if err := saveJSON(oidcPath(root), cfg); err != nil {
		t.Fatal(err)
	}
	st := o.state()
	if st.In != nil || !st.NoSecret || !strings.Contains(st.Why, "client secret") {
		t.Fatalf("with no client secret: %+v", st)
	}
	if err := keepOIDCSecret(root, cfg, "s3cret-of-the-firm", human("dana")); err != nil {
		t.Fatal(err)
	}
	if st = o.state(); st.In != nil || st.NoSecret || !strings.Contains(st.Why, "cannot be reached") {
		t.Fatalf("with the provider down: %+v", st)
	}
	for i := 0; i < 5; i++ {
		time.Sleep(o.every)
		o.state()
	}
	up.Store(true)
	for end := time.Now().Add(10 * time.Second); st.In == nil && time.Now().Before(end); time.Sleep(o.every) {
		st = o.state()
	}
	if st.In == nil || st.In.Secret != "s3cret-of-the-firm" || st.Why != "" {
		t.Fatalf("the provider answers again, and nobody can sign in: %+v", st)
	}
	if got := eventsNamed(t, root, "signin.oidc.unavailable"); len(got) != 2 {
		t.Errorf("two troubles were recorded %d times", len(got))
	}
	if got := eventsNamed(t, root, "signin.oidc.ready"); len(got) != 1 {
		t.Errorf("working again was recorded %d times", len(got))
	}
	log, _ := os.ReadFile(auditPath(root))
	kept, _ := os.ReadFile(oidcSecretPath(root))
	if strings.Contains(string(log)+string(kept), "s3cret-of-the-firm") {
		t.Error("the client secret is in the log or in clear in the store")
	}

	// Removed, it is gone at once.
	if err := applySSO(root, dual.SSOChange{Remove: "oidc"}, human("dana"), nil); err != nil {
		t.Fatal(err)
	}
	if st = o.state(); st.Setup != nil || st.In != nil {
		t.Errorf("removed, and still there: %+v", st)
	}
	if _, err := os.Stat(oidcSecretPath(root)); !os.IsNotExist(err) {
		t.Errorf("the secret of a provider that was removed is kept: %v", err)
	}
}

// A client secret is sent to the provider it was given for and to no other.
func TestAClientSecretIsForItsOwnProvider(t *testing.T) {
	root := connectStore(t)
	t.Setenv(oidcSecretEnv, "")
	a, b := firmSetup("one"), firmSetup("two")
	if err := keepOIDCSecret(root, a, "secret-a", human("dana")); err != nil {
		t.Fatal(err)
	}
	if got, err := oidcSecret(root, a); err != nil || got != "secret-a" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := oidcSecret(root, b); err == nil {
		t.Fatalf("another application was given %q", got)
	}
	// Nor when the file is changed by hand to say so.
	f, _ := loadOIDCSecrets(root)
	f[oidcSecretFor(b)] = f[oidcSecretFor(a)]
	if err := saveJSON(oidcSecretPath(root), f); err != nil {
		t.Fatal(err)
	}
	if got, err := oidcSecret(root, b); err == nil {
		t.Fatalf("another application was given %q", got)
	}
	t.Setenv(oidcSecretEnv, "from-outside")
	if got, _ := oidcSecret(root, a); got != "from-outside" {
		t.Errorf("the environment does not win: %q", got)
	}
}

// Where people come back to follows the admin to its own address.
func TestWherePeopleComeBackToFollowsTheAdmin(t *testing.T) {
	root := connectStore(t)
	at := func(base string) {
		t.Helper()
		c, err := loadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Set("admin.base_url", base, "", ""); err != nil {
			t.Fatal(err)
		}
		if err := saveConfig(root, c); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ base, set, want string }{
		{"", "", ""},
		{"", "http://localhost:7777/auth/callback", "http://localhost:7777/auth/callback"},
		{"https://office.firm.workers.dev", "", "https://office.firm.workers.dev/auth/callback"},
		{"https://office.firm.workers.dev", "http://localhost:7777/auth/callback", "https://office.firm.workers.dev/auth/callback"},
		{"https://office.firm.workers.dev", "https://cms.firm.example/auth/callback", "https://cms.firm.example/auth/callback"},
	} {
		if c.base != "" {
			at(c.base)
		}
		if got := oidcRedirect(root, &oidc.Setup{RedirectURI: c.set}); got != c.want {
			t.Errorf("at %q with %q set: %q, not %q", c.base, c.set, got, c.want)
		}
	}
}

// Whoever holds a provider's key can sign anybody in as anybody, so one
// administrator does not name it alone; and one nobody has to use can be
// shut by one, on the day its key is stolen.
func TestAnIdentityProviderTakesTwoAdministrators(t *testing.T) {
	root, dana, lee := twoAdmins(t)
	t.Setenv(oidcSecretEnv, "")
	t.Setenv("QUILZO_TOKEN", dana)
	configure := func(more ...string) {
		t.Helper()
		if err := cmdOIDC(root, append([]string{"configure", "--provider", "microsoft", "--tenant", firmTenant, "--client-id", "quilzo",
			"--redirect-uri", "https://cms.firm.example/auth/callback", "--domain", "firm.example"}, more...)); err != nil {
			t.Fatal(err)
		}
	}
	configure("--required", "--break-glass", "boss@firm.example")
	if cfg, _ := loadOIDC(root); cfg != nil {
		t.Fatal("one administrator set up who can sign in")
	}
	r := waiting(t, root)
	if r.Kind != dual.SSO || !strings.Contains(r.What, "firm.example") || !strings.Contains(r.What, firmTenant) ||
		strings.Contains(r.What, "boss@") || r.Exempt() != "boss@firm.example" {
		t.Errorf("what is asked does not say whose word is taken, for whom: %+v", r)
	}
	// Its secret can be given while it waits, and is in no request.
	t.Setenv("QUILZO_SECRET_VALUE", "s3cret-of-the-firm")
	if err := cmdOIDC(root, []string{"secret"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dualStore(root).Path); strings.Contains(string(b), "s3cret") {
		t.Error("the request holds the client secret")
	}
	if err := approvePending(root, r.ID); err == nil {
		t.Fatal("the asker approved their own request")
	}
	t.Setenv("QUILZO_TOKEN", lee)
	if err := approvePending(root, r.ID); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadOIDC(root)
	if err != nil || cfg == nil || !cfg.MustUse("ann@firm.example") || cfg.MustUse("boss@firm.example") {
		t.Fatalf("approved, and not set up: %+v %v", cfg, err)
	}
	if got, err := oidcSecret(root, cfg); err != nil || got != "s3cret-of-the-firm" {
		t.Errorf("the secret given while it waited is not its own: %q %v", got, err)
	}
	if got := eventsNamed(t, root, "oidc.configure"); len(got) != 1 || got[0].Detail["request"] != r.ID {
		t.Errorf("recorded: %+v", got)
	}

	// One people have to use is not taken away by one administrator.
	if err := cmdOIDC(root, []string{"remove"}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := loadOIDC(root); cfg == nil {
		t.Fatal("one administrator took away the sign-in people have to use")
	}
	// One nobody has to is.
	cfg.Required = false
	if err := saveJSON(oidcPath(root), cfg); err != nil {
		t.Fatal(err)
	}
	if err := cmdOIDC(root, []string{"remove"}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := loadOIDC(root); cfg != nil {
		t.Fatal("a sign-in nobody has to use could not be shut by one administrator")
	}
}

// Making it the only way in needs somebody who can still come in without.
func TestTheOnlyWayInLeavesSomebodyAnother(t *testing.T) {
	root := connectStore(t)
	args := []string{"--issuer", "https://login.firm.example", "--client-id", "quilzo",
		"--redirect-uri", "https://cms.firm.example/auth/callback", "--required"}
	if err := oidcConfigure(root, args); err == nil || !strings.Contains(err.Error(), "domains") {
		t.Errorf("with no domain: %v", err)
	}
	args = append(args, "--domain", "firm.example")
	if err := oidcConfigure(root, args); err == nil || !strings.Contains(err.Error(), "passkey") {
		t.Errorf("with nobody left out: %v", err)
	}
	if err := oidcConfigure(root, append(args, "--break-glass", "Boss@firm.example", "--claim", "sub")); err == nil {
		t.Error("with people named by a number, whose domain nobody can tell")
	}
	if err := oidcConfigure(root, append(args, "--break-glass", "Boss@firm.example")); err != nil {
		t.Error(err)
	}
}
