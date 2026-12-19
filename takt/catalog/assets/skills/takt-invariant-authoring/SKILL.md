---
name: takt-invariant-authoring
description: "Before authoring a deliverable you will record in Takt memory. The generic
  skeleton for a document that matches none of your role's recognized types, and how many
  documents one result needs — never an arbitrary length cut of one document."
license: AGPL-3.0
metadata:
  author: takt
  version: "1.0"
---

# Takt Invariant Authoring

Shapes the document(s) a planning result becomes, before the general Takt memory contract and your
own `takt-memory-<role>` skill govern how you record them. Your own skill lists the document
types your role recognizes; this one covers what's shared across all of them.

## When nothing recognized fits

Still a real document, never improvisation: `references/generic-artifact.md` holds the
section skeleton to use.

## How many

One recognized type, or this generic skeleton, covers it → one document per subject its consumers
decide on separately, such as each story's behavior or the shared contract apart from each module's,
so each later lane reads only what it decides against. Content spanning
two or more distinct types — an architecture decision and its interface contract, say — is
one document per type, each authored and recorded on its own. Never cut a document to keep it
short; it stays complete, holding only your role's decisions, never what a later
lane produces from them.
