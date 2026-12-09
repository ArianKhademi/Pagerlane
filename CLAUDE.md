# Pagerlane: notes for Claude sessions

## Shared Docker VM lock (always)

Signalyard, Rigforge and Pagerlane share one Docker Desktop VM on this Mac.
When two projects use it at once the host swaps and every project's
measurements are wrong. So:

- **Before any Docker use, take the lock; release it when done.** Docker use
  means `docker`, `docker compose`, `kind`, `kubectl` against a kind cluster,
  and anything that sends load into the Signalyard or Rigforge clusters
  (synthload, `scripts/signalyard-up.sh`, `scripts/rigforge-up.sh` and its
  trickle, `scripts/scenarios/rigforge.py`). Even a read-only `docker ps`.
- Only through the shared script:

  ```sh
  LOCK_PROJECT=Pagerlane ~/Documents/Projects/Signalyard/scripts/harness/docker-lock.sh acquire
  LOCK_PROJECT=Pagerlane ~/Documents/Projects/Signalyard/scripts/harness/docker-lock.sh release
  ~/Documents/Projects/Signalyard/scripts/harness/docker-lock.sh status
  ```

  The lock is `~/.docker-vm.lock` holding `<Project> <UTC time>`. `acquire`
  creates it atomically and waits while another project holds it. Never
  write the file by hand (the script matches `Pagerlane` exactly).
- Never delete or overwrite another project's lock.
- Release on every exit path (`trap '... release' EXIT` in scripts). Don't
  hold the lock while idle or waiting on the user: bring Pagerlane's stacks
  down first.
- Before releasing, restore anything of another project's that you stopped
  (e.g. `docker start signalyard-control-plane`, then wait for its pods to be
  Ready). Don't restart Docker Desktop without the user's OK.
- If a Rigforge or Signalyard cluster needs stopping or starting, ask that
  project's session; don't do it yourself.

Pagerlane's scripts do this through `scripts/docker-lock.sh` (sourced by
`scripts/lib.sh`). An environment holds the lock from its up script to its
down script, because a running stack is Docker use:

| Script | Lock |
|---|---|
| `demo-up.sh`, `realstack-up.sh`, `signalyard-up.sh`, `rigforge-up.sh`, `rigforge-grafana.sh up` | `lock_hold`: acquire, keep; released only if the script fails |
| `demo-down.sh`, `realstack-down.sh`, `signalyard-down.sh`, `rigforge-down.sh`, `rigforge-grafana.sh down` | `lock_for_run`: acquire, release on exit |
| `scenarios/inject.sh`, `scenarios/reset.sh`, `scenarios/rigforge.py` | `lock_ensure`: acquire (a no-op while up holds it), never release |

If an up script fails part-way, run its down script: the lock is released
on failure but containers it started may still be running. Measurements
count only if taken while Pagerlane held the lock; note the lock window
next to them in docs/measurements.md.
