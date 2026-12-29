#!/bin/sh
set -eu
for goos in linux darwin; do
  GOOS="$goos" "$@"
done
