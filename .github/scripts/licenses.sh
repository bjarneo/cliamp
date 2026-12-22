#!/usr/bin/env bash
# Write the license texts of all parts of the cliamp binaries into 1 file. The
# release workflow uploads the file and adds it to the Windows zip files. The
# CI workflow also runs this script, so a new module without a license file
# fails in a pull request and not at a release.
#
# Usage: licenses.sh <version> <output>
# Run it in the root of the repository. The version is the tag of the release.
#
# The directory licenses next to this script holds the texts that no Go module
# carries. Each file is a copy of the text at the address in the recorded line
# that names the file, or in the archive at this address. Add a file and a line
# when cliamp gets ported code, embedded data or a static C library.
set -euo pipefail

VERSION="${1:?usage: $0 <version> <output>}"
OUTPUT="${2:?usage: $0 <version> <output>}"
SCRIPTS="$(dirname "$0")"
TEXTS="$SCRIPTS/licenses"
RULE="================================================================================"
# The targets of the release workflow. Each system links a different set of
# modules.
TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"
GPL_MODULE="github.com/devgianlu/go-librespot"

fail() {
  echo "$1" >&2
  exit 1
}

# heading TITLE ADDRESS starts a part.
heading() {
  printf '\n%s\n%s\n%s\n%s\n\n' "$RULE" "$1" "$2" "$RULE"
}

# recorded TITLE ADDRESS FILE writes a part from the directory licenses.
recorded() {
  heading "$1" "$2"
  cat "$TEXTS/$3"
}

# source_notice DIRECTORY FILE writes the first comment of a source file. Use it
# for code of another author when no license file holds the notice of this code.
source_notice() {
  printf '[%s]\n\n' "$2"
  awk '/^\/\// { sub(/^\/\/ ?/, ""); print; found = 1; next } found { exit }' "$1/$2"
  echo
}

# archive NAME prints the address of the source archive of a C library. It reads
# the address in the build script, so a new version needs no change here.
archive() {
  grep -o "https://[^ ]*/$1-[^ ]*" "$SCRIPTS/build-darwin-amd64-codecs.sh" ||
    fail "build-darwin-amd64-codecs.sh names no archive of $1."
}

# license_files DIRECTORY prints the names of the license and notice files of a
# module. No binary contains the examples and the tests of a module.
license_files() {
  (
    cd "$1" && find . -type d \( -name 'example*' -o -name '*test*' \) -prune -o \
      -type f ! -name '*.go' \( -iname '*licen[cs]e*' -o -iname 'copying*' \
      -o -iname 'copyright*' -o -iname 'notice*' -o -iname 'patents*' \
      -o -iname 'authors*' -o -iname 'attrib*' \) -print
  ) | sed 's|^\./||' | LC_ALL=C sort
}

# module PATH VERSION DIRECTORY writes the part of a Go module.
module() {
  local files file
  files=$(license_files "$3")
  if ! grep -qiE '^([^/]*licen[cs]e|copying)' <<<"$files"; then
    case "$1 $2" in
    # The repository got its license file after this version.
    "github.com/xlab/vorbis-go v0.0.0-20210911202351-b5b85f1ec645")
      recorded "$1 $2" "https://github.com/xlab/vorbis-go/blob/7a1a42804d4d9f8eb7466be0b953c18069c6c271/LICENSE" vorbis-go.txt
      return
      ;;
    esac
    fail "$1 $2 has no license file. Find its license at the source. Then record the text in $TEXTS and add an exception for this version to $0."
  fi
  heading "$1 $2" "https://pkg.go.dev/$1@$2"
  while IFS= read -r file; do
    printf '[%s]\n\n' "$file"
    cat "$3/$file"
    echo
  done <<<"$files"
  case "$1" in
  github.com/sirupsen/logrus) source_notice "$3" alt_exit.go ;;
  google.golang.org/protobuf) source_notice "$3" types/known/anypb/any.pb.go ;;
  esac
}

# Each line holds the path, the version and the directory of 1 module. The flag
# -mod=readonly reads the module cache also when a vendor directory exists. A
# vendor directory leaves out license files such as UNLICENSE.
MODULES=$(
  for target in $TARGETS; do
    GOOS="${target%/*}" GOARCH="${target#*/}" CGO_ENABLED=1 go list -mod=readonly -deps \
      -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . || exit 1
  done | LC_ALL=C sort -u
)
GPL=$(grep "^$GPL_MODULE " <<<"$MODULES") ||
  fail "No binary contains $GPL_MODULE. Correct the license labels and the first lines of the output."
OTHERS=$(grep -v "^$GPL_MODULE " <<<"$MODULES")

exec >"$OUTPUT"
cat <<EOF
License texts of cliamp $VERSION

The GPL-3.0 applies to each cliamp binary as a whole, because each binary
contains go-librespot. The full text of the GPL-3.0 is in the part with the
title $GPL_MODULE. The source code of cliamp has the
MIT license.

The source code of this release is at this address:
https://github.com/bjarneo/cliamp/tree/$VERSION

The file go.mod there names the version of each Go module. To get the source
code of these modules, run "go mod download" there. The release workflow
.github/workflows/release.yml and the directory .github/scripts name the
source of each C library and hold the build steps.

Each part below starts with its title and the address of its source. Not every
binary contains every part. For example, only the Windows binaries contain the
MinGW runtime. The part of a Go module can hold a license file for code that
cliamp does not use.
EOF

heading "cliamp $VERSION" "https://github.com/bjarneo/cliamp/blob/$VERSION/LICENSE"
cat LICENSE
recorded "cliamp, speed stage from aeyae" \
  "https://github.com/bjarneo/cliamp/blob/$VERSION/player/atempo.go" aeyae.txt
recorded "cliamp, world map from world-atlas 2.0.2" \
  "https://github.com/topojson/world-atlas/blob/v2.0.2/LICENSE" world-atlas.txt
recorded "cliamp, theme colors from Omarchy 3.4.0" \
  "https://github.com/omacom/omarchy/blob/v3.4.0/LICENSE" omarchy.txt
recorded "cliamp, theme colors from Dracula" \
  "https://github.com/dracula/dracula-theme/blob/57f35fac000064003864a5edf1ba978fc86d4cf9/LICENSE" dracula.txt
recorded "cliamp, theme colors from Ayu" \
  "https://github.com/ayu-theme/ayu-colors/blob/322d18af586ec8a40be331f08510ee5664b3ce62/license" ayu.txt

while read -r path version dir; do
  module "$path" "$version" "$dir"
done <<<"$GPL"$'\n'"$OTHERS"

GO_ROOT=$(go env GOROOT)
GO_SOURCE="https://github.com/golang/go/blob/$(go env GOVERSION)"
recorded "Go standard library and runtime" "$GO_SOURCE/LICENSE" go.txt
echo
source_notice "$GO_ROOT/src" runtime/memmove_amd64.s
recorded "Go standard library and runtime, patents" "$GO_SOURCE/PATENTS" go-patents.txt

FLAC=$(archive flac)
VORBIS=$(archive libvorbis)
OGG=$(archive libogg)
MPG123=$(archive mpg123)
recorded "libFLAC, file COPYING.Xiph" "$FLAC" flac.txt
recorded "libvorbis and libvorbisenc, file COPYING" "$VORBIS" vorbis.txt
recorded "libvorbis, notice in lib/lpc.c" "$VORBIS" vorbis-lpc.txt
recorded "libogg, file COPYING" "$OGG" ogg.txt
recorded "libmpg123, file COPYING" "$MPG123" mpg123.txt
recorded "libmpg123, notice in src/libmpg123/icy2utf8.c" "$MPG123" mpg123-icy2utf8.txt

MINGW="https://github.com/mingw-w64/mingw-w64/blob/38da246f8b5ba7bf4a8c7f01fca63febd2de53a1"
recorded "MinGW runtime of mingw-w64" \
  "$MINGW/COPYING.MinGW-w64-runtime/COPYING.MinGW-w64-runtime.txt" mingw-w64-runtime.txt
recorded "winpthreads of mingw-w64" "$MINGW/mingw-w64-libraries/winpthreads/COPYING" winpthreads.txt
recorded "libgcc of GCC, exception to the GPL-3.0" \
  "https://github.com/gcc-mirror/gcc/blob/releases/gcc-16.2.0/COPYING.RUNTIME" gcc-runtime.txt
recorded "compiler-rt of LLVM" \
  "https://github.com/llvm/llvm-project/blob/llvmorg-23.1.8/compiler-rt/LICENSE.TXT" compiler-rt.txt
