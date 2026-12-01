#!/usr/bin/env bash
# Runs Compose and Testcontainers on Docker or Podman, so `just infra` and
# `just test-integration` work with Docker Desktop, Colima, OrbStack or a
# Podman machine.
#
#   CONTAINER_ENGINE=podman just infra
#   bash scripts/container.sh exec env GOWORK=off go -C tests test -tags integration ./...
#   bash scripts/container.sh doctor
set -euo pipefail

fail() { echo "container setup: $*" >&2; exit 1; }
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export CONTAINER_ENGINE="${CONTAINER_ENGINE:-docker}"
case "$CONTAINER_ENGINE" in docker|podman) ;; *) fail "CONTAINER_ENGINE must be docker or podman" ;; esac
command -v "$CONTAINER_ENGINE" >/dev/null || fail "$CONTAINER_ENGINE is not installed or is not on PATH"

action="${1:-doctor}"
shift || true
case "$action" in compose|exec|doctor) ;; *) fail "expected compose, exec or doctor" ;; esac

if [[ "$CONTAINER_ENGINE" == podman ]]; then
    # Let Podman choose the endpoint. podman compose hands its provider the
    # active Podman connection (a machine, CONTAINER_HOST or the default
    # connection), but only when DOCKER_HOST is unset. A DOCKER_HOST left
    # over from Docker would point Compose at Docker's project instead.
    unset DOCKER_HOST DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
    podman info >/dev/null 2>&1 \
        || fail "cannot reach Podman; run podman machine start, or check podman system connection list"
else
    docker info >/dev/null 2>&1 \
        || fail "cannot reach Docker on context $(docker context show); start Docker Desktop, OrbStack or colima start"
fi

case "$action" in
    compose)
        if [[ "$CONTAINER_ENGINE" == podman ]]; then
            # podman compose finds its own provider (PODMAN_COMPOSE_PROVIDER,
            # the Docker Compose plugin or binary, or podman-compose), so ask it.
            podman compose version >/dev/null 2>&1 \
                || fail "podman compose found no provider; brew install docker-compose (or podman-compose), or set PODMAN_COMPOSE_PROVIDER"
        else
            docker compose version >/dev/null 2>&1 \
                || fail "Docker Compose is missing; brew install docker-compose and add its cli-plugins dir to ~/.docker/config.json"
        fi
        cd "$repo_dir"
        exec "$CONTAINER_ENGINE" compose "$@"
        ;;
    exec)
        # Testcontainers talks to the Docker API itself, so it needs the
        # engine's socket spelled out in DOCKER_HOST.
        if [[ "$CONTAINER_ENGINE" == podman ]]; then
            if [[ "$(uname -s)" == Darwin ]]; then
                # The machine's socket, forwarded to this Mac.
                machine="$(podman machine list --format '{{if .Running}}{{.Name}}{{end}}' | sed '/^$/d' | head -1)"
                [[ -n "$machine" ]] || fail "start a Podman machine with podman machine start"
                export DOCKER_HOST="unix://$(podman machine inspect "$machine" --format '{{.ConnectionInfo.PodmanSocket.Path}}')"
                # Ryuk cannot mount the forwarded macOS socket. Tests stop their
                # own containers, so Ryuk only matters after a crash.
                export TESTCONTAINERS_RYUK_DISABLED="${TESTCONTAINERS_RYUK_DISABLED:-true}"
            elif [[ "$(podman info --format '{{.Host.ServiceIsRemote}}')" == true ]]; then
                # A remote connection's socket path is on the remote host, which
                # Testcontainers on this one cannot open.
                fail "Testcontainers needs a Podman socket on this host, and the active connection is remote; run tests against local Podman"
            else
                # Local Podman: the socket it reports is on this host.
                export DOCKER_HOST="unix://$(podman info --format '{{.Host.RemoteSocket.Path}}')"
            fi
        else
            # The current Docker context, which is how Colima and OrbStack are
            # selected, unless DOCKER_HOST already names an endpoint.
            export DOCKER_HOST="${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}')}"
            # Colima's socket is under ~/.colima on the host but at
            # /var/run/docker.sock inside its VM, where Ryuk mounts it.
            if [[ "$DOCKER_HOST" == *"/.colima/"* ]]; then
                export TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE="${TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE:-/var/run/docker.sock}"
            fi
        fi
        cd "$repo_dir"
        exec "$@"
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
