# Production handoff runbook

This runbook separates repository work from inputs that only the client or hosting provider can supply. The application deliberately stays in payment-pending mode until a real payment flow is selected and verified.

## Client acceptance inputs

Collect and approve these before replacing the defaults in `.env` and the development fixtures:

- final store name, logo, brand copy, legal/business name, registered address, support email, hours, phone, and public domain;
- approved product catalogue, SKU codes, prices, images, descriptions, categories, brands, and starting inventory;
- shipping zones, courier/serviceability rules, delivery estimates, delivery charge, free-shipping threshold, tax/GST treatment, and invoice requirements;
- privacy, terms, shipping/returns, cancellation, refund, and contact wording reviewed by the client’s responsible legal/business owner;
- payment provider, merchant account, settlement account, test credentials, production credentials, webhook secret, refund owner, and reconciliation owner;
- fulfilment owner and the process for processing, shipping, delivering, cancelling, returning, and refunding orders.

## Deployment sequence

1. Provision a managed PostgreSQL 16 database and a separate least-privileged application role. Keep migrations as a release step, not an application-startup side effect.
2. Inject `DATABASE_URL`, `APP_ENV=production`, `SEED_DEMO_DATA=false`, `COOKIE_SECURE=true`, a supported non-manual `PAYMENT_MODE` after its integration is shipped, admin bootstrap credentials for first boot only, and the approved store/shipping configuration through the platform secret/configuration manager. The current binary intentionally refuses to start in production while `PAYMENT_MODE=manual` is active.
3. Build the immutable image from the repository. Run `/app/bin/migrate up` from that image as a release job against the target database.
4. Start the web process behind HTTPS. Expose `/healthz` for liveness and `/readyz` for traffic readiness. Scrape `/metrics` and collect JSON logs with the request ID.
5. Remove the bootstrap admin credentials after the first successful administrator login. Confirm that the administrator password is not overwritten on later boots.
6. Configure database backups, retention, encryption, alerts, and a restore drill before accepting orders.

## Acceptance smoke test

Run `make client-check` first. It builds the application, runs race-enabled database integration tests, starts the Compose stack, and verifies the main HTTP probes. Then run this browser sequence against staging with approved test content:

1. Register a customer, sign in, sign out, and confirm invalid credentials are throttled.
2. Browse all categories, search, open a product, select a SKU, add it to the cart, and update quantity beyond available stock.
3. Submit checkout twice with the same request key and confirm only one order and one inventory reservation exist.
4. Try to view another customer’s order and open every admin URL as a customer; both must be denied.
5. As an administrator, create a draft product, edit its description, price, and stock, publish it, and confirm it becomes visible in the storefront.
6. Cancel a placed order as the customer and confirm its inventory reservation is released exactly once; repeat from admin and confirm an already-cancelled order cannot release it twice.
7. Confirm all support/legal links, image alt text, mobile layout, browser console, email address, prices, delivery charge, and payment disclosure match the approved client content.

## Explicit release blockers in this repository

- No payment provider is enabled. Checkout creates `payment_status = pending`; it must not be presented as a money-collecting flow.
- The legal and fulfilment pages contain safe review wording, not client-approved legal advice or final commercial policy.
- Development migrations include demonstration fixtures; load the approved catalogue and remove or isolate those fixtures before public launch.
- Email/SMS notifications, courier integration, tax invoice generation, and refund/reconciliation automation are not connected because their providers and business rules have not been supplied.
- Load, restore, browser, and production-network tests must run in staging/production-like infrastructure; sandbox validation cannot substitute for them.
