#!/bin/sh
{
set -eu

REPOSITORY="https://github.com/eznix86/pxe"
RELEASES="${PXE_RELEASES_URL:-https://api.github.com/repos/eznix86/pxe/releases?per_page=100}"
DOWNLOADS="${PXE_DOWNLOAD_URL:-$REPOSITORY/releases/download}"

say() { printf '%s\n' "$*"; }

fail() {
  printf 'pxe: %s\n' "$*" >&2
  exit 1
}

fetch() {
  if command -v curl >/dev/null 2>&1; then
    if [ "${3:-}" = bar ] && [ -t 2 ]; then
      curl -fL --progress-bar "$1" -o "$2"
    else
      curl -fsSL "$1" -o "$2"
    fi
  elif command -v wget >/dev/null 2>&1; then
    wget -q "$1" -O "$2"
  else
    fail "curl or wget is needed"
  fi
}

download() {
  attempt=1
  until fetch "$@"; do
    if [ "$attempt" = 4 ]; then fail "the download failed: $1"; fi
    say "The download did not work, trying again ($attempt of 3)"
    sleep "$attempt"
    attempt=$((attempt + 1))
  done
}

find_platform() {
  case "$(uname -s)" in
    Darwin) system="darwin" ;;
    Linux) system="linux" ;;
    *) fail "pxe runs on macOS and Linux only" ;;
  esac
  case "$(uname -m)" in
    arm64 | aarch64) chip="arm64" ;;
    x86_64 | amd64) chip="amd64" ;;
    *) fail "there is no ready program for the chip $(uname -m)" ;;
  esac
  if [ "$system $chip" = "darwin amd64" ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then chip="arm64"; fi
}

newest_first() {
  sed -nE 's/^v([0-9]+)\.([0-9]+)\.([0-9]+)(-rc\.([0-9]+))?$/\1 \2 \3 \5 &/p' |
    awk 'NF == 4 { print $1, $2, $3, 1, 0, $4 } NF == 5 { print $1, $2, $3, 0, $4, $5 }' |
    sort -k1,1nr -k2,2nr -k3,3nr -k4,4nr -k5,5nr |
    awk '{ print $6 }'
}

find_version() {
  if [ -n "${PXE_VERSION:-}" ]; then
    version="$PXE_VERSION"
    return
  fi
  download "$RELEASES" "$work/releases"
  tags="$(tr ',' '\n' <"$work/releases" | sed -n 's/.*"tag_name": *"\(v[^"]*\)".*/\1/p' | newest_first)"
  version=""
  if [ "${PRERELEASE:-}" != true ]; then version="$(say "$tags" | grep -v -- - | head -n 1 || true)"; fi
  if [ -z "$version" ]; then version="$(say "$tags" | head -n 1)"; fi
  if [ -z "$version" ]; then fail "there is no release yet: $REPOSITORY/releases"; fi
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1"
  else
    fail "sha256sum or shasum is needed"
  fi | awk '{ print $1 }'
}

verify() {
  expected="$(awk -v name="$archive" '$2 == name { print $1 }' "$work/checksums.txt")"
  if [ -z "$expected" ]; then fail "checksums.txt does not list $archive, nothing was installed"; fi
  actual="$(sha256_of "$work/$archive")"
  if [ "$actual" != "$expected" ]; then fail "the checksum of $archive is wrong, nothing was installed"; fi
}

install_program() {
  say "Downloading pxe $version (${system}_$chip)"
  archive="pxe_${version}_${system}_$chip.tar.gz"
  download "$DOWNLOADS/$version/$archive" "$work/$archive" bar
  download "$DOWNLOADS/$version/checksums.txt" "$work/checksums.txt"
  verify
  tar -xzf "$work/$archive" -C "$work" pxe
  mkdir -p "$bin"
  cp "$work/pxe" "$bin/.pxe.new"
  chmod 755 "$bin/.pxe.new"
  "$bin/.pxe.new" --version >/dev/null || fail "the program does not start on this computer, nothing was installed"
  mv -f "$bin/.pxe.new" "$bin/pxe"
  say "Installed $bin/pxe"
}

is_on_path() {
  case ":$PATH:" in
    *":$bin:"*) return 0 ;;
    *) return 1 ;;
  esac
}

earlier_pxe() {
  old_ifs="$IFS"
  IFS=:
  set -f
  for dir in $PATH; do
    if [ "$dir" = "$bin" ]; then break; fi
    if [ -f "${dir:-.}/pxe" ] && [ -x "${dir:-.}/pxe" ]; then
      say "${dir:-.}/pxe"
      break
    fi
  done
  set +f
  IFS="$old_ifs"
}

explain_next_steps() {
  other="$(earlier_pxe)"
  if [ -n "$other" ]; then say "Warning: another pxe comes first on your PATH: $other"; fi
  if ! is_on_path; then
    say "$bin is not on your PATH. Add this line to your shell file:"
    say "  export PATH=\"$bin:\$PATH\""
  fi
  if [ "$system" = linux ] && [ "$(id -u)" != 0 ]; then
    say "pxe serves on low ports. To allow this without root, run this after each install:"
    say "  sudo setcap cap_net_bind_service,cap_net_raw+ep \"$bin/pxe\""
  fi
}

main() {
  bin="${PXE_INSTALL_DIR:-$HOME/.local/bin}"
  bin="${bin%/}"
  work="$(mktemp -d)"
  trap 'rm -rf "$work" "$bin/.pxe.new"' EXIT
  trap 'exit 130' INT TERM
  find_platform
  find_version
  install_program
  explain_next_steps
}

main
}
