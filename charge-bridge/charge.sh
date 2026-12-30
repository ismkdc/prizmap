#!/bin/bash
set -eu
export PATH="${PATH:-/usr/bin}:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
HERE="$(cd "$(dirname "$0")" && pwd)"
RUNTIME=/run/charge-bridge
APPS=/usr/tesla/UI/apps
HOOK=$APPS/ChargeBridge/charge-hook.so
UI=/usr/tesla/UI/lib/libQtCarGUI.so.1.0.0
NEEDED="_ZN21ChargerUsabilityModel11requestDataEv _ZN21CachedKnownPlacesList11deserializeERK10QByteArrayRK7QStringb _ZN24LocationSearchController10redoSearchEv _ZN16NavigationWindow28fitLocationsForChargerSearchER7QVectorI18LocationCoordinateES3_"
DATA=/home/tesla/.Tesla/data
FONT=$DATA/fonts/TeslaColorEmoji.ttf
FONTCONF=/home/tesla/.config/fontconfig/conf.d/60-charge-network-logos.conf
MOUNTS=${MOUNTS:-/proc/mounts}
XPIN=${XPIN:-/sys/kernel/security/xpin}

fail() { echo "charge-bridge: $1" >&2; exit 1; }
known() {
  local name
  for name in $NEEDED; do LC_ALL=C grep -qaF "$name" "$UI" || return 1; done
}

trust() {
  local answer code=0
  [ -e "$XPIN/control" ] || return 0
  printf '## XPin Exceptions List\n%s\n' "$1" >"$RUNTIME/list.xpin"
  answer="$(xpin exceptions import "$RUNTIME/list.xpin" 2>&1)" || code=$?
  rm -f "$RUNTIME/list.xpin"
  case "$code $answer" in
  0* | *"already in progress"*) return 0 ;;
  esac
  echo "xpin: $answer" >&2
  [ "$(cat "$XPIN/enforce" 2>/dev/null)" = 0 ]
}

place() {
  cmp -s "$1" "$2" && return
  chpst -u tesla:tesla mkdir -p "$(dirname "$2")"
  rm -f "$2.new"
  cp "$1" "$2.new"
  chown tesla:tesla "$2.new"
  chmod 644 "$2.new"
  mv -f "$2.new" "$2"
}

retire() {
  [ -e "$RUNTIME/$1" ] || return 0
  mkdir -p "$RUNTIME/old"
  mv "$RUNTIME/$1" "$RUNTIME/old/$1.$(stat -c %i "$RUNTIME/$1")"
}

stage() {
  local target="$RUNTIME/$1"
  cmp -s "$HERE/$1" "$target" && return
  mkdir -p "$(dirname "$target")"
  cp "$HERE/$1" "$target.new"
  chmod "$2" "$target.new"
  [ "$2" != 755 ] || retire "$1"
  mv -f "$target.new" "$target"
}

unbind() {
  local path
  [ ! "$RUNTIME/apps/ChargeBridge/charge-hook.so" -ef "$HOOK" ] || umount -l "$APPS"
  grep -oE " $RUNTIME/apps/[^ ]+ " "$MOUNTS" | while read -r path; do umount -l "$path"; done
  ! grep -qF " $RUNTIME/" "$MOUNTS" || fail "$RUNTIME is still mounted, not removed"
}

bind() {
  local path name link="$RUNTIME/apps/ChargeBridge/charge-hook.so"
  mkdir -p "${link%/*}"
  if [ ! "$RUNTIME/charge-hook.so" -ef "$link" ]; then
    [ ! -e "$link" ] || mv "$link" "$link.$(stat -c %i "$link")"
    ln "$RUNTIME/charge-hook.so" "$link"
  fi
  [ ! -e "$HOOK" ] || return 0
  for path in "$APPS"/*; do
    name="$RUNTIME/apps/${path##*/}"
    if [ -L "$path" ]; then cp -a "$path" "$name"; continue; fi
    if [ -d "$path" ]; then mkdir -p "$name"; else : >"$name"; fi
    mount --bind "$path" "$name"
  done
  mount --rbind "$RUNTIME/apps" "$APPS"
}

leader() {
  local pid
  pid="$(cat "$RUNTIME/$1.pid" 2>/dev/null)" && [ -e "/proc/$pid/cmdline" ] || return 1
  tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null | grep -q "charge.sh service $1" && echo "$pid"
}

halt() {
  local name pid
  for name in hook bridge; do
    pid="$(leader "$name")" || continue
    kill -TERM -- "-$pid" 2>/dev/null || true
    for _ in $(seq 20); do kill -0 -- "-$pid" 2>/dev/null || continue 2; sleep 0.5; done
    kill -KILL -- "-$pid" 2>/dev/null || true
  done
}

run() {
  case "$1" in
  bridge) chpst -u tesla:tesla ./charge-bridge -config config.json ;;
  hook) ./charge-inject QtCar "$HOOK" 30 ;;
  esac
}

keep() {
  local line count=0
  while IFS= read -r line; do
    printf '%s\n' "$line" >>"$1"
    count=$((count + 1))
    [ "$count" -lt 2000 ] || { mv -f "$1" "$1.old"; count=0; }
  done
}

service() {
  cd "$RUNTIME"
  mkdir -p "log/$1"
  echo $$ >"$1.pid"
  while :; do
    run "$1" 2>&1 || echo "$1 exited ($?)"
    sleep 1
  done | keep "log/$1/current"
}

start() {
  local file code
  known || fail "this software version is not supported, nothing changed"
  [ -d "$APPS" ] || fail "$APPS is missing, nothing changed"
  halt
  rm -rf "$RUNTIME/log"
  mkdir -p "$RUNTIME"
  chmod 755 "$RUNTIME"
  for file in config.json ocm.json logos.json epdk_seed.json epdk_list.json; do stage "$file" 644; done
  for file in charge-inject charge-bridge; do
    stage "$file" 755
    trust "$RUNTIME/$file" || fail "XPin exception refused for $file, interface untouched"
  done
  code=0; "$RUNTIME/charge-inject" >/dev/null 2>&1 || code=$?
  [ "$code" = 2 ] || fail "charge-inject cannot run ($code), interface untouched"
  "$RUNTIME/charge-bridge" -h >/dev/null 2>&1 || fail "charge-bridge cannot run ($?), interface untouched"
  rm -f "$FONTCONF" "$FONT"
  for file in "$HERE"/charge_logos/*.png; do place "$file" "$DATA/charge_logos/${file##*/}"; done
  stage charge-hook.so 755
  bind
  if ! trust "$HOOK"; then
    unbind
    fail "XPin exception refused for charge-hook.so, interface untouched"
  fi
  for file in bridge hook; do
    setsid bash "$HERE/charge.sh" service "$file" </dev/null >/dev/null 2>&1 &
  done
  echo "charge-bridge: started, stations appear in about a minute"
}

remove() {
  local file
  halt
  unbind
  rm -f "$FONTCONF" "$FONT" "$DATA"/charge_{pins.txt,car.json,car_new.json,stations.json,live.json}
  rm -rf "$DATA/charge-bridge" "$DATA/charge_logos"
  for file in charge-bridge charge-inject charge-hook.so; do retire "$file"; done
  [ ! -d "$RUNTIME/apps/ChargeBridge" ] || mv "$RUNTIME/apps/ChargeBridge" "$RUNTIME/old/ChargeBridge.$$"
  [ ! -d "$RUNTIME" ] || find "$RUNTIME" -mindepth 1 -maxdepth 1 ! -name old -exec rm -rf {} +
  echo "charge-bridge: removed, stations leave the map in about a minute"
}

age() { [ -e "$1" ] && echo "$(($(date +%s) - $(stat -c %Y "$1"))) s old" || echo missing; }

status() {
  local ui
  ui="$(pidof QtCar | cut -d" " -f1 || true)"
  echo "version supported: $(known && echo yes || echo no)"
  echo "xpin enforce: $(cat "$XPIN/enforce" 2>/dev/null || echo unknown)"
  echo "hook file in place: $([ "$RUNTIME/charge-hook.so" -ef "$HOOK" ] && echo yes || echo no)"
  echo "hook in interface: $([ -n "$ui" ] && grep -qF "$HOOK" "/proc/$ui/maps" 2>/dev/null && echo yes || echo no)"
  echo "stations: $(age "$DATA/charge_stations.json")"
  echo "live data: $(age "$DATA/charge_live.json")"
  echo "car location: $(age "$DATA/charge_car.json")"
  echo "bridge service: $(leader bridge || echo stopped)"
  echo "hook service: $(leader hook || echo stopped)"
  tail -n 5 "$RUNTIME"/log/*/current 2>/dev/null || true
  dmesg 2>/dev/null | grep -iE 'xpin|apparmor="DENIED"' | grep -iE 'charge|ptrace' | tail -n 5 || true
}

[ "$(id -u)" = 0 ] || fail "run as root"
case "${1:-}" in
start | status | remove) "$1" ;;
service) service "$2" ;;
*) fail "usage: charge.sh start|status|remove" ;;
esac
