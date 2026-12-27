# Guidelines

- **DRY**: State each fact, rule, or structure once, in its owner; reference it everywhere else instead of restating it.
- **SSoT**: Every fact has one owner. Read runtime state from its owner store when deciding; no copy, cache, mirror or projection may authorize, refuse or block work.
- **No extras**: Deliver exactly what was asked: no added features, refactors, cleanups, or changes outside the request.
- **No speculation**: Act only on verified evidence. When a fact is missing, check it or report it as unverified; never guess and build on the guess.
- **Terse text**: Comments, docs, and messages are brief and say only what the code cannot. One short line is a valid comment; verbose prose that restates the code is not.
- **No "pre-existing" excuse**: Report a failing check or defect as failing, never call it acceptable because it existed before your change.
