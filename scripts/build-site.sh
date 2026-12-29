#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
out=_site
rm -rf "$out"
mkdir -p "$out/docs"
cp site/*.html site/*.css site/*.js site/*.svg "$out/"
rm "$out/docs.html"

page() {
  name="$1" address="$2" description="$3"
  pandoc --from=gfm --to=html5 --wrap=none --syntax-highlighting=none --fail-if-warnings --toc --toc-depth=2 \
    --template=site/docs.html \
    --variable="$name=true" --variable="source=$source" --variable="address=$address" \
    --variable="description=$description" --metadata="pagetitle=$title" \
    --output="$out/docs/${address:-index.html}"
}

guide() {
  source="docs/$1.md"
  title="$(sed -n 's/^# //p' "$source" | head -n 1)"
  page "$1" "$1.html" "$2" <"$source"
}

source="README.md"
title="Get started"
start="$(sed -n '/^## Install$/,/^## Documentation$/{/^## Documentation$/!p;}' README.md)"
for section in "Install" "First steps" "Commands"; do
  printf '%s\n' "$start" | grep -qx "## $section" || { echo "README.md has no section: $section" >&2; exit 1; }
done
printf '# %s\n\n%s\n' "$title" "$start" | page start "" "Install pxe and boot the first computer."
guide images "The images that pxe can install, and what each one needs."
guide boot "The terminal interface, prefill, and what to do when a computer does not boot."
guide develop "Build, test and release pxe."

grep -ohE 'href="[^"#:]+["#]' "$out"/docs/*.html | cut -d'"' -f2 | tr -d '#' | sort -u | while read -r link; do
  [ -e "$out/docs/$link" ] || { echo "a docs page links to a missing file: $link" >&2; exit 1; }
done

version="$(cat "$out"/*.css "$out"/*.js | cksum | cut -d' ' -f1)"
for html in "$out"/*.html "$out"/docs/*.html; do
  sed -E "s/((href|src)=\"[^\":]+\.(css|js))\"/\1?v=$version\"/" "$html" >"$out/versioned"
  mv "$out/versioned" "$html"
done
