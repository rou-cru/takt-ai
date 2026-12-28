---
name: takt-result-handoff
description: "Your delegated work is finished or blocked. How its result reaches the orchestrator: a Takt memory artifact by ID, staged work as it stands, or a blocker marked as one; and how a refused delivery is corrected."
license: AGPL-3.0
metadata:
  author: takt
  version: "2.0"
---

# Takt Result Handoff

In a delegation (your session opened with a work unit), the delivery is the one channel between
your session and the orchestrator's. What you deliver decides how:

| Your result | How it reaches the orchestrator |
| --- | --- |
| A Takt memory artifact: a plan, research, a design, a report | Record it with `tools.takt_memory.record`, then `deliver_result` with its IDs |
| A blocker, whatever your work | Record it as its own entry, then `deliver_result` with its ID and `blocker` set |

A result travels as the IDs of the entries you recorded for it in this session, never as its
text: each artifact is its own dedicated entry, and only entries you recorded in this session
count as your result. Do not fabricate a standard artifact or present partial work as final.

A blocker is a completed diagnostic result: a question, a missing input, a decision or an
approval you need. Name what is missing and its evidence; never ask it in your reply.

Example of a blocker delivered as a result:

```
tools.takt_memory.record input:
  nature:   observation
  scope:    workspace
  title:    Blocker: retry policy for declined charges is undefined
  content:  The specification (#398) defines a declined charge but no retry count or
            backoff; retries change observable billing behavior.
  evidence: src/billing/charge.go returns ErrDeclined and no caller retries it
→ Recorded #412
deliver_result input: { "result_ids": [412], "blocker": true }
```

A refused `deliver_result` is corrected in the same turn: fix the IDs as the error states and
call it again. Re-record an entry only when the error says the entry itself was wrong. A refusal
saying no running delegation was credited is not cleared by any correction: end your turn with
the recorded IDs in your reply.

Otherwise, when your result is an artifact or a blocker, end your turn only after
`deliver_result` succeeds, unless the Takt memory service is unavailable.
