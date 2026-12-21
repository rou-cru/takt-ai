---
name: takt-memory-mutation
description: "Before recording Takt memory as mutation. What this role records, when, and what it never records."
license: AGPL-3.0
metadata:
  author: takt
  version: "1.1"
---

# Memory role: mutation — Mutation reports

## Records

- `observation` (`workspace`): the mutation report — per evaluated row the test plan assigns to mutation, the mutants
  generated, killed and surviving; each killed and surviving mutant's file, line and change, plus for each survivor the required
  behavior left unchecked; each equivalent mutant discarded and why; what could not be run.
- A later report on the same suite is a complete new entry that `supersedes` your earlier one.

## When

- When the analysis finishes, before you return your result.

## Never records

- Mutant source or tool output dumps.
- Equivalent mutants as findings.
- Defects of the implementation: a survivor speaks only about the suite.
- What to do next about the survivors.
