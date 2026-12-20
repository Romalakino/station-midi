#!/bin/sh
# Back up device configs and secrets under /data/opt/backups with 600/700 perms.
# Run with --if-due from the watchdog for a daily copy; keep the newest N.
set -eu
umask 077
dest=${QUASAR_BACKUP_DIR:-/data/opt/backups}
keep=${QUASAR_BACKUP_KEEP:-5}

if [ "${1:-}" = "--if-due" ] && [ -f "$dest/.last" ]; then
    last=$(cat "$dest/.last" 2>/dev/null || echo 0)
    now=$(date +%s 2>/dev/null || echo 0)
    case "$last" in ''|*[!0-9]*) last=0 ;; esac
    if [ "$now" -gt 0 ] && [ "$last" -gt 0 ] && [ $((now - last)) -lt 86400 ]; then
        exit 0
    fi
fi

mkdir -p "$dest"
chmod 700 "$dest" 2>/dev/null || true
ts=$(date +%Y%m%d-%H%M%S 2>/dev/null || echo unknown)
[ -n "$ts" ] || ts=unknown
target="$dest/$ts"
n=1
while [ -e "$target" ]; do
    target="$dest/$ts-$n"
    n=$((n + 1))
done
mkdir "$target"
chmod 700 "$target"

copy_file() {
    src=$1
    rel=$2
    [ -f "$src" ] || return 0
    out="$target/$rel"
    mkdir -p "$(dirname "$out")"
    cp -p "$src" "$out" 2>/dev/null || return 0
    chmod 600 "$out" 2>/dev/null || true
}

copy_file /data/opt/quasar-bridge/config.json quasar-bridge/config.json
copy_file /data/opt/quasar-bridge/runtime.env quasar-bridge/runtime.env
copy_file /data/opt/quasar-bridge/endpoint-backup.json quasar-bridge/endpoint-backup.json
copy_file /data/opt/soloist/spotify_api.conf soloist/spotify_api.conf
copy_file /data/opt/soloist/spotify_oauth.conf soloist/spotify_oauth.conf
copy_file /data/opt/soloist/spotify-network.conf soloist/spotify-network.conf
copy_file /data/opt/soloist/data/favorites.uri soloist/favorites.uri
copy_file /etc/asound.conf asound.conf
copy_file /etc/init.d/S96quasar-bridge S96quasar-bridge
copy_file /etc/init.d/S99spotify-connect S99spotify-connect
copy_file /etc/hosts hosts
copy_file /system/vendor/quasar/quasar.cfg quasar.cfg

chmod 700 "$target/quasar-bridge" "$target/soloist" 2>/dev/null || true
date +%s > "$dest/.last" 2>/dev/null || true
chmod 600 "$dest/.last" 2>/dev/null || true

count=0
for d in $(ls -1dt "$dest"/*/ 2>/dev/null); do
    count=$((count + 1))
    if [ "$count" -gt "$keep" ]; then
        rm -rf "$d"
    fi
done
echo "Backup: $target"
