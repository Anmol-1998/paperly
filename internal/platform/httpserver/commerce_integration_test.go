package httpserver

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type commerceFixture struct {
	userID, skuID int64
}

func TestCartAddRejectsCumulativeQuantityAboveAvailability(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 5)

	first := serveAsUser(server.addCartItem, fixture.userID, http.MethodPost, "/cart/items", url.Values{
		"sku_id":   {fmt.Sprint(fixture.skuID)},
		"quantity": {"3"},
	}, "")
	if first.Code != http.StatusSeeOther {
		t.Fatalf("first add status = %d, want %d; body=%s", first.Code, http.StatusSeeOther, first.Body.String())
	}

	second := serveAsUser(server.addCartItem, fixture.userID, http.MethodPost, "/cart/items", url.Values{
		"sku_id":   {fmt.Sprint(fixture.skuID)},
		"quantity": {"3"},
	}, "")
	if second.Code != http.StatusConflict {
		t.Fatalf("second add status = %d, want %d; body=%s", second.Code, http.StatusConflict, second.Body.String())
	}

	var quantity int
	if err := pool.QueryRow(context.Background(), `SELECT ci.quantity FROM cart_items ci JOIN carts c ON c.id=ci.cart_id WHERE c.user_id=$1 AND ci.sku_id=$2`, fixture.userID, fixture.skuID).Scan(&quantity); err != nil {
		t.Fatalf("load cart quantity: %v", err)
	}
	if quantity != 3 {
		t.Fatalf("cart quantity = %d, want 3", quantity)
	}
}

func TestCheckoutIsIdempotentAndCancellationReleasesReservationOnce(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 2)
	if _, err := pool.Exec(context.Background(), `WITH cart AS (INSERT INTO carts(user_id) VALUES($1) RETURNING id) INSERT INTO cart_items(cart_id,sku_id,quantity) SELECT id,$2,1 FROM cart`, fixture.userID, fixture.skuID); err != nil {
		t.Fatalf("seed cart: %v", err)
	}

	checkoutForm := url.Values{
		"shipping_name":    {"Test Customer"},
		"shipping_phone":   {"+91 98765 43210"},
		"shipping_address": {"42 Integration Test Road, Mumbai"},
		"idempotency_key":  {"integration-checkout-key"},
	}
	first := serveAsUser(server.checkout, fixture.userID, http.MethodPost, "/checkout", checkoutForm, "")
	if first.Code != http.StatusSeeOther {
		t.Fatalf("checkout status = %d, want %d; body=%s", first.Code, http.StatusSeeOther, first.Body.String())
	}
	orderNumber := strings.TrimPrefix(first.Header().Get("Location"), "/orders/")
	if orderNumber == "" || orderNumber == first.Header().Get("Location") {
		t.Fatalf("checkout location = %q", first.Header().Get("Location"))
	}

	duplicate := serveAsUser(server.checkout, fixture.userID, http.MethodPost, "/checkout", checkoutForm, "")
	if duplicate.Code != http.StatusSeeOther || duplicate.Header().Get("Location") != first.Header().Get("Location") {
		t.Fatalf("duplicate checkout = status %d location %q, want status %d location %q", duplicate.Code, duplicate.Header().Get("Location"), http.StatusSeeOther, first.Header().Get("Location"))
	}

	var orders, reserved, cartItems int
	if err := pool.QueryRow(context.Background(), `SELECT count(*)::int FROM orders WHERE user_id=$1`, fixture.userID).Scan(&orders); err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `SELECT reserved FROM inventory_stock WHERE sku_id=$1`, fixture.skuID).Scan(&reserved); err != nil {
		t.Fatalf("load reservation: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `SELECT count(*)::int FROM cart_items ci JOIN carts c ON c.id=ci.cart_id WHERE c.user_id=$1`, fixture.userID).Scan(&cartItems); err != nil {
		t.Fatalf("count cart items: %v", err)
	}
	if orders != 1 || reserved != 1 || cartItems != 0 {
		t.Fatalf("after checkout: orders=%d reserved=%d cart_items=%d, want 1,1,0", orders, reserved, cartItems)
	}

	cancelled := serveAsUser(server.cancelOrder, fixture.userID, http.MethodPost, "/orders/"+orderNumber+"/cancel", nil, orderNumber)
	if cancelled.Code != http.StatusSeeOther {
		t.Fatalf("cancel status = %d, want %d; body=%s", cancelled.Code, http.StatusSeeOther, cancelled.Body.String())
	}
	if err := pool.QueryRow(context.Background(), `SELECT reserved FROM inventory_stock WHERE sku_id=$1`, fixture.skuID).Scan(&reserved); err != nil {
		t.Fatalf("load released reservation: %v", err)
	}
	if reserved != 0 {
		t.Fatalf("reserved after cancellation = %d, want 0", reserved)
	}

	repeated := serveAsUser(server.cancelOrder, fixture.userID, http.MethodPost, "/orders/"+orderNumber+"/cancel", nil, orderNumber)
	if repeated.Code != http.StatusConflict {
		t.Fatalf("repeated cancel status = %d, want %d", repeated.Code, http.StatusConflict)
	}
	if err := pool.QueryRow(context.Background(), `SELECT reserved FROM inventory_stock WHERE sku_id=$1`, fixture.skuID).Scan(&reserved); err != nil {
		t.Fatalf("load reservation after repeated cancellation: %v", err)
	}
	if reserved != 0 {
		t.Fatalf("reserved after repeated cancellation = %d, want 0", reserved)
	}
}

func TestConcurrentCheckoutDoesNotOversell(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 1)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	var secondUserID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users(email,password_hash,full_name) VALUES($1,'integration-test-hash','Second Customer') RETURNING id`, "integration-second-"+suffix+"@example.com").Scan(&secondUserID); err != nil {
		t.Fatalf("create second user: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE actor_user_id=$1`, secondUserID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM orders WHERE user_id=$1`, secondUserID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM users WHERE id=$1`, secondUserID)
	})
	for _, userID := range []int64{fixture.userID, secondUserID} {
		if _, err := pool.Exec(ctx, `WITH cart AS (INSERT INTO carts(user_id) VALUES($1) RETURNING id) INSERT INTO cart_items(cart_id,sku_id,quantity) SELECT id,$2,1 FROM cart`, userID, fixture.skuID); err != nil {
			t.Fatalf("seed cart for user %d: %v", userID, err)
		}
	}

	start := make(chan struct{})
	statuses := make(chan int, 2)
	var workers sync.WaitGroup
	for index, userID := range []int64{fixture.userID, secondUserID} {
		workers.Add(1)
		go func(index int, userID int64) {
			defer workers.Done()
			<-start
			response := serveAsUser(server.checkout, userID, http.MethodPost, "/checkout", url.Values{
				"shipping_name":    {"Concurrent Customer"},
				"shipping_phone":   {"+91 98765 43210"},
				"shipping_address": {"42 Concurrency Test Road, Mumbai"},
				"idempotency_key":  {fmt.Sprintf("concurrent-checkout-%d", index)},
			}, "")
			statuses <- response.Code
		}(index, userID)
	}
	close(start)
	workers.Wait()
	close(statuses)

	var succeeded, unavailable int
	for status := range statuses {
		switch status {
		case http.StatusSeeOther:
			succeeded++
		case http.StatusConflict:
			unavailable++
		default:
			t.Fatalf("unexpected concurrent checkout status %d", status)
		}
	}
	if succeeded != 1 || unavailable != 1 {
		t.Fatalf("concurrent results: succeeded=%d unavailable=%d, want 1 and 1", succeeded, unavailable)
	}
	var orders, reserved int
	if err := pool.QueryRow(ctx, `SELECT count(*)::int FROM orders WHERE user_id=ANY($1)`, []int64{fixture.userID, secondUserID}).Scan(&orders); err != nil {
		t.Fatalf("count concurrent orders: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT reserved FROM inventory_stock WHERE sku_id=$1`, fixture.skuID).Scan(&reserved); err != nil {
		t.Fatalf("load concurrent reservation: %v", err)
	}
	if orders != 1 || reserved != 1 {
		t.Fatalf("after concurrent checkout: orders=%d reserved=%d, want 1,1", orders, reserved)
	}
}

func newCommerceIntegrationFixture(t *testing.T, stock int) (*Server, *pgxpool.Pool, commerceFixture) {
	t.Helper()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to integration database: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping integration database: %v", err)
	}

	suffix := fmt.Sprint(time.Now().UnixNano())
	var brandID, categoryID, productID, skuID, userID int64
	if err := pool.QueryRow(ctx, `INSERT INTO brands(name,slug) VALUES($1,$2) RETURNING id`, "Integration Brand "+suffix, "integration-brand-"+suffix).Scan(&brandID); err != nil {
		t.Fatalf("create brand: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO categories(name,slug) VALUES($1,$2) RETURNING id`, "Integration Category "+suffix, "integration-category-"+suffix).Scan(&categoryID); err != nil {
		t.Fatalf("create category: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO products(category_id,brand_id,name,slug,description,status,published_at,primary_image_filename) VALUES($1,$2,$3,$4,'Integration test product','published',now(),'category-pens.png') RETURNING id`, categoryID, brandID, "Integration Product "+suffix, "integration-product-"+suffix).Scan(&productID); err != nil {
		t.Fatalf("create product: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO skus(product_id,sku_code,display_name,variant_signature) VALUES($1,$2,'Standard','standard') RETURNING id`, productID, "INTEGRATION-"+suffix).Scan(&skuID); err != nil {
		t.Fatalf("create SKU: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sku_prices(sku_id,amount_minor) VALUES($1,10000)`, skuID); err != nil {
		t.Fatalf("create price: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO inventory_stock(sku_id,on_hand) VALUES($1,$2)`, skuID, stock); err != nil {
		t.Fatalf("create inventory: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users(email,password_hash,full_name) VALUES($1,'integration-test-hash','Test Customer') RETURNING id`, "integration-"+suffix+"@example.com").Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE actor_user_id=$1`, userID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM orders WHERE user_id=$1`, userID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM users WHERE id=$1`, userID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM products WHERE id=$1`, productID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM categories WHERE id=$1`, categoryID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM brands WHERE id=$1`, brandID)
	})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &Server{logger: logger, db: pool, site: DefaultSiteConfig()}, pool, commerceFixture{userID: userID, skuID: skuID}
}

func serveAsUser(handler http.HandlerFunc, userID int64, method, target string, form url.Values, orderNumber string) *httptest.ResponseRecorder {
	encoded := ""
	if form != nil {
		encoded = form.Encode()
	}
	request := httptest.NewRequest(method, target, strings.NewReader(encoded))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(context.WithValue(request.Context(), userKey, &User{ID: userID, Role: "customer"}))
	if orderNumber != "" {
		request.SetPathValue("number", orderNumber)
	}
	response := httptest.NewRecorder()
	handler(response, request)
	return response
}
