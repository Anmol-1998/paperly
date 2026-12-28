"""Guest checkout with a coupon, a review, and a credit note after a refund."""
import re
import uuid

from playwright.sync_api import sync_playwright

from business_flow import gstin
from common import ADMIN, BASE, create_product, expect, new_page, press, shot, sign_in, stock, wait_for_mail


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        guest, admin, phone = (new_page(browser, errors) for _ in range(3))
        sign_in(admin, *ADMIN)
        product, path = create_product(admin, stock=9, price="500")
        admin.fill("[name=gst_rate]", "18")
        admin.fill("[name=hsn_code]", "4820")
        press(admin, "Save product")
        admin.goto(f"{BASE}/admin/settings")
        admin.fill("[name=seller_gstin]", gstin("27"))
        press(admin, "Save")
        code = "E2E" + uuid.uuid4().hex[:8].upper()
        admin.goto(f"{BASE}/admin/coupons")
        admin.fill("[name=code]", code.lower())
        admin.fill("[name=value]", "10")
        admin.fill("[name=minimum]", "600")
        press(admin, "Add coupon")
        expect(admin, code, "10% off from ₹600.00", "Used 0 times")
        shot(admin, "admin-coupons")

        # A visitor without an account fills a cart and uses the coupon.
        guest.goto(f"{BASE}/cart")
        expect(guest, "Your cart is waiting")
        guest.goto(BASE + path)
        expect(guest, "No reviews yet", "after it has been delivered")
        press(guest, "Add to cart")
        guest.fill("[name=coupon]", "nothing1")
        press(guest, "Use")
        expect(guest, "This coupon code is not valid")
        guest.fill("[name=coupon]", code)
        press(guest, "Change")
        expect(guest, "₹100.00 more to use this coupon")
        guest.goto(BASE + path)
        press(guest, "Add to cart")
        expect(guest, "₹1,000.00", "−₹100.00", "₹900.00")
        shot(guest, "cart-coupon")
        guest.click("text=Continue to checkout")
        email = f"guest-{uuid.uuid4().hex[:10]}@example.com"
        shot(guest, "checkout-guest")
        guest.fill("main [name=email]", email)
        guest.fill("[name=shipping_name]", "Asha Rao")
        guest.fill("[name=shipping_phone]", "+91 98765 43210")
        guest.fill("[name=shipping_address]", "42 Browser Test Road, Mumbai")
        guest.select_option("[name=shipping_state]", "27")
        guest.click("main form button[type=submit]")
        guest.wait_for_url(re.compile(r"/orders/PPR-"))
        number = guest.url.rsplit("/", 1)[1]
        expect(guest, "₹900.00", code, "You ordered as a guest")
        shot(guest, "order-guest")

        # The link in the email opens the order on another device.
        body = wait_for_mail(email, "We have your order")
        link = re.search(r"\S+/orders/\S+/open\?key=\S+", body).group()
        phone.goto(BASE + link[link.index("/orders/"):])
        expect(phone, number, "₹900.00")

        admin.goto(f"{BASE}/admin/orders/{number}")
        expect(admin, email, code)
        for label in ("Approve cash on delivery", "Start packing", "Mark as sent", "Mark as delivered", "Record cash received"):
            press(admin, label)

        # A review shows only after the shop has read it.
        guest.goto(f"{BASE}/orders/{number}")
        guest.click("text=Write a review")
        guest.select_option("[name=rating]", "5")
        guest.fill("[name=comment]", "Bright colours, <b>strong</b> zip.")
        press(guest, "Send review")
        expect(guest, "after we have read it", missing=["Bright colours", "Send review"])
        admin.goto(f"{BASE}/admin/reviews")
        shot(admin, "admin-reviews")
        with admin.expect_navigation():
            admin.locator(".list-row:has-text('Bright colours') button:text-is('Show')").first.click()
        phone.goto(BASE + path)
        expect(phone, "5.0 out of 5 (1)", "Bright colours, <b>strong</b> zip.", "Asha", missing=["Rao"])
        shot(phone, "product-review")

        # A refund takes the tax invoice back with a credit note.
        admin.goto(f"{BASE}/admin/orders/{number}")
        press(admin, "Refund cash and take items back")
        assert stock(admin, product) == (9, 9)
        guest.goto(f"{BASE}/orders/{number}")
        guest.click("text=Tax invoice")
        expect(guest, "INV/", "Discount", "₹100.00", "₹762.72", "₹900.00", missing=["Credit note"])
        guest.goto(f"{BASE}/orders/{number}")
        guest.click("text=Credit note")
        expect(guest, "Credit note", "CRN/", "Against tax invoice INV/", "₹900.00")
        assert guest.evaluate("document.documentElement.scrollWidth") <= 390
        shot(guest, "credit-note")

        # Making an account keeps the order.
        guest.goto(f"{BASE}/orders/{number}")
        guest.click("main >> text=Create an account")
        guest.fill("[name=full_name]", "Asha Rao")
        guest.fill("main [name=email]", email)
        guest.fill("main [name=password]", uuid.uuid4().hex)
        guest.click("main form button")
        guest.wait_for_url(f"{BASE}/orders/{number}")
        expect(guest, "₹900.00", missing=["as a guest"])
        guest.goto(f"{BASE}/orders")
        expect(guest, number)

        admin.goto(f"{BASE}/admin/coupons")
        with admin.expect_navigation():
            admin.locator(f".list-row:has-text('{code}') button").click()
        expect(admin, "off")
        admin.goto(f"{BASE}/admin/settings")
        admin.fill("[name=seller_gstin]", "")
        press(admin, "Save")
        assert not errors, errors
        browser.close()
    print("guest flow passed")


main()
