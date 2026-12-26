"""Password reset and order emails, with a stand-in mail server."""
import json
import os
import re
import time
import urllib.request
import uuid

from playwright.sync_api import sync_playwright

from common import ADMIN, BASE, create_product, expect, new_page, place_order, press, register, sign_in

FAKE = os.environ["RAZORPAY_API_URL"]


def wait_for_mail(to, subject):
    for _ in range(60):
        for message in json.loads(urllib.request.urlopen(f"{FAKE}/test/mail").read()):
            if to in message["to"] and subject in message["subject"]:
                return message["body"]
        time.sleep(0.2)
    raise AssertionError(f"no email {subject!r}")


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        shop, admin, other = (new_page(browser, errors) for _ in range(3))
        email = register(shop)
        sign_in(admin, *ADMIN)
        _, path = create_product(admin)

        number = place_order(shop, path)
        assert f"/orders/{number}" in wait_for_mail(email, f"We have your order: {number}")
        press(shop, "Ask for cash on delivery")
        admin.goto(f"{BASE}/admin/orders/{number}")
        press(admin, "Approve cash on delivery")
        wait_for_mail(email, f"Cash on delivery approved: {number}")
        press(admin, "Start packing")
        admin.fill("[name=courier_tracking]", "Delhivery 77")
        press(admin, "Mark as sent")
        assert "Delhivery 77" in wait_for_mail(email, f"on its way: {number}")

        # The same answer for a known and an unknown address.
        other.goto(f"{BASE}/login")
        other.click("text=Forgot your password?")
        for address in (f"nobody-{uuid.uuid4().hex}@example.com", email):
            other.goto(f"{BASE}/forgot-password")
            other.fill("main [name=email]", address)
            press(other, "Send the link")
            expect(other, "Check your email")
        link = re.search(r"/reset-password\?token=\w+", wait_for_mail(email, "Reset your password")).group()
        password = uuid.uuid4().hex
        other.goto(BASE + link)
        other.fill("[name=password]", password)
        press(other, "Save password")
        expect(other, "Your password is changed")
        sign_in(other, email, password)
        shop.goto(f"{BASE}/orders")
        assert "/login" in shop.url, "the old session still works"
        shop.goto(BASE + link)
        shop.fill("[name=password]", password)
        press(shop, "Save password")
        expect(shop, "This link no longer works")
        assert not errors, errors
        browser.close()
    print("account flow passed")


main()
