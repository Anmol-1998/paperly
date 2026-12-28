# Putting the shop online

You need a domain name, a small Linux server (2 GB of memory is a sensible start) with Docker, a Razorpay account, and an email provider that offers SMTP.

## 1. Prepare

1. Point the domain's A record at the server. Open ports 80 and 443 only.
2. On the server, clone the repository and run `cp deploy/env.example deploy/.env && chmod 600 deploy/.env`.
3. Fill in `deploy/.env`. Use Razorpay **test mode** keys first.
4. In Razorpay, add a webhook to `https://YOUR-DOMAIN/webhooks/razorpay` with your webhook secret and these events: `payment.captured`, `payment.failed`, `order.paid`, `refund.processed`. Turn on automatic capture of payments.

## 2. Start

```bash
docker compose -f deploy/compose.yaml --env-file deploy/.env up -d --build
```

The app refuses to start in production without payment keys and secure cookies, and it removes all sample products. Sign in with the first admin account, then delete `ADMIN_EMAIL` and `ADMIN_PASSWORD` from `deploy/.env` and run the command again.

## 3. Fill in the shop

- Admin, Shop look: name, address, email, opening hours, colours, pictures and GSTIN.
- Admin, Categories: your own categories and brands.
- Admin, Products: your products with photos you are allowed to use, prices, stock, GST rate and HSN code. Confirm the rates with an accountant.
- Have someone responsible review the privacy, terms, and shipping and returns pages (`internal/platform/httpserver/site.go`).

## 4. Try it in test mode

Place an order and pay with a Razorpay test card. Check that it turns to paid, pack it, send it, open the invoice, and refund it. A credit note appears next to the invoice. Then ask for cash on delivery on another order, approve it, and record the cash. Check that each email arrives.

## 5. Go live

Swap in the live Razorpay keys, add the same webhook in live mode, and start again. Buy one cheap item with your own money and refund it.

## Every day

- For someone who calls or comes to the shop, use Admin, Orders, New order for a customer.
- Deleting a product or option that was ever ordered hides it instead, so past orders stay correct. Orders are cancelled, never deleted.
- The Admin overview lists what needs you: cash on delivery requests, orders to pack, cash to record and refunds due.
- Unpaid orders are cancelled after the time set under Shop look, and their stock goes back on sale. If a payment was started, Razorpay is asked first, so an order that was paid is not cancelled by mistake.
- New reviews wait under Admin, Reviews until you choose Show or Hide.
- Coupons are under Admin, Coupons. Turn one off to end it early.
- A refunded or returned order that had a tax invoice gets a credit note by itself. Have your accountant check the first one, and give them the month's invoices and credit notes for your GST return. Report a credit note by 30 November after the financial year of the sale, or before the yearly return is filed if that is earlier. This rule has changed before, so confirm it with them.

## Backups

A backup is saved to `deploy/backups` every day and 14 are kept. Copy that folder somewhere other than this server, because a backup on a lost server is lost too. It holds customer details, so keep the copies private.

Check that the newest backup really works, once a month:

```bash
docker compose -f deploy/compose.yaml --env-file deploy/.env exec backup sh /scripts/restore-check.sh
```

To bring back a backup after a disaster, stop the app, restore into an empty database, and start again:

```bash
C="docker compose -f deploy/compose.yaml --env-file deploy/.env"
$C stop web
$C exec backup createdb shop_restored
$C exec backup pg_restore --exit-on-error --no-owner --dbname=shop_restored /backups/FILE.dump
$C exec backup psql -d postgres -c "ALTER DATABASE shop RENAME TO shop_old" -c "ALTER DATABASE shop_restored RENAME TO shop"
$C start web
```

## Updating

```bash
docker compose -f deploy/compose.yaml --env-file deploy/.env exec backup sh /scripts/backup.sh
git pull
docker compose -f deploy/compose.yaml --env-file deploy/.env up -d --build
```

## Not included

Courier booking (it needs an account with a courier company; type the tracking number for now), refunds of part of an order, quotes, buying on credit, several buyers per business and staff roles with fewer rights.
