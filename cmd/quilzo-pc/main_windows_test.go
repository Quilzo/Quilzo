// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/window"
)

// TestTheProgram is somebody at the program on a real Windows: they open it,
// have their files put away, look for one, put all back, and start it a
// second time. It needs a screen and the web view, so it runs where asked.
func TestTheProgram(t *testing.T) {
	if os.Getenv("NEED_VIEW") == "" {
		t.Skip("NEED_VIEW is not set")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	trial, err := os.MkdirTemp(home, "quilzo-trial-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(trial) }) // what the web view still holds stays, on a machine that is thrown away
	files := filepath.Join(trial, "Downloads")
	if err := os.MkdirAll(files, 0o755); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-60 * 24 * time.Hour)
	for i := range 200 {
		name := fmt.Sprintf([]string{"Invoice %d.txt", "photo %d.jpg", "boarding pass %d.txt", "what %d.xyz", "report %d.txt"}[i%5], i)
		p := filepath.Join(files, name)
		if err := os.WriteFile(p, []byte(fmt.Sprint("made up ", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		born(t, p, then)
	}
	t.Setenv("QUILZO_PC_FOLDER", files)
	t.Setenv("QUILZO_PC_STATE", filepath.Join(trial, "state"))
	t.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--remote-debugging-port=9222") // must come to nothing

	start := time.Now()
	since := func(what string) { t.Logf("%-32s %6d ms", what, time.Since(start).Milliseconds()) }
	pictures := os.Getenv("PICTURES")
	opened = func(_ *window.App, w *window.Window) {
		since("the window is there")
		go func() {
			defer w.Close()
			js := func(s string) string {
				c := make(chan string, 1)
				w.Script(s, func(v string, err error) {
					if err != nil {
						v = "no: " + err.Error()
					}
					c <- v
				})
				select {
				case v := <-c:
					return v
				case <-time.After(10 * time.Second):
					return "no answer"
				}
			}
			until := func(what string) bool {
				for range 400 {
					if js("!!("+what+")") == "true" {
						return true
					}
					time.Sleep(25 * time.Millisecond)
				}
				t.Errorf("never came: %s\n%s", what, js("document.body && document.body.innerText"))
				return false
			}
			says := func(s string) string {
				q, _ := json.Marshal(s)
				return "document.body && document.body.innerText.includes(" + string(q) + ")"
			}
			press := func(s string) {
				q, _ := json.Marshal(s)
				if got := js("(()=>{const b=[...document.querySelectorAll('button')].filter(b=>(b.getAttribute('aria-label')||b.textContent).trim()===" + string(q) + ").at(-1);if(!b)return 'none';b.click();return 'pressed'})()"); got != `"pressed"` {
					t.Errorf("%s: %s", s, got)
				}
			}
			look := func(name string) {
				time.Sleep(700 * time.Millisecond)
				done := make(chan struct{})
				w.Picture(func(b []byte, err error) {
					if err != nil {
						t.Errorf("no picture of %s: %v", name, err)
					} else if pictures != "" {
						_ = os.WriteFile(filepath.Join(pictures, name+".png"), b, 0o644)
					}
					close(done)
				})
				<-done
			}
			if !until(says("There are 200 files in your Downloads.")) {
				return
			}
			since("it says how many files there are")
			look("desk-1")
			if pictures != "" {
				shot := filepath.Join(pictures, "desk-screen.png")
				out, err := exec.Command("powershell", "-NoProfile", "-Command", `Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=[Windows.Forms.Screen]::PrimaryScreen.Bounds; $i=New-Object Drawing.Bitmap $b.Width,$b.Height; [Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save('`+shot+`')`).CombinedOutput()
				if err != nil {
					t.Logf("no picture of the screen: %v %.200s", err, out)
				}
			}
			start = time.Now()
			press("Show me")
			if !until(says("I would put away 160 files. Nothing has moved yet.")) {
				return
			}
			since("200 files were looked at")
			look("desk-2")
			start = time.Now()
			press("Put away 160 files")
			if !until(says("Done. 160 files are put away. None is missing.")) {
				return
			}
			since("160 files were put away")
			look("desk-3")
			if m, _ := filepath.Glob(filepath.Join(files, "Bills and receipts", "*", "Invoice *.txt")); len(m) != 40 {
				t.Errorf("%d bills are in their folder", len(m))
			}
			js(`(()=>{const t=document.getElementById('text');t.value='where is boarding pass 42';t.form.requestSubmit()})()`)
			until(says("I found this for “boarding pass 42”."))
			look("desk-4")
			start = time.Now()
			js(`(()=>{const t=document.getElementById('text');t.value='put them back';t.form.requestSubmit()})()`)
			if until(says("All 160 are back where they were.")) {
				since("160 files were put back")
			}
			if m, _ := filepath.Glob(filepath.Join(files, "*.*")); len(m) != 200 {
				t.Errorf("%d files are where they were, of 200", len(m))
			}
			// What is written while the last thing is on its way stays written.
			if got := js(`(()=>{const t=document.getElementById('text'),f=t.form;f.dataset.sent='1';t.value='and the next';f.requestSubmit();const v=t.value;delete f.dataset.sent;t.value='';return v})()`); got != `"and the next"` {
				t.Errorf("what was written is %s", got)
			}
			// Windows' large letters leave a small screen about as much room as
			// this. All that can be opened is in sight, and so is the greeting.
			press("New talk")
			until("document.getElementById('hello')")
			for _, o := range windowsOf(os.Getpid()) {
				if r, _, err := user32.NewProc("MoveWindow").Call(o.hwnd, 0, 0, 480, 360, 1); r == 0 {
					t.Error(err)
				}
			}
			until("innerWidth < 500")
			look("desk-small")
			if got := js(`(()=>{const s=document.getElementById('side'),a=[...s.querySelectorAll(':scope > a, :scope > form, :scope > ul')].filter(e=>e.offsetWidth);return [s.scrollWidth<=s.clientWidth,a.length,a.every(e=>e.getBoundingClientRect().right<=innerWidth)].join()})()`); got != `"true,5,true"` {
				t.Errorf("the bar of a small window, whether nothing runs out of it, how much is there and whether it is in sight: %s", got)
			}
			press("Show me")
			until("document.querySelector('.stick')")
			if got := js(`getComputedStyle(document.querySelector('.stick')).position`); got != `"static"` {
				t.Errorf("the buttons lie over the list: %s", got)
			}
			js(`document.getElementById('scroll').scrollTop=9999`)
			press("New talk")
			until("document.getElementById('hello')")
			until("document.getElementById('scroll').scrollTop === 0")
			// The memory of all of it, as somebody would count it.
			out, _ := exec.Command("powershell", "-NoProfile", "-Command", fmt.Sprintf(`$v = Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" | Where-Object { $_.CommandLine -like '*quilzo-trial-*' }; $m = ($v | ForEach-Object { (Get-Process -Id $_.ProcessId).PrivateMemorySize64 } | Measure-Object -Sum).Sum; "{0} processes of the web view, {1:n0} MB; this program {2:n0} MB; asked to listen: {3}" -f @($v).Count, ($m / 1MB), ((Get-Process -Id %d).PrivateMemorySize64 / 1MB), (@($v | Where-Object { $_.CommandLine -like '*remote-debugging-port*' }).Count)`, os.Getpid())).Output()
			t.Logf("%s", strings.TrimSpace(string(out)))
			if !strings.Contains(string(out), "asked to listen: 0") {
				t.Error("the surroundings opened a door into the pages")
			}

			// Started again, the same program ends at once and this one stays.
			start = time.Now()
			self, _ := os.Executable()
			again := exec.Command(self, "-test.run", "^TestStartedAgain$")
			again.Env = append(os.Environ(), "QUILZO_AGAIN=1")
			if out, err := again.CombinedOutput(); err != nil {
				t.Errorf("started again: %v\n%s", err, out)
			}
			since("a second start came and went")
		}()
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
}

// TestStartedAgain is the second start, in a process of its own.
func TestStartedAgain(t *testing.T) {
	if os.Getenv("QUILZO_AGAIN") == "" {
		t.Skip("only as a second start")
	}
	opened = func(_ *window.App, w *window.Window) {
		t.Error("a second window opened")
		w.Close()
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
}
