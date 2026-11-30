# ADR 0001: Begin as a modular monolith

- Status: accepted
- Date: 2026-08-22

## Context

The project must demonstrate production-style backend judgement without simulating scale it does not have. Its catalogue, inventory, checkout, order, and payment workflows need strong transactional boundaries.

## Decision

Use one deployable Go application with domain-oriented internal packages and PostgreSQL. Each module owns its handlers, use cases, domain rules, and data access where those layers are needed. A separate worker process may reuse the same modules when background jobs arrive.

## Alternatives

Microservices were rejected because they would add network failure modes, distributed transactions, deployment overhead, and duplicated operational work before a demonstrated need.

## Invalidating conditions

Reconsider this decision if independently scaling or deploying a boundary becomes necessary, team ownership makes a shared release unsafe, or measured workload isolation cannot be achieved inside the monolith.

## Verification

Review dependencies between modules, transaction boundaries, and deployment/runtime measurements after each major phase.
