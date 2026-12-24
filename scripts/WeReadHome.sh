#!/bin/sh
# Name: WeRead Home
# Author: inkapps
# DontUseFBInk

set -u

APP_DIR=/mnt/us/inkapps
BIN_SRC="$APP_DIR/bin/wereadhome"
DATA_DIR="$APP_DIR/wereadhome"
BIN_RUN=/tmp/inkapps-wereadhome
LOCK_DIR=/tmp/inkapps-wereadhome.lock
LOG_FILE="$DATA_DIR/run.log"

mkdir -p "$DATA_DIR" 2>/dev/null || true

# Single-instance guard for interactive UI
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
    _old=$(cat "$LOCK_DIR/pid" 2>/dev/null || true)
    if [ -z "$_old" ]; then
        sleep 1
        _old=$(cat "$LOCK_DIR/pid" 2>/dev/null || true)
    fi
    if [ -n "$_old" ] && kill -0 "$_old" 2>/dev/null; then
        exit 0
    fi
    rm -rf "$LOCK_DIR"
    mkdir "$LOCK_DIR" 2>/dev/null || exit 0
fi
echo $$ > "$LOCK_DIR/pid"

CLEANED=0
prune_unused_tmp_bins() {
    _skip="${1:-}"
    for _b in /tmp/inkapps-bookofanswers /tmp/inkapps-localss /tmp/inkapps-danxiangli /tmp/inkapps-onepage /tmp/inkapps-artistwallpaper /tmp/inkapps-wifitransfer /tmp/inkapps-inkclock /tmp/inkapps-inkweb /tmp/inkapps-xiaoliuren /tmp/inkapps-wereadhome /tmp/inkapps-*.tmp; do
        [ -f "$_b" ] || continue
        [ -n "$_skip" ] && [ "$_b" = "$_skip" ] && continue
        _inuse=0
        for _p in /proc/[0-9]*/exe; do
            _t=$(readlink "$_p" 2>/dev/null || true)
            if [ "$_t" = "$_b" ]; then
                _inuse=1
                break
            fi
        done
        [ "$_inuse" = "0" ] && rm -f "$_b" 2>/dev/null || true
    done
}

cleanup() {
    [ "$CLEANED" = "1" ] && return
    CLEANED=1
    prune_unused_tmp_bins ""
    rm -rf "$LOCK_DIR" 2>/dev/null || true
    if command -v xrefresh >/dev/null 2>&1; then
        DISPLAY=:0 xrefresh 2>/dev/null || true
    elif [ -x /usr/bin/xrefresh ]; then
        DISPLAY=:0 /usr/bin/xrefresh 2>/dev/null || true
    fi
    if command -v eips >/dev/null 2>&1; then
        eips "" 2>/dev/null || true
    fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ ! -f "$BIN_SRC" ]; then
    echo "missing binary: $BIN_SRC" > "$LOG_FILE" 2>&1
    exit 1
fi

# /mnt/us is mounted noexec on Kindle; reclaim unused /tmp binaries before staging
prune_unused_tmp_bins "$BIN_RUN"

if [ ! -x "$BIN_RUN" ] || ! cmp -s "$BIN_SRC" "$BIN_RUN" 2>/dev/null; then
    rm -f "$BIN_RUN" "$BIN_RUN.tmp" 2>/dev/null || true
    if ! (cp -f "$BIN_SRC" "$BIN_RUN.tmp" && chmod 755 "$BIN_RUN.tmp" && mv -f "$BIN_RUN.tmp" "$BIN_RUN") 2>"$LOG_FILE"; then
        rm -f "$BIN_RUN.tmp"
        echo "failed to stage binary to $BIN_RUN" >> "$LOG_FILE" 2>&1
        exit 1
    fi
fi

export GOGC=50 GOMEMLIMIT=64MiB
"$BIN_RUN" -data-dir "$DATA_DIR" > "$LOG_FILE" 2>&1
