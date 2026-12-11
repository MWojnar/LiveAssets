# Live Assets

A workflow for small game teams where most people do not use git. Everyone runs a debug build of the
game; when anyone saves an asset file into a shared folder, the running game shows it within a second,
without the programmer making a new build.

Status: early. The Unity package handles textures and FMOD banks. The server and the launcher work
on Linux, Windows and macOS (the latter two tested on hosted CI machines only); the launcher is a
console program for now.

## The idea

- **Fast loop.** A development build watches a folder outside the build. Changed files are patched into
  the assets the game already has loaded. No game code has to change.
- **Slow loop.** The same folder syncs into the Unity project on the programmer's machine, where it is
  imported properly and committed to git. A deliberate publish sends a new build to everyone.
- Assets flow to everyone automatically; builds are published on purpose.

## What is here

| Folder | What |
|---|---|
| `package/` | The Unity package (`com.liveassets.unity`). |
| `sample-project/` | A small stand-in game that knows nothing about the package, used to test textures. |
| `fmod-sample-project/` | The same for FMOD. Needs FMOD's own downloads, which are not in this repo (`ci/fmod-setup.sh`). |
| `cmd/`, `internal/` | The sync server and the teammate launcher, in Go (see below). |
| `ci/` | Scripts that run prebuilt sample players on hosted Windows and macOS machines. |

Planned, not started: data-file reloading.

## Server and launcher

Two programs, built with `go build ./cmd/...` (Go 1.22 or newer, no other dependencies; both
cross-compile to Windows, macOS and Linux).

**Server.** One program and one data folder; to move it, copy the folder.

```
mkdir DIR
liveassets-server serve -data DIR -listen 127.0.0.1:9020
```

`deploy/` has a script that installs it as a service on a Linux machine, and the steps for starting
a new project.

On first start it writes `DIR/tokens.local.json` with two tokens: `team` (given to everyone) and
`publish` (kept by whoever publishes builds). Put it behind something that provides HTTPS. Every
version of every file is kept (`DIR/blobs`, with a log in `DIR/history.jsonl`), so an overwritten
or deleted file can be recovered.

**Publishing a build.** Deliberate, one command per platform:

```
liveassets-server publish -server https://... -token PUBLISH_TOKEN -platform windows -exe MyGame.exe Build/Win
```

**Launcher.** Each teammate gets a folder holding the launcher and a settings file:

```
liveassets-launcher(.exe)
liveassets.local.json      {"server": "https://...", "token": "TEAM_TOKEN", "name": "Sam"}
```

Starting the launcher downloads the current build if it is new, syncs the shared folder and starts
the game. It creates `LiveAssets/` (the shared folder: save files here), `Game/` and `launcher-data/`
beside itself. While its window is open the folder keeps syncing in both directions, also after the
game is closed. Without a connection it starts the build it already has and catches up later.
`-no-game` only syncs, which is what the programmer's machine wants. Anything after `--` on the
launcher's command line is passed on to the game.

A game started by the launcher shows the sync state in its bottom-left corner: green when the shared
folder is up to date (the words fade to a small square), yellow while files are being sent or
fetched, orange when the server cannot be reached, red when the launcher is no longer running. The
launcher passes `-liveassets-status <file>` for this; `Live.ShowNotes = false` hides it.

How files are reconciled: if only one side changed a file, the change is copied to the other. If
two people changed the same file, the one whose change reaches the server last wins, and the server
keeps the other version. A deletion never wins over someone else's change.

## Using the package

Add it to a project's `Packages/manifest.json`:

```json
"com.liveassets.unity": "https://github.com/MWojnar/LiveAssets.git?path=/package"
```

Make a **development build**. Beside the player, create a `LiveAssets` folder that mirrors the project's
`Assets` folder, and put changed files in it:

```
MyGame.exe
LiveAssets/
  Art/UI/button.png        replaces Assets/Art/UI/button.png
```

The folder can be somewhere else: start the game with `-liveassets <folder>` or set `LIVEASSETS_DIR`.

What it handles today:

- PNG and JPEG textures used by the build's scenes or in a `Resources` folder: sprites, sliced sprite
  sheets, UI images, textures on materials.
- Sprites in a sprite atlas (development builds are made with atlas packing turned off).
- Files that are already different when the game starts.
- Half-written files: it waits until a file stops changing and ignores incomplete ones.
- FMOD banks, when FMOD for Unity is installed (see below).

What it does not handle:

- Normal maps, and textures whose source is not PNG or JPEG (PSD, TGA and so on). The build log and
  `LiveAssets.manifest.json` beside the player list what was skipped.
- Models, animations, prefabs, shaders, and Unity's own audio clips. These need a new build.
- A replacement with a different aspect ratio is stretched over the original's area.
- Deleting a live file does not bring the original back until the game restarts.

### FMOD banks

With FMOD for Unity installed as a package, any `.bank` file in the live folder replaces the bank of the
same name that the game has loaded: `SFX.bank` replaces the bank loaded as `SFX`. The folder inside
`LiveAssets` does not matter, so FMOD Studio's build output can be synced as it is:

```
LiveAssets/
  FMOD/Desktop/SFX.bank
  FMOD/Mobile/SFX.bank     ignored on desktop: other platforms' folders are skipped
```

- Works with banks loaded by FMOD's own `RuntimeManager`; game code does not change.
- `StudioEventEmitter`s that were playing an event from the replaced bank are started again. Event
  instances the game created itself stop; listen to `Live.Reloaded` if they need restarting.
- A bank file identical to the one in the build is left alone. A file FMOD cannot load is reported and the
  built-in bank is put back.
- New events still need the game to reference them, and a changed event still plays for its authored length.
- If FMOD was installed from a `.unitypackage` instead of as a package, add the scripting define
  `LIVEASSETS_FMOD` to turn this module on.
- It reaches into `RuntimeManager`'s private bank table. Written against FMOD 2.04; if a later version
  changes that, bank replacement turns itself off and says so in the log.
- Verified on Linux with a looping ambience emitter and a repeating one-shot. Not yet run on Windows or
  macOS in this form, and replacing the master bank is untried.

Release builds contain no registry and ignore the folder.

Scripted builds that pass their own scene list should set `LiveAssets.Editor.LiveAssetsBuild.Scenes`
first; otherwise the scenes from Build Settings are used.

Game code can optionally listen to `LiveAssets.Live.Reloaded`, and hide the on-screen notes with
`LiveAssets.Live.ShowNotes = false`.

## Testing

Developed with Unity 6000.3. `sample-project` is generated by `SampleSetup.Create` and built by
`SampleSetup.Build` (both run with `-executeMethod`; `SAMPLE_TARGET=win|mac` picks the platform).

The FMOD test game is `fmod-sample-project` (`FmodSampleSetup.Create`, then `.Build`), after running
`ci/fmod-setup.sh` once with the FMOD Studio and FMOD for Unity downloads.

`ci/test-builds.sh` builds the Windows and macOS players locally, uploads them to the `test-builds`
release, and runs them on GitHub's hosted machines through the `cross-platform test` workflow. Unity runs
only on the local machine.

## Local settings

Anything specific to one setup, such as the sync server's address or access tokens, belongs in a
`*.local.json` file. Those are ignored by git and must never be committed.
