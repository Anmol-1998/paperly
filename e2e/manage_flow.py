"""Adding, editing and deleting products, and orders made by the shop."""
import re
import uuid

from playwright.sync_api import sync_playwright

from common import ADMIN, BASE, create_product, expect, new_page, place_order, press, register, shot, sign_in, stock


def option(page, name, label):
    row = page.locator(f".option:has(strong:has-text('{name}'))")
    row.locator("summary").click()
    with page.expect_navigation():
        row.locator(f"button:text-is('{label}')").click()


def delete_product(page):
    page.click("text=Delete this product")
    with page.expect_navigation():
        page.click("button:has-text('Yes, delete')")


def main():
    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []
        shop, admin = new_page(browser, errors), new_page(browser, errors)
        email = register(shop)
        sign_in(admin, *ADMIN)

        # Rename a category and move a product into it.
        category = f"Gifts {uuid.uuid4().hex[:6]}"
        admin.goto(f"{BASE}/admin/lists")
        admin.fill("#new-categories", "Temporary " + category)
        with admin.expect_navigation():
            admin.press("#new-categories", "Enter")
        row = admin.locator(f".list-row:has-text('Temporary {category}')")
        row.locator("summary").click()
        row.locator("[name=name]").fill(category)
        with admin.expect_navigation():
            row.locator("button:text-is('Rename')").click()
        product, path = create_product(admin, stock=10, price="200", personalisable=True)
        admin.select_option("[name=category_id]", label=category)
        press(admin, "Save product")
        expect(admin, f"· {category} ·")

        # Options: add, rename, hide, show and delete.
        admin.fill("[name=variant_name]", "Blue")
        admin.fill("[action$='/variants'] [name=sku_code]", f"BLUE-{uuid.uuid4().hex[:8]}")
        admin.fill("[action$='/variants'] [name=price]", "250")
        admin.fill("[action$='/variants'] [name=stock]", "3")
        press(admin, "Add option")
        option(admin, "Blue", "Hide from shop")
        shop.goto(BASE + path)
        expect(shop, missing=["Blue"])
        option(admin, "Blue", "Show in shop")
        row = admin.locator(".option:has(strong:has-text('Blue'))")
        row.locator("summary").click()
        row.locator("[name=name]").fill("Sky blue")
        with admin.expect_navigation():
            row.locator("button:text-is('Save name')").click()
        shop.goto(BASE + path)
        expect(shop, "Sky blue")
        option(admin, "Sky blue", "Delete option")
        expect(admin, missing=["Sky blue"])
        shot(admin, "manage_product")

        # The delivery details of a real order are corrected before it is sent.
        number = place_order(shop, path)
        admin.goto(f"{BASE}/admin/orders/{number}")
        admin.click("text=Change delivery details")
        admin.fill("[name=shipping_address]", "77 Corrected Road, Pune")
        press(admin, "Save delivery details")
        expect(admin, "77 Corrected Road", "Delivery details changed")
        shop.goto(f"{BASE}/orders/{number}")
        expect(shop, "77 Corrected Road")

        # A sale in the shop: paid, handed over and off the shelf at once.
        name = path.rsplit("/", 1)[1]
        admin.goto(f"{BASE}/admin/orders")
        admin.click("text=New order for a customer")
        admin.fill("main #q", name)
        press(admin, "Find")
        admin.fill("[name=print_name]", "Kabir")
        admin.fill(".pick [name=quantity]", "2")
        press(admin, "Add")
        expect(admin, f"2 × {name}", "Name: Kabir")
        shot(admin, "new_order")
        admin.check("[value=counter]")
        press(admin, "Create order")
        expect(admin, "delivered", "paid", "Shop customer", "₹400.00", "Paid in cash and handed over", missing=["Change delivery details"])
        shot(admin, "counter_order")
        assert stock(admin, product) == (8, 7)

        # A phone order for a customer who has an account shows in their orders.
        admin.goto(f"{BASE}/admin/orders/new?q={name}")
        press(admin, "Add")
        admin.check("[value=cod]")
        admin.fill("[name=shipping_name]", "Phone Customer")
        admin.fill("[name=shipping_phone]", "+91 98765 43210")
        admin.fill("[name=email]", email)
        press(admin, "Create order")
        expect(admin, "Enter the full delivery address")
        assert admin.input_value("[name=email]") == email
        admin.fill("[name=shipping_address]", "9 Phone Order Lane, Mumbai")
        admin.select_option("[name=shipping_state]", "27")
        press(admin, "Create order")
        expect(admin, "Phone Customer", "Start packing")
        number = re.search(r"PPR-\d+-\w+", admin.url).group()
        shop.goto(f"{BASE}/orders/{number}")
        expect(shop, "in cash when your parcel arrives")

        # A price change while the customer is at checkout is shown, not hidden.
        shop.goto(BASE + path)
        shop.click("text=Add to cart")
        shop.click("text=Continue to checkout")
        admin.goto(f"{BASE}/admin/products/{product}")
        admin.locator("[name=price]").first.fill("210")
        press(admin, "Update")
        shop.fill("[name=shipping_phone]", "+91 98765 43210")
        shop.click("main form button[type=submit]")
        shop.wait_for_url("**/checkout?changed=1")
        expect(shop, "changed while you were here", "₹210.00")

        # Delete: gone when never ordered, archived when it was.
        admin.goto(f"{BASE}/admin/products/{product}")
        delete_product(admin)
        expect(admin, "archived instead of deleted")
        assert shop.goto(BASE + path).status == 404
        shop.goto(f"{BASE}/cart")
        expect(shop, "No longer sold", missing=["Continue to checkout"])
        unused, unused_path = create_product(admin)
        delete_product(admin)
        expect(admin, "The product was deleted")
        assert shop.goto(BASE + unused_path).status == 404
        assert admin.goto(f"{BASE}/admin/products/{unused}").status == 404
        for target in ("/admin/orders/new?q=" + name, f"/admin/products/{product}", f"/admin/orders/{number}", "/admin/lists"):
            admin.goto(BASE + target)
            assert admin.evaluate("document.documentElement.scrollWidth") <= 390, target
        assert shop.goto(f"{BASE}/admin/orders/new").status == 403
        assert not errors, errors
        browser.close()
    print("manage flow passed")


main()
