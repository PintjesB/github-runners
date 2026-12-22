#!/usr/bin/env bash
set -euo pipefail
for script in scripts/*.sh; do
    shellcheck -S warning "$script"
done
docker compose --env-file .env.example config --quiet
! grep -q '/var/run/docker.sock' docker-compose.yml
grep -Eq '^FROM ghcr\.io/pintjesb/general-runner:[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}$' Dockerfile
pinned="$(sed -n 's/^FROM cgr\.dev\/chainguard\/malcontent@\(sha256:[0-9a-f]\{64\}\) AS malcontent$/\1/p' Dockerfile)"
[ -n "$pinned" ]
grep -qx "ENV MALCONTENT_DIGEST=$pinned" Dockerfile
grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' VERSION
