// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package falco is a Falco plugin for Quilzo's audit log.
//
// Quilzo pushes its audit log, as it is written, to whatever its setting
// siem.stream.url names: batches of OCSF records, each signed over HTTP
// (RFC 9421) with the stream's key and carrying a tree head signed with the
// log's head keys. This plugin is that address. It takes a batch only when
// the signature verifies, the batch follows the last one it holds, and the
// records' leaves rebuild the signed tree head; then every record is an
// event of the source "quilzo", which Falco rules read through the fields
// in Fields.
//
// A batch the stream's own key signed that does not prove what it carries
// is itself an event: the log on the sending side was changed, or forked
// from the one this plugin holds. So is a request nobody signed, at most
// once a minute.
//
// The checking is Quilzo's own (internal/auditstream), not a copy of it.
package falco

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk"
	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk/plugins"
)

// ID is the plugin's event source ID: 999, the one Falco's plugin
// registry keeps for source plugins in development, which any plugin may
// use and which events of other plugins in development may carry too.
// Quilzo has no ID of its own in the registry yet; one is asked for in a
// change to falcosecurity/plugins, and replaces this when it is assigned.
const ID = 999

// Name is the plugin's name, and Source the event source it produces.
const (
	Name    = "quilzo"
	Source  = "quilzo"
	Version = "0.1.0"
)

// Config is the plugin's init_config.
type Config struct {
	// Keys is a file holding what `quilzo siem stream key --json` prints:
	// the stream key that signs each request, and the head keys that
	// sign each tree head. Required.
	Keys string `json:"keys"`
	// State is a directory the plugin keeps what it holds in, so that a
	// restart neither loses its place nor sends the log's history to the
	// rules again. Required.
	State string `json:"state"`
	// Origin is the address Quilzo was given, https://host:port, when a
	// proxy in front of this plugin ends TLS: the sender signs the address
	// it sent to, and behind a proxy the request names another.
	Origin string `json:"origin,omitempty"`
	// Replay passes on records written before the plugin first started.
	// Off, they are checked and held, and the rules see what is written
	// from then on, including while Falco was stopped.
	Replay bool `json:"replay,omitempty"`
	// TLSCert and TLSKey serve the address over HTTPS, for an open
	// parameter beginning https://.
	TLSCert string `json:"tls_cert,omitempty"`
	TLSKey  string `json:"tls_key,omitempty"`
	// MaxBatchBytes bounds one request's body. Default 32 MiB.
	MaxBatchBytes int64 `json:"max_batch_bytes,omitempty"`
}

// Plugin is the plugin.
type Plugin struct {
	plugins.BasePlugin
	Config Config
	logger *log.Logger

	// The event extraction last decoded, by event number: Falco asks for
	// several fields of one event in a row.
	lastNum uint64
	last    *event
}

// Info describes the plugin to Falco.
func (p *Plugin) Info() *plugins.Info {
	return &plugins.Info{
		ID:          ID,
		Name:        Name,
		Description: "Quilzo's signed audit log, verified as it arrives: AI agents, approvals, identity and the shield",
		Contact:     "github.com/quilzo/quilzo",
		Version:     Version,
		EventSource: Source,
	}
}

// InitSchema is the init_config's JSON schema, which Falco checks the
// configuration against before Init.
func (p *Plugin) InitSchema() *sdk.SchemaInfo {
	return &sdk.SchemaInfo{Schema: `{
  "$schema": "http://json-schema.org/draft-04/schema#",
  "type": "object",
  "required": ["keys", "state"],
  "additionalProperties": false,
  "properties": {
    "keys": {"type": "string", "description": "A file holding the output of quilzo siem stream key --json"},
    "state": {"type": "string", "description": "A directory the plugin keeps what it holds in"},
    "origin": {"type": "string", "description": "The address Quilzo sends to, when a proxy ends TLS in front of the plugin"},
    "replay": {"type": "boolean", "description": "Pass on records written before the plugin first started"},
    "tls_cert": {"type": "string", "description": "Certificate for an https:// open parameter"},
    "tls_key": {"type": "string", "description": "Key for an https:// open parameter"},
    "max_batch_bytes": {"type": "integer", "minimum": 1, "description": "The largest request body taken"}
  }
}`}
}

// Init reads the configuration.
func (p *Plugin) Init(cfg string) error {
	p.Config = Config{}
	if strings.TrimSpace(cfg) != "" {
		dec := json.NewDecoder(strings.NewReader(cfg))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p.Config); err != nil {
			return fmt.Errorf("quilzo: init_config: %w", err)
		}
	}
	if p.Config.Keys == "" || p.Config.State == "" {
		return fmt.Errorf("quilzo: init_config needs keys (the output of `quilzo siem stream key --json`) and state (a directory)")
	}
	if p.Config.MaxBatchBytes <= 0 {
		p.Config.MaxBatchBytes = 32 << 20
	}
	p.logger = log.New(os.Stderr, "[quilzo] ", log.LstdFlags|log.LUTC|log.Lmsgprefix)
	return nil
}

// event is what one Falco event of this source carries: a record from a
// batch that verified, or what the plugin refused.
type event struct {
	// Verified is true for a record, false for a refusal.
	Verified bool `json:"verified"`
	// Batch is the sequence range of the batch the record came in.
	Batch string `json:"batch,omitempty"`
	// Refused is why a request was refused, Signed whether the stream's
	// own key signed it, and Remote where it came from.
	Refused string `json:"refused,omitempty"`
	Signed  bool   `json:"signed,omitempty"`
	Remote  string `json:"remote,omitempty"`
	// Count is how many refusals of this kind this one stands for.
	Count int `json:"count,omitempty"`
	// Record is the OCSF record, as Quilzo wrote it.
	Record map[string]any `json:"record"`
}

// refusedAction is the action a refusal is given, so that one condition
// on quilzo.action finds records and refusals alike. Not the name of a
// field (quilzo.stream.refused is one), which Falco reads a rule comparing
// to as a field misused as a string, and warns of.
const refusedAction = "stream.refused"

func (e *event) str(path ...string) string {
	v := lookup(e.Record, path...)
	switch v := v.(type) {
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		return fmt.Sprintf("%.0f", v)
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (e *event) num(path ...string) (uint64, bool) {
	if f, ok := lookup(e.Record, path...).(float64); ok && f >= 0 {
		return uint64(f), true
	}
	return 0, false
}

func lookup(m map[string]any, path ...string) any {
	var v any = m
	for _, k := range path {
		switch c := v.(type) {
		case map[string]any:
			v = c[k]
		case []any:
			// The first of a list: OCSF's resources and attestation_list
			// carry one entry from Quilzo.
			if len(c) == 0 {
				return nil
			}
			cm, ok := c[0].(map[string]any)
			if !ok {
				return nil
			}
			v = cm[k]
		default:
			return nil
		}
	}
	return v
}

// timeOf is when the record says it happened, or now.
func (e *event) timeOf() time.Time {
	if ms, ok := e.num("time"); ok && ms > 0 {
		return time.UnixMilli(int64(ms)).UTC()
	}
	return time.Now().UTC()
}
