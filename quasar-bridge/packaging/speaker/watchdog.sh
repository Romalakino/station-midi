#!/bin/sh
# Lightweight supervisor for Quasar Bridge. Started by control.sh start and
# stopped by control.sh stop so an explicit stop is never undone.
set -u
umask 077
package=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
state=${QUASAR_DATA_DIR:-/data/opt/quasar-bridge}
log=$state/watchdog.log

logline() {
    printf '%s %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || date)" "$*" >> "$log"
}

trim_log() {
    f=$1
    max=$2
    lines=$3
    [ -f "$f" ] || return 0
    size=$(wc -c < "$f" 2>/dev/null || echo 0)
    case "$size" in ''|*[!0-9]*) return 0 ;; esac
    [ "$size" -gt "$max" ] || return 0
    tmp="/tmp/$(basename "$f").trim.$$"
    tail -n "$lines" "$f" > "$tmp" 2>/dev/null || { rm -f "$tmp"; return 0; }
    cat "$tmp" > "$f" 2>/dev/null || true
    rm -f "$tmp"
}

fail=0
window_start=$(date +%s 2>/dev/null || echo 0)
restarts=0
last_restart=0
logline "watchdog started pid=$$"

while :; do
    sleep 15
    now=$(date +%s 2>/dev/null || echo 0)
    if sh "$package/control.sh" status >/dev/null 2>&1; then
        fail=0
    else
        fail=$((fail + 1))
    fi
    if [ "$fail" -ge 2 ] && [ $((now - last_restart)) -ge 30 ]; then
        if [ $((now - window_start)) -ge 600 ]; then
            window_start=$now
            restarts=0
        fi
        if [ "$restarts" -lt 5 ]; then
            restarts=$((restarts + 1))
            last_restart=$now
            logline "bridge unhealthy; starting (attempt $restarts/5)"
            QUASAR_KEEP_WATCHDOG=1 sh "$package/control.sh" start >> "$log" 2>&1 \
                || logline "start attempt failed"
        else
            last_restart=$now
            logline "restart limit reached (5 per 10 min); waiting"
        fi
        fail=0
    fi
    trim_log "$state/service.log" 2097152 2000
    trim_log "$log" 262144 500
    if [ -x "$package/backup.sh" ]; then
        sh "$package/backup.sh" --if-due >> "$log" 2>&1 || true
    fi
done
