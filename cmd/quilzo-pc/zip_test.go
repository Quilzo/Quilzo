// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func pack(t *testing.T, at string, files map[string]string) {
	t.Helper()
	f, err := os.Create(at)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for name, s := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestOpenedInsideAZipFolder is Windows having taken this one program out of
// a zip: the other is found in it, and in no other zip.
func TestOpenedInsideAZipFolder(t *testing.T) {
	temp, downloads, to := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "part")
	pack(t, filepath.Join(downloads, "quilzo_0.5.0.zip"), map[string]string{"quilzo_0.5.0/Quilzo.exe": "the first", "quilzo_0.5.0/" + studioExe: "the second"})
	pack(t, filepath.Join(downloads, "flat.zip"), map[string]string{"Quilzo.exe": "the first", studioExe: "flat"})
	pack(t, filepath.Join(downloads, "other.zip"), map[string]string{"Quilzo.exe": "somebody else's", studioExe: "bad"})
	pack(t, filepath.Join(downloads, "apart.zip"), map[string]string{"a/Quilzo.exe": "the first", "b/" + studioExe: "bad"})
	for in, want := range map[string]string{
		"Temp1_quilzo_0.5.0.zip/quilzo_0.5.0/Quilzo.exe":                                    "the second",
		"Temp12_flat.zip/Quilzo.exe":                                                        "flat",
		"5b0d2a7e-2f7e-4c5e-9e65-6a4c1d1f0a11_quilzo_0.5.0.zip.a11/quilzo_0.5.0/Quilzo.exe": "the second",
		"Temp1_other.zip/Quilzo.exe":                                                        "",
		"Temp1_apart.zip/a/Quilzo.exe":                                                      "",
		"Temp1_gone.zip/Quilzo.exe":                                                         "",
		"flat.zip/Quilzo.exe":                                                               "",
		"Quilzo.exe":                                                                        "",
	} {
		self := filepath.Join(temp, filepath.FromSlash(in))
		if err := os.MkdirAll(filepath.Dir(self), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(self, []byte("the first"), 0o700); err != nil {
			t.Fatal(err)
		}
		at, err := fromZip(self, temp, downloads, to)
		b, _ := os.ReadFile(at)
		if string(b) != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v, want %q", in, b, err, want)
		}
	}
	if _, err := fromZip(filepath.Join(downloads, "Quilzo.exe"), temp, downloads, to); err == nil {
		t.Error("something was taken out for a program that was not opened in a zip")
	}
}
