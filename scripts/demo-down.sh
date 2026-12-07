#!/usr/bin/env bash
# Stop the demo. Pass -v to also delete volumes (Pagerlane's database too).
source "$(dirname "$0")/lib.sh"
need docker
demo_compose down "$@"
