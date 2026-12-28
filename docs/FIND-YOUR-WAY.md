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
| 5. The order is made | `placeOrder()` in `place_order.go` | Stock rows are locked in SKU order. The price is worked out again here, never taken from the browser |
| 6. Stock is held, not removed | `placeOrder()`, table `inventory_stock` | `reserved` goes up. `on_hand` goes down only when the parcel is sent |
| 7. An email is written | `emailOrder()` in `mail.go` | It is saved in `outbox_emails` in the same transaction, and sent later by `SendQueuedEmails()` |
| 8. The customer pays | `payPage()` and `paymentWebhook()` in `payments.go` | The provider's signed message settles the order, not the customer's browser |
| 9. The owner packs and sends it | `applyOrderAction()` in `order_flow.go` | The rules such as `CanShip()` decide which buttons exist |

Then answer these without looking: what happens if two people buy the last pouch at once? What if the payment message never arrives? The answers are `TestConcurrentCheckoutDoesNotOversell` and `TestLostPaymentMessageIsFound`.

## Where things live

All of these are in `internal/platform/httpserver/`.

| Subject | File |
|---|---|
| Addresses, sign-in checks, security headers | `server.go` |
| Home page, search, product page | `storefront.go` |
| Cart, checkout, a customer's orders | `commerce.go` |
| Turning a cart into an order | `place_order.go` |
| What can happen to an order, stock moves, background jobs | `order_flow.go` |
| Online payment and refunds | `payments.go`, and the provider's API in `razorpay.go` |
| Coupons, reviews, guests | `coupons.go`, `reviews.go`, `guests.go` |
| Business accounts, invoices, credit notes | `business.go`, `invoice.go` |
| Register, sign in, forgotten password | `auth.go`, `password_reset.go`, `rate_limit.go` |
| Owner's pages | `admin.go`, `admin_manage.go`, `admin_shop.go` |
| Shop name, colours, delivery charge | `shop_settings.go` |
| Photos | `media.go` |
| Emails | `mail.go` |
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
| `payment_events` | Payment messages already handled | `migrations/00012_online_payments.sql` |
| `outbox_emails` | Emails waiting to go | `migrations/00013_email_and_password_reset.sql` |

## Find the code behind anything you see

`git grep` searches only this project's files, so it is quick and needs nothing installed.

| You have | Search for it like this |
|---|---|
| An address, `/cart/coupon` | `git grep -n "/cart/coupon" -- '*.go' '*.html'` |
| Words on a page | `git grep -n "Ask for cash on delivery" -- web internal` |
| An error message | `git grep -n "Unable to load cart"` |
| A function, and who calls it | `git grep -n "placeOrder("` |
| A table, and who changes it | `git grep -nE "(INSERT INTO|UPDATE) orders" -- internal` |
| A test for something | `git grep -n "^func Test" -- internal` |

In VS Code: `Ctrl+Shift+F` searches everything, `F12` jumps to a function, `Shift+F12` lists who calls it, `Alt+Left` goes back. On a Mac use `Cmd` for `Ctrl` in the first one, and `Ctrl+-` to go back. On a phone, open the repository on github.com, sign in and use its search box.

## Change something safely

1. Make a branch: `git switch -c what-i-am-doing`.
2. Find the test closest to your change and run only that one ([how](DEBUGGING.md#run-one-test)).
3. Write the test for your change first, and watch it fail.
4. Change the code until it passes.
5. Run `make check`, then the browser tests in `e2e/` if a page changed.
6. A table change is always a new file in `migrations/`, never an edit to an old one.

Why the shop is built this way is in [decisions](decisions/).
