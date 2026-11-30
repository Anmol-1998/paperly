# ADR 0002: Start with explicit PostgreSQL access

- Status: accepted for Phase 0
- Date: 2026-08-22

## Context

Anmol initially proposed pgx plus an ORM where needed. Two persistence styles would increase concepts, transaction handling paths, and review surface.

## Decision

Start with `pgx/v5` and handwritten parameterized SQL. Introduce neither an ORM nor generated queries until a concrete pain point is observed. Interfaces will appear at boundaries requiring substitution, not around every repository.

## Invalidating conditions

Reconsider typed query generation if manual row scanning creates repeated defects or schema changes become costly. Consider an ORM only if a real workflow benefits enough to outweigh hidden SQL and transaction behavior.

## Verification

Track query defects, mapping repetition, query-plan visibility, and transaction-test ergonomics through the catalogue and ordering phases.
