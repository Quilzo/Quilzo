// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// pack puts what build made into one archive, the same bytes for the same
// files whoever makes it and whenever: no times, no names of people, and the
// files in order. Quilzo carries its SHA-256 and takes no other
// (internal/cloudput).
func pack(from, to string) error {
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	z, err := gzip.NewWriterLevel(io.MultiWriter(f, sum), gzip.BestCompression)
	if err != nil {
		return err
	}
	t := tar.NewWriter(z)
	for _, part := range []string{"front", "office"} {
		files, err := os.ReadDir(filepath.Join(from, part)) // in order of name
		if err != nil {
			return err
		}
		for _, e := range files {
			b, err := os.ReadFile(filepath.Join(from, part, e.Name()))
			if err != nil {
				return err
			}
			if err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: part + "/" + e.Name(), Mode: 0o644,
				Size: int64(len(b)), Format: tar.FormatUSTAR}); err != nil {
				return err
			}
			if _, err := t.Write(b); err != nil {
				return err
			}
		}
	}
	for _, c := range []io.Closer{t, z, f} {
		if err := c.Close(); err != nil {
			return err
		}
	}
	fmt.Printf("%x\n", sum.Sum(nil))
	return nil
}
