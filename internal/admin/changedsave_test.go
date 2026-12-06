// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/menu"
)

// A save refused because somebody else changed the file meanwhile is told
// on the screen the change was made from, to be made again: it is not a
// fault of the server's, and a 500 said it was.
func TestASaveRefusedAsChangedIsToldOnItsScreen(t *testing.T) {
	srv, token := fullyWired(t)
	srv.Structure.SaveMenus = func(*menu.Set) error {
		return fmt.Errorf("menus.json was changed by somebody else: %w", atomicfile.ErrChanged)
	}
	code, loc := postFormLoc(t, srv, token, "/structure/menu",
		url.Values{"menu": {"footer"}, "label": {"Footer"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/structure?e=") ||
		!strings.Contains(loc, "changed+by+somebody+else") {
		t.Fatalf("answered %d, to %q", code, loc)
	}
}
