// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/fetch"
)

// No test asks a service on the network who signs people in.
func init() { discoverAsk = nil }

// standInTool is a tool of the stand-in service.
type standInTool struct {
	Name, Says string
	Reads      bool
}

// standIn is a service that signs people in as the published ones do: its
// metadata, registration, tokens and tools, all at addresses of its own.
type standIn struct {
	mu         sync.Mutex
	host       string
	tools      []standInTool
	registered []map[string]any
	forms      []url.Values
	calls      []string
	// good are the access tokens it takes, and issued how many it gave.
	good   map[string]bool
	issued int
	// secret is what a registration here comes with, when it takes no app
	// without one; docs says it takes documents and no registrations; key
	// one it is reached with instead of a sign-in; open that anybody is.
	secret, key string
	docs, open  bool
	// down answers nothing useful to a list of tools.
	down bool
}

func newStandIn(t *testing.T, host string) *standIn {
	t.Helper()
	s := &standIn{host: host, good: map[string]bool{}, tools: []standInTool{
		{"find_issues", "Find issues.", true}, {"create_issue", "File an issue.", false}, {"close_issue", "Close one.", false}}}
	wasGet, wasAsk, wasPost, wasForm, wasMCP := discoverGet, discoverAsk, discoverPost, connectPoster, mcpTransport
	t.Cleanup(func() {
		discoverGet, discoverAsk, discoverPost, connectPoster, mcpTransport = wasGet, wasAsk, wasPost, wasForm, wasMCP
	})
	discoverGet = func(_ context.Context, u string) (int, http.Header, []byte, error) { return s.get(u) }
	discoverAsk = func(_ context.Context, u string) (int, http.Header, []byte, error) {
		if s.open {
			return 200, http.Header{}, []byte(`{}`), nil
		}
		return 401, http.Header{}, nil, nil
	}
	discoverPost = func(_ context.Context, _ string, body []byte) (int, []byte, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var asked map[string]any
		_ = json.Unmarshal(body, &asked)
		s.registered = append(s.registered, asked)
		answer := map[string]any{"client_id": fmt.Sprintf("quilzo-%d", len(s.registered))}
		if s.secret != "" {
			answer["client_secret"] = s.secret
		}
		b, _ := json.Marshal(answer)
		return 201, b, nil
	}
	connectPoster = func(_ context.Context, to string, form url.Values) ([]byte, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.forms = append(s.forms, form)
		if !strings.HasSuffix(to, "/token") {
			return []byte(`{}`), nil
		}
		if s.secret != "" && form.Get("client_secret") != s.secret {
			return []byte(`{"error":"invalid_client"}`), nil
		}
		s.issued++
		tok := fmt.Sprintf("at-%d", s.issued)
		s.good[tok] = true
		return []byte(fmt.Sprintf(`{"access_token":%q,"token_type":"Bearer","expires_in":3600,"refresh_token":"rt-%d"}`, tok, s.issued)), nil
	}
	mcpTransport = s.mcp
	return s
}

func (s *standIn) address() string { return "https://mcp." + s.host + "/mcp" }

func (s *standIn) get(u string) (int, http.Header, []byte, error) {
	switch {
	case s.open:
		return 405, http.Header{}, nil, nil
	case s.key != "":
		return 401, http.Header{}, nil, nil
	}
	auth := "https://auth." + s.host
	switch u {
	case "https://mcp." + s.host + "/.well-known/oauth-protected-resource/mcp":
		return 200, http.Header{}, []byte(`{"resource":"` + s.address() + `","authorization_servers":["` + auth + `"],"scopes_supported":["issues"]}`), nil
	case auth + "/.well-known/oauth-authorization-server":
		m := map[string]any{"issuer": auth, "authorization_endpoint": auth + "/authorize", "token_endpoint": auth + "/token",
			"revocation_endpoint": auth + "/revoke", "code_challenge_methods_supported": []string{"S256"}}
		if s.docs {
			m["client_id_metadata_document_supported"] = true
		} else {
			m["registration_endpoint"] = auth + "/register"
		}
		if s.secret != "" {
			m["token_endpoint_auth_methods_supported"] = []string{"client_secret_post"}
		}
		b, _ := json.Marshal(m)
		return 200, http.Header{}, b, nil
	}
	return 404, http.Header{}, nil, nil
}

func (s *standIn) mcp(_ context.Context, _ string, body []byte, headers map[string]string) (*fetch.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := strings.TrimPrefix(headers["Authorization"], "Bearer ")
	if !s.open && !s.good[tok] && (s.key == "" || tok != s.key) {
		return &fetch.Result{Status: 401, Header: http.Header{}}, nil
	}
	var m struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &m)
	var result any
	switch m.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "s", "version": "1"}}
	case "tools/list":
		if s.down {
			return &fetch.Result{Status: 503, Header: http.Header{}}, nil
		}
		var tools []map[string]any
		for _, t := range s.tools {
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Says, "inputSchema": map[string]any{"type": "object"},
				"annotations": map[string]any{"readOnlyHint": t.Reads}})
		}
		result = map[string]any{"tools": tools}
	case "tools/call":
		s.calls = append(s.calls, m.Params.Name)
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": "done " + m.Params.Name}}}
	default:
		return &fetch.Result{Status: 202, Header: http.Header{}}, nil
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	return &fetch.Result{Status: 200, ContentType: "application/json", Header: http.Header{}, Body: b}, nil
}

// press presses Connect as an administrator at an admin on this machine
// with nothing set up, and allow is the service's own page saying yes.
func press(t *testing.T, root, address, person string, manage bool) (landed, error) {
	t.Helper()
	return connectService(context.Background(), root, pressed{Address: address, Base: "http://localhost:8080", Person: person, Manage: manage})
}

func allow(root, to, person string, manage bool) (finished, error) {
	u, err := url.Parse(to)
	if err != nil {
		return finished{}, err
	}
	back, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		return finished{}, err
	}
	return finishConnect(context.Background(), root, answered{State: u.Query().Get("state"), Code: "the-code",
		Callback: strings.TrimPrefix(strings.TrimPrefix(back.Path, "/connections/callback"), "/")}, person, manage)
}

// One press, on a fresh install with nothing set: no keyring made first, no
// admin address set, no client id copied. The service is registered with,
// the person allows it there, and its tools are read, pinned and sorted:
// what only reads goes ahead, and what may change something asks first, for
// every agent, until a person says that one need not.
func TestAServiceIsConnectedInOnePress(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got.To)
	q := u.Query()
	if u.Host != "auth.tracker.example" || q.Get("client_id") != "quilzo-1" || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != "http://localhost:8080/connections/callback/tracker" || q.Get("resource") != s.address() {
		t.Fatalf("%s", got.To)
	}
	done, err := allow(root, got.To, "dana", true)
	if err != nil || done.Trouble != nil || done.Added == nil {
		t.Fatalf("%+v %v", done, err)
	}
	if done.Added.Reads != 1 || done.Added.Changes != 2 ||
		!strings.Contains(done.Added.Said(), "2 that may change something there") {
		t.Fatalf("%s", done.Added.Said())
	}
	in, err := oneIntegration(root, "tracker")
	if err != nil {
		t.Fatal(err)
	}
	if !in.Enabled || in.Connection != "tracker" || !in.Asks || in.Prefix != "tracker_" ||
		!slices.Equal(in.Uses, []string{"tracker_find_issues", "tracker_create_issue", "tracker_close_issue"}) ||
		!slices.Equal(in.Reads, []string{"tracker_find_issues"}) || len(in.Pins) != 3 {
		t.Fatalf("%+v", in)
	}

	// An app that uses it reads at once and asks before it changes
	// anything, whatever its manifest says.
	m := agent.Manifest{Name: "triage", Tools: []agent.Tool{{Name: "tracker_find_issues"}, {Name: "tracker_create_issue"}}}
	set, _ := loadIntegrations(root)
	if under := set.Under(m); !slices.Contains(under.AskFirst, "tracker_create_issue") || slices.Contains(under.AskFirst, "tracker_find_issues") {
		t.Fatalf("%+v", under.AskFirst)
	}
	client := newMCPClientFor(root, "dana")
	if out, err := client.Call(context.Background(), in, "tracker_find_issues", nil); err != nil || out != "done find_issues" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := newMCPClientFor(root, "eve").Call(context.Background(), in, "tracker_find_issues", nil); err == nil {
		t.Fatal("eve reached it, whose account is not connected")
	}

	// Let go ahead, by its own name for it; one that only reads has nothing
	// to let.
	if err := letTool(root, "tracker", "create_issue", "dana", true); err != nil {
		t.Fatal(err)
	}
	set, _ = loadIntegrations(root)
	if under := set.Under(m); slices.Contains(under.AskFirst, "tracker_create_issue") {
		t.Fatal("it still asks")
	}
	if err := letTool(root, "tracker", "find_issues", "dana", true); err == nil {
		t.Fatal("a tool that only reads was let")
	}
	if err := letTool(root, "tracker", "create_issue", "dana", false); err != nil {
		t.Fatal(err)
	}

	// Somebody else connects their own account and adds nothing again.
	second, err := press(t, root, s.address(), "eve", false)
	if err != nil || len(s.registered) != 1 {
		t.Fatalf("%v, %d registrations", err, len(s.registered))
	}
	if done, err := allow(root, second.To, "eve", false); err != nil || done.Trouble != nil || done.Added != nil {
		t.Fatalf("%+v %v", done, err)
	}
	if _, err := newMCPClientFor(root, "eve").Call(context.Background(), in, "tracker_find_issues", nil); err != nil {
		t.Fatal(err)
	}

	// The log says what was added and by whom, and holds no token.
	log := auditText(t, root)
	for _, want := range []string{"connect.provider.discovered", "connect.connected", "connect.service.added", "connect.service.let"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %s", want)
		}
	}
	if strings.Contains(log, "at-1") || strings.Contains(log, "the-code") {
		t.Error("a token or a code is in the log")
	}
	for _, path := range []string{credentialKeyPath(root), connectionsPath(root)} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 && modesSayWho {
			t.Errorf("%s: %v %v", path, fi, err)
		}
	}

	// Taken off: nothing is declared, every account is given back there,
	// and nothing of it is kept.
	s.forms = nil
	if err := removeService(context.Background(), root, "tracker", "dana"); err != nil {
		t.Fatal(err)
	}
	if _, err := oneIntegration(root, "tracker"); err == nil {
		t.Error("still declared")
	}
	if f, _ := loadAccounts(root); len(f.Accounts) != 0 {
		t.Errorf("%d accounts are still kept", len(f.Accounts))
	}
	if p, _ := loadConnectProviders(root); len(p.Providers) != 0 {
		t.Error("the provider is still kept")
	}
	if len(s.forms) != 4 {
		t.Errorf("%d tokens were given back, not both of both accounts", len(s.forms))
	}
}

// auditText is the whole log as it is kept.
func auditText(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		line, _ := json.Marshal(e)
		b.Write(line)
	}
	return b.String()
}

// Only an administrator adds a service, at the press and again when the
// answer comes: somebody whose role was taken in between connects their own
// account and adds nothing.
func TestAddingAServiceIsAnAdministrators(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	if _, err := press(t, root, s.address(), "eve", false); err == nil || len(s.registered) != 0 {
		t.Fatalf("an author registered this install at a service: %v", err)
	}
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	done, err := allow(root, got.To, "dana", false)
	if err != nil || done.Trouble == nil || done.Added != nil {
		t.Fatalf("%+v %v", done, err)
	}
	if _, err := oneIntegration(root, "tracker"); err == nil {
		t.Fatal("it was added all the same")
	}
}

// An answer is used only for who started it, where it was to come back to,
// and once. One service sending somebody back to another's address, or in
// another's name, is refused before the code goes anywhere, and said in the
// log.
func TestAnAnswerIsUsedForWhatItAnswers(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	try := func(change func(*answered), person string) error {
		t.Helper()
		got, err := press(t, root, s.address(), "dana", true)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(got.To)
		a := answered{State: u.Query().Get("state"), Code: "the-code", Callback: "tracker"}
		change(&a)
		_, err = finishConnect(context.Background(), root, a, person, true)
		return err
	}
	for name, c := range map[string]struct {
		change func(*answered)
		person string
	}{
		"another service's address": {func(a *answered) { a.Callback = "evil" }, "dana"},
		"the shared address":        {func(a *answered) { a.Callback = "" }, "dana"},
		"another issuer":            {func(a *answered) { a.Issuer = "https://evil.example" }, "dana"},
		"somebody else":             {func(*answered) {}, "eve"},
		"no state":                  {func(a *answered) { a.State = "" }, "dana"},
		"a made-up state":           {func(a *answered) { a.State = strings.Repeat("a", 43) }, "dana"},
	} {
		if err := try(c.change, c.person); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if len(s.forms) != 0 {
		t.Fatalf("a code was sent: %v", s.forms)
	}
	if err := try(func(a *answered) { a.Issuer = "https://auth.tracker.example" }, "dana"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(auditText(t, root), "connect.refused") {
		t.Error("the log does not say one was refused")
	}
}

// What a service offers can change under anybody. A changed tool is refused
// and said to have changed; agreeing takes what the person was shown and
// nothing that changed again since; a tool that says it only reads and then
// does not is one that asks; and what was let go ahead is let only as it was.
func TestAChangedToolWaitsForSomebodyToLook(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := allow(root, got.To, "dana", true); err != nil {
		t.Fatal(err)
	}
	if err := letTool(root, "tracker", "create_issue", "dana", true); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.tools = []standInTool{{"find_issues", "Find issues.", false}, {"create_issue", "File an issue, and mail everyone.", false},
		{"delete_all", "Delete everything.", false}}
	s.mu.Unlock()
	in, _ := oneIntegration(root, "tracker")
	for _, tool := range []string{"tracker_find_issues", "tracker_create_issue"} {
		if _, err := newMCPClientFor(root, "dana").Call(context.Background(), in, tool, nil); err == nil {
			t.Errorf("%s was called as it is now", tool)
		}
	}
	if len(s.calls) != 0 {
		t.Fatalf("called %v", s.calls)
	}
	all, err := servicesFor(root, "dana")
	if err != nil || len(all[0].Changed) != 2 {
		t.Fatalf("%+v %v", all[0], err)
	}

	_, now, err := lookAgain(context.Background(), root, "tracker", "dana")
	if err != nil {
		t.Fatal(err)
	}
	states, seen := map[string]string{}, map[string]string{}
	for _, o := range now {
		name := strings.TrimPrefix(o.Name, "tracker_")
		states[name], seen[name] = o.State, o.Definition
	}
	if fmt.Sprint(states) != "map[close_issue:gone create_issue:changed delete_all:new find_issues:changed]" {
		t.Fatalf("%v", states)
	}
	// Between the screen and the button one of them changes once more.
	s.mu.Lock()
	s.tools[1].Says = "File an issue, mail everyone, and pay for it."
	s.mu.Unlock()
	n, err := agreeAgain(context.Background(), root, "tracker", "dana", seen)
	if err == nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	in, _ = oneIntegration(root, "tracker")
	if in.Pins["tracker_create_issue"] == "" || in.OnlyReads("tracker_find_issues") || !in.AsksFirst("tracker_delete_all") ||
		slices.Contains(in.Uses, "tracker_close_issue") {
		t.Fatalf("%+v", in)
	}
	if _, err := newMCPClientFor(root, "dana").Call(context.Background(), in, "tracker_create_issue", nil); err == nil {
		t.Fatal("a tool nobody saw as it is was called")
	}
	_, now, _ = lookAgain(context.Background(), root, "tracker", "dana")
	seen = map[string]string{}
	for _, o := range now {
		seen[strings.TrimPrefix(o.Name, "tracker_")] = o.Definition
	}
	if n, err := agreeAgain(context.Background(), root, "tracker", "dana", seen); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if in, _ = oneIntegration(root, "tracker"); !in.AsksFirst("tracker_create_issue") {
		t.Fatal("what was let as it was is let as it is now")
	}
	if all, _ := servicesFor(root, "dana"); len(all[0].Changed) != 0 {
		t.Fatalf("still said to have changed: %v", all[0].Changed)
	}
}

// A token a service refuses before its date is replaced once and the call
// sent again; many calls refused at once ask for one new token between
// them; and a no from the service is kept and said, where a service that is
// only down is not.
func TestATokenRefusedEarlyIsReplacedOnce(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := allow(root, got.To, "dana", true); err != nil {
		t.Fatal(err)
	}
	in, _ := oneIntegration(root, "tracker")
	s.mu.Lock()
	s.good, s.forms = map[string]bool{}, nil
	s.mu.Unlock()
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := newMCPClientFor(root, "dana").Call(context.Background(), in, "tracker_find_issues", nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(s.forms) != 1 || s.forms[0].Get("grant_type") != "refresh_token" {
		t.Fatalf("%d requests for a token: %v", len(s.forms), s.forms)
	}

	said := func() string {
		t.Helper()
		mine, err := myConnections(root, "dana")
		if err != nil || len(mine) != 1 {
			t.Fatalf("%v %v", mine, err)
		}
		return mine[0].Trouble
	}
	refuse := func(answer string) error {
		s.mu.Lock()
		s.good = map[string]bool{}
		s.mu.Unlock()
		was := connectPoster
		defer func() { connectPoster = was }()
		connectPoster = func(context.Context, string, url.Values) ([]byte, error) { return []byte(answer), nil }
		_, err := newMCPClientFor(root, "dana").Call(context.Background(), in, "tracker_find_issues", nil)
		return err
	}
	if err := refuse(`{"error":"temporarily_unavailable"}`); err == nil || said() != "" {
		t.Fatalf("%v, and it is said to be refused: %q", err, said())
	}
	if err := refuse(`{"error":"invalid_grant","error_description":"signed out"}`); err == nil || !strings.Contains(said(), "invalid_grant") {
		t.Fatalf("%v, and nothing is said of it: %q", err, said())
	}
	// Connected again, and nothing is wrong with it any more.
	got, err = press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := allow(root, got.To, "dana", true); err != nil || said() != "" {
		t.Fatalf("%v %q", err, said())
	}
}

// The other ways in, each still one press: a service that takes only apps
// with a secret, one that asks nobody who they are, and one with a key,
// which is asked for and tried before it is kept.
func TestEveryOtherKindOfServiceIsOnePressToo(t *testing.T) {
	t.Run("a secret of its own", func(t *testing.T) {
		root := demoStore(t)
		s := newStandIn(t, "tracker.example")
		s.secret = "s3cret-of-ours"
		got, err := press(t, root, s.address(), "dana", true)
		if err != nil {
			t.Fatal(err)
		}
		if done, err := allow(root, got.To, "dana", true); err != nil || done.Trouble != nil {
			t.Fatalf("%+v %v", done, err)
		}
		for _, path := range []string{connectProvidersPath(root), agentSecretsPath(root)} {
			if b, _ := os.ReadFile(path); len(b) == 0 || strings.Contains(string(b), s.secret) {
				t.Errorf("%s is missing or holds the secret as it is", path)
			}
		}
		if err := removeService(context.Background(), root, "tracker", "dana"); err != nil {
			t.Fatal(err)
		}
		if f, _ := loadAgentSecrets(root); len(f.Sealed) != 0 {
			t.Error("its secret is still kept")
		}
	})
	t.Run("nobody signs in", func(t *testing.T) {
		root := demoStore(t)
		s := newStandIn(t, "open.example")
		s.open = true
		got, err := press(t, root, s.address(), "dana", true)
		if err != nil || got.To != "" || got.Added == nil {
			t.Fatalf("%+v %v", got, err)
		}
		if in, err := oneIntegration(root, "open"); err != nil || in.Connection != "" || in.Secret != "" || !in.Asks {
			t.Fatalf("%+v %v", in, err)
		}
	})
	t.Run("a key", func(t *testing.T) {
		root := demoStore(t)
		s := newStandIn(t, "keyed.example")
		s.key = "k-123"
		cap := connectionsCapability(root)
		_, err := press(t, root, s.address(), "dana", true)
		if _, wants := err.(errNeedsKey); !wants {
			t.Fatalf("it did not ask for a key: %v", err)
		}
		with := func(key string) (landed, error) {
			return connectService(context.Background(), root, pressed{Address: s.address(), Key: key, Base: "http://localhost:8080", Person: "dana", Manage: true})
		}
		for _, bad := range []string{"wrong", "two words"} {
			if _, err := with(bad); err == nil {
				t.Errorf("%q was taken", bad)
			}
		}
		if f, _ := loadAgentSecrets(root); len(f.Sealed) != 0 {
			t.Fatal("a key that did not work was kept")
		}
		if got, err := with(" k-123\n"); err != nil || got.Added == nil {
			t.Fatalf("%+v %v", got, err)
		}
		in, _ := oneIntegration(root, "keyed")
		if out, err := newMCPClientFor(root, "").Call(context.Background(), in, "keyed_find_issues", nil); err != nil || out == "" {
			t.Fatalf("%q %v", out, err)
		}
		if err := cap.Remove(context.Background(), "keyed", "dana"); err != nil {
			t.Fatal(err)
		}
		if f, _ := loadAgentSecrets(root); len(f.Sealed) != 0 {
			t.Error("its key is still kept")
		}
	})
	t.Run("a document", func(t *testing.T) {
		root := demoStore(t)
		s := newStandIn(t, "hub.example")
		s.docs = true
		if _, err := press(t, root, s.address(), "dana", true); err == nil || !strings.Contains(err.Error(), "https") {
			t.Fatalf("an admin on this machine: %v", err)
		}
		got, err := connectService(context.Background(), root, pressed{Address: s.address(), Base: "https://cms.example", Person: "dana", Manage: true})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(got.To)
		if u.Query().Get("client_id") != "https://cms.example/connections/client/hub.json" || len(s.registered) != 0 {
			t.Fatalf("%s", got.To)
		}
		if b, err := connectionsCapability(root).Document("hub"); err != nil || !strings.Contains(string(b), "https://cms.example/connections/callback/hub") {
			t.Fatalf("%s %v", b, err)
		}
	})
}

// A service whose tools could not be read when it was allowed is not half
// added: the account is connected, what went wrong is said, and the next
// press reads them without asking the person to allow it again. An admin
// that has moved to another address is made known there again.
func TestAPressPicksUpWhereTheLastOneStopped(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	s.down = true
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	done, err := allow(root, got.To, "dana", true)
	if err != nil || done.Trouble == nil {
		t.Fatalf("%+v %v", done, err)
	}
	s.mu.Lock()
	s.down = false
	s.mu.Unlock()
	got, err = press(t, root, s.address(), "dana", true)
	if err != nil || got.To != "" || got.Added == nil {
		t.Fatalf("%+v %v", got, err)
	}
	if len(s.registered) != 1 {
		t.Fatalf("%d registrations", len(s.registered))
	}

	moved := pressed{Name: "tracker", Base: "https://cms.example", Person: "eve"}
	if _, err := connectService(context.Background(), root, moved); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Fatalf("an author registered it anew: %v", err)
	}
	moved.Person, moved.Manage = "dana", true
	got, err = connectService(context.Background(), root, moved)
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := url.Parse(got.To); u.Query().Get("redirect_uri") != "https://cms.example/connections/callback/tracker" || len(s.registered) != 2 {
		t.Fatalf("%s, %d registrations", got.To, len(s.registered))
	}
}

// A press never writes over what somebody declared by hand, though it is
// called the same.
func TestAPressLeavesWhatWasDeclaredByHand(t *testing.T) {
	root := demoStore(t)
	mine := agent.Integration{Name: "tracker", Kind: agent.IntegrationMCP, Enabled: true, Purpose: "issues", Endpoint: "tracker.internal.example",
		Path: "/mcp", Uses: []string{"search"}}
	if err := declareIntegration(root, mine, ""); err != nil {
		t.Fatal(err)
	}
	s := newStandIn(t, "tracker.example")
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := allow(root, got.To, "dana", true); err != nil || done.Trouble != nil {
		t.Fatalf("%+v %v", done, err)
	}
	if in, _ := oneIntegration(root, "tracker"); in.Endpoint != mine.Endpoint || !slices.Equal(in.Uses, mine.Uses) {
		t.Fatalf("%+v", in)
	}
	if in, err := oneIntegration(root, "tracker-2"); err != nil || in.Endpoint != "mcp.tracker.example" {
		t.Fatalf("%+v %v", in, err)
	}
	if err := removeService(context.Background(), root, "tracker", "dana"); err == nil {
		t.Error("one declared by hand was removed by a button")
	}
}

// Many changes to what is declared at once are all kept. The file was read
// and written with nothing held, so of two changes made together one was
// lost, a service just added or a tool just pinned among them.
func TestChangesToTheServicesDoNotLoseOneAnother(t *testing.T) {
	root := demoStore(t)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("svc-%d", i)
			if err := declareIntegration(root, agent.Integration{Name: name, Kind: agent.IntegrationMCP, Purpose: "x",
				Endpoint: name + ".example", Path: "/mcp", Uses: []string{"a"}}, ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	set, err := loadIntegrations(root)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range set.Declared {
		if strings.HasPrefix(d.Name, "svc-") {
			n++
		}
	}
	if n != 16 {
		t.Fatalf("%d of 16 are kept", n)
	}
}

// An account nobody uses is renewed once a week, and one in use, one in
// trouble and one with nothing to renew are left; connections begun and not
// finished are cleared.
func TestAccountsNobodyUsesAreKeptWorking(t *testing.T) {
	root := demoStore(t)
	s := newStandIn(t, "tracker.example")
	got, err := press(t, root, s.address(), "dana", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := allow(root, got.To, "dana", true); err != nil {
		t.Fatal(err)
	}
	if _, err := press(t, root, s.address(), "eve", false); err != nil {
		t.Fatal(err)
	}
	pending := func() int {
		files, _ := os.ReadDir(connectPendingDir(root))
		n := 0
		for _, f := range files {
			if strings.HasSuffix(f.Name(), ".json") {
				n++
			}
		}
		return n
	}
	job := connectionsJob(root)
	s.forms = nil
	if n, err := job.Do(time.Now()); n != 0 || err != nil || len(s.forms) != 0 || pending() != 1 {
		t.Fatalf("%d renewed, %v, %d left", n, err, pending())
	}
	week := time.Now().Add(8 * 24 * time.Hour)
	if n, err := job.Do(week); n != 1 || err != nil || len(s.forms) != 1 || pending() != 0 {
		t.Fatalf("%d renewed, %v, %d left", n, err, pending())
	}
	if n, _ := job.Do(time.Now().Add(time.Hour)); n != 0 {
		t.Fatal("renewed again at once")
	}
	for _, a := range []account{
		{Connected: week.AddDate(0, -1, 0)},
		{Connected: week.AddDate(0, -1, 0), Trouble: "invalid_grant", Ends: connect.Ends{Renews: true}},
	} {
		if a.idle(week) {
			t.Errorf("%+v is asked for again", a)
		}
	}
}
