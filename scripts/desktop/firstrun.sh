#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# What somebody does with the program in its first ten minutes, on the
# system this runs on: make a store, fill it, publish, run an agent, check
# the log and the store, take a backup, and read a page back from the site
# and the admin it serves. Each step's exit status is what is checked, and
# the page's words.
set -euo pipefail

here=$(mktemp -d)
exe="$here/quilzo"
case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) exe="$exe.exe" ;; esac
if [[ -n "${QUILZO:-}" ]]; then
  cp "$QUILZO" "$exe" # one already built
else
  CGO_ENABLED=0 go build -trimpath -o "$exe" ./cmd/quilzo
fi
cd "$here"

q() {
  echo "+ quilzo $*"
  "$exe" --root store "$@"
}

q init
q demo -publish=true -templates templates
q log >/dev/null
echo '{"title": "Opening hours", "body": "We open at nine."}' >hours.json
q add hours=hours.json
q provenance set hours --source humanEdits --author "the first run"
q publish --templates templates
q agent new helper --kind retrieval
q agent run helper >/dev/null
q auditlog verify
q verify
q backup key 2>/dev/null | tail -n 1 >backup.key
export QUILZO_BACKUP_KEY_FILE="$here/backup.key"
q backup create whole.backup
q backup restore whole.backup --into restored

serve() { # what port path words
  "$exe" --root store "$1" --templates templates --addr "127.0.0.1:$2" >"$1.log" 2>&1 &
  local pid=$! got=""
  for _ in $(seq 1 120); do
    got=$(curl -sS "http://localhost:$2$3" 2>/dev/null || true)
    [[ "$got" == *"$4"* ]] && break
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.5
  done
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  if [[ "$got" != *"$4"* ]]; then
    echo "quilzo $1 did not answer $3 with \"$4\":"
    tail -20 "$1.log"
    return 1
  fi
  echo "quilzo $1 answers $3"
}
serve site 18081 /hours "We open at nine."
serve serve 18082 / "Quilzo"
echo "the first run works"
