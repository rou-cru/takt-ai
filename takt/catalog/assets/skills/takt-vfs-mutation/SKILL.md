---
name: takt-vfs-mutation
description: "Use when your assignment changes workspace files: implementation, test authoring, defect repair, or structural cleanup."
license: AGPL-3.0
metadata:
  author: takt
  version: "1.1"
---

# Takt VFS Mutation

Governs how an executing specialist changes the workspace, and what counts as a destructive
action needing the same confirmation as one.

**Change the workspace through your VFS assignment.** Stage every file VFS can carry — text, code, and shell-captured binaries in your assigned scope — with `vfs_write`/`vfs_delete` or captured shell, and read your staged view with `vfs_read`. Never use native edit or write tools for VFS-compatible files or claimed paths.

**Use `.takt-outbox/` only for VFS-incompatible generated assets.** When a generated artifact required by the task (such as an incompatible multimedia asset) cannot be staged through VFS, write it exclusively under `.takt-outbox/` and report those exact paths in your delivery for orchestrator review and promotion. Never place VFS-compatible code, text, or claimed-scope files in `.takt-outbox/`.

**Stay inside your scope.** When the work needs a file outside it, leave that file untouched,
finish the work inside your scope, then end the unit with a blocker result naming each needed
path and why the work needs it. Read beyond your scope only what your brief allows.

**When bind or write cannot proceed, end the unit.** A refusal naming a corrected call is a
correction: make that call once. Any other refusal ends the unit with a blocker result stating
its reason and the paths it names, instead of a retry loop or another way to change the workspace.

**Treat effects outside the workspace as destructive.** A network call that changes remote
state, a call to an external service, or a write to another repository is outside your
assignment unless the brief names it, even when the local diff looks safe: leave it unperformed
and end the unit with a blocker result naming the effect and why the work needs it.
