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

	"github.com/jackc/pgx/v5/pgxpool"
)

type orderFlow struct {
	t       *testing.T
	server  *Server
	pool    *pgxpool.Pool
	fixture commerceFixture
	number  string
}

func newOrderFlow(t *testing.T, stock int, quantity string) *orderFlow {
	t.Helper()
	server, pool, fixture := newCommerceIntegrationFixture(t, stock)
	f := &orderFlow{t: t, server: server, pool: pool, fixture: fixture}
	add := serveAsUser(server.addCartItem, fixture.userID, http.MethodPost, "/cart/items", url.Values{"sku_id": {itoa(fixture.skuID)}, "quantity": {quantity}}, "")
	if add.Code != http.StatusSeeOther {
		t.Fatalf("add to cart = %d: %s", add.Code, add.Body)
	}
	placed := serveAsUser(server.checkout, fixture.userID, http.MethodPost, "/checkout", url.Values{
		"shipping_name": {"Test Customer"}, "shipping_phone": {"+91 98765 43210"},
		"shipping_address": {"42 Integration Test Road, Mumbai"}, "idempotency_key": {"order-flow-checkout-key"},
	}, "")
	if placed.Code != http.StatusSeeOther {
		t.Fatalf("checkout = %d: %s", placed.Code, placed.Body)
	}
	f.number = strings.TrimPrefix(placed.Header().Get("Location"), "/orders/")
	return f
}

func (f *orderFlow) do(action string, want int) {
	f.t.Helper()
	var response *httptest.ResponseRecorder
	switch action {
	case "request-cod":
		response = serveAsUser(f.server.requestCOD, f.fixture.userID, http.MethodPost, "/", nil, f.number)
	case "processing", "shipped", "delivered", "cancelled", "returned":
		response = serveAsUser(f.server.adminOrderUpdate, f.fixture.userID, http.MethodPost, "/", url.Values{"status": {action}, "courier_tracking": {"BlueDart 123"}}, f.number)
	default:
		handler := func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("action", action)
			f.server.adminOrderAction(w, r)
		}
		response = serveAsUser(handler, f.fixture.userID, http.MethodPost, "/", nil, f.number)
	}
	if response.Code != want {
		f.t.Fatalf("%s = %d, want %d: %s", action, response.Code, want, response.Body)
	}
}

func (f *orderFlow) check(status, payment string, onHand, reserved int) {
	f.t.Helper()
	var gotStatus, gotPayment string
	var gotOnHand, gotReserved int
	if err := f.pool.QueryRow(context.Background(), `SELECT o.status,o.payment_status,i.on_hand,i.reserved FROM orders o, inventory_stock i WHERE o.order_number=$1 AND i.sku_id=$2`, f.number, f.fixture.skuID).Scan(&gotStatus, &gotPayment, &gotOnHand, &gotReserved); err != nil {
		f.t.Fatal(err)
	}
	if gotStatus != status || gotPayment != payment || gotOnHand != onHand || gotReserved != reserved {
		f.t.Fatalf("order=%s/%s stock=%d reserved=%d, want %s/%s %d %d", gotStatus, gotPayment, gotOnHand, gotReserved, status, payment, onHand, reserved)
	}
}

const (
	done     = http.StatusSeeOther
	conflict = http.StatusConflict
)

func TestCODNeedsAdminApprovalAndShippingReducesStock(t *testing.T) {
	f := newOrderFlow(t, 5, "2")
	f.check("placed", "pending", 5, 2)
	f.do("processing", conflict)
	f.do("request-cod", done)
	f.do("request-cod", conflict)
	f.do("processing", conflict)
	f.do("record-cash", conflict)
	f.do("approve-cod", done)
	f.do("approve-cod", conflict)
	f.do("processing", done)
	f.do("record-cash", conflict)
	f.do("shipped", done)
	f.check("shipped", "pending", 3, 0)
	f.do("shipped", done) // Saving the same status again must not move stock twice.
	f.check("shipped", "pending", 3, 0)
	f.do("cancelled", conflict)
	f.do("delivered", done)
	f.do("record-cash", done)
	f.do("record-cash", conflict)
	f.check("delivered", "paid", 3, 0)
	f.do("refund-cash", done)
	f.do("refund-cash", conflict)
	f.check("returned", "refunded", 5, 0)
}

func TestRefusedCODParcelReturnsStockOnce(t *testing.T) {
	f := newOrderFlow(t, 3, "1")
	f.do("approve-cod", done)
	f.do("processing", done)
	f.do("shipped", done)
	f.do("return-unpaid", done)
	f.do("return-unpaid", conflict)
	f.check("returned", "pending", 3, 0)
}

func TestDeclinedCODKeepsPackingLockedAndCancelReleasesStock(t *testing.T) {
	f := newOrderFlow(t, 3, "1")
	f.do("decline-cod", conflict)
	f.do("request-cod", done)
	f.do("decline-cod", done)
	f.do("request-cod", conflict)
	f.do("processing", conflict)
	f.do("returned", http.StatusBadRequest)
	f.do("cancelled", done)
	f.check("cancelled", "pending", 3, 0)
}

func TestAnotherCustomerCannotRequestCOD(t *testing.T) {
	f := newOrderFlow(t, 3, "1")
	other := serveAsUser(f.server.requestCOD, f.fixture.userID+1_000_000, http.MethodPost, "/", nil, f.number)
	if other.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", other.Code)
	}
}

func TestUnpaidOrdersExpireButApprovedCODDoesNot(t *testing.T) {
	ctx := context.Background()
	age := func(f *orderFlow) {
		if _, err := f.pool.Exec(ctx, `UPDATE orders SET created_at=now()-interval '25 hours' WHERE order_number=$1`, f.number); err != nil {
			t.Fatal(err)
		}
	}
	fresh, unpaid, cod := newOrderFlow(t, 3, "1"), newOrderFlow(t, 3, "1"), newOrderFlow(t, 3, "1")
	cod.do("approve-cod", done)
	age(unpaid)
	age(cod)
	// Two app instances may run the job at once.
	var workers sync.WaitGroup
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if _, err := unpaid.server.ExpireUnpaidOrders(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
	unpaid.check("cancelled", "pending", 3, 0)
	cod.check("placed", "pending", 3, 1)
	fresh.check("placed", "pending", 3, 1)
	if _, err := unpaid.pool.Exec(ctx, `DELETE FROM audit_events WHERE actor_user_id IS NULL AND created_at>$1`, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func TestAdminCanSaveStockPriceAndProduct(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 5)
	stock := func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("skuID", itoa(fixture.skuID))
		server.adminInventoryUpdate(w, r)
	}
	if got := serveAsUser(stock, fixture.userID, http.MethodPost, "/", url.Values{"on_hand": {"9"}, "price": {"125"}, "next": {"/admin"}}, ""); got.Code != done {
		t.Fatalf("save stock = %d: %s", got.Code, got.Body)
	}
	var productID, categoryID, brandID int64
	if err := pool.QueryRow(context.Background(), `SELECT p.id,p.category_id,p.brand_id FROM skus s JOIN products p ON p.id=s.product_id WHERE s.id=$1`, fixture.skuID).Scan(&productID, &categoryID, &brandID); err != nil {
		t.Fatal(err)
	}
	product := func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", itoa(productID))
		server.adminProductUpdate(w, r)
	}
	if got := serveAsUser(product, fixture.userID, http.MethodPost, "/", url.Values{"status": {"published"}, "description": {"Updated"}, "name": {"Renamed " + itoa(productID)}, "category_id": {itoa(categoryID)}, "brand_id": {itoa(brandID)}}, ""); got.Code != done {
		t.Fatalf("save product = %d: %s", got.Code, got.Body)
	}
}
