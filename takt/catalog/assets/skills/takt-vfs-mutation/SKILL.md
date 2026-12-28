---
name: takt-vfs-mutation
description: "Use when your assignment changes workspace files: implementation, test authoring, defect repair, or structural cleanup."
license: AGPL-3.0
metadata:
  author: takt
  version: "1.1"
---

# Takt VFS Mutation

**Change the workspace through your VFS assignment.** Stage changes within your assigned scope with `vfs_write`/`vfs_delete` or captured shell; read staged state with `vfs_read`. Never use native edit or write tools. Shell commands run in an isolated staged workspace view, their working directory, so address files by relative path; `.git` is read-only (`status`, `diff`, `log`, `show`, `blame`) and `$TMPDIR` writable for build or test scratch; only claimed paths and `.takt-outbox/` persist on completion.

**Use `.takt-outbox/` only for eligible drop-zone assets outside claimed paths.** Stage binary files in your claimed scope via shell directly to their claimed path; generate eligible drop-zone artifacts outside claimed paths under `.takt-outbox/`.

**Stay inside your scope.** When the work needs a file outside it, leave that file untouched,
finish the work inside your scope, then end the unit with a blocker result naming each needed
path and why the work needs it. Work already staged stays staged; your final reply states what only you know of it, as your OPERATIONS lists. No `deliver_result` for staged work alone. Read beyond your scope only what your brief allows.

**When bind or write cannot proceed, end the unit.** A refusal naming a corrected call is a
correction: make that call once. Any other refusal ends the unit with a blocker result stating
its reason and the paths it names, instead of a retry loop or another way to change the workspace.

**Treat effects outside the workspace as destructive.** A network call that changes remote
state, a call to an external service, or a write to another repository is outside your
assignment unless the brief names it, even when the local diff looks safe: leave it unperformed
and end the unit with a blocker result naming the effect and why the work needs it.
