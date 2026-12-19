#!/usr/bin/env bash
# Build cliamp for Windows and package it with its codec DLLs. The release
# workflow and the CI workflow both run this script in an MSYS2 shell, so a
# pull request tests the same steps that a release tag runs. It works for
# amd64 in MINGW64 and for arm64 in CLANGARM64.
#
# Usage: package-windows.sh <goarch> <version>
# It writes cliamp-windows-<goarch>.exe and cliamp-windows-<goarch>.zip in
# the current directory.
set -euo pipefail

GOARCH="${1:?usage: $0 <goarch> <version>}"
VERSION="${2:?usage: $0 <goarch> <version>}"
PREFIX="${MINGW_PREFIX:?run this script in an MSYS2 shell}"
BINARY="cliamp-windows-${GOARCH}.exe"
PACKAGE="cliamp-windows-${GOARCH}"

export GOOS=windows GOARCH CGO_ENABLED=1
# Some MSYS2 libogg builds ship a libogg-0.dll whose export table is missing
# ogg_stream_iovecin, even though it is present in the static libogg.a. Force
# just that library to link statically.
export CGO_LDFLAGS="-Wl,-Bstatic -logg -Wl,-Bdynamic"

windres -i cliamp_windows.rc -o cliamp_windows.syso -O coff
go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$BINARY" .

rm -rf "$PACKAGE" "$PACKAGE.zip"
mkdir "$PACKAGE"
cp "$BINARY" "$PACKAGE/cliamp.exe"
ldd "$PACKAGE/cliamp.exe" | while read -r _ _ path _; do
  case "$path" in
    "$PREFIX"/bin/*.dll) cp "$path" "$PACKAGE/" ;;
  esac
done
set -- "$PACKAGE"/*.dll
test -e "$1"
zip -r "$PACKAGE.zip" "$PACKAGE"
rm -rf "$PACKAGE"

echo "Content of $PACKAGE.zip:"
zip -sf "$PACKAGE.zip"
