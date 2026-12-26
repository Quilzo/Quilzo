// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/programme"
)

// Where the security programme stands and what was decided about it: the
// posture with every decision that is due, the risks, the exceptions, the
// decisions, and the metrics beside the appetite. The same reads as `quilzo
// programme`, `quilzo risk`, `quilzo exception`, `quilzo decision` and
// `quilzo metric`. Nothing is decided here (programmeapi.go).

func declareDecidingapi() {
	object := map[string]any{"type": "object"}
	list := func(path, id, summary, says string, handle func(*Server, http.ResponseWriter, *http.Request)) apiRoute {
		return apiRoute{path: path, handle: handle, describe: map[string]map[string]any{path: {"get": op(summary, id, nil, nil,
			map[string]any{"200": answer(says, object)})}}}
	}
	one := func(path, name, about, id, summary, says string, handle func(*Server, http.ResponseWriter, *http.Request)) apiRoute {
		return apiRoute{path: path, handle: handle, describe: map[string]map[string]any{path + "{" + name + "}": {"get": op(summary, id,
			[]any{param(name, "path", about, true, str)}, nil, map[string]any{"200": answer(says, object)}, "404")}}}
	}
	registerRoutes(apiModule{module: "programme", routes: []apiRoute{
		list("/api/v1/programme/posture", "programmePosture", "Where the security programme stands, by its record",
			"A row for each part of the organisation, as counts with their sources, the age of the oldest evidence and the "+
				"weakest grade; and every decision that is due. There is no score.", (*Server).programmePosture)}})
	registerRoutes(apiModule{module: "risk", routes: []apiRoute{
		list("/api/v1/risks", "riskList", "Every risk as it stands now",
			"Each risk with its likelihood and impact now, and why one needs deciding again.", (*Server).programmeRisks),
		one("/api/v1/risks/", "ref", "the risk's reference", "riskShow", "One risk, and how its numbers come from its facts",
			"The risk with its words, and the lines that explain its numbers.", (*Server).programmeRisk)}})
	registerRoutes(apiModule{module: "exception", routes: []apiRoute{
		list("/api/v1/exceptions", "exceptionList", "Every exception to a control or a risk",
			"Each exception, whether it runs, when it ends and why it needs somebody.", (*Server).programmeExceptions),
		one("/api/v1/exceptions/", "ref", "the exception's reference", "exceptionShow", "One exception, and why it was asked for",
			"The exception with its words.", (*Server).programmeException)}})
	registerRoutes(apiModule{module: "decision", routes: []apiRoute{
		list("/api/v1/decisions", "decisionList", "Every decision made about the programme, the newest first",
			"Each decision, what it rests on, and the one that reversed it.", (*Server).programmeDecisions),
		one("/api/v1/decisions/", "ref", "the decision's reference", "decisionShow", "One decision, and what it rests on",
			"The decision with its words, and whether its signed extract is still held.", (*Server).programmeDecision)}})
	registerRoutes(apiModule{module: "metric", routes: []apiRoute{
		list("/api/v1/metrics", "metricList", "The metrics, and the appetite they are held to",
			"Each metric with every value stored, n of N, and how it stands to its target and to the appetite.", (*Server).programmeMetrics),
		one("/api/v1/metrics/", "name", "the metric's machine name", "metricShow", "One metric with every value stored",
			"The metric, its trend from stored values, and why it cannot be counted now when it cannot.", (*Server).programmeMetric)}})
}

func (s *Server) programmePosture(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.programmeReadable(w, r)
	if !ok {
		return
	}
	post, err := p.PostureOfRecord()
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, post)
}

func (s *Server) programmeRisks(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.programmeReadable(w, r)
	if !ok {
		return
	}
	list, v, err := p.Risks()
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"risks": list, "head": v.Commit()})
}

func (s *Server) programmeExceptions(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.programmeReadable(w, r)
	if !ok {
		return
	}
	list, v, err := p.Exceptions()
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"exceptions": list, "head": v.Commit()})
}

func (s *Server) programmeDecisions(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.programmeReadable(w, r)
	if !ok {
		return
	}
	list, v, err := p.Decisions()
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"decisions": list, "head": v.Commit()})
}

func (s *Server) programmeMetrics(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.programmeReadable(w, r)
	if !ok {
		return
	}
	list, v, err := p.Metrics()
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	a, err := p.ShowAppetite(list)
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"metrics": list, "appetite": a, "head": v.Commit()})
}

// programmeOne answers one record of the programme's, by the reference that
// ends the path.
func programmeOne[T any](s *Server, w http.ResponseWriter, r *http.Request, under string, show func(*programme.Programme, string) (T, error)) {
	p, _, ok := s.programmeReadable(w, r)
	if !ok {
		return
	}
	shown, err := show(p, strings.TrimPrefix(r.URL.Path, under))
	if err != nil {
		s.programmeUnreadable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, shown)
}

func (s *Server) programmeRisk(w http.ResponseWriter, r *http.Request) {
	programmeOne(s, w, r, "/api/v1/risks/", (*programme.Programme).ShowRisk)
}

func (s *Server) programmeException(w http.ResponseWriter, r *http.Request) {
	programmeOne(s, w, r, "/api/v1/exceptions/", (*programme.Programme).ShowException)
}

func (s *Server) programmeDecision(w http.ResponseWriter, r *http.Request) {
	programmeOne(s, w, r, "/api/v1/decisions/", (*programme.Programme).ShowDecision)
}

func (s *Server) programmeMetric(w http.ResponseWriter, r *http.Request) {
	programmeOne(s, w, r, "/api/v1/metrics/", func(p *programme.Programme, name string) (programme.MetricLine, error) {
		l, _, err := p.MetricNamed(name)
		return l, err
	})
}
