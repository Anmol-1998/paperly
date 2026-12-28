# Instructions for AI coding tools

A stationery shop: one Go program, PostgreSQL, HTML pages made on the server. Read `docs/FIND-YOUR-WAY.md` for the map and `docs/DEBUGGING.md` for logs, breakpoints and tests. Read `docs/decisions/` before changing how something is built.

## Commands

| To | Run |
|---|---|
| Start everything | `docker compose up --build` |
| Check format, code and tests | `make check` |
| Run one test | `go test ./internal/platform/httpserver -run TestName -v` |
| Test at the same time | `make test-race` |
| Make the tables | `make migrate-up` |
| Browser tests | `DATABASE_URL=… e2e/run.sh 1` |
| Check that the guides name real files | `python3 docs/check_guides.py` |

Tests that need PostgreSQL are skipped without `DATABASE_URL`. A run that skipped them proves little: say so. Point it only at a local test database.

## Where to start

- Every address is in `Handler()` in `internal/platform/httpserver/server.go`. Handlers are in the same folder, one file for each subject.
- SQL is written in the handlers. There is no ORM and no separate layer for it. Do not add one.
- Pages are in `web/templates/`. They are read once, at start.

## Rules that must not break

- Money is a whole number of paise (`…_minor`). Never use a decimal type for it.
- Prices, totals and roles come from the database, never from the form.
- Stock changes only inside a transaction that has locked the rows. Keep locking them in SKU order.
- Every form that changes something needs `verifyCSRF`, and `requireUser` or `requireAdmin`.
- Only a signed message from the payment provider, or its own API, marks an order paid.
- All SQL values go in as `$1`, `$2`. Never build SQL from text.
- Never log customers' details, passwords, tokens or payment data.
- A table change is a new file in `migrations/` with a working `Down` part. Never edit an old one.

## How to work here

1. Say which files and lines you looked at before you explain a cause.
2. For a bug, write a failing test first. Do not change a test to make it pass, unless the owner agrees that the rule changed.
3. Keep the change small. Do not rename or tidy other code on the way.
4. Run `make check` with a database, and report what you ran and what you did not.
5. Add no dependency, service or JavaScript framework without asking.
6. Do not commit, push, or run anything against a database that is not local, unless asked.
7. If you move or rename a file or function that the guides name, update the guides.
