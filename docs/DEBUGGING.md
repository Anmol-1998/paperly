# Find out what went wrong

Everything here works without an AI tool. If you use one, see [the last part](#with-an-ai-tool).

## The method

1. **Make it happen again.** Write down the exact steps. If you cannot repeat it, read the log first.
2. **Read the whole error**, from the first line.
3. **Say what you expect** and what happens instead, in one sentence.
4. **Cut the path in half.** Was the data already wrong in the database? Then the page is fine, and the code that saved it is not.
5. **Change one thing at a time**, and put it back if it did not help.
6. **Write a test** that fails because of the bug. Then fix it.

## 1. Read the log

```sh
docker compose logs -f web
```

Every page view writes one line, and a failed one says why:

```json
{"level":"ERROR","msg":"http request","request_id":"9f2c…","method":"GET","path":"/orders/PPR-1","status":500,"duration_ms":3,"reason":"Unable to load order"}
```

If the database refused something, there is a line just before it with the same `request_id`. `at` is the line of Go that asked:

```json
{"level":"WARN","msg":"database query failed","request_id":"9f2c…","at":"commerce.go:314","sql":"SELECT …","error":"ERROR: column … does not exist"}
```

The browser has the same number: open the developer tools (`F12`), choose Network, click the page and look for `X-Request-ID`. Then show only that page view:

```sh
docker compose logs web | grep 9f2c
```

Useful searches: `grep '"level":"ERROR"'`, `grep '"status":5'`, `grep "database query failed"`.

A few failed queries are normal and handled, such as the second of two orders with the same key.

## 2. See everything a page asks the database

Put `LOG_SQL=true` in `.env`, run `docker compose up -d`, and open the page once. Each query is logged with its line of Go and its time. This is also the quickest way to learn what a page does. Customers' details are never written, only `$1`, `$2`.

## 3. Look in the database

```sh
docker compose exec postgres psql -U stationery stationery
```

`\dt` lists the tables, `\d orders` shows one, `\q` leaves. Reading is always safe. To try a change, type `BEGIN;` first and `ROLLBACK;` after.

```sql
-- What happened to an order?
SELECT e.created_at, e.action, u.email FROM audit_events e
LEFT JOIN users u ON u.id = e.actor_user_id
JOIN orders o ON o.id = e.entity_id AND e.entity_type = 'order'
WHERE o.order_number = 'PPR-…' ORDER BY e.id;

-- Is the held stock right? Every row here is a problem.
SELECT s.sku_code, i.on_hand, i.reserved, COALESCE(sum(oi.quantity), 0) AS in_open_orders
FROM inventory_stock i JOIN skus s ON s.id = i.sku_id
LEFT JOIN (order_items oi JOIN orders o ON o.id = oi.order_id AND o.status IN ('placed', 'processing')) ON oi.sku_id = i.sku_id
GROUP BY s.sku_code, i.on_hand, i.reserved
HAVING i.reserved <> COALESCE(sum(oi.quantity), 0);

-- Which emails are stuck?
SELECT * FROM outbox_emails WHERE sent_at IS NULL ORDER BY id DESC LIMIT 10;

-- Is something waiting for a lock?
SELECT pid, state, wait_event_type, left(query, 80) FROM pg_stat_activity WHERE datname = current_database();
```

## 4. Stop the program and look inside

A breakpoint pauses the program on a line, so you can read every value.

**In VS Code:** install the "Go" extension, run `docker compose up -d migrate`, click left of a line number to add a red dot, then press `F5` and choose **Shop**. Open http://127.0.0.1:8080 and do the thing. `F10` runs one line, `F11` goes into a function, `F5` carries on. Stop the shop in Docker first (`docker compose stop web`), because both use port 8080.

**In a terminal:**

```sh
go install github.com/go-delve/delve/cmd/dlv@latest
dlv test ./internal/platform/httpserver -- -test.run TestCheckoutIsIdempotent
```

Then type `break placeOrder`, `continue`, `args`, `next`, `print items`, `stack` and `quit`.

## Run one test

Tests that need a database are skipped unless you name one. Give them their own, so your shop's data stays as it is:

```sh
docker compose up -d migrate
docker compose exec postgres createdb -U stationery stationery_test
export DATABASE_URL='postgres://stationery:change-me@127.0.0.1:5433/stationery_test?sslmode=disable'
go run ./cmd/migrate up
go test ./internal/platform/httpserver -run TestCheckoutIsIdempotent -v
```

`-run` takes the start of a name. Add `-race` for anything that happens at the same time, and `-count=20` for a test that fails only now and then.

## When it says…

| Message | Usual reason |
|---|---|
| `connect to database` … `lookup postgres` | You run the shop outside Docker, where the database is `127.0.0.1:5433`, not `postgres:5432` |
| `address already in use` | The shop already runs in Docker: `docker compose stop web` |
| `pattern matches no files: web/templates/*.html` | Start it from the project's main folder |
| `relation … does not exist` | The tables are not made yet: `make migrate-up` |
| `render template` | A page uses a name that its data does not have. The log line names the page |
| `Invalid security token` | The form lacks `csrf_token`, or you signed in again in another tab |
| `This quantity is not available` | `on_hand - reserved` is too small. Look at `inventory_stock` |
| A change to a page does not show | Templates are read when the shop starts. Start it again |

## Ask Git

```sh
git log --oneline -15                                                      # what changed lately
git log -L :placeOrder:internal/platform/httpserver/place_order.go         # every change to one function
git log -S "errCouponGone" --oneline                                       # when some words came or went
git blame -L 38,60 internal/platform/httpserver/place_order.go             # who last changed each line
git show 1a2b3c4                                                           # one change in full
git diff                                                                   # what you changed and have not saved
```

**It worked last week.** Let Git find the change that broke it. It tries the middle version, then the middle of what is left:

```sh
git bisect start
git bisect bad                      # this version is broken
git bisect good 1a2b3c4             # this one worked
git bisect run go test ./internal/platform/httpserver -run TestMoney
git bisect reset                    # always finish with this
```

**Undo.** `git restore FILE` drops your unsaved change to a file for good. `git stash` puts changes aside and `git stash pop` brings them back. `git revert 1a2b3c4` undoes a shared change with a new one. `git reflog` finds commits that you think are lost.

## Practise

Each has one right answer. Do them without an AI tool, then undo with `git restore .`

1. In `placeOrder()`, change `x.OnHand-x.Reserved` to `x.OnHand`. Guess which test fails, then run the tests.
2. In `loadCart()`, misspell one column. Open the cart and find the exact line from the log alone.
3. See a lock. Put a product in your cart and open the checkout page. In `psql`, type `BEGIN; SELECT * FROM inventory_stock FOR UPDATE;` and leave it open. Press "Place order": the page waits. In a second `psql`, run the last query of part 3 and find who is waiting. Type `ROLLBACK;` in the first one, and the order goes through.

## With an AI tool

[AGENTS.md](../AGENTS.md) gives AI tools this project's rules and commands. Claude Code, Codex, Cursor and Copilot can read it from the project's main folder. Ask for evidence, not only an answer:

- "Which file and line handle `POST /checkout`? List the functions in order."
- "Here is the log line. Name the three most likely causes, and how to check each. Do not change anything yet."
- "Write a test that fails because of this bug. Stop there."

Then check it yourself: open the lines it names, run the test, and read `git diff` before you commit. If you cannot explain the change, do not keep it.
