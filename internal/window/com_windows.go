// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

// The places of the methods in Microsoft's WebView2.idl.

const (
	envCreateController = 3
	envCreateResponse   = 4

	ctlPutVisible   = 4
	ctlPutBounds    = 6
	ctlPutZoom      = 8
	ctlMoveFocus    = 12
	ctlMoved        = 23
	ctlClose        = 24
	ctlGetView      = 25
	viewSettings    = 3
	viewGetSource   = 4
	viewNavigate    = 5
	viewOnStarting  = 7
	viewOnSource    = 11
	viewOnCompleted = 15
	viewOnFrame     = 17
	viewOnDialog    = 21
	viewOnAsk       = 23
	viewOnFailed    = 25
	viewScript      = 29
	viewCapture     = 30
	viewReload      = 31
	viewBrowserPID  = 37
	viewOnNew       = 44
	viewOnTitle     = 46
	viewGetTitle    = 48
	viewOnRequest   = 55
	viewFilter      = 57
	viewOnClose     = 59
)
