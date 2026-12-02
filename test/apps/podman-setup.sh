#!/bin/bash
# For the CI job "apps": Podman as on a student's Ubuntu (WSL): the apt
# package, rootless, and no podman.socket (Skizze, Runde 34 D). The
# runner's own podman in /usr/local never runs healthchecks (kingo 1.6,
# ci.yml), so it goes.
set -eu
sudo rm -f /usr/local/bin/podman
sudo rm -rf /usr/local/lib/podman /usr/local/lib/systemd/user/podman.* /usr/local/lib/systemd/system/podman*
sudo systemctl daemon-reload
sudo apt-get update -q
sudo apt-get install -y -q podman uidmap buildah # buildah: a ghost for the test
# a user manager, as WSL with systemd has; the socket stays off
sudo loginctl enable-linger "$(id -un)"
echo "XDG_RUNTIME_DIR=/run/user/$(id -u)" >>"$GITHUB_ENV"
export XDG_RUNTIME_DIR="/run/user/$(id -u)"
for _ in $(seq 1 10); do [ -S "$XDG_RUNTIME_DIR/bus" ] && break; sleep 1; done
systemctl --user daemon-reload || true
systemctl --user stop podman.socket 2>/dev/null || true
podman --version
