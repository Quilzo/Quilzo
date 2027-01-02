// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend_test

import (
	"bufio"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
)

const boxAt = "https://bakery-letterbox.mine.workers.dev"

// runtime is Cloudflare's own runtime on this computer with one letterbox in
// it. What it starts is what Cloudflare is sent, in the words it is sent with:
// what is not switched on there is not switched on here.
type runtime struct {
	t   *testing.T
	sky *pretend.Cloudflare // takes what is sent
	dir string
	run *exec.Cmd
	// clock is that the test's own clock is in it (js/test/hook.js).
	clock bool
	at    string // http://127.0.0.1:PORT
}

// aRuntime has nothing in it yet. QZ_WORKERD says where the program is.
func aRuntime(t *testing.T) *runtime {
	t.Helper()
	if os.Getenv("QZ_WORKERD") == "" {
		t.Skip("QZ_WORKERD does not say where Cloudflare's runtime is, so the real letterbox was not asked")
	}
	r := &runtime{t: t, sky: pretend.New(t), dir: t.TempDir()}
	r.sky.Home = "mine"
	if err := os.Mkdir(filepath.Join(r.dir, "disk"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.stop)
	return r
}

func (r *runtime) stop() {
	if r.run != nil {
		_ = r.run.Process.Kill()
		_ = r.run.Wait()
	}
}

// putBox sends the letterbox of these keys to sky.
func putBox(t *testing.T, sky *pretend.Cloudflare, k *letterbox.Keys) {
	t.Helper()
	c, err := cloudput.With(sky.Key)
	if err != nil {
		t.Fatal(err)
	}
	c.Client = &http.Client{Transport: sky}
	pub, _ := k.Sign.Public().(ed25519.PublicKey)
	at, err := c.PutBox(t.Context(), cloudput.Box{Account: pretend.Account, Name: cloudput.BoxName("bakery"), App: k.App, Sign: pub, Main: js.Box, Times: js.Times},
		func(string, int64, int64) {})
	if err != nil || at != boxAt {
		t.Fatalf("it went to %q: %v", at, err)
	}
}

// put puts the letterbox of these keys there, or in the place of the one
// before, whose things stay.
func (r *runtime) put(k *letterbox.Keys) {
	r.t.Helper()
	r.stop()
	putBox(r.t, r.sky, k)
	all := r.sky.Scripts["bakery-letterbox"].Programs
	sent := all[len(all)-1]
	var as struct {
		Main     string   `json:"main_module"`
		Date     string   `json:"compatibility_date"`
		Flags    []string `json:"compatibility_flags"`
		Bindings []struct {
			Name, Text string
			Class      string `json:"class_name"`
		}
	}
	if err := json.Unmarshal(sent.Metadata, &as); err != nil {
		r.t.Fatal(err)
	}
	files := maps.Clone(sent.Modules)
	if r.clock {
		hook, err := os.ReadFile("../../letterbox/js/test/hook.js")
		if err != nil {
			r.t.Fatal(err)
		}
		as.Main, files["hook.js"] = "hook.js", string(hook)
	}
	// The one that is run comes first.
	const module = "(name = %[1]q, esModule = embed %[1]q)"
	modules := []string{fmt.Sprintf(module, as.Main)}
	for name := range files {
		if name != as.Main {
			modules = append(modules, fmt.Sprintf(module, name))
		}
	}
	var bindings []string
	for _, b := range as.Bindings {
		if b.Class != "" {
			bindings = append(bindings, fmt.Sprintf("(name = %q, durableObjectNamespace = %q)", b.Name, b.Class))
			continue
		}
		bindings = append(bindings, fmt.Sprintf("(name = %q, text = %q)", b.Name, b.Text))
	}
	files["box.capnp"] = `using Workerd = import "/workerd/workerd.capnp";
const config :Workerd.Config = (
  services = [(name = "box", worker = .box), (name = "disk", disk = (path = "` + filepath.ToSlash(r.dir) + `/disk", writable = true))],
  sockets = [(name = "http", address = "127.0.0.1:0", http = (forwardedProtoHeader = "x-forwarded-proto"), service = "box")]);
const box :Workerd.Worker = (compatibilityDate = "` + as.Date + `", compatibilityFlags = ["` + strings.Join(as.Flags, `", "`) + `"],
  modules = [` + strings.Join(modules, ", ") + `],
  bindings = [` + strings.Join(bindings, ", ") + `],
  durableObjectNamespaces = [(className = "Letterbox", uniqueKey = "letterbox", enableSql = true)],
  durableObjectStorage = (localDisk = "disk"));
`
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	r.start()
}

// start runs it, and waits until it says where it listens.
func (r *runtime) start() {
	r.t.Helper()
	r.run = exec.CommandContext(r.t.Context(), os.Getenv("QZ_WORKERD"), "serve", "--control-fd=1", filepath.Join(r.dir, "box.capnp"))
	r.run.Stderr = os.Stderr
	out, err := r.run.StdoutPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.run.Start(); err != nil {
		r.run = nil
		r.t.Fatal(err)
	}
	for lines := bufio.NewScanner(out); lines.Scan(); {
		var said struct {
			Event string
			Port  int
		}
		if json.Unmarshal(lines.Bytes(), &said) == nil && said.Event == "listen" {
			r.at = "http://127.0.0.1:" + strconv.Itoa(said.Port)
			return
		}
	}
	r.t.Fatal("the runtime did not start")
}

// RoundTrip has what is meant for the letterbox go to the runtime.
func (r *runtime) RoundTrip(q *http.Request) (*http.Response, error) {
	to := q.Clone(q.Context())
	to.URL.Scheme, to.URL.Host = "http", strings.TrimPrefix(r.at, "http://")
	to.Header.Set("X-Forwarded-Proto", "https")
	return http.DefaultTransport.RoundTrip(to)
}
