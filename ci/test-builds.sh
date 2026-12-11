#!/usr/bin/env bash
# Builds the sample game for Windows and macOS on this machine, uploads the players to the repo's
# "test-builds" release, runs them on GitHub's Windows and macOS machines, and downloads the results.
# Unity is needed locally (the hosted machines have no Unity licence); they only run the players.
set -euo pipefail
cd "$(dirname "$0")/.."
UNITY=${UNITY:-$HOME/Unity/Hub/Editor/6000.3.30f1/Editor/Unity}
P=sample-project
rm -rf ci/stage ci/results; mkdir -p ci/stage
for os in win mac; do
  dir=$([ $os = win ] && echo Win || echo Mac)
  target=$([ $os = win ] && echo StandaloneWindows64 || echo StandaloneOSX)
  SAMPLE_TARGET=$os "$UNITY" -batchmode -nographics -projectPath $P -buildTarget $target \
    -executeMethod SampleSetup.Build -logFile $P/build-$os.log
  mkdir -p ci/stage/$os/pkg
  cp -a $P/Build/$dir ci/stage/$os/pkg/sample
  cp -a $P/TestInputs/v2 ci/stage/$os/pkg/v2
  find ci/stage/$os \( -name '*DoNotShip*' -o -name '*.pdb' -o -name '*.dSYM' \) -prune -exec rm -rf {} +
  (cd ci/stage/$os && zip -qry ../sample-$os.zip pkg)
done
gh release view test-builds >/dev/null 2>&1 || gh release create test-builds --title "Test builds" \
  --notes "Prebuilt sample players used by the cross-platform test workflow. Replaced on every test run." --prerelease
gh release upload test-builds ci/stage/sample-win.zip ci/stage/sample-mac.zip --clobber
gh workflow run cross-platform.yml
sleep 8
id=$(gh run list --workflow cross-platform.yml -L 1 --json databaseId -q '.[0].databaseId')
gh run watch "$id" --interval 15 >/dev/null 2>&1 || true
gh run view "$id" --json jobs -q '.jobs[] | "\(.name): \(.conclusion)"'
gh run download "$id" -D ci/results
echo "logs and screenshots: ci/results/"
