# Shared Docker VM lock (see CLAUDE.md). Source, don't run.
#
# Signalyard, Rigforge and Pagerlane share one Docker Desktop VM; when two
# use it at once the host swaps and every measurement is wrong. The lock is
# ~/.docker-vm.lock, managed only through Signalyard's script, which waits
# while another project holds it and never removes another project's lock.
#
# Policy for Pagerlane's scripts: an environment holds the lock from its
# up script to its down script (a running stack is Docker use).
#   lock_hold    up scripts: acquire and keep it; release only if the script fails
#   lock_ensure  scripts that act on a running environment: acquire (a no-op
#                when up already holds it), never release
#   lock_for_run down scripts and one-off Docker use: acquire, release on exit
DOCKER_LOCK_SH="${DOCKER_LOCK_SH:-$HOME/Documents/Projects/Signalyard/scripts/harness/docker-lock.sh}"

docker_lock() {
  [ -x "$DOCKER_LOCK_SH" ] || { echo "error: shared Docker lock script not found: $DOCKER_LOCK_SH" >&2; return 1; }
  LOCK_PROJECT=Pagerlane "$DOCKER_LOCK_SH" "$@"
}
lock_ensure() { docker_lock acquire; }
lock_hold() {
  docker_lock acquire
  trap 'rc=$?; [ "$rc" -eq 0 ] || docker_lock release; exit "$rc"' EXIT
}
lock_for_run() {
  docker_lock acquire
  trap 'rc=$?; docker_lock release; exit "$rc"' EXIT
}
