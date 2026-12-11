# Development notes

Started 2026-12-10 as a one-off experiment, aimed at Global Game Jam 2027 (Unity + FMOD, a small team
where most people do not use git). Moved into this repo the same day.

## Decisions

- Two loops (see README): fast runtime patching, slow import-commit-publish.
- Assets reach everyone automatically; builds are published deliberately by the programmer.
- One small launcher per teammate (updates the build, syncs the folder over HTTPS, starts the game). No
  accounts, no VPN. It must keep working offline and catch up later.
- The server is a single movable program with a data folder, reached by a hostname, so it can be moved to
  another machine if the first one goes down. Its address is a local, git-ignored setting.
- The Unity package only watches a folder; it does not know how the folder is synced.
- No template project: the package must work when added to any project.
- Any desktop OS for teammates.
- One repo for package, launcher and server while they share formats; split later if useful.

## Findings from the first experiments

Textures:
- `Texture2D.LoadImage` on the texture the build already loaded works for uncompressed and compressed
  textures, with or without mipmaps, non-readable, including a size change. Renderers need no changes.
- Copying into a compressed sprite-atlas page fails, hence atlas packing is off in development builds.

FMOD (2.04; first tested outside the package, then built into `package/Runtime/Fmod`):
- A running game can unload a bank and load a newer file of the same bank; the same event path then plays
  the new sound. Load with `loadBankMemory` so the file on disk is never held open.
- An event keeps its authored timeline length when only the audio file behind it changes.
- `fmodstudiocl -build project.fspro` builds banks without a window.
- The FMOD for Unity tarball unpacks with read-only files (`chmod -R u+w`).
- On a Linux editor in batch mode, FMOD's native library was not copied into the player until the build
  script set `SetCompatibleWithPlatform(target, true)` and `SetPlatformData(target, "CPU", "x86_64")` on
  it. Not checked whether FMOD's own build step would have managed on Windows or macOS.
- Banks loaded by FMOD's own `RuntimeManager` are replaced by swapping the handle in its private
  `loadedBanks` table through reflection, so its unload and reference counting keep working. Emitters call
  `Lookup()` again by themselves when their event description has become invalid.
- FMOD's example banks and libraries are kept out of this public repo and its CI; the FMOD test runs locally.

Platforms:
- A Linux editor builds Windows and macOS (Mono) players. The macOS player is universal and already
  ad-hoc signed; it ran as-is on an Apple-silicon hosted machine.
- Hosted Windows machines render with Microsoft's software driver and have no sound device (FMOD switches
  itself to no-sound output and keeps mixing). They have no `unzip`; use `7z`.
- Gatekeeper's verdict on a quarantined copy of the app was inconclusive. What a teammate sees on first
  launch on a real Mac is untested, as are real graphics cards and speakers.

Server and launcher (2026-12-11, Go, standard library only):
- Tested on Linux with two launchers and the sample player: a file saved in one folder was in the other
  in under a second and patched into the running game; offline edits on both sides merged on
  reconnect; a 120 MB file went through in parts; publish, install, start and update-on-restart work.
- The launcher finds changes by checking file sizes and times four times a second (no OS file-watch
  library), and waits 0.3 s for a file to stop changing before reading it.
- Clients hold a request open to the server (25 s at a time), which answers the moment something changes.
- Requests are kept under 48 MB (larger files and builds go in parts) because of proxy upload limits.
- The server treats paths that differ only in letter case as one file.
- The game's corner indicator reads `launcher-data/status.json`, which the launcher rewrites every 2 s;
  a file older than 8 s means the launcher is gone.
- `ci/run-launcher.sh` runs the whole chain (server, publish, two launchers, sample game) on the hosted
  Windows and macOS machines, as a second step of the cross-platform workflow.

## Not done yet

Deployment: one instance per game project (`deploy/README.md`). A trial instance is running behind a public
hostname (Cloudflare tunnel); two launchers and the sample game passed through it 2026-12-11, 7 files
in 0.9 s. The server has no limit on how much a token holder can upload, and
abandoned part-uploads are not cleaned up.

Server and launcher: passed on hosted Windows and macOS machines 2026-12-11 (install, start, live
textures from a second launcher, indicator), but not yet on a teammate's real machine or through the
real hostname; no launcher window
(console only, by choice for now; sync state is shown inside the game); no tool to
list or restore old versions from the server's history; the teammate zips (`deploy/make-teammate-zips.sh`) have not been opened on a real Windows or
Mac machine, so the first-launch warnings in their README are from documentation, not seen; the launcher does not update itself; the slow loop (shared folder into
the Unity project's `Assets`) is manual.

FMOD module on Windows/macOS and master-bank replacement untested; data-file reloading; carrying `.meta` files along
when a teammate renames a file; a gallery screen for assets not yet used by the game; restoring the
original when a live file is deleted.
