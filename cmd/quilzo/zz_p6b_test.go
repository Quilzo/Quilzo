package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/store"
)

func TestZZProbe(t *testing.T) {
	aBox(t, pretendBox{Now: admin.AnswersNow{On: true, Ready: true}})
	home, root, by := onlineAtHome(t)
	strangersWere(t, root, by)
	forms, _ := loadForms(root)
	form := forms.Forms[0].Name
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, resolveCaller(root, ""), "templates")
	for _, op := range srv.Operations() {
		if op.Writes || op.Publishes {
			tool := "quilzo_write"
			if op.Publishes {
				tool = "quilzo_publish"
			}
			args := map[string]any{}
			for _, name := range op.Required {
				args[name] = "index"
			}
			got, bad := callTool(t, srv, tool, op.Name, args)
			said := "OK " + got
			if bad != nil {
				said = bad.Message
			}
			fmt.Printf("SAY op %s needs=%s w=%v p=%v | %.140q\n", op.Name, op.NeedsRole, op.Writes, op.Publishes, said)
		}
	}
	var names []string
	for name := range commandNeeds {
		words := strings.Fields(name)
		if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "__") || slices.Contains([]string{"mcp", "site", "agentsandbox", "proof script"}, name) {
			continue
		}
		if authoriseCommand(root, words[0], words[1:]) != nil {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	var mu sync.Mutex
	gate := make(chan bool, 4)
	var wg sync.WaitGroup
	for _, name := range names {
		for _, extra := range [][]string{nil, {"--json"}, {form}, {"example.com"}, {"list"}, {"show", form}, {"export"}} {
			if len(extra) > 0 && slices.Contains([]string{"list", "show", "export"}, extra[0]) && strings.Contains(name, " ") {
				continue
			}
			cmd := prompt(t, home, append(append([]string{"--root", root}, strings.Fields(name)...), extra...)...)
			cmd.Stdin = strings.NewReader("")
			wg.Add(1)
			gate <- true
			go func() {
				defer func() { <-gate; wg.Done() }()
				b, err := cmd.CombinedOutput()
				o := string(b)
				mu.Lock()
				defer mu.Unlock()
				code := cmd.ProcessState.ExitCode()
				_ = err
				if at := strings.Index(strings.ToLower(o), mallory); at >= 0 {
					fmt.Printf("SAY !!! %s %v: %q\n", name, extra, o[max(0, at-200):min(len(o), at+60)])
				}
				low := strings.ToLower(o)
				if code != 0 && code != 2 && (strings.Contains(low, "token") || strings.Contains(low, "credential") || strings.Contains(low, "policy") || strings.Contains(low, "role ")) {
					fmt.Printf("SAY tok %d %s %v: %.220q\n", code, name, extra, o)
				}
				if len(extra) == 0 {
					first, _, _ := strings.Cut(strings.TrimSpace(o), "\n")
					fmt.Printf("SAY cmd %d %s | %.120s\n", code, name, first)
				}
			}()
		}
	}
	wg.Wait()
}
