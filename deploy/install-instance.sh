#!/usr/bin/env bash
# Installs one Live Assets server as a systemd user service on this machine. One instance per
# game project: each has its own name, port, data folder and tokens.
#
#   deploy/install-instance.sh NAME PORT DATA_DIR /path/to/liveassets-server
#
# The service listens on 127.0.0.1 only; put a reverse proxy or tunnel with HTTPS in front.
# To have it start at boot without a login: loginctl enable-linger "$USER"
set -euo pipefail
[ $# -eq 4 ] || { sed -n 2,8p "$0"; exit 2; }
NAME=$1 PORT=$2 DATA=$(realpath -m "$3") BIN=$(realpath "$4")
[[ $NAME =~ ^[a-z0-9-]+$ ]] || { echo "NAME: lower-case letters, digits and dashes only"; exit 2; }
mkdir -p "$DATA"; chmod 700 "$DATA"
UNIT=$HOME/.config/systemd/user/liveassets-$NAME.service
mkdir -p "$(dirname "$UNIT")"
cat > "$UNIT" <<UNIT
[Unit]
Description=Live Assets sync server "$NAME" (127.0.0.1:$PORT, data in $DATA)
After=network-online.target

[Service]
ExecStart=$BIN serve -data $DATA -listen 127.0.0.1:$PORT
# Exits when the data folder is missing (disk not mounted yet), so keep trying.
Restart=always
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ReadWritePaths=$DATA

[Install]
WantedBy=default.target
UNIT
systemctl --user daemon-reload
systemctl --user enable --now "liveassets-$NAME.service"
for _ in $(seq 30); do [ -f "$DATA/tokens.local.json" ] && break; sleep 0.2; done
curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null && echo "running on 127.0.0.1:$PORT"
echo "tokens: $DATA/tokens.local.json (team: give to everyone; publish: keep)"
