# CLAUDE.md — LiveAssets

Read `README.md` (what it is, how the package is used) and `NOTES.md` (decisions, findings, what is not
done) first. This file is what a new session needs beyond those.

## Purpose and deadline

Tooling for the user's team at **Global Game Jam, late January 2027** (Unity + FMOD, a slightly larger group
than usual with some people he hasn't worked with; any desktop OS). Most teammates won't use git. The goal:
everyone runs a self-updating debug build and shares one auto-syncing asset folder; saving a file shows up
in everyone's running game in about a second. The teammate experience (one download, no setup, instant
feedback) matters more than internal elegance. It should stay reusable for later game projects and must not
depend on a template project.

## Standing decisions (the user's)

- Assets flow to everyone automatically. **Builds are published deliberately** by the user; no auto-build bot.
- Own small launcher per teammate (build updater + folder sync over HTTPS + start game). No accounts, no
  Tailscale for teammates. Must tolerate the server being unreachable.
- Server may live on his home server behind the existing Cloudflare hostname, but must be movable.
- **This repo is public (MIT).** The server address, tokens and anything about his network go only in
  git-ignored `*.local.json` / `.env` files. Never commit hostnames, IPs, paths under `/home/…`, or his email.
  Commits use the GitHub no-reply identity already set in this repo's git config.
- FMOD's files (Studio, the Unity integration, example banks) are **not redistributable here**: they live in
  git-ignored `fmod-local/`. Don't upload FMOD players or banks to this public repo's releases or CI.
- One repo for package, launcher and server for now.

## Layout

| Path | What |
|---|---|
| `package/` | Unity package. `Runtime/` core watcher + texture patching, `Runtime/Fmod/` optional bank replacement (compiles only when FMOD for Unity is present), `Editor/` build step. |
| `sample-project/` | Generated texture test game. Committed. |
| `fmod-sample-project/` | Generated FMOD test game. Only its scripts and manifest are committed. |
| `cmd/`, `internal/` | Go: `liveassets-server` (`serve`, `publish`) and `liveassets-launcher`. `internal/proto` shared types and path rules, `internal/server`, `internal/client` (sync engine `sync.go`, build install `build.go`). Standard library only. |
| `deploy/` | `install-instance.sh` (one server instance as a systemd user service) and `README.md`, the per-project setup guide. |
| `ci/` | `test-builds.sh` (texture sample on hosted Windows/macOS), `run-sample.sh` (runs on the hosted machine), `fmod-setup.sh` (unpacks FMOD into `fmod-local/`). |
| `fmod-local/` | Git-ignored FMOD downloads and test banks. Recreate with `ci/fmod-setup.sh <studio.deb> <unity.tgz>`; the user downloaded both to `~/Downloads` (fmod.com needs his login). |

## Working on this machine

- Unity `6000.3.30f1` at `~/Unity/Hub/Editor/6000.3.30f1/Editor/Unity`, with Windows and macOS (Mono) build
  support. The licence works in batch mode. Pattern:
  `Unity -batchmode -nographics -projectPath <proj> -buildTarget StandaloneLinux64 -executeMethod <Class.Method> -logFile <log>`
  (add `-quit` for methods that don't exit themselves). First import of a project takes a few minutes; wrap
  in `timeout`.
- Texture sample: `SampleSetup.Create` then `SampleSetup.Build`; env `SAMPLE_TARGET=win|mac`,
  `SAMPLE_RELEASE=1`. Player takes `-shots <dir>` (screenshots at 2 s and 6 s, then quits). Test inputs in
  `sample-project/TestInputs/v2`.
- FMOD sample: `FmodSampleSetup.Create` then `FmodSampleSetup.Build`. Player takes `-quitafter <s>`; its
  `[probe]` log lines say how sharply 1 kHz stands out (about ×400 once `fmod-local/banks-v2/SFX.bank` is in
  `LiveAssets/FMOD/Desktop/`, under ×30 before).
- Windows/macOS: no such machines here. `ci/test-builds.sh` builds locally and runs the players on GitHub's
  hosted runners (free for this public repo). The user approved using them. FMOD is only verified on Linux
  in package form (an earlier throwaway test of the raw technique passed on all three).
- Running a player opens a small window on the user's desktop and FMOD tests make quiet sound; keep runs short.
- Verify by running the built player and reading its log and screenshots, not by reasoning about the code.

- Go is installed from Fedora (`golang`). `go vet ./... && go build -o <scratch>/bin/ ./cmd/...`; never build
  binaries into the repo. To test: a server on a spare local port with a scratch data folder, two launcher
  roots (`-root A`, `-root B -no-game`), and `sample-project/Build/Linux` published as the build.

- **Deployment is per project** (user, 2026-12-11): every collaborative game project gets its own server
  instance, hostname and tokens, set up at the project's start by following `deploy/README.md`. Where the
  current instances run, their hostnames and the steps specific to his server are in git-ignored
  `DEPLOY.local.md`; the current instance's address and tokens are in git-ignored `server.local.json`
  (`server`, `team`, `publish`). Never print the tokens or copy either file's contents into committed files.

## Gotchas already paid for

- Unity ignores folders whose names start with a dot; a `file:` package path through one hangs the package
  manager for minutes. That is why it is `fmod-local/`, not `.fmod/`.
- Package files need their `.meta` files committed (a git-URL package is read-only for Unity). After adding
  a file under `package/`, open any project that uses it once so Unity writes the meta, then commit both.
- The FMOD tarball unpacks read-only; `fmod-setup.sh` fixes that. On a Linux editor FMOD's native library
  only reaches the player if the build script enables it explicitly (see `FmodSampleSetup.Build`).
- In shell wait loops, don't use `pgrep -f <name>` (and never `pkill -f`): it matches the shell running it. Use `$!` and `kill -0`.
- Don't background a `setup && launch` chain as one unit; prepare the live folder first, then launch.
- FMOD's FFT returns as many bins as the window size, so one bin is `sampleRate / length` Hz.
- Hosted Windows runners have no `unzip` (use `7z`), no GPU and no sound device.

## Where it came from

Graduated 2026-12-10 from the one-off `~/oneoffs/UnityIndieWorkflow`, which still holds the throwaway
experiments (`spike-*`). Nothing here depends on that folder. The project is listed in `~/repos/CLAUDE.md`;
update its row when the state changes materially (launcher or server started, first real use).
