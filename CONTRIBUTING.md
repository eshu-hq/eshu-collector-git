# Contributing to eshu-collector-git

Thank you for contributing to `eshu-collector-git`.

## Local checks

This module uses Go `1.26.12` and CGO for tree-sitter C grammars
(`CGO_CFLAGS="-O2 -g -std=gnu17"`). Before opening a pull request, run:

```bash
make pre-push
make race
```

## Boundaries and code hygiene

- Do not import core `eshu` packages or database drivers (`pgx`, `pq`,
  `neo4j`, `database/sql/driver`). `depguard_test.go` enforces these
  boundaries and GA semver pins on `eshu-*` dependencies.
- Keep Go files at or under 500 lines and include
  `SPDX-License-Identifier: MIT` at the top of every source file.
- Package contracts live in each package's `doc.go`. Update it when behavior
  changes.
- Credentials belong exclusively in stdin `Request.Config`, never in argv,
  logs, errors, or tests.

## Pull requests

Keep pull requests focused, explain the behavioral change and verification
commands run, and make sure CI passes.
