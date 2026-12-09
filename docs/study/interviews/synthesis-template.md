# Interview synthesis: round __

One copy per round of interviews. Fill it in only from the notes: every
row cites the interviews (I1, I2, ...) it comes from. A pain point heard
once stays in the table with its count; nothing is added that no one said.

**Interviews:** __ (I1 to I__)  **Dates:** ____  **Excluded material:** ____

## Workflow map: page to root cause

The common path, step by step, with how many participants took each step
and where they branched. One column per stage.

| Stage | What people do (most common first) | Tools | Typical time | Who (I#) | Where it goes wrong |
|---|---|---|---|---|---|
| Page arrives | | | | | |
| First look (is it real, how bad) | | | | | |
| Narrowing down (which service, which endpoint) | | | | | |
| Checking for changes | | | | | |
| Finding the cause (logs, traces, metrics) | | | | | |
| Mitigation | | | | | |
| Handoff / bringing others in | | | | | |
| Write-up | | | | | |

**Copying between tools** (time ranges, ids, names copied by hand; I#):

**Branches** (paths taken by a minority, and why):

## Top pain points mapped to Pagerlane

Rank by how many participants raised it, then by how much time they said
it cost. "Pagerlane feature" names what exists today; "Gap" is what it
does not address.

| # | Pain point (as participants put it) | Heard in | Time or cost they mentioned | Pagerlane feature that addresses it | Gap / not addressed |
|---|---|---|---|---|---|
| 1 | | | | | |
| 2 | | | | | |
| 3 | | | | | |
| 4 | | | | | |
| 5 | | | | | |

Pagerlane features to map against (from the README):

* One-screen incident summary: error ratio, p95 latency and request rate
  against a baseline, the anomaly window, the alert rule's own signal.
* "Change just before": the related flag flip or deploy, or a plain
  statement that there was none.
* One click from a chart point to the failing traces, grouped warning and
  error logs, and exemplars of that moment.
* Affected services from failing traces (callers and dependencies).
* Configured charts for causes outside request metrics (queue lag,
  consumers, a dependency's uptime).
* Roles, handoff with a required note, a shared live timeline.
* Mitigations (flag rollback, silence, scale) behind a confirmation that
  states the blast radius, in a hash-chained audit log.
* Post-incident review draft built from the timeline.

## Things Pagerlane assumes that participants contradicted

| Assumption | What participants said | I# |
|---|---|---|
| | | |

## Open questions for the next round

1. 
