# Paperless — Stationery Shop

Paperless (first called Paperly) is a production-oriented stationery storefront and operations application built as a Go/PostgreSQL modular monolith. It serves accessible, responsive HTML with minimal browser-side complexity and demonstrates transactional commerce, secure account management, authorization, catalogue operations, and realistic inventory behavior.

The shop is called "Paperless" until you change it under Admin, Shop look. The included products and prices are samples. Online payment is off until Razorpay keys are configured. To put it online, follow [`docs/GO_LIVE.md`](docs/GO_LIVE.md).

## Delivered product

### Customer experience

- Responsive storefront with product search, category browsing, and filter-preserving pagination
- Product detail pages with live variant prices and availability
- Email/password registration and sign-in
- Guest checkout with an email address only; making an account later keeps the orders
- Persistent customer carts, and coupon codes
- Reviews from people who received the product, shown after the shop has read them
- Quantity validation against current stock
- Checkout with delivery details, idempotent submission, and immutable order-item snapshots
- Customer-owned order history and order details
- Online payment through Razorpay, or cash on delivery when an administrator approves it
- Names printed on pouches and diaries, order emails, password reset and feedback
- Business accounts with wholesale prices, purchase order numbers and GST invoices, with credit notes for refunds

### Administration

- Separate server-enforced `admin` and `customer` roles
- Operations dashboard with catalogue, order, customer, and low-stock indicators
- Operations order queue with controlled fulfilment transitions and cancellation reservation release
- Catalogue list and product editing
- Draft product onboarding with category, brand, first SKU, price, and initial inventory
- Explicit draft/published/archived lifecycle
- Inventory editing that cannot reduce stock below existing reservations
- Shop name, text, colours, lettering, logo and pictures editable without a deployment
- Photo upload, product options, categories, brands, customers and feedback
- Products and options can be added, edited, hidden and deleted; anything already ordered is kept but hidden
- Orders for phone and shop customers, and delivery corrections until a parcel is sent
- Coupons with a percentage or amount, a smallest order, a limit and a last day
- Cash on delivery approval, cash recording, returns and online refunds
- Audit events for product, inventory, and order status changes

### Engineering and security

- PostgreSQL-backed sessions; only SHA-256 token digests are stored
- Password hashing with bcrypt
- `HttpOnly`, `SameSite=Lax`, and production-configurable `Secure` cookies
- CSRF tokens on authenticated state changes
- Server-side ownership and role checks
- CSP, clickjacking, MIME-sniffing, referrer, and browser-permission headers
- Parameterized SQL with `pgx/v5`
- Transactional checkout with deterministic row locking to prevent overselling
- Per-user idempotency keys for duplicate checkout submissions
- Database-backed integration tests for cart limits, checkout idempotency, concurrent inventory contention, and cancellation release
- Liveness/readiness endpoints, structured logs, request IDs, timeouts, and graceful shutdown
- Prometheus-compatible process/request metrics at `/metrics`
- Signed, repeat-safe payment webhooks and refunds that cannot run twice
- Razorpay is asked about payments whose message never arrived, and always before an unpaid order is cancelled
- Uploaded photos are re-encoded, which removes hidden location data
- Basic per-process rate limiting for registration and login attempts
- Configurable store identity, support details, shipping threshold, and delivery charge
- Privacy, terms, shipping/returns, and contact pages ready for client wording review
- Reversible Goose migrations, Docker image, Compose development environment, and CI

## Architecture

The system is intentionally a modular monolith. PostgreSQL is the source of truth for accounts, catalogue, inventory, carts, and orders. Checkout locks selected inventory rows in SKU order and commits the order, its line snapshots, reservations, and cart clearing atomically.

Distributed infrastructure is intentionally absent. Redis, Kafka, Elasticsearch, Kubernetes, microservices, and a JavaScript SPA would add operational failure modes without solving a demonstrated requirement at this stage.

Important decisions live in [`docs/decisions/`](docs/decisions/).
The client and production handoff sequence is in [`docs/PRODUCTION_RUNBOOK.md`](docs/PRODUCTION_RUNBOOK.md).

## Working on the code

Start with [find your way](docs/FIND-YOUR-WAY.md), and use [find out what went wrong](docs/DEBUGGING.md) when something breaks. AI tools read [AGENTS.md](AGENTS.md).

## Demo

[Watch the video](demo/paperless-demo.mp4) (2 minutes) or [read it step by step](demo/README.md): one order from the shop to the doorstep, as the customer and as the owner.

## Clickable preview

[docs/preview](docs/preview/README.md) holds a one-file mock-up of the customer and admin pages. It opens in any browser without running the application.

## Requirements

- Go 1.27.1 or newer
- PostgreSQL 16
- Docker with Compose (recommended)

## Local setup

```bash
cp .env.example .env
```

Set a development administrator in `.env`:

```dotenv
ADMIN_EMAIL=admin@example.com
ADMIN_PASSWORD=replace-with-at-least-12-characters
ADMIN_NAME=Store Administrator
```

Then start the complete stack:

```bash
docker compose up --build
```

Open `http://127.0.0.1:8080`. PostgreSQL is exposed to the host at `127.0.0.1:5433` to avoid a common collision with a local PostgreSQL instance.

The administrator is created or promoted during startup. Existing passwords are not overwritten on later boots. Remove the bootstrap credentials from the runtime environment after the first successful deployment.

## Configuration

| Variable | Required | Default | Purpose |
|---|---:|---|---|
| `DATABASE_URL` | yes | — | PostgreSQL connection string |
| `APP_ENV` | no | `development` | Runtime environment label |
| `HTTP_ADDR` | no | `:8080` | Listen address |
| `SHUTDOWN_TIMEOUT` | no | `10s` | Graceful shutdown deadline |
| `COOKIE_SECURE` | production | `false` | Must be `true` behind HTTPS |
| `SEED_DEMO_DATA` | no | true outside production | Must be `false` in production; migration cleanup fails closed if fixture orders exist |
| `UNPAID_ORDER_HOLD` | no | `24h` | Unpaid online orders are cancelled after this time and their stock is released |
| `PAYMENT_MODE` | no | `manual` | `manual` or `razorpay`; production needs `razorpay` |
| `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET`, `RAZORPAY_WEBHOOK_SECRET` | with razorpay | — | Payment keys, from the environment only |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | no | — | Email sending; off until `SMTP_HOST` is set |
| `TRUST_PROXY` | no | `false` | `true` only behind your own reverse proxy |
| `LOG_SQL` | no | `false` | `true` writes every database query to the log, without its values |
| `STORE_NAME` | no | `Paperless` | Customer-facing store name |
| `STORE_TAGLINE` | no | — | Customer-facing tagline |
| `STORE_DESCRIPTION` | no | — | Default page/meta description |
| `SUPPORT_EMAIL` | no | — | Customer support email |
| `SUPPORT_HOURS` | no | — | Customer support hours |
| `BUSINESS_NAME` | no | — | Legal/business name shown in the footer |
| `BUSINESS_ADDRESS` | no | — | Business address shown on contact information |
| `STORE_URL` | no | local URL | Public canonical URL for deployment configuration |
| `LEGAL_LAST_UPDATED` | no | current demo date | Date shown on information pages |
| `FREE_SHIPPING_THRESHOLD_MINOR` | no | `99900` | Free-delivery threshold in paise |
| `SHIPPING_FLAT_RATE_MINOR` | no | `7900` | Delivery charge below the threshold in paise |
| `ADMIN_EMAIL` | no | — | First-run administrator email |
| `ADMIN_PASSWORD` | with email | — | First-run password; minimum 12 characters |
| `ADMIN_NAME` | no | `Store Administrator` | First-run administrator name |

Never use the example database password or commit real secrets. In production, inject secrets through the hosting platform and terminate TLS at a trusted reverse proxy or load balancer.

## Checks

```bash
make check
make test-race
DATABASE_URL=postgres://... e2e/run.sh 3   # browser tests, three times
docker build .
```

Apply or roll back one migration:

```bash
make migrate-up
make migrate-down
```

Verify a full rollback and re-apply cycle against a disposable database:

```bash
make migrate-reset
```

The production image contains both `/app/bin/web` and `/app/bin/migrate`; run the migration binary as a release job before starting the web process.

Runtime probes:

- `GET /healthz` confirms the process is alive.
- `GET /readyz` confirms PostgreSQL is reachable.
- `GET /metrics` exposes process/request counters for a monitoring scraper.

## Client-readiness validation

After configuring `.env`, run the reproducible client-review gate:

```bash
make client-check
```

This builds the real container toolchain, applies migrations to PostgreSQL, runs all tests with the race detector (including database-backed commerce and concurrency tests), starts the application, and verifies the storefront, login page, liveness, readiness, and security headers. It leaves the stack running at `http://127.0.0.1:8080` for the manual browser acceptance sequence in [`docs/PRODUCTION_RUNBOOK.md`](docs/PRODUCTION_RUNBOOK.md).

## Production deployment checklist

The application is repository-complete for staging and client review. The items below require real client decisions, accounts, infrastructure, or approval; they cannot be truthfully completed with invented values.

1. Provision PostgreSQL 16 with backups, encryption, restricted network access, and a least-privileged application role.
2. Set a strong `DATABASE_URL`, `APP_ENV=production`, `SEED_DEMO_DATA=false`, and `COOKIE_SECURE=true` through a secret manager. Production startup refuses demo-data seeding.
3. Run migrations as a release job before shifting traffic.
4. Serve only through HTTPS and retain the application security headers.
5. Run multiple instances only after confirming the deployment platform routes health checks correctly; sessions are database-backed and support horizontal instances.
6. Add log aggregation, error alerting, database saturation alerts, latency dashboards, and backup-restore testing.
7. Add Razorpay test keys, complete the checks in `docs/GO_LIVE.md`, then switch to live keys.
8. Replace demonstration images, support address, contact details, privacy terms, returns policy, shipping zones, tax/GST treatment, and seeded merchandise with approved client content.
9. Connect fulfilment operations: courier/serviceability rules, delivery estimates, packing workflow, cancellation/return/refund handling, customer notifications, and an owner for the admin queue.
10. Provision the production domain/DNS, HTTPS certificate, managed PostgreSQL, secret manager, least-privileged database role, encrypted backups, tested restore procedure, log aggregation, alerting, and database/HTTP dashboards.
11. Configure edge protections such as WAF/CDN/rate limits, request-size limits, and trusted proxy settings appropriate to the hosting platform. The built-in auth limiter is a local safety net, not a substitute for distributed edge controls.
12. Run load, concurrency, migration-up/down, backup-restore, security, and browser acceptance tests against staging and record measured results; do not invent performance claims.

## Data notes

Migrations `00003` and `00004` add development fixtures. The curated set uses real Indian-market names with illustrative prices and inventory. The large dataset contains clearly labelled synthetic products for pagination and query tests. Generated category images are brand-neutral and live under `web/static/images/products`.

Development fixtures must never be represented as a real, purchasable client catalogue.

## Current boundary

A public launch still needs your own products, reviewed policy pages, a Razorpay account, an email provider, a server and a domain. Features that are not built are listed at the end of `docs/GO_LIVE.md`.
