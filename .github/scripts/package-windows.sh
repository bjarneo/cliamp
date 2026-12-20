#!/usr/bin/env bash
# Build cliamp for Windows as 1 exe that needs no DLL next to it, and package
# it in a zip. The release workflow and the CI workflow both run this script
# in an MSYS2 shell, so a pull request tests the same steps that a release tag
# runs. It works for amd64 in MINGW64 and for arm64 in CLANGARM64.
#
# Usage: package-windows.sh <goarch> <version>
# It writes cliamp-windows-<goarch>.exe and cliamp-windows-<goarch>.zip in
# the current directory.
set -euo pipefail

GOARCH="${1:?usage: $0 <goarch> <version>}"
VERSION="${2:?usage: $0 <goarch> <version>}"
: "${MINGW_PREFIX:?run this script in an MSYS2 shell}"
BINARY="cliamp-windows-${GOARCH}.exe"
PACKAGE="cliamp-windows-${GOARCH}"

export GOOS=windows GOARCH CGO_ENABLED=1
# The FLAC headers declare each function as a DLL import unless FLAC__NO_DLL
# is set. CGO_CPPFLAGS keeps the default -O2 -g of CGO_CFLAGS.
export CGO_CPPFLAGS="-DFLAC__NO_DLL"
# -static makes the linker use the lib*.a archive of each library, also for
# the -l flags of the cgo packages. The list repeats the codec libraries in
# link order after those flags, as the Linux release build does. libmpg123
# needs shlwapi. The FLAC encoder needs winpthread. gcc adds it by default,
# but clang does not.
STATIC_LIBS="-lvorbisenc -lvorbis -lFLAC -logg -lmpg123 -lshlwapi -lwinpthread"

windres -i cliamp_windows.rc -o cliamp_windows.syso -O coff
go build -trimpath \
  -ldflags="-s -w -X main.version=${VERSION} -extldflags '-static ${STATIC_LIBS}'" \
  -o "$BINARY" .
echo "Size of $BINARY: $(stat -c %s "$BINARY") bytes"

# Each DLL that the exe imports must ship with Windows. Every exe imports
# kernel32.dll, so a list without it means that objdump read no import table.
IMPORTS=$(objdump -p "$BINARY" | awk '/DLL Name:/ { print $3 }')
printf 'DLL imports of %s:\n%s\n' "$BINARY" "$IMPORTS"
if ! grep -qix 'kernel32.dll' <<<"$IMPORTS"; then
  echo "objdump found no import of kernel32.dll in $BINARY" >&2
  exit 1
fi
while read -r dll; do
  case "${dll,,}" in
  kernel32.dll | msvcrt.dll | shlwapi.dll | api-ms-win-crt-*.dll | api-ms-win-core-*.dll) ;;
  *)
    echo "$BINARY imports $dll, which does not ship with Windows" >&2
    exit 1
    ;;
  esac
done <<<"$IMPORTS"

# Run the exe from an empty directory with only the Windows directories on
# PATH. Windows stops an exe that misses a DLL, and the step fails. The
# runner PATH can hold other MinGW DLLs that hide a missing DLL.
RUN_DIR=$(mktemp -d)
cp "$BINARY" "$RUN_DIR/"
OUTPUT=$(cd "$RUN_DIR" && PATH="$(cygpath -S):$(cygpath -W)" "./$BINARY" --version)
rm -rf "$RUN_DIR"
echo "$OUTPUT"
if ! grep -qF -- "$VERSION" <<<"$OUTPUT"; then
  echo "$BINARY --version did not print $VERSION" >&2
  exit 1
fi

mkdir "$PACKAGE"
cp "$BINARY" "$PACKAGE/cliamp.exe"
zip -r "$PACKAGE.zip" "$PACKAGE"
rm -rf "$PACKAGE"

echo "Content of $PACKAGE.zip:"
zip -sf "$PACKAGE.zip"
