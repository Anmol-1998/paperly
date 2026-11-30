# ADR 0003: First-come-first-served inventory policy

- Status: proposed; enforcement mechanism undecided
- Date: 2026-08-22

## Context

When stock is limited, the business policy is first come, first served. This policy does not itself prevent concurrent transactions from both observing available stock.

## Decision

Bidding is outside the commerce scope. Before Phase 2, compare PostgreSQL row locking, conditional atomic updates, and optimistic versioning. Select the mechanism only after defining reservation lifetime, order state transitions, and the concurrency test.

## Falsification probe

Submit more simultaneous checkout attempts than available units and prove committed reservations never exceed stock. Include timeouts, retries, duplicate submissions, and transaction rollback.
