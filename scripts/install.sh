#!/bin/sh
# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Gets Quilzo for a Mac or Linux, checks it, puts it with your programs and
# opens it:
#
#   curl -fsSL https://quilzo.io/install.sh | sh
#
# It is put under your own account and asks for no password. Run it again for
# a newer version. To take it away:
#
#   curl -fsSL https://quilzo.io/install.sh | QUILZO_INSTALL=remove sh
#
# What you made is in ~/Quilzo and is left alone. With QUILZO_INSTALL=only it
# is put there and not opened.

# mac_app makes the app a Mac opens from Finder or Spotlight: it opens a
# Terminal window with Quilzo in it, which closing stops. It is made here and
# not fetched, so it is this Mac's own and is opened without being asked.
mac_app() {
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  cat >"$app/Contents/Info.plist" <<'END'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Quilzo</string>
  <key>CFBundleIdentifier</key><string>io.quilzo.quilzo</string>
  <key>CFBundleExecutable</key><string>Quilzo</string>
  <key>CFBundleIconFile</key><string>Quilzo</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
</dict></plist>
END
  printf '%s\n' '#!/bin/sh' 'exec open -a Terminal "$(dirname "$0")/../Resources/Quilzo.command"' >"$app/Contents/MacOS/Quilzo"
  printf '%s\n' '#!/bin/sh' 'exec "$HOME/.local/bin/quilzo" start' >"$app/Contents/Resources/Quilzo.command"
  chmod 755 "$app/Contents/MacOS/Quilzo" "$app/Contents/Resources/Quilzo.command"
  if curl -fsSL --proto '=https' --tlsv1.2 "$from/quilzo.png" -o "$new" 2>/dev/null; then
    sips -s format icns "$new" --out "$app/Contents/Resources/Quilzo.icns" >/dev/null 2>&1 || true
  fi
}

# All of it is in here, so half of it that came is none of it run.
main() {
  set -eu
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo "Quilzo has no program for $(uname -s) here; see https://github.com/Quilzo/Quilzo/releases" >&2; exit 1 ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) echo "Quilzo needs a 64-bit computer, and this one is $(uname -m)" >&2; exit 1 ;;
  esac
  # A terminal that runs through Rosetta says Intel on Apple silicon.
  if [ "$os" = darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null || echo 0)" = 1 ]; then arch=arm64; fi

  dir="$HOME/.local/bin"
  app="$HOME/Applications/Quilzo.app"
  share="${XDG_DATA_HOME:-$HOME/.local/share}"
  entry="$share/applications/quilzo.desktop"
  icon="$share/icons/hicolor/512x512/apps/quilzo.png"
  if [ "${QUILZO_INSTALL:-}" = remove ]; then
    rm -f "$dir/quilzo"
    if [ "$os" = darwin ]; then rm -rf "$app"; else rm -f "$entry" "$icon"; fi
    echo "Quilzo is gone. What you made is still in $HOME/Quilzo."
    return
  fi

  name="quilzo-$os-$arch"
  from=https://github.com/Quilzo/Quilzo/releases/latest/download
  mkdir -p "$dir"
  new=$(mktemp "$dir/.quilzo.XXXXXX")
  trap 'rm -f "$new"' EXIT INT TERM
  echo "Getting Quilzo (40 MB)..."
  how=-sS
  if [ -t 2 ]; then how=--progress-bar; fi
  curl -fL --proto '=https' --tlsv1.2 "$how" "$from/$name" -o "$new"
  want=$(curl -fsSL --proto '=https' --tlsv1.2 "$from/SHA256SUMS" | awk -v n="$name" '$2 == n { print $1 }')
  if command -v sha256sum >/dev/null 2>&1; then got=$(sha256sum "$new"); else got=$(shasum -a 256 "$new"); fi
  if [ -z "$want" ] || [ "${got%% *}" != "$want" ]; then
    echo "What came is not the file that was released, so it was not kept. Run this again." >&2
    exit 1
  fi
  chmod 755 "$new"
  mv -f "$new" "$dir/quilzo"

  # Where the other programs are, so that it is opened without a terminal.
  where=""
  if [ "$os" = darwin ]; then
    mac_app
    where="in Applications in your home folder, or "
  elif [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
    mkdir -p "$(dirname "$entry")" "$(dirname "$icon")"
    curl -fsSL --proto '=https' --tlsv1.2 "$from/quilzo.png" -o "$new" 2>/dev/null && mv -f "$new" "$icon" && chmod 644 "$icon"
    printf '%s\n' '[Desktop Entry]' 'Type=Application' 'Name=Quilzo' \
      'Comment=Make a website or a web app by talking to one assistant' \
      "Exec=\"$dir/quilzo\" start" 'Icon=quilzo' 'Terminal=true' 'Categories=Development;WebDevelopment;' >"$entry"
    where="with your other programs, or "
  fi
  rm -f "$new"
  trap - EXIT INT TERM

  case ":$PATH:" in
    *":$dir:"*) echo "Quilzo is here. Open it any time: ${where}with quilzo start" ;;
    *) echo "Quilzo is here. Open it any time: ${where}with $dir/quilzo start" ;;
  esac
  if [ "${QUILZO_INSTALL:-}" != only ]; then exec "$dir/quilzo" start; fi
}
main
