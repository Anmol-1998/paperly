package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type manage struct {
	*testing.T
	server    *Server
	fixture   commerceFixture
	productID int64
}

func newManage(t *testing.T, stock int) manage {
	server, pool, fixture := newCommerceIntegrationFixture(t, stock)
	server.templates = loadTemplates("../../../web/templates/*.html")
	m := manage{t, server, fixture, 0}
	if err := pool.QueryRow(context.Background(), `SELECT product_id FROM skus WHERE id=$1`, fixture.skuID).Scan(&m.productID); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m manage) call(handler http.HandlerFunc, path map[string]string, form url.Values) *httptest.ResponseRecorder {
	return serveAsUser(func(w http.ResponseWriter, r *http.Request) {
		for key, value := range path {
			r.SetPathValue(key, value)
		}
		handler(w, r)
	}, m.fixture.userID, http.MethodPost, "/", form, "")
}

func (m manage) option(id int64, action string, want int) {
	m.Helper()
	got := m.call(m.server.adminOptionUpdate, map[string]string{"skuID": itoa(id)}, url.Values{"action": {action}, "name": {"Renamed"}, "sku_code": {"renamed-" + itoa(id)}})
	if got.Code != want {
		m.Fatalf("%s = %d, want %d: %s", action, got.Code, want, got.Body)
	}
}

func (m manage) scan(query string, into ...any) {
	m.Helper()
	if err := m.server.db.QueryRow(context.Background(), query, m.productID).Scan(into...); err != nil {
		m.Fatal(err)
	}
}

func (m manage) addToCart(quantity, want string) {
	m.Helper()
	got := m.call(m.server.addCartItem, nil, url.Values{"sku_id": {itoa(m.fixture.skuID)}, "quantity": {quantity}, "next": {want}})
	if got.Code != done || got.Header().Get("Location") != want {
		m.Fatalf("add = %d %s: %s", got.Code, got.Header().Get("Location"), got.Body)
	}
}

var testDelivery = url.Values{"shipping_name": {"Test Customer"}, "shipping_phone": {"+91 98765 43210"}, "shipping_address": {"42 Integration Test Road"}, "shipping_state": {"27"}}

func with(base url.Values, extra ...string) url.Values {
	out := url.Values{}
	for key, value := range base {
		out[key] = value
	}
	for i := 0; i < len(extra); i += 2 {
		out.Set(extra[i], extra[i+1])
	}
	return out
}

func TestUnorderedProductIsDeletedAndOrderedOneIsArchived(t *testing.T) {
	fresh := newManage(t, 5)
	remove := func(m manage) string {
		got := m.call(m.server.adminProductDelete, map[string]string{"id": itoa(m.productID)}, nil)
		if got.Code != done {
			t.Fatalf("delete = %d: %s", got.Code, got.Body)
		}
		return got.Header().Get("Location")
	}
	fresh.addToCart("1", "/cart") // A cart never blocks a delete.
	if to := remove(fresh); to != "/admin/products?deleted=1" {
		t.Errorf("went to %s", to)
	}
	var count int
	if fresh.scan(`SELECT count(*) FROM products WHERE id=$1`, &count); count != 0 {
		t.Error("product is still there")
	}

	ordered := newManage(t, 5)
	ordered.addToCart("1", "/cart")
	if got := ordered.call(ordered.server.checkout, nil, with(testDelivery, "idempotency_key", "delete-after-order-key")); got.Code != done {
		t.Fatalf("checkout = %d: %s", got.Code, got.Body)
	}
	if to := remove(ordered); !strings.HasSuffix(to, "?archived=1") {
		t.Errorf("went to %s", to)
	}
	var status string
	if ordered.scan(`SELECT p.status,(SELECT count(*) FROM order_items oi JOIN skus s ON s.id=oi.sku_id WHERE s.product_id=p.id) FROM products p WHERE p.id=$1`, &status, &count); status != "archived" || count != 1 {
		t.Errorf("status=%s items=%d", status, count)
	}
}

func TestDeleteWhileOrderingNeverLosesTheOrder(t *testing.T) {
	for range 25 {
		m := newManage(t, 5)
		m.addToCart("1", "/cart")
		var ordered *httptest.ResponseRecorder
		var both sync.WaitGroup
		both.Add(2)
		go func() {
			defer both.Done()
			ordered = m.call(m.server.checkout, nil, with(testDelivery, "idempotency_key", "delete-during-order-key"))
		}()
		go func() {
			defer both.Done()
			if got := m.call(m.server.adminProductDelete, map[string]string{"id": itoa(m.productID)}, nil); got.Code != done {
				t.Errorf("delete = %d: %s", got.Code, got.Body)
			}
		}()
		both.Wait()
		var orders, items int
		if err := m.server.db.QueryRow(context.Background(), `SELECT count(DISTINCT o.id),count(oi.id) FROM orders o LEFT JOIN order_items oi ON oi.order_id=o.id WHERE o.user_id=$1`, m.fixture.userID).Scan(&orders, &items); err != nil {
			t.Fatal(err)
		}
		if orders != items || (orders == 1) != strings.HasPrefix(ordered.Header().Get("Location"), "/orders/") {
			t.Fatalf("orders=%d items=%d checkout=%d %s", orders, items, ordered.Code, ordered.Header().Get("Location"))
		}
	}
}

func TestCheckoutStopsWhenTheTotalChanged(t *testing.T) {
	m := newManage(t, 5)
	m.addToCart("1", "/cart")
	order := func(total string) string {
		got := m.call(m.server.checkout, nil, with(testDelivery, "idempotency_key", "changed-total-order-key", "expected_total", total))
		if got.Code != done {
			t.Fatalf("checkout = %d: %s", got.Code, got.Body)
		}
		return got.Header().Get("Location")
	}
	if to := order("16900"); to != "/checkout?changed=1" {
		t.Errorf("old total went to %s", to)
	}
	if to := order("17900"); !strings.HasPrefix(to, "/orders/") {
		t.Errorf("right total went to %s", to)
	}
}

func TestOptionRules(t *testing.T) {
	m := newManage(t, 5)
	m.option(m.fixture.skuID, "save", done)
	m.option(m.fixture.skuID, "hide", conflict)
	m.option(m.fixture.skuID, "delete", conflict)
	m.option(m.fixture.skuID, "explode", conflict)
	code := "SECOND-" + itoa(m.fixture.skuID)
	if got := m.call(m.server.adminVariantCreate, map[string]string{"id": itoa(m.productID)}, url.Values{"variant_name": {"Second"}, "sku_code": {code}, "price": {"50"}, "stock": {"4"}}); got.Code != done {
		t.Fatalf("add option = %d: %s", got.Code, got.Body)
	}
	var second int64
	m.scan(`SELECT id FROM skus WHERE product_id=$1 AND display_name='Second'`, &second)

	// An item hidden while it is in a cart stops the checkout with a reason. It
	// must never be left out of the order without a word.
	m.addToCart("1", "/cart")
	m.option(m.fixture.skuID, "hide", done)
	if got := m.call(m.server.checkout, nil, with(testDelivery, "idempotency_key", "hidden-item-in-cart")); got.Code != conflict || !strings.Contains(got.Body.String(), "no longer sold") {
		t.Fatalf("checkout with a hidden item = %d: %s", got.Code, got.Body)
	}
	m.option(second, "hide", conflict)
	m.option(m.fixture.skuID, "show", done)
	if got := m.call(m.server.checkout, nil, with(testDelivery, "idempotency_key", "hidden-item-in-cart")); got.Code != done {
		t.Fatalf("checkout = %d: %s", got.Code, got.Body)
	}
	m.option(m.fixture.skuID, "delete", done) // Ordered, so it is only hidden.
	var status, name string
	if m.scan(`SELECT s.status,s.display_name FROM skus s WHERE s.product_id=$1 AND display_name<>'Second'`, &status, &name); status != "inactive" || name != "Renamed" {
		t.Errorf("%s %s", status, name)
	}
	m.option(m.fixture.skuID, "show", done)
	m.option(second, "delete", done)
	var left int
	if m.scan(`SELECT count(*) FROM skus WHERE product_id=$1`, &left); left != 1 {
		t.Errorf("options left = %d", left)
	}
}

func TestDeliveryDetailsLockOnceSent(t *testing.T) {
	f := newOrderFlow(t, 3, "1")
	change := func(form url.Values) int {
		return serveAsUser(f.server.adminOrderDelivery, f.fixture.userID, http.MethodPost, "/", form, f.number).Code
	}
	if code := change(with(testDelivery, "shipping_phone", "call me")); code != http.StatusBadRequest {
		t.Errorf("bad phone = %d", code)
	}
	f.do("approve-cod", done)
	f.do("processing", done)
	if code := change(with(testDelivery, "shipping_name", "New ' Name", "shipping_state", "29")); code != done {
		t.Errorf("change = %d", code)
	}
	f.do("shipped", done)
	if code := change(testDelivery); code != conflict {
		t.Errorf("change after sending = %d", code)
	}
	var name, state string
	var noted int
	if err := f.pool.QueryRow(context.Background(), `SELECT shipping_name,shipping_state,(SELECT count(*) FROM audit_events a WHERE a.entity_type='order' AND a.entity_id=o.id AND a.action='order.delivery_updated') FROM orders o WHERE order_number=$1`, f.number).Scan(&name, &state, &noted); err != nil {
		t.Fatal(err)
	}
	if name != "New ' Name" || state != "29" || noted != 1 {
		t.Errorf("%q %s %d", name, state, noted)
	}
}

func TestOrdersMadeByTheShop(t *testing.T) {
	m := newManage(t, 20)
	ctx := context.Background()
	stamp := itoa(time.Now().UnixNano())
	email := "caller-" + stamp + "@example.com"
	t.Cleanup(func() {
		for _, query := range []string{
			`DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE idempotency_key LIKE '%'||$1)`,
			`DELETE FROM orders WHERE idempotency_key LIKE '%'||$1`, `DELETE FROM users WHERE email='caller-'||$1||'@example.com'`} {
			if _, err := m.server.db.Exec(ctx, query, stamp); err != nil {
				t.Error(err)
			}
		}
	})
	create := func(want int, form url.Values) string {
		t.Helper()
		got := m.call(m.server.adminOrderCreate, nil, form)
		if got.Code != want {
			t.Fatalf("create = %d, want %d: %.400s", got.Code, want, got.Body)
		}
		return strings.TrimSuffix(strings.TrimPrefix(got.Header().Get("Location"), "/admin/orders/"), "?saved=1")
	}
	check := func(number, want string, shipping int64, onHand, reserved int) {
		t.Helper()
		var got string
		var gotShipping int64
		var gotOnHand, gotReserved int
		if err := m.server.db.QueryRow(ctx, `SELECT o.status||' '||o.payment_status||' '||o.payment_method||' '||u.email::text,o.shipping_minor,i.on_hand,i.reserved FROM orders o JOIN users u ON u.id=o.user_id, inventory_stock i WHERE o.order_number=$1 AND i.sku_id=$2`, number, m.fixture.skuID).Scan(&got, &gotShipping, &gotOnHand, &gotReserved); err != nil {
			t.Fatal(err)
		}
		if got != want || gotShipping != shipping || gotOnHand != onHand || gotReserved != reserved {
			t.Errorf("%s ship=%d stock=%d/%d, want %s ship=%d stock=%d/%d", got, gotShipping, gotOnHand, gotReserved, want, shipping, onHand, reserved)
		}
	}
	counter := url.Values{"payment": {"counter"}, "idempotency_key": {"counter-" + stamp}}
	create(http.StatusBadRequest, counter) // Nothing in the order yet.
	m.addToCart("2", "/admin/orders/new?q=x")

	// Two quick taps make one order.
	numbers := make([]string, 2)
	var taps sync.WaitGroup
	for i := range numbers {
		taps.Add(1)
		go func() {
			defer taps.Done()
			got := m.call(m.server.adminOrderCreate, nil, counter)
			numbers[i] = strings.TrimSuffix(strings.TrimPrefix(got.Header().Get("Location"), "/admin/orders/"), "?saved=1")
		}()
	}
	taps.Wait()
	if numbers[0] == "" || numbers[0] != numbers[1] {
		t.Fatalf("orders = %v", numbers)
	}
	check(numbers[0], "delivered paid cod "+counterEmail, 0, 18, 0)

	m.addToCart("1", "/cart")
	create(http.StatusBadRequest, with(testDelivery, "payment", "online", "idempotency_key", "online-"+stamp))
	create(http.StatusBadRequest, with(testDelivery, "payment", "cod", "idempotency_key", "short--"+stamp, "shipping_address", "x"))
	check(create(done, with(testDelivery, "payment", "cod", "idempotency_key", "cod----"+stamp, "email", email)), "placed pending cod "+email, 7900, 18, 1)
	m.addToCart("1", "/cart")
	check(create(done, with(testDelivery, "payment", "online", "idempotency_key", "online-"+stamp, "email", strings.ToUpper(email))), "placed pending online "+email, 7900, 18, 2)

	// An administrator's own address is not a customer.
	if _, err := m.server.db.Exec(ctx, `UPDATE users SET role='admin' WHERE email=$1`, email); err != nil {
		t.Fatal(err)
	}
	m.addToCart("1", "/cart")
	create(http.StatusBadRequest, with(testDelivery, "payment", "cod", "idempotency_key", "admin--"+stamp, "email", email))
	check(numbers[0], "delivered paid cod "+counterEmail, 0, 18, 2)
}
