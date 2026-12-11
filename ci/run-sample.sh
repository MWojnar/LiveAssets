#!/usr/bin/env bash
# Runs the prebuilt sample game on a CI machine and checks that all six textures update live.
# Uses the default live folder beside the player. usage: ci/run-sample.sh win|mac
set -u
OS=$1
R=$PWD/pkg
OUT=$PWD/out
mkdir -p "$OUT"
native() { if [ "$OS" = win ]; then cygpath -w "$1"; else echo "$1"; fi; }
if [ "$OS" = win ]; then EXE="$R/sample/sample.exe"; else EXE=$(ls "$R"/sample/sample.app/Contents/MacOS/* | head -1); chmod +x "$EXE"; fi
LIVE="$R/sample/LiveAssets"
mkdir -p "$LIVE/Art/Props"
cp "$R/v2/Art/Props/crate.jpg" "$LIVE/Art/Props/"          # already changed before the game starts
"$EXE" -screen-fullscreen 0 -screen-width 1280 -screen-height 480 -shots "$(native "$OUT/shots")" -logFile "$(native "$OUT/player.log")" &
pid=$!
for _ in $(seq 180); do [ -f "$OUT/shots/shot0.done" ] && break; kill -0 $pid 2>/dev/null || break; sleep 0.33; done
cp -r "$R"/v2/. "$LIVE/" && echo "copied v2 over the live folder"
for _ in $(seq 60); do kill -0 $pid 2>/dev/null || break; sleep 0.5; done
kill -9 $pid 2>/dev/null
grep -a -E '\[LiveAssets\]|Exception' "$OUT/player.log" | awk '!s[$0]++'
n=$(grep -a -c '\[LiveAssets\] updated' "$OUT/player.log")
echo "updates: $n"
[ "$n" = 6 ] && [ -f "$OUT/shots/shot1.done" ]
