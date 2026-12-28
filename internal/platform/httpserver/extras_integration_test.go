package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func (f *orderFlow) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *orderFlow) query(into any, sql string, args ...any) {
	f.t.Helper()
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(into); err != nil {
		f.t.Fatal(err)
	}
}

func (f *paidFlow) checkPayments(want int) {
	f.t.Helper()
	// Another test's order can be due as well, so only this one is counted.
	if _, err := f.server.CheckPayments(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	var paid int
	f.query(&paid, `SELECT count(*)::int FROM orders WHERE order_number=$1 AND payment_status='paid'`, f.number)
	if paid != want {
		f.t.Fatalf("paid = %d, want %d", paid, want)
	}
}

func TestLostPaymentMessageIsFound(t *testing.T) {
	f := newPaidFlow(t)
	f.provider.payment = f.paid("pay_lost")
	f.checkPayments(0) // The payment was only just started, so it is not asked about yet.
	f.exec(`UPDATE orders SET payment_checked_at=now()-interval '6 minutes' WHERE order_number=$1`, f.number)
	f.provider.down.Store(true)
	if _, err := f.server.CheckPayments(context.Background()); err == nil {
		t.Fatal("an unreachable provider must be an error")
	}
	f.provider.down.Store(false)
	short := f.provider.payment
	short.Amount--
	f.provider.payment = short
	f.checkPayments(0)
	f.provider.payment = f.paid("pay_lost")
	f.exec(`UPDATE orders SET payment_checked_at=now()-interval '6 minutes' WHERE order_number=$1`, f.number)
	f.checkPayments(1)
	f.checkPayments(1)
	f.check("placed", "paid", 3, 1)
}

func TestOrderIsNotCancelledBeforeTheProviderWasAsked(t *testing.T) {
	f := newPaidFlow(t)
	ctx := context.Background()
	expire := func(status, payment string, reserved int) {
		t.Helper()
		if _, err := f.server.ExpireUnpaidOrders(ctx); err != nil {
			t.Fatal(err)
		}
		f.check(status, payment, 3, reserved)
	}
	// The hold time passed, and the last check was made before that.
	f.exec(`UPDATE orders SET created_at=now()-interval '25 hours',payment_checked_at=now()-interval '2 hours' WHERE order_number=$1`, f.number)
	expire("placed", "pending", 1)
	f.checkPayments(0)
	expire("cancelled", "pending", 0)
	// A payment that turns up after that is recorded, so it can be refunded.
	f.provider.payment = f.paid("pay_after")
	f.exec(`UPDATE orders SET payment_checked_at=now()-interval '7 hours' WHERE order_number=$1`, f.number)
	f.checkPayments(1)
	f.check("cancelled", "paid", 3, 0)

	// If the provider cannot be reached for a day, the stock is released anyway.
	g := newPaidFlow(t)
	g.exec(`UPDATE orders SET created_at=now()-interval '49 hours',payment_checked_at=now()-interval '48 hours' WHERE order_number=$1`, g.number)
	if _, err := g.server.ExpireUnpaidOrders(ctx); err != nil {
		t.Fatal(err)
	}
	g.check("cancelled", "pending", 3, 0)
}

func (f *orderFlow) taxReady() {
	f.t.Helper()
	f.server.site.SellerGSTIN = "27AAPFU0939F1ZV"
	f.exec(`UPDATE products SET gst_rate_bp=1200,hsn_code='4820' WHERE id=(SELECT product_id FROM skus WHERE id=$1)`, f.fixture.skuID)
	f.exec(`UPDATE orders SET shipping_state='29' WHERE order_number=$1`, f.number)
	f.t.Cleanup(func() {
		for _, table := range []string{"credit_notes", "invoices"} {
			_, _ = f.pool.Exec(context.Background(), `DELETE FROM `+table+` WHERE order_id=(SELECT id FROM orders WHERE order_number=$1)`, f.number)
		}
	})
}

func (f *orderFlow) creditNotes(want int) {
	f.t.Helper()
	var got int
	f.query(&got, `SELECT count(*)::int FROM credit_notes c JOIN orders o ON o.id=c.order_id WHERE o.order_number=$1`, f.number)
	if got != want {
		f.t.Fatalf("credit notes = %d, want %d", got, want)
	}
}

func TestRefundTakesBackTheInvoiceOnce(t *testing.T) {
	f := newPaidFlow(t)
	f.taxReady()
	f.hook("n1", "payment.captured", f.paid("pay_n"), 200)
	f.do("processing", done)
	f.do("shipped", done)
	f.creditNotes(0)
	f.provider.failRefund.Store(true)
	f.refund()
	f.creditNotes(0) // No refund, so no credit note and no gap in the numbers.
	f.provider.failRefund.Store(false)
	if code := f.refund(); code != done {
		t.Fatalf("refund = %d", code)
	}
	f.creditNotes(1)
	var raw, invoice []byte
	f.query(&raw, `SELECT c.document FROM credit_notes c JOIN orders o ON o.id=c.order_id WHERE o.order_number=$1`, f.number)
	f.query(&invoice, `SELECT c.document FROM invoices c JOIN orders o ON o.id=c.order_id WHERE o.order_number=$1`, f.number)
	var note, original Invoice
	if json.Unmarshal(raw, &note) != nil || json.Unmarshal(invoice, &original) != nil {
		t.Fatal("unreadable document")
	}
	if note.Against != original.Number || !note.AgainstDate.Equal(original.Issued) || note.Total != original.Total || !strings.HasPrefix(note.Number, "CRN/") || len(note.Number) > 16 || original.Against != "" {
		t.Fatalf("note = %+v", note)
	}
	page := serveAsUser(f.server.creditNotePage, f.fixture.userID, http.MethodGet, "/", nil, f.number)
	if page.Code != 200 || !strings.Contains(page.Body.String(), original.Number) {
		t.Fatalf("page = %d", page.Code)
	}
	if other := serveAsUser(f.server.creditNotePage, f.fixture.userID+1_000_000, http.MethodGet, "/", nil, f.number); other.Code != http.StatusNotFound {
		t.Fatalf("another customer saw a credit note: %d", other.Code)
	}
}

func TestOtherWaysAnInvoiceIsTakenBack(t *testing.T) {
	// A parcel the customer refused, and a refund made in the provider's dashboard.
	refused := newOrderFlow(t, 3, "1")
	refused.taxReady()
	for _, step := range []string{"approve-cod", "processing", "shipped", "return-unpaid"} {
		refused.do(step, done)
	}
	refused.creditNotes(1)
	f := newPaidFlow(t)
	f.taxReady()
	f.hook("o1", "payment.captured", f.paid("pay_o"), 200)
	f.do("processing", done)
	f.do("shipped", done)
	for range 2 {
		f.hook("o2", "refund.processed", razorpayRefund{ID: "rfnd_o" + f.number, PaymentID: "pay_o" + f.number, Amount: f.total}, 200)
	}
	f.creditNotes(1)
	f.do("return-unpaid", done)
	f.creditNotes(1)

	// An order that is neither refunded nor returned cannot get one.
	sent := newOrderFlow(t, 3, "1")
	sent.taxReady()
	for _, step := range []string{"approve-cod", "processing", "shipped"} {
		sent.do(step, done)
	}
	if got := serveAsUser(sent.server.adminCreditNoteCreate, sent.fixture.userID, http.MethodPost, "/", nil, sent.number); got.Code != conflict {
		t.Fatalf("credit note for a sent order = %d", got.Code)
	}
	// Refunded without a note, as orders from before this feature are.
	sent.exec(`UPDATE orders SET payment_status='refunded' WHERE order_number=$1`, sent.number)
	for range 2 {
		if got := serveAsUser(sent.server.adminCreditNoteCreate, sent.fixture.userID, http.MethodPost, "/", nil, sent.number); got.Code != done {
			t.Fatalf("credit note = %d", got.Code)
		}
	}
	sent.creditNotes(1)
}

func TestSpreadDiscount(t *testing.T) {
	for _, discount := range []int64{0, 1, 99, 1000, 9999, 20098} {
		lines := []InvoiceLine{{Amount: 3333, RateBP: 1800}, {Amount: 1, RateBP: 500}, {Amount: 9999, RateBP: 1200}, {Amount: 6865}}
		doc := buildInvoice(InvoiceParty{StateCode: "27"}, InvoiceParty{StateCode: "27"}, lines, 0, discount)
		if doc.Total.Discount != discount || doc.Total.Amount != 20198-discount || doc.Total.Taxable+doc.Total.CGST+doc.Total.SGST != doc.Total.Amount {
			t.Errorf("discount %d: %+v", discount, doc.Total)
		}
		for _, l := range doc.Lines {
			if l.Amount < 0 || l.Taxable < 0 {
				t.Errorf("negative line: %+v", l)
			}
		}
	}
}

func (f *orderFlow) cart(quantity string) {
	f.t.Helper()
	if got := serveAsUser(f.server.addCartItem, f.fixture.userID, http.MethodPost, "/", url.Values{"sku_id": {itoa(f.fixture.skuID)}, "quantity": {quantity}}, ""); got.Code != done {
		f.t.Fatalf("add = %d: %s", got.Code, got.Body)
	}
}

func (f *orderFlow) buy(key, expected string) *httptest.ResponseRecorder {
	return serveAsUser(f.server.checkout, f.fixture.userID, http.MethodPost, "/", url.Values{"shipping_name": {"Test Customer"}, "shipping_phone": {"+91 98765 43210"}, "shipping_address": {"42 Integration Test Road"}, "shipping_state": {"27"}, "idempotency_key": {"coupon-checkout-" + key}, "expected_total": {expected}}, "")
}

func (f *orderFlow) coupon(sql string) string {
	f.t.Helper()
	code := "T" + strings.ToUpper(randomHex(6))
	f.exec(`INSERT INTO coupons(code,`+strings.Replace(sql, " VALUES(", `) VALUES('`+code+`',`, 1), []any{}...)
	f.t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM coupons WHERE code=$1`, code) })
	return code
}

func (f *orderFlow) useCoupon(code string) {
	f.t.Helper()
	if got := serveAsUser(f.server.cartCoupon, f.fixture.userID, http.MethodPost, "/", url.Values{"coupon": {strings.ToLower(code)}}, ""); got.Code != done {
		f.t.Fatalf("coupon = %d", got.Code)
	}
}

func TestCouponLowersThePriceOncePerCustomer(t *testing.T) {
	f := newOrderFlow(t, 50, "1")
	code := f.coupon("percent,min_subtotal_minor VALUES(10,15000)")
	f.cart("1")
	f.useCoupon(code)
	problem := func(want string) {
		t.Helper()
		_, got, err := couponDiscount(context.Background(), f.pool, code, f.fixture.userID, "", 10000, false)
		if err != nil || !strings.Contains(got, want) {
			t.Fatalf("problem = %q %v, want %q", got, err, want)
		}
	}
	problem("₹50.00 more")
	if got := f.buy("below-minimum", "17900"); got.Header().Get("Location") != "/checkout?changed=coupon" {
		t.Fatalf("below the minimum = %d %s", got.Code, got.Header().Get("Location"))
	}
	f.cart("1")
	f.useCoupon(code)
	// 200.00 less 20.00, with delivery of 79.00.
	if got := f.buy("first", "27900"); got.Header().Get("Location") != "/checkout?changed=1" {
		t.Fatalf("old total accepted: %s", got.Header().Get("Location"))
	}
	got := f.buy("first", "25900")
	if !strings.HasPrefix(got.Header().Get("Location"), "/orders/") {
		t.Fatalf("checkout = %d %s", got.Code, got.Body)
	}
	number := strings.TrimPrefix(got.Header().Get("Location"), "/orders/")
	var summary string
	f.query(&summary, `SELECT coupon_code||' '||discount_minor||' '||total_minor FROM orders WHERE order_number=$1`, number)
	if summary != code+" 2000 25900" {
		t.Fatalf("order = %s", summary)
	}
	problem("already used")
	f.exec(`UPDATE orders SET status='cancelled' WHERE order_number=$1`, number)
	problem("₹50.00 more") // A cancelled order gives the coupon back.
	f.exec(`UPDATE coupons SET last_day=(now() AT TIME ZONE 'Asia/Kolkata')::date WHERE code=$1`, code)
	problem("₹50.00 more") // The last day still counts.
	f.exec(`UPDATE coupons SET last_day=last_day-1 WHERE code=$1`, code)
	problem("ended")
	f.exec(`UPDATE coupons SET is_active=false WHERE code=$1`, code)
	problem("not valid")
}

func TestCouponLimitHoldsWhenManyBuyAtOnce(t *testing.T) {
	flows := []*orderFlow{newOrderFlow(t, 5, "1"), newOrderFlow(t, 5, "1"), newOrderFlow(t, 5, "1"), newOrderFlow(t, 5, "1")}
	code := flows[0].coupon("amount_minor,max_uses VALUES(999999,2)")
	var workers sync.WaitGroup
	for _, f := range flows {
		f.cart("1")
		f.useCoupon(code)
		workers.Add(1)
		go func() { defer workers.Done(); f.buy("limit", "") }()
	}
	workers.Wait()
	var used int
	var smallest int64
	flows[0].query(&used, `SELECT count(*)::int FROM orders WHERE coupon_code=$1`, code)
	flows[0].query(&smallest, `SELECT min(total_minor) FROM orders WHERE coupon_code=$1`, code)
	// A coupon worth more than the items still leaves one rupee, and delivery.
	if used != 2 || smallest != 100+7900 {
		t.Fatalf("used = %d, smallest total = %d", used, smallest)
	}
}

func TestOnlyAReceivedProductCanBeReviewedOnce(t *testing.T) {
	f := newOrderFlow(t, 3, "1")
	var slug string
	var productID int64
	f.query(&slug, `SELECT p.slug FROM products p JOIN skus s ON s.product_id=p.id WHERE s.id=$1`, f.fixture.skuID)
	f.query(&productID, `SELECT product_id FROM skus WHERE id=$1`, f.fixture.skuID)
	send := func(rating string, userID int64, want int) {
		t.Helper()
		handler := func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("slug", slug)
			currentUser(r).FullName = "Asha Rao"
			f.server.reviewSend(w, r)
		}
		if got := serveAsUser(handler, userID, http.MethodPost, "/", url.Values{"rating": {rating}, "comment": {"Lovely <b>pouch</b>"}}, ""); got.Code != want {
			t.Fatalf("review = %d, want %d: %s", got.Code, want, got.Body)
		}
	}
	send("5", f.fixture.userID, conflict)
	for _, step := range []string{"approve-cod", "processing", "shipped", "delivered"} {
		f.do(step, done)
	}
	send("6", f.fixture.userID, http.StatusBadRequest)
	send("5", f.fixture.userID+1_000_000, conflict)
	send("4", f.fixture.userID, done)
	send("4", f.fixture.userID, conflict)
	show := func(wantCount int) ProductReviews {
		t.Helper()
		got, err := f.server.productReviews(context.Background(), productID, &User{ID: f.fixture.userID})
		if err != nil || got.Count != wantCount || len(got.Shown) != wantCount || got.CanReview {
			t.Fatalf("reviews = %+v %v", got, err)
		}
		return got
	}
	if !show(0).Waiting {
		t.Fatal("the customer is not told that the review is waiting")
	}
	f.exec(`UPDATE reviews SET status='shown' WHERE product_id=$1`, productID)
	if got := show(1); got.Shown[0].Author != "Asha" || got.Stars() != 4 {
		t.Fatalf("review = %+v", got.Shown[0])
	}
}

// visitor is a browser that keeps its session cookie.
type visitor struct {
	t       *testing.T
	handler http.Handler
	cookie  *http.Cookie
}

func (v *visitor) send(method, target string, form url.Values, headers ...string) *httptest.ResponseRecorder {
	v.t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	if v.cookie != nil {
		request.AddCookie(v.cookie)
	}
	response := httptest.NewRecorder()
	v.handler.ServeHTTP(response, request)
	for _, c := range response.Result().Cookies() {
		if c.Name == "session" && c.MaxAge > 0 {
			v.cookie = c
		}
	}
	return response
}

func TestGuestBuysAndThenMakesAnAccount(t *testing.T) {
	f := newOrderFlow(t, 9, "1")
	f.server.templates = loadTemplates("../../../web/templates/*.html")
	f.server.mailer = Mailer{Host: "test"}
	handler := f.server.Handler()
	email := "guest-test-" + randomHex(6) + "@example.com"
	add := url.Values{"sku_id": {itoa(f.fixture.skuID)}, "quantity": {"2"}}

	stranger := &visitor{t: t, handler: handler}
	if got := stranger.send("POST", "http://shop.test/cart/items", add, "Sec-Fetch-Site", "cross-site"); got.Code != http.StatusForbidden || stranger.cookie != nil {
		t.Fatalf("another website started a cart: %d", got.Code)
	}
	if got := stranger.send("GET", "/cart", nil); got.Code != 200 {
		t.Fatalf("empty cart = %d", got.Code)
	}
	guest := &visitor{t: t, handler: handler}
	if got := guest.send("POST", "http://shop.test/cart/items", add, "Sec-Fetch-Site", "same-origin"); got.Code != done || guest.cookie == nil {
		t.Fatalf("add as guest = %d: %s", got.Code, got.Body)
	}
	if got := guest.send("GET", "/business", nil); !strings.HasPrefix(got.Header().Get("Location"), "/login") {
		t.Fatalf("guest opened the business page: %d", got.Code)
	}
	var token string
	var guestID int64
	f.query(&guestID, `SELECT max(id) FROM users WHERE is_guest`)
	f.query(&token, `SELECT csrf_token FROM user_sessions WHERE user_id=$1`, guestID)
	if got := guest.send("POST", "/cart/items", add); got.Code != http.StatusForbidden {
		t.Fatalf("second change without a token = %d", got.Code)
	}
	order := url.Values{"csrf_token": {token}, "shipping_name": {"Guest Buyer"}, "shipping_phone": {"+91 98765 43210"}, "shipping_address": {"42 Integration Test Road"}, "shipping_state": {"27"}, "idempotency_key": {"guest-checkout-key-1"}}
	if got := guest.send("POST", "/checkout", order); got.Code != http.StatusBadRequest {
		t.Fatalf("checkout without email = %d", got.Code)
	}
	order.Set("email", email)
	placed := guest.send("POST", "/checkout", order)
	if placed.Code != done {
		t.Fatalf("guest checkout = %d: %s", placed.Code, placed.Body)
	}
	page := placed.Header().Get("Location")
	number := strings.TrimPrefix(page, "/orders/")
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.pool.Exec(ctx, `DELETE FROM outbox_emails WHERE recipient=$1`, email)
		_, _ = f.pool.Exec(ctx, `DELETE FROM orders WHERE order_number=$1`, number)
		_, _ = f.pool.Exec(ctx, `DELETE FROM users WHERE email=$1`, email)
	})
	var body string
	f.query(&body, `SELECT body FROM outbox_emails WHERE recipient=$1`, email)
	link := body[strings.Index(body, page):]
	link = strings.Fields(link)[0]
	if !strings.HasPrefix(link, page+"/open?key=") {
		t.Fatalf("link in the email = %q", link)
	}

	// The private link opens the order on another device, and only with its key.
	if got := stranger.send("GET", page+"/open?key=wrong", nil); got.Header().Get("Location") != page || stranger.cookie != nil {
		t.Fatalf("wrong key = %d", got.Code)
	}
	if got := stranger.send("GET", link, nil); got.Header().Get("Location") != page || stranger.cookie == nil {
		t.Fatalf("private link = %d", got.Code)
	}
	if got := stranger.send("GET", page, nil); got.Code != 200 || !strings.Contains(got.Body.String(), "as a guest") {
		t.Fatalf("guest order page = %d", got.Code)
	}

	// Registering keeps the order and ends the guest.
	guest.send("POST", "/cart/items", url.Values{"csrf_token": {token}, "sku_id": {itoa(f.fixture.skuID)}, "quantity": {"3"}})
	if got := guest.send("POST", "/register", url.Values{"full_name": {"Guest Buyer"}, "email": {email}, "password": {randomHex(12)}, "next": {page}}); got.Header().Get("Location") != page {
		t.Fatalf("register = %d: %s", got.Code, got.Body)
	}
	if got := guest.send("GET", page, nil); got.Code != 200 || strings.Contains(got.Body.String(), "as a guest") {
		t.Fatalf("order after registering = %d", got.Code)
	}
	var kept string
	f.query(&kept, `SELECT (SELECT count(*) FROM users WHERE id=$1)||' '||(SELECT sum(ci.quantity) FROM cart_items ci JOIN carts c ON c.id=ci.cart_id JOIN users u ON u.id=c.user_id WHERE u.email=$2)||' '||(SELECT guest_key='' FROM orders WHERE order_number=$3)`, guestID, email, number)
	if kept != "0 3 true" {
		t.Fatalf("after registering: %s", kept)
	}
	stranger.cookie = nil
	stranger.send("GET", link, nil)
	if stranger.cookie != nil {
		t.Fatal("the old private link still opens the order")
	}
}

func TestOldGuestsAreRemoved(t *testing.T) {
	f := newOrderFlow(t, 3, "1")
	var ids [3]int64
	for i, age := range []string{"9 days", "9 days", "1 day"} {
		f.query(&ids[i], `INSERT INTO users(email,password_hash,full_name,is_guest,created_at) VALUES($1,'!','Guest',true,now()-$2::interval) RETURNING id`, "guest-"+randomHex(8)+guestDomain, age)
	}
	f.exec(`UPDATE orders SET user_id=$2 WHERE order_number=$1`, f.number, ids[1])
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM orders WHERE user_id=ANY($1)`, ids[:])
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM users WHERE id=ANY($1)`, ids[:])
	})
	if err := f.server.RemoveOldGuests(context.Background()); err != nil {
		t.Fatal(err)
	}
	var left []int64
	f.query(&left, `SELECT array_agg(id ORDER BY id) FROM users WHERE id=ANY($1)`, ids[:])
	if len(left) != 2 || left[0] != ids[1] || left[1] != ids[2] {
		t.Fatalf("left = %v of %v", left, ids)
	}
}
