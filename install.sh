#!/bin/sh
# curl -fsSL https://room.cobanov.dev/install.sh | sh
# Keep all work inside a function so a truncated download cannot start it.
room_install() (
  set -eu
  umask 077
  fail() { printf 'room: %s\n' "$*" >&2; exit 1; }
  sha() {
    if command -v sha256sum >/dev/null; then sha256sum < "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null; then shasum -a 256 < "$1" | awk '{print $1}'
    else fail "sha256sum or shasum is required"; fi
  }
  version=v0.3.1
  url="https://room.cobanov.dev/dl/$version"
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail 'On Windows use PowerShell: irm https://room.cobanov.dev/install.ps1 | iex' ;;
  esac
  case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64|amd64) arch=amd64 ;;
    *) fail "unsupported CPU" ;;
  esac
  file=room-$os-$arch
  dir=${INSTALL_DIR:-"$HOME/.local/bin"}
  if [ -z "${INSTALL_DIR:-}" ]; then
    case ":$PATH:" in
      *":$HOME/.local/bin:"*) ;;
      *":$HOME/bin:"*) dir="$HOME/bin" ;;
    esac
  fi
  case "$dir" in /*) ;; *) fail "INSTALL_DIR must be an absolute path" ;; esac
  mkdir -p "$dir"
  dest=$dir/room
  stamp=$dir/.room.sha256
  if [ -L "$dest" ] || [ -L "$stamp" ] || [ -d "$dest" ] || [ -d "$stamp" ]; then
    fail "existing link or directory at $dir. Choose another INSTALL_DIR."
  fi
  if [ -e "$dest" ]; then
    [ -f "$dest" ] && [ -f "$stamp" ] && [ "$(sha "$dest")" = "$(cat "$stamp")" ] ||
      fail "keeping existing $dest. Rename it first or choose another INSTALL_DIR."
  fi
  tmp=$(mktemp -d "$dir/.room-install.XXXXXXXX")
  trap 'rm -f "$tmp/room" "$tmp/sums" "$tmp/stamp" "$tmp/pub" "$tmp/sig" "$tmp/manifest.sig"; rmdir "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  printf 'Installing room %s (%s/%s)\n' "$version" "$os" "$arch"
  command -v openssl >/dev/null || fail "OpenSSL is required to verify the release"
  cat > "$tmp/pub" <<'PUBLICKEY'
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAsnIi3FbQhoB0d2sIELFP
ROVBXm0hAUZOw7v8zIjOIALa9sttpdwaOpAGAwbryeFSwwV4TTZ5ta3pRbrt/luA
4yFPgAFliCxShicl3mJN2uzlypb9CLWKRFZlTyo7G2WS2srEuewFZ8Cx9BNAqbch
ukHgTiKRyYUcJ7EzhJQyieXKXBEw+/2eQWG21b9+4v03aWBW6ved9eAreejUlEUk
08Tz48Dn2b/nzNKymw//8izNJCuXxG4xWY9+924q9GkJRqQTD42nuDJnXvClQN2s
YW0kL0jgCCkJZIqnDnEC/7K0tO+xUuw2oZLI9VlVm8Wk4vqgGqhUC7JVO1ZIUmWV
ZBI2cFv4tOiN3g1Zf0T08JsJTwoo8MhemNXFzlob7QqRklp2LBOWysqYoVc+ugnZ
PLzZ5ri+TnuIo1iww12OVFsTAL72X7/CUWXV9nzAkWU8YDaDGIcb5V7ya0S9f6zY
5cl4NI94w1u+SPkELl36cB1+bLZ7VkJVGT8mHeu13uA5AgMBAAE=
-----END PUBLIC KEY-----
PUBLICKEY
  verify() {
    openssl dgst -sha256 -verify "$tmp/pub" -signature "$1" "$2" >/dev/null 2>&1 ||
      fail "invalid release signature"
  }
  curl -fsS --proto '=https' "$url/SHA256SUMS" -o "$tmp/sums"
  curl -fsS --proto '=https' "$url/SHA256SUMS.sig" -o "$tmp/manifest.sig"
  verify "$tmp/manifest.sig" "$tmp/sums"
  [ "$(head -n 1 "$tmp/sums")" = "# room $version" ] || fail "wrong release"
  expected=$(awk -v name="$file" '$2==name {print $1}' "$tmp/sums")
  [ "${#expected}" -eq 64 ] || fail "missing or invalid checksum"
  curl -fsS --proto '=https' "$url/$file" -o "$tmp/room"
  [ "$(sha "$tmp/room")" = "$expected" ] || fail "SHA-256 mismatch"
  curl -fsS --proto '=https' "$url/$file.sig" -o "$tmp/sig"
  verify "$tmp/sig" "$tmp/room"
  chmod 755 "$tmp/room"
  [ "$("$tmp/room" --version)" = "room $version" ] || fail "version mismatch"
  printf '%s\n' "$expected" > "$tmp/stamp"
  mv -f "$tmp/room" "$dest"
  mv -f "$tmp/stamp" "$stamp"
  printf 'Installed %s · Signature and SHA-256 verified\n' "$dest"
  case ":$PATH:" in
    *":$dir:"*) ;;
    *)
      rc=''
      case "${SHELL:-}" in
        */zsh) rc=${ZDOTDIR:-$HOME}/.zshrc ;;
        */bash) rc=$HOME/.bashrc; if [ "$os" = darwin ]; then rc=$HOME/.bash_profile; fi ;;
      esac
      # shellcheck disable=SC2016
      line='export PATH="$HOME/.local/bin:$PATH"'
      if [ -n "$rc" ] && [ -z "${INSTALL_DIR:-}" ] && [ ! -L "$rc" ]; then
        if ! grep -Fqx "$line" "$rc" 2>/dev/null; then
          printf '\n# room\n%s\n' "$line" >> "$rc"
          printf 'Added ~/.local/bin to %s\n' "$rc"
        fi
        printf 'Open a new terminal or run this now:\n  %s\n' "$line"
      else
        printf 'Add %s to PATH or use the full path.\n' "$dir"
      fi ;;
  esac
  existing=$(command -v room || true)
  if [ -n "$existing" ] && [ "$existing" != "$dest" ]; then
    printf 'Another room comes first on PATH. Use %s\n' "$dest"
  fi
  printf '\n  room           Create a room\n  room j         Join privately\n  room --help    All commands\n'
)
room_install
