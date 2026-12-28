# Find your way around the code

Read this once, with the code open next to it. It takes about 20 minutes. When something is broken, go to [DEBUGGING.md](DEBUGGING.md).

## The whole shop in five lines

1. `cmd/web/main.go` reads the settings, opens the database and starts the web server.
2. `internal/platform/httpserver/server.go` has every address of the shop, in `Handler()`. **Start every search there.**
3. Each address runs one Go function, its handler. The handlers sit next to `server.go`, one file for each subject.
4. A handler runs SQL directly, then fills in a page from `web/templates/`.
5. `migrations/` holds every table, in the order they were made.

There is no hidden magic: no ORM, no framework, no code made by a tool. If a page shows it, a handler put it there, and you can find it by searching.

## Follow one order

Open each file as you read. This one path touches most of what the shop does.

| Step | Where | What to notice |
|---|---|---|
| 1. The customer presses "Place order" | `web/templates/checkout.html` | The form sends `POST /checkout` with a hidden `idempotency_key` |
| 2. The address is matched | `Handler()` in `server.go` | `requireUser(verifyCSRF(checkout))`: three checks, from the outside in |
| 3. Every request passes these first | `requestContext()`, `bodyLimit()`, `loadUser()` in `server.go` | The request ID, the size limit, who is signed in |
| 4. The form is checked | `checkout()` in `commerce.go` | The same key twice shows the first order again, so a double tap cannot buy twice |
| 5. The order is made | the rest of `checkout()` | Stock rows are locked in SKU order. The price is read again here, never taken from the browser |
| 6. Stock is held, not removed | the same transaction, table `inventory_stock` | `reserved` goes up. `on_hand` stays |
| 7. The customer sees it | `orderDetail()` in `commerce.go` | It asks for the order number *and* the user, so nobody can open another person's order |
| 8. The owner moves it on | `adminOrderUpdate()` in `admin.go` | `validOrderTransition()` decides which step may follow which |
| 9. A cancelled order gives its stock back | `releaseOrderReservations()` in `commerce.go` | Once, however many times it is asked |

Then answer these without looking: what happens if two people buy the last pen at once? What if one person presses the button twice? The answers are `TestConcurrentCheckoutDoesNotOversell` and `TestCheckoutIsIdempotentAndCancellationReleasesReservationOnce`.

## Where things live

All of these are in `internal/platform/httpserver/`.

| Subject | File |
|---|---|
| Addresses, sign-in checks, security headers | `server.go` |
| Home page, search, product page | `storefront.go` |
| Cart, checkout, a customer's orders | `commerce.go` |
| Register, sign in, too many tries | `auth.go`, `rate_limit.go` |
| Owner's pages | `admin.go` |
| Privacy, terms, contact | `site.go` |
| The log and the counters at `/metrics` | `observability.go` |

Outside that folder: settings from the environment in `internal/platform/config/config.go`, the database connection in `internal/platform/database/database.go`.

## The tables that matter most

| Table | Holds | Made in |
|---|---|---|
| `products`, `skus`, `sku_prices` | A product, its options, their prices in paise | `migrations/00002_catalog.sql` |
| `inventory_stock` | `on_hand` and `reserved`. What can be sold is the difference | `migrations/00002_catalog.sql` |
| `users`, `user_sessions`, `carts`, `cart_items` | Accounts and carts | `migrations/00008_accounts_and_orders.sql` |
| `orders`, `order_items` | Orders. Names and prices are copied in, so later changes never alter them | `migrations/00008_accounts_and_orders.sql` |
| `audit_events` | Who did what, and when | `migrations/00008_accounts_and_orders.sql` |

## Find the code behind anything you see

`git grep` searches only this project's files, so it is quick and needs nothing installed.

| You have | Search for it like this |
|---|---|
| An address, `/cart/items` | `git grep -n "/cart/items" -- '*.go' '*.html'` |
| Words on a page | `git grep -n "Where should we send it" -- web internal` |
| An error message | `git grep -n "Checkout unavailable"` |
| A function, and who calls it | `git grep -n "loadCart("` |
| A table, and who changes it | `git grep -nE "(INSERT INTO|UPDATE) orders" -- internal` |
| A test for something | `git grep -n "^func Test" -- internal` |

In VS Code: `Ctrl+Shift+F` searches everything, `F12` jumps to a function, `Shift+F12` lists who calls it, `Alt+Left` goes back. On a Mac use `Cmd` for `Ctrl` in the first one, and `Ctrl+-` to go back. On a phone, open the repository on github.com, sign in and use its search box.

## Change something safely

1. Make a branch: `git switch -c what-i-am-doing`.
2. Find the test closest to your change and run only that one ([how](DEBUGGING.md#run-one-test)).
3. Write the test for your change first, and watch it fail.
4. Change the code until it passes.
5. Run `make check`, then open the changed page in a browser.
6. A table change is always a new file in `migrations/`, never an edit to an old one.

Why the shop is built this way is in [decisions](decisions/).
