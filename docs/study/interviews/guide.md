# Contextual-inquiry guide (30 minutes)

Read the quoted lines as written. Everything else is for the interviewer.
Ask about **a specific recent incident** whenever you can ("the last time
you were paged"), not about incidents in general: people describe what
they should do when asked in general, and what they did when asked about
one time.

## 0. Consent (2 minutes)

> "Thanks for making time. I'm studying how on-call engineers work out why
> something broke. There are no right answers and I'm not evaluating you
> or your team. I'd like to record audio so I can check my notes; I'll
> delete it afterwards and nothing will name you or your company. You can
> skip any question or stop at any time. Is that OK?"

Record (notes template, Profile): role, years on call, rotation size,
pages per week, what the service is (in their words, no names), and the
tools they open during an incident.

## 1. The last page, from the start (12 minutes)

> "Think of the last time you were paged for something that turned out to
> be real. Walk me through it from the moment the page arrived. What did
> you open first?"

Follow the story in order. At each step, ask only:
* "What were you looking for there?"
* "How did you know where to look next?"
* "What did you see that told you that?"
* "How long did that part take, roughly?"

Probe for these if they do not come up (one line each, do not lead):
* **First minute:** what the page told them, and what it did not.
* **Tools:** every tool, tab or query they used, in order. Did they copy
  anything (a time range, a trace id, a service name) from one to another?
* **Changes:** "Did you check whether anything had changed? How?"
* **Dead ends:** "Was there a moment you were on the wrong track? What
  got you off it?"
* **Root cause:** "When did you know what caused it? What convinced you?"
  If it was never found, that is a finding; ask what they would have
  needed.

If they show a screen, note the panel or query names, not the data.

## 2. People and handoffs (7 minutes)

> "Who else was involved, and how did they find out what you already knew?"

* Did anyone else join? How were they brought up to speed (chat, call,
  a doc)? What got lost?
* Was there a handoff (end of shift, escalation, another team)? What did
  the note say? What did the next person have to redo?
* Who talked to people outside the team (support, status page) and where
  did their information come from?

## 3. After the incident (4 minutes)

> "What happened after it was fixed?"

* Was there a write-up? How was the timeline put together, and how long
  did that take?
* Did anything from the incident change how the team works?

## 4. Pain points and wishes (4 minutes)

> "If you could change one thing about the first fifteen minutes after a
> page, what would it be?"

Then:
> "What's the most annoying part of being on call that we haven't talked
> about?"

Do not suggest answers. If they ask what the study is for, answer now
(one or two sentences on Pagerlane), after their answers are noted.

## 5. Close (1 minute)

> "Thank you. Is there anything you'd like me not to use from this
> conversation?"

Note any exclusions at the top of the notes before anything else.
