# Production boundary and external integrations

## Context

The repository can provide a complete staging/client-review commerce flow, but payment settlement, tax treatment, shipping serviceability, legal wording, notifications, and hosting all depend on client choices or external accounts.

## Decision

Keep the current checkout explicitly payment-pending and reject `PAYMENT_MODE=manual` when the web process is configured for production. Keep the provider-neutral `payment_events` ledger migration ready for a future signed/idempotent webhook adapter. Make client identity, support details, shipping values, and demo-fixture seeding configurable. Production migration mode removes development products and refuses to remove any fixture referenced by an order.

## Consequences

- A demo or staging deployment cannot be mistaken for a money-collecting storefront.
- The repository is useful for client review without inventing merchant credentials, tax rules, courier behavior, or legal approvals.
- A real launch still needs a selected payment provider and a shipped adapter that creates provider-side payment orders, verifies callbacks/webhooks, handles refunds, and reconciles state.
- Production migration runs should use a clean database before importing approved catalogue data; the fixture cleanup is a safety boundary, not a replacement for a data migration plan.
