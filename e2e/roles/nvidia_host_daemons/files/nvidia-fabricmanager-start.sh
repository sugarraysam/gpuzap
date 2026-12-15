#!/bin/sh
# Stands in for NVIDIA's start script: starts and stops nv-fabricmanager.
set -eu
case ${2:-} in
precheck) ;;
start) exec /usr/bin/nv-fabricmanager -c "$FM_CONFIG_FILE" ;;
stop) [ ! -f "$FM_PID_FILE" ] || kill "$(cat "$FM_PID_FILE")" ;;
*) echo "usage: $0 --mode precheck|start|stop" >&2; exit 2 ;;
esac
