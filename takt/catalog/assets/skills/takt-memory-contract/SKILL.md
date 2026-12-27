---
name: takt-memory-contract
description: "Before using Takt memory. The Takt memory rules every Takt agent applies beyond the `takt_memory_*` tools' own descriptions: what to record, how artifacts and revisions are recorded, when to record, what never to record, and how to read Takt memory."
license: AGPL-3.0
metadata:
  author: takt
  version: "2.2"
---

# Takt Memory Contract

This is the only definition of Takt memory rules for Takt agents beyond the `takt_memory_*` tool
descriptions. Where any other Takt memory guidance disagrees with this contract, this contract wins.

## 1. What a Takt memory is

Besides what `takt_memory_record` describes, record the deliverable your specialty was
assigned to produce. A specialist whose work is a plan, work breakdown, proposal, or design records
that deliverable. Do not add plans, predictions, or recommendations outside your assignment.

Record every final planning or research result and every formal invariant, each artifact
whole in one dedicated `workspace` entry, with no other result, process, or commentary mixed
in. Genuinely distinct artifacts each get their own self-contained entry.

The Takt memory write must succeed before the result is delivered. Present the entry's ID
through the assigned handoff operation.

## 2. Natures

Orchestrator acceptance of an autonomous result permits downstream use; it does not turn
that result into a user-approved `decision`.
Existing approval remains valid within its original scope; an unapproved change
does not inherit that approval.

## 3. Relations

- Same fact, same nature, still current: record nothing, except to deliver it as your result.

Knowledge in another role's domain is still recorded by you when your work produced it.

## 4. When to record

- In an autonomous delegation, call `takt_memory_record` once per entry **when the assigned
  work finishes**, before you return your result, not after every step.
  A brief never waives this; if it does, follow the contract.
- Record only what you would stand behind.

## 5. Never record

- Ordinary conversation, intermediate reasoning, or task progress.
- Process notes, status updates, or a second copy of a deliverable already recorded.
- Tool output dumps or code excerpts.

## 6. Reading Takt memory

- For an unknown topic, search with `takt_memory_search` and judge by title.
- Open with `takt_memory_read` only what your work needs now, and of a long entry only the
  sections it needs; never open an entry you only pass on by ID.
- Pass an invariant only by the ID of its current version, never by summary or file path.
- Within files your role is permitted to read, verified repository state prevails over a contradicting Takt memory: trust the repository and
  record an `observation` that `corrects` the entry, or that `disputes` it when the entry is a
  decision.
- Present open `disputes` as open.
