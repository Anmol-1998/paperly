"""Business approval, wholesale prices and tax invoices."""
import random

from playwright.sync_api import sync_playwright

from common import ADMIN, BASE, create_product, expect, new_page, place_order, press, register, shot, sign_in, stock

SYMBOLS = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"


def gstin(state):
    first = f"{state}ABCDE{random.randrange(10000):04}{random.choice(SYMBOLS[10:])}1Z"
    total = sum(sum(divmod(SYMBOLS.index(c) * (1 + i % 2), 36)) for i, c in enumerate(first))
    return first + SYMBOLS[-total % 36]


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        school, admin = new_page(browser, errors), new_page(browser, errors)
        register(school, "School Buyer")
        sign_in(admin, *ADMIN)
        product, path = create_product(admin, stock=60, price="100")
        admin.fill("[name=gst_rate]", "18")
        admin.fill("[name=hsn_code]", "4820")
        press(admin, "Save product")
        admin.fill("[name=wholesale_price]", "80")
        admin.fill("[name=wholesale_from]", "10")
        press(admin, "Update")
        admin.goto(f"{BASE}/admin/settings")
        admin.fill("[name=seller_gstin]", gstin("27"))
        press(admin, "Save")
        expect(admin, "Saved.")

        # Apply, first with a mistyped number.
        number = gstin("29")
        name = f"School {number[7:12]}"
        school.goto(f"{BASE}/business")
        for value in (number[:-1] + ("A" if number[-1] != "A" else "B"), number):
            school.fill("[name=name]", name)
            school.fill("[name=gstin]", value)
            school.fill("[name=phone]", "+91 98765 43210")
            press(school, "Ask for a business account")
            expect(school, "does not look right" if value != number else "waiting for approval")
        school.goto(BASE + path)
        expect(school, missing=["each from 10"])
        admin.goto(f"{BASE}/admin/businesses")
        with admin.expect_navigation():
            admin.locator(f".list-row:has-text('{number}') button:text-is('Approve')").click()

        # Wholesale from ten items, sent to another state, with a tax invoice.
        school.goto(BASE + path)
        expect(school, "₹80.00 each from 10")
        shot(school, "wholesale")
        order = place_order(school, path, quantity=20, state="29", po="PO-77")
        expect(school, "₹1,600.00", name, "PO-77")
        assert stock(admin, product) == (60, 40)
        admin.goto(f"{BASE}/admin/orders/{order}")
        expect(admin, name, "PO-77")
        for label in ("Approve cash on delivery", "Start packing", "Mark as sent"):
            press(admin, label)
        school.goto(f"{BASE}/orders/{order}")
        press_link = school.locator("text=Tax invoice")
        press_link.click()
        expect(school, "INV/", number, "Karnataka", "IGST", "₹1,355.93", "₹244.07", "₹1,600.00", missing=["CGST"])
        assert school.evaluate("document.documentElement.scrollWidth") <= 390
        shot(school, "invoice")

        # Below the wholesale quantity the normal price applies.
        place_order(school, path, quantity=9)
        expect(school, "₹900.00")
        # Removing approval takes the wholesale price away.
        admin.goto(f"{BASE}/admin/businesses")
        with admin.expect_navigation():
            admin.locator(f".list-row:has-text('{number}') button:text-is('Remove approval')").click()
        place_order(school, path, quantity=10)
        expect(school, "₹1,000.00")
        admin.goto(f"{BASE}/admin/settings")
        admin.fill("[name=seller_gstin]", "")
        press(admin, "Save")
        assert not errors, errors
        browser.close()
    print("business flow passed")


if __name__ == "__main__":
    main()
