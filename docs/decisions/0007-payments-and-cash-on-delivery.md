# ADR 0007: Payments and cash on delivery

- Status: accepted
- Date: 2026-12-26

## Decision

Customers pay online by default. Cash on delivery (COD) needs an administrator's approval for each order. Packing stays locked until an order is paid or approved for COD.

Stock is reserved when an order is placed, leaves the shelf when the parcel is sent, and returns when a parcel comes back. Unpaid orders are cancelled after a set time, 24 hours to start with.

The payment provider decides whether an order is paid. The browser's word is never enough: the server asks the provider or receives a signed webhook. Events may arrive twice, late, or out of order. A payment for an order that is already cancelled is recorded and shown to the administrator as a refund due.

A signed message can also get lost. Every minute the app looks for orders whose payment was started and is still open, and asks the provider about them: after five minutes at first, then less often as the order gets older. An order is not cancelled for being unpaid until the provider was asked after the hold time ended. If the provider cannot be reached for a whole day, the stock is released anyway, and a payment found later is shown as a refund due.

A refund locks the order row and calls the provider last, so two taps cannot refund twice and a failed refund changes nothing.

## Trade-offs

Refunding holds a database row lock during one network call of up to 12 seconds. This is acceptable for a rare administrator action.

If the provider makes a refund but the reply is lost, the order stays paid here until the provider's `refund.processed` event arrives.
