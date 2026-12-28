#!/bin/sh
set -e

REPO="bjarneo/cliamp"

# Determine install directory: prefer ~/.local/bin (no sudo), fall back to /usr/local/bin
ADD_TO_PATH=""
if [ -z "$INSTALL_DIR" ]; then
    LOCAL_BIN="$HOME/.local/bin"
    INSTALL_DIR="$LOCAL_BIN"
    case ":$PATH:" in
        *":$LOCAL_BIN:"*|*":$LOCAL_BIN/:"*) ;;
        *)
            # Git Bash has no sudo, so /usr/local/bin must be writable there.
            if [ -w /usr/local/bin ] || command -v sudo > /dev/null; then
                INSTALL_DIR="/usr/local/bin"
            else
                ADD_TO_PATH="$LOCAL_BIN"
            fi
            ;;
    esac
    [ "$INSTALL_DIR" != "$LOCAL_BIN" ] || mkdir -p "$LOCAL_BIN"
fi

# real_path follows the symlinks of $1. macOS before 12.3 has no readlink -f.
real_path() {
    readlink -f "$1" 2>/dev/null || readlink "$1" 2>/dev/null || echo "$1"
}

# package_command prints the command that upgrades the cliamp at $1 when a
# package manager owns the file.
package_command() {
    FILE=$(real_path "$1")
    case "$FILE" in
        */Cellar/*) echo "brew upgrade cliamp" ;;
        /nix/store/*) echo "nix profile upgrade cliamp" ;;
        *)
            # Debian has a game with the name pacman.
            if [ -f /etc/pacman.conf ] && PACKAGE=$(pacman -Qqo "$FILE" 2>/dev/null); then
                echo "yay -S $PACKAGE"
            elif PACKAGE=$(dpkg -S "$FILE" 2>/dev/null); then
                echo "sudo apt install --only-upgrade ${PACKAGE%%: *}"
            fi
            ;;
    esac
}

TARGET="${INSTALL_DIR}/cliamp"
if [ -e "$TARGET" ]; then
    PACKAGE_COMMAND=$(package_command "$TARGET")
    if [ -n "$PACKAGE_COMMAND" ]; then
        echo "Error: a package manager owns ${TARGET}. To upgrade cliamp, run: ${PACKAGE_COMMAND}" >&2
        exit 1
    fi
fi
OTHER=$(command -v cliamp || true)

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m)

case "$ARCH" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

case "$OS" in
    linux|darwin) ;;
    mingw*|msys*|cygwin*) OS="windows" ;;
    *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac

BINARY="cliamp-${OS}-${ARCH}"
ASSET="$BINARY"
if [ "$OS" = "windows" ]; then
    ASSET="cliamp-windows-${ARCH}.zip"
fi

URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"

echo "Downloading ${ASSET}..."
TMP=$(mktemp)
CHECKSUMS=$(mktemp)
TMP_DIR=""
ICON_TMP=""
DESKTOP_TMP=""
HANDLER_TMP=""
STAGE_TMP=""
trap 'rm -f "$TMP" "$CHECKSUMS" "$ICON_TMP" "$DESKTOP_TMP" "$HANDLER_TMP" "$STAGE_TMP"; [ -z "$TMP_DIR" ] || rm -rf "$TMP_DIR"' EXIT HUP INT TERM
if command -v curl > /dev/null; then
    curl -fSL -o "$TMP" "$URL"
elif command -v wget > /dev/null; then
    wget -qO "$TMP" "$URL"
else
    echo "Error: curl or wget required" >&2; exit 1
fi

# A release without a matching checksum is not installable.
CHECKSUM_URL="https://github.com/${REPO}/releases/latest/download/checksums.txt"
if command -v curl > /dev/null; then
    curl -fSL -o "$CHECKSUMS" "$CHECKSUM_URL"
elif command -v wget > /dev/null; then
    wget -qO "$CHECKSUMS" "$CHECKSUM_URL"
fi

EXPECTED=$(awk -v file="$ASSET" '$2 == file || $2 == "*" file { print $1 }' "$CHECKSUMS")
if [ -z "$EXPECTED" ]; then
    echo "Error: release has no checksum for ${ASSET}" >&2
    exit 1
fi
if command -v sha256sum > /dev/null; then
    ACTUAL=$(sha256sum "$TMP" | awk '{print $1}')
elif command -v shasum > /dev/null; then
    ACTUAL=$(shasum -a 256 "$TMP" | awk '{print $1}')
else
    echo "Error: sha256sum or shasum is required" >&2
    exit 1
fi
if [ "$ACTUAL" != "$EXPECTED" ]; then
    echo "Error: checksum mismatch" >&2
    echo "  expected: $EXPECTED" >&2
    echo "  got:      $ACTUAL" >&2
    exit 1
fi
echo "Checksum verified."

if [ "$OS" = "windows" ]; then
    if ! command -v unzip > /dev/null; then
        echo "Error: unzip is required for Windows installation" >&2
        exit 1
    fi
    TMP_DIR=$(mktemp -d)
    unzip -q "$TMP" -d "$TMP_DIR"
    PACKAGE_DIR="${TMP_DIR}/cliamp-windows-${ARCH}"
    if [ ! -f "${PACKAGE_DIR}/cliamp.exe" ]; then
        echo "Error: Windows release archive is missing cliamp.exe" >&2
        exit 1
    fi
    chmod +x "${PACKAGE_DIR}/cliamp.exe"
    if [ -w "$INSTALL_DIR" ]; then
        cp "${PACKAGE_DIR}"/* "$INSTALL_DIR/"
    else
        sudo cp "${PACKAGE_DIR}"/* "$INSTALL_DIR/"
    fi
    INSTALLED="${INSTALL_DIR}/cliamp.exe"
else
    chmod +x "$TMP"
    if [ ! -d "$INSTALL_DIR" ]; then
        mkdir -p "$INSTALL_DIR" 2>/dev/null || sudo mkdir -p "$INSTALL_DIR"
    fi
    if [ -w "$INSTALL_DIR" ]; then
        STAGE_TMP=$(mktemp "${INSTALL_DIR}/.cliamp.tmp.XXXXXX")
        cp "$TMP" "$STAGE_TMP"
        chmod 0755 "$STAGE_TMP"
        mv -f "$STAGE_TMP" "${INSTALL_DIR}/cliamp"
        STAGE_TMP=""
    else
        STAGE_TMP=$(sudo mktemp "${INSTALL_DIR}/.cliamp.tmp.XXXXXX")
        sudo cp "$TMP" "$STAGE_TMP"
        sudo chmod 0755 "$STAGE_TMP"
        sudo mv -f "$STAGE_TMP" "${INSTALL_DIR}/cliamp"
        STAGE_TMP=""
    fi
    INSTALLED="${INSTALL_DIR}/cliamp"
fi

echo "Installed cliamp to ${INSTALLED}"
if [ -n "$OTHER" ] && [ "$(real_path "$OTHER")" != "$(real_path "$TARGET")" ]; then
    echo "Another cliamp is at ${OTHER}. The first one in your PATH starts."
    PACKAGE_COMMAND=$(package_command "$OTHER")
    [ -z "$PACKAGE_COMMAND" ] || echo "To upgrade that one, run: ${PACKAGE_COMMAND}"
fi

# Install desktop entry + icon (Linux only).
# Pick user-local share dir for ~/.local/bin installs, /usr/local/share otherwise.
if [ "$OS" = "linux" ]; then
    case "$INSTALL_DIR" in
        "$HOME"/*)
            SHARE_DIR="${XDG_DATA_HOME:-$HOME/.local/share}"
            SUDO=""
            ;;
        *)
            SHARE_DIR="/usr/local/share"
            SUDO="sudo"
            [ -w "$SHARE_DIR" ] && SUDO=""
            ;;
    esac

    APP_DIR="${SHARE_DIR}/applications"
    ICON_DIR="${SHARE_DIR}/icons/hicolor/512x512/apps"

    ICON_TMP=$(mktemp)
    DESKTOP_TMP=$(mktemp)
    ICON_URL="https://raw.githubusercontent.com/${REPO}/HEAD/Cliamp.png"

    GOT_ICON=false
    if command -v curl > /dev/null; then
        curl -fSL -o "$ICON_TMP" "$ICON_URL" 2>/dev/null && GOT_ICON=true
    elif command -v wget > /dev/null; then
        wget -qO "$ICON_TMP" "$ICON_URL" 2>/dev/null && GOT_ICON=true
    fi

    cat > "$DESKTOP_TMP" <<EOF
[Desktop Entry]
Name=cliamp
GenericName=Music Player
Comment=A retro terminal music player inspired by Winamp 2.x
Exec="${INSTALL_DIR}/cliamp" %F
Icon=cliamp
Terminal=true
Type=Application
Categories=Audio;Music;Player;AudioVideo;ConsoleOnly;
Keywords=music;audio;player;terminal;tui;winamp;radio;podcast;
MimeType=audio/mpeg;audio/mp3;audio/flac;audio/ogg;audio/x-vorbis+ogg;audio/opus;audio/x-opus+ogg;audio/wav;audio/x-wav;audio/mp4;audio/x-m4a;audio/aac;audio/x-ms-wma;audio/aiff;audio/x-aiff;audio/webm;audio/x-matroska;application/ogg;audio/x-mpegurl;audio/mpegurl;audio/x-scpls;
StartupNotify=false
EOF

    $SUDO mkdir -p "$APP_DIR" "$ICON_DIR"
    $SUDO install -m 0644 "$DESKTOP_TMP" "${APP_DIR}/cliamp.desktop"
    if [ "$GOT_ICON" = true ]; then
        $SUDO install -m 0644 "$ICON_TMP" "${ICON_DIR}/cliamp.png"
        echo "Installed icon to ${ICON_DIR}/cliamp.png"
    fi
    # URL handler entry: makes cliamp:// links open in cliamp. It is a second
    # file rather than a MimeType line on cliamp.desktop because a handler
    # needs "open %u" in its Exec, and putting that on the launcher entry
    # would break starting the player from an application menu.
    HANDLER_TMP=$(mktemp)
    # xdg-open does not find a program whose path is in quotes. Quote the path
    # only when it holds a character that Exec reserves.
    case "$INSTALL_DIR" in
        *[[:space:]\"\'\\\>\<\~\|\&\;\$\*\?\#\(\)\`]*) HANDLER_EXEC="\"${INSTALL_DIR}/cliamp\"" ;;
        *) HANDLER_EXEC="${INSTALL_DIR}/cliamp" ;;
    esac
    cat > "$HANDLER_TMP" <<EOF
[Desktop Entry]
Type=Application
Name=cliamp (URL handler)
Comment=Open cliamp:// links in cliamp
Exec=${HANDLER_EXEC} open -- %u
Icon=cliamp
Terminal=true
NoDisplay=true
StartupNotify=false
MimeType=x-scheme-handler/cliamp;
Categories=Audio;Music;Player;AudioVideo;
EOF
    $SUDO install -m 0644 "$HANDLER_TMP" "${APP_DIR}/cliamp-url-handler.desktop"

    rm -f "$ICON_TMP" "$DESKTOP_TMP" "$HANDLER_TMP"

    echo "Installed desktop entry to ${APP_DIR}/cliamp.desktop"
    echo "Registered cliamp:// links (remove with: cliamp protocol unregister)"

    if command -v update-desktop-database > /dev/null; then
        $SUDO update-desktop-database "$APP_DIR" 2>/dev/null || true
    fi
    if command -v gtk-update-icon-cache > /dev/null; then
        $SUDO gtk-update-icon-cache -q "${SHARE_DIR}/icons/hicolor" 2>/dev/null || true
    fi
fi

if [ -n "$ADD_TO_PATH" ]; then
    echo "Add ${ADD_TO_PATH} to your PATH to start cliamp by its name."
fi

# A missing library stops the program at its start. Name the packages.
if ! START_ERROR=$("$INSTALLED" --version 2>&1); then
    echo "Error: cliamp is installed, but it does not start:" >&2
    echo "$START_ERROR" >&2
    case "$OS:$START_ERROR" in
        darwin:*"Library not loaded"*)
            echo "Install its libraries: brew install flac libvorbis libogg mpg123" >&2 ;;
        linux:*libasound*)
            echo "Install the ALSA library of your distribution: libasound2, libasound2t64 or alsa-lib" >&2 ;;
    esac
    exit 1
fi
