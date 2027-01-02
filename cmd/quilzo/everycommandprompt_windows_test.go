// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

func init() {
	endAll = func(c *exec.Cmd) {
		if exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(c.Process.Pid)).Run() != nil {
			c.Process.Kill()
		}
	}
}

// At the prompts people have on Windows a command reads what they type, a file
// as the prompt itself writes it, and a path as Windows writes it: in the older
// PowerShell, whose ">" writes two bytes a letter, in the newer one, and with
// the letters of a western computer as with all letters.
func TestThePromptsPeopleHaveOnWindows(t *testing.T) {
	shop := theShop(t)
	bin := filepath.Join(t.TempDir(), "My programs")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	from, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.Create(filepath.Join(bin, "quilzo.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(to, from); err != nil {
		t.Fatal(err)
	}
	if err := to.Close(); err != nil {
		t.Fatal(err)
	}
	tried := 0
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		at, err := exec.LookPath(shell)
		if err != nil {
			t.Logf("there is no %s here", shell)
			continue
		}
		for _, page := range []string{"437", "65001"} {
			tried++
			t.Run(shell+" "+page, func(t *testing.T) {
				s := shop.another(t, filepath.Join(t.TempDir(), "h"))
				// What the help says to type, and what people type.
				script := `chcp ` + page + ` > $null
quilzo records; "1 ended $LASTEXITCODE"
quilzo type example > article.json; quilzo type add article.json; "2 ended $LASTEXITCODE"
'{"title": "नेपालको कागज", "body": "राम्रो"}' | Set-Content -Encoding UTF8 np.json
quilzo add contact=.\np.json -m "नेपाल को 'पसल'"; "3 ended $LASTEXITCODE"
quilzo add "about=$PWD\about.json"; "4 ended $LASTEXITCODE"
$all = quilzo records --json | ConvertFrom-Json; "5 ended $LASTEXITCODE"; if ($all) { "5 is read" }
quilzo add about=no\such.json 2>$null; "6 ended $LASTEXITCODE"
quilzo nosuchword 2>$null; "7 ended $LASTEXITCODE"
quilzo records import prices .\goods.csv; "8 ended $LASTEXITCODE"
quilzo find "नेपालको"; "9 ended $LASTEXITCODE"
`
				file := filepath.Join(s.files(), "typed.ps1")
				if err := os.WriteFile(file, []byte("\xef\xbb\xbf"+strings.ReplaceAll(script, "\n", "\r\n")), 0o600); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(at, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file)
				cmd.Dir = s.files()
				cmd.Env = append(append(os.Environ(), homeEnv(s.home)...), "QUILZO_TOKEN="+s.owner, "NO_COLOR=1",
					isProgramEnv+"=1", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				// The key for commands comes first, and would not do all of it.
				if err := os.Remove(filepath.Join(s.home, ".quilzo", "token")); err != nil {
					t.Fatal(err)
				}
				b, err := cmd.CombinedOutput()
				out := string(b)
				if err != nil {
					t.Errorf("%v: %s", err, out)
				}
				for _, want := range []string{"1 ended 0", "2 ended 0", "3 ended 0", "4 ended 0", "5 ended 0", "5 is read", "6 ended 4", "7 ended 2", "8 ended 0", "9 ended 0"} {
					if !strings.Contains(out, want) {
						t.Errorf("it does not say %q: %s", want, out)
					}
				}
				st, err := store.Open(s.root())
				if err != nil {
					t.Fatal(err)
				}
				pages, err := site.PagesAt(st, site.RefDraft)
				if err != nil {
					t.Fatal(err)
				}
				if body, _ := pages["contact"].(map[string]any); body["title"] != "नेपालको कागज" {
					t.Errorf("the page is called %q", body["title"])
				}
				s.whole(t, shell)
			})
		}
	}
	if tried == 0 {
		t.Error("no prompt was tried")
	}
}

// What stands on parts that only Linux has says so, and does not send somebody
// to install or to set what cannot help them.
func TestWhatIsForLinuxOnlySaysSo(t *testing.T) {
	s := theShop(t)
	for _, line := range []string{"browser", "browser find", "browser install", "desktop", "desktop consent", "cell", "cell warm --socket x"} {
		if got := s.types(t, s.owner, line); !strings.Contains(got.out+got.err, "works on Linux only, and not on this computer") {
			t.Errorf("quilzo %s: %s%s", line, got.out, got.err)
		}
	}
}
