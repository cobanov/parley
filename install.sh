#!/bin/sh
# Verify this script against a trusted copy of the release README.
# Keep all work inside a function so a truncated download cannot start it.
parley_install() (
  set -eu
  umask 077
  fail() { printf 'parley: %s\n' "$*" >&2; exit 1; }
  sha() {
    if command -v sha256sum >/dev/null; then sha256sum < "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null; then shasum -a 256 < "$1" | awk '{print $1}'
    else fail "sha256sum or shasum is required"; fi
  }
  version=v0.5.0
  url="https://parley.cobanov.dev/dl/$version"
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail 'On Windows use the verified PowerShell installer' ;;
  esac
  case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64|amd64) arch=amd64 ;;
    *) fail "unsupported CPU" ;;
  esac
  file=parley-$os-$arch
  dir=${INSTALL_DIR:-"$HOME/.local/bin"}
  if [ -z "${INSTALL_DIR:-}" ]; then
    case ":$PATH:" in
      *":$HOME/.local/bin:"*) ;;
      *":$HOME/bin:"*) dir="$HOME/bin" ;;
    esac
  fi
  case "$dir" in /*) ;; *) fail "INSTALL_DIR must be an absolute path" ;; esac
  # Keep the final directory and any files we update under user control.
  owned() {
    [ ! -L "$1" ] || return 1
    case "$os" in
      darwin) meta=$(stat -f '%u %Lp %l' "$1") || return 1 ;;
      linux)  meta=$(stat -c '%u %a %h' "$1") || return 1 ;;
    esac
    printf '%s\n' "$meta" | awk -v uid="$(id -u)" -v type="$2" '
      $1 == uid && $2 !~ /[2367].$/ && $2 !~ /[2367]$/ && (type == "dir" || $3 == 1) { ok = 1 }
      END { exit !ok }'
  }
  while [ "$dir" != "/" ] && [ "${dir%/}" != "$dir" ]; do dir=${dir%/}; done
  mkdir -p "$dir"
  owned "$dir" dir || fail "choose a user-owned, non-shared installation directory"
  dest=$dir/parley
  stamp=$dir/.parley.sha256
  if [ -L "$dest" ] || [ -L "$stamp" ] || [ -d "$dest" ] || [ -d "$stamp" ]; then
    fail "existing link or directory at $dir. Choose another INSTALL_DIR."
  fi
  if [ -e "$dest" ] || [ -e "$stamp" ]; then
    [ -f "$dest" ] && [ -f "$stamp" ] && owned "$dest" file && owned "$stamp" file &&
      [ "$(wc -c < "$stamp")" -le 65 ] && [ "$(sha "$dest")" = "$(cat "$stamp")" ] ||
      fail "keeping existing $dest. Rename it first or choose another INSTALL_DIR."
  fi
  tmp=$(mktemp -d "$dir/.parley-install.XXXXXXXX")
  trap 'rm -f "$tmp/parley" "$tmp/sums" "$tmp/stamp" "$tmp/pub" "$tmp/sig" "$tmp/manifest.sig"; rmdir "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  printf 'Installing parley %s (%s/%s)\n' "$version" "$os" "$arch"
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
  fetch() {
    curl -q -fsS --proto '=https' --connect-timeout 10 --max-time 120 --max-filesize "$3" "$url/$1" -o "$tmp/$2"
    [ "$(wc -c < "$tmp/$2")" -le "$3" ] || fail "oversized release file"
  }
  fetch SHA256SUMS sums 16384
  fetch SHA256SUMS.sig manifest.sig 512
  verify "$tmp/manifest.sig" "$tmp/sums"
  [ "$(head -n 1 "$tmp/sums")" = "# parley $version" ] || fail "wrong release"
  expected=$(awk -v name="$file" '$2==name {print $1}' "$tmp/sums")
  [ "${#expected}" -eq 64 ] || fail "missing or invalid checksum"
  fetch "$file" parley 33554432
  [ "$(sha "$tmp/parley")" = "$expected" ] || fail "SHA-256 mismatch"
  fetch "$file.sig" sig 512
  verify "$tmp/sig" "$tmp/parley"
  chmod 755 "$tmp/parley"
  [ "$("$tmp/parley" --version)" = "parley $version" ] || fail "version mismatch"
  printf '%s\n' "$expected" > "$tmp/stamp"
  mv -f "$tmp/parley" "$dest"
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
      if [ -n "$rc" ] && [ -z "${INSTALL_DIR:-}" ] && [ ! -L "$rc" ] &&
         owned "${rc%/*}" dir && { [ ! -e "$rc" ] || { [ -f "$rc" ] && owned "$rc" file; }; }; then
        if ! grep -Fqx "$line" "$rc" 2>/dev/null; then
          printf '\n# parley\n%s\n' "$line" >> "$rc"
          printf 'Added ~/.local/bin to %s\n' "$rc"
        fi
        printf 'Open a new terminal or run this now:\n  %s\n' "$line"
      else
        printf 'Add %s to PATH or use the full path.\n' "$dir"
      fi ;;
  esac
  existing=$(command -v parley || true)
  if [ -n "$existing" ] && [ "$existing" != "$dest" ]; then
    printf 'Another parley comes first on PATH. Use %s\n' "$dest"
  fi
  printf '\n  parley         Create a room\n  parley j       Join privately\n  parley --help  All commands\n'
)
parley_install
