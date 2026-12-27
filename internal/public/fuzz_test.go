// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

// What anybody posts to a form that takes files is read or refused, each
// file no further than it may be, and nothing of it is left behind.
func FuzzReadSubmission(f *testing.F) {
	const head = "--b\r\nContent-Disposition: form-data; name=\""
	f.Add("multipart/form-data; boundary=b", []byte(head+"name\"\r\n\r\nAna\r\n"+head+"photo\"; filename=\"../../a.png\"\r\nContent-Type: image/png\r\n\r\nxyz\r\n--b--\r\n"))
	f.Add("multipart/form-data; boundary=b", []byte(head+"photo\"; filename*=UTF-8''a%00b\r\nContent-Transfer-Encoding: base64\r\n\r\n\r\n--b--"))
	f.Add("multipart/form-data", []byte("--"))
	f.Add("application/x-www-form-urlencoded", []byte("name=a&name=b&%zz"))
	f.Add("multipart/form-data; boundary=\"b\"; charset=x", []byte(head+"\"\r\n\r\n--b\r\n\r\n--b--"))
	fm := &form.Form{Name: "claim", Notice: "Kept 30 days.", Fields: []form.Field{
		{Name: "name", Label: "Name", Kind: form.Line, Required: true},
		{Name: "photo", Label: "Photo", Kind: form.File, Accept: []string{"image"}},
		{Name: "paper", Label: "Paper", Kind: form.File},
	}}
	key := []byte("0123456789abcdef0123456789abcdef")
	f.Fuzz(func(t *testing.T, kind string, body []byte) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		r := httptest.NewRequest(http.MethodPost, "/form/claim", bytes.NewReader(body))
		r.Header.Set("Content-Type", kind)
		values, files, ok := readSubmission(httptest.NewRecorder(), r, fm)
		if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) > 0 {
			t.Errorf("left behind: %q", left)
		}
		if !ok {
			return
		}
		for name, u := range files {
			if name != "photo" && name != "paper" || len(u.Data) > form.MaxFileBytes+1 {
				t.Errorf("%s: %d bytes", name, len(u.Data))
			}
		}
		now := time.Unix(1787000000, 0)
		sub, err := form.AcceptWithFiles(fm, values, files, "", now, key)
		if err != nil {
			return
		}
		for _, ref := range sub.Files {
			if ref.Name != filepath.Base(ref.Name) || ref.Name == ".." || ref.Name == "" {
				t.Errorf("a file is called %q", ref.Name)
			}
		}
	})
}
