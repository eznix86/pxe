#!/bin/sh
set -eu
root=$(pwd -P)
changed=$(for f in "$@"; do echo "$root/$(dirname "$f")"; done | sed 's#/\.$##' | sort -u)
all=$(go list -f '{{.Dir}} {{.ImportPath}}' ./...)
pkgs=$(printf '%s\n' "$all" | while read -r dir path; do
  echo "$changed" | grep -qxF "$dir" && echo "$path"
done || true)
[ -n "$pkgs" ] || exit 0
printf '%s\n' "$pkgs" | xargs go test
