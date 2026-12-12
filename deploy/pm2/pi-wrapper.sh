#!/bin/sh
# Host Pi wrapper for native Linux / GCP VM deployment.
# Go `agent` launches Pi with a minimal allow-listed PATH that does not include
# /opt/pi-node/current/bin, so this wrapper prepends Pi's managed Node runtime.
export PATH="${IA_PI_NODE_BIN:-/opt/pi-node/current/bin}:${PATH}"
exec "${IA_PI_AGENT_BIN:-/opt/pi-agent/bin/pi}" "$@"
