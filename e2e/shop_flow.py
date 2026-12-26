"""Shop look, photos, options, printed names, lists and feedback."""
import struct
import uuid
import zlib

from playwright.sync_api import sync_playwright

from common import ADMIN, BASE, create_product, expect, new_page, place_order, press, register, shot, sign_in


def png(width, height, colour):
    chunk = lambda kind, data: struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    rows = (b"\0" + bytes(colour) * width) * height
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b"")


def upload(page, form, content):
    page.set_input_files(f"{form} [name=image]", {"name": "photo.png", "mimeType": "image/png", "buffer": content})
    with page.expect_navigation():
        page.click(f"{form} button")


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        shop, admin = new_page(browser, errors), new_page(browser, errors)
        shop.goto(BASE)
        expect(shop, "Our creations")
        shot(shop, "home")
        shop.fill("#site-search", "unicorn 3d")
        shop.press("#site-search", "Enter")
        shop.wait_for_url("**/?q=*")
        expect(shop, "Results for", "Unicorn 3D Pouch", missing=["Starry Diary"])
        email = register(shop)
        sign_in(admin, *ADMIN)

        # Name, theme and picture changes reach customers at once, and can be undone.
        admin.goto(f"{BASE}/admin/settings")
        before = admin.input_value("[name=name]")
        name = f"Shop {uuid.uuid4().hex[:6]}"
        admin.fill("[name=name]", name)
        press(admin, "Save")
        press(admin, "Ocean")
        upload(admin, "form[action$='/hero/image']", png(300, 200, (255, 0, 0)))
        shop.goto(BASE)
        assert name in shop.inner_text("header")
        assert shop.evaluate("getComputedStyle(document.querySelector('.hero')).backgroundColor") == "rgb(11, 79, 138)"
        assert shop.evaluate("document.querySelector('.hero-art img').naturalWidth") == 300
        admin.goto(f"{BASE}/admin/settings")
        admin.fill("[name=instagram]", "javascript:alert(1)")
        press(admin, "Save")
        expect(admin, "Instagram link must start with https://")
        admin.goto(f"{BASE}/admin/settings")
        admin.fill("[name=name]", before)
        press(admin, "Save")
        press(admin, "Unicorn")
        press(admin, "Use the drawing instead")
        shot(admin, "settings")

        # A new category, a photo, a second option and a printed name.
        admin.goto(f"{BASE}/admin/lists")
        category = f"Craft {uuid.uuid4().hex[:6]}"
        admin.fill("#new-categories", category)
        with admin.expect_navigation():
            admin.press("#new-categories", "Enter")
        expect(admin, category)
        product, path = create_product(admin, stock=4, personalisable=True)
        upload(admin, "form[action$='/image']", png(400, 400, (0, 128, 0)))
        admin.fill("[name=variant_name]", "Blue")
        admin.fill("[action$='/variants'] [name=sku_code]", f"BLUE-{uuid.uuid4().hex[:8]}")
        admin.fill("[action$='/variants'] [name=price]", "399.50")
        admin.fill("[action$='/variants'] [name=stock]", "2")
        press(admin, "Add option")
        expect(admin, "Blue", "2 available")
        shot(admin, "product_admin")
        shop.goto(BASE + path)
        expect(shop, "₹399.50")
        assert shop.evaluate("document.querySelector('.detail-image img').naturalWidth") == 400
        shop.fill("[name=print_name]", "Asha")
        assert shop.inner_text("[data-name-tag]") == "Asha"
        shop.click("text=Add to cart")
        number = place_order(shop, path)
        expect(shop, "Name: Asha")
        admin.goto(f"{BASE}/admin/orders?q={number}")
        admin.click(f"tr:has-text('{number}') a")
        expect(admin, "Print name: Asha")

        # Customer list and feedback.
        admin.goto(f"{BASE}/admin/customers?q={email}")
        expect(admin, email)
        shop.goto(f"{BASE}/feedback")
        shop.select_option("[name=rating]", "5")
        note = f"Lovely {uuid.uuid4().hex[:8]} <b>x</b>"
        shop.fill("[name=comment]", note)
        press(shop, "Send feedback")
        expect(shop, "Thank you")
        admin.goto(f"{BASE}/admin/feedback")
        expect(admin, note)

        # Every page fits a phone, and unknown addresses are not found.
        for page, paths in ((shop, ("/", "/cart", "/orders", path, "/feedback", "/contact")),
                            (admin, ("/admin", "/admin/orders", "/admin/products", f"/admin/products/{product}", "/admin/products/new", "/admin/lists", "/admin/customers", "/admin/feedback", "/admin/settings"))):
            for target in paths:
                assert page.goto(BASE + target).status == 200, target
                assert page.evaluate("document.documentElement.scrollWidth") <= 390, f"{target} is wider than the screen"
        assert shop.goto(f"{BASE}/no-such-page").status == 404
        shop.goto(BASE + path)
        shot(shop, "product")
        admin.goto(f"{BASE}/admin")
        shot(admin, "dash")
        assert not errors, errors
        browser.close()
    print("shop flow passed")


main()
