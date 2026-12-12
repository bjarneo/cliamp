#!/bin/sh
set -eu
: "${CLIAMP_SANDBOX:?Set CLIAMP_SANDBOX to a private temporary directory}"
export HOME="$CLIAMP_SANDBOX"
export CLIAMP_CONFIG_DIR="$HOME/config/cliamp"
export XDG_CONFIG_HOME="$HOME/config" XDG_DATA_HOME="$HOME/data"
export XDG_STATE_HOME="$HOME/state" XDG_CACHE_HOME="$HOME/cache"
export XDG_CONFIG_DIRS="$HOME/etc" XDG_DATA_DIRS="$HOME/share"
export XDG_RUNTIME_DIR="$HOME/run"
umask 077
mkdir -p "$XDG_RUNTIME_DIR"
exec cliamp "$@"
