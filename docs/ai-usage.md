# AI usage and verification record

AI assistance is allowed for mechanical implementation, test suggestions, migration and documentation drafts, review suggestions, seed data, and edge-case discovery. Generated work is accepted only after review, relevant tests, and an explanation of the behavior and trade-offs.

## 2026-08-22 — Phase 0 foundation

- Used for: repository skeleton, configuration, HTTP lifecycle, health endpoints, PostgreSQL connection, migration runner, Compose, CI, tests, and documentation drafts.
- Verification required: formatting, vet, unit tests, race tests, migration up/down, container build, runtime health/readiness probes, and manual review.
- Human decisions: Go stack, modular monolith, per-module ownership, first-come-first-served inventory policy, independent repository path.
- Added requirement: sales or catalogue staff must be able to onboard products through a validated admin workflow without developer assistance.
- Corrected suggestion: using both pgx and an ORM was narrowed to pgx until evidence justifies another persistence style.
- Rejected/fixed mistake: the first runtime image copied the executable to `/app/web`, which collided with the `/app/web/templates` directory. The Compose build exposed it; the executable now lives at `/app/bin/web`.
- Environment finding: host port 5432 was already occupied. The project maps PostgreSQL to loopback port 5433 without modifying the existing service.
- Verification completed: Go 1.27 dependency resolution, formatting, `go vet`, race-enabled tests, container build, migration up/down/up, runtime page rendering, liveness, readiness, and readiness failure/recovery were exercised successfully.
