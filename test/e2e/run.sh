#!/bin/sh
# Builds ssh2 and runs test.sh against real servers in Docker.
cd "$(dirname "$0")" || exit 1
trap 'docker compose down -v --remove-orphans >/dev/null 2>&1' EXIT
docker compose build && docker compose run --rm client
