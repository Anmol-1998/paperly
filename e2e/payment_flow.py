"""Online payment and refund, with a stand-in for Razorpay."""
import hashlib
import hmac
import json
import os
import time
import urllib.request
import uuid

from playwright.sync_api import sync_playwright

from common import ADMIN, BASE, create_product, expect, new_page, place_order, press, register, shot, sign_in, stock

FAKE = os.environ["RAZORPAY_API_URL"]
# Keeps the checkout options so the test can finish the payment.
SCRIPT = "window.Razorpay = class { constructor(o) { window.checkout = o } on() {} open() {} }"


def post(url, body, headers=None):
    raw = json.dumps(body).encode()
    request = urllib.request.Request(url, raw, {"Content-Type": "application/json", **(headers(raw) if headers else {})})
    return json.loads(urllib.request.urlopen(request).read())


def sign(secret, message):
    return hmac.new(os.environ[secret].encode(), message, hashlib.sha256).hexdigest()


def wait_for_checkout(page):
    # The page's security policy blocks Playwright's own wait_for_function.
    for _ in range(80):
        page.wait_for_load_state()
        if page.evaluate("Boolean(window.checkout)"):
            return
        time.sleep(0.1)
    raise AssertionError("the payment form did not open")


def pay_at_provider(page, amount):
    with page.expect_navigation():
        page.click("text=/^Pay .* online$/")
    wait_for_checkout(page)
    options = page.evaluate("({order_id: checkout.order_id, key: checkout.key})")
    assert options["key"] == os.environ["RAZORPAY_KEY_ID"]
    assert os.environ["RAZORPAY_KEY_SECRET"] not in page.content()
    return post(f"{FAKE}/test/pay", {"order_id": options["order_id"], "status": "captured", "amount": amount, "currency": "INR"})


def webhook(event, payment):
    event_id = uuid.uuid4().hex
    for _ in range(2):  # Real providers repeat events.
        post(f"{BASE}/webhooks/razorpay", {"event": event, "payload": {"payment": {"entity": payment}}},
             lambda raw: {"X-Razorpay-Signature": sign("RAZORPAY_WEBHOOK_SECRET", raw), "X-Razorpay-Event-Id": event_id})


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        shop, admin = new_page(browser, errors), new_page(browser, errors)
        shop.route("https://checkout.razorpay.com/**", lambda route: route.fulfill(body=SCRIPT, content_type="text/javascript"))
        register(shop)
        sign_in(admin, *ADMIN)
        product, path = create_product(admin, stock=5, price="1000")

        # Paid in the browser, packed, then refunded before it is sent.
        number = place_order(shop, path)
        payment = pay_at_provider(shop, 100000)
        shot(shop, "pay")
        signature = sign("RAZORPAY_KEY_SECRET", f"{payment['order_id']}|{payment['id']}".encode())
        wait_for_checkout(shop)
        with shop.expect_navigation():
            shop.evaluate("r => checkout.handler(r)", {"razorpay_payment_id": payment["id"], "razorpay_order_id": payment["order_id"], "razorpay_signature": signature})
        expect(shop, "Paid", missing=["Cancel this order", "waiting for the bank", "Ask for cash"])
        webhook("payment.captured", payment)
        admin.goto(f"{BASE}/admin/orders/{number}")
        expect(admin, "Paid online", missing=["Approve cash", "Cancel order"])
        press(admin, "Start packing")
        press(admin, "Refund ₹1,000.00 online")
        expect(admin, "cancelled", "refunded", "Nothing more to do")
        assert stock(admin, product) == (5, 5)

        # The browser closes before returning, so only the webhook arrives.
        number = place_order(shop, path)
        payment = pay_at_provider(shop, 100000)
        shop.goto(f"{BASE}/orders")
        webhook("payment.captured", payment)
        shop.goto(f"{BASE}/orders/{number}")
        expect(shop, "Paid")
        admin.goto(f"{BASE}/admin/orders/{number}")
        for label in ("Start packing", "Mark as sent", "Mark as delivered", "Refund ₹1,000.00 online"):
            press(admin, label)
        expect(admin, "returned", "refunded")
        assert stock(admin, product) == (5, 5)

        # Paid after the order was cancelled: the admin is told to refund it.
        number = place_order(shop, path)
        payment = pay_at_provider(shop, 100000)
        shop.goto(f"{BASE}/orders/{number}")
        press(shop, "Cancel this order")
        webhook("payment.captured", payment)
        admin.goto(f"{BASE}/admin/orders?status=refund-due")
        expect(admin, number)
        admin.goto(f"{BASE}/admin/orders/{number}")
        expect(admin, "payment arrived after this order was cancelled")
        press(admin, "Refund ₹1,000.00 online")
        assert stock(admin, product) == (5, 5)
        assert not errors, errors
        browser.close()
    print("payment flow passed")


main()
