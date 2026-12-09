#!/usr/bin/env python3
"""Analyse the Pagerlane usability study.

Input: the CSV exported from Pagerlane's study harness (/api/study/sessions.csv)
after the facilitator has graded the "correct" column (1 = matches the
scenario's root cause, 0 = does not). Columns:

    participant,task_position,scenario,tool,started_at,submitted_at,
    time_to_diagnosis_s,answer,correct

Output (Markdown, or JSON with --json):
  * per participant: median time to diagnosis with Pagerlane and with the
    Grafana baseline, and the % change;
  * overall: median time to diagnosis per tool, the median of the
    per-participant % changes, and accuracy per tool;
  * per scenario medians, to spot a scenario that dominates the result.

% change = (pagerlane - grafana) / grafana * 100, so negative is faster.

Only the Python standard library is used. Nothing is estimated: a task with
no submission is reported as incomplete and left out of the medians, and an
ungraded answer is left out of accuracy (both are listed in the output).
"""

from __future__ import annotations

import argparse
import csv
import json
import statistics
import sys
from dataclasses import dataclass, field

TOOLS = ("pagerlane", "grafana")
TRUE = {"1", "true", "yes", "y", "correct"}
FALSE = {"0", "false", "no", "n", "incorrect"}


@dataclass
class Task:
    participant: str
    position: int
    scenario: str
    tool: str
    seconds: float | None
    correct: bool | None


@dataclass
class Report:
    tasks: int = 0
    incomplete: list[str] = field(default_factory=list)
    superseded: list[str] = field(default_factory=list)
    ungraded: list[str] = field(default_factory=list)
    participants: list[dict] = field(default_factory=list)
    overall: dict = field(default_factory=dict)
    scenarios: list[dict] = field(default_factory=list)


def parse(path: str) -> list[Task]:
    with open(path, newline="", encoding="utf-8") as f:
        rows = list(csv.DictReader(f))
    need = {"participant", "task_position", "scenario", "tool", "time_to_diagnosis_s", "correct"}
    if rows and not need.issubset(rows[0].keys()):
        missing = sorted(need - set(rows[0].keys()))
        raise SystemExit(f"error: {path} is missing columns: {', '.join(missing)}")
    tasks = []
    for i, r in enumerate(rows, start=2):
        tool = r["tool"].strip().lower()
        if tool not in TOOLS:
            raise SystemExit(f"error: line {i}: tool must be one of {TOOLS}, got {r['tool']!r}")
        secs = r["time_to_diagnosis_s"].strip()
        c = r["correct"].strip().lower()
        if c and c not in TRUE | FALSE:
            raise SystemExit(f"error: line {i}: correct must be 1/0 (or yes/no), got {r['correct']!r}")
        tasks.append(Task(
            participant=r["participant"].strip(),
            position=int(r["task_position"]),
            scenario=r["scenario"].strip(),
            tool=tool,
            seconds=float(secs) if secs else None,
            correct=None if not c else c in TRUE,
        ))
    return tasks


def median(xs: list[float]) -> float | None:
    return statistics.median(xs) if xs else None


def pct_change(pl: float | None, gf: float | None) -> float | None:
    if pl is None or gf is None or gf == 0:
        return None
    return (pl - gf) / gf * 100


def accuracy(ts: list[Task]) -> dict:
    graded = [t for t in ts if t.correct is not None]
    right = sum(1 for t in graded if t.correct)
    return {"correct": right, "graded": len(graded), "pct": (right / len(graded) * 100) if graded else None}


def analyse(tasks: list[Task]) -> Report:
    rep = Report(tasks=len(tasks))
    label = lambda t: f"{t.participant} task {t.position} ({t.scenario}, {t.tool})"
    # A task armed again after an abandoned attempt leaves an unsubmitted row
    # next to the completed one: report it as superseded, not incomplete.
    finished = {}
    for t in tasks:
        if t.seconds is not None:
            key = (t.participant, t.position)
            if key in finished:
                raise SystemExit(f"error: {label(t)} has more than one submitted attempt; "
                                 "keep the one that counts and delete the other rows from the file")
            finished[key] = t
    rep.superseded = [label(t) for t in tasks if t.seconds is None and (t.participant, t.position) in finished]
    rep.incomplete = [label(t) for t in tasks if t.seconds is None and (t.participant, t.position) not in finished]
    rep.ungraded = [label(t) for t in tasks if t.seconds is not None and t.correct is None]
    done = [t for t in tasks if t.seconds is not None]

    changes = []
    for p in sorted({t.participant for t in tasks}, key=lambda s: (len(s), s)):
        mine = [t for t in done if t.participant == p]
        pl = median([t.seconds for t in mine if t.tool == "pagerlane"])
        gf = median([t.seconds for t in mine if t.tool == "grafana"])
        ch = pct_change(pl, gf)
        if ch is not None:
            changes.append(ch)
        rep.participants.append({
            "participant": p,
            "pagerlane_median_s": pl,
            "grafana_median_s": gf,
            "pct_change": ch,
            "pagerlane_tasks": sum(1 for t in mine if t.tool == "pagerlane"),
            "grafana_tasks": sum(1 for t in mine if t.tool == "grafana"),
        })

    pl_all = median([t.seconds for t in done if t.tool == "pagerlane"])
    gf_all = median([t.seconds for t in done if t.tool == "grafana"])
    rep.overall = {
        "pagerlane_median_s": pl_all,
        "grafana_median_s": gf_all,
        "pct_change_of_medians": pct_change(pl_all, gf_all),
        "median_of_participant_pct_change": median(changes),
        "participants_with_both_tools": len(changes),
        "pagerlane_accuracy": accuracy([t for t in done if t.tool == "pagerlane"]),
        "grafana_accuracy": accuracy([t for t in done if t.tool == "grafana"]),
        "pagerlane_median_s_correct_only": median([t.seconds for t in done if t.tool == "pagerlane" and t.correct]),
        "grafana_median_s_correct_only": median([t.seconds for t in done if t.tool == "grafana" and t.correct]),
    }
    for s in sorted({t.scenario for t in tasks}):
        mine = [t for t in done if t.scenario == s]
        rep.scenarios.append({
            "scenario": s,
            "pagerlane_median_s": median([t.seconds for t in mine if t.tool == "pagerlane"]),
            "grafana_median_s": median([t.seconds for t in mine if t.tool == "grafana"]),
            "n_pagerlane": sum(1 for t in mine if t.tool == "pagerlane"),
            "n_grafana": sum(1 for t in mine if t.tool == "grafana"),
        })
    return rep


def fs(x: float | None) -> str:
    return "n/a" if x is None else f"{x:.0f} s"


def fp(x: float | None) -> str:
    return "n/a" if x is None else f"{x:+.1f}%"


def fa(a: dict) -> str:
    return "n/a" if a["pct"] is None else f"{a['correct']}/{a['graded']} ({a['pct']:.0f}%)"


def markdown(rep: Report) -> str:
    o = rep.overall
    out = [
        "## Time to diagnosis",
        "",
        "| Participant | Pagerlane (median) | Grafana (median) | % change |",
        "|---|---|---|---|",
    ]
    for p in rep.participants:
        out.append(f"| {p['participant']} | {fs(p['pagerlane_median_s'])} (n={p['pagerlane_tasks']}) | "
                   f"{fs(p['grafana_median_s'])} (n={p['grafana_tasks']}) | {fp(p['pct_change'])} |")
    out += [
        f"| **All tasks** | **{fs(o['pagerlane_median_s'])}** | **{fs(o['grafana_median_s'])}** | **{fp(o['pct_change_of_medians'])}** |",
        "",
        f"Median of per-participant % change: {fp(o['median_of_participant_pct_change'])} "
        f"({o['participants_with_both_tools']} participant{'' if o['participants_with_both_tools'] == 1 else 's'} used both tools).",
        "",
        "## Accuracy (graded root causes)",
        "",
        "| Tool | Correct | Median time, correct answers only |",
        "|---|---|---|",
        f"| Pagerlane | {fa(o['pagerlane_accuracy'])} | {fs(o['pagerlane_median_s_correct_only'])} |",
        f"| Grafana | {fa(o['grafana_accuracy'])} | {fs(o['grafana_median_s_correct_only'])} |",
        "",
        "## Per scenario",
        "",
        "| Scenario | Pagerlane (median) | Grafana (median) |",
        "|---|---|---|",
    ]
    for s in rep.scenarios:
        out.append(f"| {s['scenario']} | {fs(s['pagerlane_median_s'])} (n={s['n_pagerlane']}) | "
                   f"{fs(s['grafana_median_s'])} (n={s['n_grafana']}) |")
    out += ["", f"Tasks in file: {rep.tasks}."]
    if rep.incomplete:
        out.append(f"Incomplete (no submission, excluded from times): {'; '.join(rep.incomplete)}.")
    if rep.superseded:
        out.append(f"Superseded (abandoned attempt, task re-armed and completed later; excluded): {'; '.join(rep.superseded)}.")
    if rep.ungraded:
        out.append(f"Ungraded (excluded from accuracy): {'; '.join(rep.ungraded)}.")
    return "\n".join(out) + "\n"


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("csv", help="graded results CSV")
    ap.add_argument("--json", action="store_true", help="print JSON instead of Markdown")
    args = ap.parse_args(argv)
    rep = analyse(parse(args.csv))
    if args.json:
        json.dump(rep.__dict__, sys.stdout, indent=2)
        print()
    else:
        sys.stdout.write(markdown(rep))
    if rep.ungraded:
        print(f"warning: {len(rep.ungraded)} answer(s) not graded", file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main())
