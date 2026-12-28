"""Shared steps for the browser tests. Run them through e2e/run.sh."""
import json
import os
import re
import time
import urllib.request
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


def place_order(page, path, quantity=1, state="27", po=None):
    page.goto(BASE + path)
    page.fill("[name=quantity]", str(quantity))
    page.click("text=Add to cart")
    page.click("text=Continue to checkout")
    page.fill("[name=shipping_phone]", "+91 98765 43210")
    page.fill("[name=shipping_address]", "42 Browser Test Road, Mumbai")
    page.select_option("[name=shipping_state]", state)
    if po:
        page.fill("[name=po_number]", po)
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


def new_page(browser, errors, width=390):
    page = browser.new_context(viewport={"width": width, "height": 844}).new_page()
    page.set_default_timeout(8000)
    page.on("response", lambda r: r.status >= 500 and errors.append(f"{r.status} {r.url}"))
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.on("console", lambda m: "Content Security Policy" in m.text and errors.append(m.text))
    return page


def register(page, name="Browser Tester"):
    email = f"e2e-{uuid.uuid4().hex[:12]}@example.com"
    page.goto(f"{BASE}/register")
    page.fill("[name=full_name]", name)
    page.fill("main [name=email]", email)
    page.fill("main [name=password]", uuid.uuid4().hex)
    page.click("main form button")
    page.wait_for_url(f"{BASE}/")
    return email


def create_product(admin, stock=5, price="349", personalisable=False):
    """Adds and publishes a product, returning its admin id and shop path."""
    slug = f"e2e-{uuid.uuid4().hex[:10]}"
    admin.goto(f"{BASE}/admin/products/new")
    admin.fill("[name=name]", slug)
    admin.fill("[name=sku_code]", slug.upper())
    admin.fill("[name=price]", price)
    admin.fill("[name=stock]", str(stock))
    if personalisable:
        admin.check("[name=personalisable]")
    press(admin, "Create draft")
    product = admin.url.split("/")[-1].split("?")[0]
    admin.select_option("[name=status]", "published")
    press(admin, "Save product")
    return product, f"/products/{slug}"


def shot(page, name):
    if SHOTS:
        page.goto(page.url)
        page.screenshot(path=f"{SHOTS}/{name}.png", full_page=True)


def wait_for_mail(to, subject):
    for _ in range(60):
        for message in json.loads(urllib.request.urlopen(f"{os.environ['RAZORPAY_API_URL']}/test/mail").read()):
            if to in message["to"] and subject in message["subject"]:
                return message["body"]
        time.sleep(0.2)
    raise AssertionError(f"no email {subject!r}")
