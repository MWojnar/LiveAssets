# Setting up a project

Each game project gets its own server instance: its own address, data folder and tokens. Nothing is
shared between projects, and an instance can be stopped and its folder archived when the project ends.

## Once per project

1. **Server.** On the machine that hosts it (Linux, systemd):

   ```
   CGO_ENABLED=0 go build -o liveassets-server ./cmd/liveassets-server     # on any machine, then copy it over
   deploy/install-instance.sh mygame 9040 /srv/liveassets/mygame ./liveassets-server
   ```

   It listens on `127.0.0.1` only. Point a hostname with HTTPS at that port (a reverse proxy or a
   tunnel). Requests stay under 48 MB and long requests under 30 s, which fits common proxy limits.
   `GET /healthz` answers `ok` without a token, for monitoring.

2. **Tokens.** `tokens.local.json` in the data folder holds `team` and `publish`. Keep `publish`.

3. **Unity project.** Add the package (see the main README) and make development builds.

4. **Publish the first build** for each platform the team uses:

   ```
   liveassets-server publish -server https://HOST -token PUBLISH -platform windows -exe MyGame.exe Build/Win
   ```

5. **Teammate folder.** One zip per operating system holding the launcher for that system and
   `liveassets.local.json`:

   ```json
   {"server": "https://HOST", "token": "TEAM"}
   ```

   `deploy/make-teammate-zips.sh MyGame` builds these (Windows, both kinds of Mac, Linux) into
   `dist/`, with the launcher named `Play` and a README for teammates. It reads the address and team
   token from `server.local.json` in the repo root (`{"server": "https://HOST", "team": "TEAM"}`). The
   zips contain the team token, so hand them over directly.

   A teammate unzips it and starts the launcher. `name` is optional; it defaults to their user and
   machine name and is recorded with each change they make.

## During the project

- New build: repeat step 4. Running launchers say so; it installs the next time the game is started.
- The programmer's machine runs `liveassets-launcher -no-game` to receive everyone's files.

## Afterwards

Stop and disable the service (`systemctl --user disable --now liveassets-NAME`), then archive or
delete the data folder. Every version of every file is in `blobs/`, indexed by `history.jsonl`.

## Moving the server

Stop it, copy the data folder to the new machine, install an instance there pointing at the copy,
and point the hostname at the new machine. Tokens travel with the folder, so nobody changes settings.
