// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
)

// What an agent's declaration gives it that no run of it used, and taking
// that out. See agent.NarrowTo.

// daysIn is how many days of runs a page goes by.
func daysIn(s string) int {
	if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 366 {
		return n
	}
	return agent.ReplayDays
}

func (s *Server) handleAgentUnused(w http.ResponseWriter, r *http.Request) {
	p, ok := s.studioAllowed(w, r)
	if !ok {
		return
	}
	if s.Agents == nil || s.Agents.Load == nil || s.Agents.Unused == nil {
		http.NotFound(w, r)
		return
	}
	declared, err := s.Agents.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/agents/unused/")
	if _, ok := declared[name]; !ok {
		http.NotFound(w, r)
		return
	}
	days := daysIn(r.URL.Query().Get("days"))
	data := map[string]any{"Title": "What " + name + " does not use", "Principal": p, "Nav": "agents", "Name": name,
		"Days": days, "Spans": []int{7, 30, 90, 366}, "Enough": agent.UseRuns, "Error": r.URL.Query().Get("e")}
	n, err := s.Agents.Unused(name, days, nil, nil)
	if err != nil {
		data["Unavailable"] = err.Error()
	}
	data["Use"] = n
	data["Lowers"] = slices.ContainsFunc(n.Largest, agent.Largest.Lowers)
	s.render(w, r, "agent_unused.html", data)
}

// takeOut declares an agent without the pieces taken, which no run used, and
// with the limits of the rules in lower lowered: all of it, or none of it and
// why.
func (s *Server) takeOut(name string, days int, take, lower []string, by Actor) (string, error) {
	if len(take)+len(lower) == 0 {
		return "", errors.New("nothing was ticked")
	}
	n, err := s.Agents.Unused(name, days, nil, lower)
	if err != nil {
		return "", err
	}
	var keep []string
	left := slices.Clone(take)
	for _, i := range n.Out {
		if k := slices.Index(left, i.Key()); k >= 0 {
			left = slices.Delete(left, k, k+1)
		} else {
			keep = append(keep, i.Key())
		}
	}
	if len(left) > 0 {
		return "", fmt.Errorf("%s has been used or declared again since that page was opened, so nothing was taken out", strings.Join(left, ", "))
	}
	if n, err = s.Agents.Unused(name, days, keep, lower); err != nil {
		return "", err
	}
	// What is kept may need what was taken.
	for _, i := range n.Kept {
		if slices.Contains(take, i.Key()) {
			return "", fmt.Errorf("%s cannot go with the rest kept, so nothing was taken out: %s", i.Key(), i.Kept)
		}
	}
	if !n.Changed {
		return "", errors.New("that leaves the declaration as it is")
	}
	if err := s.Agents.Save(n.Proposed, false, by); err != nil {
		return "", err
	}
	var said []string
	if len(take) > 0 {
		said = append(said, "Taken out: "+strings.Join(take, ", ")+".")
	}
	for _, l := range n.Largest {
		if slices.Contains(lower, l.Rule) && l.Lowers() {
			said = append(said, fmt.Sprintf("%s now allows %s.", l.Rule, l.Value))
		}
	}
	return strings.Join(said, " "), nil
}
