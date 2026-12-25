// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/skill"
)

// Skills: how the agent goes about a kind of work (internal/skill). Anybody
// who may read the site sees them; whoever manages what agents do brings one,
// reads it and turns it on.

// Skills is the site's skills and how one is fetched.
type Skills struct {
	Store *skill.Store
	// Fetch reads the skills at an address a person gave.
	Fetch func(ctx context.Context, address string) ([]skill.Brought, error)
}

func (s *Server) handleSkills(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	q := r.URL.Query()
	data := map[string]any{"Nav": "skills", "Title": "Skills and rules", "Principal": p, "Message": q.Get("m"), "Error": q.Get("e"),
		"Manage": s.allows(p, auth.ActManageAgents, "/"), "MayRule": s.House != nil && s.allows(p, auth.ActManageAgents, "/")}
	if rules, err := s.houseRules(); err != nil {
		data["RulesError"] = err.Error()
	} else {
		data["Rules"] = rules
	}
	if s.Skills == nil {
		data["Unavailable"] = "This build was started without skills."
		s.render(w, r, "skills.html", data)
		return
	}
	all, err := s.Skills.Store.List()
	if err != nil {
		data["Unavailable"] = err.Error()
		s.render(w, r, "skills.html", data)
		return
	}
	type group struct {
		Name, Says string
		Skills     []skill.Held
	}
	groups := []group{{Name: "It picks these by itself", Says: "When what you ask for is that kind of work."},
		{Name: "When you name them", Says: "Start what you ask with a stroke and the name."}, {Name: "Off"}}
	for _, h := range all {
		at := slices.Index([]string{skill.On, skill.Asked, skill.Off}, h.When)
		groups[at].Skills = append(groups[at].Skills, h)
	}
	data["Groups"], data["Most"] = groups, skill.MaxOn
	s.render(w, r, "skills.html", data)
}

// handleSkill is one skill, whole: what it says, what is in its folder and
// what to know before it is used. Without a name it is the form to write one.
func (s *Server) handleSkill(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	q := r.URL.Query()
	data := map[string]any{"Nav": "skills", "Title": "A new skill", "Principal": p, "Message": q.Get("m"), "Error": q.Get("e"),
		"Manage": s.allows(p, auth.ActManageAgents, "/")}
	if s.Skills == nil {
		data["Title"], data["Manage"], data["Error"] = "Skills", false, "This build was started without skills."
		s.render(w, r, "skill.html", data)
		return
	}
	if name := q.Get("name"); name != "" {
		h, err := s.Skills.Store.Get(name)
		if err != nil {
			skillsBack(w, r, "", "", err)
			return
		}
		data["Title"], data["Skill"], data["Short"] = h.Name, h, seckit.Short(h.Digest)
		if x, stops := skill.Stops(h.Found); stops {
			data["Stops"] = x
		}
		type file struct{ Name, Text string }
		var beside []file
		if f, _, err := s.Skills.Store.Folder(name); err == nil {
			for _, n := range h.Beside {
				one := file{Name: n}
				if utf8.Valid(f[n]) && !slices.Contains(f[n], 0) {
					one.Text = string(f[n])
				}
				beside = append(beside, one)
			}
		}
		data["Beside"] = beside
		if data["Manage"] == true {
			data["Jobs"] = s.jobsBy(name)
		}
	} else if !s.can(w, r, p, auth.ActManageAgents, "/") {
		return
	}
	s.render(w, r, "skill.html", data)
}

func (s *Server) handleSkillsChange(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, skill.MaxZip+1<<20)
	p, ok := s.postFrom(w, r, auth.ActManageAgents)
	if !ok {
		return
	}
	if s.Skills == nil {
		skillsBack(w, r, "", "", errors.New("this build was started without skills"))
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			skillsBack(w, r, "", "", fmt.Errorf("the file could not be read; the most read is %d MB", skill.MaxZip>>20))
			return
		}
	}
	name := r.FormValue("name")
	switch r.FormValue("op") {
	case "bring":
		s.bringSkills(w, r, p)
	case "when":
		when := r.FormValue("when")
		if err := s.useSkill(p, name, when, r.FormValue("digest")); err != nil {
			skillsBack(w, r, name, "", err)
			return
		}
		skillsBack(w, r, name, map[string]string{skill.On: "In use: it is picked whenever it fits.",
			skill.Asked: "In use when somebody names it.", skill.Off: "It is off."}[when], nil)
	case "write":
		h, err := s.writeSkill(p, skill.Skill{Name: strings.TrimSpace(name), Description: r.FormValue("description"), Body: r.FormValue("how")}, "written here")
		if err == nil {
			err = s.useSkill(p, h.Name, skill.On, h.Digest)
		}
		switch {
		case h.Name == "":
			// Nothing was kept, so what they wrote is given back to them.
			s.render(w, r, "skill.html", map[string]any{"Nav": "skills", "Title": "A new skill", "Principal": p, "Manage": true,
				"Error": err.Error(), "Tried": skill.Skill{Name: name, Description: r.FormValue("description"), Body: r.FormValue("how")}})
		case err != nil:
			skillsBack(w, r, h.Name, "", fmt.Errorf("it is kept, and off: %w", err))
		default:
			skillsBack(w, r, h.Name, "Kept, and in use from the next thing somebody asks for.", nil)
		}
	case "remove":
		err := s.Skills.Store.Remove(name)
		if err == nil {
			s.auditPub(p, "skill.remove", "/", map[string]string{"skill": name})
		}
		skillsBack(w, r, "", name+" is removed.", err)
	default:
		skillsBack(w, r, "", "", errors.New("that is not something to do with a skill"))
	}
}

// useSkill turns a skill on, for when it is named, or off.
func (s *Server) useSkill(p principal, name, when, digest string) error {
	if err := s.Skills.Store.Set(name, when, digest, p.Name, time.Now().UTC()); err != nil {
		return err
	}
	s.auditPub(p, "skill.use", "/", map[string]string{"skill": name, "when": when, "digest": digest})
	return nil
}

// writeSkill keeps what a person wrote as a skill, with the files beside it
// when there is one of that name.
func (s *Server) writeSkill(p principal, k skill.Skill, from string) (skill.Held, error) {
	f, err := s.Skills.Store.Written(k)
	if err != nil {
		return skill.Held{}, err
	}
	h, err := s.Skills.Store.Put(f, p.Name, from, time.Now().UTC())
	if err != nil {
		return skill.Held{}, err
	}
	s.auditPub(p, "skill.bring", "/", map[string]string{"skill": h.Name, "digest": h.Digest, "from": from})
	return h, nil
}

// bringSkills keeps what somebody brought: a file, or what is at an
// address. One is shown at once, to read and turn on; several are listed.
func (s *Server) bringSkills(w http.ResponseWriter, r *http.Request, p principal) {
	var got []skill.Brought
	from := strings.TrimSpace(r.FormValue("address"))
	file, hdr, err := r.FormFile("file")
	switch {
	case err == nil:
		defer file.Close()
		var b []byte
		if b, err = io.ReadAll(io.LimitReader(file, skill.MaxZip+1)); err == nil {
			from = hdr.Filename
			got, err = skill.Unpack(b, "")
		}
	case from == "":
		err = errors.New("give the address of one, or choose a file")
	case s.Skills.Fetch == nil:
		err = errors.New("this build fetches nothing: choose a file instead")
	default:
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		got, err = s.Skills.Fetch(ctx, from)
	}
	if err != nil {
		skillsBack(w, r, "", "", err)
		return
	}
	var kept []string
	var not []string
	for _, b := range got {
		if b.Not != "" {
			not = append(not, strings.TrimPrefix(b.At+": ", ": ")+b.Not)
			continue
		}
		h, err := s.Skills.Store.Put(b.Folder, p.Name, from, time.Now().UTC())
		if err != nil {
			not = append(not, strings.TrimPrefix(b.At+": ", ": ")+err.Error())
			continue
		}
		s.auditPub(p, "skill.bring", "/", map[string]string{"skill": h.Name, "digest": h.Digest, "from": from})
		kept = append(kept, h.Name)
	}
	var problem error
	if len(not) > 0 {
		problem = fmt.Errorf("not kept: %s", strings.Join(not[:min(len(not), 5)], "; "))
	}
	switch len(kept) {
	case 0:
		skillsBack(w, r, "", "", problem)
	case 1:
		skillsBack(w, r, kept[0], "Here it is. Read it, then turn it on.", problem)
	default:
		skillsBack(w, r, "", fmt.Sprintf("%d skills are here, and off: %s. Open each one to read it and turn it on.",
			len(kept), strings.Join(kept, ", ")), problem)
	}
}

// jobsBy names the jobs that work by a skill, which do not run while it is
// off.
func (s *Server) jobsBy(name string) []string {
	if s.Agents == nil || s.Agents.Load == nil {
		return nil
	}
	declared, err := s.Agents.Load()
	if err != nil {
		return nil
	}
	var out []string
	for n, m := range declared {
		if slices.Contains(m.Skills, name) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// skillsBack returns to a skill, or to all of them, with what happened.
func skillsBack(w http.ResponseWriter, r *http.Request, name, msg string, err error) {
	q := url.Values{}
	to := skillsPath
	if name != "" {
		to = skillsPath + "/one"
		q.Set("name", name)
	}
	if err != nil {
		q.Set("e", err.Error())
	}
	if msg != "" && (err == nil || strings.HasPrefix(err.Error(), "not kept")) {
		q.Set("m", msg)
	}
	http.Redirect(w, r, to+"?"+q.Encode(), http.StatusSeeOther)
}

// keepSkill turns on a skill the model wrote in a conversation, as the
// person was shown it.
func (s *Server) keepSkill(p principal, k skill.Skill) error {
	if !s.allows(p, auth.ActManageAgents, "/") {
		return errors.New("somebody who manages what the agent does turns a skill on")
	}
	if s.Skills == nil {
		return errors.New("this build was started without skills")
	}
	h, err := s.writeSkill(p, k, "a conversation")
	if err != nil {
		return err
	}
	return s.useSkill(p, h.Name, skill.On, h.Digest)
}
