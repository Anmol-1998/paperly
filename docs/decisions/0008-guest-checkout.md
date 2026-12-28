# ADR 0008: Guest checkout

- Status: accepted
- Date: 2026-12-28

## Decision

A visitor who adds something to the cart without an account becomes a guest: a customer row without a password, and an ordinary session. Carts, stock, payment, invoices and reviews need no second path. At checkout a guest gives an email address, which is stored on the order.

Order emails to a guest carry a private link that opens the order on any device. When the guest makes an account or signs in, their cart, orders and reviews move to it, and the private links stop working. Guests who never ordered are deleted once their session has ended.

If the email address belongs to an account, nothing is said about it and nothing is attached to that account. Typing an address does not prove that it is yours.

## Trade-offs

The private link works like a key: whoever has the email can open that guest's orders. It never opens an account.

A coupon is meant to be used once per customer. A guest can get round that with another email address. Set a limit on the coupon if that matters.
