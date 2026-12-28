#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# scripts/install.sh on a Mac, as somebody pastes it: put there, opened as
# the app it makes, put there again and taken away. For a machine that is
# thrown away after.
set -euo pipefail
cd "$(dirname "$0")/../.."
ok() { echo "ok: $1"; }
is() { local what=$1; shift; "$@" || { echo "not so: $what"; exit 1; }; ok "$what"; }
exe="$HOME/.local/bin/quilzo" app="$HOME/Applications/Quilzo.app"

QUILZO_INSTALL=only sh scripts/install.sh
"$exe" version
is "the Mac has no mark on it to warn about" test -z "$(xattr -rl "$exe" "$app" | grep -i quarantine || true)"
if [[ "$(uname -m)" == arm64 ]]; then is "its signature is whole, or Apple silicon would not run it" codesign --verify --strict "$exe"; fi
is "the app says what it is" plutil -lint "$app/Contents/Info.plist"

open "$app"
for i in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' http://localhost:8080/ || true)
  [[ "$code" != 000 ]] && break
  sleep 0.5
done
[[ "$code" != 000 ]] || { echo "the app did not open: nothing answers"; ps aux | grep -i quilzo | head; exit 1; }
ok "the app opens Quilzo"
QUILZO_INSTALL=only sh scripts/install.sh
ok "a newer one goes in while the old one is open"
pkill -x quilzo
QUILZO_INSTALL=remove sh scripts/install.sh
is "the program is gone when asked" test ! -e "$exe"
is "and the app" test ! -e "$app"
is "and what was made is there" test -d "$HOME/Quilzo"
