#!/bin/sh
set -e
umask 077

cd /data/opt/soloist || true
# Sanitize PATH and library environment so Entware (/opt) or custom LD_LIBRARY_PATH
# cannot conflict with system tools or soloist bundled glibc
export PATH="/bin:/usr/bin:/sbin:/usr/sbin:$PATH"
unset LD_LIBRARY_PATH LD_PRELOAD

mkdir -p /data/opt/soloist/data /tmp/soloist_cache/cache /tmp/soloist_cache/Storage /data/opt/soloist/data/cache /data/opt/soloist/scripts
if [ ! -L /data/opt/soloist/data/cache/Storage ]; then
    rm -rf /data/opt/soloist/data/cache/Storage 2>/dev/null || true
    ln -sfn /tmp/soloist_cache/Storage /data/opt/soloist/data/cache/Storage 2>/dev/null || true
fi
/data/opt/soloist/stop.sh >/dev/null 2>&1 || true

for _log in /tmp/soloist.log /tmp/soloist-bridge.log /tmp/soloist-search.log /tmp/soloist-network.log; do
    [ -f "$_log" ] || continue
    chmod 600 "$_log" 2>/dev/null || true
    if [ "$(wc -c < "$_log" 2>/dev/null || echo 0)" -gt 262144 ]; then
        tail -n 500 "$_log" > "$_log.tmp" 2>/dev/null && cat "$_log.tmp" > "$_log" 2>/dev/null && rm -f "$_log.tmp" || true
    fi
done

# 0. Enable zram compressed swap (64MB) if available and inactive to prevent OOM
if [ -e /dev/zram0 ] && [ "$(cat /sys/block/zram0/disksize 2>/dev/null)" = "0" ]; then
    echo 67108864 > /sys/block/zram0/disksize 2>/dev/null || true
    mkswap /dev/zram0 >/dev/null 2>&1 || true
    swapon /dev/zram0 >/dev/null 2>&1 || true
    sysctl -w vm.swappiness=20 >/dev/null 2>&1 || true
    sysctl -w vm.vfs_cache_pressure=150 >/dev/null 2>&1 || true
fi

for i in $(seq 1 45); do
    if ip -4 addr show wlan0 2>/dev/null | grep -q "inet "; then
        if ping -c 1 -W 1 1.1.1.1 >/dev/null 2>&1 || ping -c 1 -W 1 8.8.8.8 >/dev/null 2>&1; then
            break
        fi
    fi
    sleep 1
done
sleep 2

_clk_elapsed=0
while [ "$(date +%Y 2>/dev/null || echo 1970)" -lt 2025 ] && [ "$_clk_elapsed" -lt 180 ]; do
    sleep 2
    _clk_elapsed=$((_clk_elapsed + 2))
done

CARD_NAME=$(awk -F'[][]' '/\[/{gsub(/[[:space:]]/, "", $2); if ($2 != "") {print $2; exit}}' /proc/asound/cards 2>/dev/null || true)
[ -n "$CARD_NAME" ] || CARD_NAME="default"
case "yandex,cucumber-dvt2 yandex,cucumber amlogic, a5 " in
    *plum*)
        _plum_alsa="${SOLOIST_PLUM_ALSA_CONF:-/tmp/soloist_cache/alsa-plum.conf}"
        mkdir -p "$(dirname "$_plum_alsa")" 2>/dev/null || true
        if cat << PLUM_ALSA_EOF > "$_plum_alsa" 2>/dev/null
</usr/share/alsa/alsa.conf>

pcm.soloist48 {
    type plug
    slave {
        pcm "sysdefault:CARD=$CARD_NAME"
        rate 48000
        format S16_LE
        channels 2
    }
}
PLUM_ALSA_EOF
        then
            export APULSE_PLAYBACK_DEVICE="soloist48"
            export ALSA_CONFIG_PATH="$_plum_alsa"
        else
            export APULSE_PLAYBACK_DEVICE="sysdefault:CARD=$CARD_NAME"
        fi
        export APULSE_EXTERNAL_VOLUME=0
        ;;
    *)
        export APULSE_PLAYBACK_DEVICE="plug:default"
        export APULSE_EXTERNAL_VOLUME=1
        ;;
esac
export APULSE_DIAG=0
export APULSE_YIELD_PATH=/tmp/soloist.yield
export ALSA_PLUGIN_DIR=/data/opt/soloist/lib64/alsa-lib
export CURL_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt
export SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
export MALLOC_ARENA_MAX=1
export MALLOC_TRIM_THRESHOLD_=131072
export MALLOC_MMAP_THRESHOLD_=131072

# Sync initial Soloist volume with current speaker/Alice ALSA Master level
INIT_VOL=$(amixer get Master 2>/dev/null | awk -F'[][]' '/%/ { gsub(/%/, "", $2); print $2; exit }' || true)
if [ -z "$INIT_VOL" ]; then
    INIT_VOL=$(amixer get 'Master Playback Volume' 2>/dev/null | awk -F'[][]' '/%/ { gsub(/%/, "", $2); print $2; exit }' || true)
fi
case "$INIT_VOL" in ''|*[!0-9]*) INIT_VOL=20 ;; esac
[ "$INIT_VOL" -le 100 ] || INIT_VOL=100

API_KEY="${SPOTIFY_API_KEY:-spak_your_api_key_here}"

DUCK_PRELOAD=""
[ -f "/data/opt/soloist/lib64/libsoloist_duck.so" ] && DUCK_PRELOAD="/data/opt/soloist/lib64/libsoloist_duck.so"
LD_LIBRARY_PATH="/data/opt/soloist/lib64" \
LD_PRELOAD="$DUCK_PRELOAD" \
nohup /data/opt/soloist/bin/soloist \
    -n "Yandex Station Midi" \
    -k "$API_KEY" \
    -D /data/opt/soloist/data \
    -C /tmp/soloist_cache \
    -w 127.0.0.1:9090 \
    --initial-volume "$INIT_VOL" >> /tmp/soloist.log 2>&1 &

echo $! > /data/opt/soloist/data/soloist.pid
echo "Spotify Soloist (arm64) started, PID=$(cat /data/opt/soloist/data/soloist.pid)"

sleep 1

if [ -x /data/opt/soloist/bin/soloist-bridge ]; then
    /sbin/start-stop-daemon -S -b -m -p /data/opt/soloist/data/bridge.pid -a /bin/sh -- -c "exec /data/opt/soloist/bin/soloist-bridge >> /tmp/soloist-bridge.log 2>&1" || /usr/bin/setsid /data/opt/soloist/bin/soloist-bridge >> /tmp/soloist-bridge.log 2>&1 < /dev/null &
    echo "Soloist Bridge (Fast Control + Full Search) started, PID=$(cat /data/opt/soloist/data/bridge.pid 2>/dev/null)"
fi

# Activation & RAM cache guard
/bin/sh /data/opt/soloist/scripts/soloist-ram-guard.sh /data/opt/soloist &
echo $! > /data/opt/soloist/data/ram_guard.pid
