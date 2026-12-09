# Interview guide

Read the quoted lines as written. Everything else is for the facilitator.

## Part 1: Consent and warm-up (5 minutes)

> "Thanks for helping. I'm testing two tools, not you. I'll ask you to
> diagnose three incidents in a demo online shop, one tool at a time. Please
> think aloud: say what you are looking at and why. I'll record the screen
> and the time each task takes, plus your answers, without your name. You
> can stop at any time. Is that OK?"

Record: role, years on call, tools used on call, familiarity with Grafana
(none / some / daily), with OpenTelemetry traces (none / some / daily).

Guided tour (healthy system, no incidents open):
* Grafana: Home, the demo dashboards, Explore with Tempo and OpenSearch.
* Pagerlane: Alerts page, keyboard help (`?`). Do **not** open an incident.

## Part 2: Tasks (three, about 10 minutes each)

Before each task:

> "An alert will fire. Using only [Pagerlane / Grafana], find what caused it
> and submit the root cause in one or two sentences. There's no trick."

Prompts while they work (only these):
* After 20 seconds of silence: "What are you looking at now?"
* When they switch views: "What made you go there?"
* When they hesitate on a decision: "What would you need to be sure?"

Do not hint, confirm, or answer questions about the system. If asked:
"What would you do on a real call?"

Stop at 15 minutes: "Let's stop this one here." The task counts as timed out.

After each task (1 minute):
1. "How confident are you in that answer, 1 to 5?"
2. "What was the most useful thing you saw?"
3. "Where did you lose time?"

## Part 3: Debrief (10 minutes)

1. "Walk me through how you'd usually find a cause like this at work."
2. "Which tool would you want open during a real incident? Why?"
3. "Was anything in Pagerlane confusing or in the way?" (Probe terminology,
   the phase steps, the confirmation before actions.)
4. "Was anything missing that you looked for?"
5. "If you were handing this incident over to someone, what would you
   send them?" (Probe the timeline and review draft.)
6. "Anything else?"

Thank them. Note anything that happened outside the script.
