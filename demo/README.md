# Paperless: step-by-step demo

One order from start to finish, as the customer and as the shop owner. Names, orders and prices are made up, and no real money moves.

**[Watch the video](paperless-demo.mp4)** (with voice and captions, made for a phone)

## 1. Look around the shop (customer)

Open the shop and scroll through the diaries, pouches and kits.

<img src="steps/01-browse.jpg" width="270" alt="Look around the shop">

## 2. Create an account (customer)

Enter a name, an email and a password. An order needs an account, so you can follow it later.

<img src="steps/02-account.jpg" width="270" alt="Create an account">

## 3. Put a child’s name on it (customer)

Open the Unicorn Diary and type a name. It appears on the picture straight away. Add it to the cart.

<img src="steps/03-name.jpg" width="270" alt="Put a child’s name on it">

## 4. Check out (customer)

Enter the phone number and address, check the total, and place the order. The item is now held for you.

<img src="steps/04-checkout.jpg" width="270" alt="Check out">

## 5. Ask for cash on delivery (customer)

Customers normally pay online. Cash on delivery is a request that the shop has to approve.

<img src="steps/05-ask.jpg" width="270" alt="Ask for cash on delivery">

## 6. Approve the request (shop owner)

Sign in as the owner. The dashboard shows who is asking. Open the order and approve it.

<img src="steps/06-approve.jpg" width="270" alt="Approve the request">

## 7. Pack and send it (shop owner)

Start packing, enter the courier’s tracking number, and mark it as sent. The stock goes down by itself.

<img src="steps/07-send.jpg" width="270" alt="Pack and send it">

## 8. Follow the parcel (customer)

The customer’s order page now shows that it is on the way, with the tracking number.

<img src="steps/08-track.jpg" width="270" alt="Follow the parcel">

## 9. Record the delivery and cash (shop owner)

Mark it as delivered, then record the cash. Every action is kept with the time and who did it.

<img src="steps/09-deliver.jpg" width="270" alt="Record the delivery and cash">

## 10. Add a product (shop owner)

Enter a name, a price and the stock. It stays a draft until you publish it.

<img src="steps/10-product.jpg" width="270" alt="Add a product">

## 11. Add an option (shop owner)

Add a colour or a size with its own price and stock. You can rename, hide or delete it later.

<img src="steps/11-option.jpg" width="270" alt="Add an option">

## 12. Change the name and colours (shop owner)

Paperless is a placeholder. Type your own name, pick a colour theme, and the whole shop changes.

<img src="steps/12-look.jpg" width="270" alt="Change the name and colours">

## Not shown in the video

- **Online payment.** The customer taps "Pay online" and Razorpay's form opens. It needs your own Razorpay keys.
- **Manage orders.** Decline a cash request, cancel, refund, correct an address, or make an order for a customer who phones.
- **Manage products.** Rename, hide or delete an option. Deleting a product that was ever ordered archives it instead.
- **Business customers.** Wholesale prices, purchase order numbers and GST invoices.

## Filming it again

```sh
pip install playwright pillow fonttools brotli
DATABASE_URL=postgres://... demo/run.sh film        # needs an empty local database and ffmpeg
python demo/say.py demo/story.json voice voice-folder
python demo/join.py film voice paperless-demo.mp4
```

`story.json` holds the words. `demo.py` holds the taps.
