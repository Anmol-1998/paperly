"""The order flow, played as a customer and an administrator."""
from playwright.sync_api import sync_playwright

from common import ADMIN, BASE, create_product, expect, new_page, place_order, press, register, sign_in, stock


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        shop, admin = new_page(browser, errors), new_page(browser, errors)
        register(shop)
        sign_in(admin, *ADMIN)
        product, path = create_product(admin, stock=5)
        admin.goto(f"{BASE}/admin/products/{product}")
        admin.locator("[name=on_hand]").first.fill("6")
        press(admin, "Update")
        assert stock(admin, product) == (6, 6)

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

        # Declined COD, then the customer cancels.
        number = place_order(shop, path)
        press(shop, "Ask for cash on delivery")
        admin.goto(f"{BASE}/admin/orders/{number}")
        press(admin, "Decline cash on delivery")
        expect(admin, missing=["Start packing"])
        shop.reload()
        expect(shop, "Cash on delivery is not available", missing=["Ask for cash"])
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
