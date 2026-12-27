// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package apiimport

import (
	"encoding/json"
	"testing"
)

// A description of somebody's service is somebody's file: read or refused,
// with every tool it brings one that can be asked for by name.
func FuzzDescriptions(f *testing.F) {
	f.Add([]byte(`{"openapi":"3.1.0","info":{"title":"A"},"servers":[{"url":"https://api.example/v1"}],"paths":{"/a/{id}":{"get":{"operationId":"a","parameters":[{"name":"id","in":"path","required":true,"schema":{"$ref":"#/components/schemas/S"}}]},"post":{"requestBody":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/S"}}}}}}},"components":{"schemas":{"S":{"type":"object","properties":{"s":{"$ref":"#/components/schemas/S"}}}}}}`), "a")
	f.Add([]byte(`{"name":"io.example/server","description":"x","remotes":[{"type":"streamable-http","url":"https://m.example/mcp"}]}`), "b")
	f.Add([]byte(`{"name":"Agent","url":"https://a.example/a2a","protocolVersion":"0.3.0","skills":[{"id":"x","name":"X"}],"capabilities":{}}`), "x")
	f.Fuzz(func(t *testing.T, body []byte, use string) {
		_, _ = IsServerJSON(body), IsAgentCard(body)
		for i, read := range []func([]byte, Options) (*Imported, error){OpenAPI, MCPServer, AgentCard} {
			for _, o := range []Options{{Name: "a"}, {Name: "a", Uses: []string{use}, Endpoint: "https://api.example"}} {
				got, err := read(body, o)
				if err != nil {
					continue
				}
				if got == nil {
					t.Fatalf("%d: nothing was read and nothing said", i)
				}
				if _, err := json.Marshal(got); err != nil {
					t.Errorf("%d: %v", i, err)
				}
			}
		}
	})
}
