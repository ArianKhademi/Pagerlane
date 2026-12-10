#!/usr/bin/env bash
# Stop the demo. Pass -v to also delete volumes (Pagerlane's database too).
source "$(dirname "$0")/lib.sh"
need docker
lock_for_run # released when this script exits
demo_compose down "$@"
