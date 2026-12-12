// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package falco

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk"
)

// Fields are what rules can read of an event.
func (p *Plugin) Fields() []sdk.FieldEntry {
	return []sdk.FieldEntry{
		{Type: "string", Name: "quilzo.action", Display: "Action",
			Desc: "What was done, as Quilzo names it (agent.run, mcp.call, approval.approve, shield.decoy-touched, ...), or stream.refused for a request the plugin refused"},
		{Type: "string", Name: "quilzo.outcome", Display: "Outcome",
			Desc: "success, denied or failure; New for evidence of a control"},
		{Type: "uint64", Name: "quilzo.severity", Display: "Severity",
			Desc: "OCSF severity_id: 1 informational, 3 medium (a denial or failure), 4 high (a refused signed batch)"},
		{Type: "uint64", Name: "quilzo.class", Display: "OCSF class",
			Desc: "OCSF class_uid: 6003 API Activity, 3002 Authentication, 2003 Compliance Finding"},
		{Type: "string", Name: "quilzo.actor", Display: "Actor",
			Desc: "Who acted: a person, an agent or a program, by the name or pseudonym the log keeps"},
		{Type: "string", Name: "quilzo.actor.type", Display: "Actor type",
			Desc: "What kind of principal acted, as OCSF names it: User, Service, or AI for a model or agent"},
		{Type: "string", Name: "quilzo.actor.verified", Display: "Identity proved",
			Desc: "true when the actor's identity was proved (a passkey, a signed token), false when only asserted"},
		{Type: "string", Name: "quilzo.model", Display: "Model",
			Desc: "The model or app acting for an AI actor, when there was one"},
		{Type: "string", Name: "quilzo.resource", Display: "Resource",
			Desc: "What was acted on: a page, an agent, a setting, a tool server"},
		{Type: "string", Name: "quilzo.operation", Display: "Operation",
			Desc: "The operation called; for a call through the agent interface, the operation behind the tool"},
		{Type: "string", Name: "quilzo.tool", Display: "Tool",
			Desc: "The tool an agent or app called, when it called one"},
		{Type: "string", Name: "quilzo.detail", Display: "Detail",
			Arg:  sdk.FieldEntryArg{IsRequired: true, IsKey: true},
			Desc: "One detail Quilzo recorded with the action, by key: quilzo.detail[reason], quilzo.detail[agent], quilzo.detail[setting], ..."},
		{Type: "string", Name: "quilzo.control", Display: "Control",
			Desc: "For evidence of a control, the control (a NIST SP 800-53 identifier)"},
		{Type: "string", Name: "quilzo.control.status", Display: "Control result",
			Desc: "For evidence of a control: Pass, Fail, or Warning when it could not be observed"},
		{Type: "uint64", Name: "quilzo.seq", Display: "Sequence",
			Desc: "The record's sequence number in the log"},
		{Type: "string", Name: "quilzo.hash", Display: "Record hash",
			Desc: "The record's hash, which links it into the log's chain and identifies it"},
		{Type: "string", Name: "quilzo.source", Display: "Source",
			Desc: "The host that wrote the record, pseudonymised as the stream sends it unless it is set to reveal identifiers"},
		{Type: "string", Name: "quilzo.stream.verified", Display: "Verified",
			Desc: "true for a record from a batch whose signature and tree head verified, false for a refusal"},
		{Type: "string", Name: "quilzo.stream.batch", Display: "Batch",
			Desc: "The sequence range of the batch the record arrived in"},
		{Type: "string", Name: "quilzo.stream.refused", Display: "Refused because",
			Desc: "For a refusal, why the request was refused"},
		{Type: "string", Name: "quilzo.stream.signed", Display: "Signed by the stream",
			Desc: "For a refusal, true when the stream's own key signed the request: the batch came from Quilzo and does not prove what it carries"},
		{Type: "string", Name: "quilzo.stream.remote", Display: "From",
			Desc: "For a refusal, the address the request came from"},
		{Type: "uint64", Name: "quilzo.stream.count", Display: "Count",
			Desc: "For a refusal, how many refusals of the kind it stands for since the last one reported"},
	}
}

// decode reads an event, once per event number.
func (p *Plugin) decode(evt sdk.EventReader) (*event, error) {
	if p.last != nil && p.lastNum == evt.EventNum() {
		return p.last, nil
	}
	b, err := io.ReadAll(evt.Reader())
	if err != nil {
		return nil, err
	}
	var e event
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("quilzo: event %d is not readable: %w", evt.EventNum(), err)
	}
	p.last, p.lastNum = &e, evt.EventNum()
	return &e, nil
}

// Extract sets one field of one event. A field the event has no value for
// is left unset, which Falco reads as absent.
func (p *Plugin) Extract(req sdk.ExtractRequest, evt sdk.EventReader) error {
	e, err := p.decode(evt)
	if err != nil {
		return err
	}
	return extract(req, e)
}

// fieldRequest is the part of sdk.ExtractRequest extract uses.
type fieldRequest interface {
	Field() string
	ArgKey() string
	SetValue(v interface{})
}

func extract(req fieldRequest, e *event) error {
	setStr := func(s string) {
		if s != "" {
			req.SetValue(s)
		}
	}
	setNum := func(n uint64, ok bool) {
		if ok {
			req.SetValue(n)
		}
	}
	switch req.Field() {
	case "quilzo.action":
		setStr(e.str("activity_name"))
	case "quilzo.outcome":
		setStr(e.str("status"))
	case "quilzo.severity":
		setNum(e.num("severity_id"))
	case "quilzo.class":
		setNum(e.num("class_uid"))
	case "quilzo.actor":
		setStr(e.str("actor", "user", "name"))
	case "quilzo.actor.type":
		setStr(e.str("actor", "user", "type"))
	case "quilzo.actor.verified":
		setStr(e.str("unmapped", "identity_verified"))
	case "quilzo.model":
		setStr(e.str("unmapped", "model"))
	case "quilzo.resource":
		setStr(e.str("resources", "uid"))
	case "quilzo.operation":
		setStr(e.str("api", "operation"))
	case "quilzo.tool":
		if t := e.str("unmapped", "detail_tool"); t != "" {
			setStr(t)
			break
		}
		// A call through the agent interface names its tool in the API
		// object's flags, tool:NAME.
		if flags, ok := lookup(e.Record, "api", "request", "flags").([]any); ok {
			for _, f := range flags {
				if s, ok := f.(string); ok && strings.HasPrefix(s, "tool:") {
					setStr(strings.TrimPrefix(s, "tool:"))
					break
				}
			}
		}
	case "quilzo.detail":
		if k := req.ArgKey(); k != "" {
			setStr(e.str("unmapped", "detail_"+k))
		}
	case "quilzo.control":
		setStr(e.str("compliance", "control"))
	case "quilzo.control.status":
		setStr(e.str("compliance", "status"))
	case "quilzo.seq":
		setNum(e.num("unmapped", "seq"))
	case "quilzo.hash":
		setStr(e.str("metadata", "uid"))
	case "quilzo.source":
		setStr(e.str("unmapped", "source"))
	case "quilzo.stream.verified":
		if e.Verified {
			req.SetValue("true")
		} else {
			req.SetValue("false")
		}
	case "quilzo.stream.batch":
		setStr(e.Batch)
	case "quilzo.stream.refused":
		setStr(e.Refused)
	case "quilzo.stream.signed":
		if !e.Verified {
			if e.Signed {
				req.SetValue("true")
			} else {
				req.SetValue("false")
			}
		}
	case "quilzo.stream.remote":
		setStr(e.Remote)
	case "quilzo.stream.count":
		if !e.Verified && e.Count > 0 {
			req.SetValue(uint64(e.Count))
		}
	default:
		return fmt.Errorf("quilzo: no field %s", req.Field())
	}
	return nil
}

// String is an event in one line, for Falco's %evt.plugininfo and for
// reading a capture.
func (p *Plugin) String(evt sdk.EventReader) (string, error) {
	e, err := p.decode(evt)
	if err != nil {
		return "", err
	}
	if !e.Verified {
		return fmt.Sprintf("%s: %s (signed=%t from=%s)", refusedAction, e.Refused, e.Signed, e.Remote), nil
	}
	s := fmt.Sprintf("seq=%s %s %s by %s on %s",
		e.str("unmapped", "seq"), e.str("activity_name"), e.str("status"),
		e.str("actor", "user", "name"), e.str("resources", "uid"))
	return s, nil
}
