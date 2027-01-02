#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# One person's Quilzo walked through in a real browser, the one this computer
# has: how it goes when it goes well (walk.mjs), and how it goes with hands that
# press twice, type too much or let go too early (hands.mjs). The pictures are
# in OUT, which is the first word after the name, or a folder that goes away.
set -euo pipefail

here=$(mktemp -d)
out="${1:-$here/pictures}"
exe="$here/quilzo"
case "$(uname -s)" in
  MINGW* | MSYS* | CYGWIN*)
    exe="$exe.exe"
    at="${PROGRAMFILES:-C:/Program Files}/Google/Chrome/Application/chrome.exe"
    ;;
  *) at=$(command -v google-chrome || command -v chromium || true) ;;
esac
export CHROME="${CHROME:-$at}"
# The newest Node a runner keeps, where it is not the one on the path.
for dir in "${RUNNER_TOOL_CACHE:-/opt/hostedtoolcache}"/node/*/x64/bin "${RUNNER_TOOL_CACHE:-/opt/hostedtoolcache}"/node/*/x64; do
  if [[ -x "$dir/node" || -x "$dir/node.exe" ]]; then PATH="$dir:$PATH"; fi
done
CGO_ENABLED=0 go build -o "$exe" ./cmd/quilzo
node scripts/studio/walk.mjs "$exe" "$out/walk"
node scripts/studio/hands.mjs "$exe" "$out/hands"
rm -rf "$here"
