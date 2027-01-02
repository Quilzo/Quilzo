// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/wincom"
	"github.com/quilzo/quilzo/internal/window"
	"github.com/quilzo/quilzo/internal/winshell"
)

var (
	user32        = syscall.NewLazyDLL("user32.dll")
	eachWindow    = user32.NewProc("EnumWindows")
	windowText    = user32.NewProc("GetWindowTextW")
	windowClass   = user32.NewProc("GetClassNameW")
	windowProcess = user32.NewProc("GetWindowThreadProcessId")
	windowSeen    = user32.NewProc("IsWindowVisible")
	windowItem    = user32.NewProc("GetDlgItem")
	postTo        = user32.NewProc("PostMessageW")
)

// top is a window on the screen.
type top struct {
	hwnd         uintptr
	pid          int
	title, class string
}

// Windows calls one function for each window there is. A program can hand out
// only so many in its life, and this one looks very often, so it is the same
// each time.
var (
	seeing sync.Mutex
	seen   []top
	see    = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(h, _ uintptr) uintptr {
			if on, _, _ := windowSeen.Call(h); on == 0 {
				return 1
			}
			var pid uint32
			_, _, _ = windowProcess.Call(h, uintptr(unsafe.Pointer(&pid)))
			var a, b [512]uint16
			_, _, _ = windowText.Call(h, uintptr(unsafe.Pointer(&a[0])), 512)
			_, _, _ = windowClass.Call(h, uintptr(unsafe.Pointer(&b[0])), 512)
			seen = append(seen, top{h, int(pid), syscall.UTF16ToString(a[:]), syscall.UTF16ToString(b[:])})
			return 1
		})
	})
)

func windows() []top {
	seeing.Lock()
	defer seeing.Unlock()
	seen = nil
	_, _, _ = eachWindow.Call(see(), 0)
	return seen
}

// whole is somebody at a PC on which Quilzo was never before.
type whole struct {
	*testing.T
	h        *home
	pictures string
}

func (t *whole) until(what string, within time.Duration, is func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !is() {
		if time.Since(start) > within {
			t.picture("never-came")
			t.Fatalf("not within %v: %s\nwindows: %+v", within, what, windows())
		}
		time.Sleep(15 * time.Millisecond)
	}
	took := time.Since(start)
	t.Logf("%-52s %6d ms", what, took.Milliseconds())
	return took
}

// window waits for one of Quilzo's with a title.
func (t *whole) window(title string, within time.Duration) (w top) {
	t.Helper()
	t.until("a window “"+title+"”", within, func() bool {
		for _, o := range windows() {
			if o.title == title && strings.HasPrefix(o.class, "Quilzo") {
				w = o
				return true
			}
		}
		return false
	})
	return w
}

func (t *whole) no(title string) {
	t.Helper()
	t.until("no window “"+title+"” any more", 15*time.Second, func() bool {
		return !slices.ContainsFunc(windows(), func(o top) bool { return o.title == title && strings.HasPrefix(o.class, "Quilzo") })
	})
}

// nothingBlack fails where a window for commands came up for one of Quilzo's
// programs. The machine may have some of its own.
func (t *whole) nothingBlack() {
	t.Helper()
	for _, o := range windows() {
		if strings.Contains(o.title, studioExe) || o.class == "ConsoleWindowClass" && (strings.Contains(strings.ToLower(o.title), "quilzo") || slices.Contains(winshell.Running(t.h.folder), o.pid)) {
			t.Errorf("a black window is on the screen: %+v", o)
		}
	}
}

// onTop says whether somebody who looks at the middle of a window sees it.
func onTop(hwnd uintptr) bool {
	x, y := middle(hwnd)
	h, _, _ := user32.NewProc("WindowFromPoint").Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	root, _, _ := user32.NewProc("GetAncestor").Call(h, 2)
	return root == hwnd
}

type edges struct{ left, top, right, bottom int32 }

func edgesOf(hwnd uintptr) (r edges) {
	_, _, _ = user32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

func middle(hwnd uintptr) (x, y int32) {
	r := edgesOf(hwnd)
	return (r.left + r.right) / 2, (r.top + r.bottom) / 2
}

// click presses the mouse on something. To Windows that is somebody at this
// window, which a message sent to it is not: it asks for that before it lets
// a program come to the front.
func click(hwnd uintptr) { clickAt(middle(hwnd)) }

// raise presses the top edge of a window, where its name is: that brings it to
// the front and does nothing in it. Which window Windows puts there when
// another closes depends on what else is open.
func raise(hwnd uintptr) {
	r := edgesOf(hwnd)
	clickAt((r.left+r.right)/2, r.top+16)
}

func clickAt(x, y int32) {
	_, _, _ = user32.NewProc("SetCursorPos").Call(uintptr(x), uintptr(y))
	for _, what := range []uintptr{2, 4} { // down, up
		time.Sleep(50 * time.Millisecond)
		_, _, _ = user32.NewProc("mouse_event").Call(what, 0, 0, 0, 0)
	}
}

// box answers a question of Windows' own and gives its words.
func (t *whole) box(has string, answer uintptr) string {
	t.Helper()
	var words string
	t.until("a box that says “"+has+"”", 90*time.Second, func() bool {
		for _, o := range windows() {
			if o.class != "#32770" || o.title != "Quilzo" {
				continue
			}
			item, _, _ := windowItem.Call(o.hwnd, 0xffff)
			var b [2048]uint16
			_, _, _ = user32.NewProc("SendMessageW").Call(item, 0x000D, 2048, uintptr(unsafe.Pointer(&b[0])))
			if words = syscall.UTF16ToString(b[:]); strings.Contains(words, has) {
				t.until("and it lies over the others", 5*time.Second, func() bool { return onTop(o.hwnd) })
				t.picture("box-" + regexp.MustCompile(`\W+`).ReplaceAllString(strings.ToLower(has), "-"))
				button, _, _ := windowItem.Call(o.hwnd, answer)
				if button == 0 {
					t.Fatalf("it has no button %d", answer)
				}
				click(button)
				return true
			}
		}
		return false
	})
	return words
}

func (t *whole) hand(w top, args ...string) string {
	t.Helper()
	cmd := exec.Command("powershell", append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", `testdata\hand.ps1`, "-Window", strconv.FormatUint(uint64(w.hwnd), 10)}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.picture("not-pressed")
		t.Fatalf("%q in “%s”: %v\n%s", args, w.title, err, out)
	}
	return string(out)
}

// reads gives what a screen reader finds in a window, once some of it is
// there.
func (t *whole) reads(w top, want ...string) (s string) {
	t.Helper()
	t.until(fmt.Sprintf("“%s” reads %q", w.title, want), 30*time.Second, func() bool {
		s = t.hand(w, "-Read")
		return !slices.ContainsFunc(want, func(x string) bool { return !strings.Contains(s, x) })
	})
	return s
}

func (t *whole) press(w top, name string) { t.Helper(); t.hand(w, "-Name", name) }

func (t *whole) say(w top, s string) {
	t.Helper()
	t.hand(w, "-Name", "Ask Quilzo", "-Text", s)
	t.press(w, "Send")
}

func (t *whole) shut(w top) { _, _, _ = postTo.Call(w.hwnd, 0x0010, 0, 0) }

func (t *whole) picture(name string) {
	if t.pictures == "" {
		return
	}
	shot := filepath.Join(t.pictures, "whole-"+name+".png")
	if out, err := exec.Command("powershell", "-NoProfile", "-Command", `Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=[Windows.Forms.Screen]::PrimaryScreen.Bounds; $i=New-Object Drawing.Bitmap $b.Width,$b.Height; [Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save('`+shot+`')`).CombinedOutput(); err != nil {
		t.Logf("no picture: %v %.200s", err, out)
	}
}

// memory is what all of Quilzo takes for itself, in megabytes: this program,
// the studio, and the web view's processes.
func (t *whole) memory(when string, most int) {
	t.Helper()
	out, err := exec.Command("powershell", "-NoProfile", "-Command", `$all = Get-CimInstance Win32_Process
$own = $all | Where-Object { $_.Name -in 'Quilzo.exe','quilzo-studio.exe' }
$view = $all | Where-Object { $_.Name -eq 'msedgewebview2.exe' -and $_.CommandLine -like '*\Quilzo\view*' }
function mb($p) { [int](($p | ForEach-Object { (Get-Process -Id $_.ProcessId -ErrorAction SilentlyContinue).PrivateMemorySize64 } | Measure-Object -Sum).Sum / 1MB) }
"{0} {1} {2} {3} {4}" -f (mb ($own | Where-Object Name -eq 'Quilzo.exe')), (mb ($own | Where-Object Name -eq 'quilzo-studio.exe')), (mb $view), @($view).Count, @($all | Where-Object { $_.Name -in 'conhost.exe' -and $_.ParentProcessId -in $own.ProcessId }).Count`).Output()
	var program, studio, view, processes, consoles int
	if _, e := fmt.Sscan(string(out), &program, &studio, &view, &processes, &consoles); err != nil || e != nil {
		t.Errorf("the memory was not measured: %v %v %q", err, e, out)
		return
	}
	t.Logf("%s: %d MB in all: this program %d, the studio %d, %d processes of the web view %d", when, program+studio+view, program, studio, processes, view)
	if program+studio+view > most {
		t.Errorf("%s: more than %d MB", when, most)
	}
}

// notices are the ones of Quilzo's that Windows still has, and whether it
// shows any on this machine.
func (t *whole) notices() (s string, shows bool) {
	t.Helper()
	out, err := exec.Command("powershell", "-NoProfile", "-Command", `$null = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType=WindowsRuntime]
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('`+appID+`').Setting
[Windows.UI.Notifications.ToastNotificationManager]::History.GetHistory('`+appID+`') | ForEach-Object { $_.Content.GetXml() }`).CombinedOutput()
	if err != nil {
		t.Logf("Windows does not say what it showed: %v %.300s", err, out)
		return "", false
	}
	on, s, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return s, strings.TrimSpace(on) == "Enabled"
}

func (t *whole) limit(what string, took, most time.Duration) {
	t.Helper()
	if took > most {
		t.Errorf("%s took %v, and it may take %v", what, took.Round(time.Millisecond), most)
	}
}

// TestTheWholeOfIt is Quilzo on a PC from the first day to the last: it is
// fetched, put on the PC, used, cut off, replaced by a newer one while it is
// open, and taken away, with the finished programs and everything done by
// what the screen offers. It changes the PC, so it runs where asked: on one
// that is thrown away after.
func TestTheWholeOfIt(tt *testing.T) {
	built := os.Getenv("QUILZO_WHOLE")
	if built == "" {
		tt.Skip("QUILZO_WHOLE is not set")
	}
	t := &whole{T: tt, pictures: os.Getenv("PICTURES"), h: here(nil)}
	downloads, err := desk.Downloads()
	if err != nil {
		t.Fatal(err)
	}
	state, err := desk.State()
	if err != nil {
		t.Fatal(err)
	}
	person, _ := os.UserHomeDir()
	work := filepath.Join(person, "Quilzo")
	for _, dir := range []string{t.h.folder, state, work} {
		if _, err := os.Lstat(dir); err == nil {
			t.Fatalf("%s is there already: this is no fresh PC", dir)
		}
	}
	t.Cleanup(func() { // one that is left open would take the next trial for a second start of itself
		for _, o := range windows() {
			if o.class == "QuilzoWindow" {
				winshell.End(o.pid)
			}
		}
	})
	const newer = "é Asha’s ज (2) quilzo_0.5.1"
	for v, name := range map[string]string{"0.5.0": "quilzo_0.5.0", "0.5.1": newer} { // as somebody has it who fetched it
		if err := os.CopyFS(filepath.Join(downloads, name), os.DirFS(filepath.Join(built, v))); err != nil {
			t.Fatal(err)
		}
	}
	bill := filepath.Join(downloads, "Invoice 7.txt")
	if err := os.WriteFile(bill, []byte("Invoice 7, amount due 12"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(downloads, "quilzo_0.5.0", "Quilzo.exe"), filepath.Join(downloads, newer, "Quilzo.exe")
	open := func(exe string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(exe)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		return cmd
	}
	there := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	runs := func() int { return len(winshell.Running(t.h.folder)) }
	path := personsPath(tt)
	commands := func() int { return strings.Count(personsPath(tt), t.h.bin()) }
	key := regexp.MustCompile(`\s+`)
	registry := func(path string) string {
		out, err := exec.Command("reg", "query", path, "/s").CombinedOutput()
		if err != nil {
			return ""
		}
		return key.ReplaceAllString(string(out), " ")
	}

	t.Log("— fetched, and opened from Downloads")
	open(first)
	w := t.window("Quilzo", 20*time.Second)
	t.press(w, "Put it on this PC")
	t.until("Quilzo is on this PC", 30*time.Second, func() bool { return winshell.VersionListed(appName) == "0.5.0" && winshell.Has(appName) })
	t.picture("installed")
	if !winshell.Alike(first, t.h.exe()) || !there(filepath.Join(t.h.folder, studioExe)) {
		t.Fatal("the programs are not in their folder")
	}
	if !winshell.Same(t.h.command(), filepath.Join(t.h.folder, studioExe)) || commands() != 1 {
		t.Errorf("no command window finds quilzo: %s", personsPath(tt))
	}
	if looksFor(t.h) {
		t.Error("Windows looks for what people send to a web app that is not there")
	}
	if s := registry(`HKCU\Software\Classes\quilzo`); !strings.Contains(s, `"`+t.h.exe()+`" "%1"`) {
		t.Errorf("links: %s", s)
	}
	t.shut(w)
	t.no("Quilzo")

	t.Log("— a virus scanner takes the studio away, and Quilzo is fetched once more")
	studio := filepath.Join(t.h.folder, studioExe)
	if err := winshell.Patient(func() error { return os.Remove(studio) }); err != nil {
		t.Fatal(err)
	}
	open(t.h.exe())
	w = t.window("Quilzo", 20*time.Second)
	t.press(w, "Make a web app")
	web := t.window("Your web app – Quilzo", 20*time.Second)
	t.reads(web, "This did not open.", "A part of Quilzo is not here", "get Quilzo once more", "Open again")
	t.picture("no-studio")
	t.shut(web)
	t.shut(w)
	t.no("Quilzo")
	for _, damaged := range []string{"", studio, t.h.exe()} { // gone, or not all there
		if damaged != "" {
			if err := winshell.Patient(func() error { return os.WriteFile(damaged, []byte("MZ"), 0o700) }); err != nil {
				t.Fatal(err)
			}
		}
		if damaged == "" { // and the scanner is still at the other
			h, err := syscall.CreateFile(wincom.Wide(t.h.exe()), syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			time.AfterFunc(4*time.Second, func() { _ = syscall.CloseHandle(h) })
		}
		open(first)
		w = t.window("Quilzo", 30*time.Second)
		t.until("the one that is kept is open", 5*time.Second, func() bool { return slices.Contains(winshell.Running(t.h.folder), w.pid) })
		if !winshell.Alike(first, t.h.exe()) || !winshell.Alike(filepath.Join(filepath.Dir(first), studioExe), studio) {
			t.Errorf("it is not whole again after %q", damaged)
		}
		t.shut(w)
		t.no("Quilzo")
		t.until("it has ended", 10*time.Second, func() bool { return runs() == 0 })
	}

	t.Log("— opened from the Start menu")
	entry := filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Quilzo.lnk`)
	if err := (desk.Computer{}).Open(entry); err != nil {
		t.Fatal(err)
	}
	took := t.until("its window is there", 20*time.Second, func() bool {
		return slices.ContainsFunc(windows(), func(o top) bool { return o.title == "Quilzo" && strings.HasPrefix(o.class, "Quilzo") })
	})
	t.limit("the window", took, 3*time.Second)
	w = t.window("Quilzo", time.Second)
	t.until("it is the one that is kept", 5*time.Second, func() bool { return slices.Contains(winshell.Running(t.h.folder), w.pid) })
	if s := t.reads(w, "Make a web app"); strings.Contains(s, "Put it on this PC") {
		t.Errorf("the first screen reads:\n%s", s)
	}
	t.memory("with the first screen", 210)

	t.Log("— a web app is made")
	t.say(w, "make a website for Asha’s bakery")
	took = t.until("the window for it is there", 20*time.Second, func() bool { return len(windowsOf(w.pid)) == 2 })
	t.limit("the window for web apps", took, 3*time.Second)
	start := time.Now()
	web = t.window("What shall it be?", 30*time.Second)
	t.limit("the first page of the studio", time.Since(start), 8*time.Second)
	t.reads(web, "What shall it be?")
	t.picture("studio")
	t.memory("with a web app open", 420)
	t.nothingBlack()
	if there, name := (&webs{dir: work}).Made(); !there || name != "Asha’s bakery" {
		t.Errorf("made: %v, %q", there, name)
	}

	t.Log("— the studio falls, and is opened again where it was")
	studios := func() (pids []int) {
		for _, pid := range winshell.Running(t.h.folder) {
			if pid != w.pid {
				pids = append(pids, pid)
			}
		}
		return pids
	}
	if n := len(studios()); n != 2 {
		t.Errorf("%d processes of the studio run, and not one with its site", n)
	}
	for _, pid := range studios() {
		winshell.End(pid)
	}
	stopped := t.window("Your web app – Quilzo", 10*time.Second)
	t.reads(stopped, "This part of Quilzo stopped.")
	t.picture("stopped")
	t.press(stopped, "Open again")
	web = t.window("What shall it be?", 20*time.Second)

	t.Log("— its window is closed, and its memory comes back")
	t.shut(web)
	t.until("the studio has ended", after+15*time.Second, func() bool { return len(studios()) == 0 })
	if !there(filepath.Join(work, ".quilzo", "saved.txt")) {
		t.Error("the studio was ended before it could save")
	}
	t.say(w, "open my website")
	t.window("The stand-in studio", 20*time.Second)

	t.Log("— Quilzo itself is cut off")
	winshell.End(w.pid)
	t.until("nothing of it runs on", 10*time.Second, func() bool { return runs() == 0 })

	t.Log("— everything is closed while something is on its way")
	open(t.h.exe())
	w = t.window("Quilzo", 20*time.Second)
	t.press(w, "Open my web app")
	web = t.window("The stand-in studio", 20*time.Second)
	t.press(web, "Send it")
	start = time.Now()
	t.shut(web)
	t.shut(w)
	t.no("Quilzo")
	open(t.h.exe()) // and once more, for somebody thought of something
	if again := t.window("Quilzo", 5*time.Second); again.pid != w.pid {
		t.Error("another one opened beside the one that sends")
	} else {
		t.shut(again)
	}
	t.no("Quilzo")
	t.Logf("nobody sees it after %d ms", time.Since(start).Milliseconds())
	if arrived := filepath.Join(work, ".quilzo", "arrived.txt"); !there(arrived) {
		t.until("it has arrived all the same", 15*time.Second, func() bool { return there(arrived) })
	}
	t.until("and then nothing of it runs", 15*time.Second, func() bool { return runs() == 0 })

	t.Log("— its web app is online, and people write while Quilzo is closed")
	store := filepath.Join(work, ".quilzo")
	writes := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(store, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fetched := func() bool { return !there(filepath.Join(store, "comes.json")) }
	onceOpen := func() {
		t.Helper()
		open(t.h.exe())
		w = t.window("Quilzo", 20*time.Second)
		t.shut(w)
		t.no("Quilzo")
		t.until("nothing of it runs", 15*time.Second, func() bool { return runs() == 0 })
	}
	writes(closedLookFile, `{"online":true,"quiet":false}`)
	onceOpen()
	if !looksFor(t.h) {
		t.Fatal("Windows does not look for it")
	}
	writes("comes.json", `{"messages":2,"bookings":1,"cancelled":0,"unreadable":1}`)
	start = time.Now()
	if err := winshell.Now(t.h.look()); err != nil { // as Windows starts it every quarter of an hour
		t.Fatal(err)
	}
	t.until("what people sent is here", 30*time.Second, fetched)
	t.until("and nothing of it runs any more", 15*time.Second, func() bool { return runs() == 0 })
	t.Logf("a look takes %d ms", time.Since(start).Milliseconds())
	t.nothingBlack()
	if slices.ContainsFunc(windows(), func(o top) bool { return strings.HasPrefix(o.class, "Quilzo") }) {
		t.Errorf("a window came up for it: %+v", windows())
	}
	t.picture("notice")
	if s, shows := t.notices(); shows && (!strings.Contains(s, "2 new messages, 1 new booking") || !strings.Contains(s, cameLink)) {
		t.Errorf("the notice says %s", s)
	} else {
		t.Logf("notices are shown on this machine: %v: %s", shows, s)
	}
	if err := (desk.Computer{}).Open(cameLink); err != nil { // the notice is pressed
		t.Fatal(err)
	}
	web = t.window("Messages", 30*time.Second)
	t.reads(web, "is there bread on Sunday?")
	t.picture("messages")
	t.shut(web)
	t.until("and nothing of it runs", after+15*time.Second, func() bool { return runs() == 0 })

	t.Log("— the open Quilzo looks when Windows asks for it")
	open(t.h.exe())
	w = t.window("Quilzo", 20*time.Second)
	writes("comes.json", `{}`)
	if err := winshell.Now(t.h.look()); err != nil {
		t.Fatal(err)
	}
	t.until("it has looked", 30*time.Second, fetched)
	if n := len(windowsOf(w.pid)); n != 1 {
		t.Errorf("it has %d windows now", n)
	}
	t.shut(w)
	t.no("Quilzo")
	t.until("nothing of it runs", 15*time.Second, func() bool { return runs() == 0 })

	t.Log("— the person does not want it looked for, and then does")
	writes(closedLookFile, `{"online":true,"quiet":true}`)
	writes("comes.json", `{}`)
	if err := winshell.Now(t.h.look()); err != nil {
		t.Fatal(err)
	}
	t.until("Windows does not start it again", 30*time.Second, func() bool { return !looksFor(t.h) })
	t.until("and nothing of it runs", 15*time.Second, func() bool { return runs() == 0 })
	if fetched() {
		t.Error("it looked all the same")
	}
	writes(closedLookFile, `{"online":true,"quiet":false}`)
	onceOpen()

	t.Log("— a newer one is opened from Downloads while the older is open")
	stays := func() *exec.Cmd { // an assistant has a command running all day
		t.Helper()
		cmd := exec.Command(t.h.command(), "mcp")
		if _, err := cmd.StdinPipe(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		return cmd
	}
	command := stays()
	open(t.h.exe())
	w = t.window("Quilzo", 20*time.Second)
	t.reads(w, "Asha’s bakery", "Open my web app")
	t.press(w, "Open my web app")
	t.window("The stand-in studio", 20*time.Second)
	old := w.pid
	twice := []*exec.Cmd{open(second), open(second)} // pressed twice, as many people do
	asksOnce := func() {
		t.Helper()
		t.until("the second press went away", 15*time.Second, func() bool { return !lives(twice[0].Process.Pid) || !lives(twice[1].Process.Pid) })
		boxes := 0
		for _, o := range windows() {
			if o.class == "#32770" && o.title == "Quilzo" {
				boxes++
			}
		}
		if boxes > 1 {
			t.Errorf("%d boxes ask the same", boxes)
		}
	}
	asksOnce()
	if s := t.box("Quilzo 0.5.0 is on this PC.", 6); !strings.Contains(s, "What you made stays.") {
		t.Error(s)
	}
	t.until("the newer one is in its place", 40*time.Second, func() bool { return winshell.VersionListed(appName) == "0.5.1" && winshell.Alike(second, t.h.exe()) })
	t.until("and is open", 20*time.Second, func() bool {
		return slices.ContainsFunc(windows(), func(o top) bool {
			return o.title == "Quilzo" && o.pid != old && slices.Contains(winshell.Running(t.h.folder), o.pid)
		})
	})
	w = t.window("Quilzo", time.Second)
	t.until("before the others", 5*time.Second, func() bool { return onTop(w.hwnd) })
	if !there(filepath.Join(work, ".quilzo", "saved.txt")) {
		t.Error("the older studio was ended before it could save")
	}
	if lives(command.Process.Pid) {
		t.Error("a command of the older one runs on")
	}
	if left, _ := filepath.Glob(filepath.Join(t.h.folder, "*")); len(left) != 3 {
		t.Errorf("in its folder are %q", left)
	}
	if left, _ := filepath.Glob(filepath.Join(t.h.bin(), "*")); len(left) != 1 || !winshell.Alike(t.h.command(), filepath.Join(filepath.Dir(second), studioExe)) || commands() != 1 {
		t.Errorf("the commands are not of the newer one: %q, %s", left, personsPath(tt))
	}
	if !looksFor(t.h) {
		t.Error("Windows does not look any more")
	}

	t.Log("— the older one is opened again by mistake")
	mistake := open(first)
	t.until("it gives way to the one that is kept", 15*time.Second, func() bool {
		return !lives(mistake.Process.Pid)
	})
	if v := winshell.VersionListed(appName); v != "0.5.1" {
		t.Errorf("Windows lists %s", v)
	}

	t.Log("— it is taken off this PC while it is open")
	if err := winshell.Each(winshell.Daily{Name: t.h.task(), About: "a trial", Exe: t.h.exe(), Args: "evening", Hour: 19}); err != nil {
		t.Error(err)
	}
	t.press(w, "Open my web app")
	t.window("The stand-in studio", 20*time.Second)
	_ = os.Remove(filepath.Join(work, ".quilzo", "saved.txt"))
	command = stays()
	list := registry(`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Quilzo`)
	for _, want := range []string{"DisplayName REG_SZ Quilzo", "DisplayVersion REG_SZ 0.5.1", "Publisher REG_SZ Rashik Adhikari", `UninstallString REG_SZ "` + t.h.exe() + `" uninstall`} {
		if !strings.Contains(list, want) {
			t.Errorf("Windows' list has no %s: %s", want, list)
		}
	}
	for i := range twice {
		twice[i] = exec.Command(t.h.exe(), "uninstall")
		twice[i].Dir = t.h.folder // as the Start menu has it, and it has to go all the same
		if err := twice[i].Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = twice[i].Wait() }()
	}
	asksOnce()
	if s := t.box("Take Quilzo off this PC?", 6); !strings.Contains(s, work) || !strings.Contains(s, "stays online") {
		t.Errorf("it does not say what stays, and where: %s", s)
	}
	if s := t.box("Quilzo is off this PC.", 2); !strings.Contains(s, work) {
		t.Errorf("it does not say where the work is: %s", s)
	}
	t.until("nothing of it runs", 10*time.Second, func() bool { return runs() == 0 })
	t.until("its last copy is gone", 10*time.Second, func() bool {
		left, _ := filepath.Glob(filepath.Join(os.TempDir(), "Quilzo-*.exe"))
		return len(left) == 0
	})
	if lives(command.Process.Pid) || looksFor(t.h) || personsPath(tt) != path {
		t.Errorf("it left something: a command %v, looking %v, or a folder for commands, which were\n%s\nand are\n%s", lives(command.Process.Pid), looksFor(t.h), path, personsPath(tt))
	}
	if there(t.h.folder) || there(entry) || winshell.IsEach(t.h.task()) || winshell.VersionListed(appName) != "" ||
		registry(`HKCU\Software\Classes\quilzo`) != "" {
		t.Errorf("it left something: folder %v, entry %v, evening %v, list %q, links %q", there(t.h.folder), there(entry),
			winshell.IsEach(t.h.task()), winshell.VersionListed(appName), registry(`HKCU\Software\Classes\quilzo`))
	}
	es, _ := os.ReadDir(state)
	for _, e := range es {
		if !slices.Contains([]string{"settings.json", "talks", "sorted"}, e.Name()) {
			t.Errorf("%s stayed in its own folder", e.Name())
		}
	}
	// What the person made is all there.
	if b, err := os.ReadFile(filepath.Join(work, ".quilzo", "saved.txt")); string(b) != "saved\n" {
		t.Errorf("the web work was not saved at the end: %q, %v", b, err)
	}
	if there, name := (&webs{dir: work}).Made(); !there || name != "Asha’s bakery" {
		t.Errorf("the web app: %v, %q", there, name)
	}
	if !there(bill) {
		t.Error("a file of the person's is gone")
	}
	t.picture("taken-off")
}

// TestWithTheStudioItself makes a web app with the real second program, from
// a few words to the finished site in a window, as somebody would who has
// never made one. It works in folders of its own.
func TestWithTheStudioItself(tt *testing.T) {
	built := os.Getenv("QUILZO_REAL")
	if built == "" {
		tt.Skip("QUILZO_REAL is not set")
	}
	t := &whole{T: tt, pictures: os.Getenv("PICTURES"), h: here(nil)}
	person, _ := os.UserHomeDir()
	at, err := os.MkdirTemp(person, "é Asha’s ज real-") // a person’s folder can have any letters
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(at) })
	work, state := filepath.Join(at, "work"), filepath.Join(at, "Quilzo")
	if err := os.MkdirAll(filepath.Join(at, "Downloads"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(built, "Quilzo.exe"))
	cmd.Env = append(os.Environ(), "QUILZO_PC_FOLDER="+filepath.Join(at, "Downloads"), "QUILZO_PC_STATE="+state, "QUILZO_PC_WORK="+work)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	defer func() {
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(state, "studio.txt"))
			t.Logf("the studio said:\n%s", b[max(0, len(b)-4000):])
			winshell.End(cmd.Process.Pid)
		}
	}()
	w := t.window("Quilzo", 20*time.Second)
	t.reads(w, "Make a web app")
	t.say(w, "make a website for Asha’s bakery")
	start := time.Now()
	web := t.other(w, 10*time.Second)
	t.until("the studio’s page is there", time.Minute, func() bool { return strings.HasSuffix(t.titleOf(web), " — Quilzo") })
	t.limit("the first start of the studio", time.Since(start), 15*time.Second)
	t.reads(web, "What would you like to make?")
	t.picture("real-1")
	t.press(web, "Start")
	t.reads(web, "What is it called?")
	t.hand(web, "-Name", "The name people will see*", "-Text", "Asha’s bakery")
	t.hand(web, "-Name", "Yes*", "-Pick") // people can write to them here
	t.picture("real-2")
	start = time.Now()
	t.press(web, "Make it")
	t.reads(web, "Look at it and change it")
	t.limit("making it", time.Since(start), 20*time.Second)
	t.picture("real-3")
	t.memory("with the real studio", 520)
	if there, name := (&webs{dir: work}).Made(); !there || name != "Asha’s bakery" {
		t.Errorf("made: %v, %q", there, name)
	}
	t.press(web, "Publish it on this computer")
	t.reads(web, "This puts your changes into the web app on this computer.")
	t.picture("real-4")
	t.hand(web, "-Button", "-Name", "Publish")
	t.press(web, "Open it*")
	t.until("the finished site in a window", 30*time.Second, func() bool { return len(windowsOf(w.pid)) == 3 })
	time.Sleep(2 * time.Second)
	t.picture("real-5")
	t.memory("with the site open as well", 600)
	t.nothingBlack()
	t.Log("— closed by mistake, and opened again while the studio still runs")
	for _, o := range windowsOf(w.pid) {
		if o.hwnd != w.hwnd {
			t.shut(o)
		}
	}
	t.until("only the talk is open", 15*time.Second, func() bool { return len(windowsOf(w.pid)) == 1 })
	raise(w.hwnd)
	t.reads(w, "Open my web app") // it offered to make one while it was behind
	t.press(w, "Open my web app")
	web = t.other(w, 10*time.Second)
	t.reads(web, "Look at it and change it")
	t.picture("real-6")
	t.Log("— commands are let in with one press, and stopped with another")
	typed := func(want int, says string, args ...string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(built, studioExe), append([]string{"--root", filepath.Join(work, ".quilzo")}, args...)...)
		if out, _ := cmd.CombinedOutput(); cmd.ProcessState.ExitCode() != want || !strings.Contains(string(out), says) {
			t.Errorf("quilzo %s ends with %d and says %.400q", strings.Join(args, " "), cmd.ProcessState.ExitCode(), out)
		}
	}
	const lets, stops = "Let commands and Claude work here", "Let them work here no more"
	typed(3, lets, "online", "status")
	t.until("the settings are there", 40*time.Second, func() bool {
		if strings.Contains(t.hand(web, "-Read"), lets) {
			return true
		}
		t.hand(web, "-Last", "-Name", "Settings")
		return false
	})
	t.press(web, lets)
	t.reads(web, stops)
	t.picture("real-7")
	typed(0, "online", "online", "status")
	typed(0, "", "--json", "next")
	typed(3, "is more than commands and Claude may do here", "publish")
	t.press(web, stops)
	t.reads(web, lets)
	typed(3, lets, "online", "status")
	if _, err := os.Stat(filepath.Join(person, ".quilzo", "token")); err == nil {
		t.Error("the key stays")
	}
	for _, o := range windowsOf(w.pid) {
		t.shut(o)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.picture("real-never-ended")
		t.Fatalf("it does not end: %+v", windowsOf(w.pid))
	}
	if n := t.count(studioExe); n != 0 {
		t.Errorf("%d processes of the studio stay", n)
	}
}

// other waits for a window of the same program beside this one.
func (t *whole) other(w top, within time.Duration) (o top) {
	t.Helper()
	t.until("another window", within, func() bool {
		for _, x := range windowsOf(w.pid) {
			if x.hwnd != w.hwnd {
				o = x
				return true
			}
		}
		return false
	})
	return o
}

func (t *whole) titleOf(w top) string {
	for _, o := range windows() {
		if o.hwnd == w.hwnd {
			return o.title
		}
	}
	return ""
}

func (t *whole) count(exe string) int {
	out, _ := exec.Command("tasklist", "/FI", "IMAGENAME eq "+exe, "/FO", "CSV", "/NH").Output()
	return strings.Count(string(out), exe)
}

func lives(pid int) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	r, _ := syscall.WaitForSingleObject(h, 0)
	return r == syscall.WAIT_TIMEOUT
}

func windowsOf(pid int) (out []top) {
	for _, o := range windows() {
		if o.pid == pid && strings.HasPrefix(o.class, "Quilzo") {
			out = append(out, o)
		}
	}
	return out
}

// small gives the folder of a disk of its own, with so many megabytes, and
// what fills it and empties it again.
func (t *whole) small(mb int) (root string, fill func(left int64), empty func()) {
	t.Helper()
	disk := filepath.Join(os.TempDir(), "small.vhdx")
	part := func(lines ...string) {
		t.Helper()
		cmd := exec.Command("diskpart")
		cmd.Stdin = strings.NewReader(strings.Join(lines, "\r\n") + "\r\nexit\r\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("no small disk: %v\n%s", err, out)
		}
	}
	pick := `select vdisk file="` + disk + `"`
	part(fmt.Sprintf(`create vdisk file="%s" maximum=%d type=expandable`, disk, mb), pick, "attach vdisk", "create partition primary", "format quick fs=ntfs label=small", "assign letter=Q")
	t.Cleanup(func() { part(pick, "detach vdisk"); _ = os.Remove(disk) })
	root = `Q:\`
	t.until("the small disk is there", 20*time.Second, func() bool { _, err := os.Stat(root); return err == nil })
	var full []string
	return root, func(left int64) {
			t.Helper()
			full = append(full, filepath.Join(root, fmt.Sprintf("full-%d.bin", len(full))))
			t.until("the small disk is filled", 20*time.Second, func() bool { // others write on it meanwhile
				var free int64
				_, _, _ = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW").Call(uintptr(unsafe.Pointer(wincom.Wide(root))), uintptr(unsafe.Pointer(&free)), 0, 0)
				return free <= left || exec.Command("fsutil", "file", "createnew", full[len(full)-1], strconv.FormatInt(free-left, 10)).Run() == nil
			})
		}, func() {
			for _, f := range full {
				_ = os.Remove(f)
			}
		}
}

// brim keeps a full disk full until stop. The web view lets go of a little of
// it now and then, and what a publish writes is small enough to fit there.
func (t *whole) brim(root string) (stop func()) {
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		var mine []string
		defer func() {
			for _, f := range mine {
				_ = os.Remove(f)
			}
		}()
		room := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
		for {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
			var free int64
			_, _, _ = room.Call(uintptr(unsafe.Pointer(wincom.Wide(root))), uintptr(unsafe.Pointer(&free)), 0, 0)
			if free <= 0 {
				continue
			}
			name := filepath.Join(root, fmt.Sprintf("brim-%d.bin", len(mine)))
			f, err := os.Create(name)
			if err != nil {
				continue
			}
			mine = append(mine, name)
			for size := free; size >= 512 && f.Truncate(size) != nil; size /= 2 {
			}
			_ = f.Close()
		}
	}()
	var once sync.Once
	stop = func() { once.Do(func() { close(done); <-ended }) }
	t.Cleanup(stop)
	return stop
}

// TestAFullDisk is somebody whose disk has no room left: Quilzo opens, says
// so where it matters, and goes on once there is some.
func TestAFullDisk(tt *testing.T) {
	built := os.Getenv("QUILZO_REAL")
	if built == "" {
		tt.Skip("QUILZO_REAL is not set")
	}
	t := &whole{T: tt, pictures: os.Getenv("PICTURES"), h: here(nil)}
	root, fill, empty := t.small(400)
	downloads := filepath.Join(root, "Downloads")
	if err := os.MkdirAll(downloads, 0o700); err != nil {
		t.Fatal(err)
	}
	fill(1 << 20)
	cmd := exec.Command(filepath.Join(built, "Quilzo.exe"))
	cmd.Env = append(os.Environ(), "QUILZO_PC_FOLDER="+downloads, "QUILZO_PC_STATE="+filepath.Join(root, "Quilzo"), "QUILZO_PC_WORK="+filepath.Join(root, "work"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { winshell.End(cmd.Process.Pid); _ = cmd.Wait() })
	const says = "The disk of this PC is full, and a page needs some room on it. Delete something you do not need."
	w := t.window(says, 20*time.Second)
	t.picture("full")
	empty()
	click(w.hwnd) // as it says to
	t.reads(w, "Make a web app")
	fill(1 << 20)
	t.press(w, "Make a web app")
	web := t.window(says, 20*time.Second)
	t.picture("full-web")
	empty()
	click(web.hwnd)
	// The studio had no room either, or had just enough.
	t.until("it opens", 30*time.Second, func() bool {
		s := t.hand(web, "-Read")
		if strings.Contains(s, "This did not open.") {
			if !strings.Contains(s, "The disk of this PC is full") {
				t.Errorf("it does not say why: %s", s)
			}
			t.press(web, "Open again")
		}
		return strings.Contains(s, "What would you like to make?")
	})
	t.reads(web, "What would you like to make?")
	t.hand(web, "-Name", "Say it in your own words", "-Text", "a website for Asha’s bakery")
	fill(2 << 20) // what it is made of is kept twice
	t.press(web, "Start")
	t.reads(web, "What is it called?")
	t.hand(web, "-Name", "The name people will see*", "-Text", "Asha’s bakery")
	t.hand(web, "-Name", "Yes*", "-Pick") // people can write to them here
	t.press(web, "Make it")
	t.reads(web, "Look at it and change it") // it takes little
	t.press(web, "Publish it on this computer")
	t.reads(web, "This puts your changes into the web app on this computer.")
	fill(0)
	stop := t.brim(root)
	t.hand(web, "-Button", "-Name", "Publish")
	t.until("the studio says it as well", 30*time.Second, func() bool {
		s := t.hand(web, "-Read")
		return strings.Contains(s, "The disk of this computer is full, so this could not be finished.")
	})
	t.picture("full-2")
	stop()
	empty()
	// Nothing is lost, and the same press does it now.
	t.hand(web, "-Button", "-Name", "Publish")
	t.reads(web, "Open it")
	t.picture("full-3")
	t.shut(web)
	t.shut(w)
	t.no("Quilzo")
	t.until("the studio has ended", 20*time.Second, func() bool { return t.count(studioExe) == 0 })
	t.noDoors(filepath.Join(root, "Quilzo"), filepath.Join(root, "work"))

	fill(8 << 20)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="everything.zip"`)
		_, _ = io.CopyN(w, zeros{}, 40<<20)
	})}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	at := fmt.Sprintf("http://localhost:%d", l.Addr().(*net.TCPAddr).Port)
	came := make(chan error, 1)
	view, err := os.MkdirTemp("", "quilzo-full-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(view) }) // the web view may still be letting go of it
	if err := window.Run(view, func(a *window.App) error {
		w, err := a.Open(window.Options{ID: "files", Title: "Files", Handler: http.NotFoundHandler(), Local: true, Downloads: downloads,
			Saved: func(_ string, err error) { came <- err }})
		if err != nil {
			return err
		}
		go func() {
			defer w.Close()
			_ = w.Lead(at+"/", at)
			select {
			case err := <-came:
				if !errors.Is(err, window.ErrFull) {
					t.Errorf("a file there is no room for: %v", err)
				}
			case <-time.After(30 * time.Second):
				t.Error("nobody is told of a file there is no room for")
			}
		}()
		return nil
	}); err != nil {
		t.Error(err)
	}
}

// noDoors looks for an address that opens the studio in every file that is
// kept. The web view's own history has the ones it went to, which are used up
// by then, and nothing else may have any.
func (t *whole) noDoors(dirs ...string) {
	t.Helper()
	door := regexp.MustCompile(`localhost:\d+/desk/[A-Za-z0-9_-]{20,}`)
	read := 0
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil { // the web view ends a little later
				return nil
			}
			if read++; door.Match(b) && !strings.Contains(path, `\EBWebView\`) {
				t.Errorf("an address that opens the studio stands in %s", path)
			}
			return nil
		})
	}
	if read < 20 {
		t.Errorf("only %d files were looked through", read)
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }
