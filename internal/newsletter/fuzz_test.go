// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package newsletter

import (
	"bytes"
	"testing"
)

// A list from another platform is a file somebody was sent: read or refused.
func FuzzReadCSV(f *testing.F) {
	f.Add([]byte("email,name,status\na@b.example,A,subscribed\nc@d.example,\"C, D\",unsubscribed\n"))
	f.Add([]byte("sep=;\r\nE-mail;Joined\r\na@b.example;2026-01-02\r\n"))
	f.Add([]byte("\xff\xfee\x00m\x00a\x00i\x00l\x00\n\x00a\x00@\x00b\x00"))
	f.Add([]byte("a@b.example\n\"\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		rows, err := ReadCSV(bytes.NewReader(b))
		if err != nil {
			return
		}
		if len(rows) > bytes.Count(b, []byte("\n"))+bytes.Count(b, []byte("\r"))+1 {
			t.Errorf("%d rows of %d bytes", len(rows), len(b))
		}
	})
}
