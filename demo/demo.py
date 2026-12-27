"""The Paperless demo: one order as the customer and the shop owner see it. Start it with demo/run.sh."""
import json
import os
import pathlib
import re
import sys
import uuid

from playwright.sync_api import sync_playwright

from film import SCALE, VIEW, Film

HERE = pathlib.Path(__file__).parent
BASE = os.environ["E2E_BASE"]
FONTS = HERE.parent / "web/static/fonts"
THEME = {"back": "#3d1a70", "ink": "#ffffff", "accent": "#ffd23f", "track": "#5b2a9d", "touch": (255, 70, 140), "sticky": 100,
         "bold": FONTS / "baloo-2-latin-800-normal.woff2", "plain": FONTS / "nunito-latin-700-normal.woff2"}


def main():
    film = Film(json.loads((HERE / "story.json").read_text()), sys.argv[1], THEME)
    with sync_playwright() as p:
        browser = p.chromium.launch()
        pages = [browser.new_context(viewport=VIEW, device_scale_factor=SCALE, reduced_motion="reduce").new_page() for _ in range(2)]
        shop, admin = pages
        for page in pages:
            page.set_default_timeout(8000)
        film.page = shop
        film.play("intro")

        shop.goto(BASE)

        def browse():
            film.wait(0.8)
            film.scroll("text=Our creations", 20)
            film.wait(0.6)
            film.scroll("text=Unicorn Diary", 250)
        film.play("browse", browse)

        shop.goto(f"{BASE}/register")

        def account():
            film.type("[name=full_name]", "Meera Shah")
            film.type("main [name=email]", "meera@example.com")
            film.type("main [name=password]", uuid.uuid4().hex[:14])
            film.tap("main button:text-is('Create account')", opens=True)
        film.play("account", account)

        film.scroll_quiet("text=Unicorn Diary")

        def name():
            film.tap("a:has-text('Unicorn Diary')", opens=True, pause=0.3)
            film.scroll("[name=print_name]", 110)
            film.type("[name=print_name]", "Asha")
            film.scroll(".detail-image", 10)
            film.wait(1.4)
            film.tap("button:text-is('Add to cart')", opens=True)
        film.play("name", name)

        def checkout():
            film.tap("a:text-is('Continue to checkout')", opens=True, pause=0.3)
            film.type("[name=shipping_phone]", "+91 98765 43210")
            film.type("[name=shipping_address]", "12 Sample Road, Andheri, Mumbai 400001")
            film.choose("[name=shipping_state]", "Maharashtra")
            film.tap("button:has-text('Place order')", opens=True)
        film.play("checkout", checkout)
        number = re.search(r"PPR-[\w-]+", shop.url).group()

        def ask():
            film.wait(1.2)
            film.tap("button:text-is('Ask for cash on delivery')", opens=True, pause=0.3)
            film.scroll("text=/cash on delivery request/i", 150)
        film.play("ask", ask)

        film.page = admin
        admin.goto(f"{BASE}/login")

        def approve():
            film.type("main [name=email]", os.environ["ADMIN_EMAIL"])
            film.type("main [name=password]", os.environ["ADMIN_PASSWORD"])
            film.tap("main button:text-is('Sign in')", opens=True, pause=0.2)
            film.go(f"{BASE}/admin", 1)
            film.go(f"{BASE}/admin/orders/{number}", 0.4)
            film.tap("button:text-is('Approve cash on delivery')", opens=True)
        film.play("approve", approve)

        def send():
            film.tap("button:text-is('Start packing')", opens=True, pause=0.4)
            film.type("[name=courier_tracking]", "BlueDart 5512 0098")
            film.tap("button:text-is('Mark as sent')", opens=True)
        film.play("send", send)

        film.page = shop
        shop.goto(f"{BASE}/orders/{number}")

        def track():
            film.wait(1.6)
            film.scroll("text=BlueDart", 260)
        film.play("track", track)

        film.page = admin

        def deliver():
            film.tap("button:text-is('Mark as delivered')", opens=True, pause=0.4)
            film.tap("button:text-is('Record cash received')", opens=True, pause=0.4)
            film.scroll("li:has-text('Cash received')", 260)
        film.play("deliver", deliver)

        admin.goto(f"{BASE}/admin/products/new")

        def product():
            film.type("[name=name]", "Rainbow Pencil Case")
            film.choose("[name=category_id]", "Pouches")
            film.choose("[name=brand_id]", "House range")
            film.type("[name=sku_code]", "RAINBOW-1")
            film.type("[name=price]", "349")
            film.type("[name=stock]", "25")
            film.tap("button:text-is('Create draft')", opens=True, pause=0.4)
            film.choose("[name=status]", "Published")
            film.tap("button:text-is('Save product')", opens=True)
        film.play("product", product)

        def option():
            film.type("[name=variant_name]", "Sky blue")
            film.type("[action$='/variants'] [name=sku_code]", "RAINBOW-2")
            film.type("[action$='/variants'] [name=price]", "379")
            film.type("[action$='/variants'] [name=stock]", "10")
            film.tap("button:text-is('Add option')", opens=True, pause=0.3)
            film.scroll("text=Sky blue", 60)
        film.play("option", option)

        admin.goto(f"{BASE}/admin/settings")

        def look():
            film.type("[name=name]", "Little Meadow")
            film.tap("button:text-is('Save') >> nth=0", opens=True, pause=0.3)
            film.tap("button:text-is('Ocean')", opens=True, pause=0.4)
            film.go(BASE, 1.6)
        film.play("look", look)

        film.play("end")
        browser.close()
    film.finish("silent.mp4")


main()
