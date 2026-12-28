// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command build makes what goes to Cloudflare: Quilzo's two parts as
// WebAssembly, with the scripts that run them.
//
//	go run ./cloud/build [-out cloud/dist] [-part front|office] [-version V] [-archive FILE]
//
// It uses the Go toolchain and nothing else: no package manager, and nothing
// fetched.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// most is the platform's limit on one program, unpacked.
const most = 64 << 20

func main() {
	out := flag.String("out", "cloud/dist", "where to put it")
	only := flag.String("part", "", "front or office; both unless said")
	version := flag.String("version", "dev", "the release it is of")
	archive := flag.String("archive", "", "put both parts in this .tar.gz, and say its SHA-256")
	flag.Parse()
	err := build(*out, *only, *version)
	if err == nil && *archive != "" {
		err = pack(*out, *archive)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

func build(out, only, version string) error {
	runner, err := goRunner()
	if err != nil {
		return err
	}
	for _, part := range []string{"front", "office"} {
		if only != "" && only != part {
			continue
		}
		dir := filepath.Join(out, part)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "go.js"), runner, 0o644); err != nil {
			return err
		}
		scripts := []string{"disk.js", "part.js", "share.js", "used.js", part + ".js", part + ".jsonc"}
		if part == "office" {
			scripts = append(scripts, "move.js")
		}
		for _, name := range scripts {
			b, err := os.ReadFile(filepath.Join("cloud", name))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
				return err
			}
		}
		program := filepath.Join(dir, "quilzo.wasm")
		// Go leaves one alone that it made of the same source, and the one here
		// has been slimmed since.
		if err := os.Remove(program); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// HTTP/2 is the platform's, on both sides of the program.
		tags := "nethttpomithttp2"
		if part == "front" {
			tags += ",front"
		}
		// -l is as in the Makefile: Quilzo's own code is built small.
		c := exec.Command("go", "build", "-trimpath", "-tags="+tags, "-gcflags=github.com/quilzo/quilzo/...=-l",
			"-ldflags=-s -w -X main.version="+version, "-buildvcs=false", "-o", program, "./cmd/quilzo")
		c.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return err
		}
		b, err := os.ReadFile(program)
		if err != nil {
			return err
		}
		if part == "front" {
			if err := apart(b); err != nil {
				return err
			}
		}
		b, t, err := slim(b)
		if err != nil {
			return err
		}
		if err := os.WriteFile(program, b, 0o644); err != nil {
			return err
		}
		say := fmt.Sprintf("// Where part.js writes the table cloud/build left out of quilzo.wasm (slim.go),\n"+
			"// and which program this is.\nexport default { at: %d, funcs: %d, id: '%x' };\n", t.At, t.Funcs, sha256.Sum256(b))
		if err := os.WriteFile(filepath.Join(dir, "table.js"), []byte(say), 0o644); err != nil {
			return err
		}
		whole, packed, err := weigh(program)
		if err != nil {
			return err
		}
		fmt.Printf("%-7s %5.1f MB, %4.1f MB packed\n", part, float64(whole)/1e6, float64(packed)/1e6)
		if whole > most {
			return fmt.Errorf("the %s part is %d bytes, and the platform takes %d", part, whole, most)
		}
	}
	return nil
}

func weigh(path string) (whole, packed int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	var n counter
	z := gzip.NewWriter(&n)
	if whole, err = io.Copy(z, f); err != nil {
		return 0, 0, err
	}
	return whole, int64(n), z.Close()
}

type counter int64

func (c *counter) Write(p []byte) (int, error) { *c += counter(len(p)); return len(p), nil }

// goRunner is the script Go ships for running its programs, given the globals
// it is to use in place of the page's own: two programs then never share them,
// and neither sees the platform's.
func goRunner() ([]byte, error) {
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return nil, fmt.Errorf("%w (this is Go %s)", err, runtime.Version())
	}
	if !bytes.Contains(b, []byte("globalThis.Go = class")) {
		return nil, fmt.Errorf("wasm_exec.js of %s is not as this expects it", runtime.Version())
	}
	var s bytes.Buffer
	s.WriteString("// Go's own script for running its programs, wrapped by cloud/build.\n" +
		"export default function (globalThis) {\n" +
		"const { fs, process, path, setTimeout, clearTimeout } = globalThis;\n")
	s.Write(b)
	s.WriteString("\nreturn globalThis.Go;\n}\n")
	return s.Bytes(), nil
}
