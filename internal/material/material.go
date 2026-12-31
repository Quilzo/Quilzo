// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package material is how Quilzo looks, for whatever part of it draws a
// screen: Material 3 Expressive's colours, shapes, type and movements as the
// admin has them, and its typeface. A program that shows a page of its own
// carries these and not the whole admin.
package material

import _ "embed"

// Tokens is the design's values as a stylesheet. It fetches the typeface
// from /quilzo-ui.woff2.
//
//go:embed tokens.css
var Tokens string

// Font is the interface's typeface, Quilzo UI. Where it is from and under
// what licence is in internal/webfont/shelf/README.md.
//
//go:embed quilzo-ui.woff2
var Font []byte
