#!/usr/bin/env bash
# Runs Compose on Docker or Podman, so `just infra` works with Docker
# Desktop, Colima, OrbStack or a Podman machine.
#
#   CONTAINER_ENGINE=podman just infra
#   bash scripts/container.sh doctor
set -euo pipefail

fail() { echo "container setup: $*" >&2; exit 1; }
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export CONTAINER_ENGINE="${CONTAINER_ENGINE:-docker}"
case "$CONTAINER_ENGINE" in docker|podman) ;; *) fail "CONTAINER_ENGINE must be docker or podman" ;; esac
command -v "$CONTAINER_ENGINE" >/dev/null || fail "$CONTAINER_ENGINE is not installed or is not on PATH"

action="${1:-doctor}"
shift || true
case "$action" in compose|doctor) ;; *) fail "expected compose or doctor" ;; esac

if [[ "$CONTAINER_ENGINE" == podman ]]; then
    # Let Podman choose the endpoint. podman compose hands its provider the
    # active Podman connection (a machine, CONTAINER_HOST or the default
    # connection), but only when DOCKER_HOST is unset. A DOCKER_HOST left
    # over from Docker would point Compose at Docker's project instead.
    unset DOCKER_HOST DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
    podman info >/dev/null 2>&1 \
        || fail "cannot reach Podman; run podman machine start, or check podman system connection list"
    # podman compose finds its own provider (PODMAN_COMPOSE_PROVIDER, the
    # Docker Compose plugin or binary, or podman-compose), so ask it.
    podman compose version >/dev/null 2>&1 \
        || fail "podman compose found no provider; brew install docker-compose (or podman-compose), or set PODMAN_COMPOSE_PROVIDER"
else
    docker compose version >/dev/null 2>&1 \
        || fail "Docker Compose is missing; brew install docker-compose and add its cli-plugins dir to ~/.docker/config.json"
    docker info >/dev/null 2>&1 \
        || fail "cannot reach Docker on context $(docker context show); start Docker Desktop, OrbStack or colima start"
fi

case "$action" in
    compose)
        cd "$repo_dir"
        exec "$CONTAINER_ENGINE" compose "$@"
        ;;
    doctor)
        echo "Engine: $CONTAINER_ENGINE"
        if [[ "$CONTAINER_ENGINE" == docker ]]; then
            echo "Context: $(docker context show)"
        else
            echo "Podman socket: $(podman info --format '{{.Host.RemoteSocket.Path}}')"
        fi
        ;;
esac
