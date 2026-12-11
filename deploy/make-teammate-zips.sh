#!/usr/bin/env bash
# Builds the zips handed to teammates: one per operating system, each holding the launcher
# (named Play) with its settings file and a short README. Reads the server address and team
# token from server.local.json ({"server": "...", "team": "..."}) in the repo root.
#
#   deploy/make-teammate-zips.sh FOLDER_NAME        e.g. MyGame  ->  dist/MyGame-windows.zip ...
#
# The zips contain the team token: hand them to teammates directly, do not post them publicly.
set -euo pipefail
cd "$(dirname "$0")/.."
NAME=${1:?folder name, e.g. MyGame}
read -r SERVER TEAM < <(python3 -c "import json;c=json.load(open('server.local.json'));print(c['server'],c['team'])")
rm -rf dist/stage; mkdir -p dist/stage
for t in windows/amd64/windows/.exe darwin/arm64/mac-apple-silicon/ darwin/amd64/mac-intel/ linux/amd64/linux/; do
  IFS=/ read -r os arch label ext <<< "$t"
  d=dist/stage/$label/$NAME; mkdir -p "$d"
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$d/Play$ext" ./cmd/liveassets-launcher
  printf '{"server": "%s", "token": "%s"}\n' "$SERVER" "$TEAM" > "$d/liveassets.local.json"
  case $os in
    windows) first='Double-click Play.exe. The first time, Windows may show "Windows protected your PC":
click "More info", then "Run anyway".' ;;
    darwin) first='Double-click Play. The first time, macOS refuses because it does not know the developer:
open System Settings > Privacy & Security, scroll down, click "Open Anyway" next to Play,
then start it again. (On older macOS: right-click Play, choose Open, then Open.)' ;;
    *) first='Run ./Play from a terminal, or double-click it if your file manager runs programs.' ;;
  esac
  cat > "$d/README.txt" <<TXT
$NAME

Keep this folder somewhere permanent (not Downloads), then:

$first

A text window opens, downloads the current build of the game and starts it.

SHARING FILES
Next to Play there is now a folder called LiveAssets. It mirrors the game project's
Assets folder. Save a file there (same sub-folder and file name as the one it replaces)
and everyone's running game shows it about a second later. Files other people save
appear in your folder and your game by themselves.

The small square in the game's bottom-left corner:
  green   everything is shared
  yellow  files are on their way
  orange  no connection; your changes are sent when it is back
  red     the text window was closed; nothing is being shared

Leave the text window open while you work, also when the game is closed.
When it says a new build is available: close the game and press Enter in that window.
TXT
  [ "$os" = windows ] && sed -i 's/$/\r/' "$d/README.txt"
  (cd "dist/stage/$label" && zip -qr "../../$NAME-$label.zip" "$NAME")
done
rm -rf dist/stage
ls -la dist/*.zip
