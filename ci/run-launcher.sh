#!/usr/bin/env bash
# Runs the whole chain on a CI machine: server, publish, a launcher that installs and starts the
# sample game, and a second launcher whose folder receives new textures. Checks that the game shows
# them. Needs Go and the unpacked pkg/ folder from the release. usage: ci/run-launcher.sh win|mac
set -u
OS=$1
R=$PWD/pkg
OUT=$PWD/out/launcher
W=$PWD/launcher-test
rm -rf "$W"; mkdir -p "$OUT" "$W/A" "$W/B" "$W/bin"
native() { if [ "$OS" = win ]; then cygpath -w "$1"; else echo "$1"; fi; }
go build -o "$W/bin/" ./cmd/... || exit 1
if [ "$OS" = win ]; then PLATFORM=windows; EXE=sample.exe; X=.exe; else PLATFORM=macos; EXE=sample.app; X=; fi
URL=http://127.0.0.1:9021

"$W/bin/liveassets-server$X" serve -data "$(native "$W/data")" -listen 127.0.0.1:9021 > "$OUT/server.log" 2>&1 &
srv=$!
for _ in $(seq 50); do [ -f "$W/data/tokens.local.json" ] && break; sleep 0.1; done
TEAM=$(sed -n 's/.*"team": "\(.*\)".*/\1/p' "$W/data/tokens.local.json")
PUB=$(sed -n 's/.*"publish": "\(.*\)".*/\1/p' "$W/data/tokens.local.json")
for n in A B; do echo "{\"server\":\"$URL\",\"token\":\"$TEAM\",\"name\":\"$n\"}" > "$W/$n/liveassets.local.json"; done
"$W/bin/liveassets-server$X" publish -server $URL -token "$PUB" -platform $PLATFORM -exe $EXE -version ci1 "$(native "$R/sample")" || exit 1

sleep 300 | "$W/bin/liveassets-launcher$X" -root "$(native "$W/A")" -- -screen-fullscreen 0 -screen-width 1280 \
  -screen-height 480 -shots "$(native "$OUT/shots")" -logFile "$(native "$OUT/player.log")" > "$OUT/launcher-A.log" 2>&1 &
a=$!
"$W/bin/liveassets-launcher$X" -root "$(native "$W/B")" -no-game > "$OUT/launcher-B.log" 2>&1 &
b=$!
for _ in $(seq 240); do [ -f "$OUT/shots/shot0.done" ] && break; sleep 0.33; done
cp -r "$R"/v2/. "$W/B/LiveAssets/" && echo "copied v2 into B's shared folder"
for _ in $(seq 80); do grep -q "game has closed" "$OUT/launcher-A.log" && break; sleep 0.5; done
kill $a $b $srv 2>/dev/null
cat "$OUT/launcher-A.log"
grep -a -E '\[LiveAssets\]|Exception' "$OUT/player.log" | awk '!s[$0]++'
n=$(grep -a -c '\[LiveAssets\] updated' "$OUT/player.log")
files=$(find "$W/A/LiveAssets" -type f | wc -l | tr -d ' ')
echo "updates: $n, files received by A: $files"
[ "$n" = 6 ] && [ "$files" = 7 ] && [ -f "$OUT/shots/shot1.done" ]
