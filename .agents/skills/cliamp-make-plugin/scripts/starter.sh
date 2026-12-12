#!/bin/sh
set -eu
case "${1:-}" in
  streambox|track-note) lang=go ;;
  meter) lang=rust ;;
  *) echo 'Usage: starter.sh streambox | track-note | meter' >&2; exit 2 ;;
esac
id=$1
base=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
if [ -e "$id" ] || [ -L "$id" ]; then
  echo "Destination exists: $id" >&2
  exit 1
fi
cliamp plugins new --lang "$lang" "$id"
cp -R "$base/assets/$id/." "$id/"
