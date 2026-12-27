// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package jsonschema

import (
	"encoding/json"
	"testing"
	"time"
)

// A connected server's tools bring schemas of their own. Whatever one says,
// a value is held against it in little time and with a yes or a no.
func FuzzCheck(f *testing.F) {
	for _, s := range [][2]string{
		{`{"type":"object","properties":{"a":{"type":"string","pattern":"^(a+)+$"}},"required":["a"],"additionalProperties":false}`, `{"a":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab"}`},
		{`{"$ref":"#"}`, `1`},
		{`{"$defs":{"a":{"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`, `[[1]]`},
		{`{"items":{"$ref":"#"},"anyOf":[{"$ref":"#/items"},{"$ref":"#/items"}]}`, `[[[[[[[[[[1]]]]]]]]]]`},
		{`{"oneOf":[{"minimum":1e400},{"multipleOf":0}],"unevaluatedProperties":{"not":{}}}`, `{"a":-1}`},
		{`{"uniqueItems":true,"prefixItems":[true,false],"contains":{"const":null},"minContains":2}`, `[null,null,1]`},
	} {
		f.Add([]byte(s[0]), []byte(s[1]))
	}
	f.Fuzz(func(t *testing.T, schema, value []byte) {
		var v any
		if json.Unmarshal(value, &v) != nil {
			return
		}
		began := time.Now()
		_ = Check(schema, v)
		if took := time.Since(began); took > 5*time.Second && len(schema)+len(value) < 4<<10 {
			t.Errorf("%s took %v: %s", value, took, schema)
		}
	})
}
