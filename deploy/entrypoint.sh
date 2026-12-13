#!/usr/bin/env bash
# Starts as root only to fix ownership, optionally apply the egress firewall
# and drop privileges. gitd runs as factory-git, the server as factory.
set -euo pipefail

# Optional: match factory-git's uid to the owner of bind-mounted repos so
# pushes into /mnt/source work on Linux hosts.
if [[ -n "${FACTORY_GIT_UID:-}" && "${FACTORY_GIT_UID}" != "$(id -u factory-git)" ]]; then
  usermod -o -u "${FACTORY_GIT_UID}" factory-git
  chown -R factory-git /home/factory-git
fi

install -d -o factory -g factory -m 0700 /data/db /data/drafts
install -d -o agent -g agent -m 0755 /data/projects
install -d -o factory-git -g gitd -m 0755 /data/gitd
install -d -o factory-git -g gitd -m 0750 /run/factory
[[ -f /data/settings.yaml ]] && chown factory:factory /data/settings.yaml
chown factory:factory /data
chmod 0755 /data
chown -R agent:agent /home/agent

# Push key: copied so only factory-git can read it (ssh refuses loose modes).
install -d -o factory-git -g gitd -m 0700 /home/factory-git/.ssh
if [[ -f /keys/id_ed25519 ]]; then
  install -o factory-git -g gitd -m 0600 /keys/id_ed25519 /home/factory-git/.ssh/id_ed25519
  [[ -f /keys/known_hosts ]] && install -o factory-git -g gitd -m 0644 /keys/known_hosts /home/factory-git/.ssh/known_hosts
fi

if [[ "${FACTORY_FIREWALL:-0}" == "1" ]]; then
  /usr/local/bin/factory-firewall
fi

if [[ -S /var/run/docker.sock ]]; then
  echo "WARNING: the Docker socket is mounted. Agents can control the host's Docker (SPEC.md › Security)." >&2
  sock_gid=$(stat -c %g /var/run/docker.sock)
  if [[ "$sock_gid" == "0" ]]; then
    # Never put agent in the root group; give the socket its own group.
    getent group dockersock >/dev/null || groupadd dockersock
    chgrp dockersock /var/run/docker.sock && chmod g+rw /var/run/docker.sock
    usermod -aG dockersock agent
  else
    getent group "$sock_gid" >/dev/null || groupadd -g "$sock_gid" dockersock
    usermod -aG "$(getent group "$sock_gid" | cut -d: -f1)" agent
  fi
fi

drop() { local user="$1"; shift; exec setpriv --reuid="$user" --regid="$(id -g "$user")" --init-groups --reset-env -- env \
  HOME="$(getent passwd "$user" | cut -d: -f6)" USER="$user" PATH="$PATH" LANG=C.UTF-8 "$@"; }

# Variables the server forwards to agent processes.
pass=(FACTORY_DATA FACTORY_WEB FACTORY_SKILLS FACTORY_SMOKE FACTORY_AGENT_USER FACTORY_AGENT_HOME FACTORY_GITD_SOCKET
      FACTORY_GITD_DIR FACTORY_LISTEN FACTORY_FAKE_BACKENDS ANTHROPIC_API_KEY OPENAI_API_KEY CODEX_API_KEY
      DISABLE_AUTOUPDATER PLAYWRIGHT_BROWSERS_PATH NODE_PATH COREPACK_ENABLE_DOWNLOAD_PROMPT TZ
      HTTP_PROXY HTTPS_PROXY NO_PROXY http_proxy https_proxy no_proxy)
envs=()
for v in "${pass[@]}"; do [[ -n "${!v:-}" ]] && envs+=("$v=${!v}"); done

( drop factory-git factory gitd --socket /run/factory/gitd.sock --dir /data/gitd --key /home/factory-git/.ssh/id_ed25519 ) &
gitd_pid=$!
for _ in $(seq 1 50); do [[ -S /run/factory/gitd.sock ]] && break; sleep 0.1; done

( drop factory "${envs[@]}" factory serve "$@" ) &
server_pid=$!

# If either process exits, stop the other and exit with its status.
set +e
wait -n "$gitd_pid" "$server_pid"
status=$?
kill -TERM "$gitd_pid" "$server_pid" 2>/dev/null
wait
exit "$status"
