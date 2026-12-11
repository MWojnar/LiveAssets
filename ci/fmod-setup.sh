#!/usr/bin/env bash
# One-time setup for the FMOD test project. FMOD's files are not in this repo (download them from
# fmod.com, signed in): FMOD Studio for Linux (.deb) and the FMOD for Unity package (.tgz).
# Unpacks both into fmod-local/ (git-ignored, nothing is installed system-wide), builds the example
# project's banks, and builds a second SFX bank whose "UI/Okay" sound is a 1 kHz tone, as test input.
# usage: ci/fmod-setup.sh <fmodstudio-installer.deb> <fmod-for-unity.tgz>
set -euo pipefail
deb=$(realpath "$1"); tgz=$(realpath "$2")
cd "$(dirname "$0")/.."
rm -rf fmod-local; mkdir -p fmod-local/studio fmod-local/tmp
tar -xzf "$tgz" -C fmod-local/tmp && mv fmod-local/tmp/package fmod-local/unity-package
chmod -R u+w fmod-local/unity-package            # the archive unpacks read-only, which breaks Unity's importer
(cd fmod-local/tmp && ar x "$deb" && tar -xf data.tar.* -C ../studio)
rm -rf fmod-local/tmp
CL=fmod-local/studio/opt/fmodstudio/fmodstudiocl
$CL -unpack fmod-local/examples-unpacked fmod-local/studio/opt/fmodstudio/examples/Examples.fspackage >/dev/null
mv fmod-local/examples-unpacked/Examples fmod-local/examples && rmdir fmod-local/examples-unpacked
E=fmod-local/examples
$CL -build -platforms Desktop $E/Examples.fspro | tail -1
cp -r $E/Build/Desktop fmod-local/banks-v1
cp $E/Assets/UI/ui_okay.ogg fmod-local/ui_okay.orig.ogg
ffmpeg -v error -y -f lavfi -i "sine=frequency=1000:duration=3" -c:a libvorbis $E/Assets/UI/ui_okay.ogg
$CL -build -platforms Desktop $E/Examples.fspro | tail -1
mkdir -p fmod-local/banks-v2 && cp $E/Build/Desktop/SFX.bank fmod-local/banks-v2/
cp fmod-local/ui_okay.orig.ogg $E/Assets/UI/ui_okay.ogg
rm -rf $E/Build/Desktop && cp -r fmod-local/banks-v1 $E/Build/Desktop   # the project the game imports from is back at v1
cmp -s fmod-local/banks-v1/SFX.bank fmod-local/banks-v2/SFX.bank && { echo "v2 bank is identical to v1"; exit 1; }
echo "FMOD test files ready in fmod-local/"
