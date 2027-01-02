// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// What publishing is where one person has a web app of their own. In a team's
// store it is the moment visitors see something. Here it keeps the web app as
// it is, on this computer, and other people see it after a press in the Quilzo
// window (pagesonline.go). The command and the tool keep their names, which
// scripts know, and say what they did.

// keptHere is that said after it was done.
func keptHere(root string) string { return "Your web app is kept as it is now. " + onlineAfter(root) }

// onlineAfter is what puts it before other people.
func onlineAfter(root string) string {
	return "Other people see it after you press " + putWord(root) + " in the Quilzo window."
}

// putWord is what that button is called just now, as the window has it.
func putWord(root string) string {
	if k, err := loadPages(root); err == nil && k.Site != "" {
		return "Put the change online"
	}
	return "Put it online"
}

// keptThere is the version they worked on that was kept last, "" for none.
// What visitors get is made from it, without what nobody wrote yet, and is
// never what somebody compares their own pages with.
func keptThere(s *store.Store) string { return site.MadeFrom(s, s.GetRef(site.RefLive)) }

// keepToGoBackTo writes one person's web app down whole after a command or a
// tool kept it, as the window does: what they go back to later is all of it,
// with the questions that were open, and not the pages visitors got.
func keepToGoBackTo(root, dir string, s *store.Store, caller *Caller) {
	if !isOnePersons(root) {
		return
	}
	if _, err := keepAsItWas(root, dir, s); err != nil {
		record(root, caller.auditRecord("version.keep", "/", audit.Failure, map[string]string{"detail": clip(err.Error(), 300)}))
	}
}

// rollbackWhole goes back for one person as What people saw before does: the
// whole web app, and the pages they work on with it. Moved alone, what was
// kept would be taken away again by the next press.
func rollbackWhole(root string, s *store.Store, steps int, caller *Caller) (site.Publication, error) {
	pub := site.Publication{Previous: s.GetRef(site.RefLive)}
	list, err := loadAsItWas(root)
	if err != nil {
		return pub, err
	}
	now := keptThere(s)
	list = slices.DeleteFunc(list, func(w asItWas) bool { return !w.Public || w.Commit == now })
	switch {
	case steps < 1:
		return pub, errMisused{errors.New("go back at least one")}
	case len(list) == 0:
		return pub, errNotFound{errors.New("there is nothing from before to go back to")}
	case steps > len(list):
		return pub, errNotFound{fmt.Errorf("there are only %d from before to go back to", len(list))}
	}
	if _, err := goBackTo(root, filepath.Join(filepath.Dir(root), "templates"), s, list[len(list)-steps].ID, false, caller); err != nil {
		return pub, err
	}
	pub.Published = s.GetRef(site.RefLive)
	pub.Changes, err = site.Diff(s, pub.Previous, pub.Published)
	return pub, err
}

// tellsOnePerson has the tools speak of a web app as the person does whose it
// is: an assistant says to them what it reads here.
func tellsOnePerson(root string, srv *mcp.Server) {
	if !isOnePersons(root) {
		return
	}
	srv.Writing = "Change the web app this person works on. They see it at once, and nobody else does."
	srv.Publishing = "Keep the web app as it is now, ready for the person to put it online with a press in the Quilzo window, or " +
		"change what customers are told, such as an answer to a review or the letters they get."
	srv.Telling = "This is the web app of one person, on their own computer. What an operation calls the draft is the web app as they " +
		"work on it, and they see what quilzo_write changes at once. Other people see it after the person presses " + putWord(root) +
		" in the Quilzo window, which no tool can do; quilzo_publish only keeps it as it is now. Tell them in these words what you " +
		"did, and not that anything is a draft, live or published."
}

// writtenSaid is what a model is told of a page it wrote.
func writtenSaid(root, name, commit string) string {
	if isOnePersons(root) {
		return "wrote " + name + ". The person sees it in Quilzo now, and other people after a press on " + putWord(root) +
			" there. It is marked AI-generated"
	}
	return fmt.Sprintf("wrote %s to the draft as %s; it is marked AI-generated "+
		"and is not public until someone publishes", name, short(commit))
}

// publishTool is the tool that publishes, and what is said of it.
func publishTool(root string) mcp.Operation {
	op := mcp.Operation{
		Name: "publish", Summary: "make the draft live",
		Detail: "Runs the accessibility and provenance gates first and refuses if " +
			"either fails. There is no override here; that is a human decision.",
		Writes: true, Publishes: true, NeedsRole: "publisher",
		Keywords: []string{"publish", "live", "release", "deploy", "ship", "put", "go", "launch", "changes"},
	}
	if isOnePersons(root) {
		op.Summary = "keep this person's web app as it is now, on their computer, ready to go online"
		op.Detail = "It puts nothing online. The person does that with " + putWord(root) + " in the Quilzo window, and online_ask " +
			"asks them to. Say so, and do not say that it is online. The checks come first, and it refuses if one of them fails."
	}
	return op
}
