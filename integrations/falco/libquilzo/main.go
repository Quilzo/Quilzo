// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command libquilzo is the Falco plugin as Falco loads it, a shared
// library:
//
//	go build -buildmode=c-shared -o libquilzo.so ./libquilzo
//
// The plugin itself is package falco; this only registers it, as a source
// of events and the extractor of their fields.
package main

import (
	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk/plugins"
	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk/plugins/extractor"
	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk/plugins/source"

	"github.com/quilzo/quilzo/integrations/falco"
)

func init() {
	plugins.SetFactory(func() plugins.Plugin {
		p := &falco.Plugin{}
		source.Register(p)
		extractor.Register(p)
		return p
	})
}

func main() {}
