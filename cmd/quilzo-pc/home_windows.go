// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/beside"
	"github.com/quilzo/quilzo/internal/desk"
	"github.com/quilzo/quilzo/internal/window"
	"github.com/quilzo/quilzo/internal/winshell"
)

const (
	// appID is the window's own, so the entry, the window and the notices
	// are one thing in the taskbar.
	appID     = "Quilzo.desk"
	appName   = "Quilzo"
	scheme    = "quilzo"
	didLink   = scheme + ":did"
	savedLink = scheme + ":saved"
	talkLink  = scheme + ":talk" // which only opens Quilzo, as any link of its scheme does
)

// missing is said when the studio is not beside this program, or another
// file has its name.
const missing beside.Said = "A part of Quilzo is not here: the file " + studioExe + ", which belongs beside this one. " +
	"If you opened Quilzo inside a zip folder, press “Extract all” there first, and open Quilzo from the folder that comes. Otherwise get Quilzo once more."

// home is Quilzo kept on this PC, for this person only: a copy of both
// programs in the folder Windows has for a person's own, an entry in the
// Start menu, a line in Windows' list of what is installed, the word quilzo
// where somebody types commands, a time in the evening, and a look at what
// people sent every quarter of an hour. The copy is there because somebody
// tidies the folder they fetched it into; Quilzo does so itself.
//
// Where Quilzo came from the Microsoft Store, Windows does all of that but
// the times, and store is what it calls Quilzo then.
type home struct {
	name, folder, store string
	// studio gives the second program, and leave starts taking all away.
	studio func() (string, error)
	leave  func() error

	mu    sync.Mutex
	asked bool // the planner was asked, and said:
	eve   bool
	read  bool // both programs were compared, and are:
	alike bool
}

func here(studio func() (string, error)) *home {
	h := &home{name: appName, folder: filepath.Join(winshell.Programs(), "Quilzo"), studio: studio, store: winshell.Package()}
	if h.store != "" {
		h.leave = func() error { return desk.Computer{}.Open("ms-settings:appsfeatures") }
		return h
	}
	h.leave = func() error { return exec.Command(h.exe(), "uninstall").Start() } // #nosec G204 -- this program
	return h
}

func (h *home) exe() string {
	if h.store != "" {
		return winshell.Alias("Quilzo.exe")
	}
	return filepath.Join(h.folder, "Quilzo.exe")
}

// bin is the folder of the one program that is found by its name. It is not
// the folder above, for Windows makes no difference between quilzo.exe and
// Quilzo.exe, which opens a window.
func (h *home) bin() string { return filepath.Join(h.folder, "bin") }

func (h *home) command() string { return filepath.Join(h.bin(), "quilzo.exe") }

// commands has `quilzo` found where somebody types commands. Nothing in the
// window needs that, so where Windows does not have it, Quilzo is on this PC
// all the same, and the manual says where the command lies.
func (h *home) commands() {
	if winshell.Also(filepath.Join(h.folder, studioExe), h.command()) == nil {
		_ = winshell.OnPath(h.bin())
	}
}

// called is the name its notices go by.
func called() string {
	if id := winshell.Package(); id != "" {
		return id
	}
	return appID
}

// parts are the programs by their names, and where they lie now.
func (h *home) parts() (map[string]string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	second, err := h.studio()
	if err != nil {
		return nil, err
	}
	return map[string]string{filepath.Base(h.exe()): self, studioExe: second}, nil
}

// Kept says no as well when the copy is of another version than this one, so
// that putting it there once more brings the new one.
func (h *home) Kept() bool {
	if h.store != "" {
		return true
	}
	if !winshell.Has(h.name) {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.read {
		self, err := os.Executable()
		h.read, h.alike = true, err == nil && winshell.Alike(self, h.exe())
	}
	return h.alike
}

func (h *home) Keep() error {
	if h.store != "" {
		return nil
	}
	defer func() { h.mu.Lock(); h.read = false; h.mu.Unlock() }()
	from, err := h.parts()
	if err != nil {
		return err
	}
	if err := winshell.Install(h.folder, from); err != nil {
		return err
	}
	h.commands()
	return errors.Join(winshell.Link(scheme, h.exe()),
		winshell.Put(winshell.Entry{ID: appID, Name: h.name, About: "Put your files in order and make web apps", Exe: h.exe()}), h.list())
}

// list puts it on Windows' list of what is installed.
func (h *home) list() error {
	return winshell.List(h.name, winshell.Listed{Name: h.name, Version: strings.TrimPrefix(version, "v"), By: "Rashik Adhikari", Folder: h.folder, Exe: h.exe(), Remove: "uninstall"})
}

func (h *home) Evenings() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.asked {
		h.asked, h.eve = true, winshell.IsEach(h.task())
	}
	return h.eve
}

func (h *home) task() string { return h.name + ", each evening" }

func (h *home) SetEvenings(on bool) error {
	do := func() error { return winshell.Never(h.task()) }
	if on {
		if !h.Kept() { // a notice needs an entry to come from
			if err := h.Keep(); err != nil {
				return err
			}
		}
		do = h.each
	}
	err := do()
	h.mu.Lock()
	h.asked = false
	h.mu.Unlock()
	return err
}

// look is the planner's name for looking while Quilzo is closed.
func (h *home) look() string { return h.name + ", what people sent" }

// looking says whether Windows starts that, and whether it is to be asked
// again already: it ends by itself as the evenings do (goOn), and is asked
// halfway and not at every look.
func (h *home) looking() (on, ends bool) {
	end, on := winshell.Until(h.look())
	return on, on && time.Until(end) < 30*24*time.Hour
}

func (h *home) setLooking(on bool) error {
	if !on {
		return winshell.Never(h.look())
	}
	first := time.Now().Add(everyClosed)
	return winshell.Each(winshell.Daily{Name: h.look(), About: "Looks whether somebody wrote or booked, while Quilzo is closed. Quilzo, Settings, ends it.",
		Exe: h.exe(), Args: "look", Hour: first.Hour(), Minute: first.Minute(), Every: everyClosed})
}

func (h *home) each() error {
	return winshell.Each(winshell.Daily{Name: h.task(), About: "Puts your Downloads in order, as you set it in Quilzo.",
		Exe: h.exe(), Args: "evening", Hour: desk.EveningHour})
}

// goOn asks for the evenings after this one as well. Windows ends them by
// itself when nobody has asked for sixty days, as when Quilzo was taken off
// this PC in a way that never told it.
func (h *home) goOn() {
	if h.Evenings() {
		_ = h.each() // and if not, it is asked again tomorrow
	}
}

// Clears is so where the Microsoft Store put Quilzo on this PC: Windows keeps
// what such a program writes for itself with the program.
func (h *home) Clears() bool { return h.store != "" }

// Leave has all of it taken away, by the one way there is: that asks first,
// and it ends this program when the answer is yes.
func (h *home) Leave() error { return h.leave() }

// out takes away what Windows knows of Quilzo. The programs go last, and not
// here, for one cannot go while it runs.
func (h *home) out() error {
	if err := errors.Join(h.SetEvenings(false), h.setLooking(false), winshell.OffPath(h.bin()), winshell.Take(h.name), winshell.Unlink(scheme)); err != nil {
		return err // and it stays on the list, from where it can be tried again
	}
	return winshell.Unlist(h.name)
}

// inside says whether this program is the one that is kept.
func (h *home) inside() bool {
	self, err := os.Executable()
	return err == nil && winshell.Same(self, h.exe())
}

// whole says whether the one that is kept has all it needs, where it is the
// same as this program: a virus scanner may have taken the studio away, or a
// power cut half of it.
func (h *home) whole() bool {
	second := filepath.Join(h.folder, studioExe)
	fi, err := os.Stat(second)
	return err == nil && fi.Mode().IsRegular() && right(second)
}

// settle is what comes first when Quilzo is opened from somewhere else, as
// from Downloads, and is on this PC already: the one that is kept is opened,
// and is made this one where this is newer. Where it is of this version and
// something is wrong with it, it is made this one without a question: whoever
// was told to get Quilzo once more has done so. It says whether that was all.
func (h *home) settle(args []string) (bool, error) {
	if h.inside() {
		winshell.Sweep(h.folder)
		winshell.Sweep(h.bin())
		return false, nil
	}
	if _, err := os.Stat(h.exe()); err != nil {
		return false, nil
	}
	self, err := os.Executable()
	if err != nil {
		return false, err
	}
	had, mine := winshell.VersionListed(h.name), strings.TrimPrefix(version, "v")
	same := winshell.Alike(self, h.exe())
	mends, renews := same && !h.whole() || !same && had == mine, !same && newer(version, had)
	if mends {
		_, err := h.parts()
		mends = err == nil // this one may not have all of it either
	}
	if mends || renews {
		if !window.First("place") {
			return true, nil // pressed twice, and at it already
		}
		if !mends {
			text := "Quilzo is on this PC already. Put this newer one in its place?\n\nWhat you made stays."
			if had != "" {
				text = fmt.Sprintf("Quilzo %s is on this PC. Put the newer %s in its place?\n\nWhat you made stays.", had, mine)
			}
			renews = window.Agree("Quilzo", text)
		}
		if mends || renews {
			if err := h.renew(true); err != nil {
				return false, err
			}
		}
	}
	window.Pass()
	// What was just put there is often being looked at by a virus scanner.
	return true, winshell.Patient(func() error { return exec.Command(h.exe(), args...).Start() }) // #nosec G204 -- this program, as it is kept
}

// renew puts this program in the place of the one that is kept.
func (h *home) renew(asks bool) error {
	if _, err := h.parts(); err != nil { // before anything is closed
		return err
	}
	if err := h.quiet(asks); err != nil {
		return err
	}
	return h.Keep()
}

// errOpen is a Quilzo that stays open, and errNo one that is to.
var (
	errOpen = errors.New("Quilzo is still open. Close it, and try once more")
	errNo   = fmt.Errorf("%w", errOpen)
)

// patience is how long an open Quilzo has to close. A page with something
// unsaved asks the person first.
const patience = time.Minute

// quiet has every Quilzo that is open close, and says what is wrong where one
// is left. What runs by its name in a command window, or for Claude, is then
// ended without a question: nobody sees it, and what it writes is whole on the
// disk at every moment.
func (h *home) quiet(asks bool) error {
	err := h.shut(asks)
	if err == nil {
		h.endCommands()
	}
	return err
}

func (h *home) endCommands() {
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		run := winshell.Running(h.bin())
		if len(run) == 0 {
			return
		}
		for _, pid := range run {
			winshell.End(pid)
		}
	}
}

func (h *home) shut(asks bool) error {
	gone := func(within time.Duration) bool {
		for end := time.Now().Add(within); ; time.Sleep(50 * time.Millisecond) {
			if len(winshell.Running(h.folder)) == 0 && !window.Runs() {
				return true
			}
			if time.Now().After(end) {
				return false
			}
		}
	}
	// What has no window is the evening's work or a look at what people sent,
	// and most of the time it is done in a moment.
	if gone(0) || window.Ask(toEnd) && gone(patience) || gone(10*time.Second) {
		return nil
	}
	if !asks {
		return errOpen
	}
	if !window.Agree("Quilzo", "Quilzo is still open. Close it now?\n\nWhat is not saved in it would be lost.") {
		return errNo
	}
	for _, pid := range winshell.Running(h.folder) {
		winshell.End(pid)
	}
	if !gone(5 * time.Second) { // one that was started as an administrator cannot be ended from here
		return errOpen
	}
	return nil
}

// uninstall is what Windows starts from its list of what is installed.
func uninstall(h *home, work string) error {
	if !window.First("off") {
		return nil // pressed twice, and asked already
	}
	keeps := "What you made stays."
	if there, _ := (&webs{dir: work}).Made(); there {
		keeps = "What you made stays. Your web app is in\n" + work
	}
	if c, _ := wantsLook(filepath.Join(work, ".quilzo")); c.Online {
		keeps += "\n\nIt also stays online, and nobody would fetch what people send there. To end that, press No, and take it down in Quilzo first."
	}
	if !window.Agree("Quilzo", "Take Quilzo off this PC?\n\n"+keeps) {
		return nil
	}
	window.Pass() // the copy that ends this says the last word
	if err := h.quiet(true); err == errNo {
		return nil
	} else if err != nil {
		return err
	}
	return h.off()
}

// off takes Quilzo off this PC. The programs are for a copy of this one
// somewhere else, which can remove it. Where that cannot be had, as on a disk
// that is full, Quilzo stays on Windows' list, from where it can be tried
// again.
func (h *home) off() error {
	if err := h.out(); err != nil {
		return err
	}
	if err := winshell.Last("finish"); err != nil {
		return errors.Join(err, h.list())
	}
	return nil
}

// finish removes the programs and what only they need. What the person made,
// said and set stays.
func finish(h *home, state, work string) error {
	defer winshell.Gone()
	for end := time.Now().Add(20 * time.Second); len(winshell.Running(h.folder)) > 0 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
	}
	h.endCommands() // whoever started one may have started it again
	left := h.programsGone()
	for _, name := range []string{"view", "view-local", "part"} {
		for range 40 { // the web view lets go of its folder a moment later
			if os.RemoveAll(filepath.Join(state, name)) == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	for _, name := range []string{"fell.txt", "studio.txt"} {
		_ = os.Remove(filepath.Join(state, name))
	}
	if left != nil {
		return left
	}
	text := "Quilzo is off this PC."
	if there, _ := (&webs{dir: work}).Made(); there {
		text += "\n\nYour web app is still in\n" + work
	}
	window.Say("Quilzo", text)
	return nil
}

func (h *home) programsGone() error {
	winshell.Sweep(h.folder)
	winshell.Sweep(h.bin())
	var err error
	for _, file := range []string{h.command(), filepath.Join(h.folder, filepath.Base(h.exe())), filepath.Join(h.folder, studioExe)} {
		for range 200 { // whoever looks at new files may hold one for a while
			if err = os.Remove(file); err == nil || errors.Is(err, os.ErrNotExist) {
				err = nil
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			return fmt.Errorf("Quilzo is out of the Start menu, and this file could not be removed: %w", err)
		}
	}
	_ = os.Remove(h.bin()) // only when it is empty
	_ = os.Remove(h.folder)
	return nil
}

// second finds the studio: beside this program, or, when that was opened
// inside a zip folder and Windows took out only the one file, in that folder.
func second(downloads, state string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	at := filepath.Join(filepath.Dir(self), studioExe)
	if fi, err := os.Stat(at); err == nil && fi.Mode().IsRegular() && right(at) {
		return at, nil
	}
	part := filepath.Join(state, "part")
	if at = filepath.Join(part, studioExe); studioSum != "" && right(at) {
		return at, nil // taken out before
	}
	if at, err := fromZip(self, os.TempDir(), downloads, part); err == nil && right(at) {
		return at, nil
	}
	return "", missing
}

// right says whether a file is the studio this program belongs to, once for
// each file as it is now.
func right(path string) bool {
	if studioSum == "" {
		return true
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	key := fmt.Sprint(path, fi.Size(), fi.ModTime().UnixNano())
	if v, ok := looked.Load(key); ok {
		return v.(bool)
	}
	is := false
	if winshell.Patient(func() error {
		f, err := atomicfile.Open(path) // #nosec G304 -- one of two places for this program's second half
		if err != nil {
			return err
		}
		defer f.Close()
		is = beside.Is(f, studioSum)
		return nil
	}) != nil {
		return false
	}
	looked.Store(key, is)
	return is
}

var looked sync.Map
