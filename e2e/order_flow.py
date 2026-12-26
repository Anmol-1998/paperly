"""Browser test of the order flow, played as a customer and an administrator.

Run it through e2e/run.sh, which starts the app on a local test database.
"""
import os
import re
import uuid

from playwright.sync_api import sync_playwright

BASE = os.environ["E2E_BASE"]
ADMIN = (os.environ["ADMIN_EMAIL"], os.environ["ADMIN_PASSWORD"])
SHOTS = os.environ.get("E2E_SHOTS")


def sign_in(page, email, password):
    page.goto(f"{BASE}/login")
    page.fill("main [name=email]", email)
    page.fill("main [name=password]", password)
    page.click("main form button")
    page.wait_for_url(f"{BASE}/")


def place_order(page, path):
    page.goto(BASE + path)
    page.click("text=Add to cart")
    page.click("text=Continue to checkout")
    page.fill("[name=shipping_phone]", "+91 98765 43210")
    page.fill("[name=shipping_address]", "42 Browser Test Road, Mumbai")
    page.click("main form button[type=submit]")
    page.wait_for_url(re.compile(r"/orders/PPR-"))
    return page.url.rsplit("/", 1)[1]


def press(page, label):
    with page.expect_navigation():
        page.click(f"main button:text-is('{label}')")


def expect(page, *texts, missing=()):
    body = page.inner_text("main")
    for text in texts:
        assert text.lower() in body.lower(), f"missing {text!r} on {page.url}\n{body}"
    for text in missing:
        assert text.lower() not in body.lower(), f"unexpected {text!r} on {page.url}\n{body}"


def stock(page, product):
    page.goto(f"{BASE}/admin/products/{product}")
    row = page.locator(".sku-admin form").first
    available = int(re.search(r"(\d+) available", row.inner_text()).group(1))
    return int(row.locator("[name=on_hand]").input_value()), available


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        phone = {"width": 390, "height": 844}
        shop = browser.new_context(viewport=phone).new_page()
        admin = browser.new_context(viewport=phone).new_page()
        errors = []
        for page in (shop, admin):
            page.set_default_timeout(8000)
            page.on("response", lambda r: r.status >= 500 and errors.append(f"{r.status} {r.url}"))

        shop.goto(f"{BASE}/register")
        shop.fill("[name=full_name]", "Browser Tester")
        shop.fill("main [name=email]", f"e2e-{uuid.uuid4().hex}@example.com")
        shop.fill("main [name=password]", uuid.uuid4().hex)
        shop.click("main form button")
        shop.wait_for_url(f"{BASE}/")
        sign_in(admin, *ADMIN)

        # Admin creates a product, publishes it and corrects its stock.
        slug = f"e2e-{uuid.uuid4().hex[:10]}"
        admin.goto(f"{BASE}/admin/products/new")
        admin.fill("[name=name]", slug)
        admin.fill("[name=slug]", slug)
        admin.fill("[name=sku_code]", slug.upper())
        admin.fill("[name=variant_name]", "Standard")
        admin.fill("[name=price_minor]", "34900")
        admin.fill("[name=stock]", "5")
        press(admin, "Create draft product")
        product = admin.url.split("/")[-1].split("?")[0]
        admin.select_option("[name=status]", "published")
        press(admin, "Save product")
        admin.locator("[name=on_hand]").first.fill("6")
        press(admin, "Update")
        assert stock(admin, product) == (6, 6)
        path = f"/products/{slug}"

        # COD: asked for, approved, packed, sent, delivered, cash, refunded.
        number = place_order(shop, path)
        expect(shop, "Unpaid orders are cancelled after 24 hours")
        assert stock(admin, product) == (6, 5)
        press(shop, "Ask for cash on delivery")
        expect(shop, "checking your cash on delivery request")
        admin.goto(f"{BASE}/admin/orders?status=cod")
        expect(admin, number)
        admin.goto(f"{BASE}/admin/orders/{number}")
        expect(admin, "asking to pay cash on delivery", missing=["Start packing"])
        if SHOTS:
            admin.screenshot(path=f"{SHOTS}/admin.png", full_page=True)
        press(admin, "Approve cash on delivery")
        press(admin, "Start packing")
        admin.fill("[name=courier_tracking]", "BlueDart 123")
        press(admin, "Mark as sent")
        assert stock(admin, product) == (5, 5)
        shop.goto(f"{BASE}/orders/{number}")
        expect(shop, "shipped", "BlueDart 123")
        admin.goto(f"{BASE}/admin/orders/{number}")
        press(admin, "Mark as delivered")
        press(admin, "Record cash received")
        expect(admin, "Paid", "Cash received")
        press(admin, "Refund cash and take items back")
        expect(admin, "returned", "refunded")
        assert stock(admin, product) == (6, 6)
        if SHOTS:
            admin.goto(f"{BASE}/admin/orders/{number}")
            admin.screenshot(path=f"{SHOTS}/admin_done.png", full_page=True)

        # Declined COD, then the customer cancels.
        number = place_order(shop, path)
        press(shop, "Ask for cash on delivery")
        admin.goto(f"{BASE}/admin/orders/{number}")
        press(admin, "Decline cash on delivery")
        expect(admin, missing=["Start packing"])
        shop.reload()
        expect(shop, "Cash on delivery is not available", missing=["Ask for cash"])
        if SHOTS:
            shop.screenshot(path=f"{SHOTS}/shop.png", full_page=True)
        press(shop, "Cancel this order")
        assert stock(admin, product) == (6, 6)

        # A parcel refused at the door.
        number = place_order(shop, path)
        admin.goto(f"{BASE}/admin/orders/{number}")
        for label in ("Approve cash on delivery", "Start packing", "Mark as sent", "Parcel refused or returned unpaid"):
            press(admin, label)
        expect(admin, "returned", "stock added back")
        assert stock(admin, product) == (6, 6)

        # Customers cannot reach admin pages.
        assert shop.goto(f"{BASE}/admin/orders/{number}").status == 403
        assert not errors, errors
        browser.close()
    print("order flow passed")


main()
