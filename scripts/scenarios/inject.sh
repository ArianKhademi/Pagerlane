#!/usr/bin/env bash
# Inject a study scenario by flipping its flagd feature flag.
#   scripts/scenarios/inject.sh S1|S2|S3
# The scenario table matches study.scenarios in deploy/pagerlane.yaml and
# docs/study/scenarios.md. Never tell the participant which flag was set.
source "$(dirname "$0")/../lib.sh"
lock_ensure # the environment's up script holds the lock
case "${1:-}" in
  S1) set_flag paymentFailure "50%" ;;
  S2) set_flag productCatalogFailure on ;;
  S3) set_flag kafkaQueueProblems on ;;
  *) echo "usage: $0 S1|S2|S3" >&2; exit 2 ;;
esac
echo "Injected $1 at $(date -u +%Y-%m-%dT%H:%M:%SZ). The alert fires after roughly 2-4 minutes (rule 'for: 1m' plus metric windows)."
