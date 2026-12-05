#!/bin/sh
export PATH="/opt/pi-node/bin:${PATH}"
export NODE_USE_ENV_PROXY=1
exec /home/ubuntu/.pi/agent/bin/pi "$@"
