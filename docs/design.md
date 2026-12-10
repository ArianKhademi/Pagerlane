# Design decisions

Pagerlane is used by someone who was just paged, is under time pressure, and
may be handing over to someone else in twenty minutes. Every decision below
starts from that person. Where a decision was checked by something that ran,
the check is named.

## 1. One screen per incident, in the order a responder thinks

**Decision.** The incident page answers four questions top to bottom: *is it
real and how bad* (title, severity, error ratio, latency, request rate,
affected endpoints), *what does the evidence point to* (three leads),
*what happened over time* (charts with the anomaly window), and *what are
we doing about it* (actions, roles, timeline on the right).

**Why.** In an incident the first minute goes on orientation. Putting the
answers in reading order removes the "where do I look" step that a
dashboard-of-panels starts with.

## 2. An explicit Detect / Diagnose / Mitigate / Review flow

**Decision.** A four-step phase bar under the title, each step with a one-line
hint ("Find what changed and where errors start."). Phases move forward only.
Submitting a root cause moves to Diagnose; a mitigating action moves to
Mitigate; "Resolve incident" on the review page moves to Review and resolves it.

**Why.** The phase is the team's shared answer to "where are we". Making it
explicit lets a new responder join and know what is expected of them now, and
it gives the review real timestamps (time to diagnosis, time to mitigation)
instead of reconstructed ones. Phases move automatically on the actions
that define them, so nobody has to remember to click a status.

## 3. Progressive disclosure: leads first, evidence on demand

**Decision.** Above the fold there are only three leads:

* **Anomaly window:** when the error ratio left its baseline, and the
  threshold used ("crossed 1.0% (baseline 0.0%)").
* **Change just before:** the latest flag flip or deploy at or before the
  anomaly start (within one minute after, for clock skew). Changes after the
  start, such as the mitigation itself, are never shown as the lead.
* **Top error log:** the most frequent error pattern with its count.

The evidence (impact by endpoint, system state charts, recent changes,
grouped error logs, failing traces and exemplars) sits in collapsible
sections, each with a one-line summary ("20 failing traces, 20 exemplars")
and a single-key shortcut (`i s c l t`). The summary tells you whether a
section is worth opening.

**Why.** Showing everything at once forces the responder to scan. Leads
are the three facts that most often point at a cause; sections are there
when a lead needs checking. The "change just before" rule was tightened
after a real run (deploy/realstack) showed the rollback itself being
offered as the change before the anomaly.

## 4. One click from a spike to its traces and logs

**Decision.** Every chart point is clickable. Clicking opens a focus panel
with the failing traces, the error logs and the exemplars for that moment
(± two chart steps, at least ± one minute), filtered to the service. Exemplars are the bridge: each one is a
real trace behind a latency bucket.

**Why.** The usual path (notice spike, copy time range, open another tool,
paste, filter) is where time is lost. The E2E test clicks the error-ratio
chart and asserts the focus panel loads without errors.

## 5. Consistent terminology

**Decision.** All labels come from one file (`frontend/src/lib/terms.ts`).
Attribute names are shown exactly as in [conventions.md](conventions.md)
(`service.name=payment`, `deployment.environment=realstack`), in monospace,
so what the responder reads is what they can paste into a query.
"Error ratio", "p95 latency", "Request rate", "Anomaly window", "Baseline" and
"Blast radius" mean one thing each and are never paraphrased.

**Why.** Under stress, two words for one thing read as two things.

## 6. Useful defaults

* Time window: from 30 minutes before the alert (lead time, configurable)
  to now, capped at 6 hours, with about 120 points per chart (step at least
  15 s). Rates use at least a 2-minute range so sparse services do not
  produce gaps.
* Baseline: the median error ratio before the alert, ending 10 minutes
  before it (so a slow start does not pollute it), leaving out the periods
  of earlier incidents on the same service (found when back-to-back study
  tasks on realstack hid a new fault behind the previous one). The anomaly
  threshold is the larger of 1% and twice the baseline. With no clear start
  in the metric, the window starts one rate range (2 minutes) before the
  alert, the span the alert rule looked at. When there is no data before the
  alert the UI says "Baseline: no data" rather than showing 0.
* Mitigation dialog: flags are listed with suspects first (flags mapped to
  the affected services), and "off" preselected as the target.
* Silence duration: 60 minutes preselected (15 to 240 in the dialog; the
  server accepts 5 minutes to 24 hours).

## 7. Safe actions: say the exact effect, then do exactly that

**Decision.** Flag rollback, scale and silence all go through the same two
steps.

1. **Preview.** The server computes the exact effect ("Change feature flag
   paymentFailure from "50%" to "off"."), the blast radius (environment,
   the services that evaluate the flag, the number of alerts a silence
   matches), whether it mitigates, and how to undo it. The confirmation
   dialog shows this text verbatim.
2. **Execute.** The request carries a signed token that binds the preview to
   the observed state and expires after 2 minutes. If the flag changed in
   between (someone else acted), execution is refused and the dialog
   re-previews instead of acting on stale state.

Every action writes an append-only audit entry before and after (requested,
then succeeded or failed) and a timeline entry with the undo text. Audit
entries are hash-chained and Postgres rejects UPDATE, DELETE and TRUNCATE on
the table; the Audit page verifies the chain on load.

Scale is listed but disabled on docker compose with the reason shown,
because compose services are single named containers; the Kubernetes scaler
is implemented behind the same interface.

**Why.** The two classic incident mistakes are acting on the wrong thing and
two people acting at once. The preview names the thing; the token prevents
the race.

## 8. Coordination: roles, handoffs, one live timeline

**Decision.** Three roles (Incident commander, Responder, Communications).
Whoever opens the incident becomes IC. Assigning a role someone holds is
refused; it has to be a handoff, and a handoff needs a note of at least ten
characters. Notes, actions, role changes and phase changes all land in one
timeline, pushed to every viewer over server-sent events, with who is
viewing now.

**Why.** Handoffs without context are where incidents restart from zero.
Making the note required is the cheapest way to get one. The E2E test checks
that a second browser sees a note and a handoff live.

## 9. A review draft that does not make things up

**Decision.** The review page drafts summary, impact window, detection time,
time to diagnosis, time to mitigation, the actions taken (from the audit
log), roles, the timeline and follow-ups (notes marked as follow-ups). Any
value without data says "unknown". **Contributing factors are left empty for
a human.** Markdown export is one click.

**Why.** Facts can be computed; causes need judgement. A tool that writes
plausible contributing factors trains people to accept them.

## 10. Keyboard first

`?` help, `r` root cause, `m` mitigate, `n` note, `i s c l t` sections,
`v` review, `Esc` close. Shortcuts are shown on the buttons as `kbd` chips,
are ignored while typing in a field, and are disabled while a dialog is
open. Dialogs trap focus and only the topmost one handles Escape.

## 11. Empty and error states say what to do next

Every section has three states besides loaded: loading, empty and error.
Empty states explain the likely reason and next step ("No exemplars in the
anomaly window. Exemplars need the span metrics connector with exemplars
enabled."). Errors name the data source that failed and offer Retry; one
failing source never blanks the page because sections load independently.
The E2E suite opens an unknown incident and checks the error state.

## 12. Accessible by construction, and checked

* Colour tokens for light and dark mode meet WCAG 2.1 AA:
  `npm run check:contrast` (frontend/scripts/contrast.mjs) computes every
  text/background pair from `src/index.css` and fails under 4.5:1 for text
  or 3:1 for chart lines and focus rings.
* `e2e/tests/a11y.spec.ts` runs axe-core (WCAG 2.0/2.1 A and AA rules) on
  the Alerts, Incident, Review, Audit and Study pages in both colour schemes.
* Status is never colour alone: badges carry an icon and a word.
* Charts: one series per chart (no legend needed, the title names it), the
  anomaly window is a labelled band, the baseline a labelled dashed line, a
  crosshair tooltip on hover, and "Show as table" for every chart.
* Times are shown in the viewer's own time zone.

Automated checks do not cover everything: screen reader flow and zoom to
200% were not tested with real assistive technology users.

## 13. Dogfooding

Pagerlane emits its own traces (Gin, outgoing HTTP to every data source),
metrics (`pagerlane.actions`, `pagerlane.incident_view.duration`,
`pagerlane.root_causes`) and JSON logs with the same conventions it reads,
as `service.name=pagerlane`, `app.stage=respond`. In the demo they go to the
same collector, so Pagerlane can be debugged with Pagerlane.
