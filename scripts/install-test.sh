#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
repo="$(pwd)"
goreleaser release --snapshot --clean --skip=sign,publish,sbom >/dev/null 2>&1 ||
  goreleaser release --snapshot --clean --skip=sign,publish,sbom

work="$(mktemp -d)"
server=
trap '[ -z "$server" ] || kill "$server" 2>/dev/null || true; rm -rf "$work"' EXIT
trap 'exit 130' INT TERM

www="$work/www"
mkdir -p "$www/download"
cat >"$work/server.py" <<'SERVER'
import functools, http.server, os, sys

class Handler(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        busy = os.path.join(self.directory, "busy")
        if os.path.exists(busy):
            os.remove(busy)
            self.send_error(504)
        else:
            super().do_GET()

server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Handler, directory=sys.argv[1]))
print(f"Serving on port {server.server_port} now", flush=True)
server.serve_forever()
SERVER
python3 -I -u "$work/server.py" "$www" >"$work/server.log" 2>&1 &
server=$!
port=
for _ in 1 2 3 4 5 6 7 8 9 10; do
  port="$(sed -n 's/.* port \([0-9]*\) .*/\1/p' "$work/server.log")"
  [ -z "$port" ] || break
  sleep 1
done
[ -n "$port" ] || { echo "the test server did not start"; exit 1; }
base="http://127.0.0.1:$port"

case "$(uname -s)" in Darwin) system=darwin ;; *) system=linux ;; esac
case "$(uname -m)" in arm64 | aarch64) chip=arm64 ;; *) chip=amd64 ;; esac
platform="${system}_$chip"

sums() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

built="$(sed -n 's/^[0-9a-f]*  pxe_\(.*\)_linux_amd64\.tar\.gz$/\1/p' dist/checksums.txt)"
mkdir "$www/download/$built"
cp dist/pxe_*.tar.gz dist/checksums.txt "$www/download/$built/"

fake_release() {
  mkdir "$www/download/$1"
  cp "dist/pxe_${built}_$platform.tar.gz" "$www/download/$1/pxe_$1_$platform.tar.gz"
  (cd "$www/download/$1" && sums pxe_*.tar.gz >checksums.txt)
}

releases() {
  : >"$www/releases"
  for tag in "$@"; do printf '{"tag_name": "%s", "body": "x"},' "$tag" >>"$www/releases"; done
}

fake_release v9001.0.0
fake_release v9001.1.0-rc.1
fake_release v9002.0.0
echo damage >>"$www/download/v9002.0.0/pxe_v9002.0.0_$platform.tar.gz"
fake_release v9003.0.0
rm "$www/download/v9003.0.0/pxe_v9003.0.0_$platform.tar.gz"
fake_release v9004.0.0
printf '#!/bin/sh\nexit 1\n' >"$work/pxe"
chmod 755 "$work/pxe"
tar -czf "$www/download/v9004.0.0/pxe_v9004.0.0_$platform.tar.gz" -C "$work" pxe
(cd "$www/download/v9004.0.0" && sums pxe_*.tar.gz >checksums.txt)

checks=0
check() {
  checks=$((checks + 1))
  if ! "$@"; then
    echo "failed with $shell: $*"
    cat "$work/out"
    exit 1
  fi
}

output_has() { grep -qF -- "$1" "$work/out"; }
output_lacks() { ! output_has "$1"; }
keeps_old() { [ "$(cat "$bin/pxe")" = old ] && [ "$(ls -A "$bin")" = pxe ]; }

run() {
  status=0
  env -u PRERELEASE -u PXE_VERSION HOME="$home" PATH="$path" \
    PXE_RELEASES_URL="$base/releases" PXE_DOWNLOAD_URL="$base/download" "$@" \
    "$shell" "$repo/install.sh" >"$work/out" 2>&1 || status=$?
}

fresh() {
  home="$(mktemp -d "$work/home.XXXXXX")"
  bin="$home/.local/bin"
  path="$PATH"
}

with_old() {
  fresh
  mkdir -p "$bin"
  echo old >"$bin/pxe"
}

shells="sh"
if command -v dash >/dev/null 2>&1; then shells="sh dash"; fi

for shell in $shells; do
  releases "$built"
  fresh
  run
  check test "$status" = 0
  check test "$("$bin/pxe" --version)" = "pxe version $built"
  check output_has "$bin is not on your PATH"
  check output_has "export PATH=\"$bin:\$PATH\""
  check test "$(ls -A "$home")" = .local

  fresh
  : >"$www/busy"
  run
  check test ! -e "$www/busy"
  check output_has "trying again (1 of 3)"
  check test "$status" = 0

  path="$bin:$PATH"
  run
  check test "$status" = 0
  check output_lacks "is not on your PATH"
  check output_lacks "Warning"
  if [ "$system" = linux ] && [ "$(id -u)" != 0 ]; then
    check output_has "sudo setcap cap_net_bind_service,cap_net_raw+ep \"$bin/pxe\""
  fi

  mkdir "$home/other"
  cp "$work/pxe" "$home/other/pxe"
  path="$home/other:$bin:$PATH"
  run
  check output_has "another pxe comes first on your PATH: $home/other/pxe"

  fresh
  run PXE_INSTALL_DIR="$home/tools"
  check test "$status" = 0
  check test -x "$home/tools/pxe"

  mkdir "$work/rosetta-$shell"
  cat >"$work/rosetta-$shell/uname" <<'STUB'
#!/bin/sh
if [ "$1" = -s ]; then echo Darwin; else echo x86_64; fi
STUB
  cat >"$work/rosetta-$shell/sysctl" <<'STUB'
#!/bin/sh
echo 1
STUB
  chmod 755 "$work/rosetta-$shell/uname" "$work/rosetta-$shell/sysctl"
  fresh
  path="$work/rosetta-$shell:$PATH"
  run
  check output_has "(darwin_arm64)"

  releases v9001.1.0-rc.1 v9001.0.0
  fresh
  run
  check output_has "Downloading pxe v9001.0.0 "
  run PRERELEASE=true
  check output_has "Downloading pxe v9001.1.0-rc.1 "
  run PXE_VERSION=v9001.1.0-rc.1
  check output_has "Downloading pxe v9001.1.0-rc.1 "
  check test "$status" = 0
  releases v9001.1.0-rc.1
  run
  check output_has "Downloading pxe v9001.1.0-rc.1 "
  check test "$status" = 0

  releases v9001.0.9 v9001.0.10 v9001.0.2 v9001.0.10-rc.1
  fresh
  run
  check output_has "Downloading pxe v9001.0.10 "
  run PRERELEASE=true
  check output_has "Downloading pxe v9001.0.10 "
  releases v9001.1.0-rc.9 v9001.1.0-rc.10
  run
  check output_has "Downloading pxe v9001.1.0-rc.10 "

  releases
  with_old
  run
  check test "$status" != 0
  check output_has "there is no release yet"
  check keeps_old

  for case in "v9002.0.0 is wrong, nothing was installed" "v9003.0.0 the download failed" "v9004.0.0 does not start"; do
    with_old
    run PXE_VERSION="${case%% *}"
    check test "$status" != 0
    check output_has "${case#* }"
    check keeps_old
  done
done

releases "$built"
size="$(wc -c <"$repo/install.sh" | tr -d ' ')"
for shell in $shells; do
  fresh
  : >"$work/server.log"
  length=1
  while [ "$length" -le $((size - 2)) ]; do
    head -c "$length" "$repo/install.sh" |
      HOME="$home" PXE_RELEASES_URL="$base/releases" PXE_DOWNLOAD_URL="$base/download" "$shell" >"$work/out" 2>/dev/null || true
    check test ! -s "$work/out"
    check test ! -e "$home/.local"
    length=$((length + 1))
  done
  check test ! -s "$work/server.log"
done

echo "installer tests passed: $checks checks with $shells"
